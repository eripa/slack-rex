package notify

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestNotifierCooldownAndSanitization(t *testing.T) {
	t.Setenv("SLACK_REX_NO_DESKTOP_NOTIFY", "")
	n := New(50 * time.Millisecond)
	var calls []Alert
	n.sendFn = func(a Alert) error {
		calls = append(calls, a)
		return nil
	}

	if !n.Notify("C1", "slack-rex · Alice\n", "#eng", "Hello\t\nworld \"quoted\" \\test") {
		t.Fatalf("expected first notification to send")
	}
	// Immediate second alert for same channel is throttled.
	if n.Notify("C1", "slack-rex · Alice", "#eng", "Second burst") {
		t.Fatalf("expected second rapid notification on same key to be throttled")
	}
	// Different channel is NOT throttled.
	if !n.Notify("C2", "slack-rex · Bob", "@Bob", "Ping") {
		t.Fatalf("expected notification on different channel key to send")
	}
	if len(calls) != 2 {
		t.Fatalf("expected 2 sent notifications, got %d", len(calls))
	}
	if calls[0].Body != `Hello world "quoted" \test` {
		t.Fatalf("unexpected sanitized body: %q", calls[0].Body)
	}

	// After cooldown expires, same key sends again.
	time.Sleep(60 * time.Millisecond)
	if !n.NotifyAlert(Alert{
		Key:       "C1",
		Title:     "slack-rex · Alice",
		Subtitle:  "#eng",
		Body:      "After cooldown",
		ClickArgs: []string{"/usr/local/bin/slack-rex", "jump", "--channel", "C1"},
	}) {
		t.Fatalf("expected notification after cooldown to send")
	}
	if len(calls) != 3 || !reflect.DeepEqual(calls[2].ClickArgs, []string{"/usr/local/bin/slack-rex", "jump", "--channel", "C1"}) {
		t.Fatalf("expected ClickArgs to be preserved, got %+v", calls)
	}
}

func TestCleanTextPreservesWordBoundariesAndStripsControls(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"bare_cr", "hello\rworld", "hello world"},
		{"multi_cr", "one\rtwo\rthree", "one two three"},
		{"crlf", "a\r\nb", "a b"},
	}
	for _, tc := range cases {
		if got := cleanText(tc.in, 100); got != tc.want {
			t.Fatalf("cleanText(%q, 100) = %q, want %q", tc.in, got, tc.want)
		}
	}

	injected := cleanText("hi\x1b]52;c;WA==\x07there", 100)
	if strings.Contains(injected, "\x1b") || strings.Contains(injected, "\x07") {
		t.Fatalf("cleanText left terminal controls: %q", injected)
	}
	if !strings.Contains(injected, "hi") || !strings.Contains(injected, "there") {
		t.Fatalf("cleanText dropped visible text: %q", injected)
	}
}

func TestBuildTerminalNotifierArgs(t *testing.T) {
	args := buildTerminalNotifierArgs(
		"T1/C1",
		"slack-rex · Alice",
		"#eng (thread)",
		"[Linear] leading bracket message",
		"com.superlogical.rex",
		[]string{"/path/with space/slack-rex", "jump", "--team", "T1", "--channel", "C1", "--thread", "1700.1", "--ts", "1700.2"},
	)
	joined := strings.Join(args, " | ")
	if !strings.Contains(joined, `\[Linear] leading bracket message`) {
		t.Fatalf("expected leading bracket in message to be escaped, got %s", joined)
	}
	if !strings.Contains(joined, "-group | slack-rex-T1/C1") {
		t.Fatalf("expected group flag, got %s", joined)
	}
	if !strings.Contains(joined, "-activate | com.superlogical.rex") {
		t.Fatalf("expected activate bundle ID flag, got %s", joined)
	}
	if !strings.Contains(joined, `'/path/with space/slack-rex' jump --team T1 --channel C1 --thread 1700.1 --ts 1700.2`) {
		t.Fatalf("expected safely quoted -execute command, got %s", joined)
	}
}
