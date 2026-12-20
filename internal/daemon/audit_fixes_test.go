package daemon

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kvkenyon/slack-rex/internal/auth"
	"github.com/kvkenyon/slack-rex/internal/config"
	"github.com/kvkenyon/slack-rex/internal/rpc"
	"github.com/kvkenyon/slack-rex/internal/slack"
	"github.com/kvkenyon/slack-rex/internal/store"
)

func newTestDaemon(t *testing.T, h http.Handler) (*Daemon, *store.Store, config.Paths) {
	t.Helper()
	dir := t.TempDir()
	paths := config.Paths{
		DataDir:         dir,
		DBPath:          filepath.Join(dir, "cache.db"),
		SocketPath:      filepath.Join(dir, "daemon.sock"),
		AgentSocketPath: filepath.Join(dir, "agent.sock"),
		ConfigPath:      filepath.Join(dir, "config.json"),
		FilesDir:        filepath.Join(dir, "files"),
		FallbackKey:     filepath.Join(dir, "credentials.json"),
	}
	if err := paths.EnsureDirs(); err != nil {
		t.Fatalf("EnsureDirs: %v", err)
	}
	st, err := store.Open(paths.DBPath)
	if err != nil {
		t.Fatalf("Open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	_ = st.UpsertWorkspace(store.Workspace{TeamID: "T1", Name: "Acme", UserID: "U1", UserName: "kevin"})
	_ = st.UpsertUsers([]store.User{
		{TeamID: "T1", ID: "U1", Name: "kevin", DisplayName: "Kevin"},
		{TeamID: "T1", ID: "U2", Name: "alice", DisplayName: "Alice"},
	})
	_ = st.UpsertChannels([]store.Channel{
		{TeamID: "T1", ID: "C1", Name: "eng", Kind: "channel"},
		{TeamID: "T1", ID: "D1", Kind: "dm", DMUserID: "U2"},
	})

	if h == nil {
		h = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		})
	}
	cl := slack.NewClient("T1", "xoxc-test", "xoxd-test")
	cl.SetBaseURL("https://mock.slack.test")
	cl.SetHTTPClient(&http.Client{Transport: mockRT{h: h}})

	d := New(paths, config.DefaultConfig(), auth.NewFileStore(paths.FallbackKey), st)
	d.workspaces["T1"] = &workspaceRuntime{
		creds:     auth.WorkspaceCredentials{TeamID: "T1", TeamName: "Acme", UserID: "U1"},
		client:    cl,
		connected: true,
	}
	return d, st, paths
}

func TestOnSlackEventLiveSyncAndSingleThreadReplyCount(t *testing.T) {
	d, st, _ := newTestDaemon(t, nil)

	// Seed a root message authored by self (U1) so U1 participates in the thread.
	if err := st.UpsertMessage(store.Message{
		TeamID:    "T1",
		ChannelID: "C1",
		TS:        "100.1",
		UserID:    "U1",
		Text:      "Thread root",
	}); err != nil {
		t.Fatal(err)
	}

	// 1. Live thread reply from another user must increment reply_count exactly once (not twice).
	d.onSlackEvent(slack.StreamEvent{
		Type:      "message",
		TeamID:    "T1",
		ChannelID: "C1",
		TS:        "100.2",
		UserID:    "U2",
		Message: &store.Message{
			TeamID:    "T1",
			ChannelID: "C1",
			TS:        "100.2",
			ThreadTS:  "100.1",
			UserID:    "U2",
			Text:      "Reply one",
		},
	})

	msgs, err := st.ListMessages("T1", "C1", 10)
	if err != nil || len(msgs) != 1 {
		t.Fatalf("ListMessages: %v len=%d", err, len(msgs))
	}
	if msgs[0].ReplyCount != 1 {
		t.Fatalf("parent reply_count = %d, want 1", msgs[0].ReplyCount)
	}
	if msgs[0].LatestReply != "100.2" {
		t.Fatalf("parent latest_reply = %q, want 100.2", msgs[0].LatestReply)
	}
	threads, err := st.ListUnreadThreads("T1", false)
	if err != nil || len(threads) != 1 || threads[0].UnreadCount != 1 {
		t.Fatalf("expected 1 unread_threads row with unread=1, got %+v err=%v", threads, err)
	}

	// 2. Live channel message from another user increments channel unread_count by 1.
	d.onSlackEvent(slack.StreamEvent{
		Type:      "message",
		TeamID:    "T1",
		ChannelID: "C1",
		TS:        "200.1",
		UserID:    "U2",
		Message: &store.Message{
			TeamID:    "T1",
			ChannelID: "C1",
			TS:        "200.1",
			UserID:    "U2",
			Text:      "Hello channel",
		},
	})

	ch, err := st.ResolveChannel("T1", "C1")
	if err != nil {
		t.Fatal(err)
	}
	if ch.UnreadCount != 1 {
		t.Fatalf("channel unread_count = %d, want 1", ch.UnreadCount)
	}
}

func TestAgentRPCPolicyBlocksMutatingMethods(t *testing.T) {
	d, _, _ := newTestDaemon(t, nil)
	ctx := context.Background()

	// Allowed read + draft methods succeed on agent socket handler.
	if _, err := d.handleAgentRPC(ctx, "status", nil); err != nil {
		t.Fatalf("agent status should be allowed: %v", err)
	}
	rawDraft, _ := json.Marshal(rpc.DraftSetParams{TeamID: "T1", Channel: "C1", Text: "Draft reply", Source: "agent"})
	if _, err := d.handleAgentRPC(ctx, "draft_set", rawDraft); err != nil {
		t.Fatalf("agent draft_set should be allowed: %v", err)
	}

	// Mutating / exfiltration / admin methods must be rejected in the daemon.
	blocked := []string{"send", "edit", "delete", "react", "upload", "download", "config_set", "cloud_sync", "shutdown"}
	for _, m := range blocked {
		if _, err := d.handleAgentRPC(ctx, m, json.RawMessage(`{}`)); err == nil {
			t.Fatalf("expected agent socket to block method %q", m)
		}
	}
}

func TestCloudSyncDirRestriction(t *testing.T) {
	d, _, paths := newTestDaemon(t, nil)
	ctx := context.Background()

	syncDir := filepath.Join(paths.DataDir, "cloud")
	if err := os.MkdirAll(syncDir, 0o700); err != nil {
		t.Fatal(err)
	}
	d.mu.Lock()
	d.cfg.CloudSyncDir = syncDir
	d.mu.Unlock()

	// Push to configured dir succeeds.
	if _, err := d.handleRPC(ctx, "cloud_sync", json.RawMessage(`{"action":"push"}`)); err != nil {
		t.Fatalf("push to configured dir failed: %v", err)
	}

	// Push overriding dir to arbitrary path must fail.
	otherDir := t.TempDir()
	rawPushOther, _ := json.Marshal(map[string]string{"action": "push", "dir": otherDir})
	if _, err := d.handleRPC(ctx, "cloud_sync", rawPushOther); err == nil {
		t.Fatalf("expected push to arbitrary dir to be rejected")
	}

	// Pull from outside configured dir must fail.
	rawPullOther, _ := json.Marshal(map[string]string{"action": "pull", "dir": otherDir})
	if _, err := d.handleRPC(ctx, "cloud_sync", rawPullOther); err == nil {
		t.Fatalf("expected pull from arbitrary dir to be rejected")
	}
}

func TestDownloadCacheKeyedByURLAndRejectsDotDot(t *testing.T) {
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/a":
			_, _ = w.Write([]byte("ALPHA"))
		case "/b":
			_, _ = w.Write([]byte("BETA"))
		default:
			http.NotFound(w, r)
		}
	})
	d, _, paths := newTestDaemon(t, h)
	ctx := context.Background()

	p1, _ := json.Marshal(rpc.DownloadParams{TeamID: "T1", URL: "https://files.slack.com/a", Filename: "same.png"})
	res1Any, err := d.handleRPC(ctx, "download", p1)
	if err != nil {
		t.Fatalf("download /a: %v", err)
	}
	res1 := res1Any.(rpc.DownloadResult)

	p2, _ := json.Marshal(rpc.DownloadParams{TeamID: "T1", URL: "https://files.slack.com/b", Filename: "same.png"})
	res2Any, err := d.handleRPC(ctx, "download", p2)
	if err != nil {
		t.Fatalf("download /b: %v", err)
	}
	res2 := res2Any.(rpc.DownloadResult)

	if res1.Path == res2.Path {
		t.Fatalf("expected distinct cache paths for different URLs, both got %s", res1.Path)
	}
	b1, _ := os.ReadFile(res1.Path)
	b2, _ := os.ReadFile(res2.Path)
	if string(b1) != "ALPHA" || string(b2) != "BETA" {
		t.Fatalf("unexpected cached contents: b1=%q b2=%q", string(b1), string(b2))
	}

	// Filename ".." must never escape FilesDir.
	pDot, _ := json.Marshal(rpc.DownloadParams{TeamID: "T1", URL: "https://files.slack.com/a", Filename: ".."})
	resDotAny, err := d.handleRPC(ctx, "download", pDot)
	if err != nil {
		t.Fatalf("download ..: %v", err)
	}
	resDot := resDotAny.(rpc.DownloadResult)
	if !strings.HasPrefix(filepath.Clean(resDot.Path), filepath.Clean(paths.FilesDir)+string(filepath.Separator)) {
		t.Fatalf("download path %q escaped FilesDir %q", resDot.Path, paths.FilesDir)
	}
}

func TestScheduleMarkReadZeroDelayAndRaceSafety(t *testing.T) {
	var markCalls atomic.Int32
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/conversations.mark" {
			markCalls.Add(1)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
	})
	d, _, _ := newTestDaemon(t, h)

	d.mu.Lock()
	d.cfg.MarkReadDebounceS = 0
	d.mu.Unlock()

	// With MarkReadDebounceS == 0, scheduleMarkRead must flush immediately (< 500ms, not 3s).
	d.scheduleMarkRead("T1", "C1", "100.1", false)
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if markCalls.Load() > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if markCalls.Load() == 0 {
		t.Fatalf("expected immediate mark_read flush when MarkReadDebounceS=0")
	}

	// Concurrent config_set + scheduleMarkRead must be race-free under -race.
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 20; i++ {
			cfg := config.DefaultConfig()
			cfg.MarkReadDebounceS = i % 3
			raw, _ := json.Marshal(cfg)
			_, _ = d.handleRPC(context.Background(), "config_set", raw)
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 20; i++ {
			d.scheduleMarkRead("T1", "C1", "100.2", false)
		}
	}()
	wg.Wait()
}
