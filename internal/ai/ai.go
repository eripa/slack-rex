package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/kvkenyon/slack-rex/internal/store"
)

// Provider generates text completions for in-TUI summarization, catch-up briefings, and draft replies.
type Provider interface {
	Name() string
	Model() string
	Complete(ctx context.Context, systemPrompt, userPrompt string) (string, error)
}

// Config selects an AI backend and optional model/endpoint override.
type Config struct {
	Provider   string       // "auto" | "claude-cli" | "ollama" | "anthropic" | "openai" | "gemini" | "off"
	Model      string       // optional model override
	BaseURL    string       // optional base URL override (tests / custom host)
	HTTPClient *http.Client // optional HTTP client override (for unit tests)
}

// DigestEntry bundles an unread inbox item with its recent messages for Catch-Up briefings.
type DigestEntry struct {
	Inbox    store.InboxItem `json:"inbox"`
	Messages []store.Message `json:"messages"`
}

// Resolve detects and returns an available AI Provider according to cfg.
func Resolve(ctx context.Context, cfg Config) (Provider, string) {
	mode := strings.ToLower(strings.TrimSpace(cfg.Provider))
	if mode == "" {
		mode = "auto"
	}
	switch mode {
	case "off", "none", "disabled":
		return nil, "AI Copilot is disabled in Settings (,)"
	case "anthropic":
		key := strings.TrimSpace(os.Getenv("ANTHROPIC_API_KEY"))
		if key == "" {
			return nil, "Set ANTHROPIC_API_KEY for Anthropic AI Copilot"
		}
		return newAnthropic(key, cfg.Model, cfg.BaseURL, cfg.HTTPClient), ""
	case "openai":
		key := strings.TrimSpace(os.Getenv("OPENAI_API_KEY"))
		if key == "" {
			return nil, "Set OPENAI_API_KEY for OpenAI AI Copilot"
		}
		return newOpenAI(key, cfg.Model, cfg.BaseURL, cfg.HTTPClient), ""
	case "gemini":
		key := geminiKey()
		if key == "" {
			return nil, "Set GEMINI_API_KEY for Gemini AI Copilot"
		}
		return newGemini(key, cfg.Model, cfg.BaseURL, cfg.HTTPClient), ""
	case "ollama":
		p, err := detectOllamaChat(ctx, cfg.BaseURL, cfg.Model, cfg.HTTPClient)
		if err != nil {
			return nil, fmt.Sprintf("Ollama unavailable (%v) — run `ollama pull llama3.2`", err)
		}
		return p, ""
	case "claude-cli", "claude":
		p, err := detectClaudeCLI(cfg.Model)
		if err != nil {
			return nil, "Claude CLI (`claude`) not found in PATH"
		}
		return p, ""
	default: // "auto"
		if key := strings.TrimSpace(os.Getenv("ANTHROPIC_API_KEY")); key != "" {
			return newAnthropic(key, cfg.Model, cfg.BaseURL, cfg.HTTPClient), ""
		}
		if key := strings.TrimSpace(os.Getenv("OPENAI_API_KEY")); key != "" {
			return newOpenAI(key, cfg.Model, cfg.BaseURL, cfg.HTTPClient), ""
		}
		if key := geminiKey(); key != "" {
			return newGemini(key, cfg.Model, cfg.BaseURL, cfg.HTTPClient), ""
		}
		if p, err := detectOllamaChat(ctx, cfg.BaseURL, cfg.Model, cfg.HTTPClient); err == nil {
			return p, ""
		}
		if p, err := detectClaudeCLI(cfg.Model); err == nil {
			return p, ""
		}
		return nil, "No AI backend detected — set ANTHROPIC_API_KEY / OPENAI_API_KEY / GEMINI_API_KEY, run Ollama, or install Claude Code (`claude`)"
	}
}

func geminiKey() string {
	if k := strings.TrimSpace(os.Getenv("GEMINI_API_KEY")); k != "" {
		return k
	}
	return strings.TrimSpace(os.Getenv("GOOGLE_API_KEY"))
}

// --- Prompt Builders ---

func formatTranscript(msgs []store.Message, maxMsgs, maxChars int) string {
	if len(msgs) > maxMsgs {
		msgs = msgs[len(msgs)-maxMsgs:]
	}
	var sb strings.Builder
	for _, m := range msgs {
		txt := strings.TrimSpace(m.Text)
		if txt == "" && len(m.Files) > 0 {
			txt = "[attached " + m.Files[0].Name + "]"
		}
		if txt == "" {
			continue
		}
		author := m.AuthorName
		if author == "" {
			author = m.Username
		}
		if author == "" {
			author = m.UserID
		}
		if author == "" {
			author = "Someone"
		}
		line := fmt.Sprintf("%s: %s\n", author, txt)
		if sb.Len()+len(line) > maxChars {
			break
		}
		sb.WriteString(line)
	}
	return strings.TrimSpace(sb.String())
}

// BuildSummarizePrompt creates prompts to summarize a channel or thread concisely.
func BuildSummarizePrompt(channelName string, isThread bool, msgs []store.Message, selfName string) (string, string) {
	scope := "Slack channel " + channelName
	if isThread {
		scope = "Slack thread in " + channelName
	}
	sys := "You are a concise, sharp Slack assistant embedded in a terminal client. All relevant Slack messages are already provided inline below — never mention missing tools, Slack access, MCP, or limitations. Respond in clean plain text with short bullet points (no markdown tables or code fences)."
	var user strings.Builder
	fmt.Fprintf(&user, "Summarize this %s", scope)
	if selfName != "" {
		fmt.Fprintf(&user, " for %s", selfName)
	}
	user.WriteString(".\nFormat:\n• TL;DR (1-2 sentences)\n• Key points & decisions (2-4 bullets)\n• Action items / questions for me (if any)\n\nTranscript:\n")
	user.WriteString(formatTranscript(msgs, 50, 12000))
	return sys, user.String()
}

// BuildDraftReplyPrompt creates prompts to draft a natural, ready-to-send Slack reply.
func BuildDraftReplyPrompt(channelName string, isThread bool, msgs []store.Message, selfName, instruction string) (string, string) {
	scope := "channel " + channelName
	if isThread {
		scope = "thread in " + channelName
	}
	sys := "You draft concise, natural Slack replies for a software engineer. All relevant Slack messages are already provided inline below — NEVER mention missing tools, Slack search, MCP, or inability to read anything. Output ONLY the exact raw Slack message text to send: no preamble, no 'Here is a draft:', no surrounding quotation marks, no explanations."
	var user strings.Builder
	fmt.Fprintf(&user, "Draft a brief, natural reply in %s", scope)
	if selfName != "" {
		fmt.Fprintf(&user, " as %s", selfName)
	}
	if strings.TrimSpace(instruction) != "" {
		fmt.Fprintf(&user, ".\nGuidance from user: %s", strings.TrimSpace(instruction))
	}
	user.WriteString(".\n\nRecent messages:\n")
	user.WriteString(formatTranscript(msgs, 25, 8000))
	return sys, user.String()
}

// CleanDraftReply strips accidental LLM preambles or outer quotes from a drafted Slack message.
func CleanDraftReply(raw string) string {
	s := strings.TrimSpace(raw)
	// Strip common single-line preambles like "Here's a suggested reply:\n..."
	lines := strings.Split(s, "\n")
	if len(lines) >= 2 {
		firstLow := strings.ToLower(strings.TrimSpace(lines[0]))
		if strings.HasSuffix(firstLow, ":") && (strings.Contains(firstLow, "draft") || strings.Contains(firstLow, "reply") || strings.Contains(firstLow, "message") || strings.Contains(firstLow, "response")) {
			s = strings.TrimSpace(strings.Join(lines[1:], "\n"))
		}
	}
	// Strip matching outer quotation marks if the entire draft is wrapped in quotes.
	if len(s) >= 2 && ((s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'')) {
		s = strings.TrimSpace(s[1 : len(s)-1])
	}
	return s
}

// BuildAskPrompt creates prompts to answer an ad-hoc question about the active channel or thread.
func BuildAskPrompt(channelName string, isThread bool, msgs []store.Message, selfName, question string) (string, string) {
	scope := "Slack channel " + channelName
	if isThread {
		scope = "Slack thread in " + channelName
	}
	sys := "You are a concise, sharp Slack assistant embedded in a terminal client. All relevant Slack messages are already provided inline below — never mention missing tools, Slack access, MCP, or limitations. Answer the user's question directly in clean plain text (no markdown tables). Be brief and cite speakers when relevant."
	var user strings.Builder
	fmt.Fprintf(&user, "Question about %s", scope)
	if selfName != "" {
		fmt.Fprintf(&user, " (from %s)", selfName)
	}
	fmt.Fprintf(&user, ": %s\n\nRecent messages:\n", strings.TrimSpace(question))
	user.WriteString(formatTranscript(msgs, 50, 12000))
	return sys, user.String()
}

// BuildCatchupPrompt creates prompts for an executive briefing across all unread inbox items.
func BuildCatchupPrompt(entries []DigestEntry, selfName string) (string, string) {
	sys := "You are a concise executive assistant embedded in a Slack terminal client. All unread Slack messages are already provided inline below — never mention missing tools, Slack access, or limitations. Produce a scannable catch-up briefing in plain text bullets (no tables). Prioritize what actually needs a response."
	var user strings.Builder
	user.WriteString("Catch me up on my unread Slack inbox")
	if selfName != "" {
		fmt.Fprintf(&user, " (I am %s)", selfName)
	}
	user.WriteString(".\nGroup into:\n1. Needs Your Reply (mentions, DMs, direct questions)\n2. Active Threads\n3. FYI / Channels\n\nUnread conversations:\n")
	budget := 14000
	for _, e := range entries {
		header := fmt.Sprintf("\n=== %s (%s, %d unread, %d mentions) ===\n", e.Inbox.ChannelName, e.Inbox.Priority, e.Inbox.UnreadCount, e.Inbox.MentionCount)
		body := formatTranscript(e.Messages, 8, 1200)
		if body == "" && e.Inbox.Preview != "" {
			body = e.Inbox.Preview
		}
		chunk := header + body + "\n"
		if user.Len()+len(chunk) > budget {
			break
		}
		user.WriteString(chunk)
	}
	return sys, user.String()
}

// --- Anthropic Provider ---

type anthropicProvider struct {
	apiKey  string
	model   string
	baseURL string
	client  *http.Client
}

func newAnthropic(apiKey, model, baseURL string, hc *http.Client) *anthropicProvider {
	if model == "" {
		model = "claude-sonnet-4-20250514"
	}
	if baseURL == "" {
		baseURL = "https://api.anthropic.com/v1"
	}
	if hc == nil {
		hc = &http.Client{Timeout: 45 * time.Second}
	}
	return &anthropicProvider{apiKey: apiKey, model: model, baseURL: strings.TrimRight(baseURL, "/"), client: hc}
}

func (p *anthropicProvider) Name() string  { return "anthropic" }
func (p *anthropicProvider) Model() string { return p.model }

func (p *anthropicProvider) Complete(ctx context.Context, systemPrompt, userPrompt string) (string, error) {
	payload, _ := json.Marshal(map[string]any{
		"model":      p.model,
		"max_tokens": 1024,
		"system":     systemPrompt,
		"messages": []map[string]string{
			{"role": "user", "content": userPrompt},
		},
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.baseURL+"/messages", bytes.NewReader(payload))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-api-key", p.apiKey)
	req.Header.Set("anthropic-version", "2023-06-01")
	resp, err := p.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 400 {
		return "", fmt.Errorf("anthropic HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var out struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return "", err
	}
	var parts []string
	for _, c := range out.Content {
		if c.Text != "" {
			parts = append(parts, c.Text)
		}
	}
	return strings.TrimSpace(strings.Join(parts, "\n")), nil
}

// --- OpenAI Provider ---

type openaiProvider struct {
	apiKey  string
	model   string
	baseURL string
	client  *http.Client
}

func newOpenAI(apiKey, model, baseURL string, hc *http.Client) *openaiProvider {
	if model == "" {
		model = "gpt-4o-mini"
	}
	if baseURL == "" {
		baseURL = "https://api.openai.com/v1"
	}
	if hc == nil {
		hc = &http.Client{Timeout: 45 * time.Second}
	}
	return &openaiProvider{apiKey: apiKey, model: model, baseURL: strings.TrimRight(baseURL, "/"), client: hc}
}

func (p *openaiProvider) Name() string  { return "openai" }
func (p *openaiProvider) Model() string { return p.model }

func (p *openaiProvider) Complete(ctx context.Context, systemPrompt, userPrompt string) (string, error) {
	payload, _ := json.Marshal(map[string]any{
		"model": p.model,
		"messages": []map[string]string{
			{"role": "system", "content": systemPrompt},
			{"role": "user", "content": userPrompt},
		},
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.baseURL+"/chat/completions", bytes.NewReader(payload))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+p.apiKey)
	resp, err := p.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 400 {
		return "", fmt.Errorf("openai HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var out struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return "", err
	}
	if len(out.Choices) == 0 {
		return "", errors.New("openai returned no choices")
	}
	return strings.TrimSpace(out.Choices[0].Message.Content), nil
}

// --- Gemini Provider ---

type geminiProvider struct {
	apiKey  string
	model   string
	baseURL string
	client  *http.Client
}

func newGemini(apiKey, model, baseURL string, hc *http.Client) *geminiProvider {
	if model == "" {
		model = "gemini-2.5-flash"
	}
	if baseURL == "" {
		baseURL = "https://generativelanguage.googleapis.com/v1beta"
	}
	if hc == nil {
		hc = &http.Client{Timeout: 45 * time.Second}
	}
	return &geminiProvider{apiKey: apiKey, model: strings.TrimPrefix(model, "models/"), baseURL: strings.TrimRight(baseURL, "/"), client: hc}
}

func (p *geminiProvider) Name() string  { return "gemini" }
func (p *geminiProvider) Model() string { return p.model }

func (p *geminiProvider) Complete(ctx context.Context, systemPrompt, userPrompt string) (string, error) {
	payload, _ := json.Marshal(map[string]any{
		"systemInstruction": map[string]any{
			"parts": []map[string]string{{"text": systemPrompt}},
		},
		"contents": []map[string]any{
			{"role": "user", "parts": []map[string]string{{"text": userPrompt}}},
		},
	})
	endpoint := fmt.Sprintf("%s/models/%s:generateContent?key=%s", p.baseURL, p.model, p.apiKey)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := p.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 400 {
		return "", fmt.Errorf("gemini HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var out struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return "", err
	}
	if len(out.Candidates) == 0 {
		return "", errors.New("gemini returned no candidates")
	}
	var parts []string
	for _, pt := range out.Candidates[0].Content.Parts {
		if pt.Text != "" {
			parts = append(parts, pt.Text)
		}
	}
	return strings.TrimSpace(strings.Join(parts, "\n")), nil
}

// --- Ollama Local Chat Provider ---

type ollamaChatProvider struct {
	baseURL string
	model   string
	client  *http.Client
}

func detectOllamaChat(ctx context.Context, baseURL, modelOverride string, hc *http.Client) (*ollamaChatProvider, error) {
	if baseURL == "" {
		baseURL = strings.TrimSpace(os.Getenv("OLLAMA_HOST"))
	}
	if baseURL == "" {
		baseURL = "http://127.0.0.1:11434"
	}
	baseURL = strings.TrimRight(baseURL, "/")
	if !strings.HasPrefix(baseURL, "http://") && !strings.HasPrefix(baseURL, "https://") {
		baseURL = "http://" + baseURL
	}
	probeClient := hc
	if probeClient == nil {
		probeClient = http.DefaultClient
	}
	chatClient := hc
	if chatClient == nil {
		chatClient = &http.Client{Timeout: 60 * time.Second}
	}

	pctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(pctx, http.MethodGet, baseURL+"/api/tags", nil)
	if err != nil {
		return nil, err
	}
	resp, err := probeClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var tags struct {
		Models []struct {
			Name string `json:"name"`
		} `json:"models"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&tags); err != nil {
		return nil, err
	}
	if modelOverride != "" {
		return &ollamaChatProvider{baseURL: baseURL, model: modelOverride, client: chatClient}, nil
	}
	for _, m := range tags.Models {
		low := strings.ToLower(m.Name)
		if strings.Contains(low, "embed") || strings.Contains(low, "minilm") || strings.Contains(low, "bge") {
			continue
		}
		return &ollamaChatProvider{baseURL: baseURL, model: m.Name, client: chatClient}, nil
	}
	return nil, errors.New("no chat model installed")
}

func (p *ollamaChatProvider) Name() string  { return "ollama" }
func (p *ollamaChatProvider) Model() string { return p.model }

func (p *ollamaChatProvider) Complete(ctx context.Context, systemPrompt, userPrompt string) (string, error) {
	payload, _ := json.Marshal(map[string]any{
		"model":  p.model,
		"stream": false,
		"messages": []map[string]string{
			{"role": "system", "content": systemPrompt},
			{"role": "user", "content": userPrompt},
		},
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.baseURL+"/api/chat", bytes.NewReader(payload))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := p.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 400 {
		return "", fmt.Errorf("ollama chat HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var out struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return "", err
	}
	return strings.TrimSpace(out.Message.Content), nil
}

// --- Claude Code Local CLI Provider (zero API key required if already signed in!) ---

type claudeCLIProvider struct {
	bin   string
	model string
}

func detectClaudeCLI(modelOverride string) (*claudeCLIProvider, error) {
	if bin, err := exec.LookPath("claude"); err == nil {
		return &claudeCLIProvider{bin: bin, model: modelOverride}, nil
	}
	// Check common user/Homebrew install locations (macOS GUI apps like Rex have a minimal PATH).
	var candidates []string
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		candidates = append(candidates,
			filepath.Join(home, ".local", "bin", "claude"),
			filepath.Join(home, ".claude", "local", "claude"),
			filepath.Join(home, ".npm-global", "bin", "claude"),
			filepath.Join(home, ".volta", "bin", "claude"),
		)
	}
	candidates = append(candidates,
		"/opt/homebrew/bin/claude",
		"/usr/local/bin/claude",
	)
	for _, c := range candidates {
		if info, err := os.Stat(c); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
			return &claudeCLIProvider{bin: c, model: modelOverride}, nil
		}
	}
	return nil, errors.New("claude CLI not found in PATH or ~/.local/bin/claude")
}

func (p *claudeCLIProvider) Name() string { return "claude-cli" }
func (p *claudeCLIProvider) Model() string {
	if p.model != "" {
		return p.model
	}
	return "haiku"
}

func (p *claudeCLIProvider) Complete(ctx context.Context, systemPrompt, userPrompt string) (string, error) {
	model := p.model
	if model == "" {
		model = "haiku"
	}
	args := []string{
		"-p",
		"--no-session-persistence",
		"--disable-slash-commands",
		"--tools", "",
		"--model", model,
		"--output-format", "text",
	}
	if systemPrompt != "" {
		// Replace Claude Code's built-in coding-agent system prompt so it never apologizes about missing tools.
		args = append(args, "--system-prompt", systemPrompt)
	}
	cmd := exec.CommandContext(ctx, p.bin, args...)
	// Run from temp dir so Claude CLI doesn't scan unrelated repo instructions/hooks.
	cmd.Dir = os.TempDir()
	cmd.Stdin = strings.NewReader(userPrompt)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("claude cli: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}
