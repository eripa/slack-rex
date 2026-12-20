package tui

import (
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/kvkenyon/slack-rex/internal/rex"
	"github.com/kvkenyon/slack-rex/internal/store"
)

var (
	reUserMention    = regexp.MustCompile(`<@([A-Z0-9]+)(?:\|([^>]+))?>`)
	reChannelMention = regexp.MustCompile(`<#([A-Z0-9]+)(?:\|([^>]+))?>`)
	reSpecialMention = regexp.MustCompile(`<!(here|channel|everyone)(?:\|([^>]+))?>`)
	reSlackLink      = regexp.MustCompile(`<(https?://[^|>]+)(?:\|([^>]+))?>`)
	reMailto         = regexp.MustCompile(`<mailto:([^|>]+)(?:\|([^>]+))?>`)

	// Inline mrkdwn patterns (applied outside code spans/fences).
	reInlineCode = regexp.MustCompile("`([^`\n]+)`")
	reBold       = regexp.MustCompile(`(^|[\s(\[—–-])\*([^*\n]+)\*($|[\s.,!?:;)\]])`)
	reItalic     = regexp.MustCompile(`(^|[\s(\[—–-])_([^_\n]+)_($|[\s.,!?:;)\]])`)
	reStrike     = regexp.MustCompile(`(^|[\s(\[—–-])~([^~\n]+)~($|[\s.,!?:;)\]])`)
)

// RenderMrkdwn transforms Slack mrkdwn into clean plain+OSC8 text with resolved
// @mentions, #channels, Unicode emojis, and OSC 8 clickable links.
func RenderMrkdwn(text string, users map[string]store.User, channels map[string]store.Channel, enableOSC8 bool) string {
	return RenderMrkdwnStyled(text, users, channels, enableOSC8, nil)
}

// RenderMrkdwnStyled transforms Slack mrkdwn into richly styled terminal output
// (bold, italic, inline code, fenced code blocks, blockquotes, Unicode emojis,
// highlighted mentions/channels, and compact OSC 8 clickable links).
func RenderMrkdwnStyled(text string, users map[string]store.User, channels map[string]store.Channel, enableOSC8 bool, styles *themeStyles) string {
	s := sanitizeTerminalText(text)
	s = strings.ReplaceAll(s, "&amp;", "&")
	s = strings.ReplaceAll(s, "&lt;", "<")
	s = strings.ReplaceAll(s, "&gt;", ">")

	// Split around triple-backtick code fences so code blocks are never formatted as prose.
	segments := strings.Split(s, "```")
	var out strings.Builder
	for i, seg := range segments {
		if i%2 == 1 {
			// Inside a fenced code block.
			code := strings.Trim(seg, "\n")
			if styles != nil {
				if out.Len() > 0 && !strings.HasSuffix(out.String(), "\n") {
					out.WriteByte('\n')
				}
				out.WriteString(styles.codeBlock.Render(code))
				if i < len(segments)-1 {
					out.WriteByte('\n')
				}
			} else {
				out.WriteString(code)
			}
			continue
		}
		out.WriteString(renderProseLines(seg, users, channels, enableOSC8, styles))
	}
	return strings.TrimSpace(out.String())
}

func renderProseLines(seg string, users map[string]store.User, channels map[string]store.Channel, enableOSC8 bool, styles *themeStyles) string {
	lines := strings.Split(seg, "\n")
	for i, line := range lines {
		isQuote := false
		trimmed := strings.TrimLeft(line, " ")
		if strings.HasPrefix(trimmed, "> ") {
			isQuote = true
			line = strings.TrimPrefix(trimmed, "> ")
		} else if trimmed == ">" {
			isQuote = true
			line = ""
		}

		line = renderInlineLine(line, users, channels, enableOSC8, styles)
		if isQuote && styles != nil {
			line = styles.blockquote.Render(line)
		} else if isQuote {
			line = "▎ " + line
		}
		lines[i] = line
	}
	return strings.Join(lines, "\n")
}

func renderInlineLine(line string, users map[string]store.User, channels map[string]store.Channel, enableOSC8 bool, styles *themeStyles) string {
	// Protect inline `code` spans with placeholders before styling bold/italic/emojis.
	var codeSpans []string
	line = reInlineCode.ReplaceAllStringFunc(line, func(match string) string {
		m := reInlineCode.FindStringSubmatch(match)
		inner := m[1]
		// GitHub's Slack bot wraps commit/branch links in backticks: `<https://...|c85e0856>`
		if lm := reSlackLink.FindStringSubmatch(inner); lm != nil && lm[0] == inner {
			rawURL, label := lm[1], lm[2]
			if label == "" {
				label = shortenURL(rawURL)
			}
			styled := label
			if styles != nil {
				styled = styles.inlineCode.Render(label)
			}
			if enableOSC8 {
				styled = rex.Hyperlink(rawURL, styled)
			}
			idx := len(codeSpans)
			codeSpans = append(codeSpans, styled)
			return fmt.Sprintf("\x00CODE%d\x00", idx)
		}
		if styles != nil {
			inner = styles.inlineCode.Render("`" + inner + "`")
		} else {
			inner = "`" + inner + "`"
		}
		idx := len(codeSpans)
		codeSpans = append(codeSpans, inner)
		return fmt.Sprintf("\x00CODE%d\x00", idx)
	})

	// Protect links with placeholders so underscores in URLs don't trigger italic.
	var linkSpans []string
	line = reSlackLink.ReplaceAllStringFunc(line, func(match string) string {
		m := reSlackLink.FindStringSubmatch(match)
		rawURL := m[1]
		label := m[2]
		if label == "" {
			label = shortenURL(rawURL)
		}
		if strings.Contains(rawURL, "/huddle/") {
			label = "🎧 Huddle: " + label
		}
		rendered := label
		if styles != nil {
			rendered = styles.renderLink(label, false)
		}
		if enableOSC8 {
			rendered = rex.Hyperlink(rawURL, rendered)
		}
		idx := len(linkSpans)
		linkSpans = append(linkSpans, rendered)
		return fmt.Sprintf("\x00LINK%d\x00", idx)
	})

	line = reMailto.ReplaceAllStringFunc(line, func(match string) string {
		m := reMailto.FindStringSubmatch(match)
		label := m[1]
		if m[2] != "" {
			label = m[2]
		}
		rendered := label
		if styles != nil {
			rendered = styles.renderLink(label, false)
		}
		if enableOSC8 {
			rendered = rex.Hyperlink("mailto:"+m[1], rendered)
		}
		idx := len(linkSpans)
		linkSpans = append(linkSpans, rendered)
		return fmt.Sprintf("\x00LINK%d\x00", idx)
	})

	// Resolve @mentions, #channels, and <!here>/<!channel>.
	line = reUserMention.ReplaceAllStringFunc(line, func(match string) string {
		m := reUserMention.FindStringSubmatch(match)
		uid := m[1]
		name := uid
		if m[2] != "" {
			name = m[2]
		} else if u, ok := users[uid]; ok {
			name = u.BestName()
		}
		name = sanitizeTerminalText(name)
		tag := "@" + name
		if styles != nil {
			return styles.mentionText.Render(tag)
		}
		return tag
	})

	line = reChannelMention.ReplaceAllStringFunc(line, func(match string) string {
		m := reChannelMention.FindStringSubmatch(match)
		cid := m[1]
		name := cid
		if m[2] != "" {
			name = m[2]
		} else if c, ok := channels[cid]; ok {
			if c.Name != "" {
				name = c.Name
			} else {
				name = strings.TrimPrefix(c.DisplayName, "#")
			}
		}
		name = sanitizeTerminalText(name)
		tag := "#" + name
		if styles != nil {
			return styles.channelText.Render(tag)
		}
		return tag
	})

	line = reSpecialMention.ReplaceAllStringFunc(line, func(match string) string {
		m := reSpecialMention.FindStringSubmatch(match)
		tag := "@" + m[1]
		if styles != nil {
			return styles.mentionText.Render(tag)
		}
		return tag
	})

	// Convert Slack :shortcodes: to Unicode emojis!
	line = ReplaceEmojis(line)

	// Apply bold / italic / strikethrough styling when styles are provided.
	if styles != nil {
		line = reBold.ReplaceAllStringFunc(line, func(match string) string {
			m := reBold.FindStringSubmatch(match)
			return m[1] + styles.bold.Render(m[2]) + m[3]
		})
		line = reItalic.ReplaceAllStringFunc(line, func(match string) string {
			m := reItalic.FindStringSubmatch(match)
			return m[1] + styles.italic.Render(m[2]) + m[3]
		})
		line = reStrike.ReplaceAllStringFunc(line, func(match string) string {
			m := reStrike.FindStringSubmatch(match)
			return m[1] + styles.renderStrike(m[2]) + m[3]
		})
	}

	// Restore links and inline code spans.
	for i, l := range linkSpans {
		line = strings.ReplaceAll(line, fmt.Sprintf("\x00LINK%d\x00", i), l)
	}
	for i, c := range codeSpans {
		line = strings.ReplaceAll(line, fmt.Sprintf("\x00CODE%d\x00", i), c)
	}
	return line
}

func shortenURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return raw
	}
	host := strings.TrimPrefix(u.Host, "www.")
	path := strings.TrimRight(u.Path, "/")
	if path == "" {
		return host
	}
	if len(path) > 36 {
		parts := strings.Split(path, "/")
		if len(parts) >= 3 {
			path = "/" + parts[1] + "/…/" + parts[len(parts)-1]
		} else {
			path = path[:35] + "…"
		}
	}
	return host + path
}

// ExtractLinks returns all http(s) URLs present in a Slack mrkdwn message.
func ExtractLinks(text string) []string {
	matches := reSlackLink.FindAllStringSubmatch(text, -1)
	out := make([]string, 0, len(matches))
	seen := make(map[string]bool)
	for _, m := range matches {
		if len(m) >= 2 && !seen[m[1]] {
			seen[m[1]] = true
			out = append(out, m[1])
		}
	}
	return out
}

// ParseSlackTS parses a Slack timestamp ("1700000000.000100") to a time.Time.
func ParseSlackTS(ts string) time.Time {
	dot := strings.IndexByte(ts, '.')
	secStr := ts
	if dot > 0 {
		secStr = ts[:dot]
	}
	sec, err := strconv.ParseInt(secStr, 10, 64)
	if err != nil || sec <= 0 {
		return time.Time{}
	}
	return time.Unix(sec, 0)
}

// FormatSlackTS converts a Slack timestamp into a compact local time string.
func FormatSlackTS(ts string) string {
	t := ParseSlackTS(ts)
	if t.IsZero() {
		return ""
	}
	return t.Format("15:04")
}

// FormatDayLabel formats a date divider label ("Today", "Yesterday", "Dec 16").
func FormatDayLabel(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	now := time.Now()
	if t.Year() == now.Year() && t.YearDay() == now.YearDay() {
		return "Today"
	}
	y := now.AddDate(0, 0, -1)
	if t.Year() == y.Year() && t.YearDay() == y.YearDay() {
		return "Yesterday"
	}
	return t.Format("Mon, Jan 2")
}

// FormatReactions renders emoji reactions as crisp Unicode emoji + count badges.
func FormatReactions(reactions []store.Reaction) string {
	if len(reactions) == 0 {
		return ""
	}
	parts := make([]string, 0, len(reactions))
	for _, r := range reactions {
		parts = append(parts, fmt.Sprintf("%s %d", LookupEmoji(sanitizeTerminalText(r.Name)), r.Count))
	}
	return strings.Join(parts, "   ")
}
