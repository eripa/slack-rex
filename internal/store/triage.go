package store

import (
	"sort"
	"strings"
)

// TriageItem represents a missed/unread channel, DM, thread, or staged draft ranked by importance.
type TriageItem struct {
	TeamID       string   `json:"team_id"`
	TeamName     string   `json:"team_name"`
	ChannelID    string   `json:"channel_id"`
	ChannelName  string   `json:"channel_name"`
	Kind         string   `json:"kind"`       // dm | mpim | channel | private | thread
	Tier         string   `json:"tier"`       // P0 | P1 | P2 | P3
	TierLabel    string   `json:"tier_label"` // URGENT | REPLY NEEDED | FYI | BOTS / LOW
	Score        int      `json:"score"`
	Reasons      []string `json:"reasons,omitempty"`
	IsBot        bool     `json:"is_bot,omitempty"`
	UnreadCount  int      `json:"unread_count"`
	MentionCount int      `json:"mention_count"`
	LatestTS     string   `json:"latest_ts"`
	LatestMsgTS  string   `json:"latest_msg_ts,omitempty"`
	ThreadTS     string   `json:"thread_ts,omitempty"`
	Author       string   `json:"author,omitempty"`
	Preview      string   `json:"preview,omitempty"`
	DraftText    string   `json:"draft_text,omitempty"`
}

// Key uniquely identifies a triage item for deduping & selection tracking.
func (t TriageItem) Key() string {
	return t.TeamID + "/" + t.ChannelID + "/" + t.ThreadTS
}

var actionAskHints = []string{
	"can you", "could you", "would you", "please ", "ptal", "review",
	"approve", "blocked", "thoughts?", "thoughts ", "eta", "help ",
	"urgent", "asap", "quick question", "take a look", "lgtm", "check this",
}

// Triage computes a multi-signal priority-ranked queue of all unread channels, DMs,
// unread subscribed threads, and staged drafts using local SQLite affinity & message signals.
func (s *Store) Triage(teamID string) ([]TriageItem, error) {
	wsList, err := s.ListWorkspaces()
	if err != nil {
		return nil, err
	}
	selfByTeam := make(map[string]string, len(wsList))
	for _, w := range wsList {
		if w.UserID != "" {
			selfByTeam[w.TeamID] = w.UserID
		}
	}

	users, _ := s.ListUsers(teamID)
	userByKey := make(map[string]User, len(users))
	for _, u := range users {
		userByKey[u.TeamID+"/"+u.ID] = u
	}

	// Compute per-channel user posting affinity from local message history (0ms, zero LLM needed).
	affinity := s.userChannelAffinity(teamID, selfByTeam)

	chans, err := s.ListChannels(teamID)
	if err != nil {
		return nil, err
	}
	drafts, err := s.ListDrafts(teamID)
	if err != nil {
		return nil, err
	}
	draftByChan := make(map[string]Draft, len(drafts))
	draftByThread := make(map[string]Draft, len(drafts))
	for _, d := range drafts {
		if d.ThreadTS != "" {
			draftByThread[d.TeamID+"/"+d.ChannelID+"/"+d.ThreadTS] = d
		} else {
			draftByChan[d.TeamID+"/"+d.ChannelID] = d
		}
	}

	var items []TriageItem
	for _, c := range chans {
		d, hasDraft := draftByChan[c.TeamID+"/"+c.ID]
		if c.UnreadCount == 0 && c.MentionCount == 0 && !hasDraft {
			continue
		}
		if c.IsMuted && !hasDraft {
			continue
		}

		msgs, _ := s.ListMessages(c.TeamID, c.ID, 5)
		var lastMsg *Message
		if len(msgs) > 0 {
			m := msgs[len(msgs)-1]
			lastMsg = &m
		}

		selfID := selfByTeam[c.TeamID]
		isBot := false
		if c.DMUserID != "" {
			if u, ok := userByKey[c.TeamID+"/"+c.DMUserID]; ok && u.IsBot {
				isBot = true
			}
		}
		if !isBot && lastMsg != nil {
			if lastMsg.BotID != "" || lastMsg.Subtype == "bot_message" {
				isBot = true
			} else if lastMsg.UserID != "" {
				if u, ok := userByKey[c.TeamID+"/"+lastMsg.UserID]; ok && u.IsBot {
					isBot = true
				}
			}
		}

		// Inspect recent unread messages for direct mentions, questions, and links.
		directMention := false
		broadcastMention := false
		hasQuestionOrAsk := false
		hasLink := false
		for i := len(msgs) - 1; i >= 0; i-- {
			mm := msgs[i]
			if c.LastRead != "" && mm.TS <= c.LastRead {
				break
			}
			if selfID != "" && mm.UserID == selfID {
				continue
			}
			txt := mm.Text
			if selfID != "" && strings.Contains(txt, "<@"+selfID+">") {
				directMention = true
			}
			if strings.Contains(txt, "<!here>") || strings.Contains(txt, "<!channel>") || strings.Contains(txt, "<!everyone>") {
				broadcastMention = true
			}
			if looksLikeQuestionOrAsk(txt) {
				hasQuestionOrAsk = true
			}
			if looksLikeWorkLink(txt) {
				hasLink = true
			}
		}
		// Fallback to Slack mention_count when recent messages aren't cached yet.
		if c.MentionCount > 0 && !directMention && !broadcastMention {
			directMention = true
		}

		score, reasons := scoreTriageSignals(triageSignals{
			kind:             c.Kind,
			isStarred:        c.IsStarred,
			isBot:            isBot,
			hasDraft:         hasDraft,
			directMention:    directMention,
			broadcastMention: broadcastMention,
			hasQuestionOrAsk: hasQuestionOrAsk,
			hasLink:          hasLink,
			sentBySelfCount:  affinity[c.TeamID+"/"+c.ID],
			unreadCount:      c.UnreadCount,
		})
		tier, tierLabel := triageTier(score)

		author, preview, latestMsgTS := "", "", ""
		if lastMsg != nil {
			author = lastMsg.AuthorName
			preview = singleLinePreview(lastMsg.Text, 120)
			if preview == "" && len(lastMsg.Files) > 0 {
				preview = "📎 " + lastMsg.Files[0].Name
			}
			latestMsgTS = lastMsg.TS
		}
		latestTS := c.LatestTS
		if latestTS == "" {
			latestTS = latestMsgTS
		}

		items = append(items, TriageItem{
			TeamID:       c.TeamID,
			TeamName:     c.TeamName,
			ChannelID:    c.ID,
			ChannelName:  c.DisplayName,
			Kind:         c.Kind,
			Tier:         tier,
			TierLabel:    tierLabel,
			Score:        score,
			Reasons:      reasons,
			IsBot:        isBot,
			UnreadCount:  c.UnreadCount,
			MentionCount: c.MentionCount,
			LatestTS:     latestTS,
			LatestMsgTS:  latestMsgTS,
			Author:       author,
			Preview:      preview,
			DraftText:    d.Text,
		})
	}

	// Score unread subscribed threads so buried replies appear in the priority stream too.
	if threads, terr := s.ListUnreadThreads(teamID, false); terr == nil {
		for _, th := range threads {
			d, hasDraft := draftByThread[th.TeamID+"/"+th.ChannelID+"/"+th.ThreadTS]
			selfID := selfByTeam[th.TeamID]
			txt := th.LatestText
			if txt == "" {
				txt = th.RootText
			}
			directMention := th.MentionCount > 0 || (selfID != "" && strings.Contains(txt, "<@"+selfID+">"))
			broadcastMention := strings.Contains(txt, "<!here>") || strings.Contains(txt, "<!channel>") || strings.Contains(txt, "<!everyone>")

			score, reasons := scoreTriageSignals(triageSignals{
				kind:             "thread",
				isThread:         true,
				hasDraft:         hasDraft,
				directMention:    directMention,
				broadcastMention: broadcastMention,
				hasQuestionOrAsk: looksLikeQuestionOrAsk(txt),
				hasLink:          looksLikeWorkLink(txt),
				sentBySelfCount:  affinity[th.TeamID+"/"+th.ChannelID],
				unreadCount:      th.UnreadCount,
			})
			tier, tierLabel := triageTier(score)

			preview := singleLinePreview(th.LatestText, 120)
			if preview == "" {
				preview = singleLinePreview(th.RootText, 120)
			}
			latest := th.LatestReply
			if latest == "" {
				latest = th.ThreadTS
			}
			items = append(items, TriageItem{
				TeamID:       th.TeamID,
				TeamName:     th.TeamName,
				ChannelID:    th.ChannelID,
				ChannelName:  "🧵 " + th.ChannelName,
				Kind:         "thread",
				Tier:         tier,
				TierLabel:    tierLabel,
				Score:        score,
				Reasons:      reasons,
				UnreadCount:  th.UnreadCount,
				MentionCount: th.MentionCount,
				LatestTS:     latest,
				LatestMsgTS:  latest,
				ThreadTS:     th.ThreadTS,
				Preview:      preview,
				DraftText:    d.Text,
			})
		}
	}

	// Include any staged thread drafts whose thread isn't currently unread.
	seen := make(map[string]bool, len(items))
	for _, it := range items {
		seen[it.Key()] = true
	}
	chanByKey := make(map[string]Channel, len(chans))
	for _, c := range chans {
		chanByKey[c.TeamID+"/"+c.ID] = c
	}
	for _, d := range drafts {
		if d.ThreadTS == "" {
			continue
		}
		k := d.TeamID + "/" + d.ChannelID + "/" + d.ThreadTS
		if seen[k] {
			continue
		}
		name := "#" + d.ChannelID
		teamName := ""
		if c, ok := chanByKey[d.TeamID+"/"+d.ChannelID]; ok {
			name = "🧵 " + c.DisplayName
			teamName = c.TeamName
		}
		score, reasons := scoreTriageSignals(triageSignals{
			kind:     "thread",
			isThread: true,
			hasDraft: true,
		})
		tier, tierLabel := triageTier(score)
		items = append(items, TriageItem{
			TeamID:      d.TeamID,
			TeamName:    teamName,
			ChannelID:   d.ChannelID,
			ChannelName: name,
			Kind:        "thread",
			Tier:        tier,
			TierLabel:   tierLabel,
			Score:       score,
			Reasons:     reasons,
			LatestTS:    d.ThreadTS,
			LatestMsgTS: d.ThreadTS,
			ThreadTS:    d.ThreadTS,
			Preview:     "[Draft] " + singleLinePreview(d.Text, 110),
			DraftText:   d.Text,
		})
	}

	sort.Slice(items, func(i, j int) bool {
		if items[i].Score != items[j].Score {
			return items[i].Score > items[j].Score
		}
		if items[i].LatestTS != items[j].LatestTS {
			return items[i].LatestTS > items[j].LatestTS
		}
		return items[i].ChannelName < items[j].ChannelName
	})
	return items, nil
}

func (s *Store) userChannelAffinity(teamID string, selfByTeam map[string]string) map[string]int {
	out := make(map[string]int)
	for tid, uid := range selfByTeam {
		if teamID != "" && tid != teamID {
			continue
		}
		if uid == "" {
			continue
		}
		rows, err := s.db.Query(`
			SELECT channel_id, COUNT(*)
			FROM messages
			WHERE team_id = ? AND user_id = ?
			GROUP BY channel_id
		`, tid, uid)
		if err != nil {
			continue
		}
		for rows.Next() {
			var cid string
			var cnt int
			if err := rows.Scan(&cid, &cnt); err == nil {
				out[tid+"/"+cid] = cnt
			}
		}
		_ = rows.Close()
	}
	return out
}

type triageSignals struct {
	kind             string
	isThread         bool
	isStarred        bool
	isBot            bool
	hasDraft         bool
	directMention    bool
	broadcastMention bool
	hasQuestionOrAsk bool
	hasLink          bool
	sentBySelfCount  int
	unreadCount      int
}

func scoreTriageSignals(sig triageSignals) (int, []string) {
	score := 15
	var reasons []string
	add := func(pts int, reason string) {
		score += pts
		if reason != "" {
			reasons = append(reasons, reason)
		}
	}

	if sig.hasDraft {
		add(105, "draft ready")
	}
	if sig.directMention {
		add(95, "@you")
	}
	if sig.isThread {
		add(55, "thread reply")
	} else {
		switch sig.kind {
		case "dm":
			if !sig.isBot {
				add(75, "1:1 DM")
			}
		case "mpim":
			if !sig.isBot {
				add(55, "group DM")
			}
		}
	}
	if sig.broadcastMention && !sig.directMention {
		if sig.isStarred {
			add(45, "@channel")
		} else {
			add(25, "@channel")
		}
	}
	if sig.hasQuestionOrAsk && !sig.isBot {
		add(20, "question")
	}
	if sig.isStarred {
		add(20, "starred")
	}
	if sig.sentBySelfCount >= 10 {
		add(25, "frequent")
	} else if sig.sentBySelfCount >= 3 {
		add(12, "active")
	}
	if sig.hasLink && !sig.isBot {
		add(8, "link")
	}
	if sig.unreadCount >= 5 && !sig.isBot {
		add(5, "")
	}
	if sig.isBot && !sig.directMention && !sig.hasDraft {
		score -= 60
		if score < 5 {
			score = 5
		}
		reasons = append([]string{"bot"}, reasons...)
	}
	if len(reasons) == 0 {
		reasons = append(reasons, "unread")
	}
	if len(reasons) > 3 {
		reasons = reasons[:3]
	}
	return score, reasons
}

func triageTier(score int) (string, string) {
	switch {
	case score >= 100:
		return "P0", "URGENT"
	case score >= 60:
		return "P1", "REPLY NEEDED"
	case score >= 25:
		return "P2", "FYI"
	default:
		return "P3", "BOTS / LOW"
	}
}

func looksLikeQuestionOrAsk(text string) bool {
	t := strings.TrimSpace(text)
	if t == "" {
		return false
	}
	if strings.Contains(t, "?") {
		return true
	}
	low := strings.ToLower(t)
	for _, hint := range actionAskHints {
		if strings.Contains(low, hint) {
			return true
		}
	}
	return false
}

func looksLikeWorkLink(text string) bool {
	low := strings.ToLower(text)
	return strings.Contains(low, "github.com/") ||
		strings.Contains(low, "linear.app/") ||
		strings.Contains(low, "sentry.io/") ||
		strings.Contains(low, "gitlab.com/")
}
