package home

import (
	"os"
	"path/filepath"
	"testing"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

// Portiert aus service.test.js (resolveDataDir) der Node-Fassung.
func TestResolveDataDirReihenfolge(t *testing.T) {
	pkg := t.TempDir()
	check := func(want DataDir, e map[string]string) {
		t.Helper()
		got, err := ResolveDataDir(env(e), pkg)
		if err != nil || got != want {
			t.Errorf("= %+v %v, erwartet %+v", got, err, want)
		}
	}
	check(DataDir{filepath.Join(pkg, "MAIL"), "Standard"}, nil)
	os.WriteFile(filepath.Join(pkg, "backup.config.json"), []byte(`{"dataDir":"../daten"}`), 0o644)
	check(DataDir{filepath.Join(filepath.Dir(pkg), "daten"), "backup.config.json"}, nil)
	dir := t.TempDir()
	check(DataDir{dir, "MAIL_BACKUP_DIR"}, map[string]string{"MAIL_BACKUP_DIR": dir})

	os.WriteFile(filepath.Join(pkg, "backup.config.json"), []byte(`{kaputt`), 0o644)
	if _, err := ResolveDataDir(env(nil), pkg); err == nil {
		t.Error("kaputtes JSON ohne Fehler")
	}
}
