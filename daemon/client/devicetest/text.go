package devicetest

import (
	"fmt"
	"maps"
	"net/url"
	"os"
	"slices"
	"strings"

	"acerctl/daemon/client"
)

// The English texts, for the CLI and the report; the app has its own in
// both languages (gui/frontend/src/i18n.ts, test.*). {0}, {1}… are Args.

var settingNames = map[string]string{
	"mode": "mode", "fan/cpu": "CPU fan", "fan/gpu": "GPU fan", "charge_limit": "charge limit", "usb_charging": "USB charging",
	"lcd_overdrive": "LCD overdrive", "boot_sound": "boot animation and sound", "keyboard_timeout": "keyboard light timeout",
	"light/keyboard": "keyboard lighting", "light/lightbar": "light bar", "light/logo": "lid logo",
}

var subjectNames = map[string]string{
	"low-power": "Eco", "quiet": "Quiet", "balanced": "Balanced", "balanced-performance": "Performance", "performance": "Turbo",
	"cpu": "CPU", "gpu": "GPU",
	"keyboard": "keyboard", "lightbar": "light bar", "logo": "lid logo",
}

// {0} is the subject.
var checkNames = map[string]string{
	"cpu_sensor":       "CPU temperature",
	"gpu_sensor":       "GPU temperature",
	"battery_sensor":   "Battery readings",
	"mode":             "Mode: {0}",
	"fan":              "Fan: {0}",
	"charge_limit":     "80 % charge limit",
	"usb_charging":     "USB charging while off",
	"calibration":      "Battery calibration",
	"lcd_overdrive":    "LCD overdrive",
	"boot_sound":       "Boot animation and sound",
	"keyboard_timeout": "Keyboard light timeout",
	"light_color":      "Lighting, {0}: colour",
	"light_effect":     "Lighting, {0}: effect",
	"light_speed":      "Lighting, {0}: speed",
	"light_direction":  "Lighting, {0}: direction",
	"light_wake":       "Lighting, {0}: off and on",
	"sense_key":        "Sense key",
	"turbo_key":        "Turbo key",
	"restore":          "Settings put back",
}

var detailTexts = map[string]string{
	"temperature":       "{0} °C",
	"battery_reading":   "{0} °C, {1} V",
	"no_reading":        "no plausible reading",
	"gpu_asleep":        "the GPU is asleep, and the test does not wake it",
	"mode_kept":         "set, and the firmware kept it",
	"mode_lost":         "set, but the laptop went to {0}",
	"needs_battery":     "only on battery, and the charger stayed in",
	"needs_ac":          "only with the charger, and it stayed out",
	"needs_charge":      "needs {0} % of charge",
	"fan_speeds":        "{0} rpm at full speed, {1} rpm at {2} %",
	"fan_same_speed":    "the speed did not follow: {0} rpm at full speed, {1} rpm at {2} %",
	"too_hot":           "the CPU is at {0} °C: repeat with the laptop idle",
	"limit_holding":     "on, and not charging at {0} %",
	"limit_kept":        "kept by the firmware, not seen holding; that takes the charger and {0} % of charge",
	"limit_not_holding": "on, but still charging at {0} %",
	"charge_now":        "at {0} %, goes on at {1} %",
	"discharge_now":     "at {0} %, goes on below {1} %",
	"takes_hours":       "not run: it takes hours",
	"usb_charging_kept": "kept by the firmware; charge a phone with the laptop off to confirm",
	"power_off_pending": "kept by the firmware; waiting for you to shut the laptop down with a phone plugged in",
	"overdrive_kept":    "kept by the firmware; its effect cannot be measured here",
	"boot_sound_kept":   "kept by the firmware; it shows at the next start",
	"timeout_kept":      "kept by the firmware, not seen working",
	"not_kept":          "the firmware did not keep the value",
	"light_sent":        "sent, not seen by anyone",
	"light_locked":      "changes are off until the lighting test (docs/hardware-reports.md)",
	"key_pressed":       "press received",
	"key_not_seen":      "no press received in {0} s",
	"owner_saw":         "seen working",
	"owner_did_not_see": "did not do what it should",
	"not_answered":      "not answered",
	"not_authorized":    "not authorized",
	"not_allowed":       "{0}",
	"error":             "{0}",
	"stopped":           "the test was stopped",
	"restored":          "everything is as it was",
	"restored_white":    "as it was; {0} left plain white, as its state before the test is unknown",
	"restored_usb_on":   "everything is as it was, but USB charging, on until you shut the laptop down and answer",
	"not_restored":      "still changed: {0}",
}

// PowerOffSteps are what the owner does after the test when they accept it.
const PowerOffSteps = "unplug the charger, connect a phone to the USB port (the one with a battery or lightning mark, if there is one), shut the laptop down (a restart is not enough), wait a minute, turn it on and run acerctl test again, or open the app's Settings, to say whether the phone charged."

// {0} is the subject, {1} the first of Args.
var questionTexts = map[string]string{
	"keyboard_timeout": "Turn the keyboard light on, press Shift, then leave the keyboard alone for {1} seconds. Did the light go out?",
	"light_color":      "Is the whole {0} red?",
	"light_zones":      "Do the {0} zones show red, green, blue and white, from left to right?",
	"light_effect":     "Is the {0} breathing green, slowly?",
	"light_speed":      "Is the {0} breathing much faster now?",
	"light_direction":  "Is the effect on the {0} moving to the right?",
	"light_wake":       "Did the {0} go dark for a moment and come back blue?",
	"sense_key":        "Press the Sense key (N, Predator or Acer logo). The app may open or the mode may change.",
	"turbo_key":        "Press the Turbo key.",
	"unplug_charger":   "Unplug the charger, for what only works on battery.",
	"plug_charger":     "Plug the charger in.",
	"charge":           "Leave the charger in until the battery reaches {1} %. It can take a while; the test goes on by itself.",
	"discharge":        "Leave the charger out until the battery is below {1} %. The test goes on by itself.",
	"power_off":        "USB charging only shows with the laptop off. After the test: " + PowerOffSteps + " Will you do it?",
	"powered_off":      "Did the phone charge with the laptop off?",
}

func fillText(text string, args ...string) string {
	for i, arg := range args {
		text = strings.ReplaceAll(text, fmt.Sprintf("{%d}", i), arg)
	}
	return text
}

// Name is the check's name in English.
func (c Check) Name() string { return fillText(checkNames[c.Kind], subjectNames[c.Subject]) }

// DetailText says in English what was measured, or why it failed or was
// not tried; "" while there is nothing to say.
func (c Check) DetailText() string {
	args := slices.Clone(c.Args)
	switch c.Detail {
	case "mode_lost":
		if name := subjectNames[args[0]]; name != "" {
			args[0] = name
		}
	case "not_restored", "restored_white": // every arg is a setting
		for i, name := range args {
			args[i] = settingNames[name]
		}
		args = []string{strings.Join(args, ", ")}
	}
	return fillText(detailTexts[c.Detail], args...)
}

// Text is the question in English.
func (q Question) Text() string {
	return fillText(questionTexts[q.Kind], append([]string{subjectNames[q.Subject]}, q.Args...)...)
}

// ---- report ----------------------------------------------------------------

// statusMarks are the report's marks, plain ASCII to survive any paste.
var statusMarks = map[Status]string{Passed: "ok", Failed: "FAIL", Unconfirmed: "?", Skipped: "-", Pending: " ", Running: " "}

// Summary counts the results in English, without the check that puts the
// settings back unless it failed.
func (t *Test) Summary() string {
	passedCount := t.Count(Passed)
	if last := t.checks[len(t.checks)-1]; last.Status == Passed {
		passedCount--
	}
	return fmt.Sprintf("%d passed, %d failed, %d not confirmed, %d not tried", passedCount, t.Count(Failed), t.Count(Unconfirmed), t.Count(Skipped))
}

// Report is the text to attach to a GitHub issue: the laptop, the results
// and what the firmware does not offer. No personal data: no host or user
// name, serial number or address.
func (t *Test) Report() (string, error) {
	system, err := t.property(client.IfSystem, "Model")
	if err != nil {
		return "", err
	}
	version, err := t.property(client.IfSystem, "Version")
	if err != nil {
		return "", err
	}
	model := client.PlainMap(system)
	var modules []string
	if versions, ok := model["modules"].(map[string]string); ok {
		for _, name := range slices.Sorted(maps.Keys(versions)) {
			modules = append(modules, name+" "+versions[name])
		}
	}
	var report strings.Builder
	fmt.Fprintf(&report, "acerctl test report\nmodel: %v %v\nBIOS: %v\nkernel: %v\ndistribution: %s\nacerctl: %v\nmodules: %s\n",
		model["vendor"], model["product"], model["bios"], model["kernel"], distribution(), version, strings.Join(modules, ", "))
	fmt.Fprintf(&report, "result: %s\n\n", t.Summary())
	for _, check := range t.checks {
		fmt.Fprintf(&report, "[%-4s] %s: %s\n", statusMarks[check.Status], check.Name(), check.DetailText())
	}
	if missing := t.missingFeatures(); len(missing) > 0 {
		fmt.Fprintf(&report, "\nnot offered on this laptop: %s\n", strings.Join(missing, ", "))
	}
	return report.String(), nil
}

// missingFeatures names what acerctl can do and this laptop does not offer.
func (t *Test) missingFeatures() []string {
	features := []struct{ capability, name string }{
		{"profiles", "modes"}, {"fans", "fan control"}, {"kbd_backlight", "keyboard light timeout"},
		{"usb_charging", "USB charging while off"}, {"lcd_overdrive", "LCD overdrive"}, {"boot_sound", "boot animation and sound"},
		{"lighting", "RGB lighting"}, {"sense_key", "Sense key"}, {"turbo_key", "Turbo key (unknown until its first press)"},
	}
	var missing []string
	for _, feature := range features {
		if !t.has(feature.capability) {
			missing = append(missing, feature.name)
		}
	}
	if !t.batteryHas("charge_limit") {
		missing = append(missing, "80 % charge limit")
	}
	return missing
}

func distribution() string {
	contents, err := os.ReadFile("/etc/os-release")
	if err != nil {
		return "unknown"
	}
	for _, line := range strings.Split(string(contents), "\n") {
		if name, ok := strings.CutPrefix(line, "PRETTY_NAME="); ok {
			return strings.Trim(name, `"`)
		}
	}
	return "unknown"
}

// maxIssueURLLength is about what GitHub accepts; a longer report has to be
// pasted by hand.
const maxIssueURLLength = 7000

// IssueURL opens a "Test report" issue on GitHub with the model filled in,
// and the report too when given one that fits; nothing is sent until the
// owner submits it.
func (t *Test) IssueURL(report string) string {
	system, _ := t.property(client.IfSystem, "Model")
	product := fmt.Sprint(client.PlainMap(system)["product"])
	fields := url.Values{"template": {"test-report.yml"}, "title": {"Test report: " + product}, "model": {product}}
	link := "https://github.com/FnnDK/acerctl/issues/new?" + fields.Encode()
	if filled := link + "&" + (url.Values{"report": {report}}).Encode(); report != "" && len(filled) <= maxIssueURLLength {
		return filled
	}
	return link
}
