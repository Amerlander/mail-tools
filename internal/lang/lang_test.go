package lang

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"testing"
	"testing/fstest"
	"time"
)

func in(t *testing.T, l Language) {
	t.Helper()
	before := Current()
	Set(l)
	t.Cleanup(func() { Set(before) })
}

func TestSaidInBothLanguages(t *testing.T) {
	cause := errors.New("x")
	late := Error("kein Passwort im Tresor") // made before the language is known, like the variables of a package
	day := time.Date(2026, 10, 21, 0, 0, 0, 0, time.UTC)
	say := func() string {
		wrapped := Errorf("Protokoll der Übertragung nicht lesbar: %w", cause)
		if !errors.Is(wrapped, cause) {
			t.Error("Errorf lost its cause")
		}
		b, _ := json.Marshal(struct{ L Text }{"Posteingang"})
		return fmt.Sprint(T("%d Mails", 3), "|", late, "|", wrapped, "|", string(b), "|", Number(1234567), "|", Day(day), "|", T("not in the catalog"))
	}
	in(t, German)
	if got, want := say(), `3 Mails|kein Passwort im Tresor|Protokoll der Übertragung nicht lesbar: x|{"L":"Posteingang"}|1.234.567|21.10.2026|not in the catalog`; got != want {
		t.Errorf("German: %s", got)
	}
	Set(English)
	if got, want := say(), `3 mails|no password in the vault|The log of the transfer cannot be read: x|{"L":"Inbox"}|1,234,567|21/10/2026|not in the catalog`; got != want {
		t.Errorf("English: %s", got)
	}
	if GermanOf(late) != "kein Passwort im Tresor" {
		t.Error("GermanOf:", GermanOf(late))
	}
}

func TestPagesAreExchanged(t *testing.T) {
	p := Pages{
		Texts: map[string]string{
			"Regeln":   "Rules",
			"gelöscht": "deleted",
			"neu":      "new",
			"${n} ${n === 1 ? 'Regel' : 'Regeln'} geändert": "changed ${n} ${n === 1 ? 'rule' : 'rules'}",
			"Der Ordner":                       "The folder’s name isn't free",
			`Mehr dazu <a href="#x">hier</a>.`: `More about it <a href="#x">here</a>.`,
			"Suchen":                           "Search",
		},
		In: map[string]map[string]string{"b.js": {"neu": "anew"}},
	}
	for _, c := range []struct{ file, src, want string }{
		{"a.js", "el('h2', {}, 'Regeln')", "el('h2', {}, 'Rules')"},
		{"a.js", "z.what === 'gelöscht' ? 'gelöscht' : ''", "z.what === 'gelöscht' ? 'deleted' : ''"},
		{"a.js", "`${n} ${n === 1 ? 'Regel' : 'Regeln'} geändert`", "`changed ${n} ${n === 1 ? 'rule' : 'rules'}`"},
		{"a.js", "// 'Regeln'\n/'Regeln'/.test(x)", "// 'Regeln'\n/'Regeln'/.test(x)"},
		{"a.js", "melde('Der Ordner')", `melde('The folder’s name isn\'t free')`},
		{"a.js", "el('b', {}, 'neu')", "el('b', {}, 'new')"},
		{"b.js", "el('b', {}, 'neu')", "el('b', {}, 'anew')"},
		{"a.html", `<html lang="de"><p>Mehr dazu <a href="#x">hier</a>.</p><input placeholder="Suchen">`, `<html lang="en"><p>More about it <a href="#x">here</a>.</p><input placeholder="Search">`},
	} {
		if got := p.Translate(c.file, c.src); got != c.want {
			t.Errorf("%s %s\n got %s\nwant %s", c.file, c.src, got, c.want)
		}
	}
	ui := FS(fstest.MapFS{"a.js": {Data: []byte("x('Regeln')")}}, p)
	read := func() string { b, _ := fs.ReadFile(ui, "a.js"); return string(b) }
	in(t, German)
	if read() != "x('Regeln')" {
		t.Error("German:", read())
	}
	Set(English)
	if read() != "x('Rules')" {
		t.Error("English:", read())
	}
}

func TestChosenOrThatOfTheSystem(t *testing.T) {
	in(t, German)
	dir := t.TempDir()
	Load(dir)
	if Current() != System() {
		t.Error("without a choice:", Current())
	}
	for _, l := range []Language{English, German} {
		if err := Choose(dir, l); err != nil || Current() != l {
			t.Fatal(l, err)
		}
		Set(German)
		if Load(dir); Current() != l {
			t.Error("not kept:", l)
		}
	}
	os.WriteFile(dir+"/"+FileName, []byte(`{"language":"fr"}`), 0o644)
	if Load(dir); Current() != System() {
		t.Error("an unknown language:", Current())
	}
	for name, want := range map[string]Language{"de": German, "de-AT": German, "de_DE.UTF-8": German, "DE": German, "en-DE": English, "den": English, "fr": English, "": English, "C": English} {
		if got := nearest(name); got != want {
			t.Errorf("%q: %s", name, got)
		}
	}
}
