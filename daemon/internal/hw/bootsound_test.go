package hw

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestProbeBootSound: the switch exists only where acer-wmi-extras shows
// boot_sound, which it does only when the firmware answers misc setting 6
// (none of the real fixtures has it), and a change is written there.
func TestProbeBootSound(t *testing.T) {
	dir := t.TempDir()
	copyTree(t, "testdata/models/ANV15-52/root", dir)
	Root = dir
	t.Cleanup(func() { Root = "" })

	if hardware := Probe(); hardware.BootSound != nil || hardware.Capabilities()["boot_sound"] != nil {
		t.Fatal("boot sound found without the boot_sound attribute")
	}

	attribute := filepath.Join(dir, extrasDir, "boot_sound")
	if err := os.WriteFile(attribute, []byte("1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	hardware := Probe()
	if hardware.BootSound == nil || hardware.Capabilities()["boot_sound"] != true {
		t.Fatalf("boot sound not found: capabilities %v", hardware.Capabilities())
	}
	if isOn, err := hardware.BootSound.IsOn(); err != nil || !isOn {
		t.Fatalf("IsOn = %v, %v; want true", isOn, err)
	}
	if err := hardware.BootSound.SetOn(false); err != nil {
		t.Fatal(err)
	}
	if written, _ := os.ReadFile(attribute); strings.TrimSpace(string(written)) != "0" {
		t.Errorf("wrote %q, want 0", written)
	}
}

// TestSimulatedBootSound: the simulated PHN16-72 has the switch, on as the
// firmware ships it, and keeps what is set; the simulated Nitro does not.
func TestSimulatedBootSound(t *testing.T) {
	predator, _ := Simulate("PHN16-72")
	if predator.Capabilities()["boot_sound"] != true {
		t.Fatal("PHN16-72: no boot_sound capability")
	}
	if isOn, _ := predator.BootSound.IsOn(); !isOn {
		t.Error("PHN16-72: boot sound starts off")
	}
	if err := predator.BootSound.SetOn(false); err != nil {
		t.Fatal(err)
	}
	if isOn, _ := predator.BootSound.IsOn(); isOn {
		t.Error("PHN16-72: still on after SetOn(false)")
	}
	nitro, _ := Simulate("ANV15-52")
	if nitro.BootSound != nil {
		t.Error("ANV15-52: boot sound simulated")
	}
}
