package notify

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/kvkenyon/slack-rex/internal/termtext"
)

// Alert describes a desktop notification with optional click-to-jump command arguments.
type Alert struct {
	Key       string
	Title     string
	Subtitle  string
	Body      string
	ClickArgs []string
}

// Notifier dispatches rate-limited native OS desktop notifications (macOS / Linux).
type Notifier struct {
	mu       sync.Mutex
	lastSent map[string]time.Time
	cooldown time.Duration
	sendFn   func(Alert) error
}

// New creates a Notifier with a per-channel cooldown to prevent notification floods.
func New(cooldown time.Duration) *Notifier {
	if cooldown <= 0 {
		cooldown = 3 * time.Second
	}
	return &Notifier{
		lastSent: make(map[string]time.Time),
		cooldown: cooldown,
		sendFn:   SendAlert,
	}
}

// Notify sends a desktop notification unless throttled for key or disabled via env.
func (n *Notifier) Notify(key, title, subtitle, body string) bool {
	return n.NotifyAlert(Alert{
		Key:      key,
		Title:    title,
		Subtitle: subtitle,
		Body:     body,
	})
}

// NotifyAlert sends a desktop notification (with optional click action) unless throttled or disabled.
func (n *Notifier) NotifyAlert(alert Alert) bool {
	if n == nil || os.Getenv("SLACK_REX_NO_DESKTOP_NOTIFY") != "" {
		return false
	}
	now := time.Now()
	n.mu.Lock()
	if alert.Key != "" {
		if prev, ok := n.lastSent[alert.Key]; ok && now.Sub(prev) < n.cooldown {
			n.mu.Unlock()
			return false
		}
		n.lastSent[alert.Key] = now
	}
	fn := n.sendFn
	n.mu.Unlock()
	if fn == nil {
		return false
	}
	alert.Title = cleanText(alert.Title, 80)
	alert.Subtitle = cleanText(alert.Subtitle, 80)
	alert.Body = cleanText(alert.Body, 220)
	_ = fn(alert)
	return true
}

// Send dispatches a single native OS desktop notification without a click action.
func Send(title, subtitle, body string) error {
	return SendAlert(Alert{
		Title:    title,
		Subtitle: subtitle,
		Body:     body,
	})
}

// SendAlert dispatches a single native OS desktop notification using safe argument passing.
// On macOS it prefers `terminal-notifier` when available (enabling click-to-jump via -execute
// and -activate), and falls back to `osascript` with AppleScript argv passing.
func SendAlert(alert Alert) error {
	if os.Getenv("SLACK_REX_NO_DESKTOP_NOTIFY") != "" {
		return nil
	}
	title := cleanText(alert.Title, 80)
	subtitle := cleanText(alert.Subtitle, 80)
	body := cleanText(alert.Body, 220)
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
		if tn := findTerminalNotifier(); tn != "" {
			activateID := detectMacHostBundleID()
			args := buildTerminalNotifierArgs(alert.Key, title, subtitle, body, activateID, alert.ClickArgs)
			err := exec.CommandContext(ctx, tn, args...).Run()
			if err == nil {
				return nil
			}
			// Exit code 3 means UNUserNotificationCenter hasn't registered/authorized the bundle
			// via LaunchServices yet. Launching the .app once via `open -g -n` authorizes it.
			var exitErr *exec.ExitError
			if errors.As(err, &exitErr) && exitErr.ExitCode() == 3 {
				if bundle := terminalNotifierAppBundle(tn); bundle != "" {
					openArgs := append([]string{"-g", "-n", bundle, "--args"}, args...)
					if oerr := exec.CommandContext(ctx, "open", openArgs...).Run(); oerr == nil {
						return nil
					}
				}
			}
		}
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

func findTerminalNotifier() string {
	home, _ := os.UserHomeDir()
	candidates := []string{
		filepath.Join(home, "Applications", "terminal-notifier.app", "Contents", "MacOS", "terminal-notifier"),
		"/Applications/terminal-notifier.app/Contents/MacOS/terminal-notifier",
		"/opt/homebrew/bin/terminal-notifier",
		"/usr/local/bin/terminal-notifier",
	}
	for _, c := range candidates {
		if info, err := os.Stat(c); err == nil && !info.IsDir() {
			return c
		}
	}
	if p, err := exec.LookPath("terminal-notifier"); err == nil && p != "" {
		return p
	}
	return ""
}

func terminalNotifierAppBundle(binPath string) string {
	resolved := binPath
	if r, err := filepath.EvalSymlinks(binPath); err == nil {
		resolved = r
	}
	// Resolve .../terminal-notifier.app/Contents/MacOS/terminal-notifier -> .../terminal-notifier.app
	dir := resolved
	for i := 0; i < 4; i++ {
		if strings.HasSuffix(dir, ".app") {
			return dir
		}
		next := filepath.Dir(dir)
		if next == dir {
			break
		}
		dir = next
	}
	return ""
}

func detectMacHostBundleID() string {
	if _, err := os.Stat("/Applications/Rex.app"); err == nil {
		return "com.superlogical.rex"
	}
	return ""
}

func escapeTerminalNotifierValue(s string) string {
	if s == "" {
		return s
	}
	// terminal-notifier reads options through NSUserDefaults, which parses values
	// starting with plist/flag punctuation as structured data or flags unless escaped.
	switch s[0] {
	case '-', '[', '(', '{', '"', '<':
		return "\\" + s
	}
	return s
}

func buildTerminalNotifierArgs(key, title, subtitle, body, activateBundleID string, clickArgs []string) []string {
	args := []string{
		"-title", escapeTerminalNotifierValue(title),
		"-message", escapeTerminalNotifierValue(body),
		"-sound", "default",
	}
	if subtitle != "" {
		args = append(args, "-subtitle", escapeTerminalNotifierValue(subtitle))
	}
	if key != "" {
		args = append(args, "-group", "slack-rex-"+key)
	}
	if activateBundleID != "" {
		args = append(args, "-activate", activateBundleID)
	}
	if cmd := shellQuoteCommand(clickArgs); cmd != "" {
		args = append(args, "-execute", cmd)
	}
	return args
}

func shellQuoteCommand(argv []string) string {
	if len(argv) == 0 {
		return ""
	}
	parts := make([]string, 0, len(argv))
	for _, arg := range argv {
		if isBareShellSafe(arg) {
			parts = append(parts, arg)
		} else {
			parts = append(parts, "'"+strings.ReplaceAll(arg, "'", `'\''`)+"'")
		}
	}
	return strings.Join(parts, " ")
}

func isBareShellSafe(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') {
			continue
		}
		switch c {
		case '/', '.', '_', '-', ':', '@', '=':
			continue
		default:
			return false
		}
	}
	return true
}

func cleanText(s string, maxRunes int) string {
	s = strings.Join(strings.Fields(s), " ")
	s = termtext.Sanitize(s)
	if maxRunes <= 0 {
		return s
	}
	r := []rune(s)
	if len(r) > maxRunes {
		return string(r[:maxRunes-1]) + "…"
	}
	return s
}
