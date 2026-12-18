package notify

import (
	"testing"
	"time"
)

func TestNotifierCooldownAndSanitization(t *testing.T) {
	t.Setenv("SLACK_REX_NO_DESKTOP_NOTIFY", "")
	n := New(50 * time.Millisecond)
	var calls [][3]string
	n.sendFn = func(title, subtitle, body string) error {
		calls = append(calls, [3]string{title, subtitle, body})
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
	if calls[0][2] != `Hello world "quoted" \test` {
		t.Fatalf("unexpected sanitized body: %q", calls[0][2])
	}

	// After cooldown expires, same key sends again.
	time.Sleep(60 * time.Millisecond)
	if !n.Notify("C1", "slack-rex · Alice", "#eng", "After cooldown") {
		t.Fatalf("expected notification after cooldown to send")
	}
}
