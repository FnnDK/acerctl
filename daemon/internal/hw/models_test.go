package hw

import (
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "rewrite testdata/models/*/expected.json from the current code")

// TestModels runs Probe against each fixture tree in testdata/models (a copy,
// so writes stay in the test), reads every backend it found, makes one change
// through each and compares all of it, including the files written, with the
// model's expected.json. A change meant for one model that alters what a
// known model gets fails here; accept intended changes with
//
//	go test ./internal/hw -run TestModels -update
//
// and review the diff of expected.json.
func TestModels(t *testing.T) {
	roots, _ := filepath.Glob("testdata/models/*/root")
	if len(roots) == 0 {
		t.Fatal("no fixtures in testdata/models")
	}
	for _, source := range roots {
		model := filepath.Base(filepath.Dir(source))
		t.Run(model, func(t *testing.T) {
			dir := t.TempDir()
			copyTree(t, source, dir)
			before := snapshot(t, dir)
			Root = dir
			defer func() { Root = "" }()

			got := exercise(Probe())
			got["writes"] = changed(before, snapshot(t, dir))
			encoded, err := json.MarshalIndent(got, "", "  ")
			if err != nil {
				t.Fatal(err)
			}
			encoded = append(encoded, '\n')

			golden := filepath.Join(filepath.Dir(source), "expected.json")
			if *update {
				if err := os.WriteFile(golden, encoded, 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, err := os.ReadFile(golden)
			if err != nil {
				t.Fatalf("%v (create it with -update)", err)
			}
			if string(want) != string(encoded) {
				t.Errorf("%s differs from what the code gives now (-update accepts it):\n%s", golden, lineDiff(string(want), string(encoded)))
			}
		})
	}
}

// TestModelsKbdDMI checks each fixture made from a real machine against that
// machine's DMI type 170 table (dmi-170.txt, as dmidecode -t 170 -u prints it)
// with the rule acer-wmi-extras applies: a table that lists the keyboard
// backlight (code 0x84) as absent means no kbd_backlight_* attributes, even
// though the WMI keyboard call answers status 0 there. With the backlight
// present the attributes depend on that WMI answer, which a fixture does not
// keep, so only the table itself is checked.
func TestModelsKbdDMI(t *testing.T) {
	tables, _ := filepath.Glob("testdata/models/*/dmi-170.txt")
	if len(tables) == 0 {
		t.Fatal("no dmi-170.txt in testdata/models")
	}
	for _, tablePath := range tables {
		dir := filepath.Dir(tablePath)
		t.Run(filepath.Base(dir), func(t *testing.T) {
			text, err := os.ReadFile(tablePath)
			if err != nil {
				t.Fatal(err)
			}
			isListed, isPresent, err := kbdBacklightInDMI(string(text))
			if err != nil {
				t.Fatalf("%s: %v", tablePath, err)
			}
			attributes, _ := filepath.Glob(filepath.Join(dir, "root/sys/devices/platform/acer-wmi-extras/kbd_backlight_*"))
			if isListed && !isPresent && len(attributes) > 0 {
				t.Errorf("the DMI table lists no keyboard backlight, so acer-wmi-extras hides %v", attributes)
			}
		})
	}
}

// kbdBacklightInDMI decodes a DMI type 0xAA structure as acer-wmi-extras does:
// after the header, five u16 bitmaps of the functions present (communication,
// application, media, display, others), then { code, 2, u16 bit } entries.
func kbdBacklightInDMI(dmidecode string) (isListed, isPresent bool, err error) {
	var data []byte
	isInData := false
	for _, line := range strings.Split(dmidecode, "\n") {
		if strings.TrimSpace(line) == "Header and Data:" {
			isInData = true
			continue
		}
		if !isInData {
			continue
		}
		if !strings.HasPrefix(line, "\t\t") {
			break
		}
		for _, token := range strings.Fields(line) {
			value, err := strconv.ParseUint(token, 16, 8)
			if err != nil {
				return false, false, fmt.Errorf("byte %q: %v", token, err)
			}
			data = append(data, byte(value))
		}
	}
	if len(data) < 14 || data[0] != 0xAA || int(data[1]) != len(data) {
		return false, false, fmt.Errorf("not a complete type 170 structure (%d bytes)", len(data))
	}
	littleEndian16 := func(i int) uint16 { return uint16(data[i]) | uint16(data[i+1])<<8 }
	for i := 14; i+4 <= len(data); i += 4 {
		// The module only takes an entry whose second byte is 2 (every table
		// but the Aspire AV15-51's, which has 1 in all of them).
		if data[i] == 0x84 && data[i+1] == 2 {
			return true, littleEndian16(12)&littleEndian16(i+2) != 0, nil
		}
	}
	return false, false, nil
}

// exercise reads every backend of h, then changes each once, in a fixed order.
func exercise(hardware *Hardware) map[string]interface{} {
	out := map[string]interface{}{
		"capabilities": hardware.Capabilities(),
		"model":        hardware.Model,
		"setup":        hardware.Setup.Items(),
	}
	read := map[string]interface{}{}
	var actions []string
	record := func(what string, err error) {
		if err != nil {
			what += ": " + err.Error()
		}
		actions = append(actions, what)
	}

	if hardware.Profiles != nil {
		read["profile"], _ = hardware.Profiles.Current()
		supported := hardware.Profiles.Supported()
		profile := supported[len(supported)-1]
		record("profile "+profile, hardware.Profiles.Set(profile))
	}
	if hardware.Fans != nil {
		read["fans"], _ = hardware.Fans.State()
		if hardware.Fans.Controllable() {
			record("fans all max", hardware.Fans.SetMode("all", "max"))
			record("fan cpu 40%", hardware.Fans.SetSpeed("cpu", 40))
		}
	}
	if hardware.Thermal != nil {
		read["temps"], _ = hardware.Thermal.Temps()
	}
	if hardware.Keyboard != nil {
		timeout, _ := hardware.Keyboard.Timeout()
		isOn, _ := hardware.Keyboard.On()
		read["keyboard"] = map[string]interface{}{"timeout": timeout, "on": isOn}
		record("keyboard timeout 0", hardware.Keyboard.SetTimeout(0))
	}
	if hardware.USB != nil {
		read["usb_charging"], _ = hardware.USB.Get()
		record("usb charging 20%", hardware.USB.Set(20))
	}
	for _, setting := range []struct {
		name    string
		backend Switch
	}{{"lcd_overdrive", hardware.Overdrive}, {"boot_sound", hardware.BootSound}} {
		if setting.backend == nil {
			continue
		}
		isOn, _ := setting.backend.IsOn()
		read[setting.name] = isOn
		record(fmt.Sprintf("%s %v", strings.ReplaceAll(setting.name, "_", " "), !isOn), setting.backend.SetOn(!isOn))
	}
	if hardware.BatteryCtl != nil {
		isLimited, _ := hardware.BatteryCtl.ChargeLimit()
		isCalibrating, _ := hardware.BatteryCtl.Calibrating()
		read["battery_control"] = map[string]interface{}{"charge_limit": isLimited, "calibrating": isCalibrating}
		if hardware.BatteryCtl.HasChargeLimit() {
			record(fmt.Sprintf("charge limit %v", !isLimited), hardware.BatteryCtl.SetChargeLimit(!isLimited))
		}
		if hardware.BatteryCtl.HasCalibration() {
			record("calibration on", hardware.BatteryCtl.SetCalibrating(true))
		}
	}
	if hardware.Battery != nil {
		read["power"], _ = hardware.Battery.Power()
		healthInfo, err := hardware.Battery.Health()
		if err == nil {
			health := map[string]interface{}{"cycles": healthInfo.Cycles, "full_uwh": healthInfo.Full, "design_uwh": healthInfo.Design,
				"status": healthInfo.Status, "voltage_mv": healthInfo.Voltage, "current_ma": healthInfo.Current}
			if !math.IsNaN(healthInfo.Temp) {
				health["temp"] = healthInfo.Temp
			}
			read["health"] = health
		}
	}
	for _, it := range hardware.Setup.Items() {
		if it.State == "needed" && it.ID != "signing_key" {
			_, err := hardware.Setup.Apply(it.ID)
			record("setup "+it.ID, err)
		}
	}
	out["read"] = read
	out["actions"] = actions
	return out
}

func copyTree(t *testing.T, source, destination string) {
	t.Helper()
	err := filepath.WalkDir(source, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		relativePath, _ := filepath.Rel(source, path)
		target := filepath.Join(destination, relativePath)
		if entry.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		contents, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, contents, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
}

// snapshot maps each file of the tree (real path) to its content.
func snapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		contents, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		files[strings.TrimPrefix(path, dir)] = string(contents)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// changed lists the files that are new or different after the actions.
func changed(before, after map[string]string) map[string]string {
	out := map[string]string{}
	for path, contents := range after {
		if previous, ok := before[path]; !ok || previous != contents {
			out[path] = contents
		}
	}
	return out
}

// lineDiff prints the lines that differ, with their line numbers.
func lineDiff(want, got string) string {
	wantLines, gotLines := strings.Split(want, "\n"), strings.Split(got, "\n")
	var diff strings.Builder
	for i := 0; i < len(wantLines) || i < len(gotLines); i++ {
		var wantLine, gotLine string
		if i < len(wantLines) {
			wantLine = wantLines[i]
		}
		if i < len(gotLines) {
			gotLine = gotLines[i]
		}
		if wantLine != gotLine {
			fmt.Fprintf(&diff, "%4d - %s\n     + %s\n", i+1, wantLine, gotLine)
		}
	}
	return diff.String()
}
