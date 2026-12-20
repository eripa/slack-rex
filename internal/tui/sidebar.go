package tui

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/kvkenyon/slack-rex/internal/store"
)

const sidebarRecencyWindow = 30 * 24 * time.Hour

// isStaleConversation reports whether a conversation has a known timestamp older than
// sidebarRecencyWindow (or, for group DMs, no recent activity timestamp at all).
func isStaleConversation(c store.Channel, now time.Time) bool {
	if c.LatestTS == "" {
		return c.Kind == "mpim"
	}
	t := ParseSlackTS(c.LatestTS)
	if t.IsZero() {
		return c.Kind == "mpim"
	}
	return now.Sub(t) > sidebarRecencyWindow
}

// isAppDM reports whether a DM channel is with a Slack bot, integration, or system app.
func (m *Model) isAppDM(c store.Channel) bool {
	if c.Kind != "dm" {
		return false
	}
	idUpper := strings.ToUpper(c.DMUserID)
	if idUpper == "USLACKBOT" || idUpper == "USLACK" {
		return true
	}
	if u, ok := m.userByID[c.DMUserID]; ok && u.IsBot {
		return true
	}
	return false
}

func (m *Model) selfUserIDForTeam(teamID string) string {
	for _, ws := range m.workspaces {
		if ws.TeamID == teamID && ws.UserID != "" {
			return ws.UserID
		}
	}
	return ""
}

func (m *Model) isUserOnline(userID string) bool {
	if userID == "" {
		return false
	}
	return m.presenceByUser[userID] == "active"
}

// matchesSidebarFilter performs case-insensitive substring or Neovim-style fuzzy subsequence matching.
func matchesSidebarFilter(c store.Channel, query string) bool {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return true
	}
	for _, field := range []string{c.DisplayName, c.Name, c.Topic} {
		hay := strings.ToLower(field)
		if hay == "" {
			continue
		}
		if strings.Contains(hay, q) || isFuzzySubsequence(hay, q) {
			return true
		}
	}
	return false
}

func matchesThreadFilter(th store.UnreadThread, query string) bool {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return true
	}
	for _, field := range []string{th.ChannelName, th.RootText, th.LatestText} {
		hay := strings.ToLower(field)
		if hay == "" {
			continue
		}
		if strings.Contains(hay, q) || isFuzzySubsequence(hay, q) {
			return true
		}
	}
	return false
}

func isFuzzySubsequence(hay, needle string) bool {
	if needle == "" {
		return true
	}
	nr := []rune(needle)
	ni := 0
	for _, r := range hay {
		if r == nr[ni] {
			ni++
			if ni == len(nr) {
				return true
			}
		}
	}
	return false
}

// rebuildSidebarRows builds an agnostic Unreads feed (channels, DMs, and threads unified by recency)
// as well as organized collapsible All-view sections with online presence sorting and recency trimming.
func (m *Model) rebuildSidebarRows() {
	query := strings.TrimSpace(m.sidebarFilter.Value())
	filtering := query != ""

	type feedItem struct {
		latestTS string
		channel  *store.Channel
		thread   *store.UnreadThread
	}

	var mentionFeed, unreadFeed []feedItem
	var drafts []store.Channel
	var starred, allChans, humanDMs, groupDMs, appDMs, olderChans []store.Channel
	now := time.Now()

	for i := range m.channels {
		c := m.channels[i]
		// Muted channels stay completely hidden from the sidebar (manage/unmute in Settings).
		if c.IsMuted {
			continue
		}
		if filtering && !matchesSidebarFilter(c, query) {
			continue
		}
		_, hasDraft := m.draftsByKey[c.TeamID+"/"+c.ID+"/"]
		isUnread := c.UnreadCount > 0 || c.MentionCount > 0
		isActive := m.activeChan != nil && m.activeChan.ID == c.ID
		isSelfDM := c.Kind == "dm" && c.DMUserID != "" && c.DMUserID == m.selfUserIDForTeam(c.TeamID)

		if !filtering && m.unreadsOnly {
			if !isUnread && !hasDraft {
				continue
			}
			chCopy := c
			switch {
			case c.MentionCount > 0:
				mentionFeed = append(mentionFeed, feedItem{latestTS: c.LatestTS, channel: &chCopy})
			case isUnread:
				unreadFeed = append(unreadFeed, feedItem{latestTS: c.LatestTS, channel: &chCopy})
			default:
				drafts = append(drafts, c)
			}
			continue
		}

		// All mode (or active live filter): clean Slack-style sections with recency trimming.
		switch {
		case !filtering && (isUnread || hasDraft):
			chCopy := c
			if c.MentionCount > 0 {
				mentionFeed = append(mentionFeed, feedItem{latestTS: c.LatestTS, channel: &chCopy})
			} else if isUnread {
				unreadFeed = append(unreadFeed, feedItem{latestTS: c.LatestTS, channel: &chCopy})
			} else {
				drafts = append(drafts, c)
			}
		case !filtering && c.IsStarred:
			starred = append(starred, c)
		case !filtering && !isActive && !isSelfDM && !m.isUserOnline(c.DMUserID) && isStaleConversation(c, now):
			olderChans = append(olderChans, c)
		case m.isAppDM(c):
			appDMs = append(appDMs, c)
		case c.Kind == "dm":
			humanDMs = append(humanDMs, c)
		case c.Kind == "mpim":
			groupDMs = append(groupDMs, c)
		default:
			allChans = append(allChans, c)
		}
	}

	// Merge unread subscribed threads agnostically into the same Mentions / Unreads feed!
	for i := range m.unreadThreads {
		th := m.unreadThreads[i]
		if th.IsMuted || (th.UnreadCount <= 0 && th.MentionCount <= 0) {
			continue
		}
		if ch, ok := m.channelByID[th.ChannelID]; ok && ch.IsMuted {
			continue
		}
		if filtering && !matchesThreadFilter(th, query) {
			continue
		}
		thCopy := th
		latest := th.LatestReply
		if latest == "" {
			latest = th.ThreadTS
		}
		if th.MentionCount > 0 {
			mentionFeed = append(mentionFeed, feedItem{latestTS: latest, thread: &thCopy})
		} else {
			unreadFeed = append(unreadFeed, feedItem{latestTS: latest, thread: &thCopy})
		}
	}

	sortFeed := func(list []feedItem) {
		sort.SliceStable(list, func(i, j int) bool {
			if list[i].latestTS != list[j].latestTS {
				return list[i].latestTS > list[j].latestTS
			}
			// Tie-break: DMs & threads ahead of plain channels, then alphabetical.
			rank := func(it feedItem) int {
				if it.thread != nil {
					return 1
				}
				if it.channel != nil && (it.channel.Kind == "dm" || it.channel.Kind == "mpim") {
					return 0
				}
				return 2
			}
			if rank(list[i]) != rank(list[j]) {
				return rank(list[i]) < rank(list[j])
			}
			name := func(it feedItem) string {
				if it.thread != nil {
					return strings.ToLower(it.thread.ChannelName)
				}
				if it.channel != nil {
					return strings.ToLower(it.channel.DisplayName)
				}
				return ""
			}
			return name(list[i]) < name(list[j])
		})
	}
	sortFeed(mentionFeed)
	sortFeed(unreadFeed)

	// Sort channels alphabetically.
	sort.SliceStable(allChans, func(i, j int) bool {
		return strings.ToLower(allChans[i].DisplayName) < strings.ToLower(allChans[j].DisplayName)
	})
	// Sort human DMs: online users first, then most recent activity, then alphabetical.
	sort.SliceStable(humanDMs, func(i, j int) bool {
		onI := m.isUserOnline(humanDMs[i].DMUserID)
		onJ := m.isUserOnline(humanDMs[j].DMUserID)
		if onI != onJ {
			return onI
		}
		if humanDMs[i].LatestTS != humanDMs[j].LatestTS {
			return humanDMs[i].LatestTS > humanDMs[j].LatestTS
		}
		return strings.ToLower(humanDMs[i].DisplayName) < strings.ToLower(humanDMs[j].DisplayName)
	})
	// Sort group DMs by most recent activity and cap default visible count to keep sidebar uncluttered.
	sort.SliceStable(groupDMs, func(i, j int) bool {
		if groupDMs[i].LatestTS != groupDMs[j].LatestTS {
			return groupDMs[i].LatestTS > groupDMs[j].LatestTS
		}
		return strings.ToLower(groupDMs[i].DisplayName) < strings.ToLower(groupDMs[j].DisplayName)
	})
	if !filtering && len(groupDMs) > 8 {
		olderChans = append(olderChans, groupDMs[8:]...)
		groupDMs = groupDMs[:8]
	}
	// Combine human DMs followed by recent group DMs inside DIRECT MESSAGES.
	allDMs := append(humanDMs, groupDMs...)
	sort.SliceStable(appDMs, func(i, j int) bool {
		if appDMs[i].LatestTS != appDMs[j].LatestTS {
			return appDMs[i].LatestTS > appDMs[j].LatestTS
		}
		return strings.ToLower(appDMs[i].DisplayName) < strings.ToLower(appDMs[j].DisplayName)
	})
	sort.SliceStable(olderChans, func(i, j int) bool {
		if olderChans[i].LatestTS != olderChans[j].LatestTS {
			return olderChans[i].LatestTS > olderChans[j].LatestTS
		}
		return strings.ToLower(olderChans[i].DisplayName) < strings.ToLower(olderChans[j].DisplayName)
	})

	var rows []sidebarRow
	appendFeedGroup := func(key, title string, list []feedItem) {
		if len(list) == 0 {
			return
		}
		collapsed := !filtering && m.collapsedSections[key]
		header := "▾ " + title
		if collapsed {
			header = fmt.Sprintf("▸ %s (%d)", title, len(list))
		}
		rows = append(rows, sidebarRow{section: header, sectionKey: key})
		if collapsed {
			return
		}
		for _, it := range list {
			rows = append(rows, sidebarRow{channel: it.channel, thread: it.thread, sectionKey: key})
		}
	}
	appendGroup := func(key, title string, list []store.Channel, meta string) {
		if len(list) == 0 {
			return
		}
		collapsed := !filtering && m.collapsedSections[key]
		header := title
		if collapsed {
			header = fmt.Sprintf("▸ %s (%d)", title, len(list))
		} else if meta != "" {
			header = fmt.Sprintf("▾ %s · %s", title, meta)
		} else {
			header = "▾ " + title
		}
		rows = append(rows, sidebarRow{section: header, sectionKey: key})
		if collapsed {
			return
		}
		for i := range list {
			c := list[i]
			rows = append(rows, sidebarRow{channel: &c, sectionKey: key})
		}
	}

	onlineCount := 0
	for _, c := range humanDMs {
		if m.isUserOnline(c.DMUserID) {
			onlineCount++
		}
	}
	dmMeta := ""
	if onlineCount > 0 {
		dmMeta = fmt.Sprintf("● %d", onlineCount)
	}

	if !filtering && m.unreadsOnly {
		appendFeedGroup("MENTIONS", "MENTIONS", mentionFeed)
		appendFeedGroup("UNREADS", "UNREADS", unreadFeed)
		appendGroup("DRAFTS", "DRAFTS", drafts, "")
	} else {
		appendFeedGroup("MENTIONS", "MENTIONS", mentionFeed)
		appendFeedGroup("UNREADS", "UNREADS", unreadFeed)
		appendGroup("DRAFTS", "DRAFTS", drafts, "")
		appendGroup("STARRED", "STARRED", starred, "")
		appendGroup("CHANNELS", "CHANNELS", allChans, "")
		appendGroup("DMS", "DIRECT MESSAGES", allDMs, dmMeta)
		appendGroup("APPS", "APPS", appDMs, "")
		appendGroup("OLDER", "OLDER (30d+)", olderChans, "")
	}

	m.sidebarRows = rows
	m.clampSidebarIdx()
}

func (m *Model) selectedSidebarSectionKey() string {
	cur := 0
	for _, r := range m.sidebarRows {
		if !r.isSelectable() {
			continue
		}
		if cur == m.sidebarIdx {
			return r.sectionKey
		}
		cur++
	}
	return ""
}

func (m *Model) toggleSidebarSection(sectionKey string) {
	if sectionKey == "" {
		return
	}
	if m.collapsedSections == nil {
		m.collapsedSections = make(map[string]bool)
	}
	m.collapsedSections[sectionKey] = !m.collapsedSections[sectionKey]
	m.rebuildSidebarRows()
}

func (m *Model) workspaceHeaderName() string {
	if len(m.workspaces) == 1 && m.workspaces[0].TeamName != "" {
		return m.workspaces[0].TeamName
	}
	if m.activeTeam != "" {
		for _, ws := range m.workspaces {
			if ws.TeamID == m.activeTeam && ws.TeamName != "" {
				return ws.TeamName
			}
		}
	}
	if len(m.workspaces) > 1 {
		return fmt.Sprintf("Slack (%d workspaces)", len(m.workspaces))
	}
	return "Slack"
}

// keepSidebarCursorInView ensures m.sidebarIdx refers to a selectable row inside
// [start, start+maxRows-1] (used after direct viewport scrolling such as mouse wheel).
func (m *Model) keepSidebarCursorInView(start, maxRows int) {
	if len(m.sidebarRows) == 0 {
		return
	}
	end := start + maxRows
	if end > len(m.sidebarRows) {
		end = len(m.sidebarRows)
	}
	firstInView, lastInView := -1, -1
	curRow := -1
	chanIdx := 0
	for i, r := range m.sidebarRows {
		if !r.isSelectable() {
			continue
		}
		if chanIdx == m.sidebarIdx {
			curRow = i
		}
		if i >= start && i < end {
			if firstInView < 0 {
				firstInView = chanIdx
			}
			lastInView = chanIdx
		}
		chanIdx++
	}
	if firstInView < 0 {
		return
	}
	if curRow < start {
		m.sidebarIdx = firstInView
	} else if curRow >= end {
		m.sidebarIdx = lastInView
	}
}

func (m *Model) renderSidebar(w, h int) string {
	innerW := w - 4
	innerH := h - 2
	if innerH < 4 {
		innerH = 4
	}
	m.sidebarSectionHits = make(map[int]string)

	// Row 0 (screen Y = 1): Workspace header + clickable settings gear.
	wsTitle := ansi.Truncate(sanitizeTerminalText(m.workspaceHeaderName()), max(4, innerW-3), "…")
	gear := "⚙"
	wsPad := innerW - lipgloss.Width(wsTitle) - lipgloss.Width(gear)
	if wsPad < 1 {
		wsPad = 1
	}
	headerRow := m.styles.header.Render(wsTitle) + strings.Repeat(" ", wsPad) + m.styles.subtle.Render(gear)
	m.sidebarSettingsRect = clickRect{x1: 2 + innerW - 2, y1: 1, x2: 2 + innerW + 1, y2: 2}

	// Row 1 (screen Y = 2): Compact filter tab strip [Unreads N] All.
	unreadN := m.unreadChannelCount()
	unreadTab := fmt.Sprintf("Unreads %d", unreadN)
	allTab := "All"
	var unreadRendered, allRendered string
	if m.unreadsOnly && strings.TrimSpace(m.sidebarFilter.Value()) == "" {
		unreadRendered = m.styles.tabActive.Render(unreadTab)
		allRendered = m.styles.tabInactive.Render(allTab)
	} else {
		unreadRendered = m.styles.tabInactive.Render(unreadTab)
		allRendered = m.styles.tabActive.Render(allTab)
	}
	tabBar := unreadRendered + " " + allRendered
	uw := lipgloss.Width(unreadRendered)
	aw := lipgloss.Width(allRendered)
	m.sidebarTabUnreads = clickRect{x1: 2, y1: 2, x2: 2 + uw, y2: 3}
	m.sidebarTabAll = clickRect{x1: 3 + uw, y1: 2, x2: 3 + uw + aw, y2: 3}

	lines := []string{
		ansi.Truncate(headerRow, innerW, ""),
		ansi.Truncate(tabBar, innerW, ""),
	}
	// Only display the Neovim-style live filter bar when actively filtering or a filter query is set.
	m.sidebarFilterRect = clickRect{}
	if m.sidebarFiltering || strings.TrimSpace(m.sidebarFilter.Value()) != "" {
		m.sidebarFilter.SetWidth(max(6, innerW-3))
		var filterRow string
		if m.sidebarFiltering {
			filterRow = m.styles.statusKey.Render("/") + " " + ansi.Truncate(m.sidebarFilter.View(), max(4, innerW-2), "")
		} else {
			q := strings.TrimSpace(m.sidebarFilter.Value())
			filterRow = m.styles.statusKey.Render("/ ") + ansi.Truncate(q, max(4, innerW-6), "…") + " " + m.styles.subtle.Render("[×]")
		}
		lines = append(lines, ansi.Truncate(filterRow, innerW, ""))
		m.sidebarFilterRect = clickRect{x1: 2, y1: 3, x2: 2 + innerW, y2: 4}
	}
	lines = append(lines, m.styles.divider.Render(strings.Repeat("─", innerW)))

	if len(m.sidebarRows) == 0 {
		if strings.TrimSpace(m.sidebarFilter.Value()) != "" {
			lines = append(lines, "", m.styles.subtle.Render("No matching conversations"), m.styles.subtle.Render("Press Esc to clear filter"))
		} else if m.unreadsOnly {
			lines = append(lines, "", m.styles.subtle.Render("✨ Inbox zero!"), m.styles.subtle.Render("Press u for All or / filter"))
		} else {
			lines = append(lines, "", m.styles.subtle.Render("No channels yet"))
		}
	} else {
		selRowIdx := 0
		curChan := 0
		for i, r := range m.sidebarRows {
			if r.isSelectable() {
				if curChan == m.sidebarIdx {
					selRowIdx = i
					break
				}
				curChan++
			}
		}

		maxRows := innerH - len(lines)
		if maxRows < 1 {
			maxRows = 1
		}
		m.sidebarMaxRows = maxRows
		maxScroll := len(m.sidebarRows) - maxRows
		if maxScroll < 0 {
			maxScroll = 0
		}
		// Keep the scroll viewport anchored as the cursor walks freely up and down inside it,
		// only scrolling when the cursor reaches the top or bottom edge (like Vim/Neovim explorers).
		if m.sidebarScroll > maxScroll {
			m.sidebarScroll = maxScroll
		}
		if m.sidebarScroll < 0 {
			m.sidebarScroll = 0
		}
		if selRowIdx < m.sidebarScroll {
			m.sidebarScroll = selRowIdx
			// If a section header sits directly above the newly focused row, include it too.
			if m.sidebarScroll > 0 && !m.sidebarRows[m.sidebarScroll-1].isSelectable() {
				m.sidebarScroll--
			}
		} else if selRowIdx >= m.sidebarScroll+maxRows {
			m.sidebarScroll = selRowIdx - maxRows + 1
		}
		if m.sidebarScroll > maxScroll {
			m.sidebarScroll = maxScroll
		}
		if m.sidebarScroll < 0 {
			m.sidebarScroll = 0
		}
		start := m.sidebarScroll
		end := start + maxRows
		if end > len(m.sidebarRows) {
			end = len(m.sidebarRows)
		}

		chanCounter := 0
		for i := 0; i < start; i++ {
			if m.sidebarRows[i].isSelectable() {
				chanCounter++
			}
		}

		for i := start; i < end; i++ {
			row := m.sidebarRows[i]
			screenY := 1 + len(lines) // top border (1) + lines emitted so far
			if !row.isSelectable() {
				if row.sectionKey != "" {
					m.sidebarSectionHits[screenY] = row.sectionKey
				}
				lines = append(lines, ansi.Truncate(m.styles.sectionTitle.Render(sanitizeTerminalText(row.section)), innerW, "…"))
				continue
			}

			isCursor := chanCounter == m.sidebarIdx
			m.sidebarHitY[screenY] = chanCounter
			chanCounter++

			var badgeText string
			badgeStyle := m.styles.badgeUnread
			var prefixPlain, prefixStyled, displayLabel string
			var nameStyle lipgloss.Style

			if row.thread != nil {
				th := *row.thread
				isActive := m.activeChan != nil && m.activeChan.ID == th.ChannelID && m.threadOpen && m.threadTS == th.ThreadTS
				if th.MentionCount > 0 {
					badgeText = fmt.Sprintf("@%d", th.MentionCount)
					badgeStyle = m.styles.badgeMention
				} else if th.UnreadCount > 0 {
					badgeText = fmt.Sprintf("%d", th.UnreadCount)
				}
				prefixPlain, prefixStyled, displayLabel = m.sidebarThreadPresentation(th, isActive)
				switch {
				case isActive:
					nameStyle = m.styles.itemActive
				case th.MentionCount > 0:
					nameStyle = m.styles.itemMention
				default:
					nameStyle = m.styles.itemUnread
				}
			} else {
				c := row.channel
				isActive := m.activeChan != nil && c.ID == m.activeChan.ID && !m.threadOpen
				if c.MentionCount > 0 {
					badgeText = fmt.Sprintf("@%d", c.MentionCount)
					badgeStyle = m.styles.badgeMention
				} else if _, hasDraft := m.draftsByKey[c.TeamID+"/"+c.ID+"/"]; hasDraft {
					badgeText = "✎"
					badgeStyle = m.styles.badgeDraft
				} else if c.UnreadCount > 0 && !c.IsMuted {
					badgeText = fmt.Sprintf("%d", c.UnreadCount)
				}
				prefixPlain, prefixStyled, displayLabel = m.sidebarChannelPresentation(*c, isActive)
				nameStyle = m.styles.itemNormal
				switch {
				case isActive:
					nameStyle = m.styles.itemActive
				case c.MentionCount > 0 && !c.IsMuted:
					nameStyle = m.styles.itemMention
				case c.UnreadCount > 0 && !c.IsMuted:
					nameStyle = m.styles.itemUnread
				case c.IsMuted:
					nameStyle = m.styles.itemMuted
				}
			}

			displayLabel = sanitizeTerminalText(displayLabel)
			prefixW := lipgloss.Width(prefixPlain)
			badgeW := lipgloss.Width(badgeText)
			avail := innerW - prefixW - badgeW
			if badgeW > 0 {
				avail--
			}
			if avail < 4 {
				avail = 4
			}
			name := ansi.Truncate(displayLabel, avail, "…")
			nameW := lipgloss.Width(name)
			pad := innerW - prefixW - nameW - badgeW
			if pad < 0 {
				pad = 0
			}

			if isCursor && (m.focus == focusSidebar || m.sidebarFiltering) {
				full := prefixPlain + name + strings.Repeat(" ", pad) + badgeText
				lines = append(lines, m.styles.itemSelected.Width(innerW).MaxWidth(innerW).Render(ansi.Truncate(full, innerW, "")))
				continue
			}

			rendered := prefixStyled + nameStyle.Render(name) + strings.Repeat(" ", pad)
			if badgeText != "" {
				rendered += badgeStyle.Render(badgeText)
			}
			lines = append(lines, ansi.Truncate(rendered, innerW, ""))
		}
	}

	style := m.styles.sidebar
	if m.focus == focusSidebar || m.sidebarFiltering {
		style = m.styles.sidebarFocused
	}
	inner := clampLines(strings.Join(lines, "\n"), h-2)
	return style.Width(w).Height(h).MaxWidth(w).MaxHeight(h).Render(inner)
}

func (m *Model) sidebarThreadPresentation(th store.UnreadThread, isActive bool) (prefixPlain, prefixStyled, label string) {
	chName := sanitizeTerminalText(th.ChannelName)
	if chName == "" {
		if ch, ok := m.channelByID[th.ChannelID]; ok && ch.DisplayName != "" {
			chName = sanitizeTerminalText(ch.DisplayName)
		} else {
			chName = "#" + sanitizeTerminalText(th.ChannelID)
		}
	}
	snippet := strings.TrimSpace(sanitizeTerminalText(th.RootText))
	if snippet == "" {
		snippet = strings.TrimSpace(sanitizeTerminalText(th.LatestText))
	}
	if snippet != "" {
		snippet = strings.Join(strings.Fields(snippet), " ")
		// Clean up simple <@U...> mentions using userByID if available.
		snippet = replaceQuickUserMentions(snippet, m.userByID)
		label = chName + " · " + snippet
	} else {
		label = chName + " (thread)"
	}
	if isActive {
		return "▸ ", m.styles.itemActive.Render("▸ "), label
	}
	if th.MentionCount > 0 {
		return "🧵 ", m.styles.itemMention.Render("🧵 "), label
	}
	return "🧵 ", m.styles.threadHint.Render("🧵 "), label
}

func replaceQuickUserMentions(s string, users map[string]store.User) string {
	for {
		start := strings.Index(s, "<@")
		if start < 0 {
			break
		}
		end := strings.IndexByte(s[start:], '>')
		if end < 0 {
			break
		}
		raw := s[start+2 : start+end]
		uid := raw
		if bar := strings.IndexByte(raw, '|'); bar >= 0 {
			uid = raw[:bar]
		}
		displayUID := sanitizeTerminalText(uid)
		rep := "@" + displayUID
		if u, ok := users[uid]; ok {
			if u.DisplayName != "" {
				rep = "@" + sanitizeTerminalText(u.DisplayName)
			} else if u.RealName != "" {
				rep = "@" + sanitizeTerminalText(u.RealName)
			} else if u.Name != "" {
				rep = "@" + sanitizeTerminalText(u.Name)
			}
		}
		s = s[:start] + rep + s[start+end+1:]
	}
	return s
}

func (m *Model) sidebarChannelPresentation(c store.Channel, isActive bool) (prefixPlain, prefixStyled, label string) {
	label = c.DisplayName
	switch c.Kind {
	case "dm":
		label = strings.TrimPrefix(label, "@")
		if selfID := m.selfUserIDForTeam(c.TeamID); selfID != "" && c.DMUserID == selfID {
			label += " (you)"
		}
		if m.isAppDM(c) {
			if isActive {
				return "▸ ", m.styles.itemActive.Render("▸ "), label
			}
			return "◈ ", m.styles.appIcon.Render("◈ "), label
		}
		if m.isUserOnline(c.DMUserID) {
			return "● ", m.styles.presenceOnline.Render("● "), label
		}
		if isActive {
			return "▸ ", m.styles.itemActive.Render("▸ "), label
		}
		return "○ ", m.styles.presenceAway.Render("○ "), label

	case "mpim":
		count := strings.Count(label, ",") + 1
		if count > 9 {
			count = 9
		}
		p := fmt.Sprintf("%d ", count)
		if isActive {
			return "▸ ", m.styles.itemActive.Render("▸ "), label
		}
		return p, m.styles.subtle.Render(p), label

	default:
		if c.IsPrivate {
			label = strings.TrimPrefix(label, "#")
			if c.IsMuted {
				return "🔇", "🔇", label
			}
			if isActive {
				return "▸ ", m.styles.itemActive.Render("▸ "), "🔒 " + label
			}
			return "  ", "  ", "🔒 " + label
		}
		if c.IsMuted {
			return "🔇", "🔇", label
		}
		if isActive {
			return "▸ ", m.styles.itemActive.Render("▸ "), label
		}
		if c.UnreadCount > 0 {
			return "• ", m.styles.badgeUnread.Render("• "), label
		}
		return "  ", "  ", label
	}
}
