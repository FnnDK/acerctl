package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/prop"

	"acerctl/daemon/internal/state"
	"acerctl/daemon/internal/update"
)

// ---- io.github.fnndk.Acerd1.Update -----------------------------------------

const (
	ifUpdate = busName + ".Update"

	updateFirst = 2 * time.Minute  // first automatic check after the start (network up)
	updateEvery = time.Hour        // the loop looks this often...
	updateStale = 24 * time.Hour   // ...and checks when the last check is older
	updatePoll  = 2 * time.Second  // while the package manager runs
	checkLimit  = 30 * time.Second // between two Check calls
)

// Update.State values.
const (
	updateIdle        = "idle"
	updateChecking    = "checking"
	updateDownloading = "downloading"
	updateInstalling  = "installing"
	updateDone        = "done"   // installed with dnf or apt
	updateReboot      = "reboot" // staged by rpm-ostree: active after the next boot
	updateFailed      = "failed"
)

type updater struct {
	mu        sync.Mutex
	client    *update.Client
	isBusy    bool // a check or an install is running
	state     string
	detail    string
	release   update.Release // the newest signed release seen
	install   update.Install
	staged    string // rpm-ostree: the version waiting for the reboot
	lastCheck time.Time
}

type updateIface struct{ daemon *Daemon }

// Hooks for tests: what is installed and whether the unit still runs.
var (
	detectInstall = update.Detect
	isUnitRunning = update.Running
)

// Check asks GitHub for the newest release now. It only reads, like a
// property, so no polkit; calls closer than checkLimit return at once.
func (u *updateIface) Check() *dbus.Error {
	daemon := u.daemon
	daemon.updater.mu.Lock()
	isRecent := time.Since(daemon.updater.lastCheck) < checkLimit
	daemon.updater.mu.Unlock()
	if isRecent {
		return nil
	}
	ctx, cancel := context.WithTimeout(daemon.ctx, 20*time.Second)
	defer cancel()
	if err := daemon.checkUpdate(ctx); err != nil {
		return newFailedError(err)
	}
	return nil
}

// Apply downloads the newest release's packages, checks them against its
// signed SHA256SUMS and installs them with the package manager in the
// transient unit acerctl-update.service. It returns once the download has
// started; State follows the rest. Installing software: polkit always asks.
func (u *updateIface) Apply(sender dbus.Sender) *dbus.Error {
	daemon := u.daemon
	if daemon.config.Session || daemon.config.UpdateDir == "" {
		return newNotAllowedError("a development daemon does not install updates")
	}
	daemon.updater.mu.Lock()
	install, release, isBusy, staged := daemon.updater.install, daemon.updater.release, daemon.updater.isBusy, daemon.updater.staged
	daemon.updater.mu.Unlock()
	if install.Manager == "" {
		return newNotAllowedError("%v", update.ErrNoManager)
	}
	if isBusy {
		return newNotAllowedError("an update check or install is already running")
	}
	if !daemon.isUpdateNewer(release.Version, staged) {
		return newNotAllowedError("no newer release than %s", daemon.config.Version)
	}
	if err := daemon.authorize(sender, actionUpdate); err != nil {
		return err
	}
	daemon.updater.mu.Lock()
	if daemon.updater.isBusy {
		daemon.updater.mu.Unlock()
		return newNotAllowedError("an update check or install is already running")
	}
	daemon.updater.isBusy = true
	daemon.updater.state, daemon.updater.detail = updateDownloading, ""
	daemon.updater.mu.Unlock()
	daemon.publishUpdate()
	go daemon.installUpdate(release)
	return nil
}

// SetAutoCheck turns the daily check on or off.
func (u *updateIface) SetAutoCheck(sender dbus.Sender, isEnabled bool) *dbus.Error {
	daemon := u.daemon
	if err := daemon.authorize(sender, actionSettings); err != nil {
		return err
	}
	daemon.stateStore.Update(func(data *state.Data) { data.UpdateAutoCheck = isEnabled })
	daemon.publishUpdate()
	return nil
}

func newFailedError(err error) *dbus.Error {
	return dbus.NewError(errBase+"Failed", []interface{}{err.Error()})
}

// isUpdateNewer: version is newer than what runs and than a staged rpm-ostree update.
func (d *Daemon) isUpdateNewer(version, staged string) bool {
	return version != "" && update.Newer(version, d.config.Version) && (staged == "" || update.Newer(version, staged))
}

// updateValues are the Update properties.
func (d *Daemon) updateValues() map[string]interface{} {
	var isAutoCheck bool
	var lastCheckedUnix int64
	d.stateStore.View(func(data state.Data) {
		isAutoCheck = data.UpdateAutoCheck
		lastCheckedUnix = data.UpdateChecked
	})
	updater := &d.updater
	updater.mu.Lock()
	defer updater.mu.Unlock()
	return map[string]interface{}{
		"State":     updater.state,
		"Detail":    updater.detail,
		"Latest":    updater.release.Version,
		"URL":       updater.release.URL,
		"Available": d.isUpdateNewer(updater.release.Version, updater.staged),
		"Manager":   updater.install.Manager,
		"AutoCheck": isAutoCheck,
		"LastCheck": lastCheckedUnix,
	}
}

func buildUpdateSpec(values map[string]interface{}) map[string]*prop.Prop {
	spec := map[string]*prop.Prop{}
	for name, value := range values {
		spec[name] = &prop.Prop{Value: value, Emit: prop.EmitTrue}
	}
	return spec
}

func (d *Daemon) publishUpdate() {
	for name, value := range d.updateValues() {
		d.setProp(ifUpdate, name, value)
	}
}

// initUpdate runs before the export: the last release seen, the install
// type and an install left running (or finished) by an earlier acerd.
func (d *Daemon) initUpdate() {
	updater := &d.updater
	updater.client = update.New("acerd/" + d.config.Version)
	updater.state = updateIdle
	d.stateStore.View(func(data state.Data) {
		if data.UpdateLatest != "" {
			updater.release = update.Release{Version: data.UpdateLatest, Tag: "v" + data.UpdateLatest, URL: data.UpdateURL, Signed: true}
		}
	})
	if d.config.Session || d.config.UpdateDir == "" {
		return
	}
	updater.install = detectInstall()
	dir := d.config.UpdateDir
	pending, ok := update.ReadPending(dir)
	if !ok {
		return
	}
	if code, ok := update.ReadStatus(dir); ok {
		if code == 0 && pending.Manager == update.RPMOSTree && pending.BootID != update.BootID() {
			update.Clean(dir, true) // booted into it
			return
		}
		d.finishUpdate(pending, code)
		return
	}
	if isUnitRunning() {
		// the packages restarted acerd in the middle of their transaction
		updater.isBusy, updater.state, updater.detail = true, updateInstalling, pending.Version
		go d.watchUpdate(pending)
		return
	}
	update.Clean(dir, true)
	updater.state, updater.detail = updateFailed, "the update was interrupted before the package manager finished"
}

// updateLoop checks once a day while AutoCheck is on (off by default: no
// network access unless the user asks). Development daemons only check on
// request.
func (d *Daemon) updateLoop(ctx context.Context) {
	if d.config.Session {
		return
	}
	timer := time.NewTimer(updateFirst)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		var isAutoCheck bool
		var lastCheckedUnix int64
		d.stateStore.View(func(data state.Data) {
			isAutoCheck = data.UpdateAutoCheck
			lastCheckedUnix = data.UpdateChecked
		})
		if isAutoCheck && time.Since(time.Unix(lastCheckedUnix, 0)) >= updateStale {
			if err := d.checkUpdate(ctx); err != nil {
				slog.Info("update check failed, trying again later", "err", err)
			}
		}
		timer.Reset(updateEvery)
	}
}

var errBusy = errors.New("an update check or install is already running")

// checkUpdate asks GitHub for the newest release. Releases without a
// signed SHA256SUMS are never offered.
func (d *Daemon) checkUpdate(ctx context.Context) error {
	updater := &d.updater
	updater.mu.Lock()
	if updater.isBusy {
		updater.mu.Unlock()
		return errBusy
	}
	updater.isBusy, updater.lastCheck = true, time.Now()
	previousState := updater.state
	updater.state = updateChecking
	updater.mu.Unlock()
	d.publishUpdate()

	latest, err := updater.client.Latest(ctx)

	updater.mu.Lock()
	updater.isBusy, updater.state = false, previousState
	if err == nil && latest.Signed {
		updater.release = latest
	}
	updater.mu.Unlock()
	if err == nil {
		d.stateStore.Update(func(data *state.Data) {
			data.UpdateChecked = time.Now().Unix()
			if latest.Signed {
				data.UpdateLatest, data.UpdateURL = latest.Version, latest.URL
			}
		})
		if !latest.Signed {
			slog.Info("update: the latest release has no signed SHA256SUMS, not offered", "release", latest.Version)
		} else if d.isUpdateNewer(latest.Version, "") {
			slog.Info("update available", "release", latest.Version, "installed", d.config.Version)
		}
	}
	d.publishUpdate()
	return err
}

func (d *Daemon) setUpdate(updateState, detail string) {
	d.updater.mu.Lock()
	d.updater.state, d.updater.detail = updateState, detail
	d.updater.mu.Unlock()
	d.publishUpdate()
}

// endUpdate sets the final state and frees the updater.
func (d *Daemon) endUpdate(updateState, detail string) {
	d.updater.mu.Lock()
	d.updater.isBusy = false
	d.updater.mu.Unlock()
	d.setUpdate(updateState, detail)
}

func (d *Daemon) installUpdate(release update.Release) {
	updater := &d.updater
	fail := func(err error) {
		slog.Warn("update failed", "release", release.Version, "err", err)
		update.Clean(d.config.UpdateDir, true)
		d.endUpdate(updateFailed, err.Error())
	}
	install := detectInstall() // packages may have changed since the start
	updater.mu.Lock()
	updater.install = install
	updater.mu.Unlock()
	if install.Manager == "" {
		fail(update.ErrNoManager)
		return
	}
	dir := d.config.UpdateDir
	if err := os.MkdirAll(dir, 0o755); err != nil {
		fail(err)
		return
	}
	update.Clean(dir, true)
	sums, err := updater.client.Sums(d.ctx, release)
	if err != nil {
		fail(err)
		return
	}
	files, err := update.Files(install, release.Version, sums)
	if err != nil {
		fail(err)
		return
	}
	var paths []string
	for i, file := range files {
		d.setUpdate(updateDownloading, fmt.Sprintf("%d/%d", i+1, len(files)))
		path, err := updater.client.Fetch(d.ctx, release, file, sums[file], dir)
		if err != nil {
			fail(err)
			return
		}
		paths = append(paths, path)
	}
	command := update.Command(install, paths)
	pending := update.Pending{Version: release.Version, Manager: install.Manager, BootID: update.BootID()}
	if err := update.Start(dir, pending, command); err != nil {
		fail(err)
		return
	}
	slog.Info("update: installing", "release", release.Version, "unit", update.Unit, "cmd", command)
	d.setUpdate(updateInstalling, release.Version)
	d.watchUpdate(pending)
}

// watchUpdate waits for the package manager's exit status.
func (d *Daemon) watchUpdate(pending update.Pending) {
	dir := d.config.UpdateDir
	ticker := time.NewTicker(updatePoll)
	defer ticker.Stop()
	for {
		select {
		case <-d.ctx.Done():
			return
		case <-ticker.C:
		}
		// the unit writes the status before it ends: read it first
		if code, ok := update.ReadStatus(dir); ok {
			d.finishUpdate(pending, code)
			return
		}
		if !isUnitRunning() {
			if code, ok := update.ReadStatus(dir); ok {
				d.finishUpdate(pending, code)
				return
			}
			update.Clean(dir, true)
			d.endUpdate(updateFailed, "the package manager stopped without a result (journalctl -u "+update.Unit+")")
			return
		}
	}
}

func (d *Daemon) finishUpdate(pending update.Pending, code int) {
	dir := d.config.UpdateDir
	switch {
	case code != 0:
		detail := fmt.Sprintf("%s exited with status %d", pending.Manager, code)
		if tail := update.LogTail(dir, 6); tail != "" {
			detail += ":\n" + tail
		}
		slog.Warn("update failed", "release", pending.Version, "detail", detail)
		update.Clean(dir, true)
		d.endUpdate(updateFailed, detail)
	case pending.Manager == update.RPMOSTree:
		// keep the record: a restarted acerd still knows until the reboot
		update.Clean(dir, false)
		d.updater.mu.Lock()
		d.updater.staged = pending.Version
		d.updater.mu.Unlock()
		slog.Info("update staged, active after the next boot", "release", pending.Version)
		d.endUpdate(updateReboot, pending.Version)
	default:
		update.Clean(dir, true)
		slog.Info("update installed", "release", pending.Version)
		d.endUpdate(updateDone, pending.Version)
	}
}
