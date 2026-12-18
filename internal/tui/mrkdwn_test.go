package tui

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kvkenyon/slack-rex/internal/rex"
	"github.com/kvkenyon/slack-rex/internal/store"
)

func TestRenderMrkdwnEmojisAndLinks(t *testing.T) {
	users := map[string]store.User{
		"U1": {ID: "U1", DisplayName: "Alice"},
	}
	chans := map[string]store.Channel{
		"C1": {ID: "C1", Name: "eng"},
	}
	in := "Hey <@U1> check <#C1> :rocket: :thumbsup::skin-tone-3: &amp; <https://example.com/pr/42|PR #42> and <https://app.slack.com/huddle/T1/C1>"
	out := RenderMrkdwn(in, users, chans, true)
	if !strings.Contains(out, "@Alice") || !strings.Contains(out, "#eng") || !strings.Contains(out, "&") {
		t.Fatalf("unexpected mrkdwn render: %q", out)
	}
	if !strings.Contains(out, "🚀") || !strings.Contains(out, "👍🏼") {
		t.Fatalf("expected unicode emojis in render: %q", out)
	}
	if !strings.Contains(out, "\x1b]8;;https://example.com/pr/42\x1b\\PR #42\x1b]8;;\x1b\\") {
		t.Fatalf("missing OSC 8 hyperlink: %q", out)
	}
	if !strings.Contains(out, "Huddle") {
		t.Fatalf("expected huddle label: %q", out)
	}
	links := ExtractLinks(in)
	if len(links) != 2 {
		t.Fatalf("expected 2 links, got %v", links)
	}
}

func TestStyledMrkdwnStripsMarkersAndFormatsReactions(t *testing.T) {
	st := defaultStyles()
	in := "*Bold title* and _italic_ and `code_with_underscores` :white_check_mark:"
	out := RenderMrkdwnStyled(in, nil, nil, false, &st)
	if strings.Contains(out, "*Bold") || strings.Contains(out, "_italic_") {
		t.Fatalf("raw mrkdwn markers should be replaced with styles: %q", out)
	}
	if !strings.Contains(out, "`code_with_underscores`") {
		t.Fatalf("inline code underscores should stay intact: %q", out)
	}
	if !strings.Contains(out, "✅") {
		t.Fatalf("expected unicode check emoji: %q", out)
	}
	rx := FormatReactions([]store.Reaction{{Name: "thumbsup", Count: 3}, {Name: "eyes", Count: 1}})
	if !strings.Contains(rx, "👍 3") || !strings.Contains(rx, "👀 1") {
		t.Fatalf("unexpected formatted reactions: %q", rx)
	}
}

func TestSidebarUnreadsOnlyFilter(t *testing.T) {
	m := NewModel(Options{SocketPath: "test"})
	m.channels = []store.Channel{
		{TeamID: "T1", ID: "D1", DisplayName: "@Alice", Kind: "dm", UnreadCount: 2},
		{TeamID: "T1", ID: "C1", DisplayName: "#eng", Kind: "channel", UnreadCount: 3, MentionCount: 1},
		{TeamID: "T1", ID: "C2", DisplayName: "#quiet", Kind: "channel", UnreadCount: 0},
		{TeamID: "T1", ID: "C3", DisplayName: "#muted", Kind: "channel", UnreadCount: 9, IsMuted: true},
	}
	m.unreadsOnly = true
	m.rebuildSidebarRows()
	if got := m.selectableSidebarCount(); got != 2 {
		t.Fatalf("expected 2 unread items (C1 mention + D1 dm), got %d", got)
	}
	first := m.selectedSidebarChannel()
	if first == nil || first.ID != "C1" {
		t.Fatalf("expected mention C1 first in sidebar, got %+v", first)
	}

	m.unreadsOnly = false
	m.rebuildSidebarRows()
	if got := m.selectableSidebarCount(); got != 3 {
		t.Fatalf("expected 3 visible channels when unreadsOnly=false (muted hidden from sidebar), got %d", got)
	}
	// Unmuting via Settings restores the channel to the sidebar.
	m.setChannelMuted(m.channels[3], false)
	if got := m.selectableSidebarCount(); got != 4 {
		t.Fatalf("expected all 4 channels after unmuting C3, got %d", got)
	}
}

func TestEmojiCatalogAndCustomAliases(t *testing.T) {
	custom := []store.CustomEmoji{
		{TeamID: "T1", Name: "gratitude-thank-you", URL: "https://emoji.slack-edge.com/gratitude.png"},
		{TeamID: "T1", Name: "light-ship", AliasFor: "rocket"},
	}
	cat := BuildEmojiCatalog(custom)
	if len(cat) < 100 {
		t.Fatalf("expected large emoji catalog, got %d", len(cat))
	}
	if cat[0].Name != "thumbsup" || cat[0].Glyph != "👍" {
		t.Fatalf("expected popular thumbsup first, got %+v", cat[0])
	}
	if got := LookupEmoji("light-ship"); got != "🚀" {
		t.Fatalf("expected custom alias light-ship -> 🚀, got %q", got)
	}
	hits := FilterEmojis(cat, "gratitude", 10)
	if len(hits) != 1 || hits[0].Name != "gratitude-thank-you" || !hits[0].IsCustom {
		t.Fatalf("expected custom emoji hit, got %+v", hits)
	}
}

func TestDetectDroppedFilesAndInlineKittyImage(t *testing.T) {
	dir := t.TempDir()
	p1 := filepath.Join(dir, "Screenshot 2026-12-17 at 2.50.00 PM.png")
	p2 := filepath.Join(dir, "diagram.png")

	// Write a real 160x80 PNG so PrepareInlineImage validates decode + aspect ratio.
	img := image.NewRGBA(image.Rect(0, 0, 160, 80))
	for y := 0; y < 80; y++ {
		for x := 0; x < 160; x++ {
			img.Set(x, y, color.RGBA{R: 40, G: 180, B: 220, A: 255})
		}
	}
	f1, _ := os.Create(p1)
	_ = png.Encode(f1, img)
	_ = f1.Close()
	_ = os.WriteFile(p2, []byte("png"), 0o600)

	// 1. Escaped spaces (macOS Finder drag-and-drop)
	escaped := strings.ReplaceAll(p1, " ", `\ `)
	got := DetectDroppedFiles(escaped)
	if len(got) != 1 || got[0] != p1 {
		t.Fatalf("DetectDroppedFiles escaped: got=%v want=[%s]", got, p1)
	}
	// 2. Multiple dropped files (quoted + unquoted)
	multi := DetectDroppedFiles("'" + p1 + "' " + p2)
	if len(multi) != 2 || multi[0] != p1 || multi[1] != p2 {
		t.Fatalf("DetectDroppedFiles multi: got=%v", multi)
	}
	// 3. Normal text is NOT treated as files
	if res := DetectDroppedFiles("hello world"); len(res) != 0 {
		t.Fatalf("plain text should not match files: %v", res)
	}

	// 4. Inline Kitty virtual PNG + Unicode placeholder grid
	pngBytes, cols, rows, err := PrepareInlineImage(p1, 40, 10)
	if err != nil {
		t.Fatalf("PrepareInlineImage: %v", err)
	}
	if cols <= 0 || rows <= 0 || cols > 40 || rows > 10 {
		t.Fatalf("unexpected cell dims: cols=%d rows=%d", cols, rows)
	}
	tx := rex.EncodeKittyVirtualPNG(101, pngBytes, cols, rows)
	if !strings.Contains(tx, "\x1b_Ga=T,U=1,f=100,t=d,i=101,") {
		t.Fatalf("missing virtual placement header: %q", tx[:minInt(len(tx), 80)])
	}
	grid := rex.RenderKittyPlaceholderGrid(101, cols, rows)
	gridLines := strings.Split(grid, "\n")
	if len(gridLines) != rows {
		t.Fatalf("expected %d placeholder rows, got %d", rows, len(gridLines))
	}
	if !strings.Contains(gridLines[0], "\x1b[38;2;0;0;101m") || !strings.Contains(gridLines[0], string('\U0010EEEE')) {
		t.Fatalf("malformed placeholder row 0: %q", gridLines[0])
	}
}
