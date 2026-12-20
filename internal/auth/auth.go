package auth

import (
	"crypto/sha256"
	"encoding/hex"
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

const (
	keychainService      = "slack-rex"
	maxSecurityLineBytes = 3900 // security -i splits lines beyond 4095 bytes
)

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

// KeychainServiceForHome returns the macOS Keychain service name for a given SLACK_REX_HOME.
// Default installs (empty home) use "slack-rex" for backwards compatibility; custom SLACK_REX_HOME
// paths get an isolated hashed service name so profiles/tests never overwrite production credentials.
func KeychainServiceForHome(home string) string {
	home = strings.TrimSpace(home)
	if home == "" {
		return keychainService
	}
	if abs, err := filepath.Abs(home); err == nil {
		home = abs
	}
	home = filepath.Clean(home)
	sum := sha256.Sum256([]byte(home))
	return keychainService + "-" + hex.EncodeToString(sum[:6])
}

// NewDefaultStore returns a macOS Keychain store on macOS unless explicitly opted out
// via SLACK_REX_NO_KEYCHAIN, or a 0600 file store on non-macOS systems.
// When SLACK_REX_HOME is set on macOS, Keychain storage is isolated per SLACK_REX_HOME path.
func NewDefaultStore(fallbackPath string) Store {
	if runtime.GOOS == "darwin" && os.Getenv("SLACK_REX_NO_KEYCHAIN") == "" {
		return &KeychainStore{
			service:      KeychainServiceForHome(os.Getenv("SLACK_REX_HOME")),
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
	dir := filepath.Dir(f.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".credentials-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, f.path); err != nil {
		return err
	}
	cleanup = false
	return nil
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

// KeychainStore stores workspace credentials in macOS Keychain using /usr/bin/security.
// Secrets are passed over stdin via `security -i` (never in process argv), and write failures
// return an explicit error rather than silently downgrading to plaintext files.
type KeychainStore struct {
	service      string
	fallbackFile *FileStore
}

const (
	keychainAccount         = "workspaces"
	keychainWorkspacePrefix = "workspace-"
)

type splitKeychainManifest struct {
	SplitTeams []string `json:"_split_teams"`
}

// formatSecurityAddCmd formats an interactive `security -i` command line for adding
// or updating a generic password without placing the secret in argv.
func formatSecurityAddCmd(service, account, secret string) string {
	esc := func(s string) string {
		s = strings.ReplaceAll(s, `\`, `\\`)
		s = strings.ReplaceAll(s, `"`, `\"`)
		s = strings.ReplaceAll(s, "\r", "")
		s = strings.ReplaceAll(s, "\n", "")
		return s
	}
	return fmt.Sprintf(`add-generic-password -U -s "%s" -a "%s" -w "%s"`, esc(service), esc(account), esc(secret))
}

func (k *KeychainStore) readAccount(account string) (string, bool, error) {
	cmd := exec.Command("/usr/bin/security", "find-generic-password", "-s", k.service, "-a", account, "-w")
	out, err := cmd.Output()
	if err != nil {
		// Exit code 44 is errSecItemNotFound on macOS.
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() == 44 {
			return "", false, nil
		}
		return "", false, fmt.Errorf("keychain read (%s): %w (set SLACK_REX_NO_KEYCHAIN=1 to use the 0600 file store explicitly)", account, err)
	}
	return strings.TrimSpace(string(out)), true, nil
}

func (k *KeychainStore) writeAccount(account, secret string) error {
	line := formatSecurityAddCmd(k.service, account, secret)
	if len(line) > maxSecurityLineBytes {
		return fmt.Errorf("keychain item %q exceeds security -i command length limit (%d > %d bytes)", account, len(line), maxSecurityLineBytes)
	}
	cmd := exec.Command("/usr/bin/security", "-i")
	cmd.Stdin = strings.NewReader(line + "\n")
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("keychain write (%s): %w (%s); set SLACK_REX_NO_KEYCHAIN=1 to opt into the 0600 file store explicitly", account, err, strings.TrimSpace(string(out)))
	}
	return nil
}

func (k *KeychainStore) readAll() (map[string]WorkspaceCredentials, error) {
	trimmed, found, err := k.readAccount(keychainAccount)
	if err != nil {
		return nil, err
	}
	m := make(map[string]WorkspaceCredentials)
	if !found || trimmed == "" {
		return m, nil
	}
	// Check if credentials were split across per-workspace items to stay under security -i's 4095-byte limit.
	var manifest splitKeychainManifest
	if err := json.Unmarshal([]byte(trimmed), &manifest); err == nil && len(manifest.SplitTeams) > 0 {
		for _, tid := range manifest.SplitTeams {
			raw, ok, rerr := k.readAccount(keychainWorkspacePrefix + tid)
			if rerr != nil {
				return nil, rerr
			}
			if !ok || raw == "" {
				continue
			}
			var creds WorkspaceCredentials
			if err := json.Unmarshal([]byte(raw), &creds); err != nil {
				return nil, fmt.Errorf("keychain decode (%s): %w", tid, err)
			}
			if creds.TeamID != "" {
				m[creds.TeamID] = creds
			}
		}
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
	if len(formatSecurityAddCmd(k.service, keychainAccount, string(data))) <= maxSecurityLineBytes {
		return k.writeAccount(keychainAccount, string(data))
	}
	// Large workspace bundles exceed security -i's 4095-byte command line limit; store one item per workspace
	// and write a compact manifest under the main account.
	teamIDs := make([]string, 0, len(m))
	for tid := range m {
		teamIDs = append(teamIDs, tid)
	}
	sort.Strings(teamIDs)
	for _, tid := range teamIDs {
		itemData, merr := json.Marshal(m[tid])
		if merr != nil {
			return merr
		}
		if werr := k.writeAccount(keychainWorkspacePrefix+tid, string(itemData)); werr != nil {
			return werr
		}
	}
	manifestData, err := json.Marshal(splitKeychainManifest{SplitTeams: teamIDs})
	if err != nil {
		return err
	}
	return k.writeAccount(keychainAccount, string(manifestData))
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
