package store

import (
	"path/filepath"
	"testing"
)

func TestTriagePriorityRankingAndAffinity(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "triage.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()

	_ = st.UpsertWorkspace(Workspace{TeamID: "T1", Name: "Acme", UserID: "U1", UserName: "kevin"})
	_ = st.UpsertUsers([]User{
		{TeamID: "T1", ID: "U1", Name: "kevin", DisplayName: "Kevin"},
		{TeamID: "T1", ID: "U2", Name: "alice", DisplayName: "Alice"},
		{TeamID: "T1", ID: "U3", Name: "bot", DisplayName: "CI Bot", IsBot: true},
	})
	_ = st.UpsertChannels([]Channel{
		{TeamID: "T1", ID: "C_BOT", Name: "deploy-alerts", Kind: "channel", UnreadCount: 4, LatestTS: "1700001004.000100"},
		{TeamID: "T1", ID: "C_GEN", Name: "general", Kind: "channel", IsStarred: true, UnreadCount: 2, LatestTS: "1700001002.000100"},
		{TeamID: "T1", ID: "D_ALICE", Kind: "dm", DMUserID: "U2", UnreadCount: 1, LatestTS: "1700001003.000100"},
		{TeamID: "T1", ID: "C_MENTION", Name: "eng", Kind: "channel", UnreadCount: 1, MentionCount: 1, LatestTS: "1700001001.000100"},
		{TeamID: "T1", ID: "C_MUTED", Name: "noise", Kind: "channel", IsMuted: true, UnreadCount: 10, LatestTS: "1700001005.000100"},
	})
	// Seed affinity: Kevin frequently DMs Alice.
	for i := 0; i < 12; i++ {
		_ = st.UpsertMessage(Message{TeamID: "T1", ChannelID: "D_ALICE", TS: "17000000" + string(rune('a'+i)) + ".000100", UserID: "U1", Text: "yep"})
	}
	_ = st.UpsertMessage(Message{TeamID: "T1", ChannelID: "D_ALICE", TS: "1700001003.000100", UserID: "U2", Text: "Can you review PR https://github.com/acme/repo/pull/9?"})
	_ = st.UpsertMessage(Message{TeamID: "T1", ChannelID: "C_MENTION", TS: "1700001001.000100", UserID: "U2", Text: "<@U1> thoughts on this migration?"})
	_ = st.UpsertMessage(Message{TeamID: "T1", ChannelID: "C_GEN", TS: "1700001002.000100", UserID: "U2", Text: "Lunch is here"})
	_ = st.UpsertMessage(Message{TeamID: "T1", ChannelID: "C_BOT", TS: "1700001004.000100", UserID: "U3", BotID: "B1", Subtype: "bot_message", Text: "Build #942 succeeded"})

	items, err := st.Triage("T1")
	if err != nil {
		t.Fatalf("Triage: %v", err)
	}
	// Muted channel must be excluded.
	if len(items) != 4 {
		t.Fatalf("expected 4 ranked triage items (muted excluded), got %d: %+v", len(items), items)
	}
	// Top two should be P0 (Alice frequent 1:1 DM with question+link, and @you mention with question).
	if items[0].Tier != "P0" || items[1].Tier != "P0" {
		t.Fatalf("expected top 2 items to be P0, got %+v", items)
	}
	// Starred FYI channel should outrank bot channel, and bot channel must land in P3 BOTS / LOW.
	last := items[len(items)-1]
	if last.ChannelID != "C_BOT" || last.Tier != "P3" || !last.IsBot {
		t.Fatalf("expected bot alert channel last in P3, got %+v", last)
	}
}
