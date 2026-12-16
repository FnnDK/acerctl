package service

import (
	"log/slog"

	"github.com/godbus/dbus/v5"

	"acerctl/daemon/internal/rules"
	"acerctl/daemon/internal/state"
)

// ---- io.github.fnndk.Acerd1.System -----------------------------------------

type systemIface struct{ daemon *Daemon }

// Reload re-probes the kernel interfaces (after insmod or an update).
func (s *systemIface) Reload(sender dbus.Sender) *dbus.Error {
	daemon := s.daemon
	if err := daemon.authorize(sender, actionControl); err != nil {
		return err
	}
	if daemon.config.Reprobe == nil {
		return nil
	}
	daemon.hw = daemon.config.Reprobe()
	daemon.setProp(ifSystem, "Capabilities", toVariants(daemon.capabilities()))
	daemon.setProp(ifSystem, "TurboKey", daemon.turboKey())
	daemon.setProp(ifSystem, "Model", toVariants(daemon.hw.Model))
	daemon.readInitial()
	daemon.setProp(ifMode, "Current", daemon.current)
	daemon.setProp(ifSystem, "LcdOverdrive", daemon.isLCDOverdriveOn())
	daemon.refreshLights()
	daemon.refreshSetup()
	return nil
}

// SetSenseKey chooses what the Sense key does: "cycle" the thermal profile
// or "app" (the session agent opens the app on SenseKeyPressed).
func (s *systemIface) SetSenseKey(sender dbus.Sender, action string) *dbus.Error {
	daemon := s.daemon
	if !daemon.hw.SenseKey {
		return newNotSupportedError("Sense key")
	}
	if action != "app" && action != "cycle" {
		return newInvalidError("sense key action %q: use app or cycle", action)
	}
	if action == "cycle" && daemon.hw.Profiles == nil {
		return newNotSupportedError("cycling thermal profiles")
	}
	if err := daemon.authorize(sender, actionControl); err != nil {
		return err
	}
	daemon.stateStore.Update(func(data *state.Data) { data.SenseKey = action })
	daemon.setProp(ifSystem, "SenseKey", action)
	return nil
}

// SetLcdOverdrive turns the panel's overdrive on or off. The firmware keeps
// the setting, as it does USB charging, so it is neither restored at boot
// nor part of scenarios.
func (s *systemIface) SetLcdOverdrive(sender dbus.Sender, isOn bool) *dbus.Error {
	daemon := s.daemon
	if daemon.hw.Overdrive == nil {
		return newNotSupportedError("LCD overdrive")
	}
	if err := daemon.authorize(sender, actionSettings); err != nil {
		return err
	}
	if err := daemon.hw.Overdrive.SetOn(isOn); err != nil {
		return newHardwareError(err)
	}
	daemon.setProp(ifSystem, "LcdOverdrive", daemon.isLCDOverdriveOn())
	return nil
}

// senseKey is the effective action: the stored choice, else the flag; "app"
// on models without thermal profiles (nothing to cycle, e.g. the Aspire
// AG15-71P), as the key does in the original app.
func (d *Daemon) senseKey() string {
	var key string
	d.stateStore.View(func(data state.Data) { key = data.SenseKey })
	if key == "" {
		key = d.config.SenseKey
	}
	if key == "none" || (key == "cycle" && d.hw.Profiles == nil) {
		key = "app"
	}
	return key
}

// onSenseKey runs on every press: the signal always goes out (the session
// agent decides with SenseKey), the cycle only in "cycle" mode.
func (d *Daemon) onSenseKey() {
	action := d.senseKey()
	if err := d.conn.Emit(objectPath, ifSystem+".SenseKeyPressed", action); err != nil {
		slog.Warn("sense key: signal", "err", err)
	}
	if action != "cycle" {
		slog.Info("sense key", "action", action)
		return
	}
	if next, err := d.cycle(); err != nil {
		slog.Warn("sense key: cycle failed", "err", err)
	} else {
		slog.Info("sense key", "profile", next)
	}
}

// ---- io.github.fnndk.Acerd1.Mode -------------------------------------------

type modeIface struct{ daemon *Daemon }

func (m *modeIface) Set(sender dbus.Sender, profile string) *dbus.Error {
	daemon := m.daemon
	if daemon.hw.Profiles == nil {
		return newNotSupportedError("thermal profiles")
	}
	if err := daemon.authorize(sender, actionControl); err != nil {
		return err
	}
	if !rules.Contains(daemon.hw.Profiles.Supported(), profile) {
		return newNotSupportedError("profile " + profile)
	}
	daemon.mu.Lock()
	allowed, power := daemon.allowed, daemon.power
	daemon.mu.Unlock()
	if !rules.Contains(allowed, profile) {
		return newNotAllowedError("%s is not allowed on %s at %d%% (allowed: %v)", profile, power.Source, power.Percent, allowed)
	}
	if err := daemon.applyMode(profile, true); err != nil {
		return newHardwareError(err)
	}
	return nil
}

func (m *modeIface) Cycle(sender dbus.Sender) (string, *dbus.Error) {
	daemon := m.daemon
	if daemon.hw.Profiles == nil {
		return "", newNotSupportedError("thermal profiles")
	}
	if err := daemon.authorize(sender, actionControl); err != nil {
		return "", err
	}
	next, err := daemon.cycle()
	if err != nil {
		return "", newHardwareError(err)
	}
	return next, nil
}

// ---- io.github.fnndk.Acerd1.Fans -------------------------------------------

type fansIface struct{ daemon *Daemon }

func (f *fansIface) check(sender dbus.Sender, fan string) *dbus.Error {
	daemon := f.daemon
	if daemon.hw.Fans == nil || !daemon.hw.Fans.Controllable() {
		return newNotSupportedError("fan control")
	}
	if err := daemon.authorize(sender, actionControl); err != nil {
		return err
	}
	if fan != "all" && !rules.Contains(daemon.hw.Fans.IDs(), fan) {
		return newInvalidError("unknown fan %q (ids: %v, or all)", fan, daemon.hw.Fans.IDs())
	}
	return nil
}

func (f *fansIface) remember(fan string, applyChange func(*state.Fan)) {
	f.daemon.leaveScenario()
	ids := []string{fan}
	if fan == "all" {
		ids = f.daemon.hw.Fans.IDs()
	}
	f.daemon.stateStore.Update(func(data *state.Data) {
		if data.Fans == nil {
			data.Fans = map[string]state.Fan{}
		}
		for _, id := range ids {
			fanState := data.Fans[id]
			applyChange(&fanState)
			data.Fans[id] = fanState
		}
	})
}

func (f *fansIface) SetMode(sender dbus.Sender, fan, mode string) *dbus.Error {
	if err := f.check(sender, fan); err != nil {
		return err
	}
	switch mode {
	case "auto", "max", "manual":
	default:
		return newInvalidError("unknown fan mode %q (auto, max, manual)", mode)
	}
	if err := f.daemon.hw.Fans.SetMode(fan, mode); err != nil {
		return newHardwareError(err)
	}
	f.remember(fan, func(fanState *state.Fan) {
		fanState.Mode = mode
		if mode != "manual" {
			fanState.Speed = 0
		}
	})
	f.daemon.refreshFans(true)
	return nil
}

func (f *fansIface) SetSpeed(sender dbus.Sender, fan string, percent uint32) *dbus.Error {
	if err := f.check(sender, fan); err != nil {
		return err
	}
	ids := []string{fan}
	if fan == "all" {
		ids = f.daemon.hw.Fans.IDs()
	}
	for _, id := range ids {
		speedRange := f.daemon.hw.Fans.Range(id)
		if percent < speedRange.Min || percent > speedRange.Max {
			return newInvalidError("%d%% is outside the %s range %d-%d", percent, id, speedRange.Min, speedRange.Max)
		}
	}
	if err := f.daemon.hw.Fans.SetSpeed(fan, percent); err != nil {
		return newHardwareError(err)
	}
	f.remember(fan, func(fanState *state.Fan) { fanState.Mode = "manual"; fanState.Speed = percent })
	f.daemon.refreshFans(true)
	return nil
}

// ---- io.github.fnndk.Acerd1.Lighting ---------------------------------------

type lightingIface struct{ daemon *Daemon }

func (l *lightingIface) SetKeyboardTimeout(sender dbus.Sender, seconds uint32) *dbus.Error {
	daemon := l.daemon
	if daemon.hw.Keyboard == nil {
		return newNotSupportedError("keyboard backlight timeout")
	}
	if err := daemon.authorize(sender, actionControl); err != nil {
		return err
	}
	isListed := false
	for _, timeout := range daemon.hw.Keyboard.Timeouts() {
		isListed = isListed || timeout == seconds
	}
	if !isListed {
		return newInvalidError("timeout %d not in %v", seconds, daemon.hw.Keyboard.Timeouts())
	}
	if err := daemon.hw.Keyboard.SetTimeout(seconds); err != nil {
		return newHardwareError(err)
	}
	daemon.leaveScenario()
	daemon.setProp(ifLighting, "Keyboard", daemon.keyboardState())
	return nil
}

// ---- io.github.fnndk.Acerd1.Battery ----------------------------------------

type batteryIface struct{ daemon *Daemon }

func (b *batteryIface) SetChargeLimit(sender dbus.Sender, isEnabled bool) *dbus.Error {
	daemon := b.daemon
	if daemon.hw.BatteryCtl == nil || !daemon.hw.BatteryCtl.HasChargeLimit() {
		return newNotSupportedError("charge limit")
	}
	if err := daemon.authorize(sender, actionSettings); err != nil {
		return err
	}
	if err := daemon.hw.BatteryCtl.SetChargeLimit(isEnabled); err != nil {
		return newHardwareError(err)
	}
	daemon.setProp(ifBattery, "ChargeLimit", daemon.isChargeLimitOn())
	return nil
}

func (b *batteryIface) StartCalibration(sender dbus.Sender) *dbus.Error {
	return b.setCalibration(sender, true)
}

func (b *batteryIface) StopCalibration(sender dbus.Sender) *dbus.Error {
	return b.setCalibration(sender, false)
}

func (b *batteryIface) setCalibration(sender dbus.Sender, shouldCalibrate bool) *dbus.Error {
	daemon := b.daemon
	if daemon.hw.BatteryCtl == nil || !daemon.hw.BatteryCtl.HasCalibration() {
		return newNotSupportedError("battery calibration")
	}
	if err := daemon.authorize(sender, actionSettings); err != nil {
		return err
	}
	if shouldCalibrate && daemon.readPower().Source != "ac" {
		return newNotAllowedError("calibration needs the AC adapter connected")
	}
	if err := daemon.hw.BatteryCtl.SetCalibrating(shouldCalibrate); err != nil {
		return newHardwareError(err)
	}
	daemon.updateCalibrating()
	return nil
}

func (b *batteryIface) SetUsbCharging(sender dbus.Sender, percent uint32) *dbus.Error {
	daemon := b.daemon
	if daemon.hw.USB == nil {
		return newNotSupportedError("USB charging")
	}
	if err := daemon.authorize(sender, actionSettings); err != nil {
		return err
	}
	isListed := false
	for _, value := range daemon.hw.USB.Values() {
		isListed = isListed || value == percent
	}
	if !isListed {
		return newInvalidError("%d not in %v", percent, daemon.hw.USB.Values())
	}
	if err := daemon.hw.USB.Set(percent); err != nil {
		return newHardwareError(err)
	}
	daemon.setProp(ifBattery, "UsbCharging", daemon.usbCharging())
	return nil
}
