package rules

import (
	"fmt"
	"strings"
	"testing"
)

// JS is part of the fingerprint of the rules that every backup log remembers: a single other byte, and every installation
// would say once that its rules have changed.
func TestFoldersJS(t *testing.T) {
	f := Folders{{Key: "dev", Path: []string{"6 Meldungen", "Dev & Code"}, Icon: "code", Color: "blau"}, {Key: "omas", Path: []string{`Oma's \ Post`}}}
	want := `// Logische Ordner-Schluessel -> Pfad (Namen pro Ebene, wie in Mailbird sichtbar).
// Regeln verweisen NUR auf die Schluessel. Pfade koennen pro Konto in accounts.json
// unter "folderPaths": { "<key>": "<exakter IMAP-Pfad>" } ueberschrieben werden
// (siehe ` + "`npm run folders`" + ` fuer die echten IMAP-Pfade).
export const FOLDERS = {
  dev: ['6 Meldungen', 'Dev & Code'],
  omas: ['Oma\'s \\ Post'],
}
`
	if got := string(f.JS()); got != want {
		t.Errorf("got:\n%s", got)
	}
}

// Several keys may lead to one folder; whoever shows folders shows each once.
func TestPlaces(t *testing.T) {
	var got []string
	for _, p := range testFolders.Places() {
		got = append(got, fmt.Sprintf("%s=%s", p.Name(), strings.Join(p.Keys, "+")))
	}
	want := "Lesen=lesen, Bestellungen und Belege=bestellungen, Bestellungen und Belege / Rechnungen=rechnungen, Geld und Verträge=geld, " +
		"Benachrichtigungen=dev+server+konten, Spam=spamPhishing+spamGesund+spamWerbung, Unbestätigt=unbestaetigt"
	if s := strings.Join(got, ", "); s != want {
		t.Errorf("got  %s\nwant %s", s, want)
	}
}

func TestParseFolders(t *testing.T) {
	spam := `{ "key": "spamWerbung", "path": ["Spam"], "icon": "gesperrt", "color": "grau" }`
	for _, c := range []struct{ list, want string }{
		{`{ "key": "a", "path": ["A"], "icon": "buch", "color": "rot" }`, `Ordner "spamWerbung" fehlt`},
		{spam + `, ` + spam, `Ordner "spamWerbung" gibt es doppelt`},
		{spam + `, { "key": "a", "path": ["Spam"], "icon": "buch", "color": "grau" }`, `sind derselbe Ordner`},
		{spam + `, { "key": "posteingang", "path": ["A"], "icon": "buch", "color": "rot" }`, `nicht "posteingang"`},
		{spam + `, { "key": "a", "path": ["A/B"], "icon": "buch", "color": "rot" }`, `je Ebene einer`},
		{spam + `, { "key": "a", "path": [], "icon": "buch", "color": "rot" }`, `"path" fehlt`},
		{spam + `, { "key": "a", "path": ["A"], "color": "rot" }`, `"icon" und "color" fehlen`},
		{spam + `, { "key": "a", "pfad": ["A"], "icon": "buch", "color": "rot" }`, `unbekannter Schluessel "pfad"`},
	} {
		if _, err := ParseFolders([]byte(`{ "folders": [` + c.list + `] }`)); err == nil || !strings.HasPrefix(err.Error(), "folders.json: ") || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", c.want, err)
		}
	}
	// The usual names of all keys of a folder count for it, and none of them for the fingerprint
	usual := func(key, names string) string {
		return `, { "key": "` + key + `", "path": ["A"], "usual": ` + names + `, "icon": "buch", "color": "rot" }`
	}
	if f, err := ParseFolders([]byte(`{ "folders": [` + spam + usual("a", `["Post", "Mail"]`) + usual("b", `["Brief"]`) + `] }`)); err != nil ||
		strings.Join(f.Places()[1].Usual, " ") != "Post Mail Brief" || strings.Contains(string(f.JS()), "Post") {
		t.Errorf("usual: %+v %v", f, err)
	}
	if _, err := ParseFolders([]byte(`{ "folders": [` + spam + usual("a", `"Post"`) + `] }`)); err == nil {
		t.Error("usual without a list")
	}
	// The folder for new senders comes by itself, without a change of the fingerprint, unless the set has its own
	f, err := ParseFolders([]byte(`{ "about": "x", "folders": [` + spam + `] }`))
	if err != nil || len(f) != 2 || f[1].Name() != "Unbestätigt" || strings.Contains(string(f.JS()), "Unbest") {
		t.Errorf("valid: %v %v", f, err)
	}
	f, err = ParseFolders([]byte(`{ "folders": [` + spam + `, { "key": "unbestaetigt", "path": ["Neu"], "icon": "buch", "color": "rot" }] }`))
	if err != nil || len(f) != 2 || f.Unconfirmed().Name() != "Neu" {
		t.Errorf("its own folder: %v %v", f, err)
	}
}
