package tui

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"math"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/kvkenyon/slack-rex/internal/rex"
	"github.com/kvkenyon/slack-rex/internal/store"
)

// IsImageAttachment returns true if a Slack file attachment is a viewable image.
func IsImageAttachment(f store.FileAttachment) bool {
	mt := strings.ToLower(f.Mimetype)
	if strings.HasPrefix(mt, "image/") {
		return true
	}
	switch strings.ToLower(f.Filetype) {
	case "png", "jpg", "jpeg", "gif":
		return true
	}
	return false
}

// BestImageDownloadURL picks the sharpest thumbnail/source URL for inline rendering.
func BestImageDownloadURL(f store.FileAttachment) string {
	for _, u := range []string{f.Thumb720, f.Thumb480, f.Thumb360, f.URLPrivate, f.URLPrivateDownload} {
		if u != "" {
			return u
		}
	}
	return ""
}

// PrepareInlineImage decodes a local PNG/JPEG/GIF file, computes aspect-preserving
// terminal cell dimensions within (maxCols, maxRows), and returns PNG bytes.
func PrepareInlineImage(path string, maxCols, maxRows int) ([]byte, int, int, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, 0, 0, err
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return nil, 0, 0, err
	}
	cols, rows := fitImageCells(cfg.Width, cfg.Height, maxCols, maxRows)

	if format == "png" {
		return raw, cols, rows, nil
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, 0, 0, err
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, 0, 0, err
	}
	return buf.Bytes(), cols, rows, nil
}

// fitImageCells preserves an image's aspect ratio assuming terminal cells are ~2x taller than wide.
func fitImageCells(imgW, imgH, maxCols, maxRows int) (int, int) {
	if maxCols < 8 {
		maxCols = 8
	}
	if maxRows < 3 {
		maxRows = 3
	}
	if imgW <= 0 || imgH <= 0 {
		return minInt(32, maxCols), minInt(8, maxRows)
	}
	// Each terminal cell has width:height ≈ 1:2, so aspect in cells is (imgW/imgH)*2.
	cellAspect := (float64(imgW) / float64(imgH)) * 2.0

	rows := maxRows
	cols := int(math.Round(float64(rows) * cellAspect))
	if cols > maxCols {
		cols = maxCols
		rows = int(math.Round(float64(cols) / cellAspect))
	}
	if cols < 6 {
		cols = 6
	}
	if rows < 3 {
		rows = 3
	}
	if rows > maxRows {
		rows = maxRows
	}
	if cols > maxCols {
		cols = maxCols
	}
	return cols, rows
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// PrepareEmojiPNG loads a custom Slack emoji image (PNG/GIF/JPEG/WebP) and returns PNG bytes
// ready for a crisp 2x1 inline Kitty virtual placement.
func PrepareEmojiPNG(path string) ([]byte, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(raw) >= 8 && string(raw[:8]) == "\x89PNG\r\n\x1a\n" {
		return raw, nil
	}
	if img, _, err := image.Decode(bytes.NewReader(raw)); err == nil {
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err == nil {
			return buf.Bytes(), nil
		}
	}
	// Fallback on macOS: convert WebP / AVIF / HEIC custom emojis to PNG via native `sips`.
	if runtime.GOOS == "darwin" {
		outPNG := path + ".converted.png"
		if err := exec.Command("/usr/bin/sips", "-s", "format", "png", path, "--out", outPNG).Run(); err == nil {
			defer os.Remove(outPNG)
			if converted, rerr := os.ReadFile(outPNG); rerr == nil && len(converted) > 0 {
				return converted, nil
			}
		}
	}
	return nil, errors.New("unsupported custom emoji image format")
}

// DecodeImageFile loads a local PNG/JPEG/GIF (or WebP/HEIC via macOS sips fallback)
// into a standard image.Image ready for Bubble Tea v2's native View.Images framebuffer.
func DecodeImageFile(path string) (image.Image, int, int, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, 0, 0, err
	}
	if img, _, err := image.Decode(bytes.NewReader(raw)); err == nil {
		b := img.Bounds()
		return img, b.Dx(), b.Dy(), nil
	}
	if runtime.GOOS == "darwin" {
		outPNG := path + ".decoded.png"
		if err := exec.Command("/usr/bin/sips", "-s", "format", "png", path, "--out", outPNG).Run(); err == nil {
			defer os.Remove(outPNG)
			if conv, rerr := os.ReadFile(outPNG); rerr == nil {
				if img, _, derr := image.Decode(bytes.NewReader(conv)); derr == nil {
					b := img.Bounds()
					return img, b.Dx(), b.Dy(), nil
				}
			}
		}
	}
	return nil, 0, 0, errors.New("unsupported image format")
}

// AvatarCacheFilename builds a deterministic local cache filename for an avatar URL.
func AvatarCacheFilename(avatarURL string) string {
	sum := sha256.Sum256([]byte(avatarURL))
	ext := ".img"
	if u, err := url.Parse(avatarURL); err == nil {
		if e := strings.ToLower(filepath.Ext(u.Path)); len(e) >= 2 && len(e) <= 5 {
			ext = e
		}
	}
	return "avatar-" + hex.EncodeToString(sum[:8]) + ext
}

// PrepareAvatarImage decodes a sender avatar image, center-crops it to a square,
// and applies an anti-aliased rounded-square alpha mask matching Slack's avatar style.
func PrepareAvatarImage(path string) (image.Image, error) {
	src, w, h, err := DecodeImageFile(path)
	if err != nil {
		return nil, err
	}
	if w <= 0 || h <= 0 {
		return nil, errors.New("empty avatar image")
	}
	b := src.Bounds()
	side := w
	if h < side {
		side = h
	}
	offX := b.Min.X + (w-side)/2
	offY := b.Min.Y + (h-side)/2

	dst := image.NewNRGBA(image.Rect(0, 0, side, side))
	radius := float64(side) * 0.22
	for y := 0; y < side; y++ {
		for x := 0; x < side; x++ {
			c := color.NRGBAModel.Convert(src.At(offX+x, offY+y)).(color.NRGBA)
			if radius >= 1 {
				if cov := roundedCornerCoverage(float64(x)+0.5, float64(y)+0.5, float64(side), radius); cov < 1 {
					if cov <= 0 {
						c.A = 0
					} else {
						c.A = uint8(math.Round(float64(c.A) * cov))
					}
				}
			}
			dst.SetNRGBA(x, y, c)
		}
	}
	return dst, nil
}

func roundedCornerCoverage(px, py, size, r float64) float64 {
	var dx, dy float64
	if px < r {
		dx = r - px
	} else if px > size-r {
		dx = px - (size - r)
	}
	if py < r {
		dy = r - py
	} else if py > size-r {
		dy = py - (size - r)
	}
	if dx == 0 || dy == 0 {
		return 1
	}
	dist := math.Hypot(dx, dy)
	if dist <= r-0.5 {
		return 1
	}
	if dist >= r+0.5 {
		return 0
	}
	return r + 0.5 - dist
}

// RenderImageFileKitty loads a local PNG/JPEG/GIF file and converts it to a
// Kitty Graphics Protocol escape sequence for standalone display.
func RenderImageFileKitty(path string, maxCols, maxRows int) (string, error) {
	pngData, cols, rows, err := PrepareInlineImage(path, maxCols, maxRows)
	if err != nil {
		return "", err
	}
	return rex.EncodeKittyPNG(pngData, cols, rows), nil
}

// DetectDroppedFiles extracts one or more existing local file paths from a pasted/dropped
// string (handles Finder drag-and-drop, backslash-escaped spaces, quotes, file:// URLs,
// and Rex `pane.insert_photo` / `pane.insert_file` output).
func DetectDroppedFiles(input string) []string {
	trimmed := strings.TrimSpace(input)
	if trimmed == "" {
		return nil
	}
	// Try whole string first (handles unescaped paths with spaces like `/Users/me/Screen Shot.png`).
	if p, ok := resolveExistingFile(trimmed); ok {
		return []string{p}
	}

	// Tokenize respecting quotes and backslash-escaped spaces (how macOS terminals paste multi-file drops).
	tokens := splitShellPaths(trimmed)
	if len(tokens) == 0 {
		return nil
	}
	var found []string
	for _, tok := range tokens {
		p, ok := resolveExistingFile(tok)
		if !ok {
			// If any token is NOT a real file path, treat the paste as normal text!
			return nil
		}
		found = append(found, p)
	}
	return found
}

func resolveExistingFile(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	if s == "" || strings.Contains(s, "\n") {
		return "", false
	}
	s = strings.Trim(s, `"'`)
	if strings.HasPrefix(s, "file://") {
		if u, err := url.Parse(s); err == nil && u.Path != "" {
			s = u.Path
		}
	}
	s = strings.ReplaceAll(s, `\ `, " ")
	if strings.HasPrefix(s, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			s = home + s[1:]
		}
	}
	if !strings.HasPrefix(s, "/") {
		return "", false
	}
	info, err := os.Stat(s)
	if err != nil || info.IsDir() {
		return "", false
	}
	return s, true
}

func splitShellPaths(s string) []string {
	var tokens []string
	var cur strings.Builder
	var quote rune
	escaped := false

	for _, r := range s {
		if escaped {
			cur.WriteRune(r)
			escaped = false
			continue
		}
		if r == '\\' && quote != '\'' {
			escaped = true
			continue
		}
		if quote != 0 {
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
			continue
		}
		if r == '\'' || r == '"' {
			quote = r
			continue
		}
		if r == ' ' || r == '\t' || r == '\n' || r == '\r' {
			if cur.Len() > 0 {
				tokens = append(tokens, cur.String())
				cur.Reset()
			}
			continue
		}
		cur.WriteRune(r)
	}
	if cur.Len() > 0 {
		tokens = append(tokens, cur.String())
	}
	return tokens
}

// clipboardTempDir returns a user-private directory for clipboard screenshots,
// avoiding predictable shared paths under /tmp on Linux.
func clipboardTempDir() (string, error) {
	if runtime.GOOS != "darwin" {
		if xdg := strings.TrimSpace(os.Getenv("XDG_RUNTIME_DIR")); xdg != "" {
			dir := filepath.Join(xdg, "slack-rex-clip")
			if err := os.MkdirAll(dir, 0o700); err == nil {
				if err := os.Chmod(dir, 0o700); err == nil {
					return dir, nil
				}
			}
		}
		return os.MkdirTemp("", "slack-rex-clip-*")
	}
	return os.MkdirTemp("", "slack-rex-clip-*")
}

// SaveClipboardImage grabs a screenshot or image currently on the macOS or Linux clipboard
// and writes it to a unique, exclusively created temporary PNG file.
func SaveClipboardImage() (string, error) {
	dir, err := clipboardTempDir()
	if err != nil {
		return "", err
	}
	f, err := os.CreateTemp(dir, "screenshot-*.png")
	if err != nil {
		return "", err
	}
	outPath := f.Name()
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		_ = os.Remove(outPath)
		return "", err
	}

	if runtime.GOOS != "darwin" {
		// Linux Wayland (wl-paste) or X11 (xclip) clipboard PNG extraction.
		var data []byte
		var err error
		if _, lerr := exec.LookPath("wl-paste"); lerr == nil {
			data, err = exec.Command("wl-paste", "--no-newline", "--type", "image/png").Output()
		} else if _, lerr := exec.LookPath("xclip"); lerr == nil {
			data, err = exec.Command("xclip", "-selection", "clipboard", "-t", "image/png", "-o").Output()
		} else {
			_ = f.Close()
			_ = os.Remove(outPath)
			return "", errors.New("install wl-clipboard (Wayland) or xclip (X11) for clipboard image paste, or drag-and-drop a file")
		}
		if err != nil || len(data) == 0 {
			_ = f.Close()
			_ = os.Remove(outPath)
			return "", errors.New("no PNG image found on clipboard (or drag-and-drop a file onto the pane)")
		}
		if _, err := f.Write(data); err != nil {
			_ = f.Close()
			_ = os.Remove(outPath)
			return "", err
		}
		if err := f.Close(); err != nil {
			_ = os.Remove(outPath)
			return "", err
		}
		return outPath, nil
	}

	// Close the pre-created exclusive file so osascript can write PNG bytes into it.
	_ = f.Close()

	// Try PNG directly from macOS pasteboard (what macOS screenshots produce).
	script := fmt.Sprintf(`try
	set imgData to the clipboard as «class PNGf»
	set f to open for access POSIX file %q with write permission
	set eof f to 0
	write imgData to f
	close access f
	return "ok"
on error errMsg
	return "err:" & errMsg
end try`, outPath)
	out, err := exec.Command("/usr/bin/osascript", "-e", script).CombinedOutput()
	if err == nil && strings.TrimSpace(string(out)) == "ok" {
		if info, serr := os.Stat(outPath); serr == nil && info.Size() > 0 {
			return outPath, nil
		}
	}
	_ = os.Remove(outPath)

	// Fallback: TIFF on clipboard converted via macOS `sips` to PNG.
	tiffFile, terr := os.CreateTemp(dir, "screenshot-*.tiff")
	if terr != nil {
		return "", errors.New("no image found on clipboard (take a screenshot with Cmd+Ctrl+Shift+4, or drag a file onto the pane)")
	}
	tiffPath := tiffFile.Name()
	_ = tiffFile.Chmod(0o600)
	_ = tiffFile.Close()
	tiffScript := fmt.Sprintf(`try
	set imgData to the clipboard as «class TIFF»
	set f to open for access POSIX file %q with write permission
	set eof f to 0
	write imgData to f
	close access f
	return "ok"
on error errMsg
	return "err:" & errMsg
end try`, tiffPath)
	out2, err2 := exec.Command("/usr/bin/osascript", "-e", tiffScript).CombinedOutput()
	if err2 == nil && strings.TrimSpace(string(out2)) == "ok" {
		defer os.Remove(tiffPath)
		if err := exec.Command("/usr/bin/sips", "-s", "format", "png", tiffPath, "--out", outPath).Run(); err == nil {
			if info, serr := os.Stat(outPath); serr == nil && info.Size() > 0 {
				return outPath, nil
			}
		}
	}
	_ = os.Remove(tiffPath)
	_ = os.Remove(outPath)
	return "", errors.New("no image found on clipboard (take a screenshot with Cmd+Ctrl+Shift+4, or drag a file onto the pane)")
}
