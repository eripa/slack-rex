package rex

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

// InRex reports whether the current process is running inside a Rex terminal block.
func InRex() bool {
	return os.Getenv("REX_BLOCK") != ""
}

// Open opens a URL or file on the user's Rex client machine using `rex open`,
// falling back to macOS `open` / Linux `xdg-open` when outside Rex or when
// Rex Remote Control is disabled.
func Open(target string) error {
	if target == "" {
		return nil
	}
	if _, err := exec.LookPath("rex"); err == nil && InRex() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := exec.CommandContext(ctx, "rex", "open", target).Run(); err == nil {
			return nil
		}
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", target)
	default:
		cmd = exec.Command("xdg-open", target)
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		if msg := strings.TrimSpace(string(out)); msg != "" {
			return fmt.Errorf("open %s: %w (%s)", target, err, msg)
		}
		return fmt.Errorf("open %s: %w", target, err)
	}
	return nil
}

// PopOutTab opens a dedicated Rex tab running `slack-rex tui` focused on one channel/thread.
func PopOutTab(label, teamID, channelID, threadTS string) error {
	bin, err := os.Executable()
	if err != nil {
		bin = "slack-rex"
	}
	args := []string{"window", "new", label, "--", bin, "tui", "--channel", channelID}
	if teamID != "" {
		args = append(args, "--team", teamID)
	}
	if threadTS != "" {
		args = append(args, "--thread", threadTS)
	}
	cmd := exec.Command("rex", args...)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("rex window new: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// PopOutFloat opens a Rex floating layer running `slack-rex tui` focused on one channel/thread.
func PopOutFloat(label, teamID, channelID, threadTS string) error {
	bin, err := os.Executable()
	if err != nil {
		bin = "slack-rex"
	}
	tuiCmd := []string{bin, "tui", "--channel", channelID}
	if teamID != "" {
		tuiCmd = append(tuiCmd, "--team", teamID)
	}
	if threadTS != "" {
		tuiCmd = append(tuiCmd, "--thread", threadTS)
	}
	payload := map[string]any{
		"bounds": []float64{0.15, 0.1, 0.7, 0.8},
		"focus":  true,
		"layout": map[string]any{
			"block": map[string]any{
				"flavor": "com.superlogical.terminal.shell",
				"label":  label,
				"options": map[string]any{
					"command": tuiCmd,
					"shell":   "none",
				},
			},
		},
	}
	raw, _ := json.Marshal(payload)
	args := []string{"api", "call"}
	if blk := os.Getenv("REX_BLOCK"); blk != "" {
		args = append(args, "-s", blk)
	}
	args = append(args, "session.new_layer", string(raw))
	cmd := exec.Command("rex", args...)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("rex session.new_layer: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// EncodeKittyPNG encodes raw PNG bytes into a direct Kitty Graphics Protocol escape sequence
// supported natively by Rex's libghostty terminal core.
func EncodeKittyPNG(pngData []byte, cols, rows int) string {
	if len(pngData) == 0 {
		return ""
	}
	encoded := base64.StdEncoding.EncodeToString(pngData)
	const chunkSize = 4096
	var b strings.Builder
	for i := 0; i < len(encoded); i += chunkSize {
		end := i + chunkSize
		more := 1
		if end >= len(encoded) {
			end = len(encoded)
			more = 0
		}
		chunk := encoded[i:end]
		if i == 0 {
			b.WriteString(fmt.Sprintf("\x1b_Ga=T,f=100,c=%d,r=%d,q=2,m=%d;%s\x1b\\", cols, rows, more, chunk))
		} else {
			b.WriteString(fmt.Sprintf("\x1b_Gm=%d;%s\x1b\\", more, chunk))
		}
	}
	return b.String()
}

// Kitty Unicode Placeholder base character and official row/column diacritic table (first 32 indices).
const kittyPlaceholderRune = '\U0010EEEE'

var kittyDiacritics = []rune{
	0x0305, 0x030D, 0x030E, 0x0310, 0x0312, 0x033D, 0x033E, 0x033F,
	0x0346, 0x034A, 0x034B, 0x034C, 0x0350, 0x0351, 0x0352, 0x0357,
	0x035B, 0x0363, 0x0364, 0x0365, 0x0366, 0x0367, 0x0368, 0x0369,
	0x036A, 0x036B, 0x036C, 0x036D, 0x036E, 0x036F, 0x0483, 0x0484,
}

// EncodeKittyVirtualPNG transmits raw PNG bytes and creates a virtual placement (U=1)
// with the given 24-bit image ID so it can be rendered anywhere inside a TUI grid using
// RenderKittyPlaceholderGrid without moving the cursor or fighting Bubble Tea redraws.
func EncodeKittyVirtualPNG(id uint32, pngData []byte, cols, rows int) string {
	if len(pngData) == 0 || id == 0 {
		return ""
	}
	encoded := base64.StdEncoding.EncodeToString(pngData)
	const chunkSize = 4096
	var b strings.Builder
	for i := 0; i < len(encoded); i += chunkSize {
		end := i + chunkSize
		more := 1
		if end >= len(encoded) {
			end = len(encoded)
			more = 0
		}
		chunk := encoded[i:end]
		if i == 0 {
			b.WriteString(fmt.Sprintf("\x1b_Ga=T,U=1,f=100,t=d,i=%d,c=%d,r=%d,q=2,m=%d;%s\x1b\\", id, cols, rows, more, chunk))
		} else {
			b.WriteString(fmt.Sprintf("\x1b_Gm=%d;%s\x1b\\", more, chunk))
		}
	}
	return b.String()
}

// RenderKittyPlaceholderGrid produces `rows` lines of `cols` U+10EEEE Unicode placeholder
// cells colored with the 24-bit RGB encoding of `id`.
func RenderKittyPlaceholderGrid(id uint32, cols, rows int) string {
	if id == 0 || cols <= 0 || rows <= 0 {
		return ""
	}
	if rows > len(kittyDiacritics) {
		rows = len(kittyDiacritics)
	}
	rVal := (id >> 16) & 0xFF
	gVal := (id >> 8) & 0xFF
	bVal := id & 0xFF
	fg := fmt.Sprintf("\x1b[38;2;%d;%d;%dm", rVal, gVal, bVal)
	col0 := kittyDiacritics[0]
	tail := strings.Repeat(string(kittyPlaceholderRune), cols-1)

	lines := make([]string, rows)
	for r := 0; r < rows; r++ {
		lines[r] = fg + string([]rune{kittyPlaceholderRune, kittyDiacritics[r], col0}) + tail + "\x1b[39m"
	}
	return strings.Join(lines, "\n")
}

// DeleteAllKittyImages clears all uploaded Kitty graphics images from the terminal.
func DeleteAllKittyImages() string {
	return "\x1b_Ga=d,d=a,q=2\x1b\\"
}

// EncodeOSC52 formats an OSC 52 clipboard write sequence supported by Rex, Ghostty, Kitty,
// iTerm2, and SSH sessions.
func EncodeOSC52(text string) string {
	return "\x1b]52;c;" + base64.StdEncoding.EncodeToString([]byte(text)) + "\x1b\\"
}

// CopyClipboard writes text to the local OS clipboard (pbcopy on macOS, wl-copy/xclip/xsel
// on Linux) and returns the OSC 52 sequence so remote terminals also receive it.
func CopyClipboard(text string) (string, error) {
	osc52 := EncodeOSC52(text)
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("pbcopy")
	default:
		if _, err := exec.LookPath("wl-copy"); err == nil {
			cmd = exec.Command("wl-copy")
		} else if _, err := exec.LookPath("xclip"); err == nil {
			cmd = exec.Command("xclip", "-selection", "clipboard")
		} else if _, err := exec.LookPath("xsel"); err == nil {
			cmd = exec.Command("xsel", "--clipboard", "--input")
		}
	}
	if cmd != nil {
		cmd.Stdin = strings.NewReader(text)
		if err := cmd.Run(); err != nil {
			return osc52, err
		}
	}
	return osc52, nil
}
