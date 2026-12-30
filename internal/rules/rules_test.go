package rules

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mail-tools/internal/jsonx"
)

// Portiert aus rules.test.js, rule-files.test.js (ohne den Schema-Test mit ajv) und dem Engine-Teil von content.test.js.

var repoRules = os.DirFS(filepath.Join("..", "..", "rules"))

// testFolders are the folders of the general rules.
var testFolders = func() Folders {
	f, err := Source{FS: repoRules}.Folders()
	if err != nil {
		panic(err)
	}
	return f
}()

// The general rules are in order: every file loads and stands in the house style, the interface knows the folders' icons
// and colours, and every case of rules/fixtures.json lands where it should.
func TestFixtures(t *testing.T) {
	n, problems := Check(repoRules, repoRules, os.DirFS(filepath.Join("..", "..", "packages", "ui", "public")))
	for _, err := range problems {
		t.Error(err)
	}
	if n < 100 {
		t.Errorf("only %d cases", n)
	}
}

// when uebersetzt eine Bedingung aus JSON (wie in einer Regeldatei).
func when(t *testing.T, src string) *Cond {
	t.Helper()
	rs, err := CompileFile(parse(t, `{ "rules": [{ "id": "r", "folder": "dev", "when": `+src+` }] }`), "", testFolders)
	if err != nil {
		t.Fatal(err)
	}
	return rs[0].When
}

func parse(t *testing.T, src string) any {
	t.Helper()
	v, err := jsonx.Parse([]byte(src))
	if err != nil {
		t.Fatalf("%v: %s", err, src)
	}
	return v
}

func TestMatcher(t *testing.T) {
	m := &Message{From: "A <a@b.c>", To: "x@y.z", Subject: "Hallo Welt", Date: time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC), Headers: map[string]string{"list-id": "<x.list>"}}
	cases := []struct {
		when string
		want bool
	}{
		// kombiniert UND/ODER/NICHT
		{`{ "all": [{ "from": "a@b" }, { "not": { "subject": "xyz" } }] }`, true},
		{`{ "any": [{ "subject": "nope" }, { "to": "x@y" }] }`, true},
		{`{ "from": "a@b", "subject": "nope" }`, false},
		// since/before und listId
		{`{ "since": "2026-01-01" }`, true},
		{`{ "before": "2026-01-01" }`, false},
		{`{ "since": "2026-03-01" }`, true},
		{`{ "before": "2026-03-01" }`, false},
		{`{ "listId": "x.list" }`, true},
		{`{ "header": { "List-ID": "/^<x\\./" } }`, true},
		// Regex mit JavaScript-Semantik
		{`{ "subject": "/^hallo welt$/i" }`, true},
		{`{ "subject": "/Welt$/" }`, true},
		{`{ "subject": "/welt$/" }`, false},
	}
	for _, c := range cases {
		if got := when(t, c.when).Matches(m); got != c.want {
			t.Errorf("%s: %v", c.when, got)
		}
	}
	if when(t, `{ "since": "2026-01-01" }`).Matches(&Message{}) {
		t.Error("ohne Datum trifft since")
	}
	// $ ohne Flag m passt nur am Ende, nicht vor einem letzten Zeilenumbruch (wie JavaScript)
	if when(t, `{ "subject": "/welt$/" }`).Matches(&Message{Subject: "welt\n"}) {
		t.Error("$ trifft vor dem Zeilenumbruch")
	}
	if !when(t, `{ "subject": "/welt$/m" }`).Matches(&Message{Subject: "welt\nx"}) {
		t.Error("$ mit Flag m")
	}
}

func str(s string) *string { return &s }

func basis(body *string) *Message {
	return &Message{From: "X <x@y.example>", Subject: "Hallo", Date: time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC), Headers: map[string]string{}, Body: body}
}

func TestBody(t *testing.T) {
	// ohne msg.body trifft body/bodyScore nie
	if when(t, `{ "body": "werbeanzeige" }`).Matches(basis(nil)) || when(t, `{ "bodyScore": { "patterns": ["a"], "min": 1 } }`).Matches(basis(nil)) {
		t.Error("ohne Text getroffen")
	}

	// String-Muster: ohne Gross/Klein, Umlaute = ae/oe/ue, Bindestrich = Leerzeichen, Zeilenumbruch, unsichtbare Zeichen
	m := basis(str("RUECKERSTATTUNGS\u00adQUOTE\n30 Tage\nGeld-zurück-\u200bGarantie *fett*"))
	for w, want := range map[string]bool{
		`{ "body": "Rückerstattungsquote" }`:         true,
		`{ "body": "30-Tage-Geld-zurück-Garantie" }`: true,
		`{ "body": "fett" }`:                         true,
		`{ "body": "nicht drin" }`:                   false,
	} {
		if got := when(t, w).Matches(m); got != want {
			t.Errorf("%s: %v", w, got)
		}
	}
	if got := FoldText("Größe  Ä-Ö"); got != "groesse ae oe" {
		t.Errorf("FoldText: %q", got)
	}

	// Regex-Muster: Zeilenumbrueche als ein Leerzeichen, Umlaute bleiben
	m = basis(str("Verfügbarkeit &\n  Preise prüfen →"))
	if !when(t, `{ "body": "/verfügbarkeit & preise prüfen/i" }`).Matches(m) || !when(t, `{ "body": ["/nein/", "/preise\\sprüfen/i"] }`).Matches(m) {
		t.Error("Regex gegen bereinigten Text")
	}

	// prueft nur den Anfang (BodyMaxChars)
	if when(t, `{ "body": "werbeanzeige" }`).Matches(basis(str(strings.Repeat("x ", BodyMaxChars) + "werbeanzeige"))) {
		t.Error("Text nach BodyMaxChars geprueft")
	}

	// bodyScore zaehlt verschiedene Eintraege bis min
	score := func(n string) *Cond {
		return when(t, `{ "bodyScore": { "patterns": ["praxistest", "/ergebnis variiert/i", ["rabatt", "garantie"]], "min": `+n+` } }`)
	}
	m = basis(str("Im Praxistest: das Ergebnis variiert."))
	if !score("2").Matches(m) || score("3").Matches(m) {
		t.Error("bodyScore min")
	}
	// ein Listeneintrag zaehlt nur einmal, auch wenn mehrere seiner Muster treffen
	if score("2").Matches(basis(str("Rabatt und Garantie"))) || !score("2").Matches(basis(str("Rabatt, Garantie, Praxistest"))) {
		t.Error("bodyScore: verschachtelte Liste zaehlt einmal")
	}
}

func rulesOf(t *testing.T, src string) []*Rule {
	t.Helper()
	rs, err := CompileFile(parse(t, src), "common/x.json", testFolders)
	if err != nil {
		t.Fatal(err)
	}
	return rs
}

func TestUsesBody(t *testing.T) {
	rs := rulesOf(t, `{ "rules": [
		{ "id": "a", "folder": "dev", "when": { "from": "a" } },
		{ "id": "b", "folder": "dev", "when": { "all": [{ "from": "a" }, { "any": [{ "subject": "x" }, { "not": { "body": "y" } }] }] } },
		{ "id": "c", "folder": "dev", "when": { "bodyScore": { "patterns": ["a"], "min": 1 } } }
	] }`)
	if rs[0].UsesBody() || !rs[1].UsesBody() || !rs[2].UsesBody() {
		t.Error("UsesBody")
	}
	if HasContentRules(rs[:1]) || !HasContentRules(rs) {
		t.Error("HasContentRules")
	}
}

func TestZweiDurchgaenge(t *testing.T) {
	rules := rulesOf(t, `{ "rules": [
		{ "id": "inhalt", "folder": "spamWerbung", "when": { "body": "werbeanzeige" } },
		{ "id": "absender", "folder": "lesen", "when": { "from": "news@" } },
		{ "id": "inhalt-nur-inbox", "folder": "spamGesund", "when": { "body": "kapseln" }, "sources": ["INBOX"] }
	] }`)
	id := func(r *Rule) string {
		if r == nil {
			return ""
		}
		return r.ID
	}
	// Absender-Regeln gewinnen immer, auch wenn eine Inhaltsregel weiter vorne steht
	m := basis(str("Diese E-Mail ist eine Werbeanzeige"))
	m.From = "news@shop.example"
	if id(Classify(rules, m, "INBOX")) != "absender" || id(ClassifyFirstPass(rules, m, "INBOX")) != "absender" {
		t.Error("Absender-Regel gewinnt nicht")
	}
	// Inhaltsregeln nur im zweiten Durchgang und nur mit body
	ohne, mit := basis(nil), basis(str("Werbeanzeige"))
	if ClassifyFirstPass(rules, mit, "INBOX") != nil || Classify(rules, ohne, "INBOX") != nil || ClassifySecondPass(rules, ohne, "INBOX") != nil {
		t.Error("Inhaltsregel ohne Text oder im ersten Durchgang")
	}
	if id(Classify(rules, mit, "INBOX")) != "inhalt" || id(ClassifySecondPass(rules, mit, "INBOX")) != "inhalt" {
		t.Error("Inhaltsregel im zweiten Durchgang")
	}
	// sources gelten auch fuer Inhaltsregeln (ohne Gross/Klein)
	k := basis(str("Kapseln"))
	if id(ClassifySecondPass(rules, k, "inbox")) != "inhalt-nur-inbox" || ClassifySecondPass(rules, k, "Archiv") != nil {
		t.Error("sources")
	}
}

func TestMuster(t *testing.T) {
	// "/regex/flags" wird Regex, Text bleibt Text, { text } ist immer Text
	r := rulesOf(t, `{ "rules": [{ "id": "r", "folder": "dev", "when": { "from": ["/^x\\d$/i", "plain", { "text": "/sieht/aus/wie/regex/" }, { "text": "@kein-verweis" }] } }] }`)[0]
	p := r.When.Clauses[0].Pattern
	if p.List[0].Regex == nil || p.List[0].Regex.String() != `/^x\d$/i` || p.List[1].Text != "plain" ||
		p.List[2].Text != "/sieht/aus/wie/regex/" || p.List[3].Text != "@kein-verweis" || r.File != "common/x.json" {
		t.Errorf("Muster: %s", jsonOf(t, r.When.JSON()))
	}

	// "@liste" setzt die Liste ein; in einer Liste an Ort und Stelle (auch in anderen Listen)
	rs := rulesOf(t, `{ "lists": { "a": { "patterns": ["eins", "/zwei/i"] }, "b": { "note": "a plus drei", "patterns": ["@a", "drei"] } },
		"rules": [
			{ "id": "r1", "folder": "dev", "when": { "subject": "@a" } },
			{ "id": "r2", "folder": "dev", "when": { "bodyScore": { "patterns": "@b", "min": 3 } } }
		] }`)
	if got := jsonOf(t, rs[0].When.JSON()); got != `{"subject":["eins","/zwei/i"]}` {
		t.Errorf("r1: %s", got)
	}
	if got := jsonOf(t, rs[1].When.JSON()); got != `{"bodyScore":{"patterns":["eins","/zwei/i","drei"],"min":3}}` {
		t.Errorf("r2: %s", got)
	}
	if !rs[1].When.Matches(basis(str("eins zwei drei"))) || rs[1].When.Matches(basis(str("eins zwei"))) {
		t.Error("bodyScore mit Liste")
	}

	// uebernimmt note und sources, about und $schema sind erlaubt
	r = rulesOf(t, `{ "$schema": "../../rules.schema.json", "about": "Datei", "rules": [{ "id": "x", "folder": "lesen", "note": "weil", "when": { "from": "a" }, "sources": ["INBOX"] }] }`)[0]
	if r.ID != "x" || r.Folder != "lesen" || r.Note != "weil" || len(r.Sources) != 1 || r.Sources[0] != "INBOX" {
		t.Errorf("Regel: %+v", r)
	}
}

func jsonOf(t *testing.T, v any) string {
	t.Helper()
	b, err := jsonx.Marshal(v, "")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// fehlerfaelle wie in rule-files.test.js: Datei (JSON) und erwarteter Anfang bzw. Teil der Meldung
var fehlerfaelle = []struct{ name, data, want string }{
	{"unbekannter Ordner", `{ "rules": [{ "id": "x", "folder": "gibtsnicht", "when": { "from": "a" } }] }`, `common/99-test.json, Regel "x": unbekannter Ordner-Schluessel "gibtsnicht"`},
	{"unbekannter Schluessel in der Regel", `{ "rules": [{ "id": "x", "folder": "dev", "when": { "from": "a" }, "kommentar": "nein" }] }`, `Regel "x": unbekannter Schluessel "kommentar"`},
	{"unbekannter Matcher", `{ "rules": [{ "id": "x", "folder": "dev", "when": { "all": [{ "frm": "a" }] } }] }`, `Regel "x", when.all[0].frm: unbekannter Matcher "frm"`},
	{"unbekannter Schluessel in der Datei", `{ "rules": [], "regeln": [] }`, `unbekannter Schluessel "regeln"`},
	{"kaputte Regex", `{ "rules": [{ "id": "x", "folder": "dev", "when": { "subject": ["ok", "/(offen/i"] } }] }`, `Regel "x", when.subject[1]: kaputte Regex /(offen/i`},
	{"Flag g", `{ "rules": [{ "id": "r", "folder": "dev", "when": { "from": "/a/g" } }] }`, `erlaubte Flags sind i, m, s`},
	{"Text wie Regex mit falschen Flags", `{ "rules": [{ "id": "r", "folder": "dev", "when": { "from": "/pfad/datei" } }] }`, `erlaubte Flags`},
	{"unbekannte Liste", `{ "rules": [{ "id": "r", "folder": "dev", "when": { "from": "@muster.example" } }] }`, `unbekannte Liste "@muster.example" (Text, der mit @ beginnt, als { "text": "@muster.example" } schreiben)`},
	{"Liste bindet sich selbst ein", `{ "lists": { "a": { "patterns": ["@b"] }, "b": { "patterns": ["@a"] } }, "rules": [{ "id": "r", "folder": "dev", "when": { "from": "@a" } }] }`, `bindet sich selbst ein`},
	{"kaputte Regex in ungenutzter Liste", `{ "lists": { "a": { "patterns": ["/[/"] } }, "rules": [] }`, `Liste "a", patterns[0]: kaputte Regex`},
	{"fehlende id", `{ "rules": [{ "folder": "dev", "when": { "from": "a" } }] }`, `Regel Nr. 1: "id" fehlt`},
	{"fehlendes when", `{ "rules": [{ "id": "x", "folder": "dev" }] }`, `Regel "x": "when" fehlt`},
	{"leere Bedingung", `{ "rules": [{ "id": "r", "folder": "dev", "when": {} }] }`, `leere Bedingung`},
	{"leerer Text", `{ "rules": [{ "id": "r", "folder": "dev", "when": { "from": "" } }] }`, `nicht leerer Text`},
	{"bodyScore ohne min", `{ "rules": [{ "id": "r", "folder": "dev", "when": { "bodyScore": { "patterns": ["a"] } } }] }`, `bodyScore.min: erwartet eine ganze Zahl ab 1`},
	{"bodyScore.min zu gross", `{ "rules": [{ "id": "r", "folder": "dev", "when": { "bodyScore": { "patterns": ["a", "b"], "min": 3 } } }] }`, `3 ist mehr als die 2 Eintraege`},
	{"Datum", `{ "rules": [{ "id": "r", "folder": "dev", "when": { "since": "1.1.2026" } }] }`, `Datum als "JJJJ-MM-TT"`},
	{"Monat 13", `{ "rules": [{ "id": "r", "folder": "dev", "when": { "since": "2026-13-01" } }] }`, `Datum als "JJJJ-MM-TT"`},
	{"kein rules", `{ "about": "x" }`, `"rules" fehlt`},
	{"about kein Text", `{ "about": 1, "rules": [] }`, `common/99-test.json: "about" muss Text sein`},
	{"sources leer", `{ "rules": [{ "id": "x", "folder": "dev", "when": { "from": "a" }, "sources": [] }] }`, `"sources" muss eine nicht leere Liste`},
	{"Listenname", `{ "lists": { "A": { "patterns": ["a"] } }, "rules": [] }`, `Liste "A": Name nur aus a-z, 0-9 und -`},
	{"header leer", `{ "rules": [{ "id": "r", "folder": "dev", "when": { "header": {} } }] }`, `when.header: erwartet { "kopfzeile": Muster }`},
	{"leere Liste", `{ "rules": [{ "id": "r", "folder": "dev", "when": { "from": [] } }] }`, `when.from: leere Liste`},
}

func TestFehler(t *testing.T) {
	for _, f := range fehlerfaelle {
		_, err := CompileFile(parse(t, f.data), "common/99-test.json", testFolders)
		if err == nil || !strings.Contains(err.Error(), f.want) {
			t.Errorf("%s: %v", f.name, err)
		}
	}
}

func writeRule(t *testing.T, dir, file, src string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(file))
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestLoad(t *testing.T) {
	// laedt Konto-Regeln vor den gemeinsamen, je nach Dateiname, und nur .json
	r := t.TempDir()
	writeRule(t, r, FoldersFile, `{ "folders": [{ "key": "dev", "path": ["Technik"], "icon": "code", "color": "blau" },
		{ "key": "spamWerbung", "path": ["Spam"], "icon": "gesperrt", "color": "grau" }] }`)
	writeRule(t, r, "common/20-b.json", `{ "rules": [{ "id": "b", "folder": "dev", "when": { "from": "b" } }] }`)
	writeRule(t, r, "common/10-a.json", `{ "rules": [{ "id": "a", "folder": "dev", "when": { "from": "a" } }] }`)
	writeRule(t, r, "common/liesmich.txt", "kein JSON")
	writeRule(t, r, "accounts/konto/05-k.json", `{ "rules": [{ "id": "k", "folder": "dev", "when": { "to": "k" } }] }`)
	src := Source{FS: os.DirFS(r)}
	rules, err := src.Load("konto")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, x := range rules {
		got = append(got, x.File+":"+x.ID)
	}
	if strings.Join(got, " ") != "konto/05-k.json:k common/10-a.json:a common/20-b.json:b" {
		t.Errorf("Reihenfolge: %v", got)
	}
	if rules, _ := src.Load(""); len(rules) != 2 {
		t.Errorf("ohne Konto: %d Regeln", len(rules))
	}
	if files, _ := src.Files("konto"); strings.Join(files, " ") != "accounts/konto/05-k.json common/10-a.json common/20-b.json" {
		t.Errorf("Files: %v", files)
	}
	if _, err := src.Load("../konto"); err == nil {
		t.Error("Kontoname mit Pfad")
	}

	// doppelte ID ueber Dateien hinweg und kaputtes JSON melden die Dateien
	writeRule(t, r, "accounts/konto/05-k.json", `{ "rules": [{ "id": "a", "folder": "dev", "when": { "to": "k" } }] }`)
	if _, err := src.Load("konto"); err == nil || err.Error() != `Doppelte Regel-ID "a" (konto/05-k.json und common/10-a.json)` {
		t.Errorf("doppelte ID: %v", err)
	}
	writeRule(t, r, "common/10-a.json", `{ "rules": [ }`)
	if _, err := src.Load(""); err == nil || !strings.HasPrefix(err.Error(), "common/10-a.json: kein gueltiges JSON") {
		t.Errorf("kaputtes JSON: %v", err)
	}
}

func TestFormat(t *testing.T) {
	src := `{"$schema":"../../rules.schema.json","about":"Ä \"x\"","lists":{"l":{"note":"n","patterns":["a","/b/i"]}},` +
		`"rules":[{"id":"kurz","folder":"dev","when":{"from":"a"}},` +
		`{"id":"lang","folder":"dev","note":"` + strings.Repeat("n", 90) + `","when":{"all":[{"from":"x"},{"not":{"subject":"@l"}}]}},` +
		`{"id":"liste","folder":"dev","when":{"from":["` + strings.Repeat("a", 50) + `","` + strings.Repeat("b", 50) + `","` + strings.Repeat("c", 50) + `"]}}]}`
	want := `{
  "$schema": "../../rules.schema.json",
  "about": "Ä \"x\"",
  "lists": { "l": { "note": "n", "patterns": ["a", "/b/i"] } },
  "rules": [
    { "id": "kurz", "folder": "dev", "when": { "from": "a" } },
    {
      "id": "lang",
      "folder": "dev",
      "note": "` + strings.Repeat("n", 90) + `",
      "when": { "all": [{ "from": "x" }, { "not": { "subject": "@l" } }] }
    },
    {
      "id": "liste",
      "folder": "dev",
      "when": {
        "from": [
          "` + strings.Repeat("a", 50) + `", "` + strings.Repeat("b", 50) + `",
          "` + strings.Repeat("c", 50) + `"
        ]
      }
    }
  ]
}
`
	if got := string(Format(parse(t, src))); got != want {
		t.Errorf("Format:\n%s", got)
	}
	// Lesen und Schreiben: dieselbe Datei, Windows-Zeilenenden bleiben
	dir := t.TempDir()
	file := filepath.Join(dir, "10-x.json")
	os.WriteFile(file, bytes.ReplaceAll([]byte(want), []byte("\n"), []byte("\r\n")), 0o644)
	data, err := ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	data.Obj("lists").Obj("l").Set("note", "neu")
	if err := WriteFile(file, "common/10-x.json", data, testFolders); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(file)
	if string(got) != strings.ReplaceAll(strings.Replace(want, `"note": "n"`, `"note": "neu"`, 1), "\n", "\r\n") {
		t.Errorf("Zurueckschreiben:\n%s", got)
	}
	// Eine fehlerhafte Datei wird nicht geschrieben
	data.Set("rules", []any{jsonx.NewObject().Set("id", "x")})
	if err := WriteFile(file, "common/10-x.json", data, testFolders); err == nil || !strings.Contains(err.Error(), `common/10-x.json, Regel "x": "folder" fehlt`) {
		t.Errorf("fehlerhafte Datei: %v", err)
	}
	if after, _ := os.ReadFile(file); !bytes.Equal(after, got) {
		t.Error("fehlerhafte Datei wurde geschrieben")
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("temporaere Datei bleibt liegen: %d Dateien", len(entries))
	}
}

func TestTextFunktionen(t *testing.T) {
	cases := []struct{ in, plain, folded string }{
		{"  Größe\u00a0 Ä-Ö  ", "Größe Ä-Ö", "groesse ae oe"},
		{"a\u200b\u00adb **fett** \ufeff", "ab fett", "ab fett"},
		{"ΟΔΟΣ ΣΑ", "ΟΔΟΣ ΣΑ", "οδος σα"},
		{"İstanbul", "İstanbul", "i̇stanbul"},
		{"Straße \u2013 STRASSE \u2212 x", "Straße \u2013 STRASSE \u2212 x", "strasse strasse x"},
		{"a\u0308", "ä", "ae"}, // NFC
	}
	for _, c := range cases {
		if got := BodyPlain(c.in); got != c.plain {
			t.Errorf("BodyPlain(%q) = %q", c.in, got)
		}
		if got := FoldText(c.in); got != c.folded {
			t.Errorf("FoldText(%q) = %q", c.in, got)
		}
	}
	// Kappung in UTF-16-Einheiten wie s.slice(0, n)
	long := strings.Repeat("x", BodyMaxChars-1) + "😀y"
	if got := BodyPlain(long); got != strings.Repeat("x", BodyMaxChars-1) {
		t.Errorf("Kappung mitten im Ersatzzeichenpaar: %d", len(got))
	}
}
