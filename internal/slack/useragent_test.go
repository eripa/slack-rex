package slack

import (
	"context"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
)

func TestUserAgentHelperAndOverride(t *testing.T) {
	ua := buildDefaultUserAgent("linux", "4.42.0")
	if !strings.Contains(ua, "Linux x86_64") || !strings.Contains(ua, "Slack/4.42.0") {
		t.Fatalf("unexpected linux UA: %q", ua)
	}
	uaMac := buildDefaultUserAgent("darwin", "")
	if !strings.Contains(uaMac, "Macintosh") || !strings.Contains(uaMac, "Slack/"+defaultSlackVersion) {
		t.Fatalf("unexpected darwin UA: %q", uaMac)
	}
	t.Setenv("SLACK_REX_USER_AGENT", "CustomSlackAgent/1.0")
	if got := UserAgent(); got != "CustomSlackAgent/1.0" {
		t.Fatalf("env override = %q, want CustomSlackAgent/1.0", got)
	}
}

func TestDownloadFileRejectsOversizedContentLength(t *testing.T) {
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "999999999999")
		w.WriteHeader(http.StatusOK)
	})
	cl := NewClient("T1", "xoxc-test", "xoxd-test")
	cl.SetHTTPClient(&http.Client{Transport: handlerRoundTripper{h: h}})

	dest := filepath.Join(t.TempDir(), "huge.bin")
	if err := cl.DownloadFile(context.Background(), "https://files.slack.com/huge.bin", dest); err == nil {
		t.Fatalf("expected error for oversized Content-Length")
	}
}
