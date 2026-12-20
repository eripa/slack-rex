// Package termtext provides shared sanitization for untrusted text rendered to a terminal.
package termtext

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

var (
	reANSIOSC = regexp.MustCompile(`\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)?`)
	reANSICSI = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)
	reANSIDCS = regexp.MustCompile(`\x1b[P_^X][^\x1b]*(?:\x1b\\)?`)
	reANSIEsc = regexp.MustCompile(`\x1b[@-Z\\-_]`)
)

// Sanitize removes terminal escape sequences (OSC, CSI, DCS, and two-byte ESC)
// and then any remaining control characters from s: C0 controls (U+0000-U+001F)
// except '\n' and '\t', DEL (U+007F), C1 controls (U+0080-U+009F), and invalid
// UTF-8 control bytes in 0x80-0x9F. All other runes are preserved unchanged,
// and no escape sequences are added or interpreted.
func Sanitize(s string) string {
	if s == "" {
		return ""
	}
	s = reANSIOSC.ReplaceAllString(s, "")
	s = reANSICSI.ReplaceAllString(s, "")
	s = reANSIDCS.ReplaceAllString(s, "")
	s = reANSIEsc.ReplaceAllString(s, "")
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size == 1 {
			c := s[i]
			if !isControlByte(c) {
				b.WriteByte(c)
			}
			i++
			continue
		}
		if r == '\n' || r == '\t' || !isControlRune(r) {
			b.WriteString(s[i : i+size])
		}
		i += size
	}
	return b.String()
}

func isControlByte(c byte) bool {
	if c == '\n' || c == '\t' {
		return false
	}
	return c < 0x20 || (c >= 0x7F && c <= 0x9F)
}

func isControlRune(r rune) bool {
	return r <= 0x1F || r == 0x7F || (r >= 0x80 && r <= 0x9F)
}
