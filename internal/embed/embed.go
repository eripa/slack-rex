package embed

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"
)

// Provider generates dense vector embeddings for text snippets.
type Provider interface {
	Name() string  // "ollama" | "openai" | "gemini"
	Model() string // e.g. "nomic-embed-text" | "text-embedding-3-small" | "gemini-embedding-001"
	Embed(ctx context.Context, texts []string) ([][]float32, error)
}

// Config selects an embedding backend and optional model override.
type Config struct {
	Provider   string       // "auto" (default) | "ollama" | "openai" | "gemini" | "off"
	Model      string       // optional model override
	BaseURL    string       // optional endpoint override (tests / custom host)
	HTTPClient *http.Client // optional HTTP client override (for unit tests)
}

// Resolve detects and returns an available embedding Provider according to cfg.
// Returns (nil, reason) when no provider is configured or reachable.
func Resolve(ctx context.Context, cfg Config) (Provider, string) {
	mode := strings.ToLower(strings.TrimSpace(cfg.Provider))
	if mode == "" {
		mode = "auto"
	}
	switch mode {
	case "off", "none", "disabled":
		return nil, "Semantic search disabled in Settings"
	case "ollama":
		p, err := detectOllama(ctx, cfg.BaseURL, cfg.Model, cfg.HTTPClient)
		if err != nil {
			return nil, fmt.Sprintf("Ollama unavailable (%v) — run `ollama pull nomic-embed-text`", err)
		}
		return p, ""
	case "openai":
		key := strings.TrimSpace(os.Getenv("OPENAI_API_KEY"))
		if key == "" {
			return nil, "Set OPENAI_API_KEY for OpenAI semantic embeddings"
		}
		p := NewOpenAI(key, cfg.Model, cfg.BaseURL)
		if cfg.HTTPClient != nil {
			p.client = cfg.HTTPClient
		}
		return p, ""
	case "gemini":
		key := geminiKey()
		if key == "" {
			return nil, "Set GEMINI_API_KEY for Gemini semantic embeddings"
		}
		p := NewGemini(key, cfg.Model, cfg.BaseURL)
		if cfg.HTTPClient != nil {
			p.client = cfg.HTTPClient
		}
		return p, ""
	default: // "auto"
		if p, err := detectOllama(ctx, cfg.BaseURL, cfg.Model, cfg.HTTPClient); err == nil {
			return p, ""
		}
		if key := strings.TrimSpace(os.Getenv("OPENAI_API_KEY")); key != "" {
			p := NewOpenAI(key, cfg.Model, cfg.BaseURL)
			if cfg.HTTPClient != nil {
				p.client = cfg.HTTPClient
			}
			return p, ""
		}
		if key := geminiKey(); key != "" {
			p := NewGemini(key, cfg.Model, cfg.BaseURL)
			if cfg.HTTPClient != nil {
				p.client = cfg.HTTPClient
			}
			return p, ""
		}
		return nil, "Enable semantic search: run `ollama pull nomic-embed-text` or set OPENAI_API_KEY / GEMINI_API_KEY"
	}
}

func geminiKey() string {
	if k := strings.TrimSpace(os.Getenv("GEMINI_API_KEY")); k != "" {
		return k
	}
	return strings.TrimSpace(os.Getenv("GOOGLE_API_KEY"))
}

// --- Vector math & encoding ---

// Normalize L2-normalizes v in place and returns it.
func Normalize(v []float32) []float32 {
	var sum float64
	for _, x := range v {
		sum += float64(x) * float64(x)
	}
	if sum == 0 {
		return v
	}
	inv := float32(1.0 / math.Sqrt(sum))
	for i := range v {
		v[i] *= inv
	}
	return v
}

// CosineSimilarity computes cosine similarity between two equal-length vectors.
func CosineSimilarity(a, b []float32) float32 {
	if len(a) == 0 || len(a) != len(b) {
		return 0
	}
	var dot, na, nb float64
	for i := range a {
		fa, fb := float64(a[i]), float64(b[i])
		dot += fa * fb
		na += fa * fa
		nb += fb * fb
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return float32(dot / (math.Sqrt(na) * math.Sqrt(nb)))
}

// EncodeVector serializes a float32 slice into compact little-endian bytes for SQLite BLOB storage.
func EncodeVector(v []float32) []byte {
	buf := make([]byte, len(v)*4)
	for i, f := range v {
		binary.LittleEndian.PutUint32(buf[i*4:], math.Float32bits(f))
	}
	return buf
}

// DecodeVector deserializes little-endian bytes back into a float32 slice.
func DecodeVector(b []byte) []float32 {
	if len(b) == 0 || len(b)%4 != 0 {
		return nil
	}
	out := make([]float32, len(b)/4)
	for i := range out {
		out[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[i*4:]))
	}
	return out
}

// FuseRRF merges two ranked key lists (e.g. lexical FTS5 + semantic cosine) via Reciprocal Rank Fusion.
// Higher RRF score appears first. Typical k is 60.
func FuseRRF(lexicalKeys, semanticKeys []string, k int) []string {
	if k <= 0 {
		k = 60
	}
	scores := make(map[string]float64, len(lexicalKeys)+len(semanticKeys))
	for i, key := range lexicalKeys {
		scores[key] += 1.0 / float64(k+i+1)
	}
	for i, key := range semanticKeys {
		scores[key] += 1.0 / float64(k+i+1)
	}
	keys := make([]string, 0, len(scores))
	for key := range scores {
		keys = append(keys, key)
	}
	sort.SliceStable(keys, func(i, j int) bool {
		if scores[keys[i]] != scores[keys[j]] {
			return scores[keys[i]] > scores[keys[j]]
		}
		return keys[i] < keys[j]
	})
	return keys
}

// --- Ollama Provider (100% local & private) ---

type OllamaProvider struct {
	baseURL string
	model   string
	client  *http.Client
}

var preferredOllamaModels = []string{
	"nomic-embed-text",
	"mxbai-embed-large",
	"snowflake-arctic-embed",
	"bge-m3",
	"bge-large",
	"all-minilm",
	"embeddinggemma",
}

func detectOllama(ctx context.Context, baseURL, modelOverride string, hc *http.Client) (*OllamaProvider, error) {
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
	embedClient := hc
	if embedClient == nil {
		embedClient = &http.Client{Timeout: 30 * time.Second}
	}

	probeCtx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, baseURL+"/api/tags", nil)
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
		return &OllamaProvider{
			baseURL: baseURL,
			model:   modelOverride,
			client:  embedClient,
		}, nil
	}
	for _, pref := range preferredOllamaModels {
		for _, m := range tags.Models {
			low := strings.ToLower(m.Name)
			if low == pref || strings.HasPrefix(low, pref+":") {
				return &OllamaProvider{
					baseURL: baseURL,
					model:   m.Name,
					client:  embedClient,
				}, nil
			}
		}
	}
	return nil, errors.New("no embedding model installed")
}

func (p *OllamaProvider) Name() string  { return "ollama" }
func (p *OllamaProvider) Model() string { return p.model }

func (p *OllamaProvider) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	if len(texts) == 0 {
		return nil, nil
	}
	payload, _ := json.Marshal(map[string]any{
		"model": p.model,
		"input": texts,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.baseURL+"/api/embed", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := p.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("ollama embed HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var out struct {
		Embeddings [][]float32 `json:"embeddings"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, err
	}
	if len(out.Embeddings) != len(texts) {
		return nil, fmt.Errorf("ollama embed returned %d vectors for %d texts", len(out.Embeddings), len(texts))
	}
	for i := range out.Embeddings {
		Normalize(out.Embeddings[i])
	}
	return out.Embeddings, nil
}

// --- OpenAI Provider ---

type OpenAIProvider struct {
	apiKey  string
	model   string
	baseURL string
	client  *http.Client
}

func NewOpenAI(apiKey, model, baseURL string) *OpenAIProvider {
	if model == "" {
		model = "text-embedding-3-small"
	}
	if baseURL == "" {
		baseURL = "https://api.openai.com/v1"
	}
	return &OpenAIProvider{
		apiKey:  apiKey,
		model:   model,
		baseURL: strings.TrimRight(baseURL, "/"),
		client:  &http.Client{Timeout: 30 * time.Second},
	}
}

func (p *OpenAIProvider) Name() string  { return "openai" }
func (p *OpenAIProvider) Model() string { return p.model }

func (p *OpenAIProvider) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	if len(texts) == 0 {
		return nil, nil
	}
	payload, _ := json.Marshal(map[string]any{
		"model": p.model,
		"input": texts,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.baseURL+"/embeddings", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+p.apiKey)
	resp, err := p.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("openai embed HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var out struct {
		Data []struct {
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, err
	}
	vecs := make([][]float32, len(texts))
	for _, d := range out.Data {
		if d.Index >= 0 && d.Index < len(vecs) {
			vecs[d.Index] = Normalize(d.Embedding)
		}
	}
	for i, v := range vecs {
		if len(v) == 0 {
			return nil, fmt.Errorf("openai embed missing vector at index %d", i)
		}
	}
	return vecs, nil
}

// --- Gemini Provider ---

type GeminiProvider struct {
	apiKey  string
	model   string
	baseURL string
	client  *http.Client
}

func NewGemini(apiKey, model, baseURL string) *GeminiProvider {
	if model == "" {
		model = "gemini-embedding-001"
	}
	if baseURL == "" {
		baseURL = "https://generativelanguage.googleapis.com/v1beta"
	}
	return &GeminiProvider{
		apiKey:  apiKey,
		model:   strings.TrimPrefix(model, "models/"),
		baseURL: strings.TrimRight(baseURL, "/"),
		client:  &http.Client{Timeout: 30 * time.Second},
	}
}

func (p *GeminiProvider) Name() string  { return "gemini" }
func (p *GeminiProvider) Model() string { return p.model }

func (p *GeminiProvider) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	if len(texts) == 0 {
		return nil, nil
	}
	reqs := make([]map[string]any, len(texts))
	for i, t := range texts {
		reqs[i] = map[string]any{
			"model": "models/" + p.model,
			"content": map[string]any{
				"parts": []map[string]string{{"text": t}},
			},
		}
	}
	payload, _ := json.Marshal(map[string]any{"requests": reqs})
	endpoint := fmt.Sprintf("%s/models/%s:batchEmbedContents?key=%s", p.baseURL, p.model, p.apiKey)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := p.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("gemini embed HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var out struct {
		Embeddings []struct {
			Values []float32 `json:"values"`
		} `json:"embeddings"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, err
	}
	if len(out.Embeddings) != len(texts) {
		return nil, fmt.Errorf("gemini embed returned %d vectors for %d texts", len(out.Embeddings), len(texts))
	}
	vecs := make([][]float32, len(texts))
	for i, e := range out.Embeddings {
		vecs[i] = Normalize(e.Values)
	}
	return vecs, nil
}
