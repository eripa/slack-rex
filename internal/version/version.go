package version

import (
	"fmt"
	"strconv"
	"strings"
)

// Build-time variables injected via -ldflags in release builds.
var (
	Version = "dev"
	Commit  = "none"
	Date    = "unknown"
	Repo    = "kvkenyon/slack-rex"
)

// Summary returns a human-readable version string.
func Summary() string {
	shortCommit := Commit
	if len(shortCommit) > 7 {
		shortCommit = shortCommit[:7]
	}
	if Date != "" && Date != "unknown" {
		return fmt.Sprintf("slack-rex %s (%s, %s)", Version, shortCommit, Date)
	}
	return fmt.Sprintf("slack-rex %s (%s)", Version, shortCommit)
}

// IsDev reports whether this binary was built locally without a release tag.
func IsDev() bool {
	v := strings.TrimSpace(Version)
	return v == "" || v == "dev"
}

// IsNewer returns true if candidate is a strictly newer semantic version than current.
// Both versions may optionally have a leading "v" (e.g. "v0.2.0" vs "0.1.9").
func IsNewer(candidate, current string) bool {
	cMaj, cMin, cPat, cPre, ok1 := parseSemver(candidate)
	if !ok1 {
		return false
	}
	curMaj, curMin, curPat, curPre, ok2 := parseSemver(current)
	if !ok2 {
		// Any valid release version is newer than a non-semver/dev version.
		return true
	}
	if cMaj != curMaj {
		return cMaj > curMaj
	}
	if cMin != curMin {
		return cMin > curMin
	}
	if cPat != curPat {
		return cPat > curPat
	}
	// Stable release (no pre-release) is newer than pre-release of same x.y.z.
	if curPre != "" && cPre == "" {
		return true
	}
	if curPre == "" && cPre != "" {
		return false
	}
	return cPre > curPre
}

func parseSemver(raw string) (major, minor, patch int, pre string, ok bool) {
	s := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(raw), "v"))
	if s == "" {
		return 0, 0, 0, "", false
	}
	if idx := strings.IndexByte(s, '+'); idx >= 0 {
		s = s[:idx]
	}
	if idx := strings.IndexByte(s, '-'); idx >= 0 {
		pre = s[idx+1:]
		s = s[:idx]
	}
	parts := strings.Split(s, ".")
	if len(parts) < 2 || len(parts) > 3 {
		return 0, 0, 0, "", false
	}
	maj, err := strconv.Atoi(parts[0])
	if err != nil || maj < 0 {
		return 0, 0, 0, "", false
	}
	min, err := strconv.Atoi(parts[1])
	if err != nil || min < 0 {
		return 0, 0, 0, "", false
	}
	pat := 0
	if len(parts) == 3 {
		pat, err = strconv.Atoi(parts[2])
		if err != nil || pat < 0 {
			return 0, 0, 0, "", false
		}
	}
	return maj, min, pat, pre, true
}
