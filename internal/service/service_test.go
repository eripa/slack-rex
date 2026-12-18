package service

import (
	"encoding/xml"
	"strings"
	"testing"
)

func TestRenderLaunchdPlistValidXML(t *testing.T) {
	plist, err := RenderLaunchdPlist("/Users/alice/bin/slack-rex", "/Users/alice/Library/Application Support/slack-rex/daemon.log")
	if err != nil {
		t.Fatalf("RenderLaunchdPlist: %v", err)
	}
	if err := xml.Unmarshal([]byte(plist), new(any)); err != nil {
		t.Fatalf("generated plist is not valid XML: %v\n%s", err, plist)
	}
	if !strings.Contains(plist, LaunchdLabel) || !strings.Contains(plist, "<key>KeepAlive</key>") || !strings.Contains(plist, "<key>RunAtLoad</key>") {
		t.Fatalf("plist missing expected keys:\n%s", plist)
	}
	bin, logPath := parseUnitPaths(plist)
	if bin != "/Users/alice/bin/slack-rex" {
		t.Fatalf("parsed binPath = %q", bin)
	}
	if logPath != "/Users/alice/Library/Application Support/slack-rex/daemon.log" {
		t.Fatalf("parsed logPath = %q", logPath)
	}
}

func TestRenderSystemdUnit(t *testing.T) {
	unit, err := RenderSystemdUnit("/home/alice/.local/bin/slack-rex")
	if err != nil {
		t.Fatalf("RenderSystemdUnit: %v", err)
	}
	if !strings.Contains(unit, `ExecStart="/home/alice/.local/bin/slack-rex" daemon`) || !strings.Contains(unit, "Restart=always") {
		t.Fatalf("unexpected systemd unit:\n%s", unit)
	}
	bin, _ := parseUnitPaths(unit)
	if bin != "/home/alice/.local/bin/slack-rex" {
		t.Fatalf("parsed systemd binPath = %q", bin)
	}
}

func TestParseLaunchdPrint(t *testing.T) {
	sample := `gui/501/com.kvkenyon.slack-rex.daemon = {
	active count = 1
	state = running
	pid = 48123
}`
	running, pid := parseLaunchdPrint(sample)
	if !running || pid != 48123 {
		t.Fatalf("parseLaunchdPrint = (%v, %d), want (true, 48123)", running, pid)
	}
}
