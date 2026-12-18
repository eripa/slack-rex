package ai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kvkenyon/slack-rex/internal/store"
)

type handlerRT struct{ h http.Handler }

func (rt handlerRT) RoundTrip(req *http.Request) (*http.Response, error) {
	rec := httptest.NewRecorder()
	rt.h.ServeHTTP(rec, req)
	return rec.Result(), nil
}

func TestAIProvidersAndPrompts(t *testing.T) {
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/messages":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"content": []map[string]string{{"type": "text", "text": "Anthropic summary"}},
			})
		case r.URL.Path == "/chat/completions":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{{"message": map[string]string{"content": "OpenAI reply"}}},
			})
		case strings.HasSuffix(r.URL.Path, ":generateContent"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"candidates": []map[string]any{{"content": map[string]any{"parts": []map[string]string{{"text": "Gemini briefing"}}}}},
			})
		case r.URL.Path == "/api/tags":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"models": []map[string]string{{"name": "nomic-embed-text:latest"}, {"name": "llama3.2:latest"}},
			})
		case r.URL.Path == "/api/chat":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"message": map[string]string{"content": "Ollama local answer"},
			})
		default:
			http.NotFound(w, r)
		}
	})
	hc := &http.Client{Transport: handlerRT{h: h}}
	ctx := context.Background()

	// Anthropic
	t.Setenv("ANTHROPIC_API_KEY", "sk-ant-test")
	ap, reason := Resolve(ctx, Config{Provider: "anthropic", BaseURL: "http://mock.ant", HTTPClient: hc})
	if ap == nil || reason != "" {
		t.Fatalf("anthropic resolve: %s", reason)
	}
	if out, err := ap.Complete(ctx, "sys", "usr"); err != nil || out != "Anthropic summary" {
		t.Fatalf("anthropic Complete: %q err=%v", out, err)
	}

	// OpenAI
	t.Setenv("OPENAI_API_KEY", "sk-oai-test")
	op, _ := Resolve(ctx, Config{Provider: "openai", BaseURL: "http://mock.oai", HTTPClient: hc})
	if out, err := op.Complete(ctx, "sys", "usr"); err != nil || out != "OpenAI reply" {
		t.Fatalf("openai Complete: %q err=%v", out, err)
	}

	// Gemini
	t.Setenv("GEMINI_API_KEY", "gm-test")
	gp, _ := Resolve(ctx, Config{Provider: "gemini", BaseURL: "http://mock.gem", HTTPClient: hc})
	if out, err := gp.Complete(ctx, "sys", "usr"); err != nil || out != "Gemini briefing" {
		t.Fatalf("gemini Complete: %q err=%v", out, err)
	}

	// Ollama skips embed-only models and picks llama3.2:latest!
	olp, reason := Resolve(ctx, Config{Provider: "ollama", BaseURL: "http://mock.ol", HTTPClient: hc})
	if olp == nil || olp.Model() != "llama3.2:latest" {
		t.Fatalf("expected ollama llama3.2:latest, got %+v (%s)", olp, reason)
	}
	if out, err := olp.Complete(ctx, "sys", "usr"); err != nil || out != "Ollama local answer" {
		t.Fatalf("ollama Complete: %q err=%v", out, err)
	}

	// Prompt builders produce clean context.
	msgs := []store.Message{{AuthorName: "Alice", Text: "Can we deploy v0.4 today?"}}
	sys, usr := BuildDraftReplyPrompt("#engineering", true, msgs, "Kevin", "say yes after lunch")
	if !strings.Contains(sys, "ONLY the exact raw Slack message") || !strings.Contains(usr, "say yes after lunch") {
		t.Fatalf("unexpected draft prompt: sys=%q usr=%q", sys, usr)
	}
	if got := CleanDraftReply("Here's a suggested reply:\n\"Yep, shipping right after lunch!\""); got != "Yep, shipping right after lunch!" {
		t.Fatalf("unexpected CleanDraftReply: %q", got)
	}
}
