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
	hasPath    = func(path string) bool { _, err := os.Stat(path); return err == nil }
	hasCommand = func(name string) bool { _, err := exec.LookPath(name); return err == nil }
	readOutput = func(name string, args ...string) ([]byte, error) { return exec.Command(name, args...).Output() }
)

// Detect finds the package manager the same way install.sh does and the
// acerctl packages it has installed. Without the acerctl package itself
// the install is not one acerd can update.
func Detect() Install {
	var manager string
	switch {
	case hasPath("/run/ostree-booted"):
		manager = RPMOSTree
	case hasCommand("dnf"):
		manager = DNF
	case hasCommand("apt-get"):
		manager = APT
	default:
		return Install{}
	}
	var packages []string
	if manager == APT {
		// unknown names go to stderr; known ones print their status
		queryOutput, _ := readOutput("dpkg-query", append([]string{"-W", "-f", "${Package} ${db:Status-Abbrev}\n"}, debNames...)...)
		for _, line := range strings.Split(string(queryOutput), "\n") {
			fields := strings.Fields(line)
			if len(fields) == 2 && fields[1] == "ii" && contains(debNames, fields[0]) {
				packages = append(packages, fields[0])
			}
		}
	} else {
		// missing ones print "package X is not installed" on stdout
		queryOutput, _ := readOutput("rpm", append([]string{"-q", "--qf", "%{NAME}\n"}, rpmNames...)...)
		for _, line := range strings.Split(string(queryOutput), "\n") {
			if contains(rpmNames, line) && !contains(packages, line) {
				packages = append(packages, line)
			}
		}
	}
	if !contains(packages, "acerctl") {
		return Install{}
	}
	return Install{Manager: manager, Packages: packages}
}

// Files picks, for each installed package, its file in the release.
func Files(install Install, version string, sums map[string]string) ([]string, error) {
	var files []string
	for _, packageName := range install.Packages {
		var matchingFiles []string
		for name := range sums {
			if isReleaseFile(install.Manager, packageName, version, name) {
				matchingFiles = append(matchingFiles, name)
			}
		}
		if len(matchingFiles) != 1 {
			return nil, fmt.Errorf("release %s has %d files for %s (expected one): update with install.sh", version, len(matchingFiles), packageName)
		}
		files = append(files, matchingFiles[0])
	}
	return files, nil
}

func isReleaseFile(manager, pkg, version, name string) bool {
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
// with the downloaded files (the same calls as install.sh). isDowngrade: the
// files are older than what is installed, which dnf and apt only do when
// asked; rpm-ostree replaces them either way.
func Command(install Install, paths []string, isDowngrade bool) []string {
	switch install.Manager {
	case RPMOSTree:
		// local packages cannot be upgraded in place: the old ones leave in
		// the same transaction
		argv := []string{"rpm-ostree", "install", "--idempotent"}
		for _, packageName := range install.Packages {
			argv = append(argv, "--uninstall="+packageName)
		}
		return append(argv, paths...)
	case DNF:
		if isDowngrade {
			return append([]string{"dnf", "downgrade", "-y"}, paths...)
		}
		return append([]string{"dnf", "install", "-y"}, paths...)
	case APT:
		if isDowngrade {
			return append([]string{"apt-get", "install", "-y", "--allow-downgrades"}, paths...)
		}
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
func Start(dir string, pending Pending, argv []string) error {
	pendingJSON, _ := json.Marshal(pending)
	if err := os.WriteFile(filepath.Join(dir, pendingFile), pendingJSON, 0o644); err != nil {
		return err
	}
	os.Remove(filepath.Join(dir, statusFile))
	quote := func(text string) string { return "'" + strings.ReplaceAll(text, "'", `'\''`) + "'" }
	var quotedArgs []string
	for _, arg := range argv {
		quotedArgs = append(quotedArgs, quote(arg))
	}
	quotedDir := quote(dir)
	script := fmt.Sprintf("exec >%s/%s 2>&1; %s; echo $? >%s/%s.tmp && mv %s/%s.tmp %s/%s",
		quotedDir, logFile, strings.Join(quotedArgs, " "), quotedDir, statusFile, quotedDir, statusFile, quotedDir, statusFile)
	output, err := exec.Command("systemd-run", "--unit="+Unit, "--description=acerctl update",
		// KillMode=process: akmods builds the module in the background
		// after dnf returns, so the unit's end must not kill it
		"--collect", "--quiet", "--property=KillMode=process", "--setenv=DEBIAN_FRONTEND=noninteractive",
		"/bin/sh", "-c", script).CombinedOutput()
	if err != nil {
		os.Remove(filepath.Join(dir, pendingFile))
		return fmt.Errorf("systemd-run: %v: %s", err, strings.TrimSpace(string(output)))
	}
	return nil
}

// Running reports whether Unit is still at work.
func Running() bool {
	output, _ := exec.Command("systemctl", "is-active", Unit).Output()
	state := strings.TrimSpace(string(output))
	return state == "active" || state == "activating" || state == "deactivating"
}

// ReadPending returns the install recorded in dir, if any.
func ReadPending(dir string) (Pending, bool) {
	var pending Pending
	content, err := os.ReadFile(filepath.Join(dir, pendingFile))
	if err != nil || json.Unmarshal(content, &pending) != nil {
		return pending, false
	}
	return pending, true
}

// ReadStatus returns the exit status Unit wrote, once it has.
func ReadStatus(dir string) (int, bool) {
	content, err := os.ReadFile(filepath.Join(dir, statusFile))
	if err != nil {
		return 0, false
	}
	status, err := strconv.Atoi(strings.TrimSpace(string(content)))
	return status, err == nil
}

// LogTail is the last lineCount non-empty lines of the package manager's output.
func LogTail(dir string, lineCount int) string {
	content, _ := os.ReadFile(filepath.Join(dir, logFile))
	var lines []string
	for _, line := range strings.Split(string(content), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	if len(lines) > lineCount {
		lines = lines[len(lines)-lineCount:]
	}
	return strings.Join(lines, "\n")
}

// Clean removes the downloads; with removeRecord, the record of the install too
// (the log stays until the next update).
func Clean(dir string, removeRecord bool) {
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		name := entry.Name()
		if name == logFile || (!removeRecord && (name == pendingFile || name == statusFile)) {
			continue
		}
		os.Remove(filepath.Join(dir, name))
	}
}

// BootID identifies the running boot: an rpm-ostree update is pending
// until the next one.
func BootID() string {
	content, _ := os.ReadFile("/proc/sys/kernel/random/boot_id")
	return strings.TrimSpace(string(content))
}

// ErrNoManager is returned for installs acerd cannot update.
var ErrNoManager = errors.New("acerctl was not installed from the release packages: update it with install.sh (see the README)")

func contains(items []string, target string) bool {
	for _, item := range items {
		if item == target {
			return true
		}
	}
	return false
}
