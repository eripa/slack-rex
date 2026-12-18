package daemon

import (
	"context"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/kvkenyon/slack-rex/internal/embed"
	"github.com/kvkenyon/slack-rex/internal/rpc"
	"github.com/kvkenyon/slack-rex/internal/store"
)

func (d *Daemon) resolveEmbedder(ctx context.Context) (embed.Provider, string) {
	d.mu.RLock()
	cfg := d.cfg
	cached := d.embedder
	cachedKey := d.embedCfgKey
	cachedNote := d.embedNote
	d.mu.RUnlock()

	key := cfg.EmbedProvider + "|" + cfg.EmbedModel
	if cachedKey == key && (cached != nil || cachedNote != "") {
		return cached, cachedNote
	}

	p, note := embed.Resolve(ctx, embed.Config{
		Provider: cfg.EmbedProvider,
		Model:    cfg.EmbedModel,
	})
	d.mu.Lock()
	d.embedder = p
	d.embedCfgKey = key
	d.embedNote = note
	d.mu.Unlock()
	if p != nil {
		log.Printf("daemon: semantic search enabled via %s (%s)", p.Name(), p.Model())
	}
	return p, note
}

func (d *Daemon) resetEmbedderCache() {
	d.mu.Lock()
	d.embedder = nil
	d.embedCfgKey = ""
	d.embedNote = ""
	d.mu.Unlock()
}

// runEmbeddingIndexer gently indexes unembedded local messages in the background when a
// semantic embedding provider (Ollama, OpenAI, or Gemini) is configured/detected.
func (d *Daemon) runEmbeddingIndexer(ctx context.Context) {
	// Wait briefly so initial workspace sync completes before embedding.
	select {
	case <-ctx.Done():
		return
	case <-time.After(4 * time.Second):
	}

	d.indexEmbeddingBatch(ctx)

	ticker := time.NewTicker(12 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			d.indexEmbeddingBatch(ctx)
		}
	}
}

func (d *Daemon) indexEmbeddingBatch(ctx context.Context) {
	p, _ := d.resolveEmbedder(ctx)
	if p == nil {
		return
	}
	msgs, err := d.store.MessagesNeedingEmbeddings("", p.Model(), 25)
	if err != nil || len(msgs) == 0 {
		return
	}
	texts := make([]string, len(msgs))
	for i, m := range msgs {
		var sb strings.Builder
		if m.ChannelName != "" {
			sb.WriteString(m.ChannelName)
			sb.WriteString(" ")
		}
		if m.AuthorName != "" {
			sb.WriteString(m.AuthorName)
			sb.WriteString(": ")
		}
		txt := strings.TrimSpace(m.Text)
		if len(txt) > 1500 {
			txt = txt[:1500]
		}
		sb.WriteString(txt)
		texts[i] = sb.String()
	}
	ectx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	vecs, err := p.Embed(ectx, texts)
	if err != nil {
		log.Printf("daemon: embedding batch (%s/%s) failed: %v", p.Name(), p.Model(), err)
		return
	}
	items := make([]store.MessageEmbedding, 0, len(msgs))
	for i, m := range msgs {
		if i < len(vecs) && len(vecs[i]) > 0 {
			items = append(items, store.MessageEmbedding{
				TeamID:    m.TeamID,
				ChannelID: m.ChannelID,
				TS:        m.TS,
				Vector:    vecs[i],
			})
		}
	}
	_ = d.store.UpsertEmbeddings(p.Model(), items)
}

func (d *Daemon) runSearch(ctx context.Context, p rpc.SearchParams) (rpc.SearchResult, error) {
	limit := p.Limit
	if limit <= 0 {
		limit = 30
	}
	mode := strings.ToLower(strings.TrimSpace(p.Mode))
	if mode == "" {
		if p.Remote {
			mode = "remote"
		} else {
			mode = "hybrid"
		}
	}

	res := rpc.SearchResult{Mode: mode}
	emb, embNote := d.resolveEmbedder(ctx)
	modelName := ""
	if emb != nil {
		res.SemanticProvider = fmt.Sprintf("%s · %s", emb.Name(), emb.Model())
		modelName = emb.Model()
	} else {
		res.SemanticNote = embNote
	}
	res.IndexedCount, res.TotalCount, _ = d.store.EmbeddingStats(p.TeamID, modelName)

	q := strings.TrimSpace(p.Query)
	if q == "" {
		return res, nil
	}

	switch mode {
	case "remote":
		rt, err := d.getRuntime(p.TeamID)
		if err != nil {
			return res, err
		}
		hits, err := rt.client.SearchMessages(ctx, q, limit)
		if err != nil {
			return res, err
		}
		d.store.HydrateChannelNames(p.TeamID, hits)
		for i := range hits {
			hits[i].MatchSource = "remote"
		}
		res.Results = hits
		return res, nil

	case "local":
		hits, err := d.store.SearchLocal(p.TeamID, q, limit)
		if err != nil {
			return res, err
		}
		res.Results = hits
		return res, nil

	case "semantic":
		if emb == nil {
			// Graceful fallback note when no semantic provider is configured yet.
			return res, nil
		}
		filter := store.ParseSearchQuery(q)
		semQuery := strings.TrimSpace(filter.Text)
		if semQuery == "" {
			hits, err := d.store.SearchLocal(p.TeamID, q, limit)
			res.Results = hits
			return res, err
		}
		vecs, err := emb.Embed(ctx, []string{semQuery})
		if err != nil {
			res.SemanticNote = "Embedding error: " + err.Error()
			return res, nil
		}
		hits, err := d.store.SearchSemantic(p.TeamID, vecs[0], emb.Model(), q, limit)
		if err != nil {
			return res, err
		}
		res.Results = hits
		return res, nil

	default: // "hybrid" (RRF fusion of FTS5 lexical + vector semantic!)
		res.Mode = "hybrid"
		lexHits, err := d.store.SearchLocal(p.TeamID, q, limit)
		if err != nil {
			return res, err
		}
		filter := store.ParseSearchQuery(q)
		semQuery := strings.TrimSpace(filter.Text)
		if emb == nil || res.IndexedCount == 0 || semQuery == "" {
			res.Results = lexHits
			return res, nil
		}

		ectx, cancel := context.WithTimeout(ctx, 4*time.Second)
		defer cancel()
		vecs, eerr := emb.Embed(ectx, []string{semQuery})
		if eerr != nil || len(vecs) == 0 {
			res.Results = lexHits
			return res, nil
		}
		semHits, serr := d.store.SearchSemantic(p.TeamID, vecs[0], emb.Model(), q, limit)
		if serr != nil || len(semHits) == 0 {
			res.Results = lexHits
			return res, nil
		}

		byKey := make(map[string]store.Message, len(lexHits)+len(semHits))
		inLex := make(map[string]bool, len(lexHits))
		inSem := make(map[string]bool, len(semHits))
		lexKeys := make([]string, 0, len(lexHits))
		for _, m := range lexHits {
			k := m.TeamID + "/" + m.ChannelID + "/" + m.TS
			byKey[k] = m
			inLex[k] = true
			lexKeys = append(lexKeys, k)
		}
		semKeys := make([]string, 0, len(semHits))
		for _, m := range semHits {
			k := m.TeamID + "/" + m.ChannelID + "/" + m.TS
			if existing, ok := byKey[k]; ok {
				existing.SearchScore = m.SearchScore
				byKey[k] = existing
			} else {
				byKey[k] = m
			}
			inSem[k] = true
			semKeys = append(semKeys, k)
		}

		fusedKeys := embed.FuseRRF(lexKeys, semKeys, 60)
		merged := make([]store.Message, 0, min(len(fusedKeys), limit))
		for _, k := range fusedKeys {
			m := byKey[k]
			switch {
			case inLex[k] && inSem[k]:
				m.MatchSource = "hybrid"
			case inSem[k]:
				m.MatchSource = "semantic"
			default:
				m.MatchSource = "lexical"
			}
			merged = append(merged, m)
			if len(merged) >= limit {
				break
			}
		}
		res.Results = merged
		return res, nil
	}
}
