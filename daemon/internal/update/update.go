// Package update finds a newer acerctl release on GitHub and installs it
// with the system's package manager (docs/api-dbus.md §14). Nothing is
// installed unless the release's SHA256SUMS carries a valid Ed25519
// signature by the release key (SHA256SUMS.sig, made by the release
// workflow) and every downloaded package matches it.
package update

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	// Repo is the GitHub repository the releases come from.
	Repo = "FnnDK/acerctl"

	SumsName = "SHA256SUMS"
	SigName  = "SHA256SUMS.sig"

	maxAPI     = 1 << 20   // the latest-release JSON
	maxSums    = 64 << 10  // SHA256SUMS
	maxPackage = 256 << 20 // one package
)

// releaseKey is the public half of the key the release workflow signs
// SHA256SUMS with (raw Ed25519, base64): RELEASE_SIGNING_KEY in the
// repository's Actions secrets.
const releaseKey = "zZIqICQ0Wd/ev00Tr+fi1AjJLFSoqiSxcDVgND3VFdk="

// PublicKey verifies SHA256SUMS.sig; nil if releaseKey is not a valid
// key, and then Apply refuses every release (TestReleaseKey).
var PublicKey = parseKey(releaseKey)

func parseKey(s string) ed25519.PublicKey {
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil || len(b) != ed25519.PublicKeySize {
		return nil
	}
	return ed25519.PublicKey(b)
}

// Release is the newest published release.
type Release struct {
	Version string // "0.1.11", without the v
	Tag     string // "v0.1.11"
	URL     string // the release page
	// Signed: the release has SHA256SUMS and SHA256SUMS.sig. Releases made
	// before the updater have neither and are never installed by it.
	Signed bool
}

// Client talks to GitHub. The zero value is not usable: see New.
type Client struct {
	HTTP      *http.Client
	API       string // the latest-release endpoint
	Download  string // assets are at Download + tag + "/" + name
	Key       ed25519.PublicKey
	UserAgent string
}

// New returns a client for the project's releases.
func New(userAgent string) *Client {
	return &Client{
		HTTP:      &http.Client{Timeout: 10 * time.Minute},
		API:       "https://api.github.com/repos/" + Repo + "/releases/latest",
		Download:  "https://github.com/" + Repo + "/releases/download/",
		Key:       PublicKey,
		UserAgent: userAgent,
	}
}

var tagRe = regexp.MustCompile(`^v([0-9]+\.[0-9]+\.[0-9]+)$`)

// Latest asks GitHub for the newest release that is neither a draft nor a
// pre-release (the /releases/latest endpoint).
func (c *Client) Latest(ctx context.Context) (Release, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	b, err := c.get(ctx, c.API, maxAPI, "application/vnd.github+json")
	if err != nil {
		return Release{}, err
	}
	return parseRelease(b)
}

func parseRelease(b []byte) (Release, error) {
	var r struct {
		Tag    string `json:"tag_name"`
		URL    string `json:"html_url"`
		Assets []struct {
			Name string `json:"name"`
		} `json:"assets"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return Release{}, fmt.Errorf("latest release: %w", err)
	}
	m := tagRe.FindStringSubmatch(r.Tag)
	if m == nil {
		return Release{}, fmt.Errorf("latest release: unexpected tag %q", r.Tag)
	}
	var sums, sig bool
	for _, a := range r.Assets {
		sums = sums || a.Name == SumsName
		sig = sig || a.Name == SigName
	}
	url := r.URL
	if !strings.HasPrefix(url, "https://github.com/") {
		url = "https://github.com/" + Repo + "/releases/tag/" + r.Tag
	}
	return Release{Version: m[1], Tag: r.Tag, URL: url, Signed: sums && sig}, nil
}

// Sums downloads the release's SHA256SUMS and its signature, verifies the
// signature and returns the file names with their hashes.
func (c *Client) Sums(ctx context.Context, r Release) (map[string]string, error) {
	sums, err := c.get(ctx, c.Download+r.Tag+"/"+SumsName, maxSums, "")
	if err != nil {
		return nil, err
	}
	sig, err := c.get(ctx, c.Download+r.Tag+"/"+SigName, 1024, "")
	if err != nil {
		return nil, err
	}
	if err := Verify(sums, sig, c.Key); err != nil {
		return nil, err
	}
	return ParseSums(sums)
}

// Verify checks a raw Ed25519 signature (openssl pkeyutl -sign -rawin) of
// SHA256SUMS.
func Verify(sums, sig []byte, key ed25519.PublicKey) error {
	if len(key) != ed25519.PublicKeySize {
		return errors.New("this build has no release key: cannot verify releases")
	}
	if len(sig) != ed25519.SignatureSize || !ed25519.Verify(key, sums, sig) {
		return errors.New("SHA256SUMS: bad signature")
	}
	return nil
}

var nameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+~-]*$`)

// ParseSums reads sha256sum output ("<hex>  <name>" or "<hex> *<name>").
func ParseSums(b []byte) (map[string]string, error) {
	out := map[string]string{}
	for _, line := range strings.Split(string(b), "\n") {
		if line == "" {
			continue
		}
		sum, name, ok := strings.Cut(line, " ")
		name = strings.TrimPrefix(strings.TrimPrefix(name, " "), "*")
		if _, err := hex.DecodeString(sum); !ok || err != nil || len(sum) != 64 || !nameRe.MatchString(name) {
			return nil, fmt.Errorf("SHA256SUMS: bad line %q", line)
		}
		out[name] = strings.ToLower(sum)
	}
	if len(out) == 0 {
		return nil, errors.New("SHA256SUMS is empty")
	}
	return out, nil
}

// Fetch downloads one release file into dir and checks its hash; a
// mismatch leaves nothing behind.
func (c *Client) Fetch(ctx context.Context, r Release, name, sum, dir string) (string, error) {
	if !nameRe.MatchString(name) {
		return "", fmt.Errorf("bad file name %q", name)
	}
	req, err := c.request(ctx, c.Download+r.Tag+"/"+name, "")
	if err != nil {
		return "", err
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%s: %s", name, resp.Status)
	}
	dst := filepath.Join(dir, name)
	f, err := os.OpenFile(dst+".part", os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, maxPackage+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > maxPackage {
		err = fmt.Errorf("%s: larger than %d MiB", name, maxPackage>>20)
	}
	if err == nil && hex.EncodeToString(h.Sum(nil)) != sum {
		err = fmt.Errorf("%s: checksum mismatch", name)
	}
	if err != nil {
		os.Remove(dst + ".part")
		return "", err
	}
	return dst, os.Rename(dst+".part", dst)
}

func (c *Client) request(ctx context.Context, url, accept string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", c.UserAgent)
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	return req, nil
}

func (c *Client) get(ctx context.Context, url string, max int64, accept string) ([]byte, error) {
	req, err := c.request(ctx, url, accept)
	if err != nil {
		return nil, err
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %s", url, resp.Status)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > max {
		return nil, fmt.Errorf("%s: response too large", url)
	}
	return b, nil
}

// Newer reports whether version a is newer than b. Both are X.Y.Z; b may
// carry a suffix ("0.1.0-dev", "0.0.0~ci"), which sorts before the plain
// version. An unparsable a is never newer.
func Newer(a, b string) bool {
	va, ok := parse(a)
	if !ok || strings.ContainsAny(a, "-~+") {
		return false
	}
	vb, ok := parse(b)
	if !ok {
		return true
	}
	for i := range va {
		if va[i] != vb[i] {
			return va[i] > vb[i]
		}
	}
	// equal numbers: a plain version beats b's pre-release suffix
	return strings.ContainsAny(b, "-~")
}

func parse(s string) ([3]int, bool) {
	var v [3]int
	if i := strings.IndexAny(s, "-~+"); i >= 0 {
		s = s[:i]
	}
	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return v, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return v, false
		}
		v[i] = n
	}
	return v, true
}
