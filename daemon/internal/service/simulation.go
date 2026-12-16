package service

import (
	"github.com/godbus/dbus/v5"

	"acerctl/daemon/internal/hw"
)

// ifSimulation is exported only by a daemon started with --simulate: it does
// what the machine would do on its own, to check clients without it.
const ifSimulation = busName + ".Simulation"

type simulationIface struct{ daemon *Daemon }

// PressTurboKey presses the Turbo key: acer_wmi's profile change, then the
// WMI event, as on a Predator.
func (s *simulationIface) PressTurboKey(sender dbus.Sender) *dbus.Error {
	daemon := s.daemon
	if err := daemon.authorize(sender, actionControl); err != nil {
		return err
	}
	if err := daemon.hw.Simulator.PressTurboKey(); err != nil {
		return newNotSupportedError("Turbo key") // no thermal profiles
	}
	return nil
}

// SetPower plugs ("ac") or unplugs ("battery") the charger and sets the
// charge in percent.
func (s *simulationIface) SetPower(sender dbus.Sender, source string, percent uint32) *dbus.Error {
	daemon := s.daemon
	if source != "ac" && source != "battery" {
		return newInvalidError("power source %q: use ac or battery", source)
	}
	if percent > 100 {
		return newInvalidError("charge %d%%: use 0-100", percent)
	}
	if err := daemon.authorize(sender, actionControl); err != nil {
		return err
	}
	daemon.hw.Simulator.SetPower(hw.Power{Source: source, Percent: percent})
	daemon.refreshPower()
	return nil
}
