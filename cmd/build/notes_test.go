package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const notesText = "Deutsch:\n- Die Suche findet auch Anhänge\n- Weniger Rückfragen\n\nEnglish:\n- The search finds attachments too\n- Fewer questions\n"

const notesPage = "## English\n\n- The search finds attachments too\n- Fewer questions\n\n## Deutsch\n\n- Die Suche findet auch Anhänge\n- Weniger Rückfragen\n"

func TestFormatNotes(t *testing.T) {
	for _, text := range []string{notesText, "\n" + strings.ReplaceAll(notesText, "\n", "\r\n")} {
		if got, err := formatNotes(text); err != nil || got != notesPage {
			t.Errorf("%q %v", got, err)
		}
	}
	for text, want := range map[string]string{
		"- Die Suche findet auch Anhänge\n": "steht vor",
		"Deutsch:\n- Eins\n":                "unter „English:“ steht nichts",
		"Deutsch:\n\nEnglish:\n- One\n":     "unter „Deutsch:“ steht nichts",
		notesText + "- One more\n":          "2 Änderungen auf Deutsch, aber 3",
		notesText + "Deutsch:\n- Drei\n":    "zweimal",
		"":                                  "steht nichts",
	} {
		if got, err := formatNotes(text); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %q %v, want %q", text, got, err, want)
		}
	}
}

// The way through git, which changes the text of a tag on its own.
func TestReleaseNotes(t *testing.T) {
	t.Chdir(t.TempDir())
	git := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-c", "user.name=T", "-c", "user.email=t@beispiel.example", "-c", "commit.gpgsign=false", "-c", "tag.gpgsign=false"}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
	}
	git("init", "-q")
	git("commit", "-q", "--allow-empty", "-m", "x")
	git("tag", "-a", "v1.2.3", "-m", notesText)
	git("tag", "v1.2.4")
	out := filepath.Join("dist", "notes.md")
	if err := releaseNotes("v1.2.3", out); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(out); string(b) != notesPage {
		t.Errorf("%q", b)
	}
	for tag, want := range map[string]string{"v1.2.4": "hat keinen Text", "v9.9.9": "gibt es hier nicht"} {
		if err := releaseNotes(tag, out); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", tag, err)
		}
	}
}
