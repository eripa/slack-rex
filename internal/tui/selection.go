package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/kvkenyon/slack-rex/internal/store"
)

type textSelection struct {
	dragging bool
	active   bool
	startX   int
	startY   int
	endX     int
	endY     int
	bounds   clickRect
}

func (s textSelection) normalized() (x1, y1, x2, y2 int) {
	x1, y1, x2, y2 = s.startX, s.startY, s.endX, s.endY
	if y1 > y2 || (y1 == y2 && x1 > x2) {
		x1, x2 = x2, x1
		y1, y2 = y2, y1
	}
	return x1, y1, x2, y2
}

func (s textSelection) movedEnough() bool {
	dx := s.endX - s.startX
	if dx < 0 {
		dx = -dx
	}
	dy := s.endY - s.startY
	if dy < 0 {
		dy = -dy
	}
	return dy > 0 || dx >= 2
}

// extractSelectedText extracts plain text inside the drag selection clamped to the
// inner content columns of the active pane (excluding borders and thick selection bars).
func extractSelectedText(screenLines []string, sel textSelection) string {
	if !sel.active || len(screenLines) == 0 {
		return ""
	}
	x1, y1, x2, y2 := sel.normalized()
	minX := sel.bounds.x1 + 2
	maxX := sel.bounds.x2 - 2
	if minX < 0 {
		minX = 0
	}
	if maxX <= minX {
		return ""
	}
	if y1 < 0 {
		y1 = 0
	}
	if y2 >= len(screenLines) {
		y2 = len(screenLines) - 1
	}

	var out []string
	for y := y1; y <= y2; y++ {
		plain := ansi.Strip(screenLines[y])
		rowStart := minX
		rowEnd := maxX
		if y == y1 && x1 > rowStart {
			rowStart = x1
		}
		if y == y2 && x2+1 < rowEnd {
			rowEnd = x2 + 1
		}
		if rowStart >= rowEnd {
			continue
		}
		seg := ansi.Cut(plain, rowStart, rowEnd)
		// Strip leading thick selection gutter if dragged from the very left edge.
		seg = strings.TrimPrefix(seg, "┃ ")
		seg = strings.TrimRight(seg, " ")
		out = append(out, seg)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

// applySelectionHighlight renders a reverse-video highlight over the active drag selection
// while preserving exact display widths on every line.
func applySelectionHighlight(screenLines []string, sel textSelection) []string {
	if !sel.active || len(screenLines) == 0 {
		return screenLines
	}
	x1, y1, x2, y2 := sel.normalized()
	minX := sel.bounds.x1 + 2
	maxX := sel.bounds.x2 - 2
	if minX < 0 {
		minX = 0
	}
	if maxX <= minX {
		return screenLines
	}
	if y1 < 0 {
		y1 = 0
	}
	if y2 >= len(screenLines) {
		y2 = len(screenLines) - 1
	}

	res := append([]string(nil), screenLines...)
	for y := y1; y <= y2; y++ {
		rowStart := minX
		rowEnd := maxX
		if y == y1 && x1 > rowStart {
			rowStart = x1
		}
		if y == y2 && x2+1 < rowEnd {
			rowEnd = x2 + 1
		}
		if rowStart >= rowEnd {
			continue
		}
		line := res[y]
		lineW := ansi.StringWidth(line)
		if rowStart >= lineW {
			continue
		}
		if rowEnd > lineW {
			rowEnd = lineW
		}
		left := ansi.Cut(line, 0, rowStart)
		mid := ansi.Strip(ansi.Cut(line, rowStart, rowEnd))
		right := ansi.Cut(line, rowEnd, lineW)
		res[y] = left + "\x1b[7m" + mid + "\x1b[27m" + right
	}
	return res
}

// extractMessageCopyText produces clean plain text for Vim `y` (yank selected message).
func extractMessageCopyText(msg store.Message, users map[string]store.User, channels map[string]store.Channel, styles *themeStyles) string {
	// Pass a large wrap width so yanked prose keeps its original paragraphs without artificial terminal line breaks.
	rendered := RenderSlackMessage(msg, users, channels, styles, 10000)
	lines := strings.Split(ansi.Strip(rendered), "\n")
	for i := range lines {
		lines[i] = strings.TrimRight(lines[i], " ")
	}
	plain := strings.TrimSpace(strings.Join(lines, "\n"))
	if plain != "" {
		return plain
	}
	if len(msg.Files) > 0 {
		names := make([]string, 0, len(msg.Files))
		for _, f := range msg.Files {
			if f.Permalink != "" {
				names = append(names, sanitizeTerminalText(f.Permalink))
			} else if f.Name != "" {
				names = append(names, sanitizeTerminalText(f.Name))
			}
		}
		return strings.Join(names, "\n")
	}
	return strings.TrimSpace(sanitizeTerminalText(msg.Text))
}

// extractMessageAltCopyText produces the secondary yank target for `Y` (link, file permalink, or full quote).
func extractMessageAltCopyText(msg store.Message, users map[string]store.User, channels map[string]store.Channel, styles *themeStyles) (text, label string) {
	if links := ExtractLinks(msg.Text); len(links) > 0 {
		return sanitizeTerminalText(links[0]), "link"
	}
	for _, field := range strings.Fields(msg.Text) {
		trimmed := strings.Trim(field, "<>.,;:!?()[]\"'")
		if strings.HasPrefix(trimmed, "https://") || strings.HasPrefix(trimmed, "http://") {
			if pipe := strings.IndexByte(trimmed, '|'); pipe > 0 {
				trimmed = trimmed[:pipe]
			}
			return sanitizeTerminalText(trimmed), "link"
		}
	}
	for _, f := range msg.Files {
		if f.Permalink != "" {
			return sanitizeTerminalText(f.Permalink), "file link"
		}
	}
	body := extractMessageCopyText(msg, users, channels, styles)
	if body == "" {
		return "", ""
	}
	author := msg.AuthorName
	if author == "" {
		author = msg.Username
	}
	if author == "" {
		author = msg.UserID
	}
	if author == "" {
		return body, "message"
	}
	author = sanitizeTerminalText(author)
	return fmt.Sprintf("%s (%s): %s", author, FormatSlackTS(msg.TS), body), "quote"
}
