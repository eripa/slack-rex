package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/kvkenyon/slack-rex/internal/rpc"
	"github.com/kvkenyon/slack-rex/internal/store"
)

type mockCaller struct {
	calls []string
}

func (m *mockCaller) Call(_ context.Context, method string, params any, result any) error {
	m.calls = append(m.calls, method)
	var payload any
	switch method {
	case "status":
		payload = rpc.StatusResult{Version: "v0.3.0", Unread: 2}
	case "search_v2":
		payload = rpc.SearchResult{
			Mode: "hybrid",
			Results: []store.Message{
				{TeamID: "T1", ChannelID: "C1", ChannelName: "#engineering", TS: "1700001000.000100", AuthorName: "Alice", Text: "Deploy ready"},
			},
		}
	case "draft_set":
		p := params.(rpc.DraftSetParams)
		payload = store.Draft{ID: 1, ChannelID: p.Channel, Text: p.Text, Source: p.Source}
	case "inbox":
		payload = []store.InboxItem{{ChannelID: "C1", ChannelName: "#engineering", UnreadCount: 2, Priority: "unread"}}
	default:
		payload = map[string]bool{"ok": true}
	}
	if result != nil {
		b, _ := json.Marshal(payload)
		_ = json.Unmarshal(b, result)
	}
	return nil
}

func TestMCPInitializeToolsAndSafeDrafting(t *testing.T) {
	mc := &mockCaller{}
	srv := NewServer(mc, Options{AllowSend: false})

	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"slack_search","arguments":{"query":"deploy","mode":"hybrid"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"slack_stage_draft","arguments":{"channel":"#engineering","text":"LGTM!"}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"slack_send","arguments":{"channel":"#engineering","text":"sneaky"}}}`,
		`{"jsonrpc":"2.0","id":6,"method":"resources/read","params":{"uri":"slack://inbox"}}`,
	}, "\n") + "\n"

	var out bytes.Buffer
	if err := srv.ServeStdio(context.Background(), strings.NewReader(input), &out); err != nil {
		t.Fatalf("ServeStdio: %v", err)
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 6 {
		t.Fatalf("expected 6 JSON-RPC responses (notification omitted), got %d:\n%s", len(lines), out.String())
	}

	// Tools list must NOT include slack_send when AllowSend=false.
	if strings.Contains(lines[1], `"slack_send"`) {
		t.Fatalf("slack_send must not be listed when AllowSend=false: %s", lines[1])
	}
	if !strings.Contains(lines[1], `"slack_stage_draft"`) || !strings.Contains(lines[1], `"slack_search"`) {
		t.Fatalf("missing expected tools in tools/list: %s", lines[1])
	}
	// Search result returned cleanly.
	if !strings.Contains(lines[2], "Deploy ready") {
		t.Fatalf("expected search result in response 3: %s", lines[2])
	}
	// Draft staged cleanly.
	if !strings.Contains(lines[3], `"staged": true`) && !strings.Contains(lines[3], `\"staged\": true`) {
		t.Fatalf("expected staged draft response 4: %s", lines[3])
	}
	// Direct send blocked safely.
	if !strings.Contains(lines[4], `"isError":true`) {
		t.Fatalf("expected slack_send to be rejected safely when AllowSend=false: %s", lines[4])
	}
	// Resource read returns inbox JSON.
	if !strings.Contains(lines[5], "slack://inbox") || !strings.Contains(lines[5], "#engineering") {
		t.Fatalf("expected slack://inbox resource content: %s", lines[5])
	}
}
