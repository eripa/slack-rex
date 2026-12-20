package auth

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestNewDefaultStoreSelection(t *testing.T) {
	t.Parallel()

	str := func(s string) *string { return &s }
	cases := []struct {
		name         string
		home         *string
		noKeychain   *string
		wantKeychain bool // on darwin; non-darwin always selects FileStore
	}{
		{"home set, no opt-out", str("/tmp/srx-poc-home-rep1"), nil, true},
		{"home set, empty opt-out", str("/tmp/srx-poc-home-rep2"), str(""), true},
		{"default no env", nil, nil, true},
		{"explicit opt-out", nil, str("1"), false},
		{"home with explicit opt-out", str("/tmp/srx-poc-home-control"), str("1"), false},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			fallback := filepath.Join(t.TempDir(), "credentials.json")
			exe, err := os.Executable()
			if err != nil {
				t.Fatalf("os.Executable: %v", err)
			}
			cmd := exec.Command(exe, "-test.run=^TestNewDefaultStoreHelper$")
			cmd.Env = storeTestEnv(tc.home, tc.noKeychain, fallback)
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("helper failed: %v\n%s", err, out)
			}
			got := parseStoreObservation(t, string(out))

			wantKeychain := tc.wantKeychain && runtime.GOOS == "darwin"
			if got.Keychain() != wantKeychain {
				t.Fatalf("NewDefaultStore selected %s, want keychain=%v", got.Type, wantKeychain)
			}
			if got.Fallback != fallback {
				t.Fatalf("fallback path = %q, want %q", got.Fallback, fallback)
			}
		})
	}
}

// TestNewDefaultStoreHelper runs NewDefaultStore in a dedicated process so the
// parallel table test can vary environment variables without racing.
func TestNewDefaultStoreHelper(t *testing.T) {
	if os.Getenv("SLACK_REX_TEST_STORE_HELPER") != "1" {
		return
	}
	fallback := os.Getenv("SLACK_REX_TEST_STORE_FALLBACK")
	store := NewDefaultStore(fallback)
	var obs storeObservation
	switch s := store.(type) {
	case *KeychainStore:
		obs.Type = "keychain"
		if s.fallbackFile != nil {
			obs.Fallback = s.fallbackFile.path
		}
	case *FileStore:
		obs.Type = "file"
		obs.Fallback = s.path
	default:
		t.Fatalf("unexpected store type %T", store)
	}
	data, err := json.Marshal(obs)
	if err != nil {
		t.Fatalf("marshal observation: %v", err)
	}
	fmt.Printf("PATCH_STORE %s\n", data)
}

type storeObservation struct {
	Type     string `json:"type"`
	Fallback string `json:"fallback"`
}

func (o storeObservation) Keychain() bool { return o.Type == "keychain" }

func parseStoreObservation(t *testing.T, out string) storeObservation {
	t.Helper()
	const prefix = "PATCH_STORE "
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, prefix) {
			continue
		}
		var obs storeObservation
		if err := json.Unmarshal([]byte(strings.TrimPrefix(line, prefix)), &obs); err != nil {
			t.Fatalf("parse helper output: %v\n%s", err, out)
		}
		return obs
	}
	t.Fatalf("helper produced no store observation:\n%s", out)
	return storeObservation{}
}

func storeTestEnv(home, noKeychain *string, fallback string) []string {
	env := make([]string, 0, len(os.Environ())+4)
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "SLACK_REX_HOME=") ||
			strings.HasPrefix(kv, "SLACK_REX_NO_KEYCHAIN=") ||
			strings.HasPrefix(kv, "SLACK_REX_TEST_STORE_") {
			continue
		}
		env = append(env, kv)
	}
	if home != nil {
		env = append(env, "SLACK_REX_HOME="+*home)
	}
	if noKeychain != nil {
		env = append(env, "SLACK_REX_NO_KEYCHAIN="+*noKeychain)
	}
	return append(env,
		"SLACK_REX_TEST_STORE_HELPER=1",
		"SLACK_REX_TEST_STORE_FALLBACK="+fallback,
	)
}

func TestExtractFromCurl(t *testing.T) {
	curl := `curl 'https://myteam.slack.com/api/client.counts' \
  -H 'authorization: Bearer xoxc-1234567890-abcdef123456' \
  -b 'b=.abc; d=xoxd-abc%2Fdef%2B123%3D; lc=123'`

	tok, cookie, err := ExtractFromCurl(curl)
	if err != nil {
		t.Fatalf("ExtractFromCurl failed: %v", err)
	}
	if tok != "xoxc-1234567890-abcdef123456" {
		t.Fatalf("unexpected token: %q", tok)
	}
	if cookie != "xoxd-abc/def+123=" {
		t.Fatalf("unexpected cookie: %q", cookie)
	}
}

func TestNormalizeCookie(t *testing.T) {
	got, err := NormalizeCookie("foo=1; d=xoxd-hello123; bar=2")
	if err != nil {
		t.Fatalf("NormalizeCookie failed: %v", err)
	}
	if got != "xoxd-hello123" {
		t.Fatalf("got %q, want xoxd-hello123", got)
	}
}

func TestFileStoreCRUD(t *testing.T) {
	p := filepath.Join(t.TempDir(), "credentials.json")
	s := NewFileStore(p)

	creds := WorkspaceCredentials{
		TeamID:   "T123",
		TeamName: "Acme",
		UserID:   "U456",
		Token:    "xoxc-test-token",
		Cookie:   "xoxd-test-cookie",
	}
	if err := s.Save(creds); err != nil {
		t.Fatalf("Save: %v", err)
	}
	got, err := s.Get("T123")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Token != creds.Token || got.Cookie != creds.Cookie {
		t.Fatalf("mismatch: %+v", got)
	}
	list, err := s.List()
	if err != nil || len(list) != 1 {
		t.Fatalf("List: %v len=%d", err, len(list))
	}
	if err := s.Delete("T123"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	list, err = s.List()
	if err != nil || len(list) != 0 {
		t.Fatalf("List after delete: %v len=%d", err, len(list))
	}
}
