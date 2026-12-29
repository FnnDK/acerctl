// Package service exports the io.github.fnndk.Acerd1 object on D-Bus and
// implements the daemon behaviour described in docs/api-dbus.md.
package service

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"os"
	"reflect"
	"sync"
	"sync/atomic"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/introspect"
	"github.com/godbus/dbus/v5/prop"

	"acerctl/daemon/internal/appsync"
	"acerctl/daemon/internal/hw"
	"acerctl/daemon/internal/monitor"
	"acerctl/daemon/internal/ppd"
	"acerctl/daemon/internal/rules"
	"acerctl/daemon/internal/scenarios"
	"acerctl/daemon/internal/state"
)

const (
	busName     = "io.github.fnndk.Acerd1"
	objectPath  = dbus.ObjectPath("/io/github/fnndk/Acerd1")
	ifSystem    = busName + ".System"
	ifMode      = busName + ".Mode"
	ifFans      = busName + ".Fans"
	ifMonitor   = busName + ".Monitor"
	ifLighting  = busName + ".Lighting"
	ifBattery   = busName + ".Battery"
	ifScenarios = busName + ".Scenarios"
	// ifUpdate: update.go

	// Refresh cadences. Reads of fans, keyboard, USB and battery control go
	// through WMI/SMM and cost 5-10 ms each, so they are spread out; AC and
	// charge come from power_supply and are free.
	powerEvery    = 2 * time.Second  // without uevents
	powerFallback = 30 * time.Second // with uevents
	fansEvery     = 5 * time.Second  // RPM only (EC read, ~0.2 ms)
	fansFullEvery = 60 * time.Second // mode and speed too (WMI, ~23 ms per fan): catches other writers
	slowEvery     = 30 * time.Second // keyboard, USB charging, LCD overdrive, charge limit, calibration, health
	modeFallback  = 10 * time.Second // re-read platform_profile even without a poll() event
	modeDebounce  = 150 * time.Millisecond
	settleTimeout = 2 * time.Second // how long tuned gets to write platform_profile
	sourceDelay   = 1500 * time.Millisecond
)

// Config is what main passes in.
type Config struct {
	Session  bool // use the session bus (development)
	NoPolkit bool // skip polkit checks (development)
	Version  string
	// Reprobe rebuilds the hardware view (System.Reload); nil when simulating.
	Reprobe func() *hw.Hardware
	// SenseKey is the default action on KEY_PROG1 until System.SetSenseKey
	// stores one: "cycle" the profile or "app" (the session agent opens the
	// app, as the original one does).
	SenseKey string
	// UpdateDir holds the downloaded packages and the record of an install
	// in progress; "" disables installing updates (tests).
	UpdateDir string
}

// Daemon is the exported object with its state.
type Daemon struct {
	config        Config
	hw            *hw.Hardware
	stateStore    *state.Store
	scenarioStore *scenarios.Store
	ctx           context.Context
	conn          *dbus.Conn
	properties    *prop.Properties
	ppd           atomic.Pointer[ppd.Client] // nil until a PPD is on the bus
	applyMu       sync.Mutex                 // one mode change at a time
	sampler       *monitor.Sampler

	mu           sync.Mutex
	power        hw.Power
	isPowerKnown bool
	current      string
	allowed      []string
	extras       []string
	ignoreSysfs  time.Time // until then, platform_profile changes are tuned's, not the user's
	isResuming   bool      // from PrepareForSleep(true) until onResume is done
	// Turbo key (turbokey.go): when the last Acer WMI event and the last
	// change of power source happened.
	wmiEventAt      time.Time
	sourceChangedAt time.Time

	modeCheck chan struct{} // has pollMode look at platform_profile now (followWMIEvents)

	subMu       sync.Mutex
	subscribers map[string]*subscriber

	fanMu    sync.Mutex
	fanModes map[string]hw.FanState // mode and speed from the last full read

	// syncMu serialises scenario application (D-Bus Apply and App Sync).
	syncMu    sync.Mutex
	syncStop  context.CancelFunc // App Sync watcher running when non-nil
	syncWatch *appsync.Watcher

	// inhibitMu guards the logind inhibitor held while the battery calibrates.
	inhibitMu               sync.Mutex
	calibrationInhibitor    *os.File
	hasLoggedInhibitFailure bool // logged once until the calibration ends

	updater updater // Update interface (update.go)
}

// New builds the daemon; Run connects it.
func New(config Config, hardware *hw.Hardware, stateStore *state.Store, scenarioStore *scenarios.Store) *Daemon {
	return &Daemon{config: config, hw: hardware, stateStore: stateStore, scenarioStore: scenarioStore, sampler: monitor.New(hardware),
		subscribers: map[string]*subscriber{}, modeCheck: make(chan struct{}, 1)}
}

// Run serves until ctx is done.
func (d *Daemon) Run(ctx context.Context) error {
	d.ctx = ctx
	var err error
	if d.config.Session {
		d.conn, err = dbus.ConnectSessionBus()
	} else {
		d.conn, err = dbus.ConnectSystemBus()
	}
	if err != nil {
		return fmt.Errorf("connect bus: %w", err)
	}
	defer func() {
		// A mode change in flight finishes on an open bus; later ones see
		// the cancelled context and stop before touching it.
		d.applyMu.Lock()
		d.conn.Close()
		d.applyMu.Unlock()
	}()

	reply, err := d.conn.RequestName(busName, dbus.NameFlagDoNotQueue)
	if err != nil {
		return fmt.Errorf("request name: %w", err)
	}
	if reply != dbus.RequestNameReplyPrimaryOwner {
		return fmt.Errorf("name %s already taken", busName)
	}
	d.ppd.Store(ppd.Connect(d.conn))
	// The PPD (power-profiles-daemon or tuned-ppd) is only mirrored onto
	// firmware profiles; without them it is left entirely to the desktop.
	// Subscribe before the export, so no change is missed once clients see us.
	if client := d.ppd.Load(); client != nil && d.hw.Profiles != nil {
		d.watchPPD(ctx, client)
	}

	// Listening before the export too: a Turbo key press right after it counts.
	if d.hw.WMIEvents != nil && d.hw.Profiles != nil {
		if events := d.hw.WMIEvents.Watch(ctx); events != nil {
			go d.followWMIEvents(events)
		}
	}

	d.readInitial()
	d.initUpdate()
	if err := d.export(); err != nil {
		return err
	}
	slog.Info("acerd ready", "bus", map[bool]string{true: "session", false: "system"}[d.config.Session],
		"version", d.config.Version)

	go d.refreshLoop(ctx)
	go d.pollMode(ctx)
	go d.watchNameOwners(ctx)
	go d.updateLoop(ctx)
	if !d.config.Session {
		go d.watchSleep(ctx)
	}
	if d.hw.SenseKey && d.config.Reprobe != nil && !d.config.Session {
		go hw.WatchSenseKey(ctx, d.onSenseKey)
	}
	d.restoreMode()
	d.restoreFans(true)
	d.restoreLights()
	d.startAppSync()
	d.updateCalibrating() // a restart in the middle of a calibration

	<-ctx.Done()
	d.stopAllSubscribers()
	_, _ = d.conn.ReleaseName(busName)
	return nil
}

// ---- export ----------------------------------------------------------------

func (d *Daemon) export() error {
	var active string
	d.stateStore.View(func(data state.Data) { active = data.Scenario })
	spec := prop.Map{
		ifSystem: {
			"Version":      {Value: d.config.Version, Emit: prop.EmitTrue},
			"Capabilities": {Value: toVariants(d.capabilities()), Emit: prop.EmitTrue},
			"Model":        {Value: toVariants(d.hw.Model), Emit: prop.EmitTrue},
			"SenseKey":     {Value: d.senseKey(), Emit: prop.EmitTrue},
			"TurboKey":     {Value: d.turboKey(), Emit: prop.EmitTrue},
			"Setup":        {Value: d.setupItems(), Emit: prop.EmitTrue},
		},
		ifMode: {
			"Current":        {Value: d.current, Emit: prop.EmitTrue},
			"PowerSource":    {Value: d.power.Source, Emit: prop.EmitTrue},
			"BatteryPercent": {Value: d.power.Percent, Emit: prop.EmitTrue},
			"Allowed":        {Value: ensureNonNil(d.allowed), Emit: prop.EmitTrue},
			"Extras":         {Value: ensureNonNil(d.extras), Emit: prop.EmitTrue},
			"PPD":            {Value: d.ppdProvider(), Emit: prop.EmitTrue},
		},
		ifFans: {
			"State": {Value: d.readFans(true), Emit: prop.EmitTrue},
		},
		ifLighting: {
			"Keyboard": {Value: d.keyboardState(), Emit: prop.EmitTrue},
			"Devices":  {Value: d.lightStates(), Emit: prop.EmitTrue},
		},
		ifBattery: {
			"ChargeLimit": {Value: d.isChargeLimitOn(), Emit: prop.EmitTrue},
			"Calibrating": {Value: d.isCalibrating(), Emit: prop.EmitTrue},
			"UsbCharging": {Value: d.usbCharging(), Emit: prop.EmitTrue},
			"Health":      {Value: d.health(), Emit: prop.EmitTrue},
		},
		ifScenarios: {
			"List":      {Value: d.scenarioList(), Emit: prop.EmitTrue},
			"Active":    {Value: active, Emit: prop.EmitTrue},
			"ActiveApp": {Value: "", Emit: prop.EmitTrue},    // set by App Sync
			"AppSync":   {Value: false, Emit: prop.EmitTrue}, // set when the watcher starts
		},
		ifUpdate: buildUpdateSpec(d.updateValues()),
	}
	for _, setting := range firmwareSwitches {
		spec[ifSystem][setting.property] = &prop.Prop{Value: d.isSwitchOn(setting), Emit: prop.EmitTrue}
	}
	var err error
	d.properties, err = prop.Export(d.conn, objectPath, spec)
	if err != nil {
		return fmt.Errorf("export properties: %w", err)
	}

	objects := map[string]interface{}{
		ifSystem:    &systemIface{d},
		ifMode:      &modeIface{d},
		ifFans:      &fansIface{d},
		ifMonitor:   &monitorIface{d},
		ifLighting:  &lightingIface{d},
		ifBattery:   &batteryIface{d},
		ifScenarios: &scenariosIface{d},
		ifUpdate:    &updateIface{d},
	}
	if d.hw.Simulator != nil {
		objects[ifSimulation] = &simulationIface{d}
	}
	node := &introspect.Node{Name: string(objectPath), Interfaces: []introspect.Interface{introspect.IntrospectData, prop.IntrospectData}}
	for name, object := range objects {
		if err := d.conn.Export(object, objectPath, name); err != nil {
			return fmt.Errorf("export %s: %w", name, err)
		}
		iface := introspect.Interface{Name: name, Methods: introspect.Methods(object), Properties: d.properties.Introspection(name)}
		switch name {
		case ifMonitor:
			iface.Signals = []introspect.Signal{{Name: "Sample", Args: []introspect.Arg{{Name: "sample", Type: "a{sv}"}}}}
		case ifSystem:
			iface.Signals = []introspect.Signal{{Name: "SenseKeyPressed", Args: []introspect.Arg{{Name: "action", Type: "s"}}},
				{Name: "TurboKeyPressed", Args: []introspect.Arg{{Name: "action", Type: "s"}, {Name: "mode", Type: "s"}, {Name: "refused", Type: "s"}}}}
		}
		node.Interfaces = append(node.Interfaces, iface)
	}
	return d.conn.Export(introspect.NewIntrospectable(node), objectPath, "org.freedesktop.DBus.Introspectable")
}

// setProp updates a property only when its value changed, so that
// PropertiesChanged is only emitted on real changes.
func (d *Daemon) setProp(iface, name string, value interface{}) {
	if d.properties == nil {
		return
	}
	if reflect.DeepEqual(d.properties.GetMust(iface, name), value) {
		return
	}
	d.properties.SetMust(iface, name, value)
}

// ---- state readers ---------------------------------------------------------

func (d *Daemon) readInitial() {
	d.refreshPower()
	if d.hw.Profiles != nil {
		if current, err := d.hw.Profiles.Current(); err == nil {
			d.current = current
		}
	}
	d.recompute()
}

func (d *Daemon) refreshLoop(ctx context.Context) {
	var events <-chan struct{}
	every := powerEvery
	if d.config.Reprobe != nil { // real hardware
		if events = hw.WatchPowerSupply(ctx); events != nil {
			every = powerFallback
		}
	}
	power := time.NewTicker(every)
	fans := time.NewTicker(fansEvery)
	fansFull := time.NewTicker(fansFullEvery)
	slow := time.NewTicker(slowEvery)
	defer power.Stop()
	defer fans.Stop()
	defer fansFull.Stop()
	defer slow.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case _, ok := <-events:
			if !ok {
				events = nil
				power.Reset(powerEvery)
				continue
			}
			d.refreshPower()
		case <-power.C:
			d.refreshPower()
		case <-fans.C:
			d.refreshFans(false)
		case <-fansFull.C:
			d.refreshFans(true)
		case <-slow.C:
			d.refreshSlow()
		}
	}
}

// refreshSlow re-reads the EC-backed settings; also called after a resume.
func (d *Daemon) refreshSlow() {
	d.setProp(ifLighting, "Keyboard", d.keyboardState())
	d.refreshLights()
	d.setProp(ifBattery, "ChargeLimit", d.isChargeLimitOn())
	d.updateCalibrating()
	d.setProp(ifBattery, "UsbCharging", d.usbCharging())
	d.refreshSwitches()
	d.setProp(ifBattery, "Health", d.health())
}

// pollMode checks platform_profile on sysfs notifications when the backend
// supports poll(), and on a slow timer otherwise / as a fallback.
func (d *Daemon) pollMode(ctx context.Context) {
	if d.hw.Profiles == nil {
		return
	}
	var events <-chan struct{}
	every := powerEvery
	if watcher, ok := d.hw.Profiles.(hw.ProfileWatcher); ok {
		events = watcher.Watch(ctx)
		every = modeFallback
	}
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			d.watchSysfsMode()
		case <-d.modeCheck:
			d.watchSysfsMode()
		case _, ok := <-events:
			if !ok {
				events = nil
				ticker.Reset(powerEvery)
				continue
			}
			d.watchSysfsMode()
		}
	}
}

func (d *Daemon) readPower() hw.Power {
	if d.hw.Battery == nil {
		return hw.Power{Source: "ac", Percent: 100}
	}
	power, err := d.hw.Battery.Power()
	if err != nil {
		return hw.Power{Source: "ac", Percent: 100}
	}
	return power
}

// refreshPower re-reads AC/battery, recomputes Allowed and reacts to a
// source change or to the current profile becoming forbidden.
func (d *Daemon) refreshPower() {
	power := d.readPower()
	d.mu.Lock()
	previous, wasKnown := d.power, d.isPowerKnown
	d.power, d.isPowerKnown = power, true
	d.mu.Unlock()
	d.setProp(ifMode, "PowerSource", power.Source)
	d.setProp(ifMode, "BatteryPercent", power.Percent)
	// acer-wmi-battery raises a power_supply uevent when health_mode changes
	// (GNOME/UPower included); its health_mode is a cached value, no WMI call.
	d.setProp(ifBattery, "ChargeLimit", d.isChargeLimitOn())
	d.recompute()
	if !wasKnown || d.hw.Profiles == nil {
		return
	}
	if previous.Source != power.Source {
		d.mu.Lock()
		d.sourceChangedAt = time.Now()
		d.mu.Unlock()
		slog.Info("power source changed", "from", previous.Source, "to", power.Source)
		go d.onSourceChange(power.Source)
		return
	}
	d.mu.Lock()
	current, allowed := d.current, d.allowed
	d.mu.Unlock()
	if current != "" && !rules.Contains(allowed, current) {
		if fallback := rules.Fallback(allowed, d.stateStore.ModeFor(power.Source)); fallback != "" && fallback != current {
			slog.Info("profile no longer allowed", "current", current, "fallback", fallback)
			if err := d.applyMode(fallback, false); err != nil {
				slog.Error("fallback failed", "err", err)
			}
		}
	}
}

func (d *Daemon) recompute() {
	if d.hw.Profiles == nil {
		return
	}
	d.mu.Lock()
	if d.hw.Profiles.FromProcessor() { // the rules by power source are Acer's
		d.allowed, d.extras = d.hw.Profiles.Supported(), nil
	} else {
		d.allowed, d.extras = rules.Allowed(d.hw.Profiles.Supported(), d.power)
	}
	allowed, extras := d.allowed, d.extras
	d.mu.Unlock()
	d.setProp(ifMode, "Allowed", ensureNonNil(allowed))
	d.setProp(ifMode, "Extras", ensureNonNil(extras))
}

func (d *Daemon) onSourceChange(source string) {
	time.Sleep(sourceDelay) // let tuned-ppd switch/restore its profile first
	d.mu.Lock()
	allowed := d.allowed
	d.mu.Unlock()
	target := rules.Fallback(allowed, d.stateStore.ModeFor(source))
	if target == "" {
		return
	}
	if err := d.applyMode(target, false); err != nil {
		slog.Error("apply profile after source change failed", "err", err)
	}
}

// restoreMode applies the remembered profile for the current source at
// startup; the unit orders the daemon after tuned so this wins.
func (d *Daemon) restoreMode() {
	if d.hw.Profiles == nil {
		return
	}
	d.mu.Lock()
	allowed, current, source := d.allowed, d.current, d.power.Source
	d.mu.Unlock()
	target := rules.Fallback(allowed, d.stateStore.ModeFor(source))
	if target == "" || target == current {
		return
	}
	slog.Info("restoring profile", "source", source, "profile", target, "was", current)
	if err := d.applyMode(target, false); err != nil {
		slog.Error("restore failed", "err", err)
	}
}

// watchSysfsMode detects platform_profile writes made by others.
func (d *Daemon) watchSysfsMode() {
	if d.hw.Profiles == nil {
		return
	}
	profile, err := d.hw.Profiles.Current()
	if err != nil {
		return // a concurrent WMI call from another process garbled the answer
	}
	d.mu.Lock()
	current, ignoreUntil, power, allowed, isResuming := d.current, d.ignoreSysfs, d.power, d.allowed, d.isResuming
	d.mu.Unlock()
	// The firmware puts platform_profile back to balanced on resume and tuned
	// follows; neither is the user's choice.
	if profile == current || isResuming || time.Now().Before(ignoreUntil) {
		return
	}
	// Garbled reads show up as values outside the firmware list or as a
	// value that is gone on the next read; only a stable, known value counts.
	if !rules.Contains(d.hw.Profiles.Supported(), profile) && !rules.Contains(platformProfileNames, profile) {
		return
	}
	time.Sleep(modeDebounce)
	if again, err := d.hw.Profiles.Current(); err != nil || again != profile {
		return
	}
	if d.takeTurboKeyPress() {
		d.onTurboKey(current, profile)
		return
	}
	resolved := rules.FromExternal(profile, power, allowed)
	slog.Info("external platform_profile write", "written", profile, "applied", resolved)
	if err := d.applyMode(resolved, true); err != nil {
		slog.Error("apply external profile failed", "err", err)
	}
}

// watchPPD turns profile changes made through the PPD (GNOME menu) into the
// best Acer mode for the current power source.
func (d *Daemon) watchPPD(ctx context.Context, client *ppd.Client) {
	changes, err := client.Watch()
	if err != nil {
		slog.Warn("cannot watch PPD", "err", err)
		return
	}
	go d.followPPD(ctx, client, changes)
}

// followPPD treats each signal only as "the PPD changed": what it acts on is
// the profile the PPD has when its turn comes, read under applyMu. Signals
// queued behind a slow tuned switch are old, and the daemon's own writes
// come back as signals too; replaying them made the daemon and the PPD
// switch each other forever (seen on 2026-11-22 after clicks queued behind a
// 15 s tuned switch). With the PPD read fresh, an echo or an old value finds
// the PPD already on the current mode and does nothing.
func (d *Daemon) followPPD(ctx context.Context, client *ppd.Client, changes <-chan string) {
	for {
		select {
		case <-ctx.Done():
			return
		case profile := <-changes:
			d.mu.Lock()
			if d.isResuming {
				d.mu.Unlock()
				slog.Info("PPD changed while resuming; ignored", "ppd", profile)
				continue
			}
			if profile != rules.NearestPPD(d.current) {
				d.ignoreSysfs = time.Now().Add(settleTimeout + time.Second)
			}
			d.mu.Unlock()
			time.Sleep(time.Second) // tuned writes platform_profile; let it finish
			if ctx.Err() != nil {
				return
			}
			if err := d.syncFromPPD(client); err != nil {
				slog.Error("apply PPD-derived profile failed", "err", err)
			}
		}
	}
}

// syncFromPPD moves the mode to the PPD's current profile when the two
// disagree, the PPD being the side that changed.
func (d *Daemon) syncFromPPD(client *ppd.Client) error {
	d.applyMu.Lock()
	defer d.applyMu.Unlock()
	if d.ctx.Err() != nil {
		return nil
	}
	profile, err := client.Active()
	if err != nil {
		return fmt.Errorf("read PPD profile: %w", err)
	}
	d.mu.Lock()
	current, power, allowed, isResuming := d.current, d.power, d.allowed, d.isResuming
	d.mu.Unlock()
	if isResuming || profile == rules.NearestPPD(current) {
		return nil
	}
	mode := rules.FromPPD(profile, power, allowed)
	slog.Info("PPD profile changed elsewhere", "ppd", profile, "mode", mode)
	return d.applyModeFrom(mode, true, profile)
}

// ppdProvider is Mode.PPD: who the mode is kept in sync with, "" when nobody.
func (d *Daemon) ppdProvider() string {
	if client := d.ppd.Load(); client != nil && d.hw.Profiles != nil {
		return client.Provider
	}
	return ""
}

// ppdAppeared connects to a PPD that took its bus name after startup
// (tuned-ppd can start in the same instant as the daemon at boot) and moves
// it to the current mode, as a start with the PPD present would have done.
func (d *Daemon) ppdAppeared(ctx context.Context) {
	if d.hw.Profiles == nil {
		return
	}
	if d.ppd.Load() != nil {
		// a restart: the client talks to the well-known name, only the owner changed
		d.setProp(ifMode, "PPD", ppd.ProviderName(d.conn))
		return
	}
	client := ppd.Connect(d.conn)
	if client == nil || !d.ppd.CompareAndSwap(nil, client) {
		return
	}
	d.setProp(ifMode, "PPD", client.Provider)
	d.watchPPD(ctx, client)
	// Read the mode under applyMu: a desktop change that got there first
	// must not be undone by the stale value.
	d.applyMu.Lock()
	defer d.applyMu.Unlock()
	d.mu.Lock()
	current := d.current
	d.mu.Unlock()
	if current == "" || ctx.Err() != nil {
		return
	}
	if err := d.applyModeLocked(current, false); err != nil {
		slog.Error("sync with the new PPD failed", "err", err)
	}
}

// applyMode is the single writer of platform_profile: it first moves the
// PPD to the nearest profile (the tuned write that follows is ignored), then
// writes the real mode, then remembers it per source when asked.
func (d *Daemon) applyMode(profile string, shouldRemember bool) error {
	d.applyMu.Lock()
	defer d.applyMu.Unlock()
	if d.ctx.Err() != nil {
		return fmt.Errorf("shutting down")
	}
	return d.applyModeLocked(profile, shouldRemember)
}

// applyModeLocked is applyMode with applyMu held.
func (d *Daemon) applyModeLocked(profile string, shouldRemember bool) error {
	return d.applyModeFrom(profile, shouldRemember, "")
}

// applyModeFrom is applyModeLocked for a mode derived from the PPD profile
// ppdSaw ("" when the change did not come from the PPD). The PPD is then
// moved only while it still shows ppdSaw: had the desktop picked again in
// the meantime, writing the nearest profile would undo the newer choice,
// which followPPD applies on its next round instead.
func (d *Daemon) applyModeFrom(profile string, shouldRemember bool, ppdSaw string) error {
	if d.hw.Profiles == nil {
		return fmt.Errorf("no thermal profiles on this machine")
	}
	if client := d.ppd.Load(); client != nil {
		target := rules.NearestPPD(profile)
		if current, err := client.Active(); err == nil && current != target && (ppdSaw == "" || current == ppdSaw) {
			d.mu.Lock()
			d.ignoreSysfs = time.Now().Add(settleTimeout + time.Second)
			d.mu.Unlock()
			if err := client.Set(target); err != nil {
				slog.Warn("PPD set failed", "profile", target, "err", err)
			} else {
				d.waitSysfsSettle()
			}
		}
	}
	if err := d.hw.Profiles.Set(profile); err != nil {
		return err
	}
	d.mu.Lock()
	d.current = profile
	source := d.power.Source
	d.mu.Unlock()
	d.setProp(ifMode, "Current", profile)
	if shouldRemember {
		d.leaveScenario()
		d.stateStore.Update(func(data *state.Data) {
			if source == "battery" {
				data.ModeBattery = profile
			} else {
				data.ModeAC = profile
				if profile != "performance" {
					data.ModeBeforeTurbo = profile
				}
			}
		})
	}
	return nil
}

// waitSysfsSettle waits for tuned to write platform_profile after a PPD
// change, up to settleTimeout.
func (d *Daemon) waitSysfsSettle() {
	start, _ := d.hw.Profiles.Current()
	deadline := time.Now().Add(settleTimeout)
	for time.Now().Before(deadline) {
		time.Sleep(100 * time.Millisecond)
		if profile, _ := d.hw.Profiles.Current(); profile != start {
			time.Sleep(200 * time.Millisecond)
			return
		}
	}
}

// cycle is Mode.Cycle without authorization (used by the Sense key).
func (d *Daemon) cycle() (string, error) {
	d.mu.Lock()
	next := rules.Next(d.allowed, d.current)
	d.mu.Unlock()
	if next == "" {
		return "", fmt.Errorf("no profile allowed now")
	}
	return next, d.applyMode(next, true)
}

// ---- property values -------------------------------------------------------

// readFans builds Fans.State. A full read also re-reads mode and speed,
// which cost WMI calls; otherwise only the RPM is read and mode/speed come
// from the last full read (writes and resume always do a full read).
func (d *Daemon) readFans(isFull bool) map[string]map[string]dbus.Variant {
	out := map[string]map[string]dbus.Variant{}
	if d.hw.Fans == nil {
		return out
	}
	d.fanMu.Lock()
	defer d.fanMu.Unlock()
	if isFull || d.fanModes == nil {
		states, err := d.hw.Fans.State()
		if err != nil {
			return out
		}
		d.fanModes = states
	} else if rpm, err := d.hw.Fans.RPM(); err == nil {
		for id, rpmValue := range rpm {
			fan := d.fanModes[id]
			fan.RPM = rpmValue
			d.fanModes[id] = fan
		}
	}
	for id, fan := range d.fanModes {
		out[id] = map[string]dbus.Variant{
			"rpm":   dbus.MakeVariant(fan.RPM),
			"mode":  dbus.MakeVariant(fan.Mode),
			"speed": dbus.MakeVariant(fan.Speed),
		}
	}
	return out
}

func (d *Daemon) refreshFans(isFull bool) { d.setProp(ifFans, "State", d.readFans(isFull)) }

func (d *Daemon) keyboardState() map[string]dbus.Variant {
	out := map[string]dbus.Variant{}
	if d.hw.Keyboard == nil {
		return out
	}
	if isOn, err := d.hw.Keyboard.On(); err == nil {
		out["on"] = dbus.MakeVariant(isOn)
	}
	if timeout, err := d.hw.Keyboard.Timeout(); err == nil {
		out["timeout_s"] = dbus.MakeVariant(timeout)
	}
	return out
}

func (d *Daemon) isChargeLimitOn() bool {
	if d.hw.BatteryCtl == nil {
		return false
	}
	isLimited, _ := d.hw.BatteryCtl.ChargeLimit()
	return isLimited
}

func (d *Daemon) isCalibrating() bool {
	if d.hw.BatteryCtl == nil {
		return false
	}
	isCalibrating, _ := d.hw.BatteryCtl.Calibrating()
	return isCalibrating
}

func (d *Daemon) usbCharging() uint32 {
	if d.hw.USB == nil {
		return 0
	}
	percent, _ := d.hw.USB.Get()
	return percent
}

func (d *Daemon) health() map[string]dbus.Variant {
	out := map[string]dbus.Variant{}
	if d.hw.Battery == nil {
		return out
	}
	health, err := d.hw.Battery.Health()
	if err != nil {
		return out
	}
	out["cycles"] = dbus.MakeVariant(health.Cycles)
	out["full"] = dbus.MakeVariant(health.Full)
	out["design"] = dbus.MakeVariant(health.Design)
	if health.Design > 0 {
		out["health_pct"] = dbus.MakeVariant(uint32(health.Full * 100 / health.Design))
	}
	out["status"] = dbus.MakeVariant(health.Status)
	out["voltage"] = dbus.MakeVariant(health.Voltage)
	out["current"] = dbus.MakeVariant(health.Current)
	if !math.IsNaN(health.Temp) {
		out["temp"] = dbus.MakeVariant(health.Temp)
	}
	return out
}

// platformProfileNames are the values the kernel can hold; a write of
// performance (Turbo) on a model without it is still a real external write.
var platformProfileNames = []string{"low-power", "quiet", "balanced", "balanced-performance", "performance"}

// ---- helpers ---------------------------------------------------------------

// toVariants converts a nested map into a{sv}, recursing into sub-maps.
func toVariants(values map[string]interface{}) map[string]dbus.Variant {
	out := map[string]dbus.Variant{}
	for key, value := range values {
		if sub, ok := value.(map[string]interface{}); ok {
			out[key] = dbus.MakeVariant(toVariants(sub))
			continue
		}
		out[key] = dbus.MakeVariant(value)
	}
	return out
}

func ensureNonNil(items []string) []string {
	if items == nil {
		return []string{}
	}
	return items
}
