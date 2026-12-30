package rules

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"mail-tools/internal/jsonx"
)

// ownSet: a set of rules of one's own. All its rules, one per file, are named after version.
func ownSet(version string) fstest.MapFS {
	set := fstest.MapFS{}
	add := func(name, src string) {
		data, err := jsonx.Parse([]byte(src))
		if err != nil {
			panic(err)
		}
		set[name] = &fstest.MapFile{Data: Format(data)} // in the house style, as a check wants it
	}
	add(FoldersFile, string(testRepo[FoldersFile].Data))
	for _, name := range []string{"common/10-a", "common/20-b", "common/30-c", "accounts/konto/05-k"} {
		id := version + "-" + name[strings.LastIndex(name, "-")+1:]
		add(name+".json", `{ "rules": [{ "id": "`+id+`", "folder": "dev", "when": { "from": "x" } }] }`)
	}
	return set
}

// byHand puts a set into the data folder as somebody would by hand, without versions, instead of the one there.
func byHand(t *testing.T, set fstest.MapFS, home string) {
	t.Helper()
	dir := filepath.Join(home, rulesDir)
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.CopyFS(dir, set); err != nil {
		t.Fatal(err)
	}
}

func idsIn(t *testing.T, home string) string {
	t.Helper()
	rs, err := Locate(home, repoRules, nil).Load("konto")
	if err != nil {
		t.Fatal(err)
	}
	return ids(rs)
}

// Without a rule folder the general rules apply, with one only its rules; a folder made by hand works as before.
func TestLocate(t *testing.T) {
	h := t.TempDir()
	s := Locate(h, repoRules, nil)
	if rs, err := s.Load(""); err != nil || s.Path != "" || len(rs) < 50 {
		t.Fatalf("general rules: %d %v", len(rs), err)
	}
	if entries, _ := os.ReadDir(h); len(entries) != 0 {
		t.Errorf("looking left something behind: %v", entries)
	}

	dir := filepath.Join(h, "rules")
	byHand(t, ownSet("hand"), h)
	if got := idsIn(t, h); got != "hand-k hand-a hand-b hand-c" {
		t.Errorf("by hand: %s", got)
	}
	// Changed by hand: applies from the next run
	os.Remove(filepath.Join(dir, "common", "20-b.json"))
	if got := idsIn(t, h); got != "hand-k hand-a hand-c" {
		t.Errorf("by hand, changed: %s", got)
	}
	// Never replaced by the general rules once it is gone
	os.RemoveAll(dir)
	if _, err := Locate(h, repoRules, nil).Load(""); err == nil || !strings.Contains(err.Error(), "wird nichts sortiert") || !strings.Contains(err.Error(), dir) {
		t.Errorf("folder gone: %v", err)
	}
}

// A marker nobody can read says that there were rules of one's own, not which: nothing is sorted by files that may not be them.
func TestLocateBrokenMarker(t *testing.T) {
	h := t.TempDir()
	byHand(t, ownSet("hand"), h)
	if err := os.WriteFile(filepath.Join(h, markerFile), []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Locate(h, repoRules, nil).Load("konto"); err == nil || !strings.Contains(err.Error(), "wird nichts sortiert") {
		t.Errorf("sorted all the same: %v", err)
	}
}
