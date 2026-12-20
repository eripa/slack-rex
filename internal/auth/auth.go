package auth

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
)

const keychainService = "slack-rex"

// WorkspaceCredentials holds session credentials for a single Slack workspace.
type WorkspaceCredentials struct {
	TeamID     string `json:"team_id"`
	TeamName   string `json:"team_name"`
	TeamDomain string `json:"team_domain,omitempty"`
	TeamURL    string `json:"team_url,omitempty"`
	UserID     string `json:"user_id"`
	UserName   string `json:"user_name,omitempty"`
	Token      string `json:"token"`  // xoxc-...
	Cookie     string `json:"cookie"` // xoxd-... (raw value without leading "d=")
}

// Store persists workspace credentials securely.
type Store interface {
	List() ([]WorkspaceCredentials, error)
	Get(teamID string) (WorkspaceCredentials, error)
	Save(creds WorkspaceCredentials) error
	Delete(teamID string) error
}

// NewDefaultStore returns a macOS Keychain store when running normally on macOS,
// or a 0600 file store when explicitly opted out with SLACK_REX_NO_KEYCHAIN or on
// non-macOS systems. SLACK_REX_HOME only selects file paths and never downgrades
// the credential store.
func NewDefaultStore(fallbackPath string) Store {
	if runtime.GOOS == "darwin" && os.Getenv("SLACK_REX_NO_KEYCHAIN") == "" {
		return &KeychainStore{
			service:      keychainService,
			fallbackFile: &FileStore{path: fallbackPath},
		}
	}
	return &FileStore{path: fallbackPath}
}

// NormalizeToken trims whitespace and validates an xoxc- token.
func NormalizeToken(raw string) (string, error) {
	t := strings.TrimSpace(raw)
	t = strings.Trim(t, `"'`)
	if !strings.HasPrefix(t, "xoxc-") {
		return "", errors.New("token must start with xoxc-")
	}
	return t, nil
}

// NormalizeCookie accepts either "xoxd-...", "d=xoxd-...", or a full Cookie header string
// and returns the raw xoxd-... cookie value.
func NormalizeCookie(raw string) (string, error) {
	c := strings.TrimSpace(raw)
	c = strings.Trim(c, `"'`)

	// If the user pasted a whole Cookie header, extract the `d=` pair.
	if strings.Contains(c, ";") || strings.Contains(c, "d=") {
		re := regexp.MustCompile(`(?:^|[;\s])d=([^;\s"']+)`)
		if m := re.FindStringSubmatch(c); len(m) == 2 {
			c = m[1]
		}
	}
	c = strings.TrimPrefix(c, "d=")
	if unescaped, err := url.QueryUnescape(c); err == nil && strings.HasPrefix(unescaped, "xoxd-") {
		c = unescaped
	}
	if !strings.HasPrefix(c, "xoxd-") {
		return "", errors.New("cookie must contain a d=xoxd-... value")
	}
	return c, nil
}

var (
	reXoxc = regexp.MustCompile(`xoxc-[A-Za-z0-9-]+`)
	reXoxd = regexp.MustCompile(`(?:^|[;\s"'=])(xoxd-[A-Za-z0-9%+/_=-]+)`)
)

// ExtractFromCurl extracts an xoxc token and xoxd cookie from a browser "Copy as cURL" snippet.
func ExtractFromCurl(snippet string) (token string, cookie string, err error) {
	tm := reXoxc.FindString(snippet)
	if tm == "" {
		return "", "", errors.New("could not find an xoxc-... token in snippet")
	}
	dm := reXoxd.FindStringSubmatch(snippet)
	if len(dm) < 2 {
		return "", "", errors.New("could not find a d=xoxd-... cookie in snippet")
	}
	token, err = NormalizeToken(tm)
	if err != nil {
		return "", "", err
	}
	cookie, err = NormalizeCookie(dm[1])
	if err != nil {
		return "", "", err
	}
	return token, cookie, nil
}

// FileStore stores credentials in a 0600 JSON file.
type FileStore struct {
	path string
}

// NewFileStore creates a file-backed credentials store.
func NewFileStore(path string) *FileStore {
	return &FileStore{path: path}
}

func (f *FileStore) readAll() (map[string]WorkspaceCredentials, error) {
	out := make(map[string]WorkspaceCredentials)
	data, err := os.ReadFile(f.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return out, nil
		}
		return nil, err
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return out, nil
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("parse credentials file: %w", err)
	}
	return out, nil
}

func (f *FileStore) writeAll(m map[string]WorkspaceCredentials) error {
	if err := os.MkdirAll(filepath.Dir(f.path), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	tmp := f.path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, f.path)
}

func (f *FileStore) List() ([]WorkspaceCredentials, error) {
	m, err := f.readAll()
	if err != nil {
		return nil, err
	}
	res := make([]WorkspaceCredentials, 0, len(m))
	for _, c := range m {
		res = append(res, c)
	}
	sort.Slice(res, func(i, j int) bool { return res[i].TeamID < res[j].TeamID })
	return res, nil
}

func (f *FileStore) Get(teamID string) (WorkspaceCredentials, error) {
	m, err := f.readAll()
	if err != nil {
		return WorkspaceCredentials{}, err
	}
	c, ok := m[teamID]
	if !ok {
		return WorkspaceCredentials{}, fmt.Errorf("workspace %q not found", teamID)
	}
	return c, nil
}

func (f *FileStore) Save(creds WorkspaceCredentials) error {
	if creds.TeamID == "" {
		return errors.New("team_id is required")
	}
	m, err := f.readAll()
	if err != nil {
		return err
	}
	m[creds.TeamID] = creds
	return f.writeAll(m)
}

func (f *FileStore) Delete(teamID string) error {
	m, err := f.readAll()
	if err != nil {
		return err
	}
	delete(m, teamID)
	return f.writeAll(m)
}

// KeychainStore stores a JSON bundle of workspace credentials in macOS Keychain
// using /usr/bin/security, falling back to FileStore only if Keychain is inaccessible.
type KeychainStore struct {
	service      string
	fallbackFile *FileStore
}

const keychainAccount = "workspaces"

func (k *KeychainStore) readAll() (map[string]WorkspaceCredentials, error) {
	cmd := exec.Command("/usr/bin/security", "find-generic-password", "-s", k.service, "-a", keychainAccount, "-w")
	out, err := cmd.Output()
	if err != nil {
		// Exit code 44 is errSecItemNotFound on macOS.
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() == 44 {
			return make(map[string]WorkspaceCredentials), nil
		}
		if k.fallbackFile != nil {
			return k.fallbackFile.readAll()
		}
		return nil, fmt.Errorf("keychain read: %w", err)
	}
	m := make(map[string]WorkspaceCredentials)
	trimmed := strings.TrimSpace(string(out))
	if trimmed == "" {
		return m, nil
	}
	if err := json.Unmarshal([]byte(trimmed), &m); err != nil {
		return nil, fmt.Errorf("keychain decode: %w", err)
	}
	return m, nil
}

func (k *KeychainStore) writeAll(m map[string]WorkspaceCredentials) error {
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	cmd := exec.Command("/usr/bin/security", "add-generic-password", "-U", "-s", k.service, "-a", keychainAccount, "-w", string(data))
	if out, err := cmd.CombinedOutput(); err != nil {
		if k.fallbackFile != nil {
			return k.fallbackFile.writeAll(m)
		}
		return fmt.Errorf("keychain write: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func (k *KeychainStore) List() ([]WorkspaceCredentials, error) {
	m, err := k.readAll()
	if err != nil {
		return nil, err
	}
	res := make([]WorkspaceCredentials, 0, len(m))
	for _, c := range m {
		res = append(res, c)
	}
	sort.Slice(res, func(i, j int) bool { return res[i].TeamID < res[j].TeamID })
	return res, nil
}

func (k *KeychainStore) Get(teamID string) (WorkspaceCredentials, error) {
	m, err := k.readAll()
	if err != nil {
		return WorkspaceCredentials{}, err
	}
	c, ok := m[teamID]
	if !ok {
		return WorkspaceCredentials{}, fmt.Errorf("workspace %q not found", teamID)
	}
	return c, nil
}

func (k *KeychainStore) Save(creds WorkspaceCredentials) error {
	if creds.TeamID == "" {
		return errors.New("team_id is required")
	}
	m, err := k.readAll()
	if err != nil {
		return err
	}
	m[creds.TeamID] = creds
	return k.writeAll(m)
}

func (k *KeychainStore) Delete(teamID string) error {
	m, err := k.readAll()
	if err != nil {
		return err
	}
	delete(m, teamID)
	return k.writeAll(m)
}
