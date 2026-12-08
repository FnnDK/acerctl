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
	for _, c := range []struct {
		a, b string
		want bool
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
		if got := Newer(c.a, c.b); got != c.want {
			t.Errorf("Newer(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}

func TestParseRelease(t *testing.T) {
	r, err := parseRelease([]byte(`{"tag_name":"v0.1.11","html_url":"https://github.com/FnnDK/acerctl/releases/tag/v0.1.11",
		"assets":[{"name":"SHA256SUMS"},{"name":"SHA256SUMS.sig"},{"name":"acerctl-0.1.11.tar.gz"}]}`))
	if err != nil || r.Version != "0.1.11" || r.Tag != "v0.1.11" || !r.Signed {
		t.Fatalf("got %+v, %v", r, err)
	}
	r, _ = parseRelease([]byte(`{"tag_name":"v0.1.10","html_url":"https://evil.example/","assets":[{"name":"SHA256SUMS"}]}`))
	if r.Signed || r.URL != "https://github.com/FnnDK/acerctl/releases/tag/v0.1.10" {
		t.Fatalf("unsigned release or foreign URL: %+v", r)
	}
	if _, err := parseRelease([]byte(`{"tag_name":"v0.1.11/../x"}`)); err == nil {
		t.Fatal("odd tag accepted")
	}
}

func TestParseSums(t *testing.T) {
	h := strings.Repeat("ab", 32)
	m, err := ParseSums([]byte(h + "  a.rpm\n" + h + " *b_1_all.deb\n"))
	if err != nil || m["a.rpm"] != h || m["b_1_all.deb"] != h {
		t.Fatalf("got %v, %v", m, err)
	}
	for _, bad := range []string{h + "  ../etc/passwd\n", h + "  a/b.rpm\n", "zz  a.rpm\n", ""} {
		if _, err := ParseSums([]byte(bad)); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func releaseFiles(v string) map[string]string {
	m := map[string]string{}
	for _, n := range []string{
		"acerctl-" + v + "-1.fc44.x86_64.rpm", "acerctl-" + v + "-1.fc44.src.rpm",
		"acerctl-tray-" + v + "-1.fc44.x86_64.rpm", "akmod-acerctl-" + v + "-1.fc44.x86_64.rpm",
		"acerctl-kmod-common-" + v + "-1.fc44.noarch.rpm", "acerctl-kmod-" + v + "-1.fc44.src.rpm",
		"nitro-control-center-" + v + "-1.fc44.x86_64.rpm", "acer-control-center-" + v + "-1.fc44.x86_64.rpm",
		"acerctl_" + v + "_amd64.deb", "acerctl-dkms_" + v + "_all.deb", "acerctl-tray_" + v + "_amd64.deb",
		"nitro-control-center_" + v + "_amd64.deb", "acerctl-" + v + ".tar.gz",
	} {
		m[n] = strings.Repeat("0", 64)
	}
	return m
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
	in := Install{Manager: RPMOSTree, Packages: []string{"acerctl", "akmod-acerctl"}}
	got := Command(in, []string{"/d/a.rpm", "/d/b.rpm"})
	want := []string{"rpm-ostree", "install", "--idempotent", "--uninstall=acerctl", "--uninstall=akmod-acerctl", "/d/a.rpm", "/d/b.rpm"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("rpm-ostree: %v", got)
	}
	if got := Command(Install{Manager: APT}, []string{"/d/a.deb"}); !reflect.DeepEqual(got, []string{"apt-get", "install", "-y", "/d/a.deb"}) {
		t.Fatalf("apt: %v", got)
	}
	if Command(Install{}, nil) != nil {
		t.Fatal("a command without a manager")
	}
}

func TestDetect(t *testing.T) {
	defer func(s, l func(string) bool, o func(string, ...string) ([]byte, error)) {
		statPath, lookPath, output = s, l, o
	}(statPath, lookPath, output)
	statPath = func(p string) bool { return p == "/run/ostree-booted" }
	lookPath = func(string) bool { return true }
	output = func(name string, args ...string) ([]byte, error) {
		return []byte("acerctl\npackage acerctl-tray is not installed\nakmod-acerctl\nnitro-control-center\n"), errors.New("exit status 1")
	}
	if got := Detect(); got.Manager != RPMOSTree || !reflect.DeepEqual(got.Packages, []string{"acerctl", "akmod-acerctl", "nitro-control-center"}) {
		t.Fatalf("rpm-ostree: %+v", got)
	}
	statPath = func(string) bool { return false }
	lookPath = func(n string) bool { return n == "apt-get" }
	output = func(name string, args ...string) ([]byte, error) {
		return []byte("acerctl ii \nacerctl-dkms ii \nacerctl-tray un \n"), nil
	}
	if got := Detect(); got.Manager != APT || !reflect.DeepEqual(got.Packages, []string{"acerctl", "acerctl-dkms"}) {
		t.Fatalf("apt: %+v", got)
	}
	// the tray alone (or a script install) is not an install acerd updates
	output = func(name string, args ...string) ([]byte, error) { return []byte("acerctl-tray ii \n"), nil }
	if got := Detect(); got.Manager != "" {
		t.Fatalf("without the acerctl package: %+v", got)
	}
}

// A release server: latest-release JSON, SHA256SUMS signed by key, packages.
func server(t *testing.T, key ed25519.PrivateKey, files map[string][]byte, tamper string) *httptest.Server {
	var sums strings.Builder
	for n, b := range files {
		h := sha256.Sum256(b)
		fmt.Fprintf(&sums, "%s  %s\n", hex.EncodeToString(h[:]), n)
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
	mux.HandleFunc("/download/v0.1.11/", func(w http.ResponseWriter, r *http.Request) {
		n := filepath.Base(r.URL.Path)
		switch {
		case n == SumsName:
			fmt.Fprint(w, sums.String())
		case n == SigName:
			w.Write(sig)
		case files[n] != nil:
			b := files[n]
			if n == tamper {
				b = append([]byte("x"), b...)
			}
			w.Write(b)
		default:
			http.NotFound(w, r)
		}
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func TestClientEndToEnd(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(nil)
	files := map[string][]byte{"acerctl-0.1.11-1.fc44.x86_64.rpm": []byte("rpm"), "acerctl-kmod-common-0.1.11-1.fc44.noarch.rpm": []byte("common")}
	srv := server(t, priv, files, "acerctl-kmod-common-0.1.11-1.fc44.noarch.rpm")
	c := New("acerd-test")
	c.API, c.Download, c.Key = srv.URL+"/latest", srv.URL+"/download/", pub
	ctx := context.Background()

	r, err := c.Latest(ctx)
	if err != nil || r.Version != "0.1.11" || !r.Signed {
		t.Fatalf("latest: %+v, %v", r, err)
	}
	sums, err := c.Sums(ctx, r)
	if err != nil || len(sums) != 2 {
		t.Fatalf("sums: %v, %v", sums, err)
	}
	dir := t.TempDir()
	p, err := c.Fetch(ctx, r, "acerctl-0.1.11-1.fc44.x86_64.rpm", sums["acerctl-0.1.11-1.fc44.x86_64.rpm"], dir)
	if b, _ := os.ReadFile(p); err != nil || string(b) != "rpm" {
		t.Fatalf("fetch: %q, %v", b, err)
	}
	n := "acerctl-kmod-common-0.1.11-1.fc44.noarch.rpm"
	if _, err := c.Fetch(ctx, r, n, sums[n], dir); err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("tampered package: %v", err)
	}
	if ents, _ := os.ReadDir(dir); len(ents) != 1 {
		t.Fatalf("a bad download stayed behind: %v", ents)
	}

	// another key signed it: nothing is trusted
	other, _, _ := ed25519.GenerateKey(nil)
	c.Key = other
	if _, err := c.Sums(ctx, r); err == nil || !strings.Contains(err.Error(), "signature") {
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
	if p, ok := ReadPending(dir); !ok || p.Version != "0.1.11" || p.Manager != DNF {
		t.Fatalf("pending: %+v", p)
	}
	if n, ok := ReadStatus(dir); !ok || n != 1 {
		t.Fatalf("status: %d %v", n, ok)
	}
	if got := LogTail(dir, 2); got != "c\nError: nothing provides x" {
		t.Fatalf("log tail: %q", got)
	}
	Clean(dir, false)
	if _, ok := ReadStatus(dir); !ok {
		t.Fatal("Clean(false) removed the status")
	}
	Clean(dir, true)
	ents, _ := os.ReadDir(dir)
	if len(ents) != 1 || ents[0].Name() != logFile {
		t.Fatalf("after Clean(true): %v", ents)
	}
}

// TestReleaseKey: the embedded release key parses, so builds can verify
// releases (the release workflow checks it is RELEASE_SIGNING_KEY's half).
func TestReleaseKey(t *testing.T) {
	if PublicKey == nil {
		t.Fatalf("releaseKey %q is not a base64 Ed25519 public key", releaseKey)
	}
}
