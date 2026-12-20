package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/kvkenyon/slack-rex/internal/store"
)

type sanitizeCaller struct {
	inbox []store.InboxItem
	err   error
}

func (s sanitizeCaller) Call(_ context.Context, method string, params any, result any) error {
	if s.err != nil {
		return s.err
	}
	var payload any = map[string]any{}
	switch method {
	case "inbox":
		payload = s.inbox
	case "draft_list":
		payload = []store.Draft{}
	}
	if result != nil {
		b, _ := json.Marshal(payload)
		_ = json.Unmarshal(b, result)
	}
	return nil
}

func TestMCPTextContentSanitizesControlBytes(t *testing.T) {
	t.Parallel()
	caller := sanitizeCaller{inbox: []store.InboxItem{{
		ChannelID:   "C1",
		ChannelName: "#eng\u009b2J",
		Author:      "alice\x7f",
		Preview:     "hi\x1b]52;c;WA==\x07",
	}}}
	srv := NewServer(caller, Options{})
	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"slack_inbox","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"resources/read","params":{"uri":"slack://inbox"}}`,
		`{"jsonrpc":"2.0","id":3,"method":"resources/read","params":{"uri":"slack://bad\u009b"}}`,
	}, "\n") + "\n"

	var out bytes.Buffer
	if err := srv.ServeStdio(context.Background(), strings.NewReader(input), &out); err != nil {
		t.Fatalf("ServeStdio: %v", err)
	}

	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		var resp struct {
			Result struct {
				Content []struct {
					Text string `json:"text"`
				} `json:"content"`
			} `json:"result"`
			Error *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal([]byte(line), &resp); err != nil {
			t.Fatalf("invalid JSON-RPC response %q: %v", line, err)
		}
		for _, c := range resp.Result.Content {
			assertNoRawControl(t, c.Text)
			trimmed := strings.TrimSpace(c.Text)
			if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
				if !json.Valid([]byte(c.Text)) {
					t.Fatalf("sanitized JSON content is invalid: %q", c.Text)
				}
			}
		}
		if resp.Error != nil {
			assertNoRawControl(t, resp.Error.Message)
		}
	}

	errSrv := NewServer(sanitizeCaller{err: fmt.Errorf("boom \x1b]52;c;WA==\x07 \u009b2J")}, Options{})
	var errOut bytes.Buffer
	if err := errSrv.ServeStdio(context.Background(), strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"slack_inbox","arguments":{}}}`+"\n"), &errOut); err != nil {
		t.Fatalf("ServeStdio error path: %v", err)
	}
	var resp struct {
		Result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(errOut.Bytes()), &resp); err != nil {
		t.Fatalf("invalid error response %q: %v", errOut.String(), err)
	}
	if len(resp.Result.Content) != 1 {
		t.Fatalf("expected one content entry, got %+v", resp)
	}
	assertNoRawControl(t, resp.Result.Content[0].Text)
}

func assertNoRawControl(t *testing.T, s string) {
	t.Helper()
	for _, bad := range []string{"\x00", "\x07", "\x1b", "\x7f", "\u009b"} {
		if strings.Contains(s, bad) {
			t.Fatalf("text content contains raw control %q: %q", bad, s)
		}
	}
}
