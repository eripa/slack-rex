package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

// Config holds non-secret user configuration persisted on disk.
type Config struct {
	DefaultTeamID        string   `json:"default_team_id,omitempty"`
	DesktopNotifications bool     `json:"desktop_notifications"`
	NotifyDMs            bool     `json:"notify_dms"`
	NotifyMentions       bool     `json:"notify_mentions"`
	NotifyThreads        bool     `json:"notify_threads"`
	MutedChannels        []string `json:"muted_channels,omitempty"`
	MarkReadDebounceS    int      `json:"mark_read_debounce_s"`
	AutoUpdate           bool     `json:"auto_update,omitempty"`
	CopyOnSelect         bool     `json:"copy_on_select"`
	UnreadsOnly          bool     `json:"unreads_only"`
	CloudSyncDir         string   `json:"cloud_sync_dir,omitempty"`
	CloudSyncIntervalM   int      `json:"cloud_sync_interval_m,omitempty"`
	EmbedProvider        string   `json:"embed_provider,omitempty"` // "auto" | "ollama" | "openai" | "gemini" | "off"
	EmbedModel           string   `json:"embed_model,omitempty"`
	AgentCommand         string   `json:"agent_command,omitempty"`  // "auto" | "claude" | "codex" | "agy" | "opencode" | custom binary
	AgentWorkDir         string   `json:"agent_work_dir,omitempty"` // working dir for Agent Handoff splits (default ~/dev or $HOME)
	ZenUntil             int64    `json:"zen_until,omitempty"`      // 0 = off, -1 = indefinite, >0 = Unix seconds when Zen ends
}

// IsZenActive reports whether Zen / Focus Mode is currently active at time now.
func (c Config) IsZenActive(now time.Time) bool {
	return c.ZenUntil < 0 || (c.ZenUntil > 0 && now.Unix() < c.ZenUntil)
}

// DetectICloudDir returns the default iCloud Drive sync folder for slack-rex on macOS, if iCloud Drive is present.
func DetectICloudDir() (string, bool) {
	if runtime.GOOS != "darwin" {
		return "", false
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", false
	}
	root := filepath.Join(home, "Library", "Mobile Documents", "com~apple~CloudDocs")
	if info, err := os.Stat(root); err == nil && info.IsDir() {
		return filepath.Join(root, "slack-rex"), true
	}
	return "", false
}

// DetectGoogleDriveDir returns the default Google Drive sync folder for slack-rex on macOS, if Google Drive is mounted.
func DetectGoogleDriveDir() (string, bool) {
	if runtime.GOOS != "darwin" {
		return "", false
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", false
	}
	matches, _ := filepath.Glob(filepath.Join(home, "Library", "CloudStorage", "GoogleDrive-*", "My Drive"))
	for _, m := range matches {
		if info, err := os.Stat(m); err == nil && info.IsDir() {
			return filepath.Join(m, "slack-rex"), true
		}
	}
	return "", false
}

// DefaultConfig returns sensible defaults tuned for low-noise Rex notifications.
func DefaultConfig() Config {
	return Config{
		DesktopNotifications: true,
		NotifyDMs:            true,
		NotifyMentions:       true,
		NotifyThreads:        true,
		MarkReadDebounceS:    3,
		CopyOnSelect:         true,
		UnreadsOnly:          true,
		CloudSyncIntervalM:   15,
		EmbedProvider:        "auto",
		AgentCommand:         "auto",
	}
}

// Paths describes all runtime filesystem paths for slack-rex.
type Paths struct {
	DataDir     string
	DBPath      string
	SocketPath  string
	PIDPath     string
	ConfigPath  string
	LogPath     string
	FilesDir    string
	FallbackKey string
}

// ResolvePaths computes the runtime paths, honoring SLACK_REX_HOME when set.
func ResolvePaths() (Paths, error) {
	base := os.Getenv("SLACK_REX_HOME")
	if base == "" {
		cfgDir, err := os.UserConfigDir()
		if err != nil {
			home, herr := os.UserHomeDir()
			if herr != nil {
				return Paths{}, err
			}
			cfgDir = filepath.Join(home, ".config")
		}
		base = filepath.Join(cfgDir, "slack-rex")
	}
	return Paths{
		DataDir:     base,
		DBPath:      filepath.Join(base, "cache.db"),
		SocketPath:  filepath.Join(base, "daemon.sock"),
		PIDPath:     filepath.Join(base, "daemon.pid"),
		ConfigPath:  filepath.Join(base, "config.json"),
		LogPath:     filepath.Join(base, "daemon.log"),
		FilesDir:    filepath.Join(base, "files"),
		FallbackKey: filepath.Join(base, "credentials.json"),
	}, nil
}

// EnsureDirs creates the data and attachment cache directories with 0700 perms.
func (p Paths) EnsureDirs() error {
	if err := os.MkdirAll(p.DataDir, 0o700); err != nil {
		return err
	}
	return os.MkdirAll(p.FilesDir, 0o700)
}

// Load reads config.json, returning defaults if the file does not exist yet.
func Load(path string) (Config, error) {
	cfg := DefaultConfig()
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return cfg, nil
		}
		return cfg, err
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return cfg, err
	}
	if cfg.MarkReadDebounceS <= 0 {
		cfg.MarkReadDebounceS = 3
	}
	return cfg, nil
}

// Save atomically persists config.json with 0600 permissions.
func Save(path string, cfg Config) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
