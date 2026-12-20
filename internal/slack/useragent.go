package slack

import (
	"os"
	"regexp"
	"runtime"
	"strings"
	"sync"
)

const (
	defaultSlackVersion  = "4.41.0"
	defaultChromeVersion = "130.0.0.0"
)

var (
	uaOnce  sync.Once
	uaCache string
	rePlist = regexp.MustCompile(`<key>CFBundleShortVersionString</key>\s*<string>([^<]+)</string>`)
)

// UserAgent returns the User-Agent header value used for Slack API, CDN, and WebSocket requests.
// Honors SLACK_REX_USER_AGENT when set; otherwise adapts to the host OS and (on macOS) reads
// the installed Slack.app version when available.
func UserAgent() string {
	if override := strings.TrimSpace(os.Getenv("SLACK_REX_USER_AGENT")); override != "" {
		return override
	}
	uaOnce.Do(func() {
		uaCache = buildDefaultUserAgent(runtime.GOOS, detectInstalledSlackVersion())
	})
	return uaCache
}

func buildDefaultUserAgent(goos, slackVer string) string {
	if slackVer == "" {
		slackVer = defaultSlackVersion
	}
	platform := "X11; Linux x86_64"
	switch goos {
	case "darwin":
		platform = "Macintosh; Intel Mac OS X 10_15_7"
	case "windows":
		platform = "Windows NT 10.0; Win64; x64"
	}
	return "Mozilla/5.0 (" + platform + ") AppleWebKit/537.36 (KHTML, like Gecko) Slack/" + slackVer + " Chrome/" + defaultChromeVersion + " Safari/537.36"
}

func detectInstalledSlackVersion() string {
	if runtime.GOOS != "darwin" {
		return ""
	}
	data, err := os.ReadFile("/Applications/Slack.app/Contents/Info.plist")
	if err != nil {
		return ""
	}
	m := rePlist.FindSubmatch(data)
	if len(m) < 2 {
		return ""
	}
	ver := strings.TrimSpace(string(m[1]))
	if ver == "" || len(ver) > 32 {
		return ""
	}
	return ver
}
