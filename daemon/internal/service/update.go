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
	updIdle        = "idle"
	updChecking    = "checking"
	updDownloading = "downloading"
	updInstalling  = "installing"
	updDone        = "done"   // installed with dnf or apt
	updReboot      = "reboot" // staged by rpm-ostree: active after the next boot
	updFailed      = "failed"
)

type updater struct {
	mu        sync.Mutex
	client    *update.Client
	busy      bool // a check or an install is running
	state     string
	detail    string
	release   update.Release // the newest signed release seen
	inst      update.Install
	staged    string // rpm-ostree: the version waiting for the reboot
	lastCheck time.Time
}

type updateIface struct{ d *Daemon }

// Hooks for tests: what is installed and whether the unit still runs.
var (
	detectInstall = update.Detect
	unitRunning   = update.Running
)

// Check asks GitHub for the newest release now. It only reads, like a
// property, so no polkit; calls closer than checkLimit return at once.
func (u *updateIface) Check() *dbus.Error {
	d := u.d
	d.upd.mu.Lock()
	recent := time.Since(d.upd.lastCheck) < checkLimit
	d.upd.mu.Unlock()
	if recent {
		return nil
	}
	ctx, cancel := context.WithTimeout(d.ctx, 20*time.Second)
	defer cancel()
	if err := d.checkUpdate(ctx); err != nil {
		return errFailed(err)
	}
	return nil
}

// Apply downloads the newest release's packages, checks them against its
// signed SHA256SUMS and installs them with the package manager in the
// transient unit acerctl-update.service. It returns once the download has
// started; State follows the rest. Installing software: polkit always asks.
func (u *updateIface) Apply(sender dbus.Sender) *dbus.Error {
	d := u.d
	if d.cfg.Session || d.cfg.UpdateDir == "" {
		return errNotAllowed("a development daemon does not install updates")
	}
	d.upd.mu.Lock()
	inst, rel, busy, staged := d.upd.inst, d.upd.release, d.upd.busy, d.upd.staged
	d.upd.mu.Unlock()
	if inst.Manager == "" {
		return errNotAllowed("%v", update.ErrNoManager)
	}
	if busy {
		return errNotAllowed("an update check or install is already running")
	}
	if !d.updateNewer(rel.Version, staged) {
		return errNotAllowed("no newer release than %s", d.cfg.Version)
	}
	if err := d.authorize(sender, actionUpdate); err != nil {
		return err
	}
	d.upd.mu.Lock()
	if d.upd.busy {
		d.upd.mu.Unlock()
		return errNotAllowed("an update check or install is already running")
	}
	d.upd.busy = true
	d.upd.state, d.upd.detail = updDownloading, ""
	d.upd.mu.Unlock()
	d.publishUpdate()
	go d.installUpdate(rel)
	return nil
}

// SetAutoCheck turns the daily check on or off.
func (u *updateIface) SetAutoCheck(sender dbus.Sender, on bool) *dbus.Error {
	d := u.d
	if err := d.authorize(sender, actionSettings); err != nil {
		return err
	}
	d.st.Update(func(s *state.Data) { s.UpdateAutoCheck = on })
	d.publishUpdate()
	return nil
}

func errFailed(err error) *dbus.Error {
	return dbus.NewError(errBase+"Failed", []interface{}{err.Error()})
}

// updateNewer: v is newer than what runs and than a staged rpm-ostree update.
func (d *Daemon) updateNewer(v, staged string) bool {
	return v != "" && update.Newer(v, d.cfg.Version) && (staged == "" || update.Newer(v, staged))
}

// updateValues are the Update properties.
func (d *Daemon) updateValues() map[string]interface{} {
	var auto bool
	var checked int64
	d.st.View(func(s state.Data) {
		auto = s.UpdateAutoCheck
		checked = s.UpdateChecked
	})
	u := &d.upd
	u.mu.Lock()
	defer u.mu.Unlock()
	return map[string]interface{}{
		"State":     u.state,
		"Detail":    u.detail,
		"Latest":    u.release.Version,
		"URL":       u.release.URL,
		"Available": d.updateNewer(u.release.Version, u.staged),
		"Manager":   u.inst.Manager,
		"AutoCheck": auto,
		"LastCheck": checked,
	}
}

func updateSpec(v map[string]interface{}) map[string]*prop.Prop {
	m := map[string]*prop.Prop{}
	for k, x := range v {
		m[k] = &prop.Prop{Value: x, Emit: prop.EmitTrue}
	}
	return m
}

func (d *Daemon) publishUpdate() {
	for k, v := range d.updateValues() {
		d.setProp(ifUpdate, k, v)
	}
}

// initUpdate runs before the export: the last release seen, the install
// type and an install left running (or finished) by an earlier acerd.
func (d *Daemon) initUpdate() {
	u := &d.upd
	u.client = update.New("acerd/" + d.cfg.Version)
	u.state = updIdle
	d.st.View(func(s state.Data) {
		if s.UpdateLatest != "" {
			u.release = update.Release{Version: s.UpdateLatest, Tag: "v" + s.UpdateLatest, URL: s.UpdateURL, Signed: true}
		}
	})
	if d.cfg.Session || d.cfg.UpdateDir == "" {
		return
	}
	u.inst = detectInstall()
	dir := d.cfg.UpdateDir
	p, ok := update.ReadPending(dir)
	if !ok {
		return
	}
	if code, ok := update.ReadStatus(dir); ok {
		if code == 0 && p.Manager == update.RPMOSTree && p.BootID != update.BootID() {
			update.Clean(dir, true) // booted into it
			return
		}
		d.finishUpdate(p, code)
		return
	}
	if unitRunning() {
		// the packages restarted acerd in the middle of their transaction
		u.busy, u.state, u.detail = true, updInstalling, p.Version
		go d.watchUpdate(p)
		return
	}
	update.Clean(dir, true)
	u.state, u.detail = updFailed, "the update was interrupted before the package manager finished"
}

// updateLoop checks once a day while AutoCheck is on (off by default: no
// network access unless the user asks). Development daemons only check on
// request.
func (d *Daemon) updateLoop(ctx context.Context) {
	if d.cfg.Session {
		return
	}
	t := time.NewTimer(updateFirst)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		var auto bool
		var checked int64
		d.st.View(func(s state.Data) {
			auto = s.UpdateAutoCheck
			checked = s.UpdateChecked
		})
		if auto && time.Since(time.Unix(checked, 0)) >= updateStale {
			if err := d.checkUpdate(ctx); err != nil {
				slog.Info("update check failed, trying again later", "err", err)
			}
		}
		t.Reset(updateEvery)
	}
}

var errBusy = errors.New("an update check or install is already running")

// checkUpdate asks GitHub for the newest release. Releases without a
// signed SHA256SUMS are never offered.
func (d *Daemon) checkUpdate(ctx context.Context) error {
	u := &d.upd
	u.mu.Lock()
	if u.busy {
		u.mu.Unlock()
		return errBusy
	}
	u.busy, u.lastCheck = true, time.Now()
	prev := u.state
	u.state = updChecking
	u.mu.Unlock()
	d.publishUpdate()

	r, err := u.client.Latest(ctx)

	u.mu.Lock()
	u.busy, u.state = false, prev
	if err == nil && r.Signed {
		u.release = r
	}
	u.mu.Unlock()
	if err == nil {
		d.st.Update(func(s *state.Data) {
			s.UpdateChecked = time.Now().Unix()
			if r.Signed {
				s.UpdateLatest, s.UpdateURL = r.Version, r.URL
			}
		})
		if !r.Signed {
			slog.Info("update: the latest release has no signed SHA256SUMS, not offered", "release", r.Version)
		} else if d.updateNewer(r.Version, "") {
			slog.Info("update available", "release", r.Version, "installed", d.cfg.Version)
		}
	}
	d.publishUpdate()
	return err
}

func (d *Daemon) setUpdate(st, detail string) {
	d.upd.mu.Lock()
	d.upd.state, d.upd.detail = st, detail
	d.upd.mu.Unlock()
	d.publishUpdate()
}

// endUpdate sets the final state and frees the updater.
func (d *Daemon) endUpdate(st, detail string) {
	d.upd.mu.Lock()
	d.upd.busy = false
	d.upd.mu.Unlock()
	d.setUpdate(st, detail)
}

func (d *Daemon) installUpdate(rel update.Release) {
	u := &d.upd
	fail := func(err error) {
		slog.Warn("update failed", "release", rel.Version, "err", err)
		update.Clean(d.cfg.UpdateDir, true)
		d.endUpdate(updFailed, err.Error())
	}
	inst := detectInstall() // packages may have changed since the start
	u.mu.Lock()
	u.inst = inst
	u.mu.Unlock()
	if inst.Manager == "" {
		fail(update.ErrNoManager)
		return
	}
	dir := d.cfg.UpdateDir
	if err := os.MkdirAll(dir, 0o755); err != nil {
		fail(err)
		return
	}
	update.Clean(dir, true)
	sums, err := u.client.Sums(d.ctx, rel)
	if err != nil {
		fail(err)
		return
	}
	files, err := update.Files(inst, rel.Version, sums)
	if err != nil {
		fail(err)
		return
	}
	var paths []string
	for i, f := range files {
		d.setUpdate(updDownloading, fmt.Sprintf("%d/%d", i+1, len(files)))
		p, err := u.client.Fetch(d.ctx, rel, f, sums[f], dir)
		if err != nil {
			fail(err)
			return
		}
		paths = append(paths, p)
	}
	argv := update.Command(inst, paths)
	p := update.Pending{Version: rel.Version, Manager: inst.Manager, BootID: update.BootID()}
	if err := update.Start(dir, p, argv); err != nil {
		fail(err)
		return
	}
	slog.Info("update: installing", "release", rel.Version, "unit", update.Unit, "cmd", argv)
	d.setUpdate(updInstalling, rel.Version)
	d.watchUpdate(p)
}

// watchUpdate waits for the package manager's exit status.
func (d *Daemon) watchUpdate(p update.Pending) {
	dir := d.cfg.UpdateDir
	t := time.NewTicker(updatePoll)
	defer t.Stop()
	for {
		select {
		case <-d.ctx.Done():
			return
		case <-t.C:
		}
		// the unit writes the status before it ends: read it first
		if code, ok := update.ReadStatus(dir); ok {
			d.finishUpdate(p, code)
			return
		}
		if !unitRunning() {
			if code, ok := update.ReadStatus(dir); ok {
				d.finishUpdate(p, code)
				return
			}
			update.Clean(dir, true)
			d.endUpdate(updFailed, "the package manager stopped without a result (journalctl -u "+update.Unit+")")
			return
		}
	}
}

func (d *Daemon) finishUpdate(p update.Pending, code int) {
	dir := d.cfg.UpdateDir
	switch {
	case code != 0:
		detail := fmt.Sprintf("%s exited with status %d", p.Manager, code)
		if tail := update.LogTail(dir, 6); tail != "" {
			detail += ":\n" + tail
		}
		slog.Warn("update failed", "release", p.Version, "detail", detail)
		update.Clean(dir, true)
		d.endUpdate(updFailed, detail)
	case p.Manager == update.RPMOSTree:
		// keep the record: a restarted acerd still knows until the reboot
		update.Clean(dir, false)
		d.upd.mu.Lock()
		d.upd.staged = p.Version
		d.upd.mu.Unlock()
		slog.Info("update staged, active after the next boot", "release", p.Version)
		d.endUpdate(updReboot, p.Version)
	default:
		update.Clean(dir, true)
		slog.Info("update installed", "release", p.Version)
		d.endUpdate(updDone, p.Version)
	}
}
