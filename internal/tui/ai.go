package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/kvkenyon/slack-rex/internal/ai"
	"github.com/kvkenyon/slack-rex/internal/rpc"
	"github.com/kvkenyon/slack-rex/internal/store"
)

type aiResultMsg struct {
	seq      uint64
	action   string // "summarize" | "draft" | "catchup"
	provider string
	text     string
	err      error
}

type aiMenuItem struct {
	key   string
	id    string
	label string
	desc  string
}

func (m *Model) aiMenuItems() []aiMenuItem {
	scope := "active channel"
	if m.activeChan != nil {
		scope = m.activeChan.DisplayName
		if m.threadOpen {
			scope = "thread in " + m.activeChan.DisplayName
		}
	}
	return []aiMenuItem{
		{key: "s", id: "summarize", label: "Summarize " + scope, desc: "TL;DR, decisions & action items"},
		{key: "d", id: "draft", label: "Draft reply in " + scope, desc: "Generates a reply directly into your composer"},
		{key: "c", id: "catchup", label: "Catch me up (Unread Briefing)", desc: "Executive briefing across all unread mentions, DMs & threads"},
	}
}

func (m *Model) aiProviderDisplayName() string {
	switch strings.ToLower(m.cfg.AIProvider) {
	case "claude-cli", "claude":
		return "Claude Code CLI"
	case "ollama":
		return "Ollama (local)"
	case "anthropic":
		return "Anthropic API"
	case "openai":
		return "OpenAI API"
	case "gemini":
		return "Gemini API"
	case "off":
		return "Off"
	default:
		return "Auto"
	}
}

func (m *Model) cycleAIProviderCmd() tea.Cmd {
	order := []string{"auto", "claude-cli", "ollama", "anthropic", "openai", "gemini", "off"}
	cur := strings.ToLower(strings.TrimSpace(m.cfg.AIProvider))
	if cur == "" {
		cur = "auto"
	}
	next := order[0]
	for i, v := range order {
		if v == cur {
			next = order[(i+1)%len(order)]
			break
		}
	}
	cfg := m.cfg
	cfg.AIProvider = next
	m.cfg = cfg
	m.aiProviderLabel = ""
	status := "AI Copilot provider: " + m.aiProviderDisplayName()
	if m.client == nil {
		return m.setStatus(status)
	}
	return m.saveSettingsCmd(cfg, status)
}

func (m *Model) openAIModal() {
	m.openModal(modalAI, "Optional guidance for draft reply (e.g. 'say I will review after standup')…")
	m.aiIdx = 0
	m.aiLoading = false
	m.aiResult = ""
	m.aiAction = ""
	m.aiProviderLabel = ""
	m.aiScroll = 0
	m.aiInputFocused = false
	m.modalInput.Blur()
}

func (m *Model) selfDisplayName() string {
	if m.activeChan != nil {
		if sid := m.selfUserIDForTeam(m.activeChan.TeamID); sid != "" {
			if u, ok := m.userByID[sid]; ok {
				return u.BestName()
			}
		}
	}
	for _, ws := range m.workspaces {
		if ws.UserID != "" {
			if u, ok := m.userByID[ws.UserID]; ok {
				return u.BestName()
			}
		}
	}
	return ""
}

func (m *Model) runAIActionCmd(action string) tea.Cmd {
	m.aiSeq++
	seq := m.aiSeq
	m.aiLoading = true
	m.aiAction = action
	m.aiResult = ""
	m.aiScroll = 0
	m.aiInputFocused = false
	m.modalInput.Blur()

	cfg := ai.Config{
		Provider: m.cfg.AIProvider,
		Model:    m.cfg.AIModel,
	}
	guidance := strings.TrimSpace(m.modalInput.Value())
	selfName := m.selfDisplayName()

	var activeChanName string
	var isThread bool
	var msgs []store.Message
	if m.activeChan != nil {
		activeChanName = m.activeChan.DisplayName
	}
	if m.threadOpen && len(m.threadMsgs) > 0 {
		isThread = true
		msgs = append([]store.Message(nil), m.threadMsgs...)
	} else {
		msgs = append([]store.Message(nil), m.messages...)
	}
	team := m.activeTeam
	cl := m.client

	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(m.ctx, 60*time.Second)
		defer cancel()

		p, reason := ai.Resolve(ctx, cfg)
		if p == nil {
			return aiResultMsg{seq: seq, action: action, err: fmt.Errorf("%s", reason)}
		}
		provLabel := p.Name() + " · " + p.Model()

		var sys, user string
		switch action {
		case "summarize":
			if len(msgs) == 0 {
				return aiResultMsg{seq: seq, action: action, provider: provLabel, err: fmt.Errorf("no messages loaded in the current conversation")}
			}
			sys, user = ai.BuildSummarizePrompt(activeChanName, isThread, msgs, selfName)

		case "draft":
			if len(msgs) == 0 {
				return aiResultMsg{seq: seq, action: action, provider: provLabel, err: fmt.Errorf("no messages loaded to reply to")}
			}
			sys, user = ai.BuildDraftReplyPrompt(activeChanName, isThread, msgs, selfName, guidance)

		case "catchup":
			if cl == nil {
				return aiResultMsg{seq: seq, action: action, provider: provLabel, err: fmt.Errorf("daemon not connected")}
			}
			var items []store.InboxItem
			if err := cl.Call(ctx, "inbox", rpc.InboxParams{TeamID: team}, &items); err != nil {
				return aiResultMsg{seq: seq, action: action, provider: provLabel, err: err}
			}
			if len(items) == 0 {
				return aiResultMsg{seq: seq, action: action, provider: provLabel, text: "✨ Inbox zero — no unread mentions, DMs, or threads to catch up on!"}
			}
			entries := make([]ai.DigestEntry, 0, len(items))
			for _, it := range items {
				var imsgs []store.Message
				if it.Kind == "thread" && it.ThreadTS != "" {
					_ = cl.Call(ctx, "thread", rpc.ThreadParams{TeamID: it.TeamID, Channel: it.ChannelID, ThreadTS: it.ThreadTS}, &imsgs)
				} else {
					var mr rpc.MessagesResult
					if err := cl.Call(ctx, "messages", rpc.MessagesParams{TeamID: it.TeamID, Channel: it.ChannelID, Limit: 8}, &mr); err == nil {
						imsgs = mr.Messages
					}
				}
				entries = append(entries, ai.DigestEntry{Inbox: it, Messages: imsgs})
			}
			sys, user = ai.BuildCatchupPrompt(entries, selfName)

		default:
			return aiResultMsg{seq: seq, action: action, err: fmt.Errorf("unknown AI action %q", action)}
		}

		out, err := p.Complete(ctx, sys, user)
		return aiResultMsg{seq: seq, action: action, provider: provLabel, text: out, err: err}
	}
}

func (m *Model) handleAIKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	key := msg.String()

	// If currently showing an AI result:
	if m.aiResult != "" && !m.aiLoading {
		switch key {
		case "j", "down", "ctrl+n":
			m.aiScroll++
			return m, nil
		case "k", "up", "ctrl+p":
			if m.aiScroll > 0 {
				m.aiScroll--
			}
			return m, nil
		case "enter", "i":
			// Drop text straight into the composer so the user can edit & send!
			m.composer.SetValue(m.aiResult)
			m.composer.CursorEnd()
			m.modal = modalNone
			m.setFocus(focusComposer)
			return m, m.setStatus("Inserted AI draft into composer — review & press Enter to send")
		case "y":
			return m, m.yankTextCmd(m.aiResult, "AI output")
		case "b", "backspace":
			m.aiResult = ""
			m.aiScroll = 0
			return m, nil
		case "q":
			m.modal = modalNone
			return m, nil
		}
		return m, nil
	}

	if m.aiLoading {
		return m, nil
	}

	// If typing optional guidance for Draft Reply:
	if m.aiInputFocused {
		switch key {
		case "enter":
			return m, m.runAIActionCmd("draft")
		case "tab", "down":
			m.aiInputFocused = false
			m.modalInput.Blur()
			return m, nil
		}
		var cmd tea.Cmd
		m.modalInput, cmd = m.modalInput.Update(msg)
		return m, cmd
	}

	items := m.aiMenuItems()
	switch key {
	case "q", "ctrl+a":
		m.modal = modalNone
		return m, nil
	case "j", "down", "ctrl+n":
		if m.aiIdx < len(items)-1 {
			m.aiIdx++
		}
		return m, nil
	case "k", "up", "ctrl+p":
		if m.aiIdx > 0 {
			m.aiIdx--
		}
		return m, nil
	case "g", "i", "/":
		m.aiInputFocused = true
		m.modalInput.Focus()
		return m, nil
	case "p":
		return m, m.cycleAIProviderCmd()
	case "s":
		return m, m.runAIActionCmd("summarize")
	case "d":
		return m, m.runAIActionCmd("draft")
	case "c":
		return m, m.runAIActionCmd("catchup")
	case "enter", " ", "space":
		if m.aiIdx >= 0 && m.aiIdx < len(items) {
			return m, m.runAIActionCmd(items[m.aiIdx].id)
		}
	}
	return m, nil
}

func (m *Model) handleAIClick(idx int) (tea.Model, tea.Cmd) {
	if m.aiResult != "" && !m.aiLoading {
		switch idx {
		case -1: // Insert into composer
			m.composer.SetValue(m.aiResult)
			m.composer.CursorEnd()
			m.modal = modalNone
			m.setFocus(focusComposer)
			return m, m.setStatus("Inserted AI draft into composer — review & press Enter to send")
		case -2: // Copy
			return m, m.yankTextCmd(m.aiResult, "AI output")
		case -3: // Back
			m.aiResult = ""
			m.aiScroll = 0
			return m, nil
		}
		return m, nil
	}
	if idx == -11 {
		return m, m.cycleAIProviderCmd()
	}
	if idx == -10 {
		m.aiInputFocused = true
		m.modalInput.Focus()
		return m, nil
	}
	items := m.aiMenuItems()
	if idx >= 0 && idx < len(items) {
		m.aiIdx = idx
		return m, m.runAIActionCmd(items[idx].id)
	}
	return m, nil
}

func (m *Model) renderAIModal() (string, []clickRect) {
	w := m.width - 16
	if w > 92 {
		w = 92
	}
	if w < 52 {
		w = max(36, m.width-6)
	}
	maxBodyH := m.height - 14
	if maxBodyH > 22 {
		maxBodyH = 22
	}
	if maxBodyH < 8 {
		maxBodyH = 8
	}

	var rows []string
	var relHits []clickRect

	header := m.styles.header.Render("✦ AI Copilot")
	provBadge := m.styles.statusKey.Render("[p: " + m.aiProviderDisplayName() + "]")
	if m.aiProviderLabel != "" {
		provBadge = m.styles.statusKey.Render("[" + m.aiProviderLabel + "]")
	}
	hGap := w - lipgloss.Width(header) - lipgloss.Width(provBadge)
	if hGap < 2 {
		hGap = 2
	}
	relHits = append(relHits, clickRect{x1: lipgloss.Width(header) + hGap, y1: 0, x2: w, y2: 1, idx: -11})
	rows = append(rows, ansi.Truncate(header+strings.Repeat(" ", hGap)+provBadge, w, "…"))

	if m.aiLoading {
		actionTitle := "Working"
		switch m.aiAction {
		case "summarize":
			actionTitle = "Summarizing conversation"
		case "draft":
			actionTitle = "Drafting reply"
		case "catchup":
			actionTitle = "Building unread catch-up briefing"
		}
		rows = append(rows,
			m.styles.divider.Render(strings.Repeat("─", w)),
			"",
			m.styles.itemActive.Render("  ✦ "+actionTitle+"…"),
			"",
			m.styles.subtle.Render("  Press Esc to cancel"),
		)
		return strings.Join(rows, "\n"), relHits
	}

	if m.aiResult != "" {
		subTitle := "Summary"
		if m.aiAction == "draft" {
			subTitle = "Draft Reply (review before sending)"
		} else if m.aiAction == "catchup" {
			subTitle = "Unread Catch-Up Briefing"
		}
		rows = append(rows,
			m.styles.subtle.Render(subTitle),
			m.styles.divider.Render(strings.Repeat("─", w)),
		)
		wrapped := wrapPlainText(m.aiResult, max(20, w-2))
		maxScroll := len(wrapped) - maxBodyH
		if maxScroll < 0 {
			maxScroll = 0
		}
		if m.aiScroll > maxScroll {
			m.aiScroll = maxScroll
		}
		if m.aiScroll < 0 {
			m.aiScroll = 0
		}
		end := m.aiScroll + maxBodyH
		if end > len(wrapped) {
			end = len(wrapped)
		}
		for _, l := range wrapped[m.aiScroll:end] {
			rows = append(rows, m.styles.itemNormal.Render(" "+l))
		}
		rows = append(rows, m.styles.divider.Render(strings.Repeat("─", w)))
		btnY := len(rows)
		insBtn := m.styles.tabActive.Render(" Insert into Composer (Enter) ")
		copyBtn := m.styles.tabInactive.Render(" Copy (y) ")
		backBtn := m.styles.tabInactive.Render(" Back (b) ")
		iw, cw, bw := lipgloss.Width(insBtn), lipgloss.Width(copyBtn), lipgloss.Width(backBtn)
		relHits = append(relHits,
			clickRect{x1: 0, y1: btnY, x2: iw, y2: btnY + 1, idx: -1},
			clickRect{x1: iw + 1, y1: btnY, x2: iw + 1 + cw, y2: btnY + 1, idx: -2},
			clickRect{x1: iw + cw + 2, y1: btnY, x2: iw + cw + 2 + bw, y2: btnY + 1, idx: -3},
		)
		rows = append(rows, ansi.Truncate(insBtn+" "+copyBtn+" "+backBtn, w, ""))
		return strings.Join(rows, "\n"), relHits
	}

	// Menu view
	rows = append(rows,
		m.styles.subtle.Render("j/k nav · s summarize · d draft · c catch-up · p provider · g guidance · Esc close"),
		m.styles.divider.Render(strings.Repeat("─", w)),
	)

	items := m.aiMenuItems()
	for i, it := range items {
		lineY := len(rows)
		tag := fmt.Sprintf("[%s] ", it.key)
		text := tag + it.label
		if i == m.aiIdx && !m.aiInputFocused {
			rows = append(rows, m.styles.itemSelected.Width(w).MaxWidth(w).Render(ansi.Truncate("▸ "+text, w, "…")))
			rows = append(rows, m.styles.subtle.Render("      "+ansi.Truncate(it.desc, max(12, w-6), "…")))
		} else {
			rows = append(rows, "  "+m.styles.statusKey.Render(tag)+m.styles.itemNormal.Render(ansi.Truncate(it.label, max(12, w-8), "…")))
			rows = append(rows, m.styles.subtle.Render("      "+ansi.Truncate(it.desc, max(12, w-6), "…")))
		}
		relHits = append(relHits, clickRect{x1: 0, y1: lineY, x2: w, y2: lineY + 2, idx: i})
	}

	rows = append(rows, "", m.styles.subtle.Render("Optional draft guidance (press g to type, Enter to draft):"))
	inY := len(rows)
	m.modalInput.SetWidth(max(20, w-4))
	rows = append(rows, ansi.Truncate(m.modalInput.View(), w, ""))
	relHits = append(relHits, clickRect{x1: 0, y1: inY, x2: w, y2: inY + 1, idx: -10})

	return strings.Join(rows, "\n"), relHits
}

func wrapPlainText(text string, width int) []string {
	if width < 10 {
		width = 10
	}
	var out []string
	for _, para := range strings.Split(text, "\n") {
		if strings.TrimSpace(para) == "" {
			out = append(out, "")
			continue
		}
		// Preserve leading indentation (e.g. bullet lists).
		indent := ""
		for _, r := range para {
			if r == ' ' {
				indent += " "
			} else {
				break
			}
		}
		words := strings.Fields(para)
		if len(words) == 0 {
			out = append(out, "")
			continue
		}
		line := indent + words[0]
		for _, word := range words[1:] {
			if lipgloss.Width(line)+1+lipgloss.Width(word) <= width {
				line += " " + word
			} else {
				out = append(out, line)
				line = indent + word
			}
		}
		out = append(out, line)
	}
	return out
}
