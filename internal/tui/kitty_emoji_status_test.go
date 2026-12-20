package tui

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/kvkenyon/slack-rex/internal/rex"
	"github.com/kvkenyon/slack-rex/internal/store"
)

// regressionReactStub serves JSON-RPC requests over a local Unix socket so the
// react command completes locally without a daemon or network.
func regressionReactStub(t *testing.T, sock string) {
	t.Helper()
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatalf("listen unix %s: %v", sock, err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				buf := make([]byte, 8192)
				_, _ = conn.Read(buf)
				_, _ = conn.Write([]byte("{\"ok\":true}\n"))
			}(c)
		}
	}()
}

func TestKittyCustomEmojiReactStatusPreservesTrustedGlyph(t *testing.T) {
	t.Parallel()
	glyph := rex.RenderKittyPlaceholderGrid(7, 2, 1)
	SetCustomEmojiGlyph("partyparrot", glyph)

	dir, err := os.MkdirTemp("/tmp", "srexreg")
	if err != nil {
		t.Fatalf("mkdirtemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock := filepath.Join(dir, "rpc.sock")
	regressionReactStub(t, sock)

	m := NewModel(Options{SocketPath: sock})
	m.width = 120
	m.height = 30
	m.sidebarShown = true
	ch := store.Channel{TeamID: "T1", ID: "C1", DisplayName: "#general", Name: "general", Kind: "channel"}
	m.channels = []store.Channel{ch}
	m.channelByID = map[string]store.Channel{"C1": ch}
	m.activeChan = &ch
	m.messages = []store.Message{{
		TeamID:     "T1",
		ChannelID:  "C1",
		TS:         "1700000000.000100",
		AuthorName: "Alice",
		Text:       "hello",
	}}
	m.msgIdx = 0
	m.focus = focusTimeline
	m.emojiCatalog = []EmojiEntry{{Name: "partyparrot", Glyph: "🎨", IsCustom: true}}
	m.modal = modalReact
	m.modalInput.SetValue("partyparrot")
	m.emojiIdx = 0
	m.emojiForInsert = false

	next, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil {
		t.Fatalf("Update(Enter) returned nil cmd")
	}
	model, ok := next.(*Model)
	if !ok {
		t.Fatalf("Update(Enter) returned %T, want *Model", next)
	}
	result := cmd()
	if _, ok := result.(actionResultMsg); !ok {
		t.Fatalf("react cmd returned %T, want actionResultMsg", result)
	}
	next2, _ := model.Update(result)
	m2, ok := next2.(*Model)
	if !ok {
		t.Fatalf("second Update returned %T, want *Model", next2)
	}

	for name, got := range map[string]string{
		"statusLine": m2.statusLine,
		"footerText": m2.footerText(),
		"View":       m2.View().Content,
	} {
		if !strings.Contains(got, glyph) {
			t.Fatalf("%s does not contain full trusted Kitty glyph %q: %q", name, glyph, got)
		}
		if !strings.Contains(got, "\x1b[38;2;0;0;7m") {
			t.Fatalf("%s does not contain trusted SGR prefix: %q", name, got)
		}
	}

	// Untrusted status text must still be sanitized through setStatus.
	_ = m2.setStatus("Reacted \x1b]52;c;WA==\x07")
	if strings.Contains(m2.statusLine, "\x1b") || strings.Contains(m2.statusLine, "\x07") {
		t.Fatalf("setStatus left untrusted ESC/BEL in statusLine: %q", m2.statusLine)
	}
	if footer := m2.footerText(); strings.Contains(footer, "\x1b]52") || strings.Contains(footer, "\x07") {
		t.Fatalf("footerText left untrusted ESC/BEL: %q", footer)
	}
	if !strings.Contains(m2.statusLine, "Reacted") {
		t.Fatalf("expected visible Reacted text after sanitize, got %q", m2.statusLine)
	}
}
