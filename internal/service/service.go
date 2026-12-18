package service

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

const (
	// LaunchdLabel is the macOS LaunchAgent job label.
	LaunchdLabel = "com.kvkenyon.slack-rex.daemon"
	// SystemdUnitName is the Linux systemd --user service unit name.
	SystemdUnitName = "slack-rex.service"
)

// Info describes the installed OS service state for slack-rex daemon.
type Info struct {
	Manager   string `json:"manager"` // "launchd" | "systemd" | "unsupported"
	Label     string `json:"label"`
	UnitPath  string `json:"unit_path"`
	BinPath   string `json:"bin_path,omitempty"`
	LogPath   string `json:"log_path,omitempty"`
	Installed bool   `json:"installed"`
	Running   bool   `json:"running"`
	PID       int    `json:"pid,omitempty"`
}

// UnitPath returns the OS-specific service definition file path.
func UnitPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	switch runtime.GOOS {
	case "darwin":
		return filepath.Join(home, "Library", "LaunchAgents", LaunchdLabel+".plist"), nil
	case "linux":
		cfgHome := os.Getenv("XDG_CONFIG_HOME")
		if cfgHome == "" {
			cfgHome = filepath.Join(home, ".config")
		}
		return filepath.Join(cfgHome, "systemd", "user", SystemdUnitName), nil
	default:
		return "", fmt.Errorf("OS service management is supported on macOS (launchd) and Linux (systemd --user), not %s", runtime.GOOS)
	}
}

// RenderLaunchdPlist generates the macOS LaunchAgent XML plist for `slack-rex daemon`.
func RenderLaunchdPlist(binPath, logPath string) (string, error) {
	if strings.TrimSpace(binPath) == "" {
		return "", errors.New("binary path is required")
	}
	esc := func(s string) string {
		var b bytes.Buffer
		_ = xml.EscapeText(&b, []byte(s))
		return b.String()
	}
	logSection := ""
	if strings.TrimSpace(logPath) != "" {
		logSection = fmt.Sprintf(`	<key>StandardOutPath</key>
	<string>%s</string>
	<key>StandardErrorPath</key>
	<string>%s</string>
`, esc(logPath), esc(logPath))
	}
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>%s</string>
	<key>ProgramArguments</key>
	<array>
		<string>%s</string>
		<string>daemon</string>
	</array>
	<key>RunAtLoad</key>
	<true/>
	<key>KeepAlive</key>
	<true/>
	<key>ThrottleInterval</key>
	<integer>3</integer>
	<key>ProcessType</key>
	<string>Background</string>
	<key>EnvironmentVariables</key>
	<dict>
		<key>PATH</key>
		<string>/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin</string>
	</dict>
%s</dict>
</plist>
`, esc(LaunchdLabel), esc(binPath), logSection), nil
}

// RenderSystemdUnit generates a Linux `systemd --user` service unit for `slack-rex daemon`.
func RenderSystemdUnit(binPath string) (string, error) {
	if strings.TrimSpace(binPath) == "" {
		return "", errors.New("binary path is required")
	}
	return fmt.Sprintf(`[Unit]
Description=slack-rex multi-workspace Slack sync daemon
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
ExecStart=%q daemon
Restart=always
RestartSec=3

[Install]
WantedBy=default.target
`, binPath), nil
}

// Install writes the OS service unit/plist and starts the managed daemon immediately.
func Install(binPath, logPath string) (Info, error) {
	if binPath == "" {
		exe, err := os.Executable()
		if err != nil {
			return Info{}, fmt.Errorf("resolve executable: %w", err)
		}
		binPath = exe
	}
	if resolved, err := filepath.EvalSymlinks(binPath); err == nil {
		binPath = resolved
	}
	absBin, err := filepath.Abs(binPath)
	if err != nil {
		return Info{}, err
	}
	unitPath, err := UnitPath()
	if err != nil {
		return Info{}, err
	}
	if err := os.MkdirAll(filepath.Dir(unitPath), 0o755); err != nil {
		return Info{}, err
	}
	if logPath != "" {
		_ = os.MkdirAll(filepath.Dir(logPath), 0o700)
	}

	switch runtime.GOOS {
	case "darwin":
		content, err := RenderLaunchdPlist(absBin, logPath)
		if err != nil {
			return Info{}, err
		}
		if err := os.WriteFile(unitPath, []byte(content), 0o644); err != nil {
			return Info{}, err
		}
		domain := launchdDomain()
		target := domain + "/" + LaunchdLabel
		// Ignore bootout errors if the service wasn't loaded yet.
		_ = exec.Command("launchctl", "bootout", target).Run()
		if out, err := exec.Command("launchctl", "bootstrap", domain, unitPath).CombinedOutput(); err != nil {
			return Info{}, fmt.Errorf("launchctl bootstrap: %w (%s)", err, strings.TrimSpace(string(out)))
		}
		_ = exec.Command("launchctl", "kickstart", "-k", target).Run()
		return Status()

	case "linux":
		content, err := RenderSystemdUnit(absBin)
		if err != nil {
			return Info{}, err
		}
		if err := os.WriteFile(unitPath, []byte(content), 0o644); err != nil {
			return Info{}, err
		}
		if out, err := exec.Command("systemctl", "--user", "daemon-reload").CombinedOutput(); err != nil {
			return Info{}, fmt.Errorf("systemctl daemon-reload: %w (%s)", err, strings.TrimSpace(string(out)))
		}
		if out, err := exec.Command("systemctl", "--user", "enable", "--now", SystemdUnitName).CombinedOutput(); err != nil {
			return Info{}, fmt.Errorf("systemctl enable --now: %w (%s)", err, strings.TrimSpace(string(out)))
		}
		return Status()

	default:
		return Info{}, fmt.Errorf("unsupported OS %s", runtime.GOOS)
	}
}

// Uninstall stops and removes the OS service unit/plist.
func Uninstall() error {
	unitPath, err := UnitPath()
	if err != nil {
		return err
	}
	switch runtime.GOOS {
	case "darwin":
		target := launchdDomain() + "/" + LaunchdLabel
		_ = exec.Command("launchctl", "bootout", target).Run()
		if err := os.Remove(unitPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	case "linux":
		_ = exec.Command("systemctl", "--user", "disable", "--now", SystemdUnitName).Run()
		if err := os.Remove(unitPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		_ = exec.Command("systemctl", "--user", "daemon-reload").Run()
		return nil
	default:
		return fmt.Errorf("unsupported OS %s", runtime.GOOS)
	}
}

// Restart restarts the installed OS service so it picks up a newly updated binary.
func Restart() error {
	unitPath, err := UnitPath()
	if err != nil {
		return err
	}
	if _, err := os.Stat(unitPath); err != nil {
		return fmt.Errorf("service not installed (%s)", unitPath)
	}
	switch runtime.GOOS {
	case "darwin":
		domain := launchdDomain()
		target := domain + "/" + LaunchdLabel
		if err := exec.Command("launchctl", "kickstart", "-k", target).Run(); err == nil {
			return nil
		}
		_ = exec.Command("launchctl", "bootout", target).Run()
		if out, err := exec.Command("launchctl", "bootstrap", domain, unitPath).CombinedOutput(); err != nil {
			return fmt.Errorf("launchctl bootstrap: %w (%s)", err, strings.TrimSpace(string(out)))
		}
		return nil
	case "linux":
		if out, err := exec.Command("systemctl", "--user", "restart", SystemdUnitName).CombinedOutput(); err != nil {
			return fmt.Errorf("systemctl restart: %w (%s)", err, strings.TrimSpace(string(out)))
		}
		return nil
	default:
		return fmt.Errorf("unsupported OS %s", runtime.GOOS)
	}
}

// Status reports whether the OS service is installed and currently running.
func Status() (Info, error) {
	unitPath, err := UnitPath()
	if err != nil {
		return Info{Manager: "unsupported"}, err
	}
	info := Info{
		UnitPath: unitPath,
	}
	if raw, err := os.ReadFile(unitPath); err == nil {
		info.Installed = true
		info.BinPath, info.LogPath = parseUnitPaths(string(raw))
	}
	switch runtime.GOOS {
	case "darwin":
		info.Manager = "launchd"
		info.Label = LaunchdLabel
		target := launchdDomain() + "/" + LaunchdLabel
		if out, err := exec.Command("launchctl", "print", target).CombinedOutput(); err == nil {
			info.Running, info.PID = parseLaunchdPrint(string(out))
		}
	case "linux":
		info.Manager = "systemd"
		info.Label = SystemdUnitName
		if out, err := exec.Command("systemctl", "--user", "is-active", SystemdUnitName).Output(); err == nil {
			info.Running = strings.TrimSpace(string(out)) == "active"
		}
		if out, err := exec.Command("systemctl", "--user", "show", "-p", "MainPID", "--value", SystemdUnitName).Output(); err == nil {
			if pid, perr := strconv.Atoi(strings.TrimSpace(string(out))); perr == nil && pid > 0 {
				info.PID = pid
			}
		}
	}
	return info, nil
}

func launchdDomain() string {
	return fmt.Sprintf("gui/%d", os.Getuid())
}

func parseLaunchdPrint(out string) (running bool, pid int) {
	for _, line := range strings.Split(out, "\n") {
		trim := strings.TrimSpace(line)
		if strings.HasPrefix(trim, "state = ") {
			if strings.TrimPrefix(trim, "state = ") == "running" {
				running = true
			}
		}
		if strings.HasPrefix(trim, "pid = ") {
			if n, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(trim, "pid = "))); err == nil && n > 0 {
				pid = n
				running = true
			}
		}
	}
	return running, pid
}

func parseUnitPaths(raw string) (binPath, logPath string) {
	lines := strings.Split(raw, "\n")
	for i, line := range lines {
		trim := strings.TrimSpace(line)
		// systemd ExecStart="path" daemon
		if strings.HasPrefix(trim, "ExecStart=") {
			val := strings.TrimSpace(strings.TrimPrefix(trim, "ExecStart="))
			val = strings.TrimSuffix(val, " daemon")
			binPath = strings.Trim(val, `"`)
		}
		// launchd ProgramArguments first <string>
		if trim == "<key>ProgramArguments</key>" {
			for j := i + 1; j < len(lines) && j <= i+4; j++ {
				t := strings.TrimSpace(lines[j])
				if strings.HasPrefix(t, "<string>") && strings.HasSuffix(t, "</string>") {
					binPath = strings.TrimSuffix(strings.TrimPrefix(t, "<string>"), "</string>")
					break
				}
			}
		}
		if trim == "<key>StandardOutPath</key>" && i+1 < len(lines) {
			t := strings.TrimSpace(lines[i+1])
			if strings.HasPrefix(t, "<string>") && strings.HasSuffix(t, "</string>") {
				logPath = strings.TrimSuffix(strings.TrimPrefix(t, "<string>"), "</string>")
			}
		}
	}
	return binPath, logPath
}
