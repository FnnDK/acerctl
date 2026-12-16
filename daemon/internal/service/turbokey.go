package service

import (
	"log/slog"
	"time"

	"github.com/godbus/dbus/v5"

	"acerctl/daemon/internal/hw"
	"acerctl/daemon/internal/rules"
	"acerctl/daemon/internal/state"
)

// The Turbo key (the mode key of PredatorSense laptops) never reaches user
// space as a key: the firmware sends a WMI event that acer_wmi consumes,
// moving platform_profile itself (docs/firmware-wmi.md §14). acerd sees the
// WMI event through the WMI core's netlink copy and the profile change
// through poll(); a change that comes with an event is a press, and acerd
// puts its own choice on top of acer_wmi's.

// turboKeyWindow is how close a platform_profile change must follow a WMI
// event to be a Turbo key press. acer_wmi changes the profile inside its
// event handler and the netlink copy goes out right after, so both arrive
// within milliseconds; the window covers modeDebounce and scheduling.
const turboKeyWindow = time.Second

// followWMIEvents notes the time of each Acer WMI event. It runs apart from
// pollMode, which may be sleeping in its debounce when the event arrives.
// acer_wmi's profile change wakes pollMode through poll(); a backend without
// it (the simulator) gets pollMode to look now instead, rather than at its
// next tick.
func (d *Daemon) followWMIEvents(events <-chan struct{}) {
	_, canPoll := d.hw.Profiles.(hw.ProfileWatcher)
	for range events {
		slog.Debug("acer wmi event")
		d.mu.Lock()
		d.wmiEventAt = time.Now()
		d.mu.Unlock()
		if !canPoll {
			select {
			case d.modeCheck <- struct{}{}:
			default:
			}
		}
	}
}

// takeTurboKeyPress reports whether the platform_profile change being handled
// came with a WMI event, and uses the event up. A change of power source at
// the same time is not a press: the AC event goes through the same GUID, and
// some firmware changes the profile itself when the charger goes.
func (d *Daemon) takeTurboKeyPress() bool {
	power := d.readPower() // the uevent of a source change may not be in yet
	d.mu.Lock()
	defer d.mu.Unlock()
	eventAt := d.wmiEventAt
	d.wmiEventAt = time.Time{}
	return !eventAt.IsZero() && time.Since(eventAt) < turboKeyWindow &&
		time.Since(d.sourceChangedAt) > 2*turboKeyWindow && power.Source == d.power.Source
}

// hasTurboMode reports whether the firmware offers Turbo (performance).
func (d *Daemon) hasTurboMode() bool {
	return d.hw.Profiles != nil && rules.Contains(d.hw.Profiles.Supported(), "performance")
}

// turboKey is the effective action of the Turbo key: "turbo" (Turbo on and
// off) unless "cycle" was chosen; always "cycle" when the firmware has no
// Turbo.
func (d *Daemon) turboKey() string {
	if !d.hasTurboMode() {
		return "cycle"
	}
	var key string
	d.stateStore.View(func(data state.Data) { key = data.TurboKey })
	if key == "" {
		return "turbo"
	}
	return key
}

// isTurboKeySeen reports whether a press was recognised on this machine:
// nothing else tells that a laptop has the key (the ANV15-52 has the same
// WMI event and profiles, and no Turbo key).
func (d *Daemon) isTurboKeySeen() bool {
	var isSeen bool
	d.stateStore.View(func(data state.Data) { isSeen = data.TurboKeySeen })
	return isSeen && d.hw.WMIEvents != nil
}

// capabilities is System.Capabilities: what was probed, plus turbo_key once
// a press was seen.
func (d *Daemon) capabilities() map[string]interface{} {
	capabilities := d.hw.Capabilities()
	if d.isTurboKeySeen() {
		capabilities["turbo_key"] = true
	}
	return capabilities
}

// onTurboKey handles a press: acer_wmi already moved the profile from before
// to written (the next of its five choices, or its own Turbo toggle), and
// acerd applies its choice from before, with the power rules.
func (d *Daemon) onTurboKey(before, written string) {
	if !d.isTurboKeySeen() {
		d.stateStore.Update(func(data *state.Data) { data.TurboKeySeen = true })
		slog.Info("turbo key: first press seen on this machine")
		d.setProp(ifSystem, "Capabilities", toVariants(d.capabilities()))
	}
	action := d.turboKey()
	d.mu.Lock()
	power, allowed := d.power, d.allowed
	d.mu.Unlock()
	var target, refusal string
	if action == "turbo" {
		var back string
		d.stateStore.View(func(data state.Data) { back = data.ModeBeforeTurbo })
		target, refusal = rules.ToggleTurbo(before, back, power, allowed)
	} else {
		target = rules.Next(allowed, before)
	}
	if target == "" {
		slog.Warn("turbo key: no profile allowed now", "acer_wmi", written)
		return
	}
	if target == "performance" && before != "performance" {
		d.stateStore.Update(func(data *state.Data) { data.ModeBeforeTurbo = before })
	}
	slog.Info("turbo key", "action", action, "before", before, "acer_wmi", written, "applied", target, "refused", refusal)
	// A refused press changes nothing: it does not count as a choice.
	if err := d.applyMode(target, refusal == ""); err != nil {
		slog.Error("turbo key: apply failed", "profile", target, "err", err)
		return
	}
	if err := d.conn.Emit(objectPath, ifSystem+".TurboKeyPressed", action, target, refusal); err != nil {
		slog.Warn("turbo key: signal", "err", err)
	}
}

// SetTurboKey chooses what the Turbo key does: "turbo" (Turbo on, then back
// to the mode before) or "cycle" (the next allowed mode).
func (s *systemIface) SetTurboKey(sender dbus.Sender, action string) *dbus.Error {
	daemon := s.daemon
	if !daemon.isTurboKeySeen() {
		return newNotSupportedError("Turbo key") // until its first press
	}
	if action != "turbo" && action != "cycle" {
		return newInvalidError("turbo key action %q: use turbo or cycle", action)
	}
	if action == "turbo" && !daemon.hasTurboMode() {
		return newNotSupportedError("Turbo mode")
	}
	if err := daemon.authorize(sender, actionControl); err != nil {
		return err
	}
	daemon.stateStore.Update(func(data *state.Data) { data.TurboKey = action })
	daemon.setProp(ifSystem, "TurboKey", action)
	return nil
}
