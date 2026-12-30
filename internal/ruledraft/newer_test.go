package ruledraft

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	mailtools "mail-tools"
	"mail-tools/internal/rules"
	"mail-tools/internal/rules/oldrules"
)

// oldHome is an installation from the end of December 2026, for which this program has newer supplied rules.
func oldHome(t *testing.T) home {
	t.Helper()
	old, err := oldrules.Open(filepath.Join("..", ".."), mailtools.Rules)
	if err != nil {
		t.Fatal(err)
	}
	return homeOf(t, old)
}

func (h home) news() rules.News {
	h.Helper()
	n, err := h.Rules().News()
	if err != nil {
		h.Fatal(err)
	}
	return n
}

func (h home) newer() {
	h.Helper()
	if err := h.StartNewer(); err != nil {
		h.Fatal(err)
	}
	if d := h.opened(); !d.Newer || d.Supplied == "" {
		h.Fatalf("%+v", d)
	}
}

// Only taking over moves on: neither beginning, nor throwing away, nor a program that ended in the middle.
func TestNewer(t *testing.T) {
	t.Parallel()
	h := oldHome(t)
	news := h.news()
	if news.New == 0 || news.Better == 0 {
		t.Fatalf("%+v", news)
	}
	before := h.tree()
	h.newer()
	if err := h.Discard(); err != nil || h.tree() != before || !h.news().Any() {
		t.Fatalf("thrown away: %v %v", err, h.news())
	}

	h.newer()
	x := h.tried()
	if x.Problems != nil || len(x.Changes) == 0 {
		t.Fatalf("%v %d", x.Problems, len(x.Changes))
	}
	file := filepath.Join(h.dir, "rules", rules.FoldersFile)
	was, _ := os.ReadFile(file)
	b, _ := json.Marshal(taking{Tip: x.Tip(), Title: "Entwurf", Accounts: map[string][2]choice{}, Files: []rules.Written{{File: rules.FoldersFile, Before: was, After: []byte("{}")}}})
	os.WriteFile(file, []byte("{}"), 0o644)
	os.WriteFile(h.file(takingFile), b, 0o644)
	if d := h.opened(); !d.Newer || d.Supplied == "" || len(h.news().Rules) != len(news.Rules) {
		t.Errorf("cut off: %+v %+v", d, h.news())
	}
	if now, _ := os.ReadFile(file); string(now) != string(was) {
		t.Error("cut off: the file is not back")
	}

	if _, err := h.TakeOver(h.tried().Token); err != nil {
		t.Fatal(err)
	}
	if n := h.news(); n.Any() {
		t.Errorf("after taking over: %+v", n)
	}
	if err := h.StartNewer(); err == nil {
		t.Error("another one begins without anything new")
	}
	// the version of before brings the hint back with it
	history, _ := h.Rules().History()
	if err := h.Rules().BringBack(history.Versions[1].ID); err != nil {
		t.Fatal(err)
	}
	if n := h.news(); len(n.Rules) != len(news.Rules) {
		t.Errorf("brought back: %+v", n)
	}
}

// Whoever keeps their own everywhere has seen the new ones all the same.
func TestNewerKeptAll(t *testing.T) {
	t.Parallel()
	h := oldHome(t)
	before := h.tree()
	h.newer()
	d := h.opened()
	if err := os.RemoveAll(d.Dir); err != nil {
		t.Fatal(err)
	}
	if err := os.CopyFS(d.Dir, os.DirFS(filepath.Join(h.dir, "rules"))); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(d.Dir, ".git")); err != nil {
		t.Fatal(err)
	}
	x := h.tried()
	if x.Any() {
		t.Fatalf("%+v", x.Changes)
	}
	if _, err := h.TakeOver(x.Token); err != nil {
		t.Fatal(err)
	}
	if h.news().Any() || h.tree() != before {
		t.Errorf("%+v, rules the same: %v", h.news(), h.tree() == before)
	}
}
