package devicetest

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"

	"acerctl/daemon/client"
)

// fakeLaptop answers like acerd on a laptop with every feature. The knobs
// break one thing each.
type fakeLaptop struct {
	mu         sync.Mutex
	properties map[string]interface{} // "Interface.Name" -> plain value
	calls      []string               // every write, in order
	modes      map[string]string      // acerd's mode for each power source

	hasStuckFan     bool // the fan ignores acerd
	hasLosingMode   bool // the firmware goes back to balanced
	hasDeafSwitches bool // USB charging does not keep its value
	refusal         *client.Error
	refusedMethod   string
	keyPresses      chan struct{}
	chargingCurrent int32 // while it charges; the one at the limit is 0
	isLimitDead     bool  // it charges past the limit
	saysCharging    bool  // the status does not change at the limit, only the current
	isGPUAwake      bool
	isGPUStuck      bool // it sleeps through every attempt to wake it
}

func newFakeLaptop() *fakeLaptop {
	light := map[string]interface{}{"effect": "breathing", "brightness": uint32(70), "speed": uint32(3), "colors": []string{"#00a2ff"}, "readback": true}
	return &fakeLaptop{
		modes:      map[string]string{"battery": "balanced"},
		keyPresses: make(chan struct{}, 1), chargingCurrent: 2400,
		properties: map[string]interface{}{
			client.IfSystem + ".Capabilities": map[string]interface{}{
				"profiles":      []string{"low-power", "quiet", "balanced", "performance"},
				"fans":          map[string]interface{}{"ids": []string{"cpu"}, "range": map[string][]interface{}{"cpu": {uint32(0), uint32(100)}}},
				"kbd_backlight": map[string]interface{}{"timeouts": []uint32{0, 30}},
				"usb_charging":  []uint32{0, 10, 20, 30},
				"lcd_overdrive": true, "sense_key": true,
				"battery": map[string]interface{}{"charge_limit": true, "calibration": true, "sensors": true},
				"gpu":     map[string]interface{}{"nvml": true},
				"lighting": map[string]interface{}{
					"keyboard": map[string]interface{}{"zones": uint32(4), "locked": false, "speed": []interface{}{uint32(1), uint32(9)},
						"with_color": []string{"static", "breathing"}, "with_speed": []string{"breathing", "wave"}, "with_direction": []string{"wave"}},
					"logo": map[string]interface{}{"zones": uint32(0), "locked": true},
				},
			},
			client.IfSystem + ".Model":        map[string]interface{}{"vendor": "Acer", "product": "Nitro TEST-1", "bios": "V1.0", "kernel": "7.3", "modules": map[string]string{"acer_wmi": "loaded", "acer_wmi_battery": "absent"}},
			client.IfSystem + ".Version":      "9.9.9",
			client.IfSystem + ".LcdOverdrive": false,
			client.IfScenarios + ".Active":    "",
			client.IfBattery + ".Calibrating": false,
			client.IfBattery + ".ChargeLimit": false,
			client.IfBattery + ".UsbCharging": uint32(20),
			client.IfMode + ".Current":        "balanced",
			client.IfMode + ".Allowed":        []string{"quiet", "balanced", "performance"},
			client.IfMode + ".PowerSource":    "ac",
			client.IfMode + ".BatteryPercent": uint32(85),
			client.IfFans + ".State":          map[string]interface{}{"cpu": map[string]interface{}{"mode": "manual", "speed": uint32(70), "rpm": uint32(4000)}},
			client.IfLighting + ".Keyboard":   map[string]interface{}{"on": true, "timeout_s": uint32(30)},
			client.IfLighting + ".Devices":    map[string]interface{}{"keyboard": light},
		},
	}
}

func (f *fakeLaptop) Property(interfaceName, name string) (dbus.Variant, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return dbus.MakeVariant(f.properties[interfaceName+"."+name]), nil
}

func (f *fakeLaptop) Call(interfaceName, method string, out []interface{}, args ...interface{}) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if method == "Get" {
		*out[0].(*map[string]dbus.Variant) = f.sample()
		return nil
	}
	f.calls = append(f.calls, method)
	if method == f.refusedMethod {
		return f.refusal
	}
	switch method {
	case "Set":
		if f.hasLosingMode {
			args[0] = "balanced"
		}
		f.properties[client.IfMode+".Current"] = args[0]
	case "SetMode":
		f.setFan(map[string]interface{}{"mode": args[1], "speed": uint32(0), "rpm": map[string]uint32{"max": 5800, "auto": 2100}[args[1].(string)]})
	case "SetSpeed":
		f.setFan(map[string]interface{}{"mode": "manual", "speed": args[1], "rpm": 1200 + args[1].(uint32)*40})
	case "SetKeyboardTimeout":
		f.properties[client.IfLighting+".Keyboard"] = map[string]interface{}{"on": true, "timeout_s": args[0]}
	case "SetChargeLimit":
		f.properties[client.IfBattery+".ChargeLimit"] = args[0]
	case "SetUsbCharging":
		if !f.hasDeafSwitches {
			f.properties[client.IfBattery+".UsbCharging"] = args[0]
		}
	case "SetLcdOverdrive":
		f.properties[client.IfSystem+".LcdOverdrive"] = args[0]
	case "SetLight":
		state := client.PlainMap(args[1])
		state["readback"] = true
		f.properties[client.IfLighting+".Devices"] = map[string]interface{}{args[0].(string): state}
	}
	return nil
}

func (f *fakeLaptop) setFan(state map[string]interface{}) {
	if f.hasStuckFan {
		state["rpm"] = uint32(2100)
	}
	f.properties[client.IfFans+".State"] = map[string]interface{}{"cpu": state}
}

func (f *fakeLaptop) sample() map[string]dbus.Variant {
	fan := client.PlainMap(client.PlainMap(f.properties[client.IfFans+".State"])["cpu"])
	status, current := "Charging", f.chargingCurrent
	if f.properties[client.IfMode+".PowerSource"] == "battery" {
		status, current = "Discharging", -f.chargingCurrent
	} else if !f.isLimitDead && f.properties[client.IfBattery+".ChargeLimit"] == true && f.properties[client.IfMode+".BatteryPercent"].(uint32) >= 80 {
		current = 0
		if !f.saysCharging {
			status = "Not charging"
		}
	}
	gpu := map[string]dbus.Variant{"active": dbus.MakeVariant(f.isGPUAwake)}
	if f.isGPUAwake {
		gpu["temp"] = dbus.MakeVariant(44.0)
	}
	return map[string]dbus.Variant{
		"cpu":     dbus.MakeVariant(map[string]dbus.Variant{"temp": dbus.MakeVariant(52.4)}),
		"gpu":     dbus.MakeVariant(gpu),
		"fans":    dbus.MakeVariant(map[string]dbus.Variant{"cpu": dbus.MakeVariant(fan["rpm"])}),
		"battery": dbus.MakeVariant(map[string]dbus.Variant{"temp": dbus.MakeVariant(31.0), "voltage": dbus.MakeVariant(uint32(16440)), "status": dbus.MakeVariant(status), "current": dbus.MakeVariant(current)}),
	}
}

func (f *fakeLaptop) wakeGPU() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.isGPUAwake = !f.isGPUStuck
}

func (f *fakeLaptop) WatchSignal(interfaceName, member string) (<-chan struct{}, func(), error) {
	return f.keyPresses, func() {}, nil
}

// setPower changes the charger and the charge as acerd does: the modes
// allowed follow, and the mode goes to the source's own.
func (f *fakeLaptop) setPower(source string, percent uint32) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if source != f.properties[client.IfMode+".PowerSource"] {
		f.modes[f.properties[client.IfMode+".PowerSource"].(string)] = f.properties[client.IfMode+".Current"].(string)
		f.properties[client.IfMode+".Current"] = f.modes[source]
	}
	allowed := []string{"quiet", "balanced"}
	if source == "battery" {
		allowed = []string{"low-power", "balanced"}
	} else if percent >= client.TurboMinPercent {
		allowed = append(allowed, "performance")
	}
	f.properties[client.IfMode+".PowerSource"], f.properties[client.IfMode+".BatteryPercent"], f.properties[client.IfMode+".Allowed"] = source, percent, allowed
}

// settingsNow is what a test must leave as it was.
func (f *fakeLaptop) settingsNow() map[string]interface{} {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := map[string]interface{}{}
	for _, name := range []string{client.IfMode + ".Current", client.IfFans + ".State", client.IfLighting + ".Keyboard", client.IfLighting + ".Devices",
		client.IfBattery + ".ChargeLimit", client.IfBattery + ".UsbCharging", client.IfSystem + ".LcdOverdrive"} {
		now[name] = f.properties[name]
	}
	return now
}

// scriptedOwner answers every question the same way and keeps the list.
type scriptedOwner struct {
	answer   Answer
	asked    []Question
	statuses []string // "kind: status" of every update
	onUpdate func(check Check)
	doStep   func(kind string) // does what a question without answers asks for; nil skips it
}

func (o *scriptedOwner) Update(_ int, check Check) {
	o.statuses = append(o.statuses, check.Kind+": "+string(check.Status))
	if o.onUpdate != nil {
		o.onUpdate(check)
	}
}

func (o *scriptedOwner) Ask(ctx context.Context, question Question) Answer {
	o.asked = append(o.asked, question)
	if question.Args == nil || question.Answers == nil {
		panic("a list the app would get as null: " + question.Kind)
	}
	isKey := strings.HasSuffix(question.Kind, "_key")
	if len(question.Answers) == 0 && (o.doStep != nil || isKey && o.answer != NoAnswer) {
		if !isKey {
			o.doStep(question.Kind)
		}
		<-ctx.Done() // seeing it done, not an answer, ends it
		return NoAnswer
	}
	if !slices.Contains(question.Answers, o.answer) {
		return NoAnswer
	}
	return o.answer
}

var quickWaits = waits{poll: time.Millisecond, gpuWake: 20 * time.Millisecond, modeHold: time.Millisecond, keep: 20 * time.Millisecond, fanSpinUp: 2 * time.Millisecond,
	fanReact: 20 * time.Millisecond, chargeStop: 20 * time.Millisecond, chargeHold: 3 * time.Millisecond, keyPress: 20 * time.Millisecond, lightOff: time.Millisecond, sourceChange: time.Millisecond}

// newFakeTest is newTest for the fake laptop, whose GPU wakes instead of this computer's.
func newFakeTest(t *testing.T, laptop *fakeLaptop, areas []string, waits waits) *Test {
	t.Helper()
	test, err := newTest(laptop, areas, waits)
	if err != nil {
		t.Fatal(err)
	}
	test.wakeGPU = laptop.wakeGPU
	return test
}

func runTest(t *testing.T, laptop *fakeLaptop, owner *scriptedOwner, areas ...string) *Test {
	t.Helper()
	test := newFakeTest(t, laptop, areas, quickWaits)
	if err := test.Run(context.Background(), owner); err != nil {
		t.Fatal(err)
	}
	return test
}

// results maps "kind/subject" to "status detail".
func results(test *Test) map[string]string {
	out := map[string]string{}
	for _, check := range test.Checks() {
		out[strings.TrimSuffix(check.Kind+"/"+check.Subject, "/")] = string(check.Status) + " " + check.Detail
	}
	return out
}

func TestEverythingWorks(t *testing.T) {
	laptop := newFakeLaptop()
	laptop.keyPresses <- struct{}{}
	before := laptop.settingsNow()
	test := runTest(t, laptop, &scriptedOwner{answer: Yes})
	want := map[string]string{
		"cpu_sensor": "passed temperature", "gpu_sensor": "passed temperature", "battery_sensor": "passed battery_reading",
		"mode/low-power": "skipped needs_battery", "mode/quiet": "passed mode_kept", "mode/balanced": "passed mode_kept", "mode/performance": "passed mode_kept",
		"fan/cpu": "passed fan_speeds", "keyboard_timeout": "passed owner_saw",
		"charge_limit": "passed limit_holding", "usb_charging": "unconfirmed power_off_pending", "calibration": "skipped takes_hours",
		"lcd_overdrive":        "unconfirmed overdrive_kept",
		"light_color/keyboard": "passed owner_saw", "light_effect/keyboard": "passed owner_saw", "light_speed/keyboard": "passed owner_saw",
		"light_direction/keyboard": "passed owner_saw", "light_wake/keyboard": "passed owner_saw", "light_color/logo": "skipped light_locked",
		"sense_key": "passed key_pressed", "restore": "passed restored",
	}
	if got := results(test); !reflect.DeepEqual(got, want) {
		t.Errorf("got  %v\nwant %v", got, want)
	}
	if after := laptop.settingsNow(); after[client.IfMode+".Current"] != before[client.IfMode+".Current"] ||
		!reflect.DeepEqual(after[client.IfLighting+".Devices"], before[client.IfLighting+".Devices"]) ||
		!reflect.DeepEqual(after[client.IfLighting+".Keyboard"], before[client.IfLighting+".Keyboard"]) ||
		after[client.IfBattery+".ChargeLimit"] != false || after[client.IfBattery+".UsbCharging"] != uint32(20) || after[client.IfSystem+".LcdOverdrive"] != false {
		t.Errorf("not put back: got %v, want %v", after, before)
	}
	if fan := client.PlainMap(client.PlainMap(laptop.settingsNow()[client.IfFans+".State"])["cpu"]); fan["mode"] != "manual" || fan["speed"] != uint32(70) {
		t.Errorf("fan not put back: %v", fan)
	}
}

func TestBrokenHardware(t *testing.T) {
	cases := []struct {
		name  string
		spoil func(laptop *fakeLaptop)
		area  string
		check string
		want  string
	}{
		{"a fan that ignores acerd", func(laptop *fakeLaptop) { laptop.hasStuckFan = true }, "fans", "fan/cpu", "failed fan_same_speed"},
		{"a mode the firmware does not keep", func(laptop *fakeLaptop) { laptop.hasLosingMode = true }, "modes", "mode/quiet", "failed mode_lost"},
		{"a level the firmware does not keep", func(laptop *fakeLaptop) { laptop.hasDeafSwitches = true }, "battery", "usb_charging", "failed not_kept"},
		{"no password given", func(laptop *fakeLaptop) {
			laptop.refusedMethod, laptop.refusal = "SetChargeLimit", &client.Error{Kind: "AccessDenied"}
		}, "battery", "charge_limit", "skipped not_authorized"},
		{"a write error", func(laptop *fakeLaptop) {
			laptop.refusedMethod, laptop.refusal = "Set", &client.Error{Kind: "Hardware", Msg: "input/output error"}
		}, "modes", "mode/quiet", "failed error"},
		{"nothing to see the limit hold with", func(laptop *fakeLaptop) { laptop.properties[client.IfMode+".BatteryPercent"] = uint32(60) },
			"battery", "charge_limit", "unconfirmed limit_kept"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			laptop := newFakeLaptop()
			testCase.spoil(laptop)
			test := runTest(t, laptop, &scriptedOwner{answer: Yes}, testCase.area)
			if got := results(test)[testCase.check]; got != testCase.want {
				t.Errorf("got %q, want %q", got, testCase.want)
			}
		})
	}
}

func TestOwnerAnswers(t *testing.T) {
	for answer, want := range map[Answer]string{Yes: "passed owner_saw", No: "failed owner_did_not_see", NoAnswer: "unconfirmed light_sent"} {
		owner := &scriptedOwner{answer: answer}
		if got := results(runTest(t, newFakeLaptop(), owner, "lighting"))["light_color/keyboard"]; got != want {
			t.Errorf("%s: got %q, want %q", answer, got, want)
		}
		if owner.asked[0].Kind != "light_zones" {
			t.Errorf("first question %q, want light_zones", owner.asked[0].Kind)
		}
	}
	if got := results(runTest(t, newFakeLaptop(), &scriptedOwner{answer: Yes}, "keys"))["sense_key"]; got != "failed key_not_seen" {
		t.Errorf("no press: got %q", got)
	}
	if got := results(runTest(t, newFakeLaptop(), &scriptedOwner{answer: NoAnswer}, "keys"))["sense_key"]; got != "skipped not_answered" {
		t.Errorf("key skipped: got %q", got)
	}
}

// TestSleepingGPU: a GPU that does not wake up is no failure of its sensor.
func TestSleepingGPU(t *testing.T) {
	laptop := newFakeLaptop()
	laptop.isGPUStuck = true
	if got := results(runTest(t, laptop, &scriptedOwner{answer: Yes}, "sensors"))["gpu_sensor"]; got != "unconfirmed gpu_asleep" {
		t.Errorf("got %q", got)
	}
}

// TestStop: the checks after the one that was running are skipped, and the
// settings still go back.
func TestStop(t *testing.T) {
	laptop := newFakeLaptop()
	test := newFakeTest(t, laptop, nil, quickWaits)
	ctx, stop := context.WithCancel(context.Background())
	owner := &scriptedOwner{answer: Yes, onUpdate: func(check Check) {
		if check.Subject == "performance" && check.Status == Running {
			stop()
		}
	}}
	if err := test.Run(ctx, owner); err != nil {
		t.Fatal(err)
	}
	got := results(test)
	if got["mode/balanced"] != "passed mode_kept" || got["mode/performance"] != "skipped stopped" || got["charge_limit"] != "skipped stopped" || got["restore"] != "passed restored" {
		t.Errorf("got %v", got)
	}
	if mode := laptop.settingsNow()[client.IfMode+".Current"]; mode != "balanced" {
		t.Errorf("mode left at %v", mode)
	}
	if last := owner.asked[len(owner.asked)-1]; last.Kind != "sense_key" {
		t.Errorf("asked %v after the stop", last)
	}
	if test.IsComplete() {
		t.Error("a stopped test counts as complete")
	}
}

// TestNotRestored: a setting that does not go back is named, not hidden.
func TestNotRestored(t *testing.T) {
	laptop := newFakeLaptop()
	owner := &scriptedOwner{answer: Yes, onUpdate: func(check Check) {
		if check.Kind == "charge_limit" && check.Status == Running {
			laptop.hasDeafSwitches = true
			laptop.properties[client.IfBattery+".UsbCharging"] = uint32(10)
		}
	}}
	test := runTest(t, laptop, owner, "battery")
	last := test.Checks()[len(test.Checks())-1]
	if last.Status != Failed || !slices.Equal(last.Args, []string{"usb_charging"}) {
		t.Errorf("got %+v, want a failure naming USB charging", last)
	}
}

// TestUnknownLight: a device that cannot be read and was never set is left
// plain white.
func TestUnknownLight(t *testing.T) {
	laptop := newFakeLaptop()
	laptop.properties[client.IfLighting+".Devices"] = map[string]interface{}{}
	if got := results(runTest(t, laptop, &scriptedOwner{answer: Yes}, "lighting"))["restore"]; got != "passed restored_white" {
		t.Errorf("restore: got %q", got)
	}
	keyboard := client.PlainMap(client.PlainMap(laptop.settingsNow()[client.IfLighting+".Devices"])["keyboard"])
	if keyboard["effect"] != "static" || !reflect.DeepEqual(keyboard["colors"], []string{"#ffffff"}) {
		t.Errorf("left with %v, want static white", keyboard)
	}
}

func TestPreconditions(t *testing.T) {
	laptop := newFakeLaptop()
	laptop.properties[client.IfScenarios+".Active"] = "Gaming"
	if _, err := New(laptop, nil); err != ErrScenarioActive {
		t.Errorf("active scenario: got %v", err)
	}
	laptop = newFakeLaptop()
	laptop.properties[client.IfBattery+".Calibrating"] = true
	if _, err := New(laptop, nil); err != ErrCalibrating {
		t.Errorf("calibrating: got %v", err)
	}
	if len(laptop.calls) > 0 {
		t.Errorf("New changed something: %v", laptop.calls)
	}
}

// TestTexts: every check, result and question has its English text, with no
// placeholder left.
func TestTexts(t *testing.T) {
	owner := &scriptedOwner{answer: No}
	test := runTest(t, newFakeLaptop(), owner)
	for _, check := range test.Checks() {
		if check.Name() == "" || check.DetailText() == "" || strings.Contains(check.Name()+check.DetailText(), "{") {
			t.Errorf("%+v: name %q, detail %q", check, check.Name(), check.DetailText())
		}
	}
	for _, question := range owner.asked {
		if question.Text() == "" || strings.Contains(question.Text(), "{") {
			t.Errorf("%+v: text %q", question, question.Text())
		}
	}
	report, err := test.Report()
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{"model: Acer Nitro TEST-1", "modules: acer_wmi loaded, acer_wmi_battery absent", "[ok  ] Fan: CPU: 5800 rpm at full speed, 2800 rpm at 40 %", "[-   ] Mode: Eco: only on battery", "not offered on this laptop: boot animation and sound"} {
		if !strings.Contains(report, line) {
			t.Errorf("report without %q:\n%s", line, report)
		}
	}
	if link := test.IssueURL(report); !strings.Contains(link, "template=test-report.yml") || !strings.Contains(link, "&report=acerctl+test+report") {
		t.Errorf("issue link %q", link)
	}
}

// TestAppTexts: the app has every text of this package in both languages.
func TestAppTexts(t *testing.T) {
	source, err := os.ReadFile("../../../gui/frontend/src/i18n.ts")
	if errors.Is(err, fs.ErrNotExist) {
		t.Skip("no GUI sources here")
	} else if err != nil {
		t.Fatal(err)
	}
	for prefix, texts := range map[string]map[string]string{
		"check": checkNames, "detail": detailTexts, "ask": questionTexts, "setting": settingNames,
	} {
		for key := range texts {
			entry := "'test." + prefix + "." + key + "':"
			if count := strings.Count(string(source), entry); count != 2 {
				t.Errorf("%s: found %d times, want one per language", entry, count)
			}
		}
	}
}

// TestKeptResult: only a complete test is worth keeping, and only for the
// laptop it ran on.
func TestKeptResult(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	const product = "Nitro TEST-1"
	if LoadResult(product) != nil {
		t.Error("a result before any test")
	}
	if runTest(t, newFakeLaptop(), &scriptedOwner{answer: Yes}, "modes").IsComplete() {
		t.Error("a test of one area counts as complete")
	}
	test := runTest(t, newFakeLaptop(), &scriptedOwner{answer: Yes})
	if !test.IsComplete() {
		t.Fatal("a whole test does not count as complete")
	}
	result, err := test.Result()
	if err != nil {
		t.Fatal(err)
	}
	if err := result.Save(); err != nil {
		t.Fatal(err)
	}
	if loaded := LoadResult(product); loaded == nil || !reflect.DeepEqual(*loaded, result) {
		t.Errorf("loaded %+v, want %+v", loaded, result)
	}
	if LoadResult("Aspire TEST-2") != nil {
		t.Error("a result of another laptop")
	}
}

// TestGuidedSteps: the owner moves the charger when asked, the checks go on by
// themselves, and both power sources get their own mode back.
func TestGuidedSteps(t *testing.T) {
	for _, testCase := range []struct {
		name    string
		source  string
		percent uint32
		steps   []string
	}{
		{"on the charger", "ac", 85, []string{"unplug_charger", "plug_charger"}},
		{"on battery", "battery", 85, []string{"plug_charger"}},
		{"almost empty", "ac", 30, []string{"charge", "unplug_charger", "plug_charger", "charge"}},
		{"full", "ac", 100, []string{"unplug_charger", "discharge", "plug_charger"}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			laptop := newFakeLaptop()
			laptop.setPower(testCase.source, testCase.percent)
			modes := map[string]string{"ac": "quiet", "battery": "balanced"}
			laptop.modes = map[string]string{"ac": modes["ac"], "battery": modes["battery"]}
			laptop.properties[client.IfMode+".Current"] = modes[testCase.source]
			charge := testCase.percent
			owner := &scriptedOwner{answer: Yes, doStep: func(kind string) {
				source := map[string]string{"unplug_charger": "battery", "plug_charger": "ac", "charge": "ac", "discharge": "battery"}[kind]
				if kind == "charge" && charge < 40 {
					charge = 45
				} else if kind == "charge" {
					charge = 80
				} else if kind == "discharge" {
					charge = 97
				}
				laptop.setPower(source, charge)
			}}
			got := results(runTest(t, laptop, owner, "modes", "battery"))
			for _, check := range []string{"mode/low-power", "mode/quiet", "mode/performance", "charge_limit"} {
				if !strings.HasPrefix(got[check], "passed") {
					t.Errorf("%s: %s", check, got[check])
				}
			}
			var steps []string
			for _, question := range owner.asked {
				steps = append(steps, question.Kind)
			}
			if !slices.Equal(steps, testCase.steps) {
				t.Errorf("steps %v, want %v", steps, testCase.steps)
			}
			if got["restore"] != "passed restored" {
				t.Errorf("restore: %s", got["restore"])
			}
			laptop.setPower("battery", charge) // on the charger by now: each source shows its mode
			if laptop.modes["ac"] != modes["ac"] || laptop.properties[client.IfMode+".Current"] != modes["battery"] {
				t.Errorf("modes left: %v and %v on battery, want %v", laptop.modes["ac"], laptop.properties[client.IfMode+".Current"], modes)
			}
		})
	}
}

// TestChargeLimit: what tells that the charging stopped.
func TestChargeLimit(t *testing.T) {
	for _, testCase := range []struct {
		name  string
		spoil func(laptop *fakeLaptop)
		want  string
	}{
		{"the status says so", func(*fakeLaptop) {}, "passed limit_holding"},
		{"only the current says so", func(laptop *fakeLaptop) { laptop.saysCharging = true }, "passed limit_holding"},
		{"a laptop without the current", func(laptop *fakeLaptop) { laptop.saysCharging, laptop.chargingCurrent = true, 0 }, "unconfirmed limit_kept"},
		{"it goes on charging", func(laptop *fakeLaptop) { laptop.isLimitDead = true }, "failed limit_not_holding"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			laptop := newFakeLaptop()
			testCase.spoil(laptop)
			if got := results(runTest(t, laptop, &scriptedOwner{answer: Yes}, "sensors", "battery"))["charge_limit"]; got != testCase.want {
				t.Errorf("got %q, want %q", got, testCase.want)
			}
		})
	}
}

// TestChargeLimitLateReading: a computer that stalls past the end of the wait
// still gets the verdict on a limit that does not hold.
func TestChargeLimitLateReading(t *testing.T) {
	laptop := newFakeLaptop()
	laptop.isLimitDead = true
	slowWaits := quickWaits
	slowWaits.poll = 2 * (slowWaits.chargeStop + 2*slowWaits.chargeHold)
	test := newFakeTest(t, laptop, []string{"sensors", "battery"}, slowWaits)
	test.Run(context.Background(), &scriptedOwner{answer: Yes})
	if got := results(test)["charge_limit"]; got != "failed limit_not_holding" {
		t.Errorf("got %q", got)
	}
}

// TestPowerOff: USB charging stays on for the laptop to be shut down, and the
// answer after that ends the result and puts it back.
func TestPowerOff(t *testing.T) {
	const product = "Nitro TEST-1"
	for answer, want := range map[Answer]string{Yes: "passed owner_saw", No: "failed owner_did_not_see", NoAnswer: "unconfirmed usb_charging_kept"} {
		t.Setenv("XDG_CONFIG_HOME", t.TempDir())
		laptop := newFakeLaptop()
		laptop.properties[client.IfBattery+".UsbCharging"] = uint32(0)
		test := runTest(t, laptop, &scriptedOwner{answer: Yes})
		if got := results(test); got["usb_charging"] != "unconfirmed power_off_pending" || got["restore"] != "passed restored_usb_on" {
			t.Errorf("before: %v", got)
		}
		if level := laptop.settingsNow()[client.IfBattery+".UsbCharging"]; level != uint32(10) {
			t.Errorf("USB charging at %v for the power-off, want 10", level)
		}
		kept, err := test.Result()
		if err != nil {
			t.Fatal(err)
		}
		kept.IsReported = true
		if err := kept.Save(); err != nil {
			t.Fatal(err)
		}
		if loaded := LoadResult(product); loaded.PowerOff == nil || loaded.PowerOff.IsDone {
			t.Errorf("same boot: %+v", loaded.PowerOff)
		}
		kept.PowerOff.BootID = "another boot"
		if err := kept.Save(); err != nil {
			t.Fatal(err)
		}
		loaded := LoadResult(product)
		if !loaded.PowerOff.IsDone {
			t.Error("another boot does not count as a power-off")
		}
		if err := loaded.AnswerPowerOff(laptop, answer); err != nil {
			t.Fatal(err)
		}
		loaded = LoadResult(product)
		if got := results(&Test{checks: loaded.Checks}); got["usb_charging"] != want || got["restore"] != "passed restored" {
			t.Errorf("%s: %v, want %s", answer, got, want)
		}
		if loaded.PowerOff != nil || loaded.IsReported || loaded.FinishedAt != kept.FinishedAt || !strings.Contains(loaded.Report, "USB charging while off: ") {
			t.Errorf("%s: result %+v", answer, loaded)
		}
		if level := laptop.settingsNow()[client.IfBattery+".UsbCharging"]; level != uint32(0) {
			t.Errorf("%s: USB charging left at %v", answer, level)
		}
	}
}
