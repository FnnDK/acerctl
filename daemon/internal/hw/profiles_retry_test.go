package hw

import (
	"bytes"
	"errors"
	"io/fs"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
)

// The supported-profiles read after boot: a transient firmware error is
// retried, while "not supported" and a missing file are final at once.
func TestReadSupportedRetries(t *testing.T) {
	savedRetry, oldRead := profilesRetry, profilesRead
	profilesRetry.delay = 0
	t.Cleanup(func() { profilesRetry, profilesRead = savedRetry, oldRead })

	const list = "low-power quiet balanced balanced-performance"
	for _, tc := range []struct {
		name      string
		errs      []error // one per call; nil means the list is read
		calls     int
		isSuccess bool
	}{
		{"transient then ok", []error{syscall.EIO, syscall.EIO, nil}, 3, true},
		{"always failing", []error{syscall.EIO, syscall.EIO, syscall.EIO, syscall.EIO, syscall.EIO}, 5, false},
		{"not supported", []error{syscall.EOPNOTSUPP}, 1, false},
		{"module not loaded", []error{&fs.PathError{Op: "open", Err: fs.ErrNotExist}}, 1, false},
	} {
		calls := 0
		profilesRead = func(string) (string, error) {
			err := tc.errs[calls]
			calls++
			if err != nil {
				return "", err
			}
			return list, nil
		}
		supported, err := readSupported("supported_profiles")
		if calls != tc.calls || (err == nil) != tc.isSuccess || (tc.isSuccess && supported != list) {
			t.Errorf("%s: %d calls, %q, %v", tc.name, calls, supported, err)
		}
		if !tc.isSuccess && err != nil && !errors.Is(err, tc.errs[len(tc.errs)-1]) {
			t.Errorf("%s: err %v is not the last one", tc.name, err)
		}
	}
}

// TestProbeNoTurboAfterBootFailure is the ANV15-52 boot of 2026-10-21: the
// firmware failed the supported-profiles call right after boot, the daemon
// took acer_wmi's list and offered Turbo, which the firmware rejects. With
// the read failing a few times and then answering, the probe must still end
// with the firmware's list; failing for good, it must say the list is not the
// firmware's.
func TestProbeNoTurboAfterBootFailure(t *testing.T) {
	savedRetry, oldRead := profilesRetry, profilesRead
	profilesRetry.delay = 0
	t.Cleanup(func() { profilesRetry, profilesRead = savedRetry, oldRead })

	dir := t.TempDir()
	copyTree(t, "testdata/models/ANV15-52/root", dir)
	Root = dir
	t.Cleanup(func() { Root = "" })

	for _, tc := range []struct {
		name           string
		failures       int
		isFromFirmware bool
	}{
		{"fails twice, then answers", 2, true},
		{"never answers", 99, false},
	} {
		left := tc.failures
		profilesRead = func(path string) (string, error) {
			if filepath.Base(path) == "supported_profiles" && left > 0 {
				left--
				return "", syscall.EIO
			}
			return readStr(path)
		}
		hardware := Probe()
		if hardware.Profiles == nil {
			t.Fatalf("%s: no profiles", tc.name)
		}
		got := hardware.Profiles.Supported()
		if hardware.Profiles.FromFirmware() != tc.isFromFirmware {
			t.Errorf("%s: FromFirmware = %v, profiles %v", tc.name, hardware.Profiles.FromFirmware(), got)
		}
		if tc.isFromFirmware && slices.Contains(got, "performance") {
			t.Errorf("%s: Turbo (performance) offered: %v", tc.name, got)
		}
	}
}

// TestProbeProfilesWarning: taking the driver's list, the probe says why, as
// the module being absent and the firmware failing the read need different
// fixes.
func TestProbeProfilesWarning(t *testing.T) {
	savedRetry, oldRead, oldLog := profilesRetry, profilesRead, slog.Default()
	profilesRetry.delay = 0
	t.Cleanup(func() { profilesRetry, profilesRead = savedRetry, oldRead; slog.SetDefault(oldLog) })

	dir := t.TempDir()
	copyTree(t, "testdata/models/ANV15-52/root", dir)
	Root = dir
	t.Cleanup(func() { Root = "" })

	for _, tc := range []struct {
		name, want string
		err        error
	}{
		{"module not loaded", "acer-wmi-extras absent", &fs.PathError{Op: "open", Err: fs.ErrNotExist}},
		{"read failing", "could not be read", syscall.EIO},
	} {
		profilesRead = func(string) (string, error) { return "", tc.err }
		var log bytes.Buffer
		slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
		if profiles := probeProfiles(); profiles == nil || profiles.isFromFirmware {
			t.Fatalf("%s: got %+v", tc.name, profiles)
		}
		if !strings.Contains(log.String(), tc.want) {
			t.Errorf("%s: log lacks %q:\n%s", tc.name, tc.want, log.String())
		}
	}
}
