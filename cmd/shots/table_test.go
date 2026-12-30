package main

import (
	"path/filepath"
	"runtime"
	"testing"
)

// Every picture of the program that is checked in can be taken anew, and each name stands for the same one in both languages.
func TestTable(t *testing.T) {
	taken := map[string]bool{}
	names := map[string][]shot{}
	for _, s := range shots {
		names[s.name()], taken[s.file] = append(names[s.name()], s), true
		if len(s.steps) == 0 {
			t.Errorf("%s waits for nothing", s.name())
		}
	}
	for name, of := range names {
		if len(of) != 2 || of[0].english == of[1].english {
			t.Errorf("%s stands for %d pictures, not for one in each language", name, len(of))
		}
	}
	for _, pattern := range []string{"site/img/*.webp", "docs/guide/*.png"} {
		files, err := filepath.Glob(filepath.FromSlash("../../" + pattern))
		if err != nil || len(files) == 0 {
			t.Fatalf("%s: %v, %d files", pattern, err, len(files))
		}
		for _, f := range files {
			if name := filepath.ToSlash(f)[len("../../"):]; !taken[name] {
				t.Errorf("%s is not in the table", name)
			}
		}
	}
}

func TestChoose(t *testing.T) {
	for _, c := range []struct {
		in    string
		names []string
		want  int // 0: refused
	}{{"", []string{"gmail"}, 2}, {"en", []string{"gmail"}, 1}, {"de", []string{"gmail", "overview"}, 2}, {"en", nil, len(shots) / 2}, {"", nil, len(shots)},
		{"en", []string{"overview"}, 1}, {"", []string{"gmail-en"}, 0}, {"fr", nil, 0}} {
		if got, err := choose(c.in, c.names); len(got) != c.want || (err != nil) != (c.want == 0) {
			t.Errorf("%q %v: %d, %v", c.in, c.names, len(got), err)
		}
	}
}

func TestGroups(t *testing.T) {
	a, b, alone := shot{file: "a", demo: "x"}, shot{file: "b", demo: "x"}, shot{file: "c", demo: "x", alone: true}
	if g := groups([]shot{a, alone, b, alone}); len(g) != 3 || len(g[0]) != 2 || g[0][1].file != "b" {
		t.Errorf("%v", g)
	}
}

func TestNoBrowser(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("looks in /Applications")
	}
	for _, name := range []string{"ProgramFiles", "ProgramFiles(x86)", "LocalAppData", "PATH"} {
		t.Setenv(name, "")
	}
	if exe, err := findBrowser(); err == nil {
		t.Errorf("found %s", exe)
	}
}
