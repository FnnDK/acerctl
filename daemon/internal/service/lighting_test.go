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
}

func (l *recordingLights) Devices() []hw.LightDevice { return l.devices }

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

// TestLockedLighting: a locked device stays readable, SetLight on it answers
// NotAllowed with the reason, and the restore writes only the others.
func TestLockedLighting(t *testing.T) {
	keyboard := hw.LightDevice{ID: "keyboard", Effects: []string{"static"}, Readback: true}
	logo := hw.LightDevice{ID: "logo", Effects: []string{"static"}, Readback: true, Locked: true}
	red := hw.LightState{Effect: "static", Brightness: 100, Colors: []string{"#ff0000"}}
	blue := hw.LightState{Effect: "static", Brightness: 50, Colors: []string{"#0000ff"}}
	lights := &recordingLights{
		devices:  []hw.LightDevice{keyboard, logo},
		readback: map[string]hw.LightState{"keyboard": red, "logo": red},
	}
	stateStore := state.Load(filepath.Join(t.TempDir(), "state.json"))
	stateStore.Update(func(data *state.Data) {
		data.Lights = map[string]hw.LightState{"keyboard": blue, "logo": blue}
	})
	daemon := New(Config{}, &hw.Hardware{Lights: lights}, stateStore, scenarios.Load(filepath.Join(t.TempDir(), "scenarios.json")))

	daemon.restoreLights()
	err := (&lightingIface{daemon}).SetLight("", "logo", map[string]dbus.Variant{"brightness": dbus.MakeVariant(uint32(10))})
	if want := []string{"restore keyboard"}; !reflect.DeepEqual(lights.applied, want) {
		t.Errorf("applied %q, want %q: nothing on the locked logo", lights.applied, want)
	}
	if err == nil || err.Name != errBase+"NotAllowed" || err.Body[0] != hw.ErrLightingLocked.Error() {
		t.Errorf("SetLight: %v, want NotAllowed with ErrLightingLocked's text", err)
	}
	if got := daemon.lightStates()["logo"]["colors"].Value(); !reflect.DeepEqual(got, red.Colors) {
		t.Errorf("Devices shows colors %v, want the readback %v", got, red.Colors)
	}
}
