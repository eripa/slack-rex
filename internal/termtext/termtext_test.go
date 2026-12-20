package termtext

import "testing"

func TestSanitize(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"plain", "hello world", "hello world"},
		{"preserves newline tab", "a\nb\tc", "a\nb\tc"},
		{"drops osc and csi", "hi \x1b]52;c;WA==\x07 there \x1b[2J", "hi  there "},
		{"drops dcs and esc", "a\x1bPpayload\x1b\\b\x1bMc", "abc"},
		{"drops null del c1", "a\x00b\x7fc\u009b2J", "abc2J"},
		{"drops invalid control bytes", "a\x80\x9fb", "ab"},
		{"drops cr and bell", "a\rb\x07c", "abc"},
		{"preserves unicode emoji", "héllo 🚀 中文", "héllo 🚀 中文"},
		{"preserves tabs and newlines around controls", "\x1b[31mred\x1b[0m\n\tkeep", "red\n\tkeep"},
	}
	for _, tc := range cases {
		if got := Sanitize(tc.in); got != tc.want {
			t.Fatalf("%s: Sanitize(%q) = %q, want %q", tc.name, tc.in, got, tc.want)
		}
	}
}
