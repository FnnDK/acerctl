package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/godbus/dbus/v5"

	"acerctl/daemon/internal/appsync"
	"acerctl/daemon/internal/rules"
	"acerctl/daemon/internal/scenarios"
	"acerctl/daemon/internal/state"
)

// ---- io.github.fnndk.Acerd1.Scenarios --------------------------------------

type scenariosIface struct{ daemon *Daemon }

func (s *scenariosIface) Apply(sender dbus.Sender, name string) *dbus.Error {
	daemon := s.daemon
	if err := daemon.authorize(sender, actionControl); err != nil {
		return err
	}
	scenario, ok := daemon.scenarioStore.Get(name)
	if !ok {
		return newInvalidError("no scenario named %q", name)
	}
	if err := scenario.Validate(daemon.limits()); err != nil { // the hardware may have changed
		return newInvalidError("%v", err)
	}
	daemon.syncMu.Lock()
	defer daemon.syncMu.Unlock()
	daemon.rememberRevert()
	if err := daemon.applyScenario(scenario, scenario.Name); err != nil {
		return newHardwareError(err)
	}
	slog.Info("scenario applied", "name", scenario.Name)
	return nil
}

// Deactivate leaves the active scenario and goes back to the setting from
// before it: App Sync's snapshot when App Sync applied it, else the setting
// from before the first scenario applied by hand. Without either (a scenario
// applied before this existed) only Active is cleared. With no active
// scenario it does nothing.
func (s *scenariosIface) Deactivate(sender dbus.Sender) *dbus.Error {
	daemon := s.daemon
	if err := daemon.authorize(sender, actionControl); err != nil {
		return err
	}
	daemon.syncMu.Lock()
	defer daemon.syncMu.Unlock()
	var data state.Data
	daemon.stateStore.View(func(stored state.Data) { data = stored })
	if data.Scenario == "" {
		return nil
	}
	var back *scenarios.Scenario
	switch {
	case data.SyncRevert != nil && data.Scenario == data.SyncApplied:
		// SyncApplied stays, so the app still running does not bring the
		// scenario back; it is cleared when the app exits.
		back = data.SyncRevert
		daemon.stateStore.Update(func(stored *state.Data) { stored.SyncRevert = nil })
	case data.ManualRevert != nil:
		back = data.ManualRevert
	}
	if back == nil {
		daemon.setActive("")
		daemon.stateStore.Update(func(stored *state.Data) { stored.ManualRevert = nil })
		slog.Info("scenario deactivated; nothing saved to go back to", "name", data.Scenario)
		return nil
	}
	err := daemon.applyScenario(*back, back.Name)
	if back.Name == "" {
		daemon.stateStore.Update(func(stored *state.Data) { stored.ManualRevert = nil })
	}
	slog.Info("scenario deactivated", "name", data.Scenario, "back_to", back.Name)
	if err != nil {
		return newHardwareError(err)
	}
	return nil
}

func (s *scenariosIface) Save(sender dbus.Sender, fields map[string]dbus.Variant) *dbus.Error {
	daemon := s.daemon
	if err := daemon.authorize(sender, actionControl); err != nil {
		return err
	}
	scenario, err := parseScenarioVariant(fields)
	if err != nil {
		return newInvalidError("%v", err)
	}
	if err := scenario.Validate(daemon.limits()); err != nil {
		return newInvalidError("%v", err)
	}
	if err := daemon.scenarioStore.Put(scenario); err != nil {
		return newHardwareError(err)
	}
	daemon.publishScenarioList()
	return nil
}

func (s *scenariosIface) Delete(sender dbus.Sender, name string) *dbus.Error {
	daemon := s.daemon
	if err := daemon.authorize(sender, actionControl); err != nil {
		return err
	}
	wasFound, err := daemon.scenarioStore.Delete(name)
	if err != nil {
		return newHardwareError(err)
	}
	if !wasFound {
		return newInvalidError("no scenario named %q", name)
	}
	var active string
	daemon.stateStore.View(func(data state.Data) { active = data.Scenario })
	if active == name {
		daemon.setActive("")
		daemon.stateStore.Update(func(data *state.Data) { data.ManualRevert = nil })
	}
	daemon.publishScenarioList()
	return nil
}

func (s *scenariosIface) SetAppSync(sender dbus.Sender, isEnabled bool) *dbus.Error {
	daemon := s.daemon
	if err := daemon.authorize(sender, actionControl); err != nil {
		return err
	}
	if err := daemon.setAppSync(isEnabled); err != nil {
		return newHardwareError(err)
	}
	daemon.stateStore.Update(func(data *state.Data) { data.AppSync = isEnabled })
	return nil
}

// ---- applying --------------------------------------------------------------

func (d *Daemon) limits() scenarios.Limits {
	limits := scenarios.Limits{FanRange: func(string) (uint32, uint32) { return 0, 0 }}
	if d.hw.Profiles != nil {
		limits.Profiles = d.hw.Profiles.Supported()
	}
	if d.hw.Fans != nil && d.hw.Fans.Controllable() {
		limits.FanIDs = d.hw.Fans.IDs()
		limits.FanRange = func(id string) (uint32, uint32) { fanRange := d.hw.Fans.Range(id); return fanRange.Min, fanRange.Max }
	}
	if d.hw.Keyboard != nil {
		limits.KbdTimeouts = d.hw.Keyboard.Timeouts()
	}
	return limits
}

// applyScenario writes the scenario into the remembered state (so source
// changes, resume and boot follow it), applies it and marks active as the
// active scenario. The caller holds syncMu.
func (d *Daemon) applyScenario(scenario scenarios.Scenario, active string) error {
	d.stateStore.Update(func(data *state.Data) {
		if scenario.ModeAC != "" {
			data.ModeAC = scenario.ModeAC
		}
		if scenario.ModeBattery != "" {
			data.ModeBattery = scenario.ModeBattery
		}
		for id, fan := range scenario.Fans {
			if data.Fans == nil {
				data.Fans = map[string]state.Fan{}
			}
			data.Fans[id] = state.Fan{Mode: fan.Mode, Speed: fan.Speed}
		}
	})
	var errs []error
	if d.hw.Profiles != nil && (scenario.ModeAC != "" || scenario.ModeBattery != "") {
		d.mu.Lock()
		allowed, current, source := d.allowed, d.current, d.power.Source
		d.mu.Unlock()
		if target := rules.Fallback(allowed, d.stateStore.ModeFor(source)); target != "" && target != current {
			if err := d.applyMode(target, false); err != nil {
				errs = append(errs, fmt.Errorf("profile %s: %w", target, err))
			}
		}
	}
	if len(scenario.Fans) > 0 && d.hw.Fans != nil && d.hw.Fans.Controllable() {
		for id, fan := range scenario.Fans {
			var err error
			if fan.Mode == "manual" {
				err = d.hw.Fans.SetSpeed(id, fan.Speed)
			} else {
				err = d.hw.Fans.SetMode(id, fan.Mode)
			}
			if err != nil {
				errs = append(errs, fmt.Errorf("fan %s: %w", id, err))
			}
		}
		d.refreshFans(true)
	}
	if scenario.KbdTimeout != nil && d.hw.Keyboard != nil {
		if current, err := d.hw.Keyboard.Timeout(); err != nil || current != *scenario.KbdTimeout {
			if err := d.hw.Keyboard.SetTimeout(*scenario.KbdTimeout); err != nil {
				errs = append(errs, fmt.Errorf("keyboard timeout: %w", err))
			}
		}
		d.setProp(ifLighting, "Keyboard", d.keyboardState())
	}
	d.setActive(active)
	return errors.Join(errs...)
}

// setActive marks the active scenario, as applied by hand: App Sync sets
// ActiveApp after it.
func (d *Daemon) setActive(name string) {
	d.stateStore.Update(func(data *state.Data) { data.Scenario = name })
	d.setProp(ifScenarios, "Active", name)
	d.setProp(ifScenarios, "ActiveApp", "")
}

// leaveScenario is called on every manual change of a setting a scenario
// holds: the scenario is no longer what the machine runs, and what ran
// before it is no longer something to go back to.
func (d *Daemon) leaveScenario() {
	var active string
	d.stateStore.View(func(data state.Data) { active = data.Scenario })
	if active != "" {
		slog.Info("scenario left by a manual change", "name", active)
		d.setActive("")
		d.stateStore.Update(func(data *state.Data) { data.ManualRevert = nil })
	}
}

// rememberRevert keeps, before a scenario is applied by hand, what
// Deactivate goes back to: the current setting, or App Sync's snapshot when
// App Sync's scenario runs. Going from one scenario to another keeps the
// setting from before the first. The caller holds syncMu.
func (d *Daemon) rememberRevert() {
	var data state.Data
	d.stateStore.View(func(stored state.Data) { data = stored })
	if data.Scenario != "" && data.ManualRevert != nil {
		return
	}
	previous := d.snapshot()
	previous.Name = ""
	if data.Scenario != "" && data.Scenario == data.SyncApplied && data.SyncRevert != nil {
		previous = *data.SyncRevert
	}
	d.stateStore.Update(func(stored *state.Data) { stored.ManualRevert = &previous })
}

// snapshot is the current setting as an unnamed scenario, named after the
// active scenario so that going back restores Active too.
func (d *Daemon) snapshot() scenarios.Scenario {
	var data state.Data
	d.stateStore.View(func(stored state.Data) { data = stored })
	d.mu.Lock()
	current, source := d.current, d.power.Source
	d.mu.Unlock()
	scenario := scenarios.Scenario{Name: data.Scenario, ModeAC: data.ModeAC, ModeBattery: data.ModeBattery}
	if source == "battery" && scenario.ModeBattery == "" {
		scenario.ModeBattery = current
	} else if source != "battery" && scenario.ModeAC == "" {
		scenario.ModeAC = current
	}
	if d.hw.Fans != nil && d.hw.Fans.Controllable() {
		if fanStates, err := d.hw.Fans.State(); err == nil {
			scenario.Fans = map[string]scenarios.Fan{}
			for id, fan := range fanStates {
				scenario.Fans[id] = scenarios.Fan{Mode: fan.Mode, Speed: fan.Speed}
			}
		}
	}
	if d.hw.Keyboard != nil {
		if timeout, err := d.hw.Keyboard.Timeout(); err == nil {
			scenario.KbdTimeout = &timeout
		}
	}
	return scenario
}

// ---- App Sync --------------------------------------------------------------

// setAppSync starts or stops the process watcher.
func (d *Daemon) setAppSync(isOn bool) error {
	d.syncMu.Lock()
	if isOn == (d.syncStop != nil) {
		d.syncMu.Unlock()
		return nil
	}
	if isOn {
		ctx, cancel := context.WithCancel(d.ctx)
		d.syncWatch = appsync.New(d.scenarioStore.ForApp, d.onAppSync)
		if err := d.syncWatch.Start(ctx); err != nil {
			cancel()
			d.syncWatch = nil
			d.syncMu.Unlock()
			return err
		}
		d.syncStop = cancel
		d.syncMu.Unlock()
		slog.Info("app sync on")
		d.setProp(ifScenarios, "AppSync", true)
		return nil
	}
	d.syncStop()
	d.syncStop, d.syncWatch = nil, nil
	d.revertAppSync()
	d.syncMu.Unlock()
	slog.Info("app sync off")
	d.setProp(ifScenarios, "AppSync", false)
	return nil
}

// onAppSync receives the scenario the running apps call for and the app
// entry that matched ("", "" when none).
func (d *Daemon) onAppSync(name, app string) {
	d.syncMu.Lock()
	defer d.syncMu.Unlock()
	if d.syncStop == nil { // turned off while this was queued
		return
	}
	if name == "" {
		d.revertAppSync()
		return
	}
	var data state.Data
	d.stateStore.View(func(stored state.Data) { data = stored })
	if name == data.SyncApplied { // another app of the same scenario is now the newest
		if data.Scenario == name {
			d.setProp(ifScenarios, "ActiveApp", app)
		}
		return // or the user took over (a manual change, Deactivate): leave it
	}
	scenario, ok := d.scenarioStore.Get(name)
	if !ok {
		return
	}
	if err := scenario.Validate(d.limits()); err != nil {
		slog.Warn("app sync: scenario no longer valid", "name", name, "err", err)
		return
	}
	var revert *scenarios.Scenario
	d.stateStore.View(func(stored state.Data) { revert = stored.SyncRevert })
	if revert == nil {
		previous := d.snapshot()
		d.stateStore.Update(func(stored *state.Data) { stored.SyncRevert = &previous })
	}
	if err := d.applyScenario(scenario, scenario.Name); err != nil {
		slog.Error("app sync: apply failed", "name", name, "err", err)
	}
	d.stateStore.Update(func(stored *state.Data) { stored.SyncApplied = scenario.Name })
	d.setProp(ifScenarios, "ActiveApp", app)
	slog.Info("app sync: scenario applied", "name", scenario.Name, "app", app)
}

// revertAppSync goes back to what ran before App Sync stepped in, unless the
// user changed something meanwhile. The caller holds syncMu.
func (d *Daemon) revertAppSync() {
	var data state.Data
	d.stateStore.View(func(stored state.Data) { data = stored })
	if data.SyncRevert == nil { // nothing held, or deactivated by hand
		if data.SyncApplied != "" {
			d.stateStore.Update(func(stored *state.Data) { stored.SyncApplied = "" })
		}
		return
	}
	if data.Scenario == data.SyncApplied {
		if err := d.applyScenario(*data.SyncRevert, data.SyncRevert.Name); err != nil {
			slog.Error("app sync: revert failed", "err", err)
		}
		slog.Info("app sync: reverted", "to", data.SyncRevert.Name)
	} else {
		slog.Info("app sync: settings changed by hand meanwhile; not reverting")
	}
	d.stateStore.Update(func(stored *state.Data) { stored.SyncRevert, stored.SyncApplied = nil, "" })
}

func (d *Daemon) publishScenarioList() {
	d.setProp(ifScenarios, "List", d.scenarioList())
	d.syncMu.Lock()
	if d.syncWatch != nil {
		d.syncWatch.Rescan()
	}
	d.syncMu.Unlock()
}

// ---- D-Bus conversion ------------------------------------------------------

func (d *Daemon) scenarioList() []map[string]dbus.Variant {
	out := []map[string]dbus.Variant{}
	for _, scenario := range d.scenarioStore.List() {
		out = append(out, toScenarioVariant(scenario))
	}
	return out
}

func toScenarioVariant(scenario scenarios.Scenario) map[string]dbus.Variant {
	fields := map[string]dbus.Variant{"name": dbus.MakeVariant(scenario.Name)}
	if scenario.ModeAC != "" {
		fields["mode_ac"] = dbus.MakeVariant(scenario.ModeAC)
	}
	if scenario.ModeBattery != "" {
		fields["mode_battery"] = dbus.MakeVariant(scenario.ModeBattery)
	}
	if len(scenario.Fans) > 0 {
		fans := map[string]map[string]dbus.Variant{}
		for id, fan := range scenario.Fans {
			fanFields := map[string]dbus.Variant{"mode": dbus.MakeVariant(fan.Mode)}
			if fan.Mode == "manual" {
				fanFields["speed"] = dbus.MakeVariant(fan.Speed)
			}
			fans[id] = fanFields
		}
		fields["fans"] = dbus.MakeVariant(fans)
	}
	if scenario.KbdTimeout != nil {
		fields["kbd_timeout_s"] = dbus.MakeVariant(*scenario.KbdTimeout)
	}
	fields["apps"] = dbus.MakeVariant(append([]string{}, scenario.Apps...))
	return fields
}

func parseScenarioVariant(fields map[string]dbus.Variant) (scenarios.Scenario, error) {
	var scenario scenarios.Scenario
	for key, value := range fields {
		var ok bool
		switch key {
		case "name":
			scenario.Name, ok = value.Value().(string)
		case "mode_ac":
			scenario.ModeAC, ok = value.Value().(string)
		case "mode_battery":
			scenario.ModeBattery, ok = value.Value().(string)
		case "kbd_timeout_s":
			var seconds uint32
			if seconds, ok = toUint32(value.Value()); ok {
				scenario.KbdTimeout = &seconds
			}
		case "apps":
			scenario.Apps, ok = value.Value().([]string)
		case "fans":
			scenario.Fans, ok = parseFansVariant(value.Value())
		default:
			return scenario, fmt.Errorf("unknown key %q", key)
		}
		if !ok {
			return scenario, fmt.Errorf("key %q has the wrong type %s", key, value.Signature())
		}
	}
	return scenario, nil
}

// parseFansVariant accepts a{sa{sv}} and also a{sv} holding a{sv} values.
func parseFansVariant(value interface{}) (map[string]scenarios.Fan, bool) {
	raw := map[string]map[string]dbus.Variant{}
	switch typed := value.(type) {
	case map[string]map[string]dbus.Variant:
		raw = typed
	case map[string]dbus.Variant:
		for id, inner := range typed {
			fanFields, ok := inner.Value().(map[string]dbus.Variant)
			if !ok {
				return nil, false
			}
			raw[id] = fanFields
		}
	default:
		return nil, false
	}
	out := map[string]scenarios.Fan{}
	for id, fanFields := range raw {
		var fan scenarios.Fan
		for key, field := range fanFields {
			var ok bool
			switch key {
			case "mode":
				fan.Mode, ok = field.Value().(string)
			case "speed":
				fan.Speed, ok = toUint32(field.Value())
			}
			if !ok {
				return nil, false
			}
		}
		out[id] = fan
	}
	return out, true
}

func toUint32(value interface{}) (uint32, bool) {
	switch number := value.(type) {
	case uint32:
		return number, true
	case int32:
		return uint32(number), number >= 0
	case uint16:
		return uint32(number), true
	case int16:
		return uint32(number), number >= 0
	case byte:
		return uint32(number), true
	case uint64:
		return uint32(number), number <= 1<<32-1
	case int64:
		return uint32(number), number >= 0 && number <= 1<<32-1
	}
	return 0, false
}

// startAppSync resumes App Sync at start-up when it was on; when it was off
// but a revert is pending (the daemon died mid-game), it reverts now.
func (d *Daemon) startAppSync() {
	var isOn, isPending bool
	d.stateStore.View(func(data state.Data) { isOn, isPending = data.AppSync, data.SyncRevert != nil })
	if isOn {
		if err := d.setAppSync(true); err != nil {
			slog.Warn("app sync: cannot start", "err", err)
		}
		return
	}
	if isPending {
		d.syncMu.Lock()
		d.revertAppSync()
		d.syncMu.Unlock()
	}
}
