package hw

import (
	"fmt"
	"log/slog"
)

// lightingSetParam is acer-wmi-extras' switch for the Set calls of the
// devices in untestedLightDevices.
const lightingSetParam = "/sys/module/acer_wmi_extras/parameters/lighting_set"

// untestedLightDevices are the devices whose Set format no hardware test
// has confirmed (§11): they stay read-only unless acer-wmi-extras is loaded
// with lighting_set=1. RaptorSense confirmed the keyboards' and the light
// bar's on a PH16-71 and an AN515-57; the lid logo's is from nekro-sense
// alone.
var untestedLightDevices = []string{"logo"}

// lightBackend drives one lighting device of the machine.
type lightBackend interface {
	device() LightDevice
	get() (LightState, error)
	// set applies a normalized state; isRestore is the boot or resume restore.
	set(state LightState, isRestore bool) error
}

// realLights is the Lighting of the machine: one backend per device.
// Locked devices are only read.
type realLights struct {
	backends []lightBackend
	locked   map[string]bool
}

func (l realLights) Devices() []LightDevice {
	devices := make([]LightDevice, len(l.backends))
	for i, backend := range l.backends {
		devices[i] = l.describe(backend)
	}
	return devices
}

func (l realLights) describe(backend lightBackend) LightDevice {
	device := backend.device()
	device.Locked = l.locked[device.ID]
	return device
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
	device := l.describe(backend)
	if device.Locked {
		return ErrLightingLocked
	}
	if state, err = device.Normalize(state); err != nil {
		return err
	}
	return backend.set(state, isRestore)
}

// probeLighting finds the lighting devices: the firmware's (acer-wmi-extras)
// and the USB keyboard. A USB keyboard means the keyboard target of the
// firmware is a store with no LEDs behind it (the PH16-71, §11), so it is
// left out; a USB keyboard whose commands are unknown (the Helios 300 other
// than the PH317-56) is left out too. Nil without devices; the untested
// devices are locked while lighting_set is off.
func probeLighting() Lighting {
	backends := ecLightBackends()
	if node := findUSBKeyboard(); node != "" {
		var others []lightBackend
		product, _ := readStr("/sys/class/dmi/id/product_name")
		if commands, isKnown := usbKeyboardCommandsFor(product); isKnown {
			others = append(others, newUSBKeyboard(node, commands))
		} else {
			slog.Warn("lighting: which commands this laptop's USB keyboard takes is unknown: keyboard left out", "product", product)
		}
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
	lights := realLights{backends: backends, locked: map[string]bool{}}
	if setting, _ := readStr(lightingSetParam); setting != "Y" {
		for _, id := range untestedLightDevices {
			lights.locked[id] = true
		}
	}
	var ids, lockedIDs []string
	for _, device := range lights.Devices() {
		ids = append(ids, device.ID)
		if device.Locked {
			lockedIDs = append(lockedIDs, device.ID)
		}
	}
	slog.Info("lighting", "devices", ids)
	if len(lockedIDs) > 0 {
		slog.Warn("lighting: read-only until a lighting test confirms their Set format "+
			"(acer_wmi_extras lighting_set=1, docs/firmware-wmi.md §11)", "devices", lockedIDs)
	}
	return lights
}
