package auth

import (
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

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

func TestKeychainServiceForHome(t *testing.T) {
	if got := KeychainServiceForHome(""); got != keychainService {
		t.Fatalf("empty home = %q, want %q", got, keychainService)
	}
	s1 := KeychainServiceForHome("/tmp/srx-profile-a")
	s2 := KeychainServiceForHome("/tmp/srx-profile-b")
	if !strings.HasPrefix(s1, keychainService+"-") {
		t.Fatalf("expected scoped prefix, got %q", s1)
	}
	if s1 == keychainService || s1 == s2 {
		t.Fatalf("expected distinct isolated service names: s1=%q s2=%q", s1, s2)
	}
}

func TestNewDefaultStoreSelection(t *testing.T) {
	fallback := filepath.Join(t.TempDir(), "credentials.json")

	t.Run("home set without opt-out uses scoped keychain on darwin", func(t *testing.T) {
		t.Setenv("SLACK_REX_HOME", "/tmp/srx-test-home")
		t.Setenv("SLACK_REX_NO_KEYCHAIN", "")
		s := NewDefaultStore(fallback)
		if runtime.GOOS == "darwin" {
			ks, ok := s.(*KeychainStore)
			if !ok {
				t.Fatalf("expected *KeychainStore on darwin, got %T", s)
			}
			if ks.service == keychainService {
				t.Fatalf("expected isolated keychain service for SLACK_REX_HOME, got default %q", ks.service)
			}
		} else {
			if _, ok := s.(*FileStore); !ok {
				t.Fatalf("expected *FileStore on %s, got %T", runtime.GOOS, s)
			}
		}
	})

	t.Run("explicit opt-out selects FileStore", func(t *testing.T) {
		t.Setenv("SLACK_REX_HOME", "")
		t.Setenv("SLACK_REX_NO_KEYCHAIN", "1")
		s := NewDefaultStore(fallback)
		if _, ok := s.(*FileStore); !ok {
			t.Fatalf("expected *FileStore with SLACK_REX_NO_KEYCHAIN=1, got %T", s)
		}
	})
}

func TestFormatSecurityAddCmdEscapesSecret(t *testing.T) {
	cmd := formatSecurityAddCmd("slack-rex", "workspaces", "{\"tok\":\"a\\\"b\\c\"\n}")
	if strings.Contains(cmd, "\n") {
		t.Fatalf("command must not contain newline: %q", cmd)
	}
	if !strings.HasPrefix(cmd, `add-generic-password -U -s "slack-rex" -a "workspaces" -w "`) {
		t.Fatalf("unexpected command format: %q", cmd)
	}
	if !strings.Contains(cmd, `\"tok\"`) {
		t.Fatalf("expected escaped quotes in command: %q", cmd)
	}
}
