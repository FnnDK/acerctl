package service

import (
	"errors"
	"log/slog"
	"reflect"

	"github.com/godbus/dbus/v5"

	"acerctl/daemon/internal/hw"
	"acerctl/daemon/internal/state"
)

// SetLight changes the effect of one lighting device. Only the given fields
// change (effect, speed, brightness, direction, colors); the rest is kept
// from the current state and fitted to the effect (hw.LightDevice.Normalize).
func (l *lightingIface) SetLight(sender dbus.Sender, id string, fields map[string]dbus.Variant) *dbus.Error {
	daemon := l.daemon
	if daemon.hw.Lights == nil {
		return newNotSupportedError("RGB lighting")
	}
	device, ok := daemon.lightDevice(id)
	if !ok {
		return newInvalidError("unknown lighting device %q (%v)", id, daemon.lightIDs())
	}
	if daemon.hw.Lights.IsLocked() {
		return newNotAllowedError("%v", hw.ErrLightingLocked)
	}
	if err := daemon.authorize(sender, actionControl); err != nil {
		return err
	}
	light, isKnown := daemon.lightState(device)
	if !isKnown {
		light = device.Default()
	}
	for fieldName, field := range fields {
		var isTypeCorrect bool
		switch fieldName {
		case "effect":
			light.Effect, isTypeCorrect = field.Value().(string)
		case "direction":
			light.Direction, isTypeCorrect = field.Value().(string)
		case "speed":
			light.Speed, isTypeCorrect = toUint32(field.Value())
		case "brightness":
			light.Brightness, isTypeCorrect = toUint32(field.Value())
		case "colors":
			light.Colors, isTypeCorrect = field.Value().([]string)
		default:
			return newInvalidError("unknown lighting field %q", fieldName)
		}
		if !isTypeCorrect {
			return newInvalidError("wrong type for %s: %s", fieldName, field.Signature())
		}
	}
	light, err := device.Normalize(light)
	if err != nil {
		return newInvalidError("%s: %v", id, err)
	}
	if err := daemon.hw.Lights.Set(id, light); err != nil {
		return newHardwareError(err)
	}
	daemon.stateStore.Update(func(data *state.Data) {
		if data.Lights == nil {
			data.Lights = map[string]hw.LightState{}
		}
		data.Lights[id] = light
	})
	daemon.refreshLights()
	return nil
}

func (d *Daemon) lightDevice(id string) (hw.LightDevice, bool) {
	for _, device := range d.hw.Lights.Devices() {
		if device.ID == id {
			return device, true
		}
	}
	return hw.LightDevice{}, false
}

func (d *Daemon) lightIDs() []string {
	var ids []string
	for _, device := range d.hw.Lights.Devices() {
		ids = append(ids, device.ID)
	}
	return ids
}

// lightState is what a device shows: its readback, or what the daemon last
// applied when it cannot be read. known is false when there is neither.
func (d *Daemon) lightState(device hw.LightDevice) (hw.LightState, bool) {
	if device.Readback {
		light, err := d.hw.Lights.Get(device.ID)
		if err == nil {
			return light, true
		}
		slog.Warn("lighting: read failed", "device", device.ID, "err", err)
	}
	light, ok := d.stateStore.LightsSnapshot()[device.ID]
	return light, ok
}

// lightStates is the Lighting.Devices property: id -> state, for the
// devices whose state is known.
func (d *Daemon) lightStates() map[string]map[string]dbus.Variant {
	out := map[string]map[string]dbus.Variant{}
	if d.hw.Lights == nil {
		return out
	}
	for _, device := range d.hw.Lights.Devices() {
		light, ok := d.lightState(device)
		if !ok {
			continue
		}
		lightVariants := map[string]dbus.Variant{
			"effect":     dbus.MakeVariant(light.Effect),
			"brightness": dbus.MakeVariant(light.Brightness),
			"readback":   dbus.MakeVariant(device.Readback),
		}
		if light.Speed > 0 {
			lightVariants["speed"] = dbus.MakeVariant(light.Speed)
		}
		if light.Direction != "" {
			lightVariants["direction"] = dbus.MakeVariant(light.Direction)
		}
		if len(light.Colors) > 0 {
			lightVariants["colors"] = dbus.MakeVariant(light.Colors)
		}
		out[device.ID] = lightVariants
	}
	return out
}

func (d *Daemon) refreshLights() { d.setProp(ifLighting, "Devices", d.lightStates()) }

// restoreLights reapplies the remembered effects: the PH16-71 firmware loses
// its lighting at boot and on resume, and a USB keyboard cannot tell. A
// readable device that already shows the remembered state is left alone,
// unless its readback cannot tell it went dark (NeedsWake). Nothing is
// written while the lighting is locked.
func (d *Daemon) restoreLights() {
	if d.hw.Lights == nil || d.hw.Lights.IsLocked() {
		return
	}
	saved := d.stateStore.LightsSnapshot()
	for _, device := range d.hw.Lights.Devices() {
		want, ok := saved[device.ID]
		if !ok {
			continue
		}
		want, err := device.Normalize(want)
		if err != nil {
			slog.Warn("lighting: ignoring a remembered state the device does not take", "device", device.ID, "err", err)
			continue
		}
		if device.Readback && !device.NeedsWake {
			if have, err := d.hw.Lights.Get(device.ID); err == nil && reflect.DeepEqual(have, want) {
				continue
			} else if err != nil && !errors.Is(err, hw.ErrNoReadback) {
				slog.Warn("lighting: read failed", "device", device.ID, "err", err)
			}
		}
		if err := d.hw.Lights.Restore(device.ID, want); err != nil {
			slog.Error("lighting: restore failed", "device", device.ID, "err", err)
			continue
		}
		slog.Info("lighting restored", "device", device.ID, "effect", want.Effect)
	}
	d.refreshLights()
}
