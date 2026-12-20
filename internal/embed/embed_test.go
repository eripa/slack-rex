package embed

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type handlerRT struct {
	h http.Handler
}

func (rt handlerRT) RoundTrip(req *http.Request) (*http.Response, error) {
	rec := httptest.NewRecorder()
	rt.h.ServeHTTP(rec, req)
	return rec.Result(), nil
}

func TestVectorRoundTripCosineAndRRF(t *testing.T) {
	v1 := Normalize([]float32{3, 4, 0})
	v2 := Normalize([]float32{3, 4, 0})
	v3 := Normalize([]float32{0, 0, 1})

	raw := EncodeVector(v1)
	dec := DecodeVector(raw)
	if len(dec) != 3 || math.Abs(float64(dec[0]-0.6)) > 1e-5 || math.Abs(float64(dec[1]-0.8)) > 1e-5 {
		t.Fatalf("unexpected decoded vector: %v", dec)
	}
	if sim := CosineSimilarity(dec, v2); math.Abs(float64(sim-1.0)) > 1e-5 {
		t.Fatalf("expected cosine 1.0, got %f", sim)
	}
	if sim := CosineSimilarity(dec, v3); math.Abs(float64(sim)) > 1e-5 {
		t.Fatalf("expected orthogonal cosine 0.0, got %f", sim)
	}

	fused := FuseRRF([]string{"a", "b", "c"}, []string{"b", "d", "a"}, 60)
	if len(fused) != 4 {
		t.Fatalf("unexpected RRF length: %v", fused)
	}
	if (fused[0] != "a" && fused[0] != "b") || (fused[1] != "a" && fused[1] != "b") {
		t.Fatalf("expected shared items a/b at top of RRF, got %v", fused)
	}
}

func TestOllamaOpenAIAndGeminiProviders(t *testing.T) {
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/tags":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"models": []map[string]string{{"name": "nomic-embed-text:latest"}},
			})
		case r.URL.Path == "/api/embed":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"embeddings": [][]float32{{1, 0, 0}, {0, 1, 0}},
			})
		case r.URL.Path == "/embeddings":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]any{
					{"index": 0, "embedding": []float32{0.6, 0.8}},
				},
			})
		case strings.HasSuffix(r.URL.Path, ":batchEmbedContents"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"embeddings": []map[string]any{
					{"values": []float32{0.3, 0.4}},
				},
			})
		default:
			http.NotFound(w, r)
		}
	})
	hc := &http.Client{Transport: handlerRT{h: h}}

	p, reason := Resolve(context.Background(), Config{Provider: "ollama", BaseURL: "http://mock.ollama", HTTPClient: hc})
	if p == nil || reason != "" {
		t.Fatalf("expected Ollama provider, got nil (%s)", reason)
	}
	if p.Name() != "ollama" || p.Model() != "nomic-embed-text:latest" {
		t.Fatalf("unexpected ollama provider: %s %s", p.Name(), p.Model())
	}
	vecs, err := p.Embed(context.Background(), []string{"hello", "world"})
	if err != nil || len(vecs) != 2 {
		t.Fatalf("ollama Embed: %v len=%d", err, len(vecs))
	}

	op := NewOpenAI("sk-test", "", "http://mock.openai")
	op.client = hc
	ovecs, err := op.Embed(context.Background(), []string{"hello"})
	if err != nil || len(ovecs) != 1 || len(ovecs[0]) != 2 {
		t.Fatalf("openai Embed: %v vecs=%v", err, ovecs)
	}

	var gotGeminiQuery string
	var gotGeminiHeader string
	h2 := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotGeminiQuery = r.URL.RawQuery
		gotGeminiHeader = r.Header.Get("x-goog-api-key")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"embeddings": []map[string]any{
				{"values": []float32{0.3, 0.4}},
			},
		})
	})
	gp := NewGemini("gm-test-secret", "", "http://mock.gemini")
	gp.client = &http.Client{Transport: handlerRT{h: h2}}
	gvecs, err := gp.Embed(context.Background(), []string{"hello"})
	if err != nil || len(gvecs) != 1 || len(gvecs[0]) != 2 {
		t.Fatalf("gemini Embed: %v vecs=%v", err, gvecs)
	}
	if strings.Contains(gotGeminiQuery, "gm-test-secret") || strings.Contains(gotGeminiQuery, "key=") {
		t.Fatalf("Gemini API key must not be placed in URL query string: %q", gotGeminiQuery)
	}
	if gotGeminiHeader != "gm-test-secret" {
		t.Fatalf("expected x-goog-api-key header, got %q", gotGeminiHeader)
	}
}

func TestAutoModeDoesNotSendToCloudProvidersImplicitly(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "sk-should-not-auto-enable")
	t.Setenv("GEMINI_API_KEY", "gm-should-not-auto-enable")

	// Simulate unreachable Ollama.
	failRT := handlerRT{h: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "offline", http.StatusServiceUnavailable)
	})}
	p, reason := Resolve(context.Background(), Config{
		Provider:   "auto",
		BaseURL:    "http://mock.ollama",
		HTTPClient: &http.Client{Transport: failRT},
	})
	if p != nil {
		t.Fatalf("auto mode must not silently pick external provider %q from env vars", p.Name())
	}
	if reason == "" {
		t.Fatalf("expected helpful reason when Ollama is unavailable in auto mode")
	}
}
