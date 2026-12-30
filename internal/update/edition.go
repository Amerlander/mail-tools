package update

import (
	"debug/buildinfo"
	"os"
	"regexp"
	"strings"
	"time"

	"mail-tools/internal/lang"
)

// Which of two program files is newer? Neither is started for that: an older one may not know --version and would open a
// window instead. A release carries its version as a stamp that can be found in the file. Every build, also from before there
// were versions, carries the time of its commit (go build puts it there, except in a git worktree).

const stampHead = "mail-tools-release:"

var stamped = regexp.MustCompile(stampHead + `(v\d{1,9}\.\d{1,9}\.\d{1,9});`)

// Stamp is what a release is built with (-X main.stamp=…), Unstamp the version in it; "" for a build of one's own.
func Stamp(version string) string { return stampHead + version + ";" }

func Unstamp(stamp string) string {
	return strings.TrimSuffix(strings.TrimPrefix(stamp, stampHead), ";")
}

// Edition says how new a program file is.
type Edition struct {
	Version string    // of a release, v1.2.3
	Made    time.Time // of the commit it was built from
}

// ReadEdition: the zero Edition if the file is no Mail-Tools or does not say.
func ReadEdition(exe string) Edition {
	info, err := buildinfo.ReadFile(exe)
	if err != nil || info.Path != "mail-tools/cmd/mail-tools" {
		return Edition{}
	}
	var e Edition
	for _, s := range info.Settings {
		if s.Key == "vcs.time" {
			e.Made, _ = time.Parse(time.RFC3339, s.Value)
		}
	}
	if b, err := os.ReadFile(exe); err == nil {
		if m := stamped.FindSubmatch(b); m != nil {
			e.Version = string(m[1])
		}
	}
	return e
}

// Newer: of two releases the version decides, otherwise the time of the commit. If that is unknown, no.
func (e Edition) Newer(than Edition) bool {
	if e.Version != "" && than.Version != "" {
		return Compare(e.Version, than.Version) > 0
	}
	return !than.Made.IsZero() && e.Made.After(than.Made)
}

// String for the owner.
func (e Edition) String() string {
	if e.Version != "" {
		return "Version " + strings.TrimPrefix(e.Version, "v")
	}
	return lang.T("Fassung vom %s", e.Made.Local().Format(lang.T("02.01.2006, 15:04 Uhr")))
}
