package macapp

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"

	"mail-tools/internal/update"
)

func TestRoot(t *testing.T) {
	app := filepath.Join(t.TempDir(), "Mail-Tools 2.app") // the Finder renames a second download
	if got, ok := Root(Exe(app)); !ok || got != app {
		t.Error(got, ok)
	}
	for _, p := range []string{filepath.Join(app, "Contents", "mail-tools"), filepath.Join("usr", "local", "bin", "mail-tools"), "mail-tools"} {
		if _, ok := Root(p); ok {
			t.Error(p)
		}
	}
}

func makeApp(t *testing.T, app, content string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(Exe(app)), 0o755)
	if err := os.WriteFile(Exe(app), []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
}

func content(app string) string { b, _ := os.ReadFile(Exe(app)); return string(b) }

func TestUnpackRefuses(t *testing.T) {
	for _, name := range []string{"../outside", "Mail-Tools.app/Contents/../../../outside", "other.txt"} {
		path := filepath.Join(t.TempDir(), "in", "download")
		os.MkdirAll(filepath.Dir(path), 0o755)
		f, _ := os.Create(path)
		z := zip.NewWriter(f)
		z.Create(name)
		z.Close()
		f.Close()
		if err := Unpack(path); err == nil {
			t.Error(name, "accepted")
		}
		if left, _ := os.ReadDir(filepath.Dir(path)); len(left) != 1 {
			t.Error(name, "left something behind", left)
		}
		if _, err := os.Stat(filepath.Join(filepath.Dir(path), "outside")); err == nil {
			t.Error("wrote outside")
		}
	}
}

func TestSettle(t *testing.T) {
	type setup struct {
		m      *Mover
		target string
		asked  []string
		opened string
	}
	start := func(answer string) *setup {
		dir := t.TempDir()
		s := &setup{m: &Mover{App: filepath.Join(dir, "Downloads", Name), Home: dir, Data: filepath.Join(dir, "data"), System: filepath.Join(dir, "System")}}
		os.MkdirAll(s.m.System, 0o755)
		s.target = filepath.Join(s.m.System, Name)
		makeApp(t, s.m.App, "new")
		s.m.Open = func(app string) error { s.opened = app; return nil }
		s.m.Ask = func(_, _ string, buttons ...string) int {
			s.asked = buttons
			for i, b := range buttons {
				if b == answer {
					return i
				}
			}
			return -1
		}
		return s
	}

	s := start("Bewegen")
	if moved, err := s.m.Settle(); !moved || err != nil || s.opened != s.target || content(s.target) != "new" {
		t.Error("move:", moved, err, s.opened)
	}
	if left, _ := os.ReadDir(s.m.System); len(left) != 1 {
		t.Error("left behind:", left)
	}

	s = start("Hier lassen")
	if moved, err := s.m.Settle(); moved || err != nil || content(s.target) != "" {
		t.Error("stay:", moved, err)
	}
	s.asked = nil
	if s.m.Settle(); s.asked != nil {
		t.Error("asked again")
	}

	s = start("Ersetzen")
	makeApp(t, s.target, "old")
	if moved, err := s.m.Settle(); !moved || err != nil || content(s.target) != "new" {
		t.Error("replace:", moved, err, content(s.target))
	}
	s = start("Vorhandenes öffnen")
	makeApp(t, s.target, "old")
	if moved, err := s.m.Settle(); !moved || err != nil || content(s.target) != "old" || s.opened != s.target {
		t.Error("open:", moved, err, content(s.target))
	}

	for here, want := range map[string]string{"v1.3.0": "Ersetzen", "v1.2.0": "Vorhandenes öffnen", "v1.1.0": "Vorhandenes öffnen"} {
		s = start("")
		makeApp(t, s.target, "old")
		s.m.Edition = func(exe string) update.Edition {
			if exe == Exe(s.target) {
				return update.Edition{Version: "v1.2.0"}
			}
			return update.Edition{Version: here}
		}
		if s.m.Settle(); len(s.asked) != 2 || s.asked[0] != want {
			t.Errorf("%s over v1.2.0 proposes %q", here, s.asked)
		}
	}

	s = start("Bewegen") // no right to write into /Applications: the user's own folder
	os.RemoveAll(s.m.System)
	if moved, err := s.m.Settle(); !moved || err != nil || s.opened != filepath.Join(s.m.Home, "Applications", Name) {
		t.Error("own folder:", moved, err, s.opened)
	}

	s = start("Bewegen") // unpacked together with the guide
	s.m.App = filepath.Join(s.m.Home, "Downloads", "Mail-Tools-Mac", Name)
	makeApp(t, s.m.App, "from the package")
	if moved, err := s.m.Settle(); !moved || err != nil || content(s.target) != "from the package" {
		t.Error("from the package:", moved, err, content(s.target))
	}

	s = start("Bewegen")
	s.m.App = filepath.Join(s.m.Home, "Tools", Name)
	if s.m.Settle(); s.asked != nil {
		t.Error("asked although it lies in a folder of its own")
	}
}
