package hw

import (
	"fmt"
	"log/slog"
)

// lightingSetParam is acer-wmi-extras' switch for the lighting Set calls.
// It also gates the USB keyboard, so a machine has one switch: no Set
// format has been tested on a machine by this project yet, so lighting
// stays off until a reversible test on the machine turns it on.
const lightingSetParam = "/sys/module/acer_wmi_extras/parameters/lighting_set"

// lightBackend drives one lighting device of the machine.
type lightBackend interface {
	device() LightDevice
	get() (LightState, error)
	// set applies a normalized state; isRestore is the boot or resume restore.
	set(state LightState, isRestore bool) error
}

// realLights is the Lighting of the machine: one backend per device.
// While locked (lighting_set off) the devices are only read.
type realLights struct {
	backends []lightBackend
	isLocked bool
}

func (l realLights) IsLocked() bool { return l.isLocked }

func (l realLights) Devices() []LightDevice {
	devices := make([]LightDevice, len(l.backends))
	for i, backend := range l.backends {
		devices[i] = backend.device()
	}
	return devices
}

func (l realLights) backend(id string) (lightBackend, error) {
	for _, backend := range l.backends {
		if backend.device().ID == id {
			return backend, nil
		}
	}
	return nil, fmt.Errorf("unknown lighting device %q", id)
}

func (l realLights) Get(id string) (LightState, error) {
	backend, err := l.backend(id)
	if err != nil {
		return LightState{}, err
	}
	return backend.get()
}

func (l realLights) Set(id string, state LightState) error     { return l.apply(id, state, false) }
func (l realLights) Restore(id string, state LightState) error { return l.apply(id, state, true) }

func (l realLights) apply(id string, state LightState, isRestore bool) error {
	backend, err := l.backend(id)
	if err != nil {
		return err
	}
	if l.isLocked {
		return ErrLightingLocked
	}
	if state, err = backend.device().Normalize(state); err != nil {
		return err
	}
	return backend.set(state, isRestore)
}

// probeLighting finds the lighting devices: the firmware's (acer-wmi-extras)
// and the USB keyboard. A USB keyboard means the keyboard target of the
// firmware is a store with no LEDs behind it (the PH16-71, §11), so it is
// left out. Nil without devices; locked while lighting_set is off.
func probeLighting() Lighting {
	backends := ecLightBackends()
	if node := findUSBKeyboard(); node != "" {
		others := []lightBackend{newUSBKeyboard(node)}
		for _, backend := range backends {
			if backend.device().ID != "keyboard" {
				others = append(others, backend)
			}
		}
		backends = others
	}
	if len(backends) == 0 {
		return nil
	}
	setting, _ := readStr(lightingSetParam)
	lights := realLights{backends: backends, isLocked: setting != "Y"}
	var ids []string
	for _, device := range lights.Devices() {
		ids = append(ids, device.ID)
	}
	if lights.isLocked {
		slog.Warn("lighting found, read-only until a reversible test on this machine validates its Set calls "+
			"(acer_wmi_extras lighting_set=1, docs/firmware-wmi.md §11)", "devices", ids)
	} else {
		slog.Info("lighting", "devices", ids)
	}
	return lights
}
