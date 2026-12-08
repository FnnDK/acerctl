package update

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// Managers acerd can update with; "" is an install it cannot update (the
// scripts, the binary archive, a development build).
const (
	DNF       = "dnf"
	RPMOSTree = "rpm-ostree"
	APT       = "apt"
)

// The packages a release may hold, per format (packaging/rpm, packaging/deb).
var (
	rpmNames = []string{"acerctl", "acerctl-tray", "akmod-acerctl", "acerctl-kmod-common",
		"acer-control-center", "nitro-control-center", "predator-control-center"}
	debNames = []string{"acerctl", "acerctl-dkms", "acerctl-tray",
		"acer-control-center", "nitro-control-center", "predator-control-center"}
)

// Install is how acerctl is installed on this machine.
type Install struct {
	Manager  string
	Packages []string // the acerctl packages installed, "acerctl" first
}

// Unit is the transient systemd unit the package manager runs in.
const Unit = "acerctl-update.service"

// Hooks for tests.
var (
	statPath = func(p string) bool { _, err := os.Stat(p); return err == nil }
	lookPath = func(name string) bool { _, err := exec.LookPath(name); return err == nil }
	output   = func(name string, args ...string) ([]byte, error) { return exec.Command(name, args...).Output() }
)

// Detect finds the package manager the same way install.sh does and the
// acerctl packages it has installed. Without the acerctl package itself
// the install is not one acerd can update.
func Detect() Install {
	var m string
	switch {
	case statPath("/run/ostree-booted"):
		m = RPMOSTree
	case lookPath("dnf"):
		m = DNF
	case lookPath("apt-get"):
		m = APT
	default:
		return Install{}
	}
	var pkgs []string
	if m == APT {
		// unknown names go to stderr; known ones print their status
		out, _ := output("dpkg-query", append([]string{"-W", "-f", "${Package} ${db:Status-Abbrev}\n"}, debNames...)...)
		for _, line := range strings.Split(string(out), "\n") {
			f := strings.Fields(line)
			if len(f) == 2 && f[1] == "ii" && contains(debNames, f[0]) {
				pkgs = append(pkgs, f[0])
			}
		}
	} else {
		// missing ones print "package X is not installed" on stdout
		out, _ := output("rpm", append([]string{"-q", "--qf", "%{NAME}\n"}, rpmNames...)...)
		for _, line := range strings.Split(string(out), "\n") {
			if contains(rpmNames, line) && !contains(pkgs, line) {
				pkgs = append(pkgs, line)
			}
		}
	}
	if !contains(pkgs, "acerctl") {
		return Install{}
	}
	return Install{Manager: m, Packages: pkgs}
}

// Files picks, for each installed package, its file in the release.
func Files(in Install, version string, sums map[string]string) ([]string, error) {
	var out []string
	for _, p := range in.Packages {
		var found []string
		for name := range sums {
			if matches(in.Manager, p, version, name) {
				found = append(found, name)
			}
		}
		if len(found) != 1 {
			return nil, fmt.Errorf("release %s has %d files for %s (expected one): update with install.sh", version, len(found), p)
		}
		out = append(out, found[0])
	}
	return out, nil
}

func matches(manager, pkg, version, name string) bool {
	if manager == APT {
		return name == pkg+"_"+version+"_amd64.deb" || name == pkg+"_"+version+"_all.deb"
	}
	// <name>-<version>-<release>.<arch>.rpm; the release holds no dash, so
	// "acerctl-0.1.11-" does not match acerctl-tray's file
	rest, ok := strings.CutPrefix(name, pkg+"-"+version+"-")
	if !ok || strings.Contains(rest, "-") {
		return false
	}
	return strings.HasSuffix(rest, ".x86_64.rpm") || strings.HasSuffix(rest, ".noarch.rpm")
}

// Command is the package manager call that replaces the installed packages
// with the downloaded files (the same calls as install.sh).
func Command(in Install, paths []string) []string {
	switch in.Manager {
	case RPMOSTree:
		// local packages cannot be upgraded in place: the old ones leave in
		// the same transaction
		argv := []string{"rpm-ostree", "install", "--idempotent"}
		for _, p := range in.Packages {
			argv = append(argv, "--uninstall="+p)
		}
		return append(argv, paths...)
	case DNF:
		return append([]string{"dnf", "install", "-y"}, paths...)
	case APT:
		return append([]string{"apt-get", "install", "-y"}, paths...)
	}
	return nil
}

// Pending describes the install running (or done) in Unit, kept in dir so
// that a restarted acerd picks it up: the packages restart acerd in the
// middle of the transaction.
type Pending struct {
	Version string `json:"version"`
	Manager string `json:"manager"`
	BootID  string `json:"boot_id"`
}

const (
	pendingFile = "pending.json"
	statusFile  = "status"
	logFile     = "log"
)

// Start writes p and starts argv in Unit, outside acerd's sandbox and
// cgroup. The unit writes the output to dir/log and the exit status to
// dir/status.
func Start(dir string, p Pending, argv []string) error {
	b, _ := json.Marshal(p)
	if err := os.WriteFile(filepath.Join(dir, pendingFile), b, 0o644); err != nil {
		return err
	}
	os.Remove(filepath.Join(dir, statusFile))
	q := func(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
	var cmd []string
	for _, a := range argv {
		cmd = append(cmd, q(a))
	}
	d := q(dir)
	script := fmt.Sprintf("exec >%s/%s 2>&1; %s; echo $? >%s/%s.tmp && mv %s/%s.tmp %s/%s",
		d, logFile, strings.Join(cmd, " "), d, statusFile, d, statusFile, d, statusFile)
	out, err := exec.Command("systemd-run", "--unit="+Unit, "--description=acerctl update",
		// KillMode=process: akmods builds the module in the background
		// after dnf returns, so the unit's end must not kill it
		"--collect", "--quiet", "--property=KillMode=process", "--setenv=DEBIAN_FRONTEND=noninteractive",
		"/bin/sh", "-c", script).CombinedOutput()
	if err != nil {
		os.Remove(filepath.Join(dir, pendingFile))
		return fmt.Errorf("systemd-run: %v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// Running reports whether Unit is still at work.
func Running() bool {
	out, _ := exec.Command("systemctl", "is-active", Unit).Output()
	s := strings.TrimSpace(string(out))
	return s == "active" || s == "activating" || s == "deactivating"
}

// ReadPending returns the install recorded in dir, if any.
func ReadPending(dir string) (Pending, bool) {
	var p Pending
	b, err := os.ReadFile(filepath.Join(dir, pendingFile))
	if err != nil || json.Unmarshal(b, &p) != nil {
		return p, false
	}
	return p, true
}

// ReadStatus returns the exit status Unit wrote, once it has.
func ReadStatus(dir string) (int, bool) {
	b, err := os.ReadFile(filepath.Join(dir, statusFile))
	if err != nil {
		return 0, false
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(b)))
	return n, err == nil
}

// LogTail is the last n non-empty lines of the package manager's output.
func LogTail(dir string, n int) string {
	b, _ := os.ReadFile(filepath.Join(dir, logFile))
	var lines []string
	for _, l := range strings.Split(string(b), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			lines = append(lines, l)
		}
	}
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

// Clean removes the downloads; with all, the record of the install too
// (the log stays until the next update).
func Clean(dir string, all bool) {
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		n := e.Name()
		if n == logFile || (!all && (n == pendingFile || n == statusFile)) {
			continue
		}
		os.Remove(filepath.Join(dir, n))
	}
}

// BootID identifies the running boot: an rpm-ostree update is pending
// until the next one.
func BootID() string {
	b, _ := os.ReadFile("/proc/sys/kernel/random/boot_id")
	return strings.TrimSpace(string(b))
}

// ErrNoManager is returned for installs acerd cannot update.
var ErrNoManager = errors.New("acerctl was not installed from the release packages: update it with install.sh (see the README)")

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
