package tui

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/kvkenyon/slack-rex/internal/rex"
	"github.com/kvkenyon/slack-rex/internal/store"
)

func TestTrustedCustomEmojiGlyphPreservedInReactionsAndRichText(t *testing.T) {
	t.Cleanup(func() { SetActiveEmojiTeam("") })
	glyph := rex.RenderKittyPlaceholderGrid(7, 2, 1)
	SetActiveEmojiTeam("TTestEmojiGlyph")
	SetCustomEmojiGlyphForTeam("TTestEmojiGlyph", "evidence_parrot", glyph)

	if got := FormatReactions([]store.Reaction{{Name: "evidence_parrot", Count: 1}}); !strings.Contains(got, glyph) {
		t.Errorf("FormatReactions stripped trusted custom emoji glyph: got %q, want it to contain %q", got, glyph)
	}

	block := json.RawMessage(`{"type":"rich_text","elements":[{"type":"rich_text_section","elements":[{"type":"emoji","name":"evidence_parrot"}]}]}`)
	out := RenderSlackMessage(store.Message{Blocks: []json.RawMessage{block}}, nil, nil, nil, 80)
	if !strings.Contains(out, glyph) {
		t.Errorf("RenderSlackMessage rich_text stripped trusted custom emoji glyph: got %q, want it to contain %q", out, glyph)
	}
}
