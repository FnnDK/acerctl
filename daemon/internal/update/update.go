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

	maxAPIBytes     = 4 << 20   // the release JSON (one release, or a page of them)
	maxSumsBytes    = 64 << 10  // SHA256SUMS
	maxPackageBytes = 256 << 20 // one package
	maxNotesBytes   = 64 << 10  // one release's notes, as acerd passes them on
)

// releaseKey is the public half of the key the release workflow signs
// SHA256SUMS with (raw Ed25519, base64): RELEASE_SIGNING_KEY in the
// repository's Actions secrets.
const releaseKey = "zZIqICQ0Wd/ev00Tr+fi1AjJLFSoqiSxcDVgND3VFdk="

// PublicKey verifies SHA256SUMS.sig; nil if releaseKey is not a valid
// key, and then Apply refuses every release (TestReleaseKey).
var PublicKey = parseKey(releaseKey)

func parseKey(encoded string) ed25519.PublicKey {
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(raw) != ed25519.PublicKeySize {
		return nil
	}
	return ed25519.PublicKey(raw)
}

// Release is one published release.
type Release struct {
	Version    string // "0.1.11", without the v
	Tag        string // "v0.1.11"
	URL        string // the release page
	Prerelease bool
	Published  string // RFC 3339, as GitHub gives it
	Notes      string // the release notes, in Markdown, cut at maxNotesBytes
	// Signed: the release has SHA256SUMS and SHA256SUMS.sig. Releases made
	// before the updater have neither and are never installed by it.
	Signed bool
}

// Client talks to GitHub. The zero value is not usable: see New.
type Client struct {
	HTTP      *http.Client
	API       string // the releases endpoint: API+"/latest", API+"/tags/<tag>", API+"?per_page=n"
	Download  string // assets are at Download + tag + "/" + name
	Key       ed25519.PublicKey
	UserAgent string
}

// New returns a client for the project's releases.
func New(userAgent string) *Client {
	return &Client{
		HTTP:      &http.Client{Timeout: 10 * time.Minute},
		API:       "https://api.github.com/repos/" + Repo + "/releases",
		Download:  "https://github.com/" + Repo + "/releases/download/",
		Key:       PublicKey,
		UserAgent: userAgent,
	}
}

var tagPattern = regexp.MustCompile(`^v([0-9]+\.[0-9]+\.[0-9]+)$`)

// Latest asks GitHub for the newest release that is neither a draft nor a
// pre-release (the /releases/latest endpoint).
func (c *Client) Latest(ctx context.Context) (Release, error) {
	return c.fetchRelease(ctx, c.API+"/latest")
}

// Release asks GitHub for the release of one version ("0.1.11").
func (c *Client) Release(ctx context.Context, version string) (Release, error) {
	if _, ok := parseVersion(version); !ok || strings.ContainsAny(version, "-~+") {
		return Release{}, fmt.Errorf("bad version %q", version)
	}
	return c.fetchRelease(ctx, c.API+"/tags/v"+version)
}

// List asks GitHub for the newest count releases, pre-releases included,
// newest first. Drafts and tags that are not vX.Y.Z are left out.
func (c *Client) List(ctx context.Context, count int) ([]Release, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	body, err := c.get(ctx, fmt.Sprintf("%s?per_page=%d", c.API, count), maxAPIBytes, "application/vnd.github+json")
	if err != nil {
		return nil, err
	}
	return parseReleases(body)
}

func (c *Client) fetchRelease(ctx context.Context, url string) (Release, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	body, err := c.get(ctx, url, maxAPIBytes, "application/vnd.github+json")
	if err != nil {
		return Release{}, err
	}
	return parseRelease(body)
}

// releasePayload is the part of GitHub's release JSON acerd reads.
type releasePayload struct {
	Tag        string `json:"tag_name"`
	URL        string `json:"html_url"`
	Draft      bool   `json:"draft"`
	Prerelease bool   `json:"prerelease"`
	Published  string `json:"published_at"`
	Body       string `json:"body"`
	Assets     []struct {
		Name string `json:"name"`
	} `json:"assets"`
}

func parseRelease(body []byte) (Release, error) {
	var payload releasePayload
	if err := json.Unmarshal(body, &payload); err != nil {
		return Release{}, fmt.Errorf("release: %w", err)
	}
	return payload.release()
}

func parseReleases(body []byte) ([]Release, error) {
	var payloads []releasePayload
	if err := json.Unmarshal(body, &payloads); err != nil {
		return nil, fmt.Errorf("releases: %w", err)
	}
	releases := []Release{}
	for _, payload := range payloads {
		if release, err := payload.release(); err == nil && !payload.Draft {
			releases = append(releases, release)
		}
	}
	return releases, nil
}

func (payload releasePayload) release() (Release, error) {
	tagMatch := tagPattern.FindStringSubmatch(payload.Tag)
	if tagMatch == nil {
		return Release{}, fmt.Errorf("release: unexpected tag %q", payload.Tag)
	}
	var hasSums, hasSignature bool
	for _, asset := range payload.Assets {
		hasSums = hasSums || asset.Name == SumsName
		hasSignature = hasSignature || asset.Name == SigName
	}
	url := payload.URL
	if !strings.HasPrefix(url, "https://github.com/") {
		url = "https://github.com/" + Repo + "/releases/tag/" + payload.Tag
	}
	notes := strings.ReplaceAll(payload.Body, "\r\n", "\n")
	if len(notes) > maxNotesBytes {
		notes = strings.ToValidUTF8(notes[:maxNotesBytes], "") + "\n…"
	}
	return Release{Version: tagMatch[1], Tag: payload.Tag, URL: url, Prerelease: payload.Prerelease,
		Published: payload.Published, Notes: notes, Signed: hasSums && hasSignature}, nil
}

// Sums downloads the release's SHA256SUMS and its signature, verifies the
// signature and returns the file names with their hashes.
func (c *Client) Sums(ctx context.Context, release Release) (map[string]string, error) {
	sums, err := c.get(ctx, c.Download+release.Tag+"/"+SumsName, maxSumsBytes, "")
	if err != nil {
		return nil, err
	}
	sig, err := c.get(ctx, c.Download+release.Tag+"/"+SigName, 1024, "")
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

var namePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+~-]*$`)

// ParseSums reads sha256sum output ("<hex>  <name>" or "<hex> *<name>").
func ParseSums(content []byte) (map[string]string, error) {
	hashesByName := map[string]string{}
	for _, line := range strings.Split(string(content), "\n") {
		if line == "" {
			continue
		}
		sum, name, ok := strings.Cut(line, " ")
		name = strings.TrimPrefix(strings.TrimPrefix(name, " "), "*")
		if _, err := hex.DecodeString(sum); !ok || err != nil || len(sum) != 64 || !namePattern.MatchString(name) {
			return nil, fmt.Errorf("SHA256SUMS: bad line %q", line)
		}
		hashesByName[name] = strings.ToLower(sum)
	}
	if len(hashesByName) == 0 {
		return nil, errors.New("SHA256SUMS is empty")
	}
	return hashesByName, nil
}

// Fetch downloads one release file into dir and checks its hash; a
// mismatch leaves nothing behind.
func (c *Client) Fetch(ctx context.Context, release Release, name, sum, dir string) (string, error) {
	if !namePattern.MatchString(name) {
		return "", fmt.Errorf("bad file name %q", name)
	}
	httpRequest, err := c.request(ctx, c.Download+release.Tag+"/"+name, "")
	if err != nil {
		return "", err
	}
	response, err := c.HTTP.Do(httpRequest)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%s: %s", name, response.Status)
	}
	destination := filepath.Join(dir, name)
	file, err := os.OpenFile(destination+".part", os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return "", err
	}
	hasher := sha256.New()
	bytesWritten, err := io.Copy(io.MultiWriter(file, hasher), io.LimitReader(response.Body, maxPackageBytes+1))
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err == nil && bytesWritten > maxPackageBytes {
		err = fmt.Errorf("%s: larger than %d MiB", name, maxPackageBytes>>20)
	}
	if err == nil && hex.EncodeToString(hasher.Sum(nil)) != sum {
		err = fmt.Errorf("%s: checksum mismatch", name)
	}
	if err != nil {
		os.Remove(destination + ".part")
		return "", err
	}
	return destination, os.Rename(destination+".part", destination)
}

func (c *Client) request(ctx context.Context, url, accept string) (*http.Request, error) {
	httpRequest, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	httpRequest.Header.Set("User-Agent", c.UserAgent)
	if accept != "" {
		httpRequest.Header.Set("Accept", accept)
	}
	return httpRequest, nil
}

func (c *Client) get(ctx context.Context, url string, maxBytes int64, accept string) ([]byte, error) {
	httpRequest, err := c.request(ctx, url, accept)
	if err != nil {
		return nil, err
	}
	response, err := c.HTTP.Do(httpRequest)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %s", url, response.Status)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > maxBytes {
		return nil, fmt.Errorf("%s: response too large", url)
	}
	return body, nil
}

// Newer reports whether version candidate is newer than current. Both are
// X.Y.Z; current may carry a suffix ("0.1.0-dev", "0.0.0~ci"), which sorts
// before the plain version. An unparsable candidate is never newer.
func Newer(candidate, current string) bool {
	candidateParts, ok := parseVersion(candidate)
	if !ok || strings.ContainsAny(candidate, "-~+") {
		return false
	}
	currentParts, ok := parseVersion(current)
	if !ok {
		return true
	}
	for i := range candidateParts {
		if candidateParts[i] != currentParts[i] {
			return candidateParts[i] > currentParts[i]
		}
	}
	// equal numbers: a plain version beats current's pre-release suffix
	return strings.ContainsAny(current, "-~")
}

func parseVersion(version string) ([3]int, bool) {
	var numbers [3]int
	if i := strings.IndexAny(version, "-~+"); i >= 0 {
		version = version[:i]
	}
	parts := strings.Split(version, ".")
	if len(parts) != 3 {
		return numbers, false
	}
	for i, part := range parts {
		number, err := strconv.Atoi(part)
		if err != nil || number < 0 {
			return numbers, false
		}
		numbers[i] = number
	}
	return numbers, true
}
