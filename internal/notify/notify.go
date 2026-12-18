package notify

import (
	"context"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"
)

// Notifier dispatches rate-limited native OS desktop notifications (macOS / Linux).
type Notifier struct {
	mu       sync.Mutex
	lastSent map[string]time.Time
	cooldown time.Duration
	sendFn   func(title, subtitle, body string) error
}

// New creates a Notifier with a per-channel cooldown to prevent notification floods.
func New(cooldown time.Duration) *Notifier {
	if cooldown <= 0 {
		cooldown = 3 * time.Second
	}
	return &Notifier{
		lastSent: make(map[string]time.Time),
		cooldown: cooldown,
		sendFn:   Send,
	}
}

// Notify sends a desktop notification unless throttled for key or disabled via env.
func (n *Notifier) Notify(key, title, subtitle, body string) bool {
	if n == nil || os.Getenv("SLACK_REX_NO_DESKTOP_NOTIFY") != "" {
		return false
	}
	now := time.Now()
	n.mu.Lock()
	if key != "" {
		if prev, ok := n.lastSent[key]; ok && now.Sub(prev) < n.cooldown {
			n.mu.Unlock()
			return false
		}
		n.lastSent[key] = now
	}
	fn := n.sendFn
	n.mu.Unlock()
	if fn == nil {
		return false
	}
	_ = fn(cleanText(title, 80), cleanText(subtitle, 80), cleanText(body, 220))
	return true
}

// Send dispatches a single native OS desktop notification using safe argument passing
// (zero shell or AppleScript interpolation).
func Send(title, subtitle, body string) error {
	if os.Getenv("SLACK_REX_NO_DESKTOP_NOTIFY") != "" {
		return nil
	}
	title = cleanText(title, 80)
	subtitle = cleanText(subtitle, 80)
	body = cleanText(body, 220)
	if title == "" {
		title = "slack-rex"
	}
	if body == "" {
		body = "New Slack activity"
	}

	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()

	switch runtime.GOOS {
	case "darwin":
		if _, err := exec.LookPath("osascript"); err != nil {
			return nil
		}
		// Pass text via AppleScript argv so arbitrary Slack text can never break syntax or inject commands.
		args := []string{
			"-e", "on run argv",
			"-e", "display notification (item 1 of argv) with title (item 2 of argv) subtitle (item 3 of argv)",
			"-e", "end run",
			"--", body, title, subtitle,
		}
		return exec.CommandContext(ctx, "osascript", args...).Run()

	case "linux":
		if _, err := exec.LookPath("notify-send"); err != nil {
			return nil
		}
		fullTitle := title
		if subtitle != "" {
			fullTitle = title + " — " + subtitle
		}
		return exec.CommandContext(ctx, "notify-send", "-a", "slack-rex", "--", fullTitle, body).Run()
	}
	return nil
}

func cleanText(s string, maxRunes int) string {
	s = strings.Join(strings.Fields(s), " ")
	if maxRunes <= 0 {
		return s
	}
	r := []rune(s)
	if len(r) > maxRunes {
		return string(r[:maxRunes-1]) + "…"
	}
	return s
}
