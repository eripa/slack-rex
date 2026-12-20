package store

import (
	"fmt"
	"path/filepath"
	"testing"

	"github.com/kvkenyon/slack-rex/internal/embed"
)

func TestSearchLocalAndSemanticFilteredBeyondLimit(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "search-filter.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()

	_ = st.UpsertWorkspace(Workspace{TeamID: "T1", Name: "Acme", UserID: "U1"})
	_ = st.UpsertUsers([]User{{TeamID: "T1", ID: "U2", Name: "alice", DisplayName: "Alice"}})
	_ = st.UpsertChannels([]Channel{
		{TeamID: "T1", ID: "C_ENG", Name: "eng", Kind: "channel"},
		{TeamID: "T1", ID: "C_GEN", Name: "general", Kind: "channel"},
	})

	msgs := []Message{{
		TeamID:    "T1",
		ChannelID: "C_ENG",
		TS:        "1700000001.000100",
		UserID:    "U2",
		Text:      "deploy target",
	}}
	vec := embed.Normalize([]float32{1, 0, 0})
	embs := []MessageEmbedding{{TeamID: "T1", ChannelID: "C_ENG", TS: "1700000001.000100", Vector: vec}}

	for i := 0; i < 200; i++ {
		ts := fmt.Sprintf("1700001%03d.000100", i)
		msgs = append(msgs, Message{
			TeamID:    "T1",
			ChannelID: "C_GEN",
			TS:        ts,
			UserID:    "U2",
			Text:      "deploy target",
		})
		embs = append(embs, MessageEmbedding{TeamID: "T1", ChannelID: "C_GEN", TS: ts, Vector: vec})
	}
	for _, m := range msgs {
		if err := st.UpsertMessage(m); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.UpsertEmbeddings("test-model", embs); err != nil {
		t.Fatal(err)
	}

	hits, err := st.SearchLocal("T1", "in:#eng deploy", 10)
	if err != nil {
		t.Fatalf("SearchLocal(in:#eng deploy): %v", err)
	}
	if len(hits) != 1 || hits[0].ChannelID != "C_ENG" {
		t.Fatalf("expected 1 hit in C_ENG, got %+v", hits)
	}

	filterOnly, err := st.SearchLocal("T1", "in:#eng", 10)
	if err != nil {
		t.Fatalf("SearchLocal(in:#eng): %v", err)
	}
	if len(filterOnly) != 1 || filterOnly[0].ChannelID != "C_ENG" {
		t.Fatalf("expected 1 filter-only hit in C_ENG, got %+v", filterOnly)
	}

	semHits, err := st.SearchSemantic("T1", vec, "test-model", "in:#eng deploy", 5)
	if err != nil {
		t.Fatalf("SearchSemantic(in:#eng deploy): %v", err)
	}
	if len(semHits) != 1 || semHits[0].ChannelID != "C_ENG" {
		t.Fatalf("expected 1 semantic hit in C_ENG, got %+v", semHits)
	}
}
