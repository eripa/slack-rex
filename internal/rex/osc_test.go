package rex

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"strings"
	"testing"
	"time"

	"github.com/kvkenyon/slack-rex/internal/rpc"
	"github.com/kvkenyon/slack-rex/internal/store"
)

func TestEncodeStatusAndTracker(t *testing.T) {
	var buf bytes.Buffer
	tr := NewStatusTracker(&buf)

	items := []store.InboxItem{
		{TeamID: "T1", ChannelID: "D1", ChannelName: "@Alice", Kind: "dm", Priority: "dm", UnreadCount: 2, Preview: "Hey\nthere!"},
		{TeamID: "T1", ChannelID: "C9", ChannelName: "#noise", Kind: "channel", Priority: "unread", UnreadCount: 5, Preview: "chatter"},
	}
	tr.Sync(items, nil)

	out := buf.String()
	if !strings.Contains(out, "\x1b]7501;state=blocked:id=dm/T1/D1:kind=question:app=slack:") {
		t.Fatalf("missing blocked DM OSC 7501 sequence: %q", out)
	}
	// Non-mention unread channels should be aggregated under one compact summary pill, not individual C9 records.
	if strings.Contains(out, "id=unread/T1/C9") {
		t.Fatalf("channel unread should be aggregated rather than emitting per-channel record: %q", out)
	}
	if !strings.Contains(out, "\x1b]7501;state=blocked:id=unread/channels:kind=question:app=slack:") {
		t.Fatalf("missing aggregated unread channels summary pill: %q", out)
	}
	// Verify base64 message had newline sanitized to space.
	wantMsg := base64.StdEncoding.EncodeToString([]byte("Hey there!"))
	if !strings.Contains(out, "msg="+wantMsg) {
		t.Fatalf("expected sanitized msg %q in %q", wantMsg, out)
	}

	// Clearing inbox should emit state=clear for dm/T1/D1 and unread/channels.
	buf.Reset()
	tr.Sync(nil, []rpc.WorkspaceStatus{{TeamID: "T1", TeamName: "Acme", AuthError: "expired"}})
	out2 := buf.String()
	if !strings.Contains(out2, "\x1b]7501;state=clear:id=dm/T1/D1\x1b\\") {
		t.Fatalf("expected clear sequence for resolved DM: %q", out2)
	}
	if !strings.Contains(out2, "\x1b]7501;state=clear:id=unread/channels\x1b\\") {
		t.Fatalf("expected clear sequence for unread/channels summary: %q", out2)
	}
	if !strings.Contains(out2, "state=blocked:id=auth/T1:kind=auth:app=slack:") {
		t.Fatalf("expected auth blocked sequence: %q", out2)
	}
}

func TestEncodeResumeMAC(t *testing.T) {
	now := time.Unix(1795543200, 0)
	seq := EncodeResume(1234, now, []string{"slack-rex", "tui"}, "/tmp", "secret-token")
	if !strings.HasPrefix(seq, "\x1b]7577;") || !strings.HasSuffix(seq, "\x1b\\") {
		t.Fatalf("malformed OSC 7577: %q", seq)
	}
	inner := strings.TrimSuffix(strings.TrimPrefix(seq, "\x1b]7577;"), "\x1b\\")
	idx := strings.LastIndex(inner, ":mac=")
	if idx == -1 {
		t.Fatalf("missing :mac= suffix: %q", inner)
	}
	body := inner[:idx]
	gotMAC := inner[idx+5:]
	want := sha256.Sum256([]byte(body + ":secret-token"))
	if gotMAC != hex.EncodeToString(want[:]) {
		t.Fatalf("MAC mismatch: got %s want %x", gotMAC, want)
	}
}

func TestTerminalDetectionAndKittyPlaceholders(t *testing.T) {
	// Clear terminal env vars so test is deterministic in any runner environment.
	for _, k := range []string{"REX_BLOCK", "TMUX", "ZELLIJ", "KITTY_WINDOW_ID", "WEZTERM_PANE", "GHOSTTY_RESOURCES_DIR", "TERM_PROGRAM", "TERM", "SLACK_REX_KITTY_EMOJIS"} {
		t.Setenv(k, "")
	}
	if got := TerminalHost(); got != "" {
		t.Fatalf("plain terminal host = %q, want empty", got)
	}
	if SupportsKittyPlaceholders() {
		t.Fatalf("plain terminal should NOT claim Kitty placeholder support")
	}

	t.Setenv("TMUX", "/tmp/tmux-501/default,123,0")
	if got := TerminalHost(); got != "tmux" {
		t.Fatalf("tmux host = %q, want tmux", got)
	}
	t.Setenv("TMUX", "")

	t.Setenv("TERM_PROGRAM", "ghostty")
	if !SupportsKittyPlaceholders() {
		t.Fatalf("Ghostty should support Kitty placeholders")
	}
	t.Setenv("SLACK_REX_KITTY_EMOJIS", "0")
	if SupportsKittyPlaceholders() {
		t.Fatalf("SLACK_REX_KITTY_EMOJIS=0 must disable Kitty placeholders")
	}
}

func TestHyperlinkRejectsUnsafeTargets(t *testing.T) {
	t.Parallel()
	label := "click"
	allowed := []string{
		"https://example.com/pr/42",
		"https://example.com/100%",
		"https://example.com/%zz",
		"http://example.com/path?a=1",
		"mailto:alice@example.com",
	}
	for _, u := range allowed {
		got := Hyperlink(u, label)
		want := "\x1b]8;;" + u + "\x1b\\" + label + "\x1b]8;;\x1b\\"
		if got != want {
			t.Fatalf("Hyperlink(%q) = %q, want %q", u, got, want)
		}
	}

	rejected := []string{
		"",
		"javascript:alert(1)",
		"file:///etc/passwd",
		"data:text/html,<script>alert(1)</script>",
		"relative/path",
		"//example.com/path",
		"https://example.com/\x1b]52;c;WA==\x07",
		"https://example.com/\u009b2J",
		"https://",
		"mailto:alice@example.com\x7f",
		"https:///path-without-host",
		"mailto:",
	}
	for _, u := range rejected {
		if got := Hyperlink(u, label); got != label {
			t.Fatalf("Hyperlink(%q) must reject unsafe target and return label, got %q", u, got)
		}
	}
}
