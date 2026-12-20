package rex

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/kvkenyon/slack-rex/internal/rpc"
	"github.com/kvkenyon/slack-rex/internal/store"
)

var (
	reANSIOSC = regexp.MustCompile(`\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)?`)
	reANSICSI = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)
	reANSIDCS = regexp.MustCompile(`\x1b[P_^X][^\x1b]*(?:\x1b\\)?`)
	reANSIEsc = regexp.MustCompile(`\x1b[@-Z\\-_]`)
)

// SanitizeTerminalText strips terminal escape sequences (OSC, CSI, DCS, etc.) and
// C0/C1/DEL control characters (preserving '\n' and '\t') from untrusted strings
// before rendering to a terminal or CLI output.
func SanitizeTerminalText(s string) string {
	if s == "" {
		return ""
	}
	s = reANSIOSC.ReplaceAllString(s, "")
	s = reANSICSI.ReplaceAllString(s, "")
	s = reANSIDCS.ReplaceAllString(s, "")
	s = reANSIEsc.ReplaceAllString(s, "")
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r == '\n' || r == '\t' {
			b.WriteRune(r)
			continue
		}
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// isSafeHyperlinkURL checks that rawURL uses an allowed scheme (http, https, mailto)
// and contains no C0/C1/DEL control characters that could break out of OSC 8.
func isSafeHyperlinkURL(rawURL string) bool {
	if rawURL == "" {
		return false
	}
	for _, r := range rawURL {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			return false
		}
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		return u.Host != ""
	case "mailto":
		return u.Opaque != "" || u.Path != ""
	default:
		return false
	}
}

// OSC 7501 Program Status states & kinds (per Rex Program Status Protocol 0.4).
const (
	StateIdle    = "idle"
	StateWorking = "working"
	StateDone    = "done"
	StateBlocked = "blocked"
	StateError   = "error"
	StateClear   = "clear"

	KindPermission = "permission"
	KindQuestion   = "question"
	KindAuth       = "auth"
)

// StatusReport represents one OSC 7501 status update.
type StatusReport struct {
	State string
	ID    string
	Kind  string
	App   string
	Title string
	Msg   string
}

var reInvalidIDSeg = regexp.MustCompile(`[^A-Za-z0-9_.+-]+`)

// SanitizeID ensures an OSC 7501 hierarchical record ID matches the protocol grammar
// (segments of [A-Za-z0-9_.+-]{1,32}, max 8 segments, max 128 bytes total).
func SanitizeID(parts ...string) string {
	cleaned := make([]string, 0, len(parts))
	for _, p := range parts {
		s := reInvalidIDSeg.ReplaceAllString(p, "-")
		s = strings.Trim(s, "-")
		if s == "" {
			s = "item"
		}
		if len(s) > 32 {
			s = s[:32]
		}
		cleaned = append(cleaned, s)
		if len(cleaned) == 8 {
			break
		}
	}
	joined := strings.Join(cleaned, "/")
	if len(joined) > 128 {
		joined = joined[:128]
		joined = strings.TrimRight(joined, "/")
	}
	return joined
}

// sanitizeFreeText removes control characters (U+0000..U+001F, U+007F..U+009F)
// required by OSC 7501 / OSC 7577 and enforces a UTF-8 byte cap.
func sanitizeFreeText(s string, maxBytes int) string {
	var b strings.Builder
	b.Grow(len(s))
	lastSpace := false
	for _, r := range s {
		if r <= 0x1F || (r >= 0x7F && r <= 0x9F) {
			if !lastSpace {
				b.WriteByte(' ')
				lastSpace = true
			}
			continue
		}
		if unicode.IsSpace(r) {
			if !lastSpace {
				b.WriteByte(' ')
				lastSpace = true
			}
			continue
		}
		b.WriteRune(r)
		lastSpace = false
	}
	out := strings.TrimSpace(b.String())
	if len(out) <= maxBytes {
		return out
	}
	// Truncate cleanly on a rune boundary.
	res := out[:maxBytes]
	for len(res) > 0 && !isValidUTF8End(res) {
		res = res[:len(res)-1]
	}
	return strings.TrimSpace(res)
}

func isValidUTF8End(s string) bool {
	if len(s) == 0 {
		return true
	}
	for i := len(s) - 1; i >= 0 && i >= len(s)-4; i-- {
		if (s[i] & 0xC0) != 0x80 {
			// Found leading byte; verify rune fits.
			r := []rune(s[i:])
			return len(r) == 1 && r[0] != unicode.ReplacementChar
		}
	}
	return false
}

// EncodeStatus formats an OSC 7501 sequence.
func EncodeStatus(r StatusReport) string {
	parts := []string{"state=" + r.State}
	if r.ID != "" {
		parts = append(parts, "id="+r.ID)
	}
	if r.State == StateBlocked && r.Kind != "" {
		parts = append(parts, "kind="+r.Kind)
	}
	if r.App != "" {
		parts = append(parts, "app="+r.App)
	}
	if r.Title != "" {
		clean := sanitizeFreeText(r.Title, 180)
		if clean != "" {
			parts = append(parts, "title="+base64.StdEncoding.EncodeToString([]byte(clean)))
		}
	}
	if r.Msg != "" {
		clean := sanitizeFreeText(r.Msg, 512)
		if clean != "" {
			parts = append(parts, "msg="+base64.StdEncoding.EncodeToString([]byte(clean)))
		}
	}
	return "\x1b]7501;" + strings.Join(parts, ":") + "\x1b\\"
}

// StatusTracker diffs Slack inbox/auth state and emits minimal OSC 7501 updates to a terminal writer.
type StatusTracker struct {
	w      io.Writer
	active map[string]string // id -> encoded sequence
	root   string
}

// NewStatusTracker creates a tracker that writes OSC 7501 sequences to w.
func NewStatusTracker(w io.Writer) *StatusTracker {
	return &StatusTracker{
		w:      w,
		active: make(map[string]string),
	}
}

// Sync updates Rex's OSC 7501 records for mentions, DMs, drafts, auth errors, and an
// aggregated summary pill for unmuted unread channels so the Rex session pill reflects all unreads.
func (t *StatusTracker) Sync(items []store.InboxItem, workspaces []rpc.WorkspaceStatus) {
	if t == nil || t.w == nil {
		return
	}
	next := make(map[string]string)

	for _, ws := range workspaces {
		if ws.AuthError != "" {
			id := SanitizeID("auth", ws.TeamID)
			next[id] = EncodeStatus(StatusReport{
				State: StateBlocked,
				Kind:  KindAuth,
				ID:    id,
				App:   "slack",
				Title: ws.TeamName,
				Msg:   "Session expired — run `slack-rex auth`",
			})
		}
	}

	attentionCount := 0
	unreadChanCount := 0
	unreadMsgTotal := 0
	draftCount := 0
	var unreadNames []string

	for _, it := range items {
		if it.IsMuted && it.MentionCount == 0 && it.DraftText == "" {
			continue
		}
		switch it.Priority {
		case "mention", "dm":
			attentionCount++
			id := SanitizeID(it.Priority, it.TeamID, it.ChannelID)
			msg := it.Preview
			if it.Author != "" && it.Kind != "dm" {
				msg = it.Author + ": " + msg
			}
			if msg == "" {
				msg = fmt.Sprintf("%d unread", it.UnreadCount)
			}
			title := it.ChannelName
			if it.MentionCount > 0 {
				title = fmt.Sprintf("%s (@%d)", it.ChannelName, it.MentionCount)
			} else if it.UnreadCount > 1 {
				title = fmt.Sprintf("%s (%d)", it.ChannelName, it.UnreadCount)
			}
			next[id] = EncodeStatus(StatusReport{
				State: StateBlocked,
				Kind:  KindQuestion,
				ID:    id,
				App:   "slack",
				Title: title,
				Msg:   msg,
			})
		case "draft":
			draftCount++
		default:
			if it.UnreadCount > 0 {
				unreadChanCount++
				unreadMsgTotal += it.UnreadCount
				if it.ChannelName != "" {
					unreadNames = append(unreadNames, it.ChannelName)
				}
			}
		}
	}

	if unreadChanCount > 0 {
		id := SanitizeID("unread", "channels")
		title := fmt.Sprintf("%d unread", unreadChanCount)
		if unreadMsgTotal > unreadChanCount {
			title = fmt.Sprintf("%d unread (%d msgs)", unreadChanCount, unreadMsgTotal)
		}
		previewNames := unreadNames
		extra := ""
		if len(previewNames) > 3 {
			extra = fmt.Sprintf(" +%d more", len(previewNames)-3)
			previewNames = previewNames[:3]
		}
		next[id] = EncodeStatus(StatusReport{
			State: StateBlocked,
			Kind:  KindQuestion,
			ID:    id,
			App:   "slack",
			Title: title,
			Msg:   strings.Join(previewNames, ", ") + extra,
		})
	}

	if draftCount > 0 {
		id := SanitizeID("drafts", "pending")
		label := "1 draft"
		if draftCount > 1 {
			label = fmt.Sprintf("%d drafts", draftCount)
		}
		next[id] = EncodeStatus(StatusReport{
			State: StateBlocked,
			Kind:  KindQuestion,
			ID:    id,
			App:   "slack",
			Title: label,
			Msg:   "Staged Slack reply waiting for review",
		})
	}

	var buf strings.Builder
	// Clear resolved records first.
	for id := range t.active {
		if _, still := next[id]; !still {
			buf.WriteString(EncodeStatus(StatusReport{State: StateClear, ID: id}))
		}
	}
	// Emit new/updated child records.
	for id, seq := range next {
		if t.active[id] != seq {
			buf.WriteString(seq)
		}
	}
	t.active = next

	// Update root record so Rex shows Slack's live summary cleanly.
	var summaryParts []string
	if attentionCount > 0 {
		summaryParts = append(summaryParts, fmt.Sprintf("%d DM/mention", attentionCount))
	}
	if unreadChanCount > 0 {
		summaryParts = append(summaryParts, fmt.Sprintf("%d unread", unreadChanCount))
	}
	if draftCount > 0 {
		summaryParts = append(summaryParts, fmt.Sprintf("%d draft", draftCount))
	}
	rootMsg := "Inbox zero"
	if len(summaryParts) > 0 {
		rootMsg = strings.Join(summaryParts, " · ")
	}
	rootSeq := EncodeStatus(StatusReport{
		State: StateIdle,
		App:   "slack",
		Msg:   rootMsg,
	})
	if rootSeq != t.root {
		buf.WriteString(rootSeq)
		t.root = rootSeq
	}

	if buf.Len() > 0 {
		_, _ = io.WriteString(t.w, buf.String())
	}
}

// SyncZen suppresses all pulsing unread/mention/DM records in Rex and shows a single calm
// idle Zen Mode pill so deep work is never interrupted by glowing attention badges.
func (t *StatusTracker) SyncZen(until int64) {
	if t == nil || t.w == nil {
		return
	}
	var buf strings.Builder
	for id := range t.active {
		buf.WriteString(EncodeStatus(StatusReport{State: StateClear, ID: id}))
	}
	t.active = make(map[string]string)

	msg := "Zen mode (notifications paused)"
	if until > 0 {
		rem := time.Until(time.Unix(until, 0)).Round(time.Minute)
		if rem < time.Minute {
			rem = time.Minute
		}
		if rem >= time.Hour {
			h := int(rem / time.Hour)
			m := int((rem % time.Hour) / time.Minute)
			if m > 0 {
				msg = fmt.Sprintf("Zen %dh%dm", h, m)
			} else {
				msg = fmt.Sprintf("Zen %dh", h)
			}
		} else {
			msg = fmt.Sprintf("Zen %dm", int(rem/time.Minute))
		}
	}
	rootSeq := EncodeStatus(StatusReport{
		State: StateIdle,
		App:   "slack",
		Msg:   msg,
	})
	if rootSeq != t.root {
		buf.WriteString(rootSeq)
		t.root = rootSeq
	}
	if buf.Len() > 0 {
		_, _ = io.WriteString(t.w, buf.String())
	}
}

// ClearAll clears every OSC 7501 record on exit.
func (t *StatusTracker) ClearAll() {
	if t == nil || t.w == nil {
		return
	}
	_, _ = io.WriteString(t.w, EncodeStatus(StatusReport{State: StateClear}))
	t.active = make(map[string]string)
	t.root = ""
}

// EncodeResume formats an OSC 7577 Program Resume report signed with OSC7577_TOKEN.
// Returns "" if OSC7577_TOKEN is not set in the environment.
func EncodeResume(pid int, now time.Time, argv []string, cwd string, token string) string {
	if token == "" || len(argv) == 0 {
		return ""
	}
	encodedArgs := make([]string, 0, len(argv))
	for _, a := range argv {
		clean := sanitizeFreeText(a, 1024)
		encodedArgs = append(encodedArgs, base64.StdEncoding.EncodeToString([]byte(clean)))
	}
	parts := []string{
		"pid=" + strconv.Itoa(pid),
		"time=" + strconv.FormatInt(now.Unix(), 10),
		"argv=" + strings.Join(encodedArgs, ","),
	}
	if cwd != "" {
		parts = append(parts, "cwd="+base64.StdEncoding.EncodeToString([]byte(cwd)))
	}
	body := strings.Join(parts, ":")
	sum := sha256.Sum256([]byte(body + ":" + token))
	return "\x1b]7577;" + body + ":mac=" + hex.EncodeToString(sum[:]) + "\x1b\\"
}

// EmitResume writes an OSC 7577 resume record using the current process's OSC7577_TOKEN if present.
func EmitResume(w io.Writer, argv []string) {
	token := os.Getenv("OSC7577_TOKEN")
	if token == "" || w == nil {
		return
	}
	cwd, _ := os.Getwd()
	if seq := EncodeResume(os.Getpid(), time.Now(), argv, cwd, token); seq != "" {
		_, _ = io.WriteString(w, seq)
	}
}

// EmitResumeClear clears any OSC 7577 record on graceful exit.
func EmitResumeClear(w io.Writer) {
	token := os.Getenv("OSC7577_TOKEN")
	if token == "" || w == nil {
		return
	}
	body := fmt.Sprintf("pid=%d:time=%d:clear=1", os.Getpid(), time.Now().Unix())
	sum := sha256.Sum256([]byte(body + ":" + token))
	_, _ = io.WriteString(w, "\x1b]7577;"+body+":mac="+hex.EncodeToString(sum[:])+"\x1b\\")
}

// Hyperlink wraps label in an OSC 8 terminal hyperlink after validating that rawURL
// uses a safe scheme (http, https, or mailto) and contains no control characters.
func Hyperlink(rawURL, label string) string {
	if !isSafeHyperlinkURL(rawURL) {
		return label
	}
	return "\x1b]8;;" + rawURL + "\x1b\\" + label + "\x1b]8;;\x1b\\"
}

// WindowTitle returns an OSC 2 sequence to update Rex's tab/pane title.
func WindowTitle(title string) string {
	clean := sanitizeFreeText(title, 128)
	return "\x1b]2;" + clean + "\x1b\\"
}

// Notify returns an OSC 777 desktop notification sequence supported natively by Rex.
func Notify(title, body string) string {
	t := strings.ReplaceAll(sanitizeFreeText(title, 96), ";", " ")
	b := strings.ReplaceAll(sanitizeFreeText(body, 256), ";", " ")
	return "\x1b]777;notify;" + t + ";" + b + "\x1b\\"
}
