package main

import (
	"testing"

	mailtools "mail-tools"
	"mail-tools/internal/lang"
	"mail-tools/internal/rules"
)

// The English demo leaves no German mail behind, and its folders are called what the program calls them in English.
func TestSpeakEnglish(t *testing.T) {
	for _, m := range speakEnglish() {
		t.Errorf("no English text in english.go for %q", m)
	}
	folders, err := rules.Locate(t.TempDir(), mailtools.Rules, mailtools.UI).Folders()
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range folders {
		for _, name := range f.Path {
			here, ok := inEnglish[name]
			if there := lang.In(lang.English, name); ok && here != there && !(here == "" && there == name) {
				t.Errorf("%q is %q in the demo and %q in the program", name, here, there)
			}
		}
	}
}
