package mailtools

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"

	"mail-tools/internal/lang"
	"mail-tools/internal/lang/langcheck"
)

// Every text of the interface has an English one, and the catalogs hold nothing else. What is wrong is named here as by `go run ./cmd/texts`.
func TestTexts(t *testing.T) {
	pages, err := CheckTexts()
	if err != nil {
		t.Fatal(err)
	}
	source, err := langcheck.Go(".")
	if err != nil {
		t.Fatal(err)
	}
	for where, r := range map[string]lang.Report{"packages/ui/en.json": pages, "internal/lang/en.json": source} {
		for what, list := range map[string][]string{"lacks": r.Missing, "has for nothing": r.Unused, "has wrong": r.Wrong} {
			if len(list) > 0 {
				t.Errorf("%s %s:\n%s", where, what, strings.Join(list, "\n"))
			}
		}
	}
}

// What a model is told about the interface: buttons and pages by the names they have there.
func TestPromptNamesButtons(t *testing.T) {
	lang.Set(lang.English)
	defer lang.Set(lang.German)
	for _, name := range []string{"Posteingang ansehen", "Ordner vorschlagen", "Regeln optimieren", "Seite bauen lassen", "Regel-Entwurf", "Postfach sortieren", "Postfächer"} {
		if got, want := lang.Prompt("„"+name+"“"), "“"+pages.Texts[name]+"”"; got != want {
			t.Errorf("%s: a model hears %s, the page says %s", name, got, want)
		}
	}
	for _, way := range [][]string{{"Einstellungen", "Agenten"}, {"Regeln", "Neue Regel"}} {
		english := make([]string, len(way))
		for i, name := range way {
			english[i] = pages.Texts[name]
		}
		if got, want := lang.Prompt(strings.Join(way, " > ")), strings.Join(english, " > "); got != want {
			t.Errorf("a model hears %s, the page says %s", got, want)
		}
	}
}

// A quoted 'de' in a script is the locale of a list, a time or an order, and the English page gets 'en' for it. Anywhere else it would be the
// language itself: the button “Deutsch” of the setup asked for English that way.
func TestGermanAsALocale(t *testing.T) {
	const key = "de"
	if pages.Texts[key] != "en" {
		t.Skip("'de' stays as it is in English too")
	}
	locale := regexp.MustCompile(`(Intl\.\w+\(|\.localeCompare\([^()]*, )'de'`)
	only := lang.Pages{Texts: map[string]string{key: pages.Texts[key]}}
	dir := sub(ui, "packages/ui/public")
	files, err := fs.Glob(dir, "*.js")
	if err != nil || len(files) == 0 {
		t.Fatal("no scripts", err)
	}
	for _, name := range files {
		b, err := fs.ReadFile(dir, name)
		if err != nil {
			t.Fatal(err)
		}
		was := strings.Split(locale.ReplaceAllString(string(b), "$1''"), "\n")
		for i, line := range strings.Split(only.Translate(name, strings.Join(was, "\n")), "\n") {
			if line != was[i] {
				t.Errorf("%s:%d: 'de' is no locale here, but is 'en' in English: %s", name, i+1, strings.TrimSpace(was[i]))
			}
		}
	}
}
