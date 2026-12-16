package service

import (
	"path/filepath"
	"reflect"
	"testing"

	"github.com/godbus/dbus/v5"

	"acerctl/daemon/internal/hw"
	"acerctl/daemon/internal/scenarios"
	"acerctl/daemon/internal/state"
)

// recordingLights reads back fixed states and records what was applied.
type recordingLights struct {
	devices  []hw.LightDevice
	readback map[string]hw.LightState
	applied  []string
	isLocked bool
}

func (l *recordingLights) Devices() []hw.LightDevice { return l.devices }
func (l *recordingLights) IsLocked() bool            { return l.isLocked }

func (l *recordingLights) Get(id string) (hw.LightState, error) {
	if state, ok := l.readback[id]; ok {
		return state, nil
	}
	return hw.LightState{}, hw.ErrNoReadback
}

func (l *recordingLights) Set(id string, state hw.LightState) error {
	l.applied = append(l.applied, "set "+id)
	return nil
}

func (l *recordingLights) Restore(id string, state hw.LightState) error {
	l.applied = append(l.applied, "restore "+id)
	return nil
}

// TestRestoreLights: a readable device already showing the remembered state
// is left alone, unless it needs waking (its readback cannot tell it went
// dark); the others are restored.
func TestRestoreLights(t *testing.T) {
	keyboard := hw.LightDevice{ID: "keyboard", Effects: []string{"static"}, Readback: true}
	lightBar := hw.LightDevice{ID: "lightbar", Effects: []string{"static"}, Readback: true, NeedsWake: true}
	logo := hw.LightDevice{ID: "logo", Effects: []string{"static"}, Readback: true}
	usbKeyboard := hw.LightDevice{ID: "usb", Effects: []string{"static"}}
	red := hw.LightState{Effect: "static", Brightness: 100, Colors: []string{"#ff0000"}}
	blue := hw.LightState{Effect: "static", Brightness: 100, Colors: []string{"#0000ff"}}

	lights := &recordingLights{
		devices:  []hw.LightDevice{keyboard, lightBar, logo, usbKeyboard},
		readback: map[string]hw.LightState{"keyboard": red, "lightbar": red, "logo": blue},
	}
	stateStore := state.Load(filepath.Join(t.TempDir(), "state.json"))
	stateStore.Update(func(data *state.Data) {
		data.Lights = map[string]hw.LightState{"keyboard": red, "lightbar": red, "logo": red, "usb": red}
	})
	daemon := New(Config{}, &hw.Hardware{Lights: lights}, stateStore, scenarios.Load(filepath.Join(t.TempDir(), "scenarios.json")))
	daemon.restoreLights()

	want := []string{"restore lightbar", "restore logo", "restore usb"}
	if !reflect.DeepEqual(lights.applied, want) {
		t.Errorf("applied %q, want %q", lights.applied, want)
	}
}

// TestLockedLighting: while the lighting is locked, the devices stay
// readable, SetLight answers NotAllowed with the reason, and the restore
// writes nothing.
func TestLockedLighting(t *testing.T) {
	keyboard := hw.LightDevice{ID: "keyboard", Effects: []string{"static"}, Readback: true}
	red := hw.LightState{Effect: "static", Brightness: 100, Colors: []string{"#ff0000"}}
	lights := &recordingLights{
		devices:  []hw.LightDevice{keyboard},
		readback: map[string]hw.LightState{"keyboard": red},
		isLocked: true,
	}
	stateStore := state.Load(filepath.Join(t.TempDir(), "state.json"))
	stateStore.Update(func(data *state.Data) {
		data.Lights = map[string]hw.LightState{"keyboard": {Effect: "static", Brightness: 50, Colors: []string{"#0000ff"}}}
	})
	daemon := New(Config{}, &hw.Hardware{Lights: lights}, stateStore, scenarios.Load(filepath.Join(t.TempDir(), "scenarios.json")))

	daemon.restoreLights()
	err := (&lightingIface{daemon}).SetLight("", "keyboard", map[string]dbus.Variant{"brightness": dbus.MakeVariant(uint32(10))})
	if len(lights.applied) > 0 {
		t.Errorf("applied %q while locked", lights.applied)
	}
	if err == nil || err.Name != errBase+"NotAllowed" || err.Body[0] != hw.ErrLightingLocked.Error() {
		t.Errorf("SetLight: %v, want NotAllowed with ErrLightingLocked's text", err)
	}
	if got := daemon.lightStates()["keyboard"]["colors"].Value(); !reflect.DeepEqual(got, red.Colors) {
		t.Errorf("Devices shows colors %v, want the readback %v", got, red.Colors)
	}
}
