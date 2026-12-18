package updater

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/kvkenyon/slack-rex/internal/version"
)

type roundTripHandler struct{ h http.Handler }

func (rt roundTripHandler) RoundTrip(req *http.Request) (*http.Response, error) {
	rec := httptest.NewRecorder()
	rt.h.ServeHTTP(rec, req)
	return rec.Result(), nil
}

func makeTestTarGz(t *testing.T, name string, payload []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{
		Name:     name,
		Mode:     0o755,
		Size:     int64(len(payload)),
		Typeflag: tar.TypeReg,
	}); err != nil {
		t.Fatalf("WriteHeader: %v", err)
	}
	if _, err := tw.Write(payload); err != nil {
		t.Fatalf("Write: %v", err)
	}
	_ = tw.Close()
	_ = gz.Close()
	return buf.Bytes()
}

func TestVersionSemverComparison(t *testing.T) {
	cases := []struct {
		cand, cur string
		want      bool
	}{
		{"v0.2.0", "v0.1.0", true},
		{"v0.1.1", "v0.1.0", true},
		{"v1.0.0", "v0.9.9", true},
		{"v0.1.0", "v0.1.0", false},
		{"v0.1.0", "v0.2.0", false},
		{"v0.1.0", "v0.1.0-rc1", true},
		{"v0.1.0-rc1", "v0.1.0", false},
		{"v0.1.0", "dev", true},
	}
	for _, tc := range cases {
		if got := version.IsNewer(tc.cand, tc.cur); got != tc.want {
			t.Errorf("IsNewer(%q, %q) = %v, want %v", tc.cand, tc.cur, got, tc.want)
		}
	}
}

func TestApplyVerifiedUpdateAndRejectBadChecksum(t *testing.T) {
	newBin := []byte("#!/bin/sh\necho slack-rex v0.2.0\n")
	archive := makeTestTarGz(t, "slack-rex", newBin)
	sum := sha256.Sum256(archive)
	assetName := "slack-rex_v0.2.0_darwin_arm64.tar.gz"
	goodChecksums := fmt.Sprintf("%s  %s\n", hex.EncodeToString(sum[:]), assetName)
	badChecksums := fmt.Sprintf("%s  %s\n", "0000000000000000000000000000000000000000000000000000000000000000", assetName)

	serveChecksums := goodChecksums
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/acme/slack-rex/releases/latest":
			_ = json.NewEncoder(w).Encode(Release{
				TagName: "v0.2.0",
				HTMLURL: "https://github.com/acme/slack-rex/releases/tag/v0.2.0",
				Assets: []ReleaseAsset{
					{Name: assetName, BrowserDownloadURL: "https://mock.github.test/download/" + assetName},
					{Name: "checksums.txt", BrowserDownloadURL: "https://mock.github.test/download/checksums.txt"},
				},
			})
		case "/download/" + assetName:
			_, _ = w.Write(archive)
		case "/download/checksums.txt":
			_, _ = w.Write([]byte(serveChecksums))
		default:
			http.NotFound(w, r)
		}
	})

	target := filepath.Join(t.TempDir(), "slack-rex")
	if err := os.WriteFile(target, []byte("old-binary"), 0o755); err != nil {
		t.Fatalf("write old binary: %v", err)
	}

	opts := Options{
		Repo:           "acme/slack-rex",
		CurrentVersion: "v0.1.0",
		TargetPath:     target,
		GOOS:           "darwin",
		GOARCH:         "arm64",
		APIBaseURL:     "https://mock.github.test",
		HTTPClient:     &http.Client{Transport: roundTripHandler{h: h}},
	}

	// Bad checksum must reject and leave existing binary untouched.
	serveChecksums = badChecksums
	if _, err := Apply(context.Background(), opts); err == nil {
		t.Fatalf("expected checksum mismatch error, got nil")
	}
	if cur, _ := os.ReadFile(target); string(cur) != "old-binary" {
		t.Fatalf("target binary modified despite checksum mismatch!")
	}

	// Good checksum installs cleanly and atomically replaces binary.
	serveChecksums = goodChecksums
	res, err := Apply(context.Background(), opts)
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if !res.Updated || res.LatestVersion != "v0.2.0" {
		t.Fatalf("unexpected Apply result: %+v", res)
	}
	got, err := os.ReadFile(target)
	if err != nil || !bytes.Equal(got, newBin) {
		t.Fatalf("target binary mismatch: got=%q err=%v", string(got), err)
	}

	// Already up-to-date must no-op unless Force is set.
	opts.CurrentVersion = "v0.2.0"
	res2, err := Apply(context.Background(), opts)
	if err != nil || res2.Updated || res2.Available {
		t.Fatalf("expected up-to-date no-op, got %+v err=%v", res2, err)
	}
}
