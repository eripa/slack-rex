package notify

import "testing"

func TestCleanTextStripsTerminalControls(t *testing.T) {
	t.Parallel()
	got := cleanText("Hel\x1blo\x07 \u009b2J world", 100)
	if got != "Hello 2J world" {
		t.Fatalf("cleanText control stripping: got %q want %q", got, "Hello 2J world")
	}
	if got := cleanText("keep\nnewlines\tand spaces", 100); got != "keep newlines and spaces" {
		t.Fatalf("cleanText should keep existing whitespace collapse: got %q", got)
	}
}
