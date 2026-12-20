package updater

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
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
	"runtime"
	"strings"
	"time"

	"github.com/kvkenyon/slack-rex/internal/version"
)

const (
	defaultAPIBase = "https://api.github.com"
	maxArchiveSize = 100 << 20 // 100 MiB safety cap
	maxBinarySize  = 100 << 20
)

// ReleasePublicKey is an optional hex- or base64-encoded Ed25519 public key pinned at build time
// via -ldflags "-X github.com/kvkenyon/slack-rex/internal/updater.ReleasePublicKey=<hex>".
// When non-empty, Apply requires and verifies checksums.txt.sig before trusting checksums.txt.
var ReleasePublicKey = ""

// ReleaseAsset represents a single file attached to a GitHub release.
type ReleaseAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
}

// Release represents the GitHub latest release response.
type Release struct {
	TagName string         `json:"tag_name"`
	HTMLURL string         `json:"html_url"`
	Assets  []ReleaseAsset `json:"assets"`
}

// Options configures update checking and binary replacement.
type Options struct {
	Repo             string
	CurrentVersion   string
	TargetPath       string
	GOOS             string
	GOARCH           string
	Force            bool
	CheckOnly        bool
	APIBaseURL       string
	HTTPClient       *http.Client
	PublicKey        ed25519.PublicKey // optional pinned Ed25519 public key; defaults to ReleasePublicKey if set
	RequireSignature bool              // fail if no pinned public key or checksums.txt.sig is present
}

// Result reports the outcome of an update check or install.
type Result struct {
	CurrentVersion string `json:"current_version"`
	LatestVersion  string `json:"latest_version"`
	ReleaseURL     string `json:"release_url,omitempty"`
	BinaryPath     string `json:"binary_path,omitempty"`
	Available      bool   `json:"available"`
	Updated        bool   `json:"updated"`
}

func (o *Options) defaults() {
	if o.Repo == "" {
		o.Repo = version.Repo
	}
	if o.CurrentVersion == "" {
		o.CurrentVersion = version.Version
	}
	if o.GOOS == "" {
		o.GOOS = runtime.GOOS
	}
	if o.GOARCH == "" {
		o.GOARCH = runtime.GOARCH
	}
	if o.APIBaseURL == "" {
		o.APIBaseURL = defaultAPIBase
	}
	if o.HTTPClient == nil {
		o.HTTPClient = &http.Client{Timeout: 30 * time.Second}
	}
}

// CheckLatest fetches metadata for the latest GitHub release.
func CheckLatest(ctx context.Context, opts Options) (Release, error) {
	opts.defaults()
	endpoint := strings.TrimRight(opts.APIBaseURL, "/") + "/repos/" + opts.Repo + "/releases/latest"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return Release{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "slack-rex/"+opts.CurrentVersion)
	resp, err := opts.HTTPClient.Do(req)
	if err != nil {
		return Release{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return Release{}, errors.New("no published GitHub releases found yet")
	}
	if resp.StatusCode >= 400 {
		return Release{}, fmt.Errorf("github release check: HTTP %d", resp.StatusCode)
	}
	var rel Release
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&rel); err != nil {
		return Release{}, fmt.Errorf("decode release metadata: %w", err)
	}
	if strings.TrimSpace(rel.TagName) == "" {
		return Release{}, errors.New("release metadata missing tag_name")
	}
	return rel, nil
}

// Apply checks GitHub Releases, optionally downloads and SHA-256-verifies the matching
// platform archive, and atomically replaces the slack-rex executable on disk.
func Apply(ctx context.Context, opts Options) (Result, error) {
	opts.defaults()
	rel, err := CheckLatest(ctx, opts)
	if err != nil {
		return Result{}, err
	}
	avail := version.IsNewer(rel.TagName, opts.CurrentVersion)
	res := Result{
		CurrentVersion: opts.CurrentVersion,
		LatestVersion:  rel.TagName,
		ReleaseURL:     rel.HTMLURL,
		Available:      avail,
	}
	if opts.CheckOnly || (!avail && !opts.Force) {
		return res, nil
	}

	targetPath := opts.TargetPath
	if targetPath == "" {
		exe, err := os.Executable()
		if err != nil {
			return res, fmt.Errorf("resolve executable path: %w", err)
		}
		targetPath = exe
	}
	if resolved, err := filepath.EvalSymlinks(targetPath); err == nil {
		targetPath = resolved
	}
	res.BinaryPath = targetPath

	assetName := fmt.Sprintf("slack-rex_%s_%s_%s.tar.gz", rel.TagName, opts.GOOS, opts.GOARCH)
	archiveAsset, checksumAsset, sigAsset, err := findAssets(rel, assetName)
	if err != nil {
		return res, err
	}

	pubKey, err := resolvePublicKey(opts.PublicKey)
	if err != nil {
		return res, err
	}
	if opts.RequireSignature && len(pubKey) == 0 {
		return res, errors.New("signature verification required, but no pinned release public key is configured")
	}

	checksumBytes, err := downloadBytes(ctx, opts.HTTPClient, checksumAsset.BrowserDownloadURL, opts.CurrentVersion, 1<<20)
	if err != nil {
		return res, fmt.Errorf("download checksums.txt: %w", err)
	}
	if len(pubKey) > 0 {
		if sigAsset.BrowserDownloadURL == "" {
			return res, fmt.Errorf("release %s is missing checksums.txt.sig required for signature verification", rel.TagName)
		}
		sigBytes, err := downloadBytes(ctx, opts.HTTPClient, sigAsset.BrowserDownloadURL, opts.CurrentVersion, 64<<10)
		if err != nil {
			return res, fmt.Errorf("download checksums.txt.sig: %w", err)
		}
		if err := VerifySignature(checksumBytes, sigBytes, pubKey); err != nil {
			return res, err
		}
	}

	archiveBytes, err := downloadBytes(ctx, opts.HTTPClient, archiveAsset.BrowserDownloadURL, opts.CurrentVersion, maxArchiveSize)
	if err != nil {
		return res, fmt.Errorf("download %s: %w", assetName, err)
	}
	if err := VerifySHA256(archiveBytes, string(checksumBytes), assetName); err != nil {
		return res, err
	}
	binBytes, err := ExtractBinaryFromTarGz(archiveBytes)
	if err != nil {
		return res, err
	}
	if err := AtomicReplace(targetPath, binBytes); err != nil {
		return res, err
	}
	res.Updated = true
	return res, nil
}

func resolvePublicKey(override ed25519.PublicKey) (ed25519.PublicKey, error) {
	if len(override) > 0 {
		if len(override) != ed25519.PublicKeySize {
			return nil, fmt.Errorf("invalid Ed25519 public key length: %d", len(override))
		}
		return override, nil
	}
	raw := strings.TrimSpace(ReleasePublicKey)
	if raw == "" {
		return nil, nil
	}
	return ParsePublicKey(raw)
}

// ParsePublicKey decodes a hex- or base64-encoded 32-byte Ed25519 public key.
func ParsePublicKey(encoded string) (ed25519.PublicKey, error) {
	s := strings.TrimSpace(encoded)
	if b, err := hex.DecodeString(s); err == nil && len(b) == ed25519.PublicKeySize {
		return ed25519.PublicKey(b), nil
	}
	if b, err := base64.StdEncoding.DecodeString(s); err == nil && len(b) == ed25519.PublicKeySize {
		return ed25519.PublicKey(b), nil
	}
	return nil, errors.New("invalid Ed25519 public key (expected 32-byte hex or base64)")
}

// VerifySignature verifies an Ed25519 signature (raw 64 bytes, hex, or base64) over data.
func VerifySignature(data, sigBytes []byte, pubKey ed25519.PublicKey) error {
	if len(pubKey) != ed25519.PublicKeySize {
		return errors.New("invalid Ed25519 public key")
	}
	sig := sigBytes
	if len(sig) != ed25519.SignatureSize {
		trimmed := strings.TrimSpace(string(sigBytes))
		if b, err := hex.DecodeString(trimmed); err == nil && len(b) == ed25519.SignatureSize {
			sig = b
		} else if b, err := base64.StdEncoding.DecodeString(trimmed); err == nil && len(b) == ed25519.SignatureSize {
			sig = b
		} else {
			return errors.New("invalid Ed25519 signature encoding")
		}
	}
	if !ed25519.Verify(pubKey, data, sig) {
		return errors.New("release checksums.txt signature verification failed")
	}
	return nil
}

func findAssets(rel Release, assetName string) (archive, checksums, sig ReleaseAsset, err error) {
	for _, a := range rel.Assets {
		switch a.Name {
		case assetName:
			archive = a
		case "checksums.txt":
			checksums = a
		case "checksums.txt.sig":
			sig = a
		}
	}
	if archive.BrowserDownloadURL == "" {
		return ReleaseAsset{}, ReleaseAsset{}, ReleaseAsset{}, fmt.Errorf("release %s does not include asset %s", rel.TagName, assetName)
	}
	if checksums.BrowserDownloadURL == "" {
		return ReleaseAsset{}, ReleaseAsset{}, ReleaseAsset{}, fmt.Errorf("release %s is missing checksums.txt", rel.TagName)
	}
	return archive, checksums, sig, nil
}

func downloadBytes(ctx context.Context, client *http.Client, rawURL, ver string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "slack-rex/"+ver)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("download exceeded %d byte limit", limit)
	}
	return data, nil
}

// VerifySHA256 checks that data matches the SHA-256 digest listed for filename in checksumsTxt.
func VerifySHA256(data []byte, checksumsTxt, filename string) error {
	expected := ""
	for _, line := range strings.Split(checksumsTxt, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		name := strings.TrimPrefix(fields[1], "*")
		if name == filename || filepath.Base(name) == filename {
			expected = strings.ToLower(fields[0])
			break
		}
	}
	if expected == "" {
		return fmt.Errorf("checksums.txt does not contain an entry for %s", filename)
	}
	sum := sha256.Sum256(data)
	actual := hex.EncodeToString(sum[:])
	if actual != expected {
		return fmt.Errorf("checksum mismatch for %s: got %s, want %s", filename, actual, expected)
	}
	return nil
}

// ExtractBinaryFromTarGz extracts the slack-rex executable from a release tarball.
func ExtractBinaryFromTarGz(archive []byte) ([]byte, error) {
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, fmt.Errorf("open gzip: %w", err)
	}
	defer gz.Close()

	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("read tar: %w", err)
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		base := filepath.Base(hdr.Name)
		if base == "slack-rex" || strings.HasPrefix(base, "slack-rex_") {
			data, err := io.ReadAll(io.LimitReader(tr, maxBinarySize+1))
			if err != nil {
				return nil, fmt.Errorf("extract binary: %w", err)
			}
			if len(data) == 0 {
				return nil, errors.New("extracted binary is empty")
			}
			if int64(len(data)) > maxBinarySize {
				return nil, errors.New("extracted binary exceeds size limit")
			}
			return data, nil
		}
	}
	return nil, errors.New("archive did not contain a slack-rex binary")
}

// AtomicReplace writes newBinary to a sibling temp file and atomically renames it over targetPath.
func AtomicReplace(targetPath string, newBinary []byte) error {
	dir := filepath.Dir(targetPath)
	tmp, err := os.CreateTemp(dir, ".slack-rex-update-*")
	if err != nil {
		return fmt.Errorf("create temp binary in %s: %w", dir, err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmp.Write(newBinary); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp binary: %w", err)
	}
	if err := tmp.Chmod(0o755); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod temp binary: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temp binary: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp binary: %w", err)
	}
	if err := os.Rename(tmpPath, targetPath); err != nil {
		return fmt.Errorf("replace %s: %w", targetPath, err)
	}
	cleanup = false
	return nil
}
