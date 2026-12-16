package service

import (
	"github.com/godbus/dbus/v5"

	"acerctl/daemon/internal/hw"
)

// firmwareSwitch is a firmware setting that is only on or off, exposed on
// System as a property and a setter under polkit settings. The firmware
// keeps it, as it does USB charging, so it is neither restored at boot nor
// part of scenarios.
type firmwareSwitch struct {
	property string                       // System property; its setter is "Set" + property
	what     string                       // the setting, in errors
	backend  func(*hw.Hardware) hw.Switch // nil where the firmware has none
}

var (
	lcdOverdrive = firmwareSwitch{"LcdOverdrive", "LCD overdrive", func(hardware *hw.Hardware) hw.Switch { return hardware.Overdrive }}
	bootSound    = firmwareSwitch{"BootSound", "boot animation and sound", func(hardware *hw.Hardware) hw.Switch { return hardware.BootSound }}

	firmwareSwitches = []firmwareSwitch{lcdOverdrive, bootSound}
)

// SetLcdOverdrive turns the panel's overdrive on or off.
func (s *systemIface) SetLcdOverdrive(sender dbus.Sender, isOn bool) *dbus.Error {
	return s.daemon.setSwitch(sender, lcdOverdrive, isOn)
}

// SetBootSound turns the boot animation and sound on or off, from the next
// boot on.
func (s *systemIface) SetBootSound(sender dbus.Sender, isOn bool) *dbus.Error {
	return s.daemon.setSwitch(sender, bootSound, isOn)
}

func (d *Daemon) setSwitch(sender dbus.Sender, setting firmwareSwitch, isOn bool) *dbus.Error {
	backend := setting.backend(d.hw)
	if backend == nil {
		return newNotSupportedError(setting.what)
	}
	if err := d.authorize(sender, actionSettings); err != nil {
		return err
	}
	if err := backend.SetOn(isOn); err != nil {
		return newHardwareError(err)
	}
	d.setProp(ifSystem, setting.property, d.isSwitchOn(setting))
	return nil
}

// isSwitchOn reads one switch; false where the firmware has none.
func (d *Daemon) isSwitchOn(setting firmwareSwitch) bool {
	backend := setting.backend(d.hw)
	if backend == nil {
		return false
	}
	isOn, _ := backend.IsOn()
	return isOn
}

// refreshSwitches rereads every switch into its property.
func (d *Daemon) refreshSwitches() {
	for _, setting := range firmwareSwitches {
		d.setProp(ifSystem, setting.property, d.isSwitchOn(setting))
	}
}
