package store

import (
	"fmt"
	"path/filepath"
	"testing"
)

func TestStoreInboxSearchAndDrafts(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "cache.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()

	if err := st.UpsertWorkspace(Workspace{TeamID: "T1", Name: "Acme", UserID: "U1", UserName: "kevin"}); err != nil {
		t.Fatalf("UpsertWorkspace: %v", err)
	}
	if err := st.UpsertUsers([]User{
		{TeamID: "T1", ID: "U2", Name: "alice", DisplayName: "Alice"},
		{TeamID: "T1", ID: "U3", Name: "bob", RealName: "Bob Smith"},
	}); err != nil {
		t.Fatalf("UpsertUsers: %v", err)
	}
	if err := st.UpsertChannels([]Channel{
		{TeamID: "T1", ID: "D1", Kind: "dm", DMUserID: "U2", UnreadCount: 2, LatestTS: "1700000002.000100"},
		{TeamID: "T1", ID: "C1", Name: "eng", Kind: "channel", UnreadCount: 5, MentionCount: 1, LatestTS: "1700000001.000100"},
		{TeamID: "T1", ID: "C2", Name: "random", Kind: "channel", IsMuted: true, UnreadCount: 9, LatestTS: "1700000003.000100"},
	}); err != nil {
		t.Fatalf("UpsertChannels: %v", err)
	}
	if err := st.UpsertMessage(Message{
		TeamID:    "T1",
		ChannelID: "C1",
		TS:        "1700000001.000100",
		UserID:    "U3",
		Text:      "Hey <@U1> can you review the deployment PR?",
	}); err != nil {
		t.Fatalf("UpsertMessage: %v", err)
	}
	if err := st.UpsertMessage(Message{
		TeamID:    "T1",
		ChannelID: "D1",
		TS:        "1700000002.000100",
		UserID:    "U2",
		Text:      "Quick question about Rex",
	}); err != nil {
		t.Fatalf("UpsertMessage DM: %v", err)
	}

	// Inbox priority: mention (#eng) before DM (@Alice), muted #random excluded
	inbox, err := st.Inbox("T1", false)
	if err != nil {
		t.Fatalf("Inbox: %v", err)
	}
	if len(inbox) != 2 {
		t.Fatalf("expected 2 inbox items, got %d: %+v", len(inbox), inbox)
	}
	if inbox[0].ChannelID != "C1" || inbox[0].Priority != "mention" {
		t.Fatalf("expected C1 mention first, got %+v", inbox[0])
	}
	if inbox[1].ChannelID != "D1" || inbox[1].ChannelName != "@Alice" || inbox[1].Priority != "dm" {
		t.Fatalf("expected D1 @Alice dm second, got %+v", inbox[1])
	}

	// Local FTS5 search
	hits, err := st.SearchLocal("T1", "deployment", 10)
	if err != nil {
		t.Fatalf("SearchLocal: %v", err)
	}
	if len(hits) != 1 || hits[0].AuthorName != "Bob Smith" {
		t.Fatalf("unexpected search hits: %+v", hits)
	}

	// Drafts + channel resolution
	ch, err := st.ResolveChannel("T1", "@alice")
	if err != nil || ch.ID != "D1" {
		t.Fatalf("ResolveChannel @alice: %+v err=%v", ch, err)
	}
	if _, err := st.UpsertDraft(Draft{TeamID: "T1", ChannelID: "D1", Text: "On it!", Source: "agent"}); err != nil {
		t.Fatalf("UpsertDraft: %v", err)
	}
	drafts, err := st.ListDrafts("T1")
	if err != nil || len(drafts) != 1 || drafts[0].Text != "On it!" {
		t.Fatalf("ListDrafts: %+v err=%v", drafts, err)
	}
}

func TestMessageAvatarURLPersistenceAndFallback(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "avatars.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()

	if err := st.UpsertUsers([]User{
		{TeamID: "T1", ID: "U1", Name: "alice", DisplayName: "Alice", AvatarURL: "https://avatars.slack-edge.com/alice_72.png"},
	}); err != nil {
		t.Fatalf("UpsertUsers: %v", err)
	}

	// Human message inherits users.avatar_url on read.
	if err := st.UpsertMessage(Message{
		TeamID: "T1", ChannelID: "C1", TS: "1700000100.000100",
		UserID: "U1", Text: "hello",
	}); err != nil {
		t.Fatalf("UpsertMessage human: %v", err)
	}
	// Bot/app message keeps its own avatar_url (even across updates with empty avatar_url).
	if err := st.UpsertMessage(Message{
		TeamID: "T1", ChannelID: "C1", TS: "1700000200.000100",
		BotID: "B1", Username: "GitHub", AvatarURL: "https://avatars.slack-edge.com/github_72.png", Text: "PR merged",
	}); err != nil {
		t.Fatalf("UpsertMessage bot: %v", err)
	}
	if err := st.UpsertMessage(Message{
		TeamID: "T1", ChannelID: "C1", TS: "1700000200.000100",
		BotID: "B1", Username: "GitHub", Text: "PR merged (edited)",
	}); err != nil {
		t.Fatalf("UpsertMessage bot update: %v", err)
	}

	msgs, err := st.ListMessages("T1", "C1", 10)
	if err != nil || len(msgs) != 2 {
		t.Fatalf("ListMessages: %+v err=%v", msgs, err)
	}
	if msgs[0].AvatarURL != "https://avatars.slack-edge.com/alice_72.png" {
		t.Fatalf("human message AvatarURL = %q, want alice_72.png", msgs[0].AvatarURL)
	}
	if msgs[1].AvatarURL != "https://avatars.slack-edge.com/github_72.png" {
		t.Fatalf("bot message AvatarURL = %q, want github_72.png", msgs[1].AvatarURL)
	}

	missing, err := st.MissingUserIDs("T1", []string{"U1", "U_EXT1", "U_EXT1", "W_EXT2"})
	if err != nil {
		t.Fatalf("MissingUserIDs: %v", err)
	}
	if len(missing) != 2 || missing[0] != "U_EXT1" || missing[1] != "W_EXT2" {
		t.Fatalf("unexpected MissingUserIDs: %v", missing)
	}
}

func TestMPIMDisplayNamesAndCloudSnapshotRoundTrip(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(filepath.Join(dir, "src.db"))
	if err != nil {
		t.Fatalf("Open src: %v", err)
	}
	defer st.Close()

	_ = st.UpsertWorkspace(Workspace{TeamID: "T1", Name: "Acme", UserID: "U_ME", UserName: "bob"})
	_ = st.UpsertUsers([]User{
		{TeamID: "T1", ID: "U_ME", Name: "bob", RealName: "Bob Smith"},
		{TeamID: "T1", ID: "U_A", Name: "alice", RealName: "Alice Johnson"},
		{TeamID: "T1", ID: "U_C", Name: "carol.lee", RealName: "Carol Lee"},
	})
	_ = st.UpsertChannels([]Channel{
		{TeamID: "T1", ID: "G1", Name: "mpdm-alice--bob--carol.lee-1", Kind: "mpim"},
		{TeamID: "T1", ID: "D_SYS", Kind: "dm", DMUserID: "USLACK"},
	})
	_ = st.UpsertMessage(Message{TeamID: "T1", ChannelID: "G1", TS: "1700001000.000100", UserID: "U_A", Text: "cloud snapshot search token"})
	_, _ = st.UpsertDraft(Draft{TeamID: "T1", ChannelID: "G1", Text: "Saved draft"})

	chans, err := st.ListChannels("T1")
	if err != nil {
		t.Fatalf("ListChannels: %v", err)
	}
	byID := map[string]string{}
	for _, c := range chans {
		byID[c.ID] = c.DisplayName
	}
	if byID["G1"] != "Alice, Carol Lee" {
		t.Fatalf("MPIM DisplayName = %q, want %q", byID["G1"], "Alice, Carol Lee")
	}
	if byID["D_SYS"] != "@Slack" {
		t.Fatalf("USLACK DM DisplayName = %q, want @Slack", byID["D_SYS"])
	}

	// Snapshot via VACUUM INTO and merge into a brand new SQLite DB.
	snapPath := filepath.Join(dir, "cloud", "cache-snapshot.db")
	if err := st.SnapshotTo(snapPath); err != nil {
		t.Fatalf("SnapshotTo: %v", err)
	}
	dst, err := Open(filepath.Join(dir, "dst.db"))
	if err != nil {
		t.Fatalf("Open dst: %v", err)
	}
	defer dst.Close()

	stats, err := dst.ImportSnapshot(snapPath)
	if err != nil {
		t.Fatalf("ImportSnapshot: %v", err)
	}
	if stats.Messages != 1 || stats.Drafts != 1 {
		t.Fatalf("unexpected SyncStats: %+v", stats)
	}
	hits, err := dst.SearchLocal("T1", "snapshot", 10)
	if err != nil || len(hits) != 1 {
		t.Fatalf("expected FTS5 search hit after snapshot import, got %+v err=%v", hits, err)
	}
}

func TestUnreadThreadsLifecycleAndInbox(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "threads.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()

	_ = st.UpsertWorkspace(Workspace{TeamID: "T1", Name: "Acme", UserID: "U_ME"})
	_ = st.UpsertChannels([]Channel{
		{TeamID: "T1", ID: "C1", Name: "engineering", Kind: "channel"},
		{TeamID: "T1", ID: "C_MUTED", Name: "noisy", Kind: "channel", IsMuted: true},
	})
	_ = st.UpsertMessage(Message{TeamID: "T1", ChannelID: "C1", TS: "1700001000.000100", UserID: "U_ME", Text: "Parent thread message"})

	if !st.UserParticipatesInThread("T1", "C1", "1700001000.000100", "U_ME") {
		t.Fatalf("expected author of parent message to participate in thread")
	}
	if st.UserParticipatesInThread("T1", "C1", "1700009999.000100", "U_ME") {
		t.Fatalf("expected unrelated thread to report non-participation")
	}

	if err := st.IncrementUnreadThread("T1", "C1", "1700001000.000100", "1700002000.000100", "Here is a reply", true); err != nil {
		t.Fatalf("IncrementUnreadThread: %v", err)
	}
	if err := st.IncrementUnreadThread("T1", "C_MUTED", "1700003000.000100", "1700003500.000100", "Muted reply", false); err != nil {
		t.Fatalf("IncrementUnreadThread muted: %v", err)
	}

	list, err := st.ListUnreadThreads("T1", false)
	if err != nil {
		t.Fatalf("ListUnreadThreads: %v", err)
	}
	if len(list) != 1 || list[0].ChannelName != "#engineering" || list[0].RootText != "Parent thread message" || list[0].MentionCount != 1 {
		t.Fatalf("unexpected ListUnreadThreads: %+v", list)
	}

	inbox, err := st.Inbox("T1", false)
	if err != nil {
		t.Fatalf("Inbox: %v", err)
	}
	if len(inbox) != 1 || inbox[0].Kind != "thread" || inbox[0].ThreadTS != "1700001000.000100" {
		t.Fatalf("expected unread thread in Inbox, got %+v", inbox)
	}

	if err := st.MarkThreadRead("T1", "C1", "1700001000.000100", "1700002000.000100"); err != nil {
		t.Fatalf("MarkThreadRead: %v", err)
	}
	listAfter, _ := st.ListUnreadThreads("T1", false)
	if len(listAfter) != 0 {
		t.Fatalf("expected 0 unread threads after MarkThreadRead, got %+v", listAfter)
	}
}

func TestListMessagesThroughIncludesTarget(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "through.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()

	ts := func(i int) string { return fmt.Sprintf("17000%05d.000100", i) }
	for i := 0; i < 100; i++ {
		if err := st.UpsertMessage(Message{TeamID: "T1", ChannelID: "C1", TS: ts(i), Text: "m"}); err != nil {
			t.Fatalf("UpsertMessage: %v", err)
		}
	}
	// Thread replies are not top-level and must not count toward the window.
	if err := st.UpsertMessage(Message{TeamID: "T1", ChannelID: "C1", TS: "1700000050.000200", ThreadTS: ts(50), Text: "reply"}); err != nil {
		t.Fatalf("UpsertMessage reply: %v", err)
	}

	if ok, _ := st.HasMessage("T1", "C1", ts(20)); !ok {
		t.Fatalf("HasMessage should find cached message")
	}
	if ok, _ := st.HasMessage("T1", "C1", "1.0"); ok {
		t.Fatalf("HasMessage should not find missing message")
	}

	msgs, err := st.ListMessagesThrough("T1", "C1", ts(20), 10, 60, 1000)
	if err != nil {
		t.Fatalf("ListMessagesThrough: %v", err)
	}
	if len(msgs) != 90 || msgs[0].TS != ts(10) || msgs[len(msgs)-1].TS != ts(99) {
		t.Fatalf("expected 90 msgs %s..%s, got %d %s..%s", ts(10), ts(99), len(msgs), msgs[0].TS, msgs[len(msgs)-1].TS)
	}

	// Recent targets still get the normal minimum page.
	msgs, _ = st.ListMessagesThrough("T1", "C1", ts(95), 10, 60, 1000)
	if len(msgs) != 60 {
		t.Fatalf("expected min page of 60, got %d", len(msgs))
	}

	// The cap wins over reaching the target.
	msgs, _ = st.ListMessagesThrough("T1", "C1", ts(0), 10, 60, 75)
	if len(msgs) != 75 {
		t.Fatalf("expected cap of 75, got %d", len(msgs))
	}
}

func TestSmartSearchFiltersAndSemanticVectors(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "search.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()

	_ = st.UpsertWorkspace(Workspace{TeamID: "T1", Name: "Acme", UserID: "U_ME"})
	_ = st.UpsertUsers([]User{
		{TeamID: "T1", ID: "U1", Name: "tyler", RealName: "Tyler Mann", DisplayName: "Tyler"},
		{TeamID: "T1", ID: "U2", Name: "alice", RealName: "Alice Johnson", DisplayName: "Alice"},
	})
	_ = st.UpsertChannels([]Channel{
		{TeamID: "T1", ID: "C1", Name: "engineering", Kind: "channel"},
		{TeamID: "T1", ID: "C2", Name: "random", Kind: "channel"},
	})
	_ = st.UpsertMessage(Message{TeamID: "T1", ChannelID: "C1", TS: "1700001000.000100", UserID: "U1", Text: "Running a headless browser inside our terminal tool works great"})
	_ = st.UpsertMessage(Message{TeamID: "T1", ChannelID: "C2", TS: "1700002000.000100", ThreadTS: "1700001900.000100", UserID: "U2", Text: "Check out this browser screenshot", Files: []FileAttachment{{ID: "F1", Name: "screen.png"}}})

	// Non-contiguous multi-word prefix query must match ("terminal browser" -> "headless browser ... terminal") AND hydrate ChannelName!
	hits, err := st.SearchLocal("T1", "terminal brows", 10)
	if err != nil || len(hits) != 1 || hits[0].ChannelName != "#engineering" {
		t.Fatalf("expected 1 hydrated hit in #engineering, got %+v err=%v", hits, err)
	}

	// Structured filters: from:@alice has:file is:thread
	fhits, err := st.SearchLocal("T1", "from:@alice has:file is:thread", 10)
	if err != nil || len(fhits) != 1 || fhits[0].ChannelID != "C2" {
		t.Fatalf("expected 1 filtered hit from Alice in C2, got %+v err=%v", fhits, err)
	}

	// Semantic vector storage + cosine search + stats
	need, err := st.MessagesNeedingEmbeddings("T1", "nomic-embed-text", 10)
	if err != nil || len(need) != 2 {
		t.Fatalf("expected 2 messages needing embeddings, got %d err=%v", len(need), err)
	}
	if err := st.UpsertEmbeddings("nomic-embed-text", []MessageEmbedding{
		{TeamID: "T1", ChannelID: "C1", TS: "1700001000.000100", Vector: []float32{1, 0, 0}},
		{TeamID: "T1", ChannelID: "C2", TS: "1700002000.000100", Vector: []float32{0, 1, 0}},
	}); err != nil {
		t.Fatalf("UpsertEmbeddings: %v", err)
	}
	indexed, total, _ := st.EmbeddingStats("T1", "nomic-embed-text")
	if indexed != 2 || total != 2 {
		t.Fatalf("expected EmbeddingStats 2/2, got %d/%d", indexed, total)
	}
	semHits, err := st.SearchSemantic("T1", []float32{0.95, 0.05, 0}, "nomic-embed-text", "headless cli web", 5)
	if err != nil || len(semHits) != 1 || semHits[0].ChannelID != "C1" || semHits[0].MatchSource != "semantic" {
		t.Fatalf("unexpected SearchSemantic results: %+v err=%v", semHits, err)
	}
}

func TestListUnreadThreadsEmptyRootTextDoesNotDeadlock(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()

	_ = st.UpsertWorkspace(Workspace{TeamID: "T1", Name: "Acme", UserID: "U1", UserName: "alice"})
	_ = st.UpsertChannels([]Channel{{TeamID: "T1", ID: "C1", Name: "eng", Kind: "channel", IsMember: true}})
	_ = st.UpsertMessage(Message{TeamID: "T1", ChannelID: "C1", TS: "1700001000.000100", UserID: "U1", Text: "Root thread message"})

	// Insert an unread thread with an empty root_text (previously deadlocked MaxOpenConns(1) via nested QueryRow).
	if err := st.ReplaceUnreadThreads("T1", []UnreadThread{
		{
			TeamID:      "T1",
			ChannelID:   "C1",
			ThreadTS:    "1700001000.000100",
			LatestReply: "1700001005.000200",
			UnreadCount: 1,
			RootText:    "",
			LatestText:  "New reply",
		},
	}); err != nil {
		t.Fatalf("ReplaceUnreadThreads: %v", err)
	}

	threads, err := st.ListUnreadThreads("T1", false)
	if err != nil {
		t.Fatalf("ListUnreadThreads: %v", err)
	}
	if len(threads) != 1 {
		t.Fatalf("expected 1 unread thread, got %d", len(threads))
	}
	if threads[0].RootText != "Root thread message" {
		t.Fatalf("expected hydrated RootText from messages join, got %q", threads[0].RootText)
	}

	inbox, err := st.Inbox("T1", false)
	if err != nil {
		t.Fatalf("Inbox: %v", err)
	}
	if len(inbox) != 1 || inbox[0].ThreadTS != "1700001000.000100" {
		t.Fatalf("unexpected inbox with unread thread: %+v", inbox)
	}
}
