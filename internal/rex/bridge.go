package rex

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// InRex reports whether the current process is running inside a Rex terminal block.
func InRex() bool {
	return os.Getenv("REX_BLOCK") != ""
}

// SupportsKittyPlaceholders reports whether the current terminal supports Kitty Graphics
// Unicode virtual placements (U+10EEEE), avoiding tofu glyphs on terminals like Terminal.app
// or Alacritty. Inline images & avatars still render everywhere via Bubble Tea v2's half-block fallback.
func SupportsKittyPlaceholders() bool {
	if v := os.Getenv("SLACK_REX_KITTY_EMOJIS"); v != "" {
		return v == "1" || strings.EqualFold(v, "true")
	}
	if InRex() || os.Getenv("KITTY_WINDOW_ID") != "" || os.Getenv("GHOSTTY_RESOURCES_DIR") != "" {
		return true
	}
	tp := strings.ToLower(os.Getenv("TERM_PROGRAM"))
	if tp == "ghostty" || tp == "wezterm" || tp == "kitty" {
		return true
	}
	term := strings.ToLower(os.Getenv("TERM"))
	return strings.Contains(term, "kitty") || strings.Contains(term, "ghostty")
}

// TerminalHost returns a human-readable name for the detected multiplexer/terminal host
// used for pop-out tabs & floating panes ("Rex", "tmux", "Zellij", "Kitty", "WezTerm", or "").
func TerminalHost() string {
	switch {
	case InRex():
		return "Rex"
	case os.Getenv("TMUX") != "":
		return "tmux"
	case os.Getenv("ZELLIJ") != "":
		return "Zellij"
	case os.Getenv("KITTY_WINDOW_ID") != "":
		return "Kitty"
	case os.Getenv("WEZTERM_PANE") != "":
		return "WezTerm"
	default:
		return ""
	}
}

// Open opens a URL or file on the user's Rex client machine using `rex open`,
// falling back to macOS `open` / Linux `xdg-open` when outside Rex or when
// Rex Remote Control is disabled.
func Open(target string) error {
	if target == "" {
		return nil
	}
	if strings.HasPrefix(target, "-") {
		return fmt.Errorf("refusing to open target starting with '-': %s", target)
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
		cmd = exec.Command("open", "--", target)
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

func buildPopOutArgv(teamID, channelID, threadTS string) []string {
	bin, err := os.Executable()
	if err != nil {
		bin = "slack-rex"
	}
	argv := []string{bin, "tui", "--channel", channelID}
	if teamID != "" {
		argv = append(argv, "--team", teamID)
	}
	if threadTS != "" {
		argv = append(argv, "--thread", threadTS)
	}
	return argv
}

// PopOutTab opens a dedicated tab/window running `slack-rex tui` focused on one channel/thread.
// Works natively in Rex, tmux, Zellij, Kitty, and WezTerm.
func PopOutTab(label, teamID, channelID, threadTS string) error {
	tuiCmd := buildPopOutArgv(teamID, channelID, threadTS)
	switch TerminalHost() {
	case "Rex":
		args := append([]string{"window", "new", label, "--"}, tuiCmd...)
		cmd := exec.Command("rex", args...)
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("rex window new: %w (%s)", err, strings.TrimSpace(string(out)))
		}
		return nil
	case "tmux":
		args := append([]string{"new-window", "-n", label, "--"}, tuiCmd...)
		cmd := exec.Command("tmux", args...)
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("tmux new-window: %w (%s)", err, strings.TrimSpace(string(out)))
		}
		return nil
	case "Zellij":
		args := append([]string{"run", "--name", label, "--"}, tuiCmd...)
		cmd := exec.Command("zellij", args...)
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("zellij run: %w (%s)", err, strings.TrimSpace(string(out)))
		}
		return nil
	case "Kitty":
		args := append([]string{"@", "launch", "--type=tab", "--tab-title", label}, tuiCmd...)
		cmd := exec.Command("kitty", args...)
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("kitty launch tab: %w (%s)", err, strings.TrimSpace(string(out)))
		}
		return nil
	case "WezTerm":
		args := append([]string{"cli", "spawn", "--"}, tuiCmd...)
		cmd := exec.Command("wezterm", args...)
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("wezterm spawn: %w (%s)", err, strings.TrimSpace(string(out)))
		}
		return nil
	default:
		return fmt.Errorf("pop-out tabs require Rex, tmux, Zellij, Kitty, or WezTerm (or run `slack-rex tui --channel %s` in another window)", channelID)
	}
}

// PopOutFloat opens a floating pane/popup running `slack-rex tui` focused on one channel/thread.
// Works natively in Rex, tmux (display-popup), Zellij (--floating), and Kitty (overlay).
func PopOutFloat(label, teamID, channelID, threadTS string) error {
	tuiCmd := buildPopOutArgv(teamID, channelID, threadTS)
	switch TerminalHost() {
	case "Rex":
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
	case "tmux":
		args := append([]string{"display-popup", "-E", "-w", "76%", "-h", "84%", "-T", label, "--"}, tuiCmd...)
		cmd := exec.Command("tmux", args...)
		if err := cmd.Start(); err != nil {
			return fmt.Errorf("tmux display-popup: %w", err)
		}
		return nil
	case "Zellij":
		args := append([]string{"run", "--floating", "--name", label, "--"}, tuiCmd...)
		cmd := exec.Command("zellij", args...)
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("zellij floating pane: %w (%s)", err, strings.TrimSpace(string(out)))
		}
		return nil
	case "Kitty":
		args := append([]string{"@", "launch", "--type=overlay", "--title", label}, tuiCmd...)
		cmd := exec.Command("kitty", args...)
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("kitty overlay: %w (%s)", err, strings.TrimSpace(string(out)))
		}
		return nil
	default:
		return fmt.Errorf("floating pop-outs require Rex, tmux, Zellij, or Kitty (or run `slack-rex tui --channel %s` in another window)", channelID)
	}
}

// FindBin locates the installed rex CLI binary in PATH or standard install locations.
// Returns "" if not found.
func FindBin() string {
	if p, err := exec.LookPath("rex"); err == nil && p != "" {
		return p
	}
	home, _ := os.UserHomeDir()
	for _, c := range []string{
		filepath.Join(home, "Library", "Application Support", "com.superlogical.rex", "RexServer", "Versions", "Current", "Rex Server.app", "Contents", "MacOS", "rex"),
		"/opt/homebrew/bin/rex",
		"/usr/local/bin/rex",
	} {
		if info, err := os.Stat(c); err == nil && !info.IsDir() {
			return c
		}
	}
	return ""
}

func findRexBin() string {
	if p := FindBin(); p != "" {
		return p
	}
	return "rex"
}

// SplitCommand opens a side-by-side split pane running argv in the detected multiplexer
// (Rex, tmux, Zellij, Kitty, or WezTerm). Returns (false, nil) on standalone terminals so
// callers can fall back to an inline subshell (e.g., tea.ExecProcess).
func SplitCommand(label, cwd string, argv []string) (bool, error) {
	if len(argv) == 0 {
		return false, fmt.Errorf("split command requires an executable")
	}
	switch TerminalHost() {
	case "Rex":
		args := []string{"split", "--split=right", "--ratio=45", "--focus"}
		if blk := os.Getenv("REX_BLOCK"); blk != "" {
			args = append(args, "-b", blk)
		}
		if label != "" {
			args = append(args, "--label", label)
		}
		if cwd != "" {
			args = append(args, "--cwd", cwd)
		}
		args = append(args, "--")
		args = append(args, argv...)
		cmd := exec.Command(findRexBin(), args...)
		if out, err := cmd.CombinedOutput(); err != nil {
			return false, fmt.Errorf("rex split: %w (%s)", err, strings.TrimSpace(string(out)))
		}
		return true, nil
	case "tmux":
		args := []string{"split-window", "-h"}
		if cwd != "" {
			args = append(args, "-c", cwd)
		}
		args = append(args, "--")
		args = append(args, argv...)
		cmd := exec.Command("tmux", args...)
		if out, err := cmd.CombinedOutput(); err != nil {
			return false, fmt.Errorf("tmux split-window: %w (%s)", err, strings.TrimSpace(string(out)))
		}
		return true, nil
	case "Zellij":
		args := []string{"run", "--direction", "right"}
		if label != "" {
			args = append(args, "--name", label)
		}
		if cwd != "" {
			args = append(args, "--cwd", cwd)
		}
		args = append(args, "--")
		args = append(args, argv...)
		cmd := exec.Command("zellij", args...)
		if out, err := cmd.CombinedOutput(); err != nil {
			return false, fmt.Errorf("zellij run: %w (%s)", err, strings.TrimSpace(string(out)))
		}
		return true, nil
	case "Kitty":
		args := []string{"@", "launch", "--type=window"}
		if label != "" {
			args = append(args, "--title", label)
		}
		if cwd != "" {
			args = append(args, "--cwd", cwd)
		}
		args = append(args, argv...)
		cmd := exec.Command("kitty", args...)
		if out, err := cmd.CombinedOutput(); err != nil {
			return false, fmt.Errorf("kitty launch: %w (%s)", err, strings.TrimSpace(string(out)))
		}
		return true, nil
	case "WezTerm":
		args := []string{"cli", "split-pane", "--right"}
		if cwd != "" {
			args = append(args, "--cwd", cwd)
		}
		args = append(args, "--")
		args = append(args, argv...)
		cmd := exec.Command("wezterm", args...)
		if out, err := cmd.CombinedOutput(); err != nil {
			return false, fmt.Errorf("wezterm split-pane: %w (%s)", err, strings.TrimSpace(string(out)))
		}
		return true, nil
	default:
		return false, nil
	}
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
