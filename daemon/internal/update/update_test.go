package update

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// Made with: openssl genpkey -algorithm ed25519 -out k.pem;
// openssl pkeyutl -sign -inkey k.pem -rawin -in SUMS -out SUMS.sig, the
// command the release workflow runs.
const (
	vecKey = "jKDOanssdj1oLtUwAR1T4AblsKK4DhinwdPXARkK3wA="
	vecMsg = "abc  acerctl-0.1.11-1.fc44.x86_64.rpm\n"
	vecSig = "OeGfq3OGqf756r0KmBDXIJttoqwXguFp6hc5NOC4dmKqohyFB8Kmp2S5+6xJ1Q541Ks5cnYpgc7ZObN9LlZ8Ag=="
)

func TestVerifyOpenSSLSignature(t *testing.T) {
	key := parseKey(vecKey)
	sig, _ := base64.StdEncoding.DecodeString(vecSig)
	if err := Verify([]byte(vecMsg), sig, key); err != nil {
		t.Fatalf("openssl signature: %v", err)
	}
	if err := Verify([]byte(vecMsg+"x"), sig, key); err == nil {
		t.Fatal("a changed SHA256SUMS verified")
	}
	if err := Verify([]byte(vecMsg), sig, nil); err == nil {
		t.Fatal("verified without a key")
	}
}

func TestNewer(t *testing.T) {
	for _, testCase := range []struct {
		candidate, current string
		want               bool
	}{
		{"0.1.11", "0.1.10", true},
		{"0.1.10", "0.1.9", true},
		{"0.2.0", "0.1.99", true},
		{"1.0.0", "0.9.9", true},
		{"0.1.10", "0.1.10", false},
		{"0.1.9", "0.1.10", false},
		{"0.1.0", "0.1.0-dev", true},
		{"0.1.1", "0.1.0-dev", true},
		{"0.0.9", "0.1.0-dev", false},
		{"0.1.11", "", true},
		{"0.1.11-rc1", "0.1.10", false},
		{"x", "0.1.10", false},
	} {
		if got := Newer(testCase.candidate, testCase.current); got != testCase.want {
			t.Errorf("Newer(%q, %q) = %v, want %v", testCase.candidate, testCase.current, got, testCase.want)
		}
	}
}

func TestParseRelease(t *testing.T) {
	release, err := parseRelease([]byte(`{"tag_name":"v0.1.11","html_url":"https://github.com/FnnDK/acerctl/releases/tag/v0.1.11",
		"assets":[{"name":"SHA256SUMS"},{"name":"SHA256SUMS.sig"},{"name":"acerctl-0.1.11.tar.gz"}]}`))
	if err != nil || release.Version != "0.1.11" || release.Tag != "v0.1.11" || !release.Signed {
		t.Fatalf("got %+v, %v", release, err)
	}
	release, _ = parseRelease([]byte(`{"tag_name":"v0.1.10","html_url":"https://evil.example/","assets":[{"name":"SHA256SUMS"}]}`))
	if release.Signed || release.URL != "https://github.com/FnnDK/acerctl/releases/tag/v0.1.10" {
		t.Fatalf("unsigned release or foreign URL: %+v", release)
	}
	if _, err := parseRelease([]byte(`{"tag_name":"v0.1.11/../x"}`)); err == nil {
		t.Fatal("odd tag accepted")
	}
}

func TestParseReleases(t *testing.T) {
	releases, err := parseReleases([]byte(`[
		{"tag_name":"v0.2.1","draft":true,"assets":[]},
		{"tag_name":"v0.2.0","prerelease":true,"published_at":"2026-12-16T12:56:19Z","body":"## New\r\n\r\n- one","assets":[{"name":"SHA256SUMS"},{"name":"SHA256SUMS.sig"}]},
		{"tag_name":"nightly","assets":[]},
		{"tag_name":"v0.1.10","html_url":"https://github.com/FnnDK/acerctl/releases/tag/v0.1.10","assets":[{"name":"SHA256SUMS"}]}]`))
	if err != nil || len(releases) != 2 {
		t.Fatalf("got %+v, %v", releases, err)
	}
	if newest := releases[0]; newest.Version != "0.2.0" || !newest.Prerelease || !newest.Signed || newest.Published != "2026-12-16T12:56:19Z" || newest.Notes != "## New\n\n- one" {
		t.Fatalf("pre-release: %+v", newest)
	}
	if oldest := releases[1]; oldest.Version != "0.1.10" || oldest.Prerelease || oldest.Signed {
		t.Fatalf("unsigned release: %+v", oldest)
	}
	if _, err := parseReleases([]byte(`{"message":"API rate limit exceeded"}`)); err == nil {
		t.Fatal("an error object read as a list")
	}
}

func TestParseSums(t *testing.T) {
	hash := strings.Repeat("ab", 32)
	hashesByName, err := ParseSums([]byte(hash + "  a.rpm\n" + hash + " *b_1_all.deb\n"))
	if err != nil || hashesByName["a.rpm"] != hash || hashesByName["b_1_all.deb"] != hash {
		t.Fatalf("got %v, %v", hashesByName, err)
	}
	for _, bad := range []string{hash + "  ../etc/passwd\n", hash + "  a/b.rpm\n", "zz  a.rpm\n", ""} {
		if _, err := ParseSums([]byte(bad)); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func releaseFiles(version string) map[string]string {
	hashesByName := map[string]string{}
	for _, name := range []string{
		"acerctl-" + version + "-1.fc44.x86_64.rpm", "acerctl-" + version + "-1.fc44.src.rpm",
		"acerctl-tray-" + version + "-1.fc44.x86_64.rpm", "akmod-acerctl-" + version + "-1.fc44.x86_64.rpm",
		"acerctl-kmod-common-" + version + "-1.fc44.noarch.rpm", "acerctl-kmod-" + version + "-1.fc44.src.rpm",
		"nitro-control-center-" + version + "-1.fc44.x86_64.rpm", "acer-control-center-" + version + "-1.fc44.x86_64.rpm",
		"acerctl_" + version + "_amd64.deb", "acerctl-dkms_" + version + "_all.deb", "acerctl-tray_" + version + "_amd64.deb",
		"nitro-control-center_" + version + "_amd64.deb", "acerctl-" + version + ".tar.gz",
	} {
		hashesByName[name] = strings.Repeat("0", 64)
	}
	return hashesByName
}

func TestFiles(t *testing.T) {
	sums := releaseFiles("0.1.11")
	got, err := Files(Install{Manager: RPMOSTree, Packages: []string{"acerctl", "acerctl-tray", "akmod-acerctl", "acerctl-kmod-common", "nitro-control-center"}}, "0.1.11", sums)
	want := []string{"acerctl-0.1.11-1.fc44.x86_64.rpm", "acerctl-tray-0.1.11-1.fc44.x86_64.rpm", "akmod-acerctl-0.1.11-1.fc44.x86_64.rpm",
		"acerctl-kmod-common-0.1.11-1.fc44.noarch.rpm", "nitro-control-center-0.1.11-1.fc44.x86_64.rpm"}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("rpm: got %v, %v", got, err)
	}
	got, err = Files(Install{Manager: APT, Packages: []string{"acerctl", "acerctl-dkms", "nitro-control-center"}}, "0.1.11", sums)
	want = []string{"acerctl_0.1.11_amd64.deb", "acerctl-dkms_0.1.11_all.deb", "nitro-control-center_0.1.11_amd64.deb"}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("deb: got %v, %v", got, err)
	}
	if _, err := Files(Install{Manager: DNF, Packages: []string{"acerctl", "predator-control-center"}}, "0.1.11", sums); err == nil {
		t.Fatal("a package missing from the release went unnoticed")
	}
}

func TestCommand(t *testing.T) {
	install := Install{Manager: RPMOSTree, Packages: []string{"acerctl", "akmod-acerctl"}}
	want := []string{"rpm-ostree", "install", "--idempotent", "--uninstall=acerctl", "--uninstall=akmod-acerctl", "/d/a.rpm", "/d/b.rpm"}
	for _, isDowngrade := range []bool{false, true} {
		if got := Command(install, []string{"/d/a.rpm", "/d/b.rpm"}, isDowngrade); !reflect.DeepEqual(got, want) {
			t.Fatalf("rpm-ostree (downgrade %v): %v", isDowngrade, got)
		}
	}
	for _, testCase := range []struct {
		manager     string
		isDowngrade bool
		want        []string
	}{
		{APT, false, []string{"apt-get", "install", "-y", "/d/a"}},
		{APT, true, []string{"apt-get", "install", "-y", "--allow-downgrades", "/d/a"}},
		{DNF, false, []string{"dnf", "install", "-y", "/d/a"}},
		{DNF, true, []string{"dnf", "downgrade", "-y", "/d/a"}},
	} {
		if got := Command(Install{Manager: testCase.manager}, []string{"/d/a"}, testCase.isDowngrade); !reflect.DeepEqual(got, testCase.want) {
			t.Fatalf("%s (downgrade %v): %v", testCase.manager, testCase.isDowngrade, got)
		}
	}
	if Command(Install{}, nil, false) != nil {
		t.Fatal("a command without a manager")
	}
}

func TestDetect(t *testing.T) {
	defer func(originalHasPath, originalHasCommand func(string) bool, originalReadOutput func(string, ...string) ([]byte, error)) {
		hasPath, hasCommand, readOutput = originalHasPath, originalHasCommand, originalReadOutput
	}(hasPath, hasCommand, readOutput)
	hasPath = func(path string) bool { return path == "/run/ostree-booted" }
	hasCommand = func(string) bool { return true }
	readOutput = func(name string, args ...string) ([]byte, error) {
		return []byte("acerctl\npackage acerctl-tray is not installed\nakmod-acerctl\nnitro-control-center\n"), errors.New("exit status 1")
	}
	if got := Detect(); got.Manager != RPMOSTree || !reflect.DeepEqual(got.Packages, []string{"acerctl", "akmod-acerctl", "nitro-control-center"}) {
		t.Fatalf("rpm-ostree: %+v", got)
	}
	hasPath = func(string) bool { return false }
	hasCommand = func(name string) bool { return name == "apt-get" }
	readOutput = func(name string, args ...string) ([]byte, error) {
		return []byte("acerctl ii \nacerctl-dkms ii \nacerctl-tray un \n"), nil
	}
	if got := Detect(); got.Manager != APT || !reflect.DeepEqual(got.Packages, []string{"acerctl", "acerctl-dkms"}) {
		t.Fatalf("apt: %+v", got)
	}
	// the tray alone (or a script install) is not an install acerd updates
	readOutput = func(name string, args ...string) ([]byte, error) { return []byte("acerctl-tray ii \n"), nil }
	if got := Detect(); got.Manager != "" {
		t.Fatalf("without the acerctl package: %+v", got)
	}
}

// startReleaseServer runs a release server: latest-release JSON, SHA256SUMS signed by key, packages.
func startReleaseServer(t *testing.T, key ed25519.PrivateKey, files map[string][]byte, tamper string) *httptest.Server {
	var sums strings.Builder
	for name, content := range files {
		hash := sha256.Sum256(content)
		fmt.Fprintf(&sums, "%s  %s\n", hex.EncodeToString(hash[:]), name)
	}
	sig := ed25519.Sign(key, []byte(sums.String()))
	mux := http.NewServeMux()
	mux.HandleFunc("/latest", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") == "" {
			http.Error(w, "no user agent", http.StatusForbidden)
			return
		}
		fmt.Fprint(w, `{"tag_name":"v0.1.11","assets":[{"name":"SHA256SUMS"},{"name":"SHA256SUMS.sig"}]}`)
	})
	mux.HandleFunc("/tags/v0.1.11", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"tag_name":"v0.1.11","prerelease":true,"assets":[{"name":"SHA256SUMS"},{"name":"SHA256SUMS.sig"}]}`)
	})
	mux.HandleFunc("/{$}", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("per_page") != "10" {
			http.Error(w, "per_page", http.StatusBadRequest)
			return
		}
		fmt.Fprint(w, `[{"tag_name":"v0.1.11","assets":[{"name":"SHA256SUMS"},{"name":"SHA256SUMS.sig"}]},{"tag_name":"v0.1.10","assets":[]}]`)
	})
	mux.HandleFunc("/download/v0.1.11/", func(w http.ResponseWriter, r *http.Request) {
		name := filepath.Base(r.URL.Path)
		switch {
		case name == SumsName:
			fmt.Fprint(w, sums.String())
		case name == SigName:
			w.Write(sig)
		case files[name] != nil:
			content := files[name]
			if name == tamper {
				content = append([]byte("x"), content...)
			}
			w.Write(content)
		default:
			http.NotFound(w, r)
		}
	})
	testServer := httptest.NewServer(mux)
	t.Cleanup(testServer.Close)
	return testServer
}

func TestClientEndToEnd(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(nil)
	files := map[string][]byte{"acerctl-0.1.11-1.fc44.x86_64.rpm": []byte("rpm"), "acerctl-kmod-common-0.1.11-1.fc44.noarch.rpm": []byte("common")}
	srv := startReleaseServer(t, priv, files, "acerctl-kmod-common-0.1.11-1.fc44.noarch.rpm")
	client := New("acerd-test")
	client.API, client.Download, client.Key = srv.URL, srv.URL+"/download/", pub
	ctx := context.Background()

	release, err := client.Latest(ctx)
	if err != nil || release.Version != "0.1.11" || !release.Signed {
		t.Fatalf("latest: %+v, %v", release, err)
	}
	if tagged, err := client.Release(ctx, "0.1.11"); err != nil || tagged.Version != "0.1.11" || !tagged.Prerelease {
		t.Fatalf("release by version: %+v, %v", tagged, err)
	}
	if _, err := client.Release(ctx, "0.1.11/../x"); err == nil {
		t.Fatal("odd version asked for")
	}
	if listed, err := client.List(ctx, 10); err != nil || len(listed) != 2 || !listed[0].Signed || listed[1].Signed {
		t.Fatalf("list: %+v, %v", listed, err)
	}
	sums, err := client.Sums(ctx, release)
	if err != nil || len(sums) != 2 {
		t.Fatalf("sums: %v, %v", sums, err)
	}
	dir := t.TempDir()
	path, err := client.Fetch(ctx, release, "acerctl-0.1.11-1.fc44.x86_64.rpm", sums["acerctl-0.1.11-1.fc44.x86_64.rpm"], dir)
	if content, _ := os.ReadFile(path); err != nil || string(content) != "rpm" {
		t.Fatalf("fetch: %q, %v", content, err)
	}
	name := "acerctl-kmod-common-0.1.11-1.fc44.noarch.rpm"
	if _, err := client.Fetch(ctx, release, name, sums[name], dir); err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("tampered package: %v", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Fatalf("a bad download stayed behind: %v", entries)
	}

	// another key signed it: nothing is trusted
	other, _, _ := ed25519.GenerateKey(nil)
	client.Key = other
	if _, err := client.Sums(ctx, release); err == nil || !strings.Contains(err.Error(), "signature") {
		t.Fatalf("foreign signature: %v", err)
	}
}

func TestStatusFiles(t *testing.T) {
	dir := t.TempDir()
	if _, ok := ReadPending(dir); ok {
		t.Fatal("pending in an empty dir")
	}
	os.WriteFile(filepath.Join(dir, pendingFile), []byte(`{"version":"0.1.11","manager":"dnf","boot_id":"b"}`), 0o644)
	os.WriteFile(filepath.Join(dir, statusFile), []byte("1\n"), 0o644)
	os.WriteFile(filepath.Join(dir, logFile), []byte("a\n\nb\nc\nError: nothing provides x\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "acerctl-0.1.11-1.fc44.x86_64.rpm"), nil, 0o644)
	if pending, ok := ReadPending(dir); !ok || pending.Version != "0.1.11" || pending.Manager != DNF {
		t.Fatalf("pending: %+v", pending)
	}
	if status, ok := ReadStatus(dir); !ok || status != 1 {
		t.Fatalf("status: %d %v", status, ok)
	}
	if got := LogTail(dir, 2); got != "c\nError: nothing provides x" {
		t.Fatalf("log tail: %q", got)
	}
	Clean(dir, false)
	if _, ok := ReadStatus(dir); !ok {
		t.Fatal("Clean(false) removed the status")
	}
	Clean(dir, true)
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 || entries[0].Name() != logFile {
		t.Fatalf("after Clean(true): %v", entries)
	}
}

// TestReleaseKey: the embedded release key parses, so builds can verify
// releases (the release workflow checks it is RELEASE_SIGNING_KEY's half).
func TestReleaseKey(t *testing.T) {
	if PublicKey == nil {
		t.Fatalf("releaseKey %q is not a base64 Ed25519 public key", releaseKey)
	}
}
