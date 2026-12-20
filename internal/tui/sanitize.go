package tui

import "github.com/kvkenyon/slack-rex/internal/termtext"

// sanitizeTerminalText strips terminal control bytes from untrusted Slack text
// before rendering or styling.
func sanitizeTerminalText(s string) string {
	return termtext.Sanitize(s)
}
