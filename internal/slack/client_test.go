package slack

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type handlerRoundTripper struct {
	h http.Handler
}

func (rt handlerRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	rec := httptest.NewRecorder()
	rt.h.ServeHTTP(rec, req)
	return rec.Result(), nil
}

func TestClientEndpointsAndAuthHeaders(t *testing.T) {
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/upload-target" {
			w.WriteHeader(http.StatusOK)
			return
		}
		if got := r.Header.Get("Authorization"); got != "Bearer xoxc-test" {
			t.Errorf("unexpected Authorization: %q", got)
		}
		if got := r.Header.Get("Cookie"); !strings.Contains(got, "d=xoxd-cookie") {
			t.Errorf("unexpected Cookie: %q", got)
		}
		switch r.URL.Path {
		case "/auth.test":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true, "team_id": "T1", "team": "Acme", "user_id": "U1", "user": "kevin",
			})
		case "/client.counts":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":       true,
				"channels": []map[string]any{{"id": "C1", "has_unreads": true, "mention_count": 2, "latest": "1700.1"}},
				"ims":      []map[string]any{{"id": "D1", "dm_count": 1, "latest": "1700.2"}},
			})
		case "/chat.postMessage":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true, "channel": "C1", "ts": "1700.5",
				"message": map[string]any{"ts": "1700.5", "text": "hello rex", "user": "U1"},
			})
		case "/files.getUploadURLExternal":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true, "upload_url": "https://mock.slack.test/upload-target", "file_id": "F999",
			})
		case "/files.completeUploadExternal":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case "/client.getWebSocketURL":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "primary_websocket_url": "wss://wss-primary.slack.com/link/"})
		case "/expired":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": "invalid_auth"})
		default:
			http.NotFound(w, r)
		}
	})

	cl := NewClient("T1", "xoxc-test", "xoxd-cookie")
	cl.SetBaseURL("https://mock.slack.test")
	cl.SetHTTPClient(&http.Client{Transport: handlerRoundTripper{h: h}})
	cl.minGap = 0

	ctx := context.Background()
	authInfo, err := cl.AuthTest(ctx)
	if err != nil || authInfo.TeamID != "T1" || authInfo.UserID != "U1" {
		t.Fatalf("AuthTest: %+v err=%v", authInfo, err)
	}

	counts, err := cl.ClientCounts(ctx)
	if err != nil || len(counts.Channels) != 1 || counts.Channels[0].MentionCount != 2 || len(counts.IMs) != 1 {
		t.Fatalf("ClientCounts: %+v err=%v", counts, err)
	}

	msg, err := cl.PostMessage(ctx, "C1", "hello rex", "", false)
	if err != nil || msg.TS != "1700.5" {
		t.Fatalf("PostMessage: %+v err=%v", msg, err)
	}

	tmp := filepath.Join(t.TempDir(), "note.txt")
	_ = os.WriteFile(tmp, []byte("attachment"), 0o600)
	fid, err := cl.UploadFile(ctx, "C1", "", tmp, "see attached")
	if err != nil || fid != "F999" {
		t.Fatalf("UploadFile: fid=%q err=%v", fid, err)
	}

	wsURL, err := cl.GetWebSocketURL(ctx)
	if err != nil || !strings.Contains(wsURL, "wss://wss-primary.slack.com/link/") || !strings.Contains(wsURL, "token=xoxc-test") {
		t.Fatalf("GetWebSocketURL: %q err=%v", wsURL, err)
	}

	err = cl.postForm(ctx, "expired", nil, nil)
	if !errors.Is(err, ErrAuthExpired) {
		t.Fatalf("expected ErrAuthExpired, got %v", err)
	}
}

func TestBotAvatarExtractionAndDownloadAuthScoping(t *testing.T) {
	// Bot profile icon extraction.
	var botRaw rawMessage
	if err := json.Unmarshal([]byte(`{
		"ts": "1700.1",
		"bot_id": "B1",
		"text": "PR opened",
		"bot_profile": {
			"name": "GitHub",
			"icons": {"image_72": "https://avatars.slack-edge.com/github_72.png"}
		}
	}`), &botRaw); err != nil {
		t.Fatalf("unmarshal botRaw: %v", err)
	}
	botMsg := convertRawMessage("T1", "C1", botRaw)
	if botMsg.Username != "GitHub" || botMsg.AvatarURL != "https://avatars.slack-edge.com/github_72.png" {
		t.Fatalf("unexpected botMsg: %+v", botMsg)
	}

	// Message-level icons override bot_profile.icons.
	var hookRaw rawMessage
	if err := json.Unmarshal([]byte(`{
		"ts": "1700.2",
		"username": "DeployBot",
		"icons": {"image_64": "https://avatars.slack-edge.com/deploy_64.png"},
		"bot_profile": {"icons": {"image_72": "https://avatars.slack-edge.com/fallback_72.png"}}
	}`), &hookRaw); err != nil {
		t.Fatalf("unmarshal hookRaw: %v", err)
	}
	hookMsg := convertRawMessage("T1", "C1", hookRaw)
	if hookMsg.AvatarURL != "https://avatars.slack-edge.com/deploy_64.png" {
		t.Fatalf("expected message-level icon override, got %q", hookMsg.AvatarURL)
	}

	// DownloadFile must only send Slack credentials to *.slack.com hosts.
	var seenAuth map[string]bool = make(map[string]bool)
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenAuth[r.Host] = r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != ""
		_, _ = w.Write([]byte("ok"))
	})
	cl := NewClient("T1", "xoxc-secret", "xoxd-secret")
	cl.SetHTTPClient(&http.Client{Transport: handlerRoundTripper{h: h}})

	dir := t.TempDir()
	if err := cl.DownloadFile(context.Background(), "https://files.slack.com/files-pri/T1/img.png", filepath.Join(dir, "pri.png")); err != nil {
		t.Fatalf("DownloadFile slack.com: %v", err)
	}
	if err := cl.DownloadFile(context.Background(), "https://avatars.slack-edge.com/avatar.png", filepath.Join(dir, "av.png")); err != nil {
		t.Fatalf("DownloadFile cdn: %v", err)
	}
	if !seenAuth["files.slack.com"] {
		t.Fatalf("expected auth headers for files.slack.com")
	}
	if seenAuth["avatars.slack-edge.com"] {
		t.Fatalf("must NOT send Slack auth headers to external CDN avatars.slack-edge.com")
	}
}

func TestExternalUserProfileAndGetUserInfo(t *testing.T) {
	// External Slack Connect message with inline user_profile.
	var extRaw rawMessage
	if err := json.Unmarshal([]byte(`{
		"ts": "1700.3",
		"user": "U09EXTUSER",
		"text": "Hello from partner workspace",
		"user_profile": {
			"display_name": "Jordan Partner",
			"real_name": "Jordan Lee",
			"image_72": "https://avatars.slack-edge.com/jordan_72.png"
		}
	}`), &extRaw); err != nil {
		t.Fatalf("unmarshal extRaw: %v", err)
	}
	extMsg := convertRawMessage("T1", "C1", extRaw)
	if extMsg.Username != "Jordan Partner" || extMsg.AvatarURL != "https://avatars.slack-edge.com/jordan_72.png" {
		t.Fatalf("unexpected extMsg: %+v", extMsg)
	}

	// users.info lookup for external user.
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/users.info" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"user": map[string]any{
					"id":        "W09EXT999",
					"name":      "sam.ext",
					"real_name": "Sam External",
					"profile": map[string]any{
						"display_name": "Sam (Partner)",
						"image_72":     "https://avatars.slack-edge.com/sam_72.png",
					},
				},
			})
			return
		}
		http.NotFound(w, r)
	})
	cl := NewClient("T1", "xoxc-test", "xoxd-cookie")
	cl.SetBaseURL("https://mock.slack.test")
	cl.SetHTTPClient(&http.Client{Transport: handlerRoundTripper{h: h}})
	cl.minGap = 0

	u, err := cl.GetUserInfo(context.Background(), "W09EXT999")
	if err != nil {
		t.Fatalf("GetUserInfo: %v", err)
	}
	if u.TeamID != "T1" || u.ID != "W09EXT999" || u.DisplayName != "Sam (Partner)" || u.AvatarURL != "https://avatars.slack-edge.com/sam_72.png" {
		t.Fatalf("unexpected GetUserInfo user: %+v", u)
	}
}
