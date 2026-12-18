package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/kvkenyon/slack-rex/internal/ai"
	"github.com/kvkenyon/slack-rex/internal/rpc"
	"github.com/kvkenyon/slack-rex/internal/store"
)

type aiJobResultMsg struct {
	action      string // "summarize" | "draft" | "catchup" | "ask"
	teamID      string
	channelID   string
	channelName string
	threadTS    string
	provider    string
	text        string
	draftSaved  *store.Draft
	err         error
}

// parseAIComposerCommand detects native @ai / /ai composer commands so they execute
// locally in the background and are NEVER sent as Slack messages.
func parseAIComposerCommand(raw string) (action, arg string, ok bool) {
	s := strings.TrimSpace(raw)
	low := strings.ToLower(s)
	var rest string
	switch {
	case low == "@ai" || low == "/ai":
		return "summarize", "", true
	case strings.HasPrefix(low, "@ai "):
		rest = strings.TrimSpace(s[4:])
	case strings.HasPrefix(low, "/ai "):
		rest = strings.TrimSpace(s[4:])
	default:
		return "", "", false
	}
	if rest == "" {
		return "summarize", "", true
	}
	fields := strings.Fields(rest)
	cmd := strings.ToLower(fields[0])
	tail := strings.TrimSpace(strings.TrimPrefix(rest, fields[0]))

	switch cmd {
	case "summarize", "summary", "sum", "tldr":
		return "summarize", tail, true
	case "draft", "reply":
		return "draft", tail, true
	case "catchup", "digest", "inbox", "briefing":
		return "catchup", tail, true
	case "catch":
		if strings.HasPrefix(strings.ToLower(tail), "up") {
			return "catchup", strings.TrimSpace(tail[2:]), true
		}
		return "ask", rest, true
	default:
		return "ask", rest, true
	}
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

func (m *Model) aiEphemeralKey(teamID, channelID, threadTS string) string {
	return teamID + "/" + channelID + "/" + threadTS
}

// visibleMessagesWithEphemeral appends any local-only ephemeral AI messages for the given scope.
func (m *Model) visibleMessagesWithEphemeral(base []store.Message, teamID, channelID, threadTS string) []store.Message {
	if len(m.aiEphemeral) == 0 {
		return base
	}
	ep := m.aiEphemeral[m.aiEphemeralKey(teamID, channelID, threadTS)]
	if len(ep) == 0 {
		return base
	}
	out := make([]store.Message, 0, len(base)+len(ep))
	out = append(out, base...)
	out = append(out, ep...)
	return out
}

func (m *Model) clearEphemeralAIForActive() bool {
	if m.activeChan == nil || len(m.aiEphemeral) == 0 {
		return false
	}
	tts := ""
	if m.threadOpen {
		tts = m.threadTS
	}
	key := m.aiEphemeralKey(m.activeChan.TeamID, m.activeChan.ID, tts)
	if len(m.aiEphemeral[key]) == 0 {
		return false
	}
	delete(m.aiEphemeral, key)
	m.msgCacheRev++
	return true
}

// launchBackgroundAICmd runs an @ai command completely asynchronously without blocking the TUI.
func (m *Model) launchBackgroundAICmd(action, arg string) tea.Cmd {
	if m.activeChan == nil {
		return m.setError("Select a channel before running @ai")
	}
	ch := *m.activeChan
	tts := ""
	isThread := false
	var msgs []store.Message
	if m.threadOpen && m.threadTS != "" {
		tts = m.threadTS
		isThread = true
		msgs = append([]store.Message(nil), m.threadMsgs...)
	} else {
		msgs = append([]store.Message(nil), m.messages...)
	}

	m.aiActiveJobs++
	verb := "thinking on"
	switch action {
	case "summarize":
		verb = "summarizing"
	case "draft":
		verb = "drafting reply for"
	case "catchup":
		verb = "catching up on unread inbox"
	case "ask":
		verb = "answering in"
	}
	targetLabel := ch.DisplayName
	if isThread {
		targetLabel += " (thread)"
	}
	if action == "catchup" {
		m.aiRunningLabel = verb
	} else {
		m.aiRunningLabel = verb + " " + targetLabel
	}

	cfg := ai.Config{
		Provider: m.cfg.AIProvider,
		Model:    m.cfg.AIModel,
	}
	selfName := m.selfDisplayName()
	team := m.activeTeam
	cl := m.client

	bgCmd := func() tea.Msg {
		ctx, cancel := context.WithTimeout(m.ctx, 90*time.Second)
		defer cancel()

		p, reason := ai.Resolve(ctx, cfg)
		if p == nil {
			return aiJobResultMsg{
				action: action, teamID: ch.TeamID, channelID: ch.ID, channelName: ch.DisplayName, threadTS: tts,
				err: fmt.Errorf("%s", reason),
			}
		}
		provLabel := p.Name() + " · " + p.Model()

		// If drafting/summarizing/asking in a thread whose replies haven't loaded yet, fetch them first!
		if isThread && len(msgs) <= 1 && cl != nil && tts != "" {
			var tr rpc.MessagesResult
			if err := cl.Call(ctx, "thread", rpc.ThreadParams{TeamID: ch.TeamID, Channel: ch.ID, ThreadTS: tts, Refresh: true}, &tr); err == nil && len(tr.Messages) > 0 {
				msgs = tr.Messages
			}
		}

		var sys, user string
		switch action {
		case "summarize":
			if len(msgs) == 0 {
				return aiJobResultMsg{action: action, teamID: ch.TeamID, channelID: ch.ID, channelName: ch.DisplayName, threadTS: tts, provider: provLabel, err: fmt.Errorf("no messages loaded to summarize")}
			}
			sys, user = ai.BuildSummarizePrompt(ch.DisplayName, isThread, msgs, selfName)

		case "draft":
			if len(msgs) == 0 {
				return aiJobResultMsg{action: action, teamID: ch.TeamID, channelID: ch.ID, channelName: ch.DisplayName, threadTS: tts, provider: provLabel, err: fmt.Errorf("no messages loaded to reply to")}
			}
			sys, user = ai.BuildDraftReplyPrompt(ch.DisplayName, isThread, msgs, selfName, arg)

		case "ask":
			if len(msgs) == 0 {
				return aiJobResultMsg{action: action, teamID: ch.TeamID, channelID: ch.ID, channelName: ch.DisplayName, threadTS: tts, provider: provLabel, err: fmt.Errorf("no messages loaded to ask about")}
			}
			sys, user = ai.BuildAskPrompt(ch.DisplayName, isThread, msgs, selfName, arg)

		case "catchup":
			if cl == nil {
				return aiJobResultMsg{action: action, teamID: ch.TeamID, channelID: ch.ID, channelName: ch.DisplayName, threadTS: tts, provider: provLabel, err: fmt.Errorf("daemon not connected")}
			}
			var items []store.InboxItem
			if err := cl.Call(ctx, "inbox", rpc.InboxParams{TeamID: team}, &items); err != nil {
				return aiJobResultMsg{action: action, teamID: ch.TeamID, channelID: ch.ID, channelName: ch.DisplayName, threadTS: tts, provider: provLabel, err: err}
			}
			if len(items) == 0 {
				return aiJobResultMsg{action: action, teamID: ch.TeamID, channelID: ch.ID, channelName: ch.DisplayName, threadTS: tts, provider: provLabel, text: "✨ Inbox zero — no unread mentions, DMs, or threads to catch up on!"}
			}
			entries := make([]ai.DigestEntry, 0, len(items))
			for _, it := range items {
				var imsgs []store.Message
				if it.Kind == "thread" && it.ThreadTS != "" {
					var tr rpc.MessagesResult
					if err := cl.Call(ctx, "thread", rpc.ThreadParams{TeamID: it.TeamID, Channel: it.ChannelID, ThreadTS: it.ThreadTS}, &tr); err == nil {
						imsgs = tr.Messages
					}
				} else {
					var mr rpc.MessagesResult
					if err := cl.Call(ctx, "messages", rpc.MessagesParams{TeamID: it.TeamID, Channel: it.ChannelID, Limit: 8}, &mr); err == nil {
						imsgs = mr.Messages
					}
				}
				entries = append(entries, ai.DigestEntry{Inbox: it, Messages: imsgs})
			}
			sys, user = ai.BuildCatchupPrompt(entries, selfName)
		}

		out, err := p.Complete(ctx, sys, user)
		if err != nil {
			return aiJobResultMsg{
				action: action, teamID: ch.TeamID, channelID: ch.ID, channelName: ch.DisplayName, threadTS: tts,
				provider: provLabel, err: err,
			}
		}
		if action == "draft" {
			out = ai.CleanDraftReply(out)
		}

		var saved *store.Draft
		if action == "draft" && cl != nil && strings.TrimSpace(out) != "" {
			var d store.Draft
			if derr := cl.Call(ctx, "draft_set", rpc.DraftSetParams{
				TeamID:   ch.TeamID,
				Channel:  ch.ID,
				ThreadTS: tts,
				Text:     out,
				Source:   "agent",
			}, &d); derr == nil {
				saved = &d
			}
		}

		return aiJobResultMsg{
			action:      action,
			teamID:      ch.TeamID,
			channelID:   ch.ID,
			channelName: ch.DisplayName,
			threadTS:    tts,
			provider:    provLabel,
			text:        out,
			draftSaved:  saved,
		}
	}

	return tea.Batch(m.setStatus("✦ AI "+m.aiRunningLabel+"… (running in background)"), bgCmd)
}

func (m *Model) handleAIJobResult(msg aiJobResultMsg) tea.Cmd {
	if m.aiActiveJobs > 0 {
		m.aiActiveJobs--
	}
	if m.aiActiveJobs == 0 {
		m.aiRunningLabel = ""
	}
	if msg.err != nil {
		return m.setError("AI: " + msg.err.Error())
	}

	sameScope := m.activeChan != nil &&
		m.activeChan.TeamID == msg.teamID &&
		m.activeChan.ID == msg.channelID &&
		((!m.threadOpen && msg.threadTS == "") || (m.threadOpen && m.threadTS == msg.threadTS))

	if msg.action == "draft" {
		// Record staged agent draft so the channel shows the ✎ indicator and loads into composer.
		d := store.Draft{
			TeamID:    msg.teamID,
			ChannelID: msg.channelID,
			ThreadTS:  msg.threadTS,
			Text:      msg.text,
			Source:    "agent",
		}
		if msg.draftSaved != nil {
			d = *msg.draftSaved
		}
		if m.draftsByKey == nil {
			m.draftsByKey = make(map[string]store.Draft)
		}
		m.draftsByKey[msg.teamID+"/"+msg.channelID+"/"+msg.threadTS] = d
		m.rebuildSidebarRows()

		if sameScope && strings.TrimSpace(m.composer.Value()) == "" {
			m.composer.SetValue(msg.text)
			m.composer.CursorEnd()
			return m.setStatus("✦ AI draft ready in composer — press i to review & send")
		}
		return m.setStatus("✦ AI draft staged for " + msg.channelName + " (✎)")
	}

	// Inject a Slack-style local ephemeral message ("Only visible to you") into the target channel/thread!
	if m.aiEphemeral == nil {
		m.aiEphemeral = make(map[string][]store.Message)
	}
	key := m.aiEphemeralKey(msg.teamID, msg.channelID, msg.threadTS)
	author := "✦ AI Copilot"
	if msg.provider != "" {
		author += " · " + msg.provider
	}
	author += " (only visible to you · x to dismiss)"

	ep := store.Message{
		TeamID:     msg.teamID,
		ChannelID:  msg.channelID,
		TS:         fmt.Sprintf("%d.999999", time.Now().Unix()),
		ThreadTS:   msg.threadTS,
		AuthorName: author,
		Text:       msg.text,
		Subtype:    "ai_ephemeral",
		CreatedAt:  time.Now().Unix(),
	}
	m.aiEphemeral[key] = append(m.aiEphemeral[key], ep)
	m.msgCacheRev++
	if sameScope {
		if msg.threadTS != "" {
			m.threadScroll = -1
		} else {
			m.timelineScroll = -1
		}
		return m.setStatus("✦ AI response added below (only visible to you · press x to dismiss)")
	}
	return m.setStatus("✦ AI response ready in " + msg.channelName)
}
