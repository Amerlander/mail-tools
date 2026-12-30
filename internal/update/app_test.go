package update

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// On the Mac the download is an archive and what it replaces a folder.
func TestReplacesApp(t *testing.T) {
	g := newGitHub(t)
	g.asset, g.file = MacAsset, "PK new app"
	dir := t.TempDir()
	app := filepath.Join(dir, "Mail-Tools.app")
	program := func(app string) string { return filepath.Join(app, "Contents", "mail-tools") }
	make := func(app, content string) error {
		return errors.Join(os.MkdirAll(filepath.Dir(program(app)), 0o755), os.WriteFile(program(app), []byte(content), 0o755))
	}
	if err := make(app, "old"); err != nil {
		t.Fatal(err)
	}
	broken := true
	u := &Updater{Version: "v1.0.9", Exe: app, Asset: MacAsset, API: g.URL + "/latest", Keys: testKeys,
		Unpack: func(path string) error {
			b, err := os.ReadFile(path)
			return errors.Join(err, os.Remove(path), make(path, string(b)))
		},
		Verify: func(path, _ string) error {
			if b, err := os.ReadFile(program(path)); err != nil || string(b) != "PK new app" {
				t.Errorf("verify: %q %v", b, err)
			}
			if broken {
				return errors.New("does not start")
			}
			return nil
		}}
	if err := u.Check(t.Context()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, u, Available)
	now := func() string { b, _ := os.ReadFile(program(app)); return string(b) }

	u.Install()
	waitFor(t, u, Failed)
	onlyFiles(t, u, "Mail-Tools.app")
	if now() != "old" {
		t.Error("replaced by one that does not start")
	}
	broken = false
	u.Install()
	waitFor(t, u, Installed)
	onlyFiles(t, u, "Mail-Tools.app")
	if now() != "PK new app" {
		t.Error("not replaced")
	}
}
