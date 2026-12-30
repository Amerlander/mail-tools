package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// What people read under „Was ist neu“ is the page of the release on GitHub, whichever language their Mail-Tools speaks. So the text of the tag has
// both, each below a line with its name:
//
//	Deutsch:
//	- Eine Zeile pro Änderung
//
//	English:
//	- A line per change
//
// Not as "## Deutsch": git takes lines with # out of the text of a tag.

var noteLanguages = []string{"English", "Deutsch"} // in the order of the release page

// releaseNotes writes the text of a tag as the notes of its release (-notes).
func releaseNotes(tag, out string) error {
	field := func(name string) (string, error) {
		b, err := exec.Command("git", "for-each-ref", "--format=%("+name+")", "refs/tags/"+tag).Output()
		return strings.TrimSpace(string(b)), err
	}
	kind, err := field("objecttype")
	if err != nil {
		return err
	}
	switch kind {
	case "tag":
	case "":
		return fmt.Errorf("den Tag %s gibt es hier nicht", tag)
	default:
		return fmt.Errorf("der Tag %s hat keinen Text (git tag -a)", tag)
	}
	text, err := field("contents")
	if err != nil {
		return err
	}
	signature, err := field("contents:signature")
	if err != nil {
		return err
	}
	notes, err := formatNotes(strings.TrimSuffix(text, signature))
	if err != nil {
		return fmt.Errorf("Text des Tags %s: %w", tag, err)
	}
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return err
	}
	return os.WriteFile(out, []byte(notes), 0o644)
}

// formatNotes: both languages under headings. Refuses a text that lacks one, or has a change in only one of them.
func formatNotes(text string) (string, error) {
	parts, changes, now := map[string][]string{}, map[string]int{}, ""
	for line := range strings.Lines(text) {
		line = strings.TrimRight(line, " \t\r\n")
		if name, ok := strings.CutSuffix(line, ":"); ok && slices.Contains(noteLanguages, name) {
			if parts[name] != nil {
				return "", fmt.Errorf("„%s:“ steht zweimal da", name)
			}
			now, parts[name] = name, []string{}
			continue
		}
		if now == "" {
			if line != "" {
				return "", fmt.Errorf("„%s“ steht vor „Deutsch:“ und „English:“", line)
			}
			continue
		}
		parts[now] = append(parts[now], line)
		if strings.HasPrefix(line, "- ") {
			changes[now]++
		}
	}
	var out strings.Builder
	for _, name := range noteLanguages {
		body := strings.TrimSpace(strings.Join(parts[name], "\n"))
		if body == "" {
			return "", fmt.Errorf("unter „%s:“ steht nichts", name)
		}
		fmt.Fprintf(&out, "## %s\n\n%s\n\n", name, body)
	}
	if de, en := changes["Deutsch"], changes["English"]; de != en {
		return "", fmt.Errorf("%d Änderungen auf Deutsch, aber %d auf Englisch", de, en)
	}
	return strings.TrimSpace(out.String()) + "\n", nil
}
