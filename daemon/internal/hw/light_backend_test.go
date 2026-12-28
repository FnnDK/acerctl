package hw

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// lightingRoot is a fixture tree with the given files, used as Root for the
// rest of the test.
func lightingRoot(t *testing.T, files map[string]string) {
	t.Helper()
	dir := t.TempDir()
	for path, contents := range files {
		full := filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(contents), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	Root = dir
	t.Cleanup(func() { Root = "" })
}

const (
	testExtras   = "sys/devices/platform/acer-wmi-extras/"
	testParam    = "sys/module/acer_wmi_extras/parameters/lighting_set"
	testHidraw   = "sys/class/hidraw/"
	testProduct  = "sys/class/dmi/id/product_name"
	usbKeyboardU = "DRIVER=hid-generic\nHID_ID=0003:000004F2:00000117\nHID_NAME=Chicony USB Keyboard\n"
)

func deviceIDs(lights Lighting) []string {
	var ids []string
	for _, device := range lights.Devices() {
		ids = append(ids, device.ID)
	}
	return ids
}

func TestProbeLightingDevices(t *testing.T) {
	cases := []struct {
		name   string
		files  map[string]string
		want   []string // nil: no Lighting
		locked []string // the read-only devices
	}{
		{"nothing found", map[string]string{testParam: "Y\n"}, nil, nil},
		{"keyboard, logo Set calls off", map[string]string{testParam: "N\n", testExtras + "kbd_rgb": "0 0 80 0 ffffff\n"}, []string{"keyboard"}, nil},
		{"keyboard, module without the parameter", map[string]string{testExtras + "kbd_rgb": "0 0 80 0 ffffff\n"}, []string{"keyboard"}, nil},
		{"4-zone keyboard and light bar", map[string]string{testParam: "N\n", testExtras + "kbd_rgb": "0 0 80 0 ffffff\n",
			testExtras + "kbd_rgb_zones": "ff0000 00ff00 0000ff ffffff\n", testExtras + "lightbar_rgb": "1 3 100 1 00a2ff\n"},
			[]string{"keyboard", "lightbar"}, nil},
		{"the logo takes the light bar target, locked", map[string]string{testParam: "N\n", testExtras + "kbd_rgb": "0 0 80 0 ffffff\n",
			testExtras + "lightbar_rgb": "1 0 0 0 000000\n", testExtras + "logo_rgb": "100 00a2ff\n"},
			[]string{"keyboard", "logo"}, []string{"logo"}},
		{"the logo with its Set calls on", map[string]string{testParam: "Y\n", testExtras + "kbd_rgb": "0 0 80 0 ffffff\n",
			testExtras + "lightbar_rgb": "1 0 0 0 000000\n", testExtras + "logo_rgb": "100 00a2ff\n"},
			[]string{"keyboard", "logo"}, nil},
		{"a USB keyboard replaces the firmware's keyboard target", map[string]string{testParam: "N\n",
			testExtras + "kbd_rgb": "0 0 0 0 000000\n", testExtras + "kbd_rgb_zones": "000000 000000 000000 000000\n",
			testExtras + "lightbar_rgb":          "1 3 100 1 00a2ff\n",
			testHidraw + "hidraw0/device/uevent": usbKeyboardU, testHidraw + "hidraw0/device/report_descriptor": "\x05\x01\x09\x06",
			testHidraw + "hidraw1/device/uevent": usbKeyboardU, testHidraw + "hidraw1/device/report_descriptor": "\x06\x02\xff\x09"},
			[]string{"keyboard", "lightbar"}, nil},
		{"the PH317-56's USB keyboard", map[string]string{testParam: "N\n", testProduct: "Predator PH317-56\n",
			testExtras + "kbd_rgb": "0 0 0 0 000000\n", testExtras + "lightbar_rgb": "1 3 100 1 00a2ff\n",
			testHidraw + "hidraw1/device/uevent": usbKeyboardU, testHidraw + "hidraw1/device/report_descriptor": "\x06\x02\xff\x09"},
			[]string{"keyboard", "lightbar"}, nil},
		{"another Helios 300's USB keyboard, commands unknown", map[string]string{testProduct: "Predator PH317-55\n",
			testExtras + "kbd_rgb": "0 0 0 0 000000\n", testExtras + "lightbar_rgb": "1 3 100 1 00a2ff\n",
			testHidraw + "hidraw1/device/uevent": usbKeyboardU, testHidraw + "hidraw1/device/report_descriptor": "\x06\x02\xff\x09"},
			[]string{"lightbar"}, nil},
		{"another Helios 300's USB keyboard alone", map[string]string{testProduct: "Predator PH315-55\n",
			testHidraw + "hidraw1/device/uevent": usbKeyboardU, testHidraw + "hidraw1/device/report_descriptor": "\x06\x02\xff\x09"},
			nil, nil},
		{"the PH16-71's USB keyboard", map[string]string{testProduct: "Predator PH16-71\n",
			testHidraw + "hidraw1/device/uevent": usbKeyboardU, testHidraw + "hidraw1/device/report_descriptor": "\x06\x02\xff\x09"},
			[]string{"keyboard"}, nil},
		{"another USB device on the same vendor page", map[string]string{testParam: "Y\n",
			testHidraw + "hidraw0/device/uevent": "HID_ID=0003:000004F2:00000118\n", testHidraw + "hidraw0/device/report_descriptor": "\x06\x02\xff"},
			nil, nil},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			lightingRoot(t, testCase.files)
			lights := probeLighting()
			if testCase.want == nil {
				if lights != nil {
					t.Fatalf("got devices %v, want none", deviceIDs(lights))
				}
				return
			}
			if lights == nil {
				t.Fatalf("got no lighting, want %v", testCase.want)
			}
			if got := deviceIDs(lights); !reflect.DeepEqual(got, testCase.want) {
				t.Errorf("got devices %v, want %v", got, testCase.want)
			}
			var locked []string
			for _, device := range lights.Devices() {
				if device.Locked {
					locked = append(locked, device.ID)
				}
			}
			if !reflect.DeepEqual(locked, testCase.locked) {
				t.Errorf("locked %v, want %v", locked, testCase.locked)
			}
		})
	}
}

func TestFindUSBKeyboardNode(t *testing.T) {
	lightingRoot(t, map[string]string{
		testHidraw + "hidraw2/device/uevent": usbKeyboardU, testHidraw + "hidraw2/device/report_descriptor": "\x05\x0c\x09",
		testHidraw + "hidraw3/device/uevent": "HID_ID=0003:000004f2:00000117\n", testHidraw + "hidraw3/device/report_descriptor": "\x06\x02\xff",
	})
	if got := findUSBKeyboard(); got != "/dev/hidraw3" {
		t.Errorf("got %q, want /dev/hidraw3", got)
	}
}

// recordECWrites makes the channel record its writes instead of making them.
func recordECWrites(channel *ecChannel) *[]string {
	var writes []string
	channel.writeAttr = func(path, value string) error {
		writes = append(writes, filepath.Base(path)+"="+value)
		return nil
	}
	return &writes
}

func TestECKeyboard(t *testing.T) {
	lightingRoot(t, map[string]string{
		testExtras + "kbd_rgb":       "0 7 80 0 123456\n",
		testExtras + "kbd_rgb_zones": "00a2ff 3d7bff 7a54ff b833ff\n",
	})
	keyboard := newECKeyboard(kbdZonesAttr)
	got, err := keyboard.get()
	if err != nil {
		t.Fatal(err)
	}
	want := LightState{Effect: "static", Brightness: 80, Colors: []string{"#00a2ff", "#3d7bff", "#7a54ff", "#b833ff"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("static readback: got %+v, want %+v", got, want)
	}

	writes := recordECWrites(keyboard)
	locked := realLights{backends: []lightBackend{keyboard}, locked: map[string]bool{"keyboard": true}}
	if err := locked.Set("keyboard", want); err != ErrLightingLocked || len(*writes) > 0 {
		t.Errorf("locked Set: %v and writes %q, want ErrLightingLocked and none", err, *writes)
	}
	lights := realLights{backends: []lightBackend{keyboard}}
	steps := []struct {
		state LightState
		want  []string
	}{
		{LightState{Effect: "wave", Speed: 5, Brightness: 100, Direction: "right"}, []string{"kbd_rgb=3 5 100 2 000000"}},
		{LightState{Effect: "breathing", Brightness: 40, Colors: []string{"#FF8000"}}, []string{"kbd_rgb=1 5 40 0 ff8000"}},
		{LightState{Effect: "static", Brightness: 60, Colors: []string{"#ff0000", "#00ff00", "#0000ff", "#ffffff"}},
			[]string{"kbd_rgb_zones=ff0000 00ff00 0000ff ffffff", "kbd_rgb=0 0 60 0 000000"}},
	}
	for _, step := range steps {
		*writes = nil
		if err := lights.Set("keyboard", step.state); err != nil {
			t.Fatalf("%+v: %v", step.state, err)
		}
		if !reflect.DeepEqual(*writes, step.want) {
			t.Errorf("%+v: wrote %q, want %q", step.state, *writes, step.want)
		}
	}
	if err := lights.Set("keyboard", LightState{Effect: "rainbow", Brightness: 50}); err == nil {
		t.Error("an effect of the USB keyboard was accepted")
	}
}

func TestECKeyboardReadbackOfEffects(t *testing.T) {
	cases := map[string]LightState{
		"3 9 100 1 000000\n": {Effect: "wave", Speed: 9, Brightness: 100, Direction: "left"},
		"4 2 50 2 ff0000\n":  {Effect: "shifting", Speed: 2, Brightness: 50, Direction: "right", Colors: []string{"#ff0000"}},
		"1 0 30 0 00ff00\n":  {Effect: "breathing", Speed: 5, Brightness: 30, Colors: []string{"#00ff00"}}, // speed 0: the default
	}
	for line, want := range cases {
		lightingRoot(t, map[string]string{testExtras + "kbd_rgb": line})
		got, err := newECKeyboard("").get()
		if err != nil {
			t.Errorf("%q: %v", line, err)
		} else if !reflect.DeepEqual(got, want) {
			t.Errorf("%q: got %+v, want %+v", line, got, want)
		}
	}
	lightingRoot(t, map[string]string{testExtras + "kbd_rgb": "9 0 30 0 00ff00\n"})
	if _, err := newECKeyboard("").get(); err == nil {
		t.Error("effect 9 was read as a known effect")
	}
}

func TestECLightBarWake(t *testing.T) {
	cases := []struct {
		name      string
		readback  string
		state     LightState
		isRestore bool
		want      []string
	}{
		{"lit, a change", "255 3 100 1 00a2ff\n", LightState{Effect: "static", Brightness: 100, Colors: []string{"#ff0000"}}, false,
			[]string{"lightbar_rgb=255 0 100 1 ff0000"}},
		{"dark: breathing first", "0 0 0 1 00a2ff\n", LightState{Effect: "static", Brightness: 100, Colors: []string{"#ff0000"}}, false,
			[]string{"lightbar_rgb=1 1 100 1 ff0000", "lightbar_rgb=255 0 100 1 ff0000"}},
		{"restore: breathing first, even when it reads lit", "255 3 100 1 ff0000\n", LightState{Effect: "static", Brightness: 100, Colors: []string{"#ff0000"}}, true,
			[]string{"lightbar_rgb=1 1 100 1 ff0000", "lightbar_rgb=255 0 100 1 ff0000"}},
		{"restore of a colourless effect wakes in white", "1 3 100 1 00a2ff\n", LightState{Effect: "neon", Speed: 4, Brightness: 80}, true,
			[]string{"lightbar_rgb=1 1 80 1 ffffff", "lightbar_rgb=2 4 80 1 000000"}},
		{"breathing needs no wake", "0 0 0 1 00a2ff\n", LightState{Effect: "breathing", Speed: 2, Brightness: 100, Colors: []string{"#00ff00"}}, true,
			[]string{"lightbar_rgb=1 2 100 1 00ff00"}},
		{"going dark needs no wake", "255 0 100 1 00a2ff\n", LightState{Effect: "static", Brightness: 0, Colors: []string{"#00a2ff"}}, true,
			[]string{"lightbar_rgb=255 0 0 1 00a2ff"}},
		{"wave takes a colour on the bar", "255 0 100 1 00a2ff\n", LightState{Effect: "wave", Speed: 5, Brightness: 100, Colors: []string{"#00ff00"}}, false,
			[]string{"lightbar_rgb=4 5 100 1 00ff00"}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			lightingRoot(t, map[string]string{testExtras + "lightbar_rgb": testCase.readback})
			lightBar := newECLightBar()
			writes := recordECWrites(lightBar)
			lights := realLights{backends: []lightBackend{lightBar}}
			apply := lights.Set
			if testCase.isRestore {
				apply = lights.Restore
			}
			if err := apply("lightbar", testCase.state); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(*writes, testCase.want) {
				t.Errorf("wrote %q, want %q", *writes, testCase.want)
			}
		})
	}
}

func TestECLightBarReadsStaticBackAsZero(t *testing.T) {
	lightingRoot(t, map[string]string{testExtras + "lightbar_rgb": "0 3 70 1 ff0000\n"})
	got, err := newECLightBar().get()
	want := LightState{Effect: "static", Brightness: 70, Colors: []string{"#ff0000"}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, %v; want %+v", got, err, want)
	}
}

func TestECLogo(t *testing.T) {
	lightingRoot(t, map[string]string{testExtras + "logo_rgb": "100 00a2ff\n"})
	got, err := ecLogo{}.get()
	want := LightState{Effect: "static", Brightness: 100, Colors: []string{"#00a2ff"}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, %v; want %+v", got, err, want)
	}
	lights := realLights{backends: []lightBackend{ecLogo{}}}
	if err := lights.Set("logo", LightState{Effect: "static", Brightness: 40, Colors: []string{"#ff00ff"}}); err != nil {
		t.Fatal(err)
	}
	if written, _ := os.ReadFile(filepath.Join(Root, testExtras+"logo_rgb")); string(written) != "40 ff00ff" {
		t.Errorf("wrote %q", written)
	}
}

func TestUSBKeyboardReports(t *testing.T) {
	cases := []struct {
		product string
		state   LightState
		want    []featureReport
	}{
		{"Predator PH16-71", LightState{Effect: "static", Brightness: 100, Colors: []string{"#ff0000"}}, []featureReport{
			{0xb1, 0, 0, 0, 0, 0, 0, 0x4e},
			{0x14, 0, 0, 0xff, 0, 0, 0, 0xec},
			{0x08, 0x02, 0x01, 0x05, 0x32, 0x01, 0x01, 0xbb},
		}},
		// speed 9 (fastest) is 1 on the wire; left is 2; wave has no colour;
		// 50 % is 25 of the controller's 50
		{"Predator PH16-71", LightState{Effect: "wave", Speed: 9, Brightness: 50, Direction: "left"}, []featureReport{
			{0xb1, 0, 0, 0, 0, 0, 0, 0x4e},
			{0x14, 0, 0, 0, 0, 0, 0, 0xeb},
			{0x08, 0x02, 0x03, 0x01, 0x19, 0x01, 0x02, 0xd5},
		}},
		// the three reports of the PH317-56 owner's capture, checksums included
		{"Predator PH317-56", LightState{Effect: "static", Brightness: 100, Colors: []string{"#ffffff"}}, []featureReport{
			{0x3a, 0, 0, 0, 0, 0, 0, 0xc5},
			{0x14, 0, 0x01, 0xff, 0xff, 0xff, 0, 0xed},
			{0x08, 0x04, 0x01, 0x05, 0x32, 0x02, 0, 0xb9},
		}},
		{"Predator PH317-56", LightState{Effect: "wave", Speed: 9, Brightness: 50, Direction: "left"}, []featureReport{
			{0x3a, 0, 0, 0, 0, 0, 0, 0xc5},
			{0x14, 0, 0x01, 0, 0, 0, 0, 0xea},
			{0x08, 0x04, 0x03, 0x01, 0x19, 0x02, 0x02, 0xd2},
		}},
	}
	for _, testCase := range cases {
		commands, isKnown := usbKeyboardCommandsFor(testCase.product)
		if !isKnown {
			t.Fatalf("%s: commands unknown", testCase.product)
		}
		var sent []featureReport
		keyboard := &usbKeyboard{node: "/dev/hidraw1", commands: commands, send: func(node string, reports []featureReport) error {
			sent = reports
			return nil
		}}
		state, err := keyboard.device().Normalize(testCase.state)
		if err != nil {
			t.Fatal(err)
		}
		if err := keyboard.set(state, false); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(sent, testCase.want) {
			t.Errorf("%s %+v: sent % x, want % x", testCase.product, testCase.state, sent, testCase.want)
		}
	}
	if _, err := (&usbKeyboard{}).get(); err != ErrNoReadback {
		t.Errorf("get: %v, want ErrNoReadback", err)
	}
	if _, err := ph317KeyboardDevice.Normalize(LightState{Effect: "fireball", Brightness: 50}); err == nil {
		t.Error("PH317-56: fireball accepted, want an error (not in the capture)")
	}
}

func TestHIDIOCSFeature(t *testing.T) {
	// linux/hidraw.h, x86_64: HIDIOCSFEATURE(9) = 0xc0094806
	if got := hidiocsfeature(9); got != 0xc0094806 {
		t.Errorf("got %#x", got)
	}
}
