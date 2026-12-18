package tui

import (
	"hash/fnv"
	"image/color"
	"strings"

	"charm.land/lipgloss/v2"
)

type themeStyles struct {
	header         lipgloss.Style
	headerTopic    lipgloss.Style
	divider        lipgloss.Style
	sidebar        lipgloss.Style
	sidebarFocused lipgloss.Style
	pane           lipgloss.Style
	paneFocused    lipgloss.Style
	tabActive      lipgloss.Style
	tabInactive    lipgloss.Style
	sectionTitle   lipgloss.Style
	itemSelected   lipgloss.Style
	itemActive     lipgloss.Style
	itemUnread     lipgloss.Style
	itemMention    lipgloss.Style
	itemMuted      lipgloss.Style
	itemNormal     lipgloss.Style
	presenceOnline lipgloss.Style
	presenceAway   lipgloss.Style
	appIcon        lipgloss.Style
	badgeMention   lipgloss.Style
	badgeUnread    lipgloss.Style
	badgeDraft     lipgloss.Style
	authorPalette  []lipgloss.Style
	timestamp      lipgloss.Style
	dayDivider     lipgloss.Style
	unreadDivider  lipgloss.Style
	msgSelected    lipgloss.Style
	msgNormal      lipgloss.Style
	bold           lipgloss.Style
	italic         lipgloss.Style
	strike         lipgloss.Style
	inlineCode     lipgloss.Style
	codeBlock      lipgloss.Style
	blockquote     lipgloss.Style
	mentionText    lipgloss.Style
	channelText    lipgloss.Style
	linkText       lipgloss.Style
	reactionPill   lipgloss.Style
	threadHint     lipgloss.Style
	attachment     lipgloss.Style
	draftBanner    lipgloss.Style
	composerBox    lipgloss.Style
	composerActive lipgloss.Style
	composerSend   lipgloss.Style
	composerSendOn lipgloss.Style
	statusBar      lipgloss.Style
	statusKey      lipgloss.Style
	modal          lipgloss.Style
	subtle         lipgloss.Style
	errorText      lipgloss.Style
}

func defaultStyles() themeStyles {
	accent := lipgloss.Color("4")  // blue
	cyan := lipgloss.Color("6")    // cyan
	green := lipgloss.Color("2")   // green
	yellow := lipgloss.Color("3")  // yellow/amber
	red := lipgloss.Color("1")     // red
	magenta := lipgloss.Color("5") // magenta
	muted := lipgloss.Color("8")   // bright black / gray

	authorColors := []color.Color{
		lipgloss.Color("4"),
		lipgloss.Color("6"),
		lipgloss.Color("2"),
		lipgloss.Color("5"),
		lipgloss.Color("3"),
		lipgloss.Color("12"),
		lipgloss.Color("14"),
		lipgloss.Color("10"),
	}
	palette := make([]lipgloss.Style, len(authorColors))
	for i, c := range authorColors {
		palette[i] = lipgloss.NewStyle().Foreground(c).Bold(true)
	}

	return themeStyles{
		header:         lipgloss.NewStyle().Bold(true),
		headerTopic:    lipgloss.NewStyle().Foreground(muted),
		divider:        lipgloss.NewStyle().Foreground(muted),
		sidebar:        lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(muted).Padding(0, 1),
		sidebarFocused: lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(accent).Padding(0, 1),
		pane:           lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(muted).Padding(0, 1),
		paneFocused:    lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(accent).Padding(0, 1),
		tabActive:      lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("0")).Background(accent).Padding(0, 1),
		tabInactive:    lipgloss.NewStyle().Foreground(muted).Padding(0, 1),
		sectionTitle:   lipgloss.NewStyle().Foreground(muted).Bold(true),
		itemSelected:   lipgloss.NewStyle().Foreground(lipgloss.Color("0")).Background(accent).Bold(true),
		itemActive:     lipgloss.NewStyle().Foreground(cyan).Bold(true),
		itemUnread:     lipgloss.NewStyle().Bold(true),
		itemMention:    lipgloss.NewStyle().Foreground(red).Bold(true),
		itemMuted:      lipgloss.NewStyle().Foreground(muted),
		itemNormal:     lipgloss.NewStyle(),
		presenceOnline: lipgloss.NewStyle().Foreground(green).Bold(true),
		presenceAway:   lipgloss.NewStyle().Foreground(muted),
		appIcon:        lipgloss.NewStyle().Foreground(cyan),
		badgeMention:   lipgloss.NewStyle().Foreground(red).Bold(true),
		badgeUnread:    lipgloss.NewStyle().Foreground(yellow).Bold(true),
		badgeDraft:     lipgloss.NewStyle().Foreground(magenta).Bold(true),
		authorPalette:  palette,
		timestamp:      lipgloss.NewStyle().Foreground(muted),
		dayDivider:     lipgloss.NewStyle().Foreground(muted).Bold(true),
		unreadDivider:  lipgloss.NewStyle().Foreground(red).Bold(true),
		msgSelected:    lipgloss.NewStyle().BorderLeft(true).BorderStyle(lipgloss.ThickBorder()).BorderForeground(accent).PaddingLeft(1),
		msgNormal:      lipgloss.NewStyle().PaddingLeft(2),
		bold:           lipgloss.NewStyle().Bold(true),
		italic:         lipgloss.NewStyle().Italic(true),
		strike:         lipgloss.NewStyle().Foreground(muted),
		inlineCode:     lipgloss.NewStyle().Foreground(yellow),
		codeBlock:      lipgloss.NewStyle().BorderLeft(true).BorderStyle(lipgloss.NormalBorder()).BorderForeground(muted).PaddingLeft(1).Foreground(cyan),
		blockquote:     lipgloss.NewStyle().BorderLeft(true).BorderStyle(lipgloss.ThickBorder()).BorderForeground(muted).PaddingLeft(1),
		mentionText:    lipgloss.NewStyle().Foreground(yellow).Bold(true),
		channelText:    lipgloss.NewStyle().Foreground(cyan).Bold(true),
		linkText:       lipgloss.NewStyle().Foreground(accent),
		reactionPill:   lipgloss.NewStyle().Foreground(green).Bold(true),
		threadHint:     lipgloss.NewStyle().Foreground(cyan).Italic(true),
		attachment:     lipgloss.NewStyle().Foreground(yellow),
		draftBanner:    lipgloss.NewStyle().Foreground(lipgloss.Color("0")).Background(yellow).Bold(true).Padding(0, 1),
		composerBox:    lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(muted).Padding(0, 1),
		composerActive: lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(accent).Padding(0, 1),
		composerSend:   lipgloss.NewStyle().Foreground(muted),
		composerSendOn: lipgloss.NewStyle().Foreground(lipgloss.Color("0")).Background(green).Bold(true).Padding(0, 1),
		statusBar:      lipgloss.NewStyle().Foreground(muted).Padding(0, 1),
		statusKey:      lipgloss.NewStyle().Bold(true),
		modal:          lipgloss.NewStyle().Border(lipgloss.DoubleBorder()).BorderForeground(accent).Padding(1, 2),
		subtle:         lipgloss.NewStyle().Foreground(muted),
		errorText:      lipgloss.NewStyle().Foreground(red).Bold(true),
	}
}

func (s themeStyles) authorStyle(name string) lipgloss.Style {
	if len(s.authorPalette) == 0 {
		return lipgloss.NewStyle().Bold(true)
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(name))
	return s.authorPalette[int(h.Sum32())%len(s.authorPalette)]
}

// wrapAtomicSGR applies an SGR sequence per line without splitting grapheme
// clusters.
func wrapAtomicSGR(text, open, close string) string {
	if text == "" {
		return text
	}
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		if l != "" {
			lines[i] = open + l + close
		}
	}
	return strings.Join(lines, "\n")
}

func (s themeStyles) renderLink(text string, bold bool) string {
	st := s.linkText
	if bold {
		st = st.Bold(true)
	}
	return wrapAtomicSGR(st.Render(text), "\x1b[4m", "\x1b[24m")
}

func (s themeStyles) renderStrike(text string) string {
	return wrapAtomicSGR(s.strike.Render(text), "\x1b[9m", "\x1b[29m")
}
