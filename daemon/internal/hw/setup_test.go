package hw

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestParseTestKey(t *testing.T) {
	cases := map[string]string{
		"/etc/pki/akmods/certs/public_key.der is already enrolled\n":                  "enrolled",
		"/etc/pki/akmods/certs/public_key.der is not enrolled\n":                      "notenrolled",
		"/etc/pki/akmods/certs/public_key.der is already in the enrollment request\n": "pending",
		"Failed to open /etc/pki/akmods/certs/public_key.der\n":                       "",
	}
	for out, want := range cases {
		if got := parseTestKey(out); got != want {
			t.Errorf("%q: got %q, want %q", out, got, want)
		}
	}
}

func TestPredatorV4In(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("other.conf", "options snd_hda_intel power_save=1\n# options acer_wmi predator_v4=1\n")
	write("acer.txt", "options acer_wmi predator_v4=1\n") // not a .conf: modprobe ignores it
	if predatorV4In(dir) {
		t.Fatal("found predator_v4 in a comment or a non-.conf file")
	}
	write("acer-wmi.conf", "options acer_wmi predator_v4=1 force_caps=0x1C26\n")
	if !predatorV4In(dir) {
		t.Fatal("missed options acer_wmi predator_v4=1")
	}
}

func TestIsDKMSPath(t *testing.T) {
	for path, want := range map[string]bool{
		"/lib/modules/6.12.48+deb13-amd64/updates/dkms/acer-wmi-extras.ko.xz\n":  true,
		"/lib/modules/7.0.0-38-generic/updates/dkms/acer-wmi-extras.ko.zst\n":    true,
		"/lib/modules/7.2.9-201.fc44.x86_64/extra/acerctl/acer-wmi-extras.ko.xz": false,
	} {
		if isDKMSPath(path) != want {
			t.Errorf("%s: want %v", path, want)
		}
	}
}

func TestWhyNotOnDisk(t *testing.T) {
	Root = t.TempDir()
	defer func() { Root = "" }()
	makeFile := func(path, content string) {
		fullPath := filepath.Join(Root, path)
		if err := os.MkdirAll(filepath.Dir(fullPath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(fullPath, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	makeFile("/proc/sys/kernel/osrelease", "6.12.48+deb13-amd64\n")
	if got := whyNotOnDisk(); got != "missing" {
		t.Fatalf("no package: got %q", got)
	}
	makeFile("/usr/src/acerctl-0.1.6/dkms.conf", "")
	if got := whyNotOnDisk(); got != "noheaders" {
		t.Fatalf("package, no headers: got %q", got)
	}
	makeFile("/lib/modules/6.12.48+deb13-amd64/build/Makefile", "")
	if got := whyNotOnDisk(); got != "notbuilt" {
		t.Fatalf("package and headers: got %q", got)
	}
}

func TestOneTimeCode(t *testing.T) {
	for i := 0; i < 50; i++ {
		code, err := oneTimeCode()
		if err != nil || !regexp.MustCompile(`^[1-9][0-9]$`).MatchString(code) {
			t.Fatalf("code %q, %v", code, err)
		}
	}
}

func TestSimSetup(t *testing.T) {
	setup := SimSetup()
	if len(setup.Items()) != 3 {
		t.Fatalf("items %v", setup.Items())
	}
	code, err := setup.Apply("signing_key")
	if err != nil || len(code) != 2 {
		t.Fatalf("code %q, %v", code, err)
	}
	for _, item := range setup.Items() {
		if item.ID == "signing_key" && item.State != "reboot" {
			t.Fatalf("state %q after apply", item.State)
		}
	}
}

func TestBlacklistItem(t *testing.T) {
	Root = t.TempDir()
	defer func() { Root = "" }()
	makeFile := func(path, content string) {
		fullPath := filepath.Join(Root, path)
		if err := os.MkdirAll(filepath.Dir(fullPath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(fullPath, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	currentItem := func() SetupItem {
		item, _ := blacklistItem()
		return item
	}
	damx := "/etc/modprobe.d/blacklist-acer_wmi.conf"
	makeFile(damx, "blacklist acer_wmi\n")
	if got := currentItem(); got.ID != "" {
		t.Fatalf("no Acer WMI device, got %+v", got)
	}
	makeFile("/sys/bus/wmi/devices/7A4DDFE7-5B5D-40B4-8595-4408E0CC7F56-8/modalias", "wmi:7A4DDFE7-5B5D-40B4-8595-4408E0CC7F56\n")
	makeFile("/proc/cmdline", "quiet splash root=x\n")
	makeFile("/etc/modprobe.d/other.conf", "# blacklist acer_wmi\ninstall acer_wmi /sbin/modprobe --ignore-install acer_wmi\noptions snd_hda_intel power_save=1\n")
	if got := currentItem(); got.State != "ask" || got.Detail != damx {
		t.Fatalf("DAMX file: got %+v", got)
	}

	// a file of the same name in /etc hides the package's one
	makeFile("/usr/lib/modprobe.d/blacklist-acer_wmi.conf", "blacklist acer_wmi\n")
	if got := currentItem(); got.State != "ask" || got.Detail != damx {
		t.Fatalf("hidden package file: got %+v", got)
	}
	makeFile("/usr/lib/modprobe.d/tool.conf", "install acer-wmi /bin/false\n")
	if got := currentItem(); got.State != "manual" || got.Detail != damx+" /usr/lib/modprobe.d/tool.conf" {
		t.Fatalf("package file: got %+v", got)
	}
	if err := unblockAcerWMI(); err == nil {
		t.Fatal("unblocked although a package file still blocks acer_wmi")
	}
	os.Remove(filepath.Join(Root, "/usr/lib/modprobe.d/tool.conf"))
	makeFile("/proc/cmdline", "quiet modprobe.blacklist=nouveau,acer_wmi\n")
	if got := currentItem(); got.State != "manual" || got.Detail != damx+" modprobe.blacklist=nouveau,acer_wmi" {
		t.Fatalf("command line: got %+v", got)
	}
	makeFile("/proc/cmdline", "quiet splash\n")

	// the DAMX file goes; elsewhere only the blocking line becomes a comment
	makeFile("/etc/modprobe.d/mixed.conf", "options acer_wmi force_caps=0x1C26\nblacklist acer_wmi\n")
	if err := unblockAcerWMI(); err != nil {
		t.Fatal(err)
	}
	// it hides the package's file of the same name, so it stays, commented
	if contents, _ := readFile(damx); string(contents) != "# Disabled by acerd (acerctl setup) so that acer_wmi loads: blacklist acer_wmi\n" {
		t.Fatalf("%s:\n%s", damx, contents)
	}
	mixed, _ := readFile("/etc/modprobe.d/mixed.conf")
	want := "options acer_wmi force_caps=0x1C26\n# Disabled by acerd (acerctl setup) so that acer_wmi loads: blacklist acer_wmi\n"
	if string(mixed) != want {
		t.Fatalf("mixed.conf:\n%s", mixed)
	}
	if other, _ := readFile("/etc/modprobe.d/other.conf"); !strings.Contains(string(other), "\ninstall acer_wmi /sbin/modprobe") {
		t.Fatalf("other.conf changed:\n%s", other)
	}
	if got := currentItem(); got.ID != "" { // under a fixture tree there is no reboot state
		t.Fatalf("after unblocking: got %+v", got)
	}

	// with nothing to hide, a blacklist-only file goes
	os.Remove(filepath.Join(Root, "/usr/lib/modprobe.d/blacklist-acer_wmi.conf"))
	makeFile(damx, "blacklist acer_wmi\n")
	if err := unblockAcerWMI(); err != nil {
		t.Fatal(err)
	}
	if exists(damx) {
		t.Fatal("the blacklist-only file is still there")
	}
}
