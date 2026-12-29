package hw

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// TestAcerProfileBesideAnotherDriver is the Nitro ANV16-41 (issue #59), whose
// first platform profile is amd-pmf's: the modes come from acer_wmi's profile
// only, and while acer_wmi has none the setup offers predator_v4.
func TestAcerProfileBesideAnotherDriver(t *testing.T) {
	for _, tc := range []struct {
		name         string
		hasAcerWMI   bool
		wantPath     string
		wantSetupIDs []string
	}{
		{"amd-pmf only", false, "", []string{"acer_wmi"}},
		{"amd-pmf and acer-wmi", true, "/sys/class/platform-profile/platform-profile-1/profile", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			useFixture(t, "ANV16-41")
			if tc.hasAcerWMI {
				addAcerProfile(t)
			}

			var setupIDs []string
			for _, item := range (realSetup{}).Items() {
				setupIDs = append(setupIDs, item.ID)
			}
			if !slices.Equal(setupIDs, tc.wantSetupIDs) {
				t.Errorf("setup items %v, want %v", setupIDs, tc.wantSetupIDs)
			}

			profiles := probeProfiles()
			if tc.wantPath == "" {
				if profiles != nil {
					t.Errorf("took the profile %s", profiles.path)
				}
				return
			}
			if profiles == nil || profiles.path != tc.wantPath || !profiles.isFromFirmware {
				t.Fatalf("got %+v, want the firmware's modes on %s", profiles, tc.wantPath)
			}
		})
	}
}

// TestSetMovesEveryDriver: with two drivers the mode goes to the ACPI file,
// which sets both (the kernel does that, not this tree), and to Acer's alone
// when the file refuses it.
func TestSetMovesEveryDriver(t *testing.T) {
	useFixture(t, "ANV16-41")
	addAcerProfile(t)
	profiles := probeProfiles()

	if err := profiles.Set("balanced-performance"); err != nil {
		t.Fatal(err)
	}
	if shared, _ := readStr(platformProfileLegacyPath); shared != "balanced-performance" {
		t.Errorf("the ACPI file has %q, want balanced-performance", shared)
	}

	if err := os.Remove(rooted(platformProfileLegacyPath)); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(rooted(platformProfileLegacyPath), 0o755); err != nil { // a directory refuses the write
		t.Fatal(err)
	}
	if err := profiles.Set("performance"); err != nil {
		t.Fatal(err)
	}
	if current, _ := profiles.Current(); current != "performance" {
		t.Errorf("Acer's profile is %q, want performance", current)
	}
	if amdProfile, _ := readStr("/sys/class/platform-profile/platform-profile-0/profile"); amdProfile != "quiet" {
		t.Errorf("amd-pmf's profile changed to %q", amdProfile)
	}
}

// TestProcessorProfiles: amd-pmf's profile gives the modes only where the Acer
// firmware is known to have none, under acerd's names for them.
func TestProcessorProfiles(t *testing.T) {
	const amdProfile = "/sys/class/platform-profile/platform-profile-0/profile"
	addAMDProfile := func(t *testing.T) {
		addPlatformProfile(t, 0, "amd-pmf", "low-power balanced performance")
	}

	t.Run("no Acer modes", func(t *testing.T) {
		useFixture(t, "AV15-51")
		addAMDProfile(t)
		hardware := Probe()
		if hardware.Profiles == nil || !hardware.Profiles.FromProcessor() {
			t.Fatalf("got %+v, want amd-pmf's profiles", hardware.Profiles)
		}
		if hardware.WMIEvents != nil {
			t.Error("watches for the Turbo key without acer_wmi's profile")
		}
		if err := hardware.Profiles.Set("balanced-performance"); err != nil {
			t.Fatal(err)
		}
		if written, _ := readStr(amdProfile); written != "performance" {
			t.Errorf("wrote %q for balanced-performance, want performance", written)
		}
		for written, want := range map[string]string{
			"low-power": "low-power", "quiet": "low-power", "balanced": "balanced",
			"performance": "balanced-performance", "balanced-performance": "balanced-performance",
		} {
			if err := writeStr(amdProfile, written); err != nil {
				t.Fatal(err)
			}
			if current, _ := hardware.Profiles.Current(); current != want {
				t.Errorf("the driver's %s reads as %q, want %s", written, current, want)
			}
		}
	})

	t.Run("Acer modes not exposed yet", func(t *testing.T) {
		useFixture(t, "ANV16-41")
		if profiles := probeProcessorProfiles(); profiles != nil {
			t.Errorf("took %s for the modes", profiles.path)
		}
	})

	t.Run("companion module not loaded", func(t *testing.T) {
		useFixture(t, "AV15-51")
		addAMDProfile(t)
		if err := os.RemoveAll(rooted("/sys/module/acer_wmi_extras")); err != nil {
			t.Fatal(err)
		}
		if profiles := probeProcessorProfiles(); profiles != nil {
			t.Errorf("took %s without knowing whether the firmware has modes", profiles.path)
		}
	})
}

// TestAcerProfileWithoutClass: kernels before 6.14 only have the ACPI file.
func TestAcerProfileWithoutClass(t *testing.T) {
	useFixture(t, "ANV15-52")
	if err := os.RemoveAll(rooted("/sys/class/platform-profile")); err != nil {
		t.Fatal(err)
	}
	if path := acerProfilePath(); path != platformProfileLegacyPath {
		t.Errorf("got %q, want %s", path, platformProfileLegacyPath)
	}
}

// useFixture points Root at a copy of a model's tree for the test.
func useFixture(t *testing.T, model string) {
	t.Helper()
	dir := t.TempDir()
	copyTree(t, "testdata/models/"+model+"/root", dir)
	Root = dir
	t.Cleanup(func() { Root = "" })
}

// addAcerProfile adds what acer_wmi registers with predator_v4=1, next to the
// profile the tree already has.
func addAcerProfile(t *testing.T) {
	t.Helper()
	addPlatformProfile(t, 1, "acer-wmi", "low-power quiet balanced balanced-performance performance")
}

func addPlatformProfile(t *testing.T, number int, driver, choices string) {
	t.Helper()
	dir := rooted(fmt.Sprintf("/sys/class/platform-profile/platform-profile-%d", number))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for file, content := range map[string]string{"name": driver, "choices": choices, "profile": "balanced"} {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(content+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
