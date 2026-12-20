package tui

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/kvkenyon/slack-rex/internal/rpc"
	"github.com/kvkenyon/slack-rex/internal/store"
)

func assertNoForbidden(t *testing.T, out string, forbidden ...string) {
	t.Helper()
	for _, bad := range forbidden {
		if strings.Contains(out, bad) {
			t.Fatalf("output contains forbidden sequence %q:\n%q", bad, out)
		}
	}
}

func TestRenderSlackMessageSanitizesUntrustedControlSequences(t *testing.T) {
	t.Parallel()
	st := defaultStyles()

	t.Run("reported-message-text", func(t *testing.T) {
		t.Parallel()
		msg := store.Message{Text: "hello \x1b]52;c;Y2xpcGJvYXJk\x07 world \x1b[2J"}
		out := RenderSlackMessage(msg, nil, nil, &st, 80)
		assertNoForbidden(t, out, "\x1b]52", "\x07", "\x1b[2J")
		if strings.Contains(out, "\x1b]8;;") {
			t.Fatalf("unexpected OSC 8 hyperlink in output: %q", out)
		}
		plain := ansi.Strip(out)
		if !strings.Contains(plain, "hello") || !strings.Contains(plain, "world") {
			t.Fatalf("expected visible message text, got %q", plain)
		}
	})

	t.Run("attachment-title-link-injection", func(t *testing.T) {
		t.Parallel()
		msg := store.Message{Attachments: []store.Attachment{{
			Title:     "Deploy",
			TitleLink: "https://ok.example/\x1b]52;c;WA==\x07",
		}}}
		out := RenderSlackMessage(msg, nil, nil, &st, 80)
		assertNoForbidden(t, out, "\x1b]52", "\x07", "\x1b]8;;")
		if !strings.Contains(ansi.Strip(out), "Deploy") {
			t.Fatalf("expected visible attachment title, got %q", ansi.Strip(out))
		}
	})

	t.Run("attachment-author-link-scheme", func(t *testing.T) {
		t.Parallel()
		msg := store.Message{Attachments: []store.Attachment{{
			AuthorName: "alice",
			AuthorLink: "javascript:alert(1)",
		}}}
		out := RenderSlackMessage(msg, nil, nil, &st, 80)
		assertNoForbidden(t, out, "\x1b]8;;", "javascript:")
		if !strings.Contains(ansi.Strip(out), "alice") {
			t.Fatalf("expected visible attachment author, got %q", ansi.Strip(out))
		}
	})

	t.Run("rich-text-block-controls", func(t *testing.T) {
		t.Parallel()
		block := json.RawMessage(`{"type":"rich_text","elements":[{"type":"rich_text_section","elements":[{"type":"text","text":"\u009b2J\u001b]0;pwned\u0007"}]}]}`)
		msg := store.Message{Blocks: []json.RawMessage{block}}
		out := RenderSlackMessage(msg, nil, nil, &st, 80)
		assertNoForbidden(t, out, "\u009b", "\x1b]0;", "\x07")
		plain := ansi.Strip(out)
		if !strings.Contains(plain, "2J") {
			t.Fatalf("expected visible rich text content, got %q", plain)
		}
		if strings.Contains(plain, "pwned") {
			t.Fatalf("expected OSC payload to be stripped, got %q", plain)
		}
	})

	t.Run("channel-mention-name-injection", func(t *testing.T) {
		t.Parallel()
		channels := map[string]store.Channel{
			"C1": {ID: "C1", Name: "eng\x1b]52;c;WA==\x07", DisplayName: "#eng\x1b]52;c;WA==\x07"},
		}
		users := map[string]store.User{
			"U1": {ID: "U1", DisplayName: "alice\x1b]52;c;WA==\x07"},
		}
		out := RenderMrkdwnStyled("see <#C1> and <@U1>", users, channels, true, &st)
		assertNoForbidden(t, out, "\x1b]52", "\x07")
		plain := ansi.Strip(out)
		if !strings.Contains(plain, "#eng") || !strings.Contains(plain, "@alice") {
			t.Fatalf("expected sanitized mention names, got %q", plain)
		}
		outPlain := RenderMrkdwnPlain("see <#C1> and <@U1>", users, channels)
		assertNoForbidden(t, outPlain, "\x1b]52", "\x07")
		if !strings.Contains(outPlain, "#eng") || !strings.Contains(outPlain, "@alice") {
			t.Fatalf("expected sanitized plain mention names, got %q", outPlain)
		}
	})

	t.Run("valid-mrkdwn-link", func(t *testing.T) {
		t.Parallel()
		out := RenderMrkdwnStyled("See <https://example.com/pr/42|PR #42> :rocket:", nil, nil, true, nil)
		want := "\x1b]8;;https://example.com/pr/42\x1b\\PR #42\x1b]8;;\x1b\\"
		if !strings.Contains(out, want) {
			t.Fatalf("expected legitimate OSC 8 link %q in %q", want, out)
		}
		if !strings.Contains(out, "🚀") {
			t.Fatalf("expected emoji in valid mrkdwn render: %q", out)
		}
		assertNoForbidden(t, out, "\x07", "\u009b")
	})

	t.Run("valid-attachment-https", func(t *testing.T) {
		t.Parallel()
		msg := store.Message{Attachments: []store.Attachment{{
			Title:     "Deploy",
			TitleLink: "https://example.com/deploy",
		}}}
		out := RenderSlackMessage(msg, nil, nil, &st, 80)
		if !strings.Contains(out, "\x1b]8;;https://example.com/deploy\x1b\\") {
			t.Fatalf("expected legitimate OSC 8 attachment link in %q", out)
		}
		if !strings.Contains(ansi.Strip(out), "Deploy") {
			t.Fatalf("expected visible attachment title, got %q", ansi.Strip(out))
		}
		assertNoForbidden(t, out, "\x07", "\u009b")
	})
}

func TestRenderSlackMessageSanitizesAllAttachmentAndBlockFields(t *testing.T) {
	t.Parallel()
	st := defaultStyles()

	t.Run("attachment-fields", func(t *testing.T) {
		t.Parallel()
		msg := store.Message{Attachments: []store.Attachment{
			{
				Pretext:    "pre\x1b]52;c;WA==\x07",
				AuthorName: "auth\x1b[2J",
				AuthorLink: "https://ok.example/\x1b]52;c;WA==\x07",
				Title:      "titl\x1b]0;x\x07",
				TitleLink:  "https://ok.example/\x1b]52;c;WA==\x07",
				Text:       "text\x1b[2J",
				Footer:     "foot\x1b]52;c;WA==\x07",
				Fields: []store.AttachmentField{
					{Title: "ft\x1b[2J", Value: "fv\x07"},
				},
			},
			{Fallback: "onlyfall\x1b]52;c;WA==\x07"},
		}}
		out := RenderSlackMessage(msg, nil, nil, &st, 80)
		assertNoForbidden(t, out, "\x1b]52", "\x07", "\x1b[2J", "\x1b]0;", "\x1b]8;;")
		plain := ansi.Strip(out)
		for _, want := range []string{"pre", "auth", "titl", "text", "foot", "fv", "onlyfall"} {
			if !strings.Contains(plain, want) {
				t.Fatalf("expected visible text %q in %q", want, plain)
			}
		}
	})

	t.Run("block-kit", func(t *testing.T) {
		t.Parallel()
		msg := store.Message{Blocks: []json.RawMessage{
			json.RawMessage(`{"type":"header","text":{"type":"plain_text","text":"head\u001b]52;c;WA==\u0007"}}`),
			json.RawMessage(`{"type":"section","text":{"type":"mrkdwn","text":"sec\u001b[2J"},"fields":[{"type":"plain_text","text":"field\u0007"}],"accessory":{"type":"button","text":{"type":"plain_text","text":"btn\u001b]0;x\u0007"},"url":"javascript:alert(1)"}}`),
			json.RawMessage(`{"type":"context","elements":[{"type":"mrkdwn","text":"ctxm\u001b]52;c;WA==\u0007"},{"type":"plain_text","text":"ctxp\u0007"}]}`),
			json.RawMessage(`{"type":"image","image_url":"https://ok.example/\u001b]52;c;WA==\u0007","alt_text":"alt\u001b]0;x\u0007"}`),
			json.RawMessage(`{"type":"rich_text","elements":[
				{"type":"rich_text_preformatted","elements":[{"type":"text","text":"pre\u001b[2J"}]},
				{"type":"rich_text_section","elements":[
					{"type":"text","text":"span\u001b]52;c;WA==\u0007"},
					{"type":"link","url":"https://ok.example/p\u001b[2J","text":"lbl\u0007"},
					{"type":"user","user_id":"U1"},
					{"type":"channel","channel_id":"C1"},
					{"type":"usergroup","usergroup_id":"g\u001b]0;x\u0007"},
					{"type":"broadcast","range":"here\u0007"},
					{"type":"date","fallback":"date\u001b[2J"},
					{"type":"color","value":"#fff\u0007"},
					{"type":"emoji","name":"rocket\u0007"}
				]}
			]}`),
		}}
		users := map[string]store.User{
			"U1": {ID: "U1", DisplayName: "alice\x1b]52;c;WA==\x07"},
		}
		channels := map[string]store.Channel{
			"C1": {ID: "C1", Name: "eng\x1b[2J"},
		}
		out := RenderSlackMessage(msg, users, channels, &st, 80)
		assertNoForbidden(t, out, "\x1b]52", "\x07", "\x1b[2J", "\x1b]0;", "javascript:", "\x1b]8;;")
		plain := ansi.Strip(out)
		if !strings.Contains(plain, "🚀") {
			t.Fatalf("expected rocket emoji to still render, got %q", plain)
		}
	})
}

func TestRenderPlainAndReactionsSanitizeUntrustedText(t *testing.T) {
	t.Parallel()
	users := map[string]store.User{"U1": {ID: "U1", DisplayName: "alice\x1b]52;c;WA==\x07"}}
	channels := map[string]store.Channel{"C1": {ID: "C1", Name: "eng\x1b[2J", DisplayName: "#eng\x1b[2J"}}
	out := RenderMrkdwnPlain("hi \x1b]52;c;WA==\x07 <#C1> <@U1> <https://ok.example/x|lbl\x07>", users, channels)
	assertNoForbidden(t, out, "\x1b]52", "\x07", "\x1b[2J")
	if !strings.Contains(out, "#eng") || !strings.Contains(out, "@alice") || !strings.Contains(out, "lbl") {
		t.Fatalf("expected visible sanitized plain text, got %q", out)
	}

	rx := FormatReactions([]store.Reaction{
		{Name: "bad\x1b]52;c;WA==\x07", Count: 2},
		{Name: "thumbsup", Count: 1},
	})
	assertNoForbidden(t, rx, "\x1b]52", "\x07")
	if !strings.Contains(rx, "👍 1") {
		t.Fatalf("expected standard emoji reaction to remain, got %q", rx)
	}
}

func TestSidebarTriageModelAndModalSanitizeUntrustedText(t *testing.T) {
	t.Parallel()
	m := NewModel(Options{SocketPath: "test"})
	m.width = 140
	m.height = 40
	m.sidebarShown = true
	m.workspaces = []rpc.WorkspaceStatus{{TeamID: "T1", TeamName: "Acme\x1b]52;c;WA==\x07"}}
	m.channels = []store.Channel{
		{
			TeamID:      "T1",
			TeamName:    "Acme\x1b]52;c;WA==\x07",
			ID:          "C1",
			DisplayName: "#eng\x1b[2J",
			Name:        "eng",
			Kind:        "channel",
			UnreadCount: 1,
			Topic:       "topic\x1b]0;pwn\x07",
		},
	}
	m.channelByID = map[string]store.Channel{"C1": m.channels[0]}
	ch := m.channels[0]
	m.activeChan = &ch
	m.unreadThreads = []store.UnreadThread{{
		TeamID:      "T1",
		ChannelID:   "C1",
		ChannelName: "#th\x1b]52;c;WA==\x07",
		RootText:    "root\x07",
		UnreadCount: 1,
	}}
	m.userByID = map[string]store.User{
		"U1": {ID: "U1", DisplayName: "Alice\x1b]52;c;WA==\x07"},
	}
	m.messages = []store.Message{{
		TeamID:     "T1",
		ChannelID:  "C1",
		TS:         "1700000001.000100",
		AuthorName: "Bob\x1b[2J",
		Text:       "hi",
		Files: []store.FileAttachment{{
			Name:     "shot\x1b]0;x\x07.png",
			Filetype: "png\x1b[2J",
		}},
	}}
	m.rebuildSidebarRows()

	sidebar := m.renderSidebar(60, 24)
	assertNoForbidden(t, sidebar, "\x1b]52", "\x07", "\x1b[2J", "\x1b]0;")
	timeline := m.renderTimelinePane(0, 100, 30)
	assertNoForbidden(t, timeline, "\x1b]52", "\x07", "\x1b[2J", "\x1b]0;")
	assertNoForbidden(t, m.windowTitle(), "\x1b]52", "\x07", "\x1b[2J", "\x1b]0;")
	assertNoForbidden(t, m.composer.Placeholder, "\x1b]52", "\x07", "\x1b[2J", "\x1b]0;")

	m.modal = modalSwitcher
	m.modalInput.SetValue("")
	switcher := m.renderModal()
	assertNoForbidden(t, switcher, "\x1b]52", "\x07", "\x1b[2J", "\x1b]0;")

	m.modal = modalImagePreview
	m.previewName = "image\x1b]52;c;WA==\x07.png"
	m.previewCols = 20
	m.previewRows = 8
	previewModal := m.renderModal()
	assertNoForbidden(t, previewModal, "\x1b]52", "\x07")

	m.errLine = "bad\x1b]52;c;WA==\x07"
	assertNoForbidden(t, m.footerText(), "\x1b]52", "\x07")
	m.errLine = ""
	_ = m.setStatus("status\x1b]0;x\x07")
	assertNoForbidden(t, m.footerText(), "\x1b]0;", "\x07")
	_ = m.setStatus("")
	m.typingNotice = "Alice\x1b]52;c;WA==\x07 is typing…"
	m.typingChanID = "C1"
	assertNoForbidden(t, m.footerText(), "\x1b]52", "\x07")

	// Triage render surfaces.
	m.triageMode = true
	m.triageReplyFocus = true
	m.triageItems = []store.TriageItem{{
		TeamID:      "T1",
		ChannelID:   "C1",
		ChannelName: "#eng\x1b]52;c;WA==\x07",
		Kind:        "channel",
		Tier:        "P0",
		TierLabel:   "URGENT\x07",
		Reasons:     []string{"mention\x1b]0;x\x07"},
		Author:      "alice\x1b[2J",
		Preview:     "prev\x1b]52;c;WA==\x07",
		DraftText:   "draft\x1b[2J",
	}}
	triage := m.renderTriageView(140, 30)
	assertNoForbidden(t, triage, "\x1b]52", "\x07", "\x1b[2J", "\x1b]0;")
	l1, l2 := m.renderTriageRow(m.triageItems[0], true, 60)
	assertNoForbidden(t, l1+l2, "\x1b]52", "\x07", "\x1b[2J", "\x1b]0;")
	assertNoForbidden(t, m.triageFooterText(), "\x1b]52", "\x07")
	m.triageFooterText()
	_ = m.setStatus("triage\x1b]52;c;WA==\x07")
	assertNoForbidden(t, m.triageFooterText(), "\x1b]52", "\x07")
	_ = m.setStatus("")
	_ = m.renderTriageComposer(100, m.triageItems[0])
	assertNoForbidden(t, m.composer.Placeholder, "\x1b]52", "\x07", "\x1b]2J")

	// Emoji picker names and composer emoji hint.
	m.focus = focusComposer
	m.composer.SetValue(":ro")
	m.emojiCatalog = []EmojiEntry{
		{Name: "rocket\x1b]52;c;WA==\x07", Glyph: "🚀"},
		{Name: "custom\x1b]52;c;WA==\x07", Glyph: "🎨", IsCustom: true},
	}
	hint := m.composerEmojiHint()
	assertNoForbidden(t, hint, "\x1b]52", "\x07")
	m.modal = modalReact
	m.modalInput.SetValue("")
	emojiPicker := m.renderModal()
	assertNoForbidden(t, emojiPicker, "\x1b]52", "\x07")

	// Autocomplete label/meta.
	m.acActive = true
	m.acTrigger = '@'
	m.acIdx = 0
	m.acItems = []acCandidate{{
		kind:  '@',
		icon:  "● ",
		label: "@Alice\x1b]52;c;WA==\x07",
		meta:  "meta\x1b[2J",
	}}
	ac := m.renderAutocompletePopup(60)
	assertNoForbidden(t, ac, "\x1b]52", "\x07", "\x1b[2J")

	// Settings values, hints, and muted channel labels.
	m.acActive = false
	m.modal = modalSettings
	m.cfg.CloudSyncDir = "/tmp/\x1b]52;c;WA==\x07"
	m.cfg.AgentCommand = "agent\x1b]0;x\x07"
	m.svcInfo.Manager = "launchd\x1b[2J"
	settings := m.renderModal()
	assertNoForbidden(t, settings, "\x1b]52", "\x07", "\x1b[2J", "\x1b]0;")
	m.settingsMutedView = true
	m.channels[0].IsMuted = true
	muted := m.renderModal()
	assertNoForbidden(t, muted, "\x1b]52", "\x07", "\x1b[2J", "\x1b]0;")
}

func TestCopyHelpersSanitizeControlBytes(t *testing.T) {
	t.Parallel()
	st := defaultStyles()
	msg := store.Message{
		Text:       "see <https://example.com/\x1b]52;c;WA==\x07>",
		AuthorName: "alice\x07",
		Username:   "u",
		Files:      []store.FileAttachment{{Name: "file\x07.txt", Permalink: "https://files.example/\x1b[2J"}},
	}
	copyText := extractMessageCopyText(msg, nil, nil, &st)
	assertNoForbidden(t, copyText, "\x07", "\x1b[2J", "\x1b]52")
	alt, _ := extractMessageAltCopyText(msg, nil, nil, &st)
	assertNoForbidden(t, alt, "\x07", "\x1b[2J", "\x1b]52")

	fileFallback := store.Message{Files: []store.FileAttachment{{Name: "only\x07.bin"}}}
	txt := extractMessageCopyText(fileFallback, nil, nil, &st)
	assertNoForbidden(t, txt, "\x07")

	quote := store.Message{Text: "hello", AuthorName: "bob\x1b[2J"}
	altQuote, _ := extractMessageAltCopyText(quote, nil, nil, &st)
	assertNoForbidden(t, altQuote, "\x1b[2J")
}
