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

type triageLoadedMsg struct {
	items []store.TriageItem
	err   error
}

type triagePreviewLoadedMsg struct {
	key      string
	channel  store.Channel
	messages []store.Message
	err      error
}

type zenSetResultMsg struct {
	res        rpc.ZenResult
	openTriage bool
	err        error
}

func (m *Model) enterTriageMode() tea.Cmd {
	m.triageMode = true
	m.triageReplyFocus = false
	m.triageIdx = 0
	m.triageScroll = 0
	m.triageCleared = 0
	m.triageReplied = 0
	m.triageAcked = 0
	m.triageSwept = 0
	m.triageLoading = true
	m.triagePreviewKey = ""
	m.triagePreviewMsgs = nil
	m.triagePreviewChan = nil
	m.triagePreviewScroll = -1
	m.modal = modalNone
	m.composer.Blur()
	m.composer.SetValue("")
	m.clearComposerAutocomplete()
	return m.loadTriageCmd()
}

func (m *Model) exitTriageMode() {
	m.triageMode = false
	m.triageReplyFocus = false
	m.composer.Blur()
	m.clearComposerAutocomplete()
}

func (m *Model) loadTriageCmd() tea.Cmd {
	team := m.activeTeam
	cl := m.client
	if cl == nil {
		return nil
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(m.ctx, 8*time.Second)
		defer cancel()
		var items []store.TriageItem
		err := cl.Call(ctx, "triage", rpc.TriageParams{TeamID: team}, &items)
		return triageLoadedMsg{items: items, err: err}
	}
}

func (m *Model) loadTriagePreviewCmd(it store.TriageItem) tea.Cmd {
	cl := m.client
	if cl == nil {
		return nil
	}
	key := it.Key()
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(m.ctx, 10*time.Second)
		defer cancel()
		var res rpc.MessagesResult
		var err error
		if it.Kind == "thread" && it.ThreadTS != "" {
			err = cl.Call(ctx, "thread", rpc.ThreadParams{
				TeamID:   it.TeamID,
				Channel:  it.ChannelID,
				ThreadTS: it.ThreadTS,
			}, &res)
		} else {
			err = cl.Call(ctx, "messages", rpc.MessagesParams{
				TeamID:  it.TeamID,
				Channel: it.ChannelID,
				Limit:   25,
			}, &res)
		}
		return triagePreviewLoadedMsg{
			key:      key,
			channel:  res.Channel,
			messages: res.Messages,
			err:      err,
		}
	}
}

func (m *Model) selectedTriageItem() *store.TriageItem {
	if len(m.triageItems) == 0 {
		return nil
	}
	if m.triageIdx < 0 {
		m.triageIdx = 0
	}
	if m.triageIdx >= len(m.triageItems) {
		m.triageIdx = len(m.triageItems) - 1
	}
	return &m.triageItems[m.triageIdx]
}

func (m *Model) selectTriageIndex(idx int) tea.Cmd {
	if len(m.triageItems) == 0 {
		m.triageIdx = 0
		m.triagePreviewKey = ""
		m.triagePreviewMsgs = nil
		m.triagePreviewChan = nil
		return nil
	}
	if idx < 0 {
		idx = 0
	}
	if idx >= len(m.triageItems) {
		idx = len(m.triageItems) - 1
	}
	m.triageIdx = idx
	it := m.triageItems[idx]
	if it.DraftText != "" && !m.triageReplyFocus {
		m.composer.SetValue(it.DraftText)
	} else if !m.triageReplyFocus {
		m.composer.SetValue("")
	}
	if it.Key() == m.triagePreviewKey && len(m.triagePreviewMsgs) > 0 {
		return nil
	}
	m.triagePreviewKey = it.Key()
	m.triagePreviewScroll = -1
	return m.loadTriagePreviewCmd(it)
}

func (m *Model) removeTriageItemAndAdvance(idx int) tea.Cmd {
	if idx < 0 || idx >= len(m.triageItems) {
		return nil
	}
	m.triageItems = append(m.triageItems[:idx], m.triageItems[idx+1:]...)
	if m.triageIdx >= len(m.triageItems) && m.triageIdx > 0 {
		m.triageIdx = len(m.triageItems) - 1
	}
	m.triagePreviewKey = ""
	m.triagePreviewMsgs = nil
	m.triagePreviewChan = nil
	if len(m.triageItems) == 0 {
		m.composer.SetValue("")
		return nil
	}
	return m.selectTriageIndex(m.triageIdx)
}

func (m *Model) handleTriageLoaded(msg triageLoadedMsg) tea.Cmd {
	m.triageLoading = false
	if msg.err != nil {
		return m.setError("Triage load failed: " + msg.err.Error())
	}
	prevKey := ""
	if cur := m.selectedTriageItem(); cur != nil {
		prevKey = cur.Key()
	}
	m.triageItems = msg.items
	if len(m.triageItems) == 0 {
		m.triageIdx = 0
		m.triagePreviewKey = ""
		m.triagePreviewMsgs = nil
		m.triagePreviewChan = nil
		return nil
	}
	nextIdx := 0
	if prevKey != "" {
		for i, it := range m.triageItems {
			if it.Key() == prevKey {
				nextIdx = i
				break
			}
		}
	}
	return m.selectTriageIndex(nextIdx)
}

func (m *Model) handleTriagePreviewLoaded(msg triagePreviewLoadedMsg) tea.Cmd {
	if msg.err != nil || msg.key != m.triagePreviewKey {
		return nil
	}
	ch := msg.channel
	m.triagePreviewChan = &ch
	m.triagePreviewMsgs = msg.messages
	m.triagePreviewScroll = -1
	m.msgCacheRev++
	var cmds []tea.Cmd
	if avCmd := m.queueAvatarsCmd(ch.TeamID, msg.messages); avCmd != nil {
		cmds = append(cmds, avCmd)
	}
	if imgCmd := m.queueInlineImagesCmd(ch.TeamID, msg.messages); imgCmd != nil {
		cmds = append(cmds, imgCmd)
	}
	return tea.Batch(cmds...)
}

func (m *Model) handleTriageKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	key := msg.String()

	// Inline quick-reply mode inside Priority Triage.
	if m.triageReplyFocus {
		if m.acActive {
			switch key {
			case "esc":
				m.acDismissedAt = m.acStart
				m.acDismissedTrigger = m.acTrigger
				m.clearComposerAutocomplete()
				return m, nil
			case "tab", "enter":
				m.acceptComposerAutocomplete()
				return m, nil
			case "up", "ctrl+p":
				if m.acIdx > 0 {
					m.acIdx--
				} else {
					m.acIdx = len(m.acItems) - 1
				}
				return m, nil
			case "down", "ctrl+n":
				m.acIdx = (m.acIdx + 1) % len(m.acItems)
				return m, nil
			}
		}
		switch key {
		case "esc":
			m.triageReplyFocus = false
			m.composer.Blur()
			m.clearComposerAutocomplete()
			return m, nil
		case "enter":
			return m.submitTriageReply()
		case "alt+enter", "ctrl+j":
			m.composer.InsertString("\n")
			m.updateComposerAutocomplete()
			return m, nil
		default:
			var cmd tea.Cmd
			m.composer, cmd = m.composer.Update(msg)
			m.updateComposerAutocomplete()
			return m, cmd
		}
	}

	switch key {
	case "esc", "T", "q":
		m.exitTriageMode()
		return m, m.loadBootstrapCmd(m.activeTeam)
	case "Z":
		m.openZenModal()
		return m, nil
	case "?":
		m.modal = modalHelp
		return m, nil
	case "j", "down":
		if m.triageIdx+1 < len(m.triageItems) {
			return m, m.selectTriageIndex(m.triageIdx + 1)
		}
		return m, nil
	case "k", "up":
		if m.triageIdx > 0 {
			return m, m.selectTriageIndex(m.triageIdx - 1)
		}
		return m, nil
	case "g":
		return m, m.selectTriageIndex(0)
	case "G":
		if len(m.triageItems) > 0 {
			return m, m.selectTriageIndex(len(m.triageItems) - 1)
		}
		return m, nil
	case "r":
		if len(m.triageItems) == 0 {
			m.triageLoading = true
			return m, m.loadTriageCmd()
		}
		m.triageReplyFocus = true
		m.composer.Focus()
		m.composer.CursorEnd()
		return m, nil
	case "i", "a":
		if len(m.triageItems) == 0 {
			return m, nil
		}
		m.triageReplyFocus = true
		m.composer.Focus()
		m.composer.CursorEnd()
		return m, nil
	case "e", " ", "m":
		return m, m.triageMarkDoneCurrent()
	case "1":
		return m, m.triageQuickAckCurrent("thumbsup", "👍")
	case "2":
		return m, m.triageQuickAckCurrent("eyes", "👀")
	case "3":
		return m, m.triageQuickAckCurrent("white_check_mark", "✅")
	case "M":
		return m, m.triageMuteCurrent()
	case "E":
		return m, m.triageSweepLowPriority()
	case "A", "ctrl+a":
		return m, m.triageAgentHandoff()
	case "enter":
		return m, m.triageOpenInFullView()
	case "R":
		m.triageLoading = true
		return m, tea.Batch(m.setStatus("Refreshing priority triage…"), m.loadTriageCmd())
	}
	return m, nil
}

func (m *Model) triageMarkDoneCurrent() tea.Cmd {
	it := m.selectedTriageItem()
	if it == nil {
		return nil
	}
	target := *it
	idx := m.triageIdx
	m.triageCleared++
	advCmd := m.removeTriageItemAndAdvance(idx)
	cl := m.client
	markCmd := func() tea.Msg {
		if cl == nil {
			return nil
		}
		var err error
		if target.Kind == "thread" && target.ThreadTS != "" {
			err = cl.Call(m.ctx, "mark_thread_read", rpc.MarkThreadReadParams{
				TeamID:   target.TeamID,
				Channel:  target.ChannelID,
				ThreadTS: target.ThreadTS,
				TS:       target.LatestTS,
			}, nil)
		} else {
			err = cl.Call(m.ctx, "mark_read", rpc.MarkReadParams{
				TeamID:    target.TeamID,
				Channel:   target.ChannelID,
				TS:        target.LatestTS,
				Immediate: true,
			}, nil)
		}
		return actionResultMsg{status: "Cleared " + target.ChannelName, err: err, reInbox: true}
	}
	return tea.Batch(m.setStatus("✓ Cleared "+target.ChannelName), advCmd, markCmd)
}

func (m *Model) triageQuickAckCurrent(emojiName, glyph string) tea.Cmd {
	it := m.selectedTriageItem()
	if it == nil {
		return nil
	}
	target := *it
	msgTS := target.LatestMsgTS
	if msgTS == "" && len(m.triagePreviewMsgs) > 0 {
		msgTS = m.triagePreviewMsgs[len(m.triagePreviewMsgs)-1].TS
	}
	if msgTS == "" {
		msgTS = target.LatestTS
	}
	idx := m.triageIdx
	m.triageCleared++
	m.triageAcked++
	advCmd := m.removeTriageItemAndAdvance(idx)
	cl := m.client
	ackCmd := func() tea.Msg {
		if cl == nil {
			return nil
		}
		if msgTS != "" {
			_ = cl.Call(m.ctx, "react", rpc.ReactParams{
				TeamID:  target.TeamID,
				Channel: target.ChannelID,
				TS:      msgTS,
				Emoji:   emojiName,
			}, nil)
		}
		var err error
		if target.Kind == "thread" && target.ThreadTS != "" {
			err = cl.Call(m.ctx, "mark_thread_read", rpc.MarkThreadReadParams{
				TeamID:   target.TeamID,
				Channel:  target.ChannelID,
				ThreadTS: target.ThreadTS,
				TS:       target.LatestTS,
			}, nil)
		} else {
			err = cl.Call(m.ctx, "mark_read", rpc.MarkReadParams{
				TeamID:    target.TeamID,
				Channel:   target.ChannelID,
				TS:        target.LatestTS,
				Immediate: true,
			}, nil)
		}
		return actionResultMsg{status: glyph + " Acked & cleared " + target.ChannelName, err: err, reInbox: true}
	}
	return tea.Batch(m.setStatus(glyph+" Acked "+target.ChannelName), advCmd, ackCmd)
}

func (m *Model) submitTriageReply() (tea.Model, tea.Cmd) {
	it := m.selectedTriageItem()
	if it == nil {
		m.triageReplyFocus = false
		m.composer.Blur()
		return m, nil
	}
	rawVal := strings.TrimSpace(m.composer.Value())
	if rawVal == "" {
		m.triageReplyFocus = false
		m.composer.Blur()
		return m, nil
	}
	text := m.expandComposerWireTokens(rawVal)
	m.composerWireMap = make(map[string]string)
	m.clearComposerAutocomplete()
	m.composer.SetValue("")
	m.triageReplyFocus = false
	m.composer.Blur()

	target := *it
	idx := m.triageIdx
	m.triageCleared++
	m.triageReplied++
	advCmd := m.removeTriageItemAndAdvance(idx)
	cl := m.client
	sendCmd := func() tea.Msg {
		if cl == nil {
			return nil
		}
		err := cl.Call(m.ctx, "send", rpc.SendParams{
			TeamID:   target.TeamID,
			Channel:  target.ChannelID,
			Text:     text,
			ThreadTS: target.ThreadTS,
		}, nil)
		if err == nil && target.Kind == "thread" && target.ThreadTS != "" {
			_ = cl.Call(m.ctx, "mark_thread_read", rpc.MarkThreadReadParams{
				TeamID:   target.TeamID,
				Channel:  target.ChannelID,
				ThreadTS: target.ThreadTS,
				TS:       target.LatestTS,
			}, nil)
		}
		return actionResultMsg{status: "Sent & cleared " + target.ChannelName, err: err, reInbox: true, restoreText: rawVal}
	}
	return m, tea.Batch(m.setStatus("Sending to "+target.ChannelName+"…"), advCmd, sendCmd)
}

func (m *Model) triageMuteCurrent() tea.Cmd {
	it := m.selectedTriageItem()
	if it == nil {
		return nil
	}
	target := *it
	idx := m.triageIdx
	m.triageCleared++
	advCmd := m.removeTriageItemAndAdvance(idx)
	cl := m.client
	muteCmd := func() tea.Msg {
		if cl == nil {
			return nil
		}
		err := cl.Call(m.ctx, "mute", rpc.MuteParams{
			TeamID:  target.TeamID,
			Channel: target.ChannelID,
			Muted:   true,
		}, nil)
		return actionResultMsg{status: "Muted " + target.ChannelName, err: err, reInbox: true}
	}
	return tea.Batch(m.setStatus("🔇 Muted "+target.ChannelName), advCmd, muteCmd)
}

func (m *Model) triageSweepLowPriority() tea.Cmd {
	var toSweep []store.TriageItem
	var keep []store.TriageItem
	for _, it := range m.triageItems {
		if it.Tier == "P3" || it.IsBot {
			toSweep = append(toSweep, it)
		} else {
			keep = append(keep, it)
		}
	}
	if len(toSweep) == 0 {
		return m.setStatus("No P3 / Bot items to sweep")
	}
	m.triageItems = keep
	m.triageSwept += len(toSweep)
	m.triageCleared += len(toSweep)
	if m.triageIdx >= len(m.triageItems) {
		m.triageIdx = maxInt(0, len(m.triageItems)-1)
	}
	m.triagePreviewKey = ""
	m.triagePreviewMsgs = nil
	m.triagePreviewChan = nil
	var nextCmd tea.Cmd
	if len(m.triageItems) > 0 {
		nextCmd = m.selectTriageIndex(m.triageIdx)
	}
	cl := m.client
	sweepCmd := func() tea.Msg {
		if cl == nil {
			return nil
		}
		for _, it := range toSweep {
			if it.Kind == "thread" && it.ThreadTS != "" {
				_ = cl.Call(m.ctx, "mark_thread_read", rpc.MarkThreadReadParams{
					TeamID:   it.TeamID,
					Channel:  it.ChannelID,
					ThreadTS: it.ThreadTS,
					TS:       it.LatestTS,
				}, nil)
			} else {
				_ = cl.Call(m.ctx, "mark_read", rpc.MarkReadParams{
					TeamID:    it.TeamID,
					Channel:   it.ChannelID,
					TS:        it.LatestTS,
					Immediate: true,
				}, nil)
			}
		}
		return actionResultMsg{status: fmt.Sprintf("🧹 Swept %d low-priority / bot item(s)", len(toSweep)), reInbox: true}
	}
	return tea.Batch(m.setStatus(fmt.Sprintf("🧹 Swept %d low-priority / bot item(s)", len(toSweep))), nextCmd, sweepCmd)
}

func (m *Model) triageAgentHandoff() tea.Cmd {
	it := m.selectedTriageItem()
	if it == nil {
		return nil
	}
	// Temporarily align activeChan/thread state with the triage item so Agent Handoff picks up full context.
	if ch, ok := m.channelByID[it.ChannelID]; ok {
		c := ch
		m.activeChan = &c
	} else if m.triagePreviewChan != nil {
		c := *m.triagePreviewChan
		m.activeChan = &c
	}
	if it.Kind == "thread" && it.ThreadTS != "" {
		m.threadOpen = true
		m.threadTS = it.ThreadTS
		m.threadMsgs = m.triagePreviewMsgs
	} else {
		m.threadOpen = false
		m.threadTS = ""
		m.messages = m.triagePreviewMsgs
		if len(m.messages) > 0 {
			m.msgIdx = len(m.messages) - 1
		}
	}
	return m.launchAgentHandoffCmd()
}

func (m *Model) triageOpenInFullView() tea.Cmd {
	it := m.selectedTriageItem()
	if it == nil {
		m.exitTriageMode()
		return nil
	}
	target := *it
	m.exitTriageMode()
	hit := store.Message{
		TeamID:    target.TeamID,
		ChannelID: target.ChannelID,
		TS:        target.LatestMsgTS,
		ThreadTS:  target.ThreadTS,
	}
	if hit.TS == "" {
		hit.TS = target.LatestTS
	}
	if hit.TS != "" {
		return m.jumpToSearchHit(hit)
	}
	return m.loadMessagesCmd(target.TeamID, target.ChannelID, true)
}

// --- Rendering Priority Triage ---

func (m *Model) renderTriageView(w, bodyH int) string {
	leftW := (w * 42) / 100
	if leftW < 34 {
		leftW = 34
	}
	if leftW > 52 {
		leftW = 52
	}
	rightW := w - leftW
	if rightW < 30 {
		rightW = 30
	}

	leftPane := m.renderTriageQueuePane(0, leftW, bodyH)
	rightPane := m.renderTriagePreviewPane(leftW, rightW, bodyH)
	return lipgloss.JoinHorizontal(lipgloss.Top, leftPane, rightPane)
}

func (m *Model) renderTriageQueuePane(originX, w, h int) string {
	innerW := w - 4
	if innerW < 16 {
		innerW = 16
	}
	totalRemaining := len(m.triageItems)
	progress := fmt.Sprintf("%d left", totalRemaining)
	if m.triageCleared > 0 {
		progress = fmt.Sprintf("%d cleared · %d left", m.triageCleared, totalRemaining)
	}
	header := m.styles.header.Render("⚡ Priority Triage") + "  " + m.styles.subtle.Render(progress)
	if m.zenActive {
		header += "  " + m.styles.badgeDraft.Render(m.zenPillLabel())
	}
	header = ansi.Truncate(header, innerW, "…") + "\n" + m.styles.divider.Render(strings.Repeat("─", innerW))

	listH := h - 4
	if listH < 4 {
		listH = 4
	}

	m.triageHitY = make(map[int]int)
	var lines []string

	if m.triageLoading && len(m.triageItems) == 0 {
		lines = append(lines, "", m.styles.subtle.Render("  Ranking missed messages…"))
	} else if len(m.triageItems) == 0 {
		lines = append(lines,
			"",
			m.styles.header.Render("  ✨ All caught up!"),
			"",
			m.styles.subtle.Render(fmt.Sprintf("  Cleared: %d   Replied: %d", m.triageCleared, m.triageReplied)),
			m.styles.subtle.Render(fmt.Sprintf("  Acked:   %d   Swept:   %d", m.triageAcked, m.triageSwept)),
			"",
			m.styles.subtle.Render("  Press Esc to return to Slack or R to refresh."),
		)
	} else {
		// Build display lines grouped by priority tier.
		type rowEntry struct {
			itemIdx int // -1 for section header
			text    string
		}
		var rows []rowEntry
		lastTier := ""
		selectedRow := 0
		for i, it := range m.triageItems {
			if it.Tier != lastTier {
				if lastTier != "" {
					rows = append(rows, rowEntry{itemIdx: -1, text: ""})
				}
				rows = append(rows, rowEntry{itemIdx: -1, text: m.renderTriageTierHeader(it.Tier, it.TierLabel)})
				lastTier = it.Tier
			}
			if i == m.triageIdx {
				selectedRow = len(rows)
			}
			line1, line2 := m.renderTriageRow(it, i == m.triageIdx, innerW)
			rows = append(rows, rowEntry{itemIdx: i, text: line1})
			rows = append(rows, rowEntry{itemIdx: i, text: line2})
		}

		// Keep selected card comfortably visible.
		if selectedRow < m.triageScroll {
			m.triageScroll = selectedRow
		}
		if selectedRow+2 > m.triageScroll+listH {
			m.triageScroll = selectedRow + 2 - listH
		}
		maxScroll := len(rows) - listH
		if maxScroll < 0 {
			maxScroll = 0
		}
		if m.triageScroll > maxScroll {
			m.triageScroll = maxScroll
		}
		if m.triageScroll < 0 {
			m.triageScroll = 0
		}

		end := m.triageScroll + listH
		if end > len(rows) {
			end = len(rows)
		}
		baseY := 3 // pane top border + 2 header lines
		for screenRow, r := range rows[m.triageScroll:end] {
			lines = append(lines, r.text)
			if r.itemIdx >= 0 {
				m.triageHitY[baseY+screenRow] = r.itemIdx
			}
		}
	}

	for len(lines) < listH {
		lines = append(lines, "")
	}
	body := header + "\n" + strings.Join(lines[:listH], "\n")
	style := m.styles.pane
	if !m.triageReplyFocus {
		style = m.styles.paneFocused
	}
	return style.Width(w).Height(h).MaxWidth(w).MaxHeight(h).Render(body)
}

func (m *Model) renderTriageTierHeader(tier, label string) string {
	tier = sanitizeTerminalText(tier)
	label = sanitizeTerminalText(label)
	switch tier {
	case "P0":
		return m.styles.badgeMention.Render("🔴 " + tier + " " + label)
	case "P1":
		return m.styles.badgeUnread.Render("🟠 " + tier + " " + label)
	case "P2":
		return m.styles.header.Render("🟡 " + tier + " " + label)
	default:
		return m.styles.subtle.Render("⚪ " + tier + " " + label)
	}
}

func (m *Model) renderTriageRow(it store.TriageItem, selected bool, width int) (string, string) {
	prefix := "  "
	if selected {
		prefix = "▸ "
	}
	badge := ""
	if it.DraftText != "" {
		badge = " ✎"
	} else if it.MentionCount > 0 {
		badge = fmt.Sprintf(" @%d", it.MentionCount)
	} else if it.UnreadCount > 0 {
		badge = fmt.Sprintf(" (%d)", it.UnreadCount)
	}
	age := formatAgeShort(it.LatestTS)
	reasons := sanitizeTerminalText(strings.Join(it.Reasons, " · "))

	left := prefix + sanitizeTerminalText(it.ChannelName) + badge
	right := ""
	if reasons != "" {
		right = reasons
	}
	if age != "" {
		if right != "" {
			right += " · " + age
		} else {
			right = age
		}
	}
	availLeft := width - lipgloss.Width(right) - 2
	if availLeft < 10 {
		availLeft = 10
	}
	left = ansi.Truncate(left, availLeft, "…")
	gap := width - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < 1 {
		gap = 1
	}

	var l1 string
	if selected {
		raw := left + strings.Repeat(" ", gap) + right
		l1 = m.styles.itemActive.Width(width).Render(ansi.Truncate(raw, width, "…"))
	} else {
		l1 = m.styles.itemUnread.Render(left) + strings.Repeat(" ", gap) + m.styles.subtle.Render(right)
		l1 = ansi.Truncate(l1, width, "…")
	}

	preview := sanitizeTerminalText(it.Preview)
	author := sanitizeTerminalText(it.Author)
	if it.DraftText != "" {
		preview = "🤖 Draft: " + singleLinePreviewStr(sanitizeTerminalText(it.DraftText), width-12)
	} else if author != "" && it.Kind != "dm" && !strings.HasPrefix(preview, author+":") {
		preview = author + ": " + preview
	}
	l2 := "  " + ansi.Truncate(preview, maxInt(8, width-2), "…")
	if selected {
		l2 = m.styles.subtle.Render(l2)
	} else {
		l2 = m.styles.subtle.Render(l2)
	}
	return l1, l2
}

func (m *Model) renderTriagePreviewPane(originX, w, h int) string {
	innerW := w - 4
	if innerW < 20 {
		innerW = 20
	}
	it := m.selectedTriageItem()
	if it == nil {
		msg := lipgloss.JoinVertical(lipgloss.Left,
			m.styles.header.Render("✨ Priority Triage Complete"),
			"",
			m.styles.subtle.Render("Zero missed messages remaining."),
			"",
			m.styles.subtle.Render("• Press Esc to return to Slack"),
			m.styles.subtle.Render("• Press Z to start a Zen focus session"),
		)
		return m.styles.pane.Width(w).Height(h).MaxWidth(w).MaxHeight(h).Render(msg)
	}

	tierBadge := m.renderTriageTierHeader(it.Tier, it.TierLabel)
	reasons := m.styles.subtle.Render(sanitizeTerminalText(strings.Join(it.Reasons, " · ")))
	title := ansi.Truncate(m.styles.header.Render(sanitizeTerminalText(it.ChannelName))+"  "+tierBadge+"  "+reasons, innerW, "…")
	header := title + "\n" + m.styles.divider.Render(strings.Repeat("─", innerW))

	compView := m.renderTriageComposer(innerW, *it)
	headerH := lipgloss.Height(header)
	compH := lipgloss.Height(compView)
	listH := (h - 2) - headerH - compH
	if listH < 4 {
		listH = 4
	}

	lastRead := ""
	if m.triagePreviewChan != nil {
		lastRead = m.triagePreviewChan.LastRead
	}
	baseY := 1 + headerH
	selIdx := len(m.triagePreviewMsgs) - 1
	if selIdx < 0 {
		selIdx = 0
	}
	msgView := m.renderMessageList(
		m.triagePreviewMsgs,
		selIdx,
		false,
		lastRead,
		originX,
		w,
		innerW,
		listH,
		baseY,
		nil,
		nil,
		&m.triagePreviewScroll,
		false,
		&m.triagePreviewMax,
		&m.triagePreviewCache,
	)

	body := lipgloss.JoinVertical(lipgloss.Left, header, msgView, compView)
	style := m.styles.pane
	if m.triageReplyFocus {
		style = m.styles.paneFocused
	}
	return style.Width(w).Height(h).MaxWidth(w).MaxHeight(h).Render(body)
}

func (m *Model) renderTriageComposer(width int, it store.TriageItem) string {
	var parts []string
	if m.triageReplyFocus && m.acActive && len(m.acItems) > 0 {
		parts = append(parts, m.renderAutocompletePopup(width))
	}
	if it.DraftText != "" {
		parts = append(parts, m.styles.badgeDraft.Render("🤖 Agent draft loaded")+" "+m.styles.subtle.Render("(r to edit · Enter sends & advances)"))
	}
	boxW := width - 2
	if boxW < 12 {
		boxW = 12
	}
	m.composer.SetWidth(boxW)
	m.composer.SetHeight(2)
	if m.triageReplyFocus {
		m.composer.Placeholder = "Quick reply to " + sanitizeTerminalText(it.ChannelName) + "… (Enter sends & advances · Esc cancels)"
	} else {
		m.composer.Placeholder = "Press r to quick-reply · e/Space done · 1👍 2👀 3✅ ack · A agent · E sweep bots"
	}
	boxStyle := m.styles.composerBox
	if m.triageReplyFocus {
		boxStyle = m.styles.composerBox.BorderForeground(lipgloss.Color("#22C55E"))
	}
	parts = append(parts, boxStyle.Width(width).Render(m.composer.View()))
	return strings.Join(parts, "\n")
}

func (m *Model) triageFooterText() string {
	if m.errLine != "" {
		return m.styles.errorText.Render("ERR: " + sanitizeTerminalText(m.errLine))
	}
	if m.statusLine != "" {
		return sanitizeTerminalText(m.statusLine)
	}
	k := m.styles.statusKey.Render
	return fmt.Sprintf("%s done · %s reply · %s👍 %s👀 %s✅ ack · %s agent · %s mute · %s sweep bots · %s open · %s zen · %s exit",
		k("e/Space"), k("r"), k("1"), k("2"), k("3"), k("A"), k("M"), k("E"), k("Enter"), k("Z"), k("Esc"))
}

// --- Zen / Focus Mode Modal ---

type zenOption struct {
	key        string
	label      string
	hint       string
	params     rpc.ZenSetParams
	openTriage bool
}

func (m *Model) openZenModal() {
	m.modal = modalZen
	m.zenIdx = 0
}

func (m *Model) zenOptions() []zenOption {
	now := time.Now()
	tomorrow9 := time.Date(now.Year(), now.Month(), now.Day()+1, 9, 0, 0, 0, now.Location()).Unix()

	if m.zenActive {
		missedLabel := "Exit Zen & review missed messages in Priority Triage"
		if len(m.inbox) > 0 {
			missedLabel = fmt.Sprintf("Exit Zen & open Priority Triage (%d unread)", len(m.inbox))
		}
		return []zenOption{
			{key: "1", label: "End Zen & Open Priority Triage", hint: missedLabel, params: rpc.ZenSetParams{Off: true}, openTriage: true},
			{key: "2", label: "End Zen (resume notifications)", hint: "Return to normal Slack alerts & Rex pills", params: rpc.ZenSetParams{Off: true}},
			{key: "3", label: "Extend +30 minutes", hint: "Stay heads-down for 30 more minutes", params: rpc.ZenSetParams{DurationS: 30 * 60}},
			{key: "4", label: "Extend +1 hour", hint: "Stay heads-down for 1 more hour", params: rpc.ZenSetParams{DurationS: 60 * 60}},
			{key: "5", label: "Switch to indefinite Zen", hint: "Pause notifications until you manually turn it off", params: rpc.ZenSetParams{Indefinite: true}},
		}
	}
	return []zenOption{
		{key: "1", label: "30 minutes", hint: "Pause desktop alerts & Rex pills for 30m", params: rpc.ZenSetParams{DurationS: 30 * 60}},
		{key: "2", label: "1 hour", hint: "Deep-work block — notifies with Triage summary when done", params: rpc.ZenSetParams{DurationS: 60 * 60}},
		{key: "3", label: "2 hours", hint: "Extended focus session", params: rpc.ZenSetParams{DurationS: 2 * 60 * 60}},
		{key: "4", label: "Until tomorrow 9:00 AM", hint: "Done with Slack for the day", params: rpc.ZenSetParams{Until: tomorrow9}},
		{key: "5", label: "Indefinite (until I exit)", hint: "Pause all alerts until you press Z again", params: rpc.ZenSetParams{Indefinite: true}},
	}
}

func (m *Model) activateZenOption(idx int) tea.Cmd {
	opts := m.zenOptions()
	if idx < 0 || idx >= len(opts) {
		return nil
	}
	opt := opts[idx]
	m.modal = modalNone
	cl := m.client
	if cl == nil {
		return nil
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(m.ctx, 5*time.Second)
		defer cancel()
		var res rpc.ZenResult
		err := cl.Call(ctx, "zen_set", opt.params, &res)
		return zenSetResultMsg{res: res, openTriage: opt.openTriage, err: err}
	}
}

func (m *Model) handleZenSetResult(msg zenSetResultMsg) tea.Cmd {
	if msg.err != nil {
		return m.setError("Zen mode failed: " + msg.err.Error())
	}
	m.zenActive = msg.res.Active
	m.zenUntil = msg.res.Until
	m.cfg.ZenUntil = msg.res.Until
	m.syncOSCStatus()

	var cmds []tea.Cmd
	if escCmd := m.flushESCCmd(); escCmd != nil {
		cmds = append(cmds, escCmd)
	}
	if !msg.res.Active {
		if msg.openTriage {
			cmds = append(cmds, m.setStatus("Zen ended — opening Priority Triage"), m.enterTriageMode())
			return tea.Batch(cmds...)
		}
		cmds = append(cmds, m.setStatus(fmt.Sprintf("Zen ended (%d missed · %d urgent — press T for Triage)", msg.res.Missed, msg.res.Urgent)), m.loadBootstrapCmd(m.activeTeam))
		return tea.Batch(cmds...)
	}
	if msg.res.Until > 0 {
		cmds = append(cmds, m.setStatus("🧘 Zen mode active until "+time.Unix(msg.res.Until, 0).Format("15:04")+" (notifications paused)"))
	} else {
		cmds = append(cmds, m.setStatus("🧘 Zen mode active (notifications & Rex pills paused)"))
	}
	return tea.Batch(cmds...)
}

func (m *Model) zenPillLabel() string {
	if !m.zenActive {
		return ""
	}
	if m.zenUntil <= 0 {
		return "🧘 ZEN"
	}
	rem := time.Until(time.Unix(m.zenUntil, 0)).Round(time.Minute)
	if rem < time.Minute {
		rem = time.Minute
	}
	if rem >= time.Hour {
		h := int(rem / time.Hour)
		mins := int((rem % time.Hour) / time.Minute)
		if mins > 0 {
			return fmt.Sprintf("🧘 ZEN %dh%dm", h, mins)
		}
		return fmt.Sprintf("🧘 ZEN %dh", h)
	}
	return fmt.Sprintf("🧘 ZEN %dm", int(rem/time.Minute))
}

func (m *Model) renderZenModal() (string, []clickRect) {
	var lines []string
	var hits []clickRect
	title := "🧘 Zen / Focus Mode"
	sub := "Silences desktop alerts & Rex unread pills while keeping Slack synced."
	if m.zenActive {
		title = "🧘 Zen Mode Active"
		if m.zenUntil > 0 {
			sub = fmt.Sprintf("Notifications paused until %s (%s remaining).", time.Unix(m.zenUntil, 0).Format("15:04"), strings.TrimPrefix(m.zenPillLabel(), "🧘 ZEN "))
		} else {
			sub = "Notifications & Rex pills paused indefinitely."
		}
	}
	lines = append(lines, m.styles.header.Render(title), m.styles.subtle.Render(sub), "")

	opts := m.zenOptions()
	for i, opt := range opts {
		prefix := "  "
		row := fmt.Sprintf("%s[%s] %-32s %s", prefix, opt.key, opt.label, m.styles.subtle.Render(opt.hint))
		if i == m.zenIdx {
			row = m.styles.itemActive.Render(fmt.Sprintf("▸ [%s] %-32s %s", opt.key, opt.label, opt.hint))
		}
		y := len(lines)
		lines = append(lines, row)
		hits = append(hits, clickRect{x1: 0, y1: y, x2: 78, y2: y + 1, idx: i})
	}
	lines = append(lines, "", m.styles.subtle.Render("1-5 or Enter to select · Esc to cancel"))
	return strings.Join(lines, "\n"), hits
}

func formatAgeShort(ts string) string {
	dot := strings.IndexByte(ts, '.')
	secStr := ts
	if dot >= 0 {
		secStr = ts[:dot]
	}
	var sec int64
	if _, err := fmt.Sscanf(secStr, "%d", &sec); err != nil || sec <= 0 {
		return ""
	}
	d := time.Since(time.Unix(sec, 0))
	if d < time.Minute {
		return "now"
	}
	if d < time.Hour {
		return fmt.Sprintf("%dm", int(d/time.Minute))
	}
	if d < 24*time.Hour {
		return fmt.Sprintf("%dh", int(d/time.Hour))
	}
	return fmt.Sprintf("%dd", int(d/(24*time.Hour)))
}

func singleLinePreviewStr(s string, maxRunes int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) > maxRunes && maxRunes > 1 {
		return string(r[:maxRunes-1]) + "…"
	}
	return s
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
