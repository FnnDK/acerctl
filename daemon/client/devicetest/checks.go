package devicetest

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"time"

	"github.com/godbus/dbus/v5"

	"acerctl/daemon/client"
	"acerctl/daemon/internal/pci"
)

const (
	lowFanPercent = 40 // the manual speed compared with full speed
	hotCPUCelsius = 80 // no slow fan above this
	chargeLimit   = 80
	fullCharge    = 98 // from it on "not charging" may only mean full
	limitReached  = 75 // some laptops stop a little below the limit…
	limitPassed   = 82 // …and others a little above it
)

// plan lists the checks for what acerd offers on this laptop, in the order of
// Areas.
func (t *Test) plan(areas []string) {
	t.add(areas, "sensors", "cpu_sensor", "", t.checkCPUSensor)
	if gpu := client.PlainMap(t.capabilities["gpu"]); gpu["nvml"] == true {
		t.add(areas, "sensors", "gpu_sensor", "", t.checkGPUSensor)
	}
	if t.batteryHas("sensors") {
		t.add(areas, "sensors", "battery_sensor", "", t.checkBatterySensor)
	}
	for _, fan := range t.fanIDs() {
		t.add(areas, "fans", "fan", fan, func(ctx context.Context) outcome { return t.checkFan(ctx, fan) })
	}
	if t.has("lcd_overdrive") {
		t.add(areas, "firmware", "lcd_overdrive", "", func(ctx context.Context) outcome { return t.checkSwitch(ctx, "lcd_overdrive", "overdrive_kept") })
	}
	if t.has("boot_sound") {
		t.add(areas, "firmware", "boot_sound", "", func(ctx context.Context) outcome { return t.checkSwitch(ctx, "boot_sound", "boot_sound_kept") })
	}
	if t.has("kbd_backlight") {
		t.add(areas, "keyboard", "keyboard_timeout", "", t.checkKeyboardTimeout)
	}
	for _, device := range t.lightIDs() {
		t.planLight(areas, device)
	}
	if t.has("sense_key") {
		t.add(areas, "keys", "sense_key", "", func(ctx context.Context) outcome { return t.checkKey(ctx, "sense_key", "SenseKeyPressed") })
	}
	if t.has("turbo_key") {
		t.add(areas, "keys", "turbo_key", "", func(ctx context.Context) outcome { return t.checkKey(ctx, "turbo_key", "TurboKeyPressed") })
	}
	for _, profile := range t.orderedProfiles() {
		t.add(areas, "modes", "mode", profile, func(ctx context.Context) outcome { return t.checkMode(ctx, profile) })
	}
	if t.batteryHas("charge_limit") {
		t.add(areas, "battery", "charge_limit", "", t.checkChargeLimit)
	}
	if t.batteryHas("calibration") {
		t.add(areas, "battery", "calibration", "", func(context.Context) outcome { return skipped("takes_hours") })
	}
	if t.has("usb_charging") {
		t.add(areas, "battery", "usb_charging", "", t.checkUSBCharging)
	}
	if len(t.checks) > 0 {
		t.add(nil, "restore", "restore", "", t.checkRestored)
	}
}

// orderedProfiles leaves the modes that need the charger the other way for
// last, to ask for it only once.
func (t *Test) orderedProfiles() []string {
	profiles, _ := t.capabilities["profiles"].([]string)
	present := t.readPower().source
	var now, later []string
	for _, profile := range profiles {
		if source := profileSources[profile]; source == "" || source == present {
			now = append(now, profile)
		} else {
			later = append(later, profile)
		}
	}
	return append(now, later...)
}

func (t *Test) planLight(areas []string, device string) {
	if t.isLightLocked(device) {
		t.add(areas, "lighting", "light_color", device, func(context.Context) outcome { return skipped("light_locked") })
		return
	}
	t.add(areas, "lighting", "light_color", device, func(ctx context.Context) outcome { return t.checkLightColor(ctx, device) })
	if slices.Contains(t.lightEffects(device, "with_color"), "breathing") && slices.Contains(t.lightEffects(device, "with_speed"), "breathing") {
		t.add(areas, "lighting", "light_effect", device, func(ctx context.Context) outcome { return t.checkLightEffect(ctx, device) })
		t.add(areas, "lighting", "light_speed", device, func(ctx context.Context) outcome { return t.checkLightSpeed(ctx, device) })
	}
	if len(t.lightEffects(device, "with_direction")) > 0 {
		t.add(areas, "lighting", "light_direction", device, func(ctx context.Context) outcome { return t.checkLightDirection(ctx, device) })
	}
	t.add(areas, "lighting", "light_wake", device, func(ctx context.Context) outcome { return t.checkLightWake(ctx, device) })
}

// ---- capabilities ----------------------------------------------------------

func (t *Test) has(name string) bool {
	value, ok := t.capabilities[name]
	return ok && value != false
}

func (t *Test) batteryHas(name string) bool {
	return client.PlainMap(t.capabilities["battery"])[name] == true
}

func (t *Test) fanIDs() []string {
	ids, _ := client.PlainMap(t.capabilities["fans"])["ids"].([]string)
	return ids
}

func (t *Test) lightCapabilities(device string) map[string]interface{} {
	return client.PlainMap(client.PlainMap(t.capabilities["lighting"])[device])
}

func (t *Test) lightIDs() []string {
	var ids []string
	for id := range client.PlainMap(t.capabilities["lighting"]) {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func (t *Test) isLightLocked(device string) bool {
	return t.lightCapabilities(device)["locked"] == true
}

// lightEffects are the device's effects that use a field (with_color,
// with_speed, with_direction).
func (t *Test) lightEffects(device, field string) []string {
	effects, _ := t.lightCapabilities(device)[field].([]string)
	return effects
}

// limits reads the (uu) pair acerd gives a range as.
func limits(value interface{}) (minimum, maximum uint32) {
	if pair, ok := value.([]interface{}); ok && len(pair) == 2 {
		minimum, _ = pair[0].(uint32)
		maximum, _ = pair[1].(uint32)
	}
	return minimum, maximum
}

// ---- sensors ---------------------------------------------------------------

// sample is one reading of every sensor.
func (t *Test) sample() (map[string]interface{}, error) {
	var sample map[string]dbus.Variant
	err := t.daemon.Call(client.IfMonitor, "Get", []interface{}{&sample})
	plain := client.PlainMap(sample)
	if milliamperes, _ := client.PlainMap(plain["battery"])["current"].(int32); milliamperes != 0 {
		t.hasCurrent = true
	}
	return plain, err
}

// isPlausible says whether a temperature can be the one of a laptop in use.
func isPlausible(celsius float64) bool { return celsius > 0 && celsius < 115 }

func (t *Test) checkCPUSensor(context.Context) outcome {
	sample, err := t.sample()
	if err != nil {
		return refused(err)
	}
	celsius, _ := client.PlainMap(sample["cpu"])["temp"].(float64)
	if !isPlausible(celsius) {
		return failed("no_reading")
	}
	return passed("temperature", formatCelsius(celsius))
}

// checkGPUSensor wakes the GPU when it sleeps: acerd, which never does, only
// says so then.
func (t *Test) checkGPUSensor(ctx context.Context) outcome {
	var gpu map[string]interface{}
	for deadline := time.Now().Add(t.waits.gpuWake); ; {
		sample, err := t.sample()
		if err != nil {
			return refused(err)
		}
		gpu = client.PlainMap(sample["gpu"])
		if gpu["active"] != false {
			break
		}
		if ctx.Err() != nil || time.Now().After(deadline) {
			return unconfirmed("gpu_asleep")
		}
		t.wakeGPU()
		pause(ctx, t.waits.poll)
	}
	celsius, _ := gpu["temp"].(float64)
	if !isPlausible(celsius) {
		return failed("no_reading")
	}
	return passed("temperature", formatCelsius(celsius))
}

// wakeNVIDIAGPU reads the GPU's PCI configuration, for which the kernel first
// takes it out of D3cold. It needs no privileges and changes nothing: on the
// ANV15-52 it takes 2 s, and the GPU stays up for at least 15 s.
func wakeNVIDIAGPU() {
	if dir := pci.NVIDIAGPU(); dir != "" {
		_, _ = os.ReadFile(filepath.Join(dir, "config")) // still asleep: the next sample says so
	}
}

func (t *Test) checkBatterySensor(context.Context) outcome {
	sample, err := t.sample()
	if err != nil {
		return refused(err)
	}
	battery := client.PlainMap(sample["battery"])
	celsius, _ := battery["temp"].(float64)
	millivolts, _ := battery["voltage"].(uint32)
	if !isPlausible(celsius) || millivolts == 0 {
		return failed("no_reading")
	}
	return passed("battery_reading", formatCelsius(celsius), fmt.Sprintf("%.1f", float64(millivolts)/1000))
}

func formatPercent(percent uint32) string { return fmt.Sprint(percent) }

func formatCelsius(celsius float64) string { return fmt.Sprintf("%.0f", math.Round(celsius)) }

// ---- modes and fans --------------------------------------------------------

func (t *Test) checkMode(ctx context.Context, profile string) outcome {
	allowed, err := t.allowedModes()
	if err != nil {
		return refused(err)
	}
	if !slices.Contains(allowed, profile) {
		if !t.allowMode(ctx, profile) {
			return t.explainModeNotAllowed(profile)
		}
		if allowed, err = t.allowedModes(); err != nil {
			return refused(err)
		}
	}
	mode := t.setting("mode")
	// setting the mode it is already in would prove nothing
	if current, err := mode.read(); err == nil && current == profile {
		if i := slices.IndexFunc(allowed, func(other string) bool { return other != profile }); i >= 0 {
			if err := mode.write(allowed[i]); err != nil {
				return refused(err)
			}
			pause(ctx, t.waits.modeHold)
		}
	}
	if err := mode.write(profile); err != nil {
		return refused(err)
	}
	// acerd follows the firmware's mode: one that did not stick shows here
	pause(ctx, t.waits.modeHold)
	current, err := mode.read()
	if err != nil {
		return refused(err)
	}
	if current != profile {
		return failed("mode_lost", fmt.Sprint(current))
	}
	return passed("mode_kept")
}

func (t *Test) allowedModes() ([]string, error) {
	value, err := t.property(client.IfMode, "Allowed")
	allowed, _ := value.([]string)
	return allowed, err
}

// allowMode has the owner give the mode what acerd's power rules want for it;
// false when they skip it.
func (t *Test) allowMode(ctx context.Context, profile string) bool {
	if source := profileSources[profile]; source != "" && !t.needSource(ctx, source) {
		return false
	}
	if allowed, err := t.allowedModes(); err != nil || slices.Contains(allowed, profile) {
		return err == nil
	}
	// only the charge is left to ask for, and it takes the charger
	if !t.needSource(ctx, "ac") || !t.needCharge(ctx, client.TurboMinPercent) {
		return false
	}
	pause(ctx, t.waits.modeHold)
	allowed, err := t.allowedModes()
	return err == nil && slices.Contains(allowed, profile)
}

// explainModeNotAllowed names what acerd's power rules want for the mode.
func (t *Test) explainModeNotAllowed(profile string) outcome {
	switch source := profileSources[profile]; {
	case source == "" || source == t.readPower().source:
		return skipped("needs_charge", formatPercent(client.TurboMinPercent))
	case source == "battery":
		return skipped("needs_battery")
	}
	return skipped("needs_ac")
}

// checkFan compares full speed with a low manual speed: what the fan did
// before the test says nothing, as the firmware may already run it fast.
func (t *Test) checkFan(ctx context.Context, fan string) outcome {
	sample, err := t.sample()
	if err != nil {
		return refused(err)
	}
	if celsius, _ := client.PlainMap(sample["cpu"])["temp"].(float64); celsius > hotCPUCelsius {
		return skipped("too_hot", formatCelsius(celsius))
	}
	defer t.putBack() // no fan stays slow longer than its own check
	speed := t.setting("fan/" + fan)
	if err := speed.write(fanSetting{mode: "max"}); err != nil {
		return refused(err)
	}
	fastest := t.readFullSpeed(ctx, fan)
	if fastest == 0 {
		return failed("no_reading")
	}

	percent := uint32(lowFanPercent)
	if minimum, maximum := limits(client.PlainMap(client.PlainMap(t.capabilities["fans"])["range"])[fan]); maximum > 0 {
		percent = min(max(percent, minimum), maximum)
	}
	if err := speed.write(fanSetting{mode: "manual", percent: percent}); err != nil {
		return refused(err)
	}
	slowest := fastest
	for deadline := time.Now().Add(t.waits.fanReact); ctx.Err() == nil && time.Now().Before(deadline); {
		pause(ctx, t.waits.poll)
		if rpm := t.readRPM(fan); rpm > 0 && rpm < slowest {
			slowest = rpm
		}
		if slowest+max(300, fastest/5) <= fastest {
			return passed("fan_speeds", fmt.Sprint(fastest), fmt.Sprint(slowest), fmt.Sprint(percent))
		}
	}
	return failed("fan_same_speed", fmt.Sprint(fastest), fmt.Sprint(slowest), fmt.Sprint(percent))
}

// readFullSpeed waits for the fan to stop speeding up and returns its speed.
func (t *Test) readFullSpeed(ctx context.Context, fan string) uint32 {
	started := time.Now()
	fastest := uint32(0)
	for ctx.Err() == nil && time.Since(started) < t.waits.fanReact {
		pause(ctx, t.waits.poll)
		rpm := t.readRPM(fan)
		hasSettled := rpm <= fastest+fastest/50
		fastest = max(fastest, rpm)
		if fastest > 0 && hasSettled && time.Since(started) >= t.waits.fanSpinUp {
			break
		}
	}
	return fastest
}

func (t *Test) readRPM(fan string) uint32 {
	sample, err := t.sample()
	if err != nil {
		return 0
	}
	rpm, _ := client.PlainMap(sample["fans"])[fan].(uint32)
	return rpm
}

// ---- battery and firmware switches -----------------------------------------

func (t *Test) checkChargeLimit(ctx context.Context) outcome {
	limit := t.setting("charge_limit")
	for _, isOn := range []bool{false, true} { // ends on, to see it hold
		if isKept, err := t.keeps(ctx, limit, isOn); err != nil {
			return refused(err)
		} else if !isKept {
			return failed("not_kept")
		}
	}
	// what the owner does not do leaves its effect unseen
	kept := unconfirmed("limit_kept", formatPercent(chargeLimit))
	if t.readPower().percent >= fullCharge && (!t.needSource(ctx, "battery") || !t.needDischarge(ctx, fullCharge)) {
		return kept
	}
	if !t.needSource(ctx, "ac") {
		return kept
	}
	if isKept, err := t.keeps(ctx, limit, true); err != nil { // the change of source put it back
		return refused(err)
	} else if !isKept {
		return failed("not_kept")
	}
	return t.watchLimit(ctx, kept)
}

// watchLimit waits for the charging to stop at the limit and stay so: at once
// above it, after charging up to it otherwise, which the owner may skip.
func (t *Test) watchLimit(ctx context.Context, kept outcome) outcome {
	result := kept
	started := time.Now()
	stoppedAt := started
	isSettled := func(now power) bool {
		isStopped := now.percent >= limitReached && t.isChargingStopped(now)
		lookedAt := time.Now()
		if !isStopped {
			stoppedAt = lookedAt
		}
		switch percent := formatPercent(now.percent); {
		case lookedAt.Sub(stoppedAt) >= t.waits.chargeHold:
			result = passed("limit_holding", percent)
		case now.percent > limitPassed && lookedAt.Sub(started) >= t.waits.chargeStop+t.waits.chargeHold:
			if t.hasCurrent { // without it the status may just not tell
				result = failed("limit_not_holding", percent)
			}
		default:
			return false
		}
		return true
	}
	for t.readPower().percent >= chargeLimit && ctx.Err() == nil {
		// a slow reading may skip the last seconds: there is always a look after them
		isLastLook := time.Since(started) >= t.waits.chargeStop+2*t.waits.chargeHold
		if isSettled(t.readPower()) {
			return result
		}
		if isLastLook {
			break
		}
		pause(ctx, t.waits.poll)
	}
	t.awaitPower(ctx, Question{Kind: "charge", Args: []string{formatPercent(chargeLimit)}}, "charge_now", isSettled)
	return result
}

// isChargingStopped goes by the current too: at the limit some laptops (the
// ANV15-52) still say they are charging. A current of 0 only counts once
// another one was seen, as it is also what a laptop without the reading gives.
func (t *Test) isChargingStopped(now power) bool {
	sample, err := t.sample()
	if err != nil || now.source != "ac" {
		return false
	}
	battery := client.PlainMap(sample["battery"])
	return battery["status"] == "Not charging" || battery["status"] != "Discharging" && t.hasCurrent && battery["current"] == int32(0)
}

// checkUSBCharging only sees that the firmware keeps the levels: the charging
// itself happens with the laptop off.
func (t *Test) checkUSBCharging(ctx context.Context) outcome {
	levels, _ := t.capabilities["usb_charging"].([]uint32)
	if result := checkKept(ctx, t, t.setting("usb_charging"), levels, "usb_charging_kept"); result.status != Unconfirmed {
		return result
	}
	return t.offerPowerOff(ctx, levels)
}

func (t *Test) checkSwitch(ctx context.Context, name, keptDetail string) outcome {
	return checkKept(ctx, t, t.setting(name), []bool{false, true}, keptDetail)
}

// ---- keyboard backlight and keys -------------------------------------------

func (t *Test) checkKeyboardTimeout(ctx context.Context) outcome {
	timeout := t.setting("keyboard_timeout")
	timeouts, _ := client.PlainMap(t.capabilities["kbd_backlight"])["timeouts"].([]uint32)
	if result := checkKept(ctx, t, timeout, timeouts, "timeout_kept"); result.status != Unconfirmed {
		return result
	}
	var shortest uint32
	for _, seconds := range timeouts {
		if seconds > 0 && (shortest == 0 || seconds < shortest) {
			shortest = seconds
		}
	}
	if shortest == 0 {
		return unconfirmed("timeout_kept")
	}
	if err := timeout.write(shortest); err != nil {
		return refused(err)
	}
	return t.ask(ctx, Question{Kind: "keyboard_timeout", Args: []string{fmt.Sprint(shortest)}}, "timeout_kept")
}

func (t *Test) checkKey(ctx context.Context, kind, signal string) outcome {
	pressed, stop, err := t.daemon.WatchSignal(client.IfSystem, signal)
	if err != nil {
		return refused(err)
	}
	defer stop()
	pressCtx, cancel := context.WithTimeout(ctx, t.waits.keyPress)
	defer cancel()
	if t.askFor(pressCtx, Question{Kind: kind, Args: []string{}}, pressed) {
		pause(ctx, t.waits.modeHold) // the key may change the mode after its signal; the settings go back after that
		return passed("key_pressed")
	}
	if errors.Is(pressCtx.Err(), context.DeadlineExceeded) {
		return failed("key_not_seen", fmt.Sprint(int(t.waits.keyPress.Seconds())))
	}
	return skipped("not_answered")
}

// ---- lighting --------------------------------------------------------------

var zoneColors = []string{"#ff0000", "#00ff00", "#0000ff", "#ffffff"}

func (t *Test) checkLightColor(ctx context.Context, device string) outcome {
	question := Question{Kind: "light_color", Subject: device}
	colors := []string{zoneColors[0]}
	if zones, _ := t.lightCapabilities(device)["zones"].(uint32); zones > 1 {
		question.Kind = "light_zones"
		colors = nil
		for i := range int(zones) {
			colors = append(colors, zoneColors[i%len(zoneColors)])
		}
	}
	return t.askAboutLight(ctx, question, map[string]interface{}{"effect": "static", "brightness": uint32(100), "colors": colors})
}

func (t *Test) checkLightEffect(ctx context.Context, device string) outcome {
	slowest, _ := limits(t.lightCapabilities(device)["speed"])
	return t.askAboutLight(ctx, Question{Kind: "light_effect", Subject: device},
		map[string]interface{}{"effect": "breathing", "brightness": uint32(100), "colors": []string{"#00ff00"}, "speed": slowest})
}

func (t *Test) checkLightSpeed(ctx context.Context, device string) outcome {
	_, fastest := limits(t.lightCapabilities(device)["speed"])
	return t.askAboutLight(ctx, Question{Kind: "light_speed", Subject: device},
		map[string]interface{}{"effect": "breathing", "brightness": uint32(100), "colors": []string{"#00ff00"}, "speed": fastest})
}

func (t *Test) checkLightDirection(ctx context.Context, device string) outcome {
	return t.askAboutLight(ctx, Question{Kind: "light_direction", Subject: device},
		map[string]interface{}{"effect": t.lightEffects(device, "with_direction")[0], "brightness": uint32(100), "direction": "right"})
}

// checkLightWake turns the device off and on again: some stay dark until
// acerd wakes them (the PH16-71's light bar).
func (t *Test) checkLightWake(ctx context.Context, device string) outcome {
	state := map[string]interface{}{"effect": "static", "colors": []string{"#0000ff"}, "brightness": uint32(0)}
	if err := t.setLight(device, state); err != nil {
		return refused(err)
	}
	pause(ctx, t.waits.lightOff)
	state["brightness"] = uint32(100)
	return t.askAboutLight(ctx, Question{Kind: "light_wake", Subject: device}, state)
}

func (t *Test) askAboutLight(ctx context.Context, question Question, state map[string]interface{}) outcome {
	if err := t.setLight(question.Subject, state); err != nil {
		return refused(err)
	}
	return t.ask(ctx, question, "light_sent")
}

// ---- the end ---------------------------------------------------------------

func (t *Test) checkRestored(context.Context) outcome {
	if names := t.putBack(); len(names) > 0 {
		return failed("not_restored", names...)
	}
	if names := t.unknownBefore(); len(names) > 0 {
		return passed("restored_white", names...)
	}
	if slices.ContainsFunc(t.settings, func(setting *setting) bool { return setting.isHeld }) {
		return passed("restored_usb_on")
	}
	return passed("restored")
}

// ---- shared steps ----------------------------------------------------------

// checkKept writes every value, ending on the one from before. That the
// firmware keeps them does not show what they do, so the best result is
// Unconfirmed with keptDetail.
func checkKept[V comparable](ctx context.Context, t *Test, target *setting, values []V, keptDetail string) outcome {
	order := slices.DeleteFunc(slices.Clone(values), func(value V) bool { return interface{}(value) == target.before })
	if before, ok := target.before.(V); ok {
		order = append(order, before)
	}
	for _, value := range order {
		if isKept, err := t.keeps(ctx, target, value); err != nil {
			return refused(err)
		} else if !isKept {
			return failed("not_kept")
		}
	}
	return unconfirmed(keptDetail)
}

// ask turns the owner's answer into the outcome; without one, the setting
// was sent and that is all there is to say (sentDetail).
func (t *Test) ask(ctx context.Context, question Question, sentDetail string) outcome {
	if question.Args == nil {
		question.Args = []string{}
	}
	question.Answers = []Answer{Yes, No}
	switch t.ui.Ask(ctx, question) {
	case Yes:
		return passed("owner_saw")
	case No:
		return failed("owner_did_not_see")
	}
	return unconfirmed(sentDetail)
}

// refused is the outcome of a call acerd did not carry out.
func refused(err error) outcome {
	var clientError *client.Error
	if errors.As(err, &clientError) {
		switch clientError.Kind {
		case "AccessDenied":
			return skipped("not_authorized")
		case "NotAllowed":
			return skipped("not_allowed", clientError.Msg)
		}
	}
	return failed("error", err.Error())
}
