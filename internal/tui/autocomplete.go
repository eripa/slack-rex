package tui

import (
	"fmt"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

type acCandidate struct {
	kind       byte   // '@', '#', or ':'
	icon       string // presence dot, '#', '🔒', or emoji glyph
	iconStyle  lipgloss.Style
	label      string // primary display label (e.g. "@Alice", "#engineering", ":rocket:")
	meta       string // secondary hint (e.g. "Alice Johnson", topic, or custom)
	insertText string // readable text inserted into composer (e.g. "@Alice", "#engineering", "🚀")
	wireToken  string // optional Slack wire format expanded on send (e.g. "<@U123>", "<#C123|engineering>")
}

// detectAutocompleteTrigger inspects the trailing word of the composer text for an active
// '@', '#', or ':' autocomplete trigger.
func detectAutocompleteTrigger(val string) (trigger byte, query string, tokenStart int, ok bool) {
	if val == "" {
		return 0, "", 0, false
	}
	// Find start of current word (after whitespace, newline, '(', or '[').
	start := strings.LastIndexAny(val, " \t\n([") + 1
	word := val[start:]
	if len(word) == 0 {
		return 0, "", 0, false
	}
	ch := word[0]
	switch ch {
	case '@', '#':
		// Trigger immediately on '@' or '#' (even 0 chars after) as long as there's no closing punctuation.
		q := word[1:]
		if strings.ContainsAny(q, ",;!?") {
			return 0, "", 0, false
		}
		return ch, q, start, true
	case ':':
		// Require at least 1 character after ':' and no closing ':' yet.
		q := word[1:]
		if len(q) == 0 || strings.ContainsAny(q, ": \t\n") {
			return 0, "", 0, false
		}
		return ':', q, start, true
	default:
		return 0, "", 0, false
	}
}

func (m *Model) clearComposerAutocomplete() {
	m.acActive = false
	m.acItems = nil
	m.acIdx = 0
	m.acStart = 0
	m.acTrigger = 0
}

func (m *Model) updateComposerAutocomplete() {
	if m.focus != focusComposer || m.modal != modalNone {
		m.clearComposerAutocomplete()
		return
	}
	trigger, query, start, ok := detectAutocompleteTrigger(m.composer.Value())
	if !ok {
		m.clearComposerAutocomplete()
		return
	}
	// If the user explicitly dismissed this exact trigger position, keep it closed until they move past it.
	if m.acDismissedAt == start && m.acDismissedTrigger == trigger {
		m.acActive = false
		m.acItems = nil
		return
	}
	m.acDismissedAt = -1
	m.acDismissedTrigger = 0

	items := m.buildAutocompleteCandidates(trigger, query, 8)
	if len(items) == 0 {
		m.clearComposerAutocomplete()
		return
	}
	m.acActive = true
	m.acTrigger = trigger
	m.acStart = start
	m.acItems = items
	if m.acIdx >= len(items) {
		m.acIdx = 0
	}
	if m.acIdx < 0 {
		m.acIdx = 0
	}
}

func (m *Model) buildAutocompleteCandidates(trigger byte, query string, limit int) []acCandidate {
	q := strings.ToLower(strings.TrimSpace(query))

	switch trigger {
	case '@':
		type rankedUser struct {
			cand  acCandidate
			score int // lower is better
		}
		var out []rankedUser
		// Workspace broadcast specials.
		specials := []struct {
			handle, desc, wire string
		}{
			{"here", "Notify active members in this channel", "<!here>"},
			{"channel", "Notify everyone in this channel", "<!channel>"},
			{"everyone", "Notify everyone in workspace", "<!everyone>"},
		}
		for _, sp := range specials {
			if q == "" || strings.HasPrefix(sp.handle, q) || strings.Contains(sp.handle, q) {
				sc := 30
				if q != "" && strings.HasPrefix(sp.handle, q) {
					sc = 15
				}
				out = append(out, rankedUser{
					cand: acCandidate{
						kind:       '@',
						icon:       "✦ ",
						iconStyle:  m.styles.badgeMention,
						label:      "@" + sp.handle,
						meta:       sp.desc,
						insertText: "@" + sp.handle,
						wireToken:  sp.wire,
					},
					score: sc,
				})
			}
		}

		// Real users from userByID.
		activeTeam := ""
		if m.activeChan != nil {
			activeTeam = m.activeChan.TeamID
		}
		for _, u := range m.userByID {
			if u.Deleted || u.ID == "" {
				continue
			}
			if activeTeam != "" && u.TeamID != "" && u.TeamID != activeTeam {
				continue
			}
			best := u.BestName()
			handle := u.Name
			if handle == "" {
				handle = best
			}
			lowBest := strings.ToLower(best)
			lowName := strings.ToLower(handle)
			lowReal := strings.ToLower(u.RealName)

			score := 100
			switch {
			case q == "":
				score = 20
			case strings.HasPrefix(lowName, q) || strings.HasPrefix(lowBest, q):
				score = 0
			case strings.HasPrefix(lowReal, q):
				score = 5
			case strings.Contains(lowName, q) || strings.Contains(lowBest, q) || strings.Contains(lowReal, q):
				score = 10
			case isFuzzySubsequence(lowBest, q) || isFuzzySubsequence(lowName, q):
				score = 25
			default:
				continue
			}
			online := m.isUserOnline(u.ID)
			if online {
				score -= 2
			}
			if u.IsBot {
				score += 8
			}
			icon := "○ "
			iconSt := m.styles.presenceAway
			if u.IsBot {
				icon = "◈ "
				iconSt = m.styles.appIcon
			} else if online {
				icon = "● "
				iconSt = m.styles.presenceOnline
			}
			meta := u.RealName
			if meta == best {
				meta = "@" + handle
			}
			out = append(out, rankedUser{
				cand: acCandidate{
					kind:       '@',
					icon:       icon,
					iconStyle:  iconSt,
					label:      "@" + best,
					meta:       meta,
					insertText: "@" + best,
					wireToken:  "<@" + u.ID + ">",
				},
				score: score,
			})
		}
		sort.SliceStable(out, func(i, j int) bool {
			if out[i].score != out[j].score {
				return out[i].score < out[j].score
			}
			return strings.ToLower(out[i].cand.label) < strings.ToLower(out[j].cand.label)
		})
		if len(out) > limit {
			out = out[:limit]
		}
		res := make([]acCandidate, len(out))
		for i, r := range out {
			res[i] = r.cand
		}
		return res

	case '#':
		type rankedChan struct {
			cand  acCandidate
			score int
		}
		activeTeam := ""
		if m.activeChan != nil {
			activeTeam = m.activeChan.TeamID
		}
		var out []rankedChan
		for _, c := range m.channels {
			if c.Kind != "channel" && c.Kind != "private" {
				continue
			}
			if activeTeam != "" && c.TeamID != "" && c.TeamID != activeTeam {
				continue
			}
			name := strings.TrimPrefix(c.Name, "#")
			if name == "" {
				name = strings.TrimPrefix(c.DisplayName, "#")
			}
			low := strings.ToLower(name)
			score := 100
			switch {
			case q == "":
				score = 20
			case strings.HasPrefix(low, q):
				score = 0
			case strings.Contains(low, q):
				score = 10
			case isFuzzySubsequence(low, q):
				score = 25
			default:
				continue
			}
			if c.IsMuted {
				score += 15
			}
			icon := "# "
			if c.IsPrivate {
				icon = "🔒 "
			}
			out = append(out, rankedChan{
				cand: acCandidate{
					kind:       '#',
					icon:       icon,
					iconStyle:  m.styles.subtle,
					label:      name,
					meta:       strings.Join(strings.Fields(c.Topic), " "),
					insertText: "#" + name,
					wireToken:  fmt.Sprintf("<#%s|%s>", c.ID, name),
				},
				score: score,
			})
		}
		sort.SliceStable(out, func(i, j int) bool {
			if out[i].score != out[j].score {
				return out[i].score < out[j].score
			}
			return strings.ToLower(out[i].cand.label) < strings.ToLower(out[j].cand.label)
		})
		if len(out) > limit {
			out = out[:limit]
		}
		res := make([]acCandidate, len(out))
		for i, r := range out {
			res[i] = r.cand
		}
		return res

	case ':':
		hits := FilterEmojis(m.emojiCatalog, q, limit)
		res := make([]acCandidate, 0, len(hits))
		for _, e := range hits {
			ins := e.Glyph
			meta := ""
			if e.IsCustom {
				ins = ":" + e.Name + ":"
				meta = "custom"
			}
			glyph := e.Glyph
			if glyph == "" {
				glyph = "✨"
			}
			res = append(res, acCandidate{
				kind:       ':',
				icon:       glyph + " ",
				iconStyle:  m.styles.itemNormal,
				label:      ":" + e.Name + ":",
				meta:       meta,
				insertText: ins,
			})
		}
		return res
	}
	return nil
}

// acceptComposerAutocomplete replaces the active trigger word with the selected suggestion.
func (m *Model) acceptComposerAutocomplete() bool {
	if !m.acActive || len(m.acItems) == 0 {
		return false
	}
	if m.acIdx < 0 || m.acIdx >= len(m.acItems) {
		m.acIdx = 0
	}
	chosen := m.acItems[m.acIdx]
	val := m.composer.Value()
	if m.acStart > len(val) {
		m.clearComposerAutocomplete()
		return false
	}
	nextVal := val[:m.acStart] + chosen.insertText + " "
	if chosen.wireToken != "" {
		if m.composerWireMap == nil {
			m.composerWireMap = make(map[string]string)
		}
		if m.composerWireCounts == nil {
			m.composerWireCounts = make(map[string]int)
		}
		m.composerWireMap[chosen.insertText] = chosen.wireToken
		m.composerWireCounts[chosen.insertText]++
	}
	m.composer.SetValue(nextVal)
	m.composer.CursorEnd()
	m.clearComposerAutocomplete()
	return true
}

func isWireTokenWordChar(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-'
}

// expandComposerWireTokens converts readable mentions/channels inserted via autocomplete
// (e.g. "@Alice Johnson", "#engineering") into canonical Slack wire tokens ("<@U123>", "<#C123|engineering>")
// using single-pass boundary-aware matching bounded by the number of accepted insertions,
// so accepting "@Al" never rewrites "@Albert" or later typed text.
func (m *Model) expandComposerWireTokens(text string) string {
	if len(m.composerWireMap) == 0 || text == "" {
		return text
	}
	keys := make([]string, 0, len(m.composerWireMap))
	for k := range m.composerWireMap {
		if k != "" {
			keys = append(keys, k)
		}
	}
	// Try longest keys first so "@Alice Johnson" matches before "@Al".
	sort.Slice(keys, func(i, j int) bool {
		if len(keys[i]) != len(keys[j]) {
			return len(keys[i]) > len(keys[j])
		}
		return keys[i] < keys[j]
	})

	remaining := make(map[string]int, len(keys))
	for _, k := range keys {
		if m.composerWireCounts != nil && m.composerWireCounts[k] > 0 {
			remaining[k] = m.composerWireCounts[k]
		} else {
			remaining[k] = 1
		}
	}

	var out strings.Builder
	out.Grow(len(text))
	i := 0
	for i < len(text) {
		matched := false
		// Check start boundary: either beginning of text or previous rune is not a word character.
		startOK := i == 0
		if !startOK {
			prev, _ := utf8.DecodeLastRuneInString(text[:i])
			startOK = !isWireTokenWordChar(prev)
		}
		if startOK {
			for _, k := range keys {
				if remaining[k] <= 0 || !strings.HasPrefix(text[i:], k) {
					continue
				}
				end := i + len(k)
				endOK := end == len(text)
				if !endOK {
					next, _ := utf8.DecodeRuneInString(text[end:])
					endOK = !isWireTokenWordChar(next)
				}
				if endOK {
					out.WriteString(m.composerWireMap[k])
					remaining[k]--
					i = end
					matched = true
					break
				}
			}
		}
		if !matched {
			r, sz := utf8.DecodeRuneInString(text[i:])
			out.WriteRune(r)
			i += sz
		}
	}
	return out.String()
}

// renderAutocompletePopup renders the inline autocomplete dropdown cleanly above the composer.
func (m *Model) renderAutocompletePopup(w int) string {
	if !m.acActive || len(m.acItems) == 0 {
		return ""
	}
	innerW := w - 4 // border(2) + padding(2)
	if innerW < 16 {
		innerW = 16
	}
	const maxVisible = 6
	start := 0
	if m.acIdx >= maxVisible {
		start = m.acIdx - maxVisible + 1
	}
	end := start + maxVisible
	if end > len(m.acItems) {
		end = len(m.acItems)
	}

	title := "Mentions"
	switch m.acTrigger {
	case '#':
		title = "Channels"
	case ':':
		title = "Emojis"
	}
	headerLeft := m.styles.header.Render(title)
	headerRight := m.styles.subtle.Render("Tab/Enter insert · Esc close")
	gap := innerW - lipgloss.Width(headerLeft) - lipgloss.Width(headerRight)
	hdr := headerLeft
	if gap >= 2 {
		hdr = headerLeft + strings.Repeat(" ", gap) + headerRight
	}
	lines := []string{ansi.Truncate(hdr, innerW, "")}

	for i := start; i < end; i++ {
		it := m.acItems[i]
		iconW := lipgloss.Width(it.icon)
		avail := innerW - iconW - 2
		if avail < 6 {
			avail = 6
		}
		labelText := ansi.Truncate(sanitizeTerminalText(it.label), avail, "…")
		metaPart := ""
		rem := avail - lipgloss.Width(labelText) - 2
		if it.meta != "" && rem >= 6 {
			metaPart = "  " + ansi.Truncate(sanitizeTerminalText(it.meta), rem, "…")
		}
		if i == m.acIdx {
			row := "▸ " + it.icon + labelText + metaPart
			lines = append(lines, m.styles.itemSelected.Width(innerW).MaxWidth(innerW).Render(ansi.Truncate(row, innerW, "")))
		} else {
			row := "  " + it.iconStyle.Render(it.icon) + m.styles.itemNormal.Render(labelText) + m.styles.subtle.Render(metaPart)
			lines = append(lines, ansi.Truncate(row, innerW, ""))
		}
	}

	box := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(lipgloss.Color("#7AA2F7")).
		Padding(0, 1).
		Width(w).
		MaxWidth(w)
	return box.Render(strings.Join(lines, "\n"))
}
