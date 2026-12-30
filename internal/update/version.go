package update

import (
	"regexp"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"mail-tools/internal/lang"
)

var releaseTag = regexp.MustCompile(`^v\d{1,9}\.\d{1,9}\.\d{1,9}$`)

// IsRelease: v1.2.3, the tag of a release. Anything else is a build of one's own.
func IsRelease(v string) bool { return releaseTag.MatchString(v) }

// Compare two release tags: negative if a is older than b, 0 if they are the same version.
func Compare(a, b string) int {
	x, y := strings.Split(strings.TrimPrefix(a, "v"), "."), strings.Split(strings.TrimPrefix(b, "v"), ".")
	for i := range min(len(x), len(y)) {
		m, _ := strconv.Atoi(x[i])
		n, _ := strconv.Atoi(y[i])
		if m != n {
			return m - n
		}
	}
	return len(x) - len(y)
}

// Build says which commit a build of one's own was made from: "5d88b39, 26.12.2026". "" with go run and in tests.
func Build() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	var commit, at string
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			commit = s.Value[:min(7, len(s.Value))]
		case "vcs.time":
			if t, err := time.Parse(time.RFC3339, s.Value); err == nil {
				at = lang.Day(t.Local())
			}
		}
	}
	if commit == "" || at == "" {
		return commit
	}
	return commit + ", " + at
}
