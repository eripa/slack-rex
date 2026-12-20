package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/kvkenyon/slack-rex/internal/rpc"
	"github.com/kvkenyon/slack-rex/internal/store"
)

var searchModes = []string{"hybrid", "local", "semantic", "remote"}

type searchDebounceMsg struct {
	seq uint64
}

func (m *Model) activeSearchMode() string {
	switch m.searchMode {
	case "hybrid", "local", "semantic", "remote":
		return m.searchMode
	default:
		if m.searchRem {
			return "remote"
		}
		return "hybrid"
	}
}

func (m *Model) openSearchModal() tea.Cmd {
	m.openModal(modalSearch, "Search messages… (in:#chan  from:@user  is:thread  has:file)")
	if m.searchMode == "" {
		m.searchMode = "hybrid"
	}
	m.searchRes = nil
	m.searchIdx = 0
	m.searchScroll = 0
	m.searchLastQuery = ""
	m.searchLoading = false
	// Fetch semantic index metadata immediately so the empty state shows provider & indexed count.
	return m.runSearchCmd("", m.activeSearchMode(), 0)
}

func (m *Model) scheduleSearchCmd() tea.Cmd {
	m.searchSeq++
	seq := m.searchSeq
	delay := 180 * time.Millisecond
	if m.activeSearchMode() == "remote" {
		delay = 450 * time.Millisecond
	}
	return tea.Tick(delay, func(time.Time) tea.Msg {
		return searchDebounceMsg{seq: seq}
	})
}

func (m *Model) runSearchCmd(query, mode string, seq uint64) tea.Cmd {
	if m.client == nil {
		return nil
	}
	team := m.activeTeam
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(m.ctx, 10*time.Second)
		defer cancel()
		var res rpc.SearchResult
		err := m.client.Call(ctx, "search_v2", rpc.SearchParams{
			TeamID: team,
			Query:  query,
			Mode:   mode,
			Limit:  30,
			Remote: mode == "remote",
		}, &res)
		return searchResultsMsg{
			seq:              seq,
			query:            query,
			mode:             mode,
			remote:           mode == "remote",
			results:          res.Results,
			semanticProvider: res.SemanticProvider,
			indexedCount:     res.IndexedCount,
			totalCount:       res.TotalCount,
			semanticNote:     res.SemanticNote,
			err:              err,
		}
	}
}

func (m *Model) cycleSearchMode(delta int) tea.Cmd {
	cur := m.activeSearchMode()
	idx := 0
	for i, mode := range searchModes {
		if mode == cur {
			idx = i
			break
		}
	}
	next := (idx + delta + len(searchModes)) % len(searchModes)
	m.searchMode = searchModes[next]
	m.searchRem = m.searchMode == "remote"
	m.searchIdx = 0
	m.searchScroll = 0
	q := strings.TrimSpace(m.modalInput.Value())
	m.searchSeq++
	if q == "" {
		m.searchRes = nil
		m.searchLoading = false
		return m.runSearchCmd("", m.searchMode, m.searchSeq)
	}
	m.searchLoading = true
	return m.runSearchCmd(q, m.searchMode, m.searchSeq)
}

func (m *Model) handleSearchKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	switch key {
	case "tab", "ctrl+r":
		return m, m.cycleSearchMode(1)
	case "shift+tab":
		return m, m.cycleSearchMode(-1)
	case "down", "ctrl+j", "ctrl+n":
		if m.searchIdx < len(m.searchRes)-1 {
			m.searchIdx++
		}
		return m, nil
	case "up", "ctrl+k", "ctrl+p":
		if m.searchIdx > 0 {
			m.searchIdx--
		}
		return m, nil
	case "pgdown", "ctrl+d":
		if len(m.searchRes) > 0 {
			m.searchIdx += 5
			if m.searchIdx >= len(m.searchRes) {
				m.searchIdx = len(m.searchRes) - 1
			}
		}
		return m, nil
	case "pgup", "ctrl+u":
		m.searchIdx -= 5
		if m.searchIdx < 0 {
			m.searchIdx = 0
		}
		return m, nil
	case "enter":
		q := strings.TrimSpace(m.modalInput.Value())
		if len(m.searchRes) > 0 && m.searchIdx >= 0 && m.searchIdx < len(m.searchRes) && q != "" {
			return m, m.jumpToSearchHit(m.searchRes[m.searchIdx])
		}
		if q == "" {
			return m, nil
		}
		m.searchSeq++
		m.searchLoading = true
		return m, m.runSearchCmd(q, m.activeSearchMode(), m.searchSeq)
	}

	prev := m.modalInput.Value()
	var cmd tea.Cmd
	m.modalInput, cmd = m.modalInput.Update(msg)
	cur := m.modalInput.Value()
	if cur != prev {
		trimmed := strings.TrimSpace(cur)
		if trimmed == "" {
			m.searchRes = nil
			m.searchIdx = 0
			m.searchScroll = 0
			m.searchLoading = false
			m.searchSeq++
			return m, cmd
		}
		m.searchLoading = true
		return m, tea.Batch(cmd, m.scheduleSearchCmd())
	}
	return m, cmd
}

func (m *Model) handleSearchClick(idx int) (tea.Model, tea.Cmd) {
	// Negative indices encode mode tab clicks: -10 -> hybrid, -11 -> local, -12 -> semantic, -13 -> remote.
	if idx <= -10 && idx >= -13 {
		modeIdx := -(idx + 10)
		if modeIdx >= 0 && modeIdx < len(searchModes) {
			m.searchMode = searchModes[modeIdx]
			m.searchRem = m.searchMode == "remote"
			m.searchIdx = 0
			m.searchScroll = 0
			q := strings.TrimSpace(m.modalInput.Value())
			m.searchSeq++
			if q == "" {
				m.searchRes = nil
				m.searchLoading = false
				return m, m.runSearchCmd("", m.searchMode, m.searchSeq)
			}
			m.searchLoading = true
			return m, m.runSearchCmd(q, m.searchMode, m.searchSeq)
		}
		return m, nil
	}
	if idx >= 0 && idx < len(m.searchRes) {
		if m.searchIdx == idx {
			// Second click on already-selected result jumps straight to it!
			return m, m.jumpToSearchHit(m.searchRes[idx])
		}
		m.searchIdx = idx
		return m, nil
	}
	return m, nil
}

func (m *Model) resolveSearchChannelName(hit store.Message) string {
	if hit.ChannelName != "" {
		return sanitizeTerminalText(hit.ChannelName)
	}
	if ch, ok := m.channelByID[hit.ChannelID]; ok && ch.DisplayName != "" {
		return sanitizeTerminalText(ch.DisplayName)
	}
	if hit.ChannelID != "" {
		return "#" + sanitizeTerminalText(hit.ChannelID)
	}
	return "#unknown"
}

func formatRelativeSlackTS(ts string) string {
	t := ParseSlackTS(ts)
	if t.IsZero() {
		return ""
	}
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	case d < 48*time.Hour:
		return "Yesterday"
	case d < 180*24*time.Hour:
		return t.Format("Jan 2")
	default:
		return t.Format("Jan 2, 2006")
	}
}

func (m *Model) cleanSearchSnippet(hit store.Message) string {
	txt := strings.TrimSpace(hit.Text)
	if txt == "" && len(hit.Files) > 0 {
		txt = "📎 " + hit.Files[0].Name
	}
	if txt == "" && len(hit.Attachments) > 0 {
		a := hit.Attachments[0]
		txt = firstNonEmpty(a.Title, a.Text, a.Fallback)
	}
	txt = RenderMrkdwnPlain(txt, m.userByID, m.channelByID)
	return strings.Join(strings.Fields(txt), " ")
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

// RenderMrkdwnPlain converts Slack mrkdwn links/mentions/emojis into clean plain text for search cards.
func RenderMrkdwnPlain(text string, users map[string]store.User, channels map[string]store.Channel) string {
	s := sanitizeTerminalText(text)
	if s == "" {
		return ""
	}
	s = replaceQuickUserMentions(s, users)
	// Replace <#C123|name> and <url|label> cleanly.
	for {
		start := strings.IndexByte(s, '<')
		if start < 0 {
			break
		}
		end := strings.IndexByte(s[start:], '>')
		if end < 0 {
			break
		}
		inner := s[start+1 : start+end]
		rep := inner
		if strings.HasPrefix(inner, "#") {
			parts := strings.SplitN(inner[1:], "|", 2)
			if len(parts) == 2 && parts[1] != "" {
				rep = "#" + parts[1]
			} else if ch, ok := channels[parts[0]]; ok && ch.DisplayName != "" {
				rep = sanitizeTerminalText(ch.DisplayName)
			} else {
				rep = "#" + parts[0]
			}
		} else if strings.HasPrefix(inner, "!") {
			parts := strings.SplitN(inner[1:], "|", 2)
			if len(parts) == 2 && parts[1] != "" {
				rep = parts[1]
			} else {
				rep = "@" + parts[0]
			}
		} else if bar := strings.IndexByte(inner, '|'); bar >= 0 {
			rep = inner[bar+1:]
		}
		s = s[:start] + rep + s[start+end+1:]
	}
	s = ReplaceEmojis(s)
	return s
}

func highlightSearchTerms(snippet, query string, hl lipgloss.Style) string {
	f := store.ParseSearchQuery(query)
	terms := strings.Fields(f.Text)
	if len(terms) == 0 || snippet == "" {
		return snippet
	}
	low := strings.ToLower(snippet)
	// Highlight the first matching term occurrence cleanly to keep ANSI widths stable.
	for _, term := range terms {
		lt := strings.ToLower(strings.Trim(term, `"'`))
		if len(lt) < 2 {
			continue
		}
		idx := strings.Index(low, lt)
		if idx >= 0 && idx+len(lt) <= len(snippet) {
			return snippet[:idx] + hl.Render(snippet[idx:idx+len(lt)]) + snippet[idx+len(lt):]
		}
	}
	return snippet
}

func (m *Model) renderSearchModal() (string, []clickRect) {
	// Size the Telescope modal generously (~86% width, ~78% height) within terminal bounds.
	totalW := m.width - 10
	if totalW > 128 {
		totalW = 128
	}
	if totalW < 56 {
		totalW = max(36, m.width-6)
	}
	bodyH := m.height - 14
	if bodyH > 26 {
		bodyH = 26
	}
	if bodyH < 10 {
		bodyH = 10
	}

	var relHits []clickRect
	mode := m.activeSearchMode()

	// Row 0: Header + clickable Mode tabs
	title := m.styles.header.Render("⌕ Search")
	modeLabels := []struct {
		key   string
		label string
	}{
		{"hybrid", "Hybrid"},
		{"local", "Local"},
		{"semantic", "Semantic"},
		{"remote", "Slack Remote"},
	}
	var tabParts []string
	tabWidths := make([]int, len(modeLabels))
	for i, ml := range modeLabels {
		var rendered string
		if ml.key == mode {
			rendered = m.styles.tabActive.Render(" " + ml.label + " ")
		} else {
			rendered = m.styles.tabInactive.Render(" " + ml.label + " ")
		}
		tabParts = append(tabParts, rendered)
		tabWidths[i] = lipgloss.Width(rendered)
	}
	tabsStr := strings.Join(tabParts, " ")
	titleW := lipgloss.Width(title)
	tabsW := lipgloss.Width(tabsStr)
	hdrGap := totalW - titleW - tabsW
	if hdrGap < 2 {
		hdrGap = 2
	}
	headerRow := ansi.Truncate(title+strings.Repeat(" ", hdrGap)+tabsStr, totalW, "")
	// Record clickable hit boxes for each mode tab on row 0.
	tabX := titleW + hdrGap
	for i, w := range tabWidths {
		relHits = append(relHits, clickRect{x1: tabX, y1: 0, x2: tabX + w, y2: 1, idx: -10 - i})
		tabX += w + 1
	}

	// Row 1: Search input + status/index pill
	statusRight := ""
	switch {
	case m.searchLoading:
		statusRight = m.styles.statusKey.Render("Searching…")
	case len(m.searchRes) > 0:
		statusRight = m.styles.subtle.Render(fmt.Sprintf("%d hits", len(m.searchRes)))
	case strings.TrimSpace(m.modalInput.Value()) != "":
		statusRight = m.styles.subtle.Render("0 hits")
	}
	if m.searchSemanticProvider != "" {
		semTag := fmt.Sprintf("✦ %s (%d/%d)", sanitizeTerminalText(m.searchSemanticProvider), m.searchIndexedCount, m.searchTotalCount)
		if statusRight != "" {
			statusRight += m.styles.subtle.Render(" · " + semTag)
		} else {
			statusRight = m.styles.subtle.Render(semTag)
		}
	}
	rightW := lipgloss.Width(statusRight)
	inputW := totalW - rightW - 4
	if inputW < 20 {
		inputW = 20
	}
	m.modalInput.SetWidth(inputW)
	inView := ansi.Truncate(m.modalInput.View(), inputW+2, "")
	inGap := totalW - lipgloss.Width(inView) - rightW
	if inGap < 1 {
		inGap = 1
	}
	inputRow := ansi.Truncate(inView+strings.Repeat(" ", inGap)+statusRight, totalW, "")

	// Row 2: Filter hint bar
	filterRow := m.styles.subtle.Render("  Filters: in:#channel · from:@user · is:thread · has:file · has:link")
	filterRow = ansi.Truncate(filterRow, totalW, "…")
	// Row 3: Full divider
	divRow := m.styles.divider.Render(strings.Repeat("─", totalW))

	topLines := []string{headerRow, inputRow, filterRow, divRow}
	bodyStartY := len(topLines)

	// Decide 2-column Telescope split (left results list | right full preview) when wide enough.
	split := totalW >= 72
	leftW := totalW
	previewW := 0
	if split {
		leftW = (totalW * 44) / 100
		if leftW < 30 {
			leftW = 30
		}
		previewW = totalW - leftW - 3 // " │ " separator
	}

	// Clamp searchIdx & compute scrollable card window (each card = 3 lines: header, snippet, blank).
	if m.searchIdx >= len(m.searchRes) {
		m.searchIdx = len(m.searchRes) - 1
	}
	if m.searchIdx < 0 {
		m.searchIdx = 0
	}
	const cardLines = 3
	maxCards := bodyH / cardLines
	if maxCards < 1 {
		maxCards = 1
	}
	if m.searchScroll > m.searchIdx {
		m.searchScroll = m.searchIdx
	}
	if m.searchIdx >= m.searchScroll+maxCards {
		m.searchScroll = m.searchIdx - maxCards + 1
	}
	if m.searchScroll < 0 {
		m.searchScroll = 0
	}

	// Build left column lines.
	leftLines := make([]string, 0, bodyH)
	q := strings.TrimSpace(m.modalInput.Value())
	if len(m.searchRes) == 0 {
		if m.searchLoading {
			leftLines = append(leftLines, "", m.styles.subtle.Render("  Searching messages…"))
		} else if q == "" {
			leftLines = append(leftLines,
				"",
				m.styles.itemNormal.Render("  Type to search live across Slack"),
				"",
				m.styles.subtle.Render("  Try:"),
				m.styles.subtle.Render("   • terminal browser"),
				m.styles.subtle.Render("   • in:#engineering deploy"),
				m.styles.subtle.Render("   • from:@alice is:thread"),
				m.styles.subtle.Render("   • has:file screenshot"),
			)
		} else if mode == "semantic" && m.searchSemanticProvider == "" {
			leftLines = append(leftLines,
				"",
				m.styles.itemMention.Render("  Semantic search not configured"),
				"",
				m.styles.subtle.Render("  "+ansi.Truncate(sanitizeTerminalText(m.searchSemanticNote), leftW-4, "…")),
			)
		} else {
			leftLines = append(leftLines,
				"",
				m.styles.subtle.Render("  No matches in "+mode+" search."),
				m.styles.subtle.Render("  Press Tab for Slack Remote search."),
			)
		}
	} else {
		end := m.searchScroll + maxCards
		if end > len(m.searchRes) {
			end = len(m.searchRes)
		}
		for i := m.searchScroll; i < end; i++ {
			hit := m.searchRes[i]
			cardY := bodyStartY + len(leftLines)
			chName := m.resolveSearchChannelName(hit)
			relTime := formatRelativeSlackTS(hit.TS)
			author := hit.AuthorName
			if author == "" {
				author = hit.Username
			}
			if author == "" {
				author = hit.UserID
			}
			author = sanitizeTerminalText(author)
			badges := ""
			if hit.ThreadTS != "" && hit.ThreadTS != hit.TS {
				badges += " 🧵"
			}
			if hit.MatchSource == "semantic" || hit.MatchSource == "hybrid" {
				badges += " ✦"
			}

			// Line 1: channel · author · time
			metaRight := relTime + badges
			metaAvail := leftW - 3 - lipgloss.Width(metaRight)
			if metaAvail < 8 {
				metaAvail = 8
			}
			headLeft := ansi.Truncate(chName+" · "+author, metaAvail, "…")
			pad1 := leftW - 2 - lipgloss.Width(headLeft) - lipgloss.Width(metaRight)
			if pad1 < 1 {
				pad1 = 1
			}

			// Line 2: cleaned snippet
			snipRaw := m.cleanSearchSnippet(hit)
			snipTrunc := ansi.Truncate(snipRaw, max(6, leftW-3), "…")

			if i == m.searchIdx {
				l1 := "▸ " + headLeft + strings.Repeat(" ", pad1) + metaRight
				l2 := "  " + snipTrunc
				leftLines = append(leftLines,
					m.styles.itemSelected.Width(leftW).MaxWidth(leftW).Render(ansi.Truncate(l1, leftW, "")),
					m.styles.itemSelected.Width(leftW).MaxWidth(leftW).Render(ansi.Truncate(l2, leftW, "")),
					"",
				)
			} else {
				l1 := "  " + m.styles.authorStyle(chName).Render(headLeft) + strings.Repeat(" ", pad1) + m.styles.subtle.Render(metaRight)
				snipStyled := highlightSearchTerms(snipTrunc, q, m.styles.itemMention)
				l2 := "  " + m.styles.itemNormal.Render(snipStyled)
				leftLines = append(leftLines,
					ansi.Truncate(l1, leftW, ""),
					ansi.Truncate(l2, leftW, ""),
					"",
				)
			}
			relHits = append(relHits, clickRect{x1: 0, y1: cardY, x2: leftW, y2: cardY + 2, idx: i})
		}
	}
	for len(leftLines) < bodyH {
		leftLines = append(leftLines, "")
	}
	if len(leftLines) > bodyH {
		leftLines = leftLines[:bodyH]
	}

	// Build right preview column lines (when split).
	var bodyLines []string
	if !split {
		bodyLines = leftLines
	} else {
		rightLines := m.renderSearchPreview(previewW, bodyH)
		sep := m.styles.divider.Render(" │ ")
		for r := 0; r < bodyH; r++ {
			l := leftLines[r]
			lw := lipgloss.Width(l)
			if lw < leftW {
				l += strings.Repeat(" ", leftW-lw)
			} else if lw > leftW {
				l = ansi.Truncate(l, leftW, "")
			}
			rv := rightLines[r]
			if lipgloss.Width(rv) > previewW {
				rv = ansi.Truncate(rv, previewW, "…")
			}
			bodyLines = append(bodyLines, l+sep+rv)
		}
	}

	// Footer row
	footerDiv := m.styles.divider.Render(strings.Repeat("─", totalW))
	k := m.styles.statusKey.Render
	footer := fmt.Sprintf("  %s navigate · %s jump · %s mode (%s) · %s close",
		k("↑/↓"), k("Enter"), k("Tab"), mode, k("Esc"))
	if len(m.searchRes) > 0 {
		pos := m.styles.subtle.Render(fmt.Sprintf("%d/%d", m.searchIdx+1, len(m.searchRes)))
		fgap := totalW - lipgloss.Width(footer) - lipgloss.Width(pos)
		if fgap >= 2 {
			footer = footer + strings.Repeat(" ", fgap) + pos
		}
	}
	footer = ansi.Truncate(footer, totalW, "")

	all := append(topLines, bodyLines...)
	all = append(all, footerDiv, footer)
	return strings.Join(all, "\n"), relHits
}

func (m *Model) renderSearchPreview(w, h int) []string {
	var out []string
	if len(m.searchRes) == 0 || m.searchIdx < 0 || m.searchIdx >= len(m.searchRes) {
		out = append(out, m.styles.header.Render("Preview"))
		out = append(out, m.styles.divider.Render(strings.Repeat("─", w)))
		out = append(out, "")
		if m.searchSemanticProvider != "" {
			out = append(out,
				m.styles.itemActive.Render("✦ Semantic Search Active"),
				m.styles.subtle.Render("  Provider: "+sanitizeTerminalText(m.searchSemanticProvider)),
				m.styles.subtle.Render(fmt.Sprintf("  Indexed:  %d / %d cached messages", m.searchIndexedCount, m.searchTotalCount)),
				"",
				m.styles.subtle.Render("  Hybrid mode blends exact FTS5 + semantic"),
				m.styles.subtle.Render("  vectors via Reciprocal Rank Fusion (RRF)."),
			)
		} else {
			out = append(out,
				m.styles.itemNormal.Render("Semantic Search Setup (Optional)"),
				"",
				m.styles.subtle.Render("  Local & private via Ollama:"),
				m.styles.statusKey.Render("    ollama pull nomic-embed-text"),
				"",
				m.styles.subtle.Render("  Or cloud API via env var:"),
				m.styles.statusKey.Render("    OPENAI_API_KEY / GEMINI_API_KEY"),
				"",
				m.styles.subtle.Render("  Configure provider anytime in Settings (,)."),
			)
		}
		for len(out) < h {
			out = append(out, "")
		}
		return out[:h]
	}

	hit := m.searchRes[m.searchIdx]
	chName := m.resolveSearchChannelName(hit)
	author := hit.AuthorName
	if author == "" {
		author = hit.Username
	}
	if author == "" {
		author = hit.UserID
	}
	author = sanitizeTerminalText(author)
	t := ParseSlackTS(hit.TS)
	tsLabel := FormatSlackTS(hit.TS)
	if !t.IsZero() {
		day := FormatDayLabel(t)
		if day != "" {
			tsLabel = day + " " + tsLabel
		}
	}

	matchTag := ""
	switch hit.MatchSource {
	case "hybrid":
		matchTag = "✦ Hybrid"
	case "semantic":
		if hit.SearchScore > 0 {
			matchTag = fmt.Sprintf("✦ Semantic %.0f%%", hit.SearchScore*100)
		} else {
			matchTag = "✦ Semantic"
		}
	case "remote":
		matchTag = "☁ Slack Remote"
	case "lexical":
		matchTag = "Local FTS5"
	}

	headLeft := m.styles.header.Render(chName)
	if hit.ThreadTS != "" && hit.ThreadTS != hit.TS {
		headLeft += " " + m.styles.threadHint.Render("🧵 Thread")
	}
	if matchTag != "" {
		mt := m.styles.subtle.Render(matchTag)
		gap := w - lipgloss.Width(headLeft) - lipgloss.Width(mt)
		if gap >= 2 {
			headLeft += strings.Repeat(" ", gap) + mt
		}
	}
	out = append(out, ansi.Truncate(headLeft, w, "…"))
	out = append(out, ansi.Truncate(m.styles.authorStyle(author).Render(author)+"  "+m.styles.timestamp.Render(tsLabel), w, "…"))
	out = append(out, m.styles.divider.Render(strings.Repeat("─", w)))

	rendered := RenderSlackMessage(hit, m.userByID, m.channelByID, &m.styles, max(12, w-1))
	if rendered != "" {
		out = append(out, strings.Split(rendered, "\n")...)
	}
	for _, f := range hit.Files {
		out = append(out, m.styles.attachment.Render("📎 "+sanitizeTerminalText(f.Name)))
	}
	if rx := FormatReactions(hit.Reactions); rx != "" {
		out = append(out, "", m.styles.reactionPill.Render(rx))
	}

	for len(out) < h {
		out = append(out, "")
	}
	if len(out) > h {
		out = out[:h]
	}
	return out
}
