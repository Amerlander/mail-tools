package update

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestNewer(t *testing.T) {
	day := func(n int) time.Time { return time.Date(2026, 12, n, 12, 0, 0, 0, time.UTC) }
	for name, c := range map[string]struct {
		here, there Edition
		want        bool
	}{
		"newer release":                       {Edition{"v1.10.0", day(2)}, Edition{"v1.9.0", day(1)}, true},
		"older release":                       {Edition{"v1.0.0", day(1)}, Edition{"v1.1.0", day(2)}, false},
		"same release":                        {Edition{"v1.0.0", day(1)}, Edition{"v1.0.0", day(1)}, false},
		"the version counts, not the time":    {Edition{"v1.0.1", day(3)}, Edition{"v1.1.0", day(2)}, false},
		"release over an older build":         {Edition{"v1.0.0", day(2)}, Edition{"", day(1)}, true},
		"release older than a build":          {Edition{"v1.0.0", day(1)}, Edition{"", day(2)}, false},
		"newer build":                         {Edition{"", day(2)}, Edition{"", day(1)}, true},
		"same commit":                         {Edition{"", day(1)}, Edition{"", day(1)}, false},
		"nothing known of the one there":      {Edition{"v1.0.0", day(1)}, Edition{}, false},
		"nothing known of the one downloaded": {Edition{}, Edition{"", day(1)}, false},
	} {
		if got := c.here.Newer(c.there); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

// The real program, built as cmd/build does: version and time are found without starting it.
func TestReadEdition(t *testing.T) {
	dir := t.TempDir()
	if v := Unstamp(Stamp("v1.2.3")); v != "v1.2.3" || Unstamp("") != "" {
		t.Fatalf("Unstamp %q", v)
	}
	build := func(name, ldflags string) string {
		exe := filepath.Join(dir, name)
		cmd := exec.Command("go", "build", "-trimpath", "-buildvcs=auto", "-ldflags", "-s -w "+ldflags, "-o", exe, "mail-tools/cmd/mail-tools")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return exe
	}
	release, own := ReadEdition(build("release.exe", "-X main.stamp="+Stamp("v1.2.3"))), ReadEdition(build("own.exe", ""))
	if release.Version != "v1.2.3" || own.Version != "" {
		t.Errorf("release %+v, own %+v", release, own)
	}
	// go build stamps nothing in a git worktree, where .git is a file
	if fi, err := os.Stat("../../.git"); err == nil && fi.IsDir() && (own.Made.IsZero() || !own.Made.Equal(release.Made)) {
		t.Errorf("time of the commit: %v and %v", release.Made, own.Made)
	}

	other := filepath.Join(dir, "other.exe")
	os.WriteFile(other, []byte("MZ "+Stamp("v9.9.9")), 0o644)
	self, _ := os.Executable() // a Go program, but not Mail-Tools
	for _, f := range []string{other, self, filepath.Join(dir, "missing.exe")} {
		if e := ReadEdition(f); e != (Edition{}) {
			t.Errorf("%s: %+v", f, e)
		}
	}
}
