package search

import (
	"database/sql"
	"reflect"
	"strings"
	"testing"
)

// Portiert aus packages/search/test/fold.test.js

func TestFold(t *testing.T) {
	for in, want := range map[string]string{
		"München": "muenchen", "MÜNCHEN": "muenchen", "Muenchen": "muenchen", "Straße": "strasse", "Öl Ärger": "oel aerger",
		// andere Diakritika (NFKD)
		"Café Ñandú": "cafe nandu", "ﬁnanz": "finanz",
	} {
		if got := Fold(in); got != want {
			t.Errorf("Fold(%q) = %q, erwartet %q", in, got, want)
		}
	}
	if Fold("münchen") != Fold("muenchen") || Collapse(Fold("münchen")) != "munchen" || Collapse(Fold("muenchen")) != Fold("munchen") {
		t.Error("münchen / muenchen / munchen: verschiedene Suchformen")
	}
	if got := AltForms("Treffen in München"); got != "munchen" {
		t.Errorf("AltForms: %q", got)
	}
}

func TestFoldWithMap(t *testing.T) {
	for _, s := range []string{"Grüße aus München", "Straße", "Café", "ABC", "x́y", "😀 Ä"} {
		if text, _ := FoldWithMap(s); text != Fold(s) {
			t.Errorf("FoldWithMap(%q) = %q, Fold = %q", s, text, Fold(s))
		}
	}
	text, start := FoldWithMap("aÜb")
	if text != "aueb" || !reflect.DeepEqual(start, []int{0, 1, 1, 2, 3}) {
		t.Errorf("FoldWithMap(aÜb) = %q %v", text, start)
	}
}

func TestSpamUndPapierkorb(t *testing.T) {
	for p, want := range map[string]bool{
		"Spam": true, "Spam/Phishing & Betrug": true, "INBOX/Junk-E-Mail": true, "Unerwünscht": true, "INBOX.Spam": true,
		"INBOX/Rechnungen": false, "Antispam-Infos": false,
	} {
		if IsSpamFolder(p) != want {
			t.Errorf("IsSpamFolder(%q) != %v", p, want)
		}
	}
	for _, f := range []string{"Trash", "Papierkorb", "Deleted Messages", "Gelöschte Elemente", "INBOX/trash/alt"} {
		if !IsTrashFolder(f) {
			t.Errorf("IsTrashFolder(%q)", f)
		}
	}
	if IsTrashFolder("INBOX") || IsTrashFolder("Spam") {
		t.Error("INBOX/Spam als Papierkorb erkannt")
	}
}

// Eingaben, die als FTS-Syntax gefaehrlich waeren
var boeseEingaben = []string{`"`, `""`, `"""`, `*`, `**`, `OR`, `AND`, `NOT`, `NEAR(`, `NEAR(a b`, `)`, `(`, `:`, `subject:`, `--`, `-`, `^`, `+`, `{a b}`,
	`a OR b`, `a AND NOT b`, `"offen`, `x"y"z`, `\`, `'`, `;DROP TABLE f;--`, `col:val*`, `*a`, `a*b`, "\x00", `   `, ``,
	strings.Repeat("ä", 600), strings.Repeat("wort ", 300), `"` + strings.Repeat("a b ", 200), `- - -`, `-wort`, `-"phrase"`, `zebra fütterung`, `ä ö -ü "ß x" (a)`}

func TestFTSAnfrage(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	mustExec(t, db, "CREATE VIRTUAL TABLE f USING fts5(subject, sender, recipients, body, alt, content='', contentless_delete=1, tokenize='unicode61 remove_diacritics 2', prefix='2 3')")
	mustExec(t, db, "INSERT INTO f(rowid, subject, sender, recipients, body, alt) VALUES(1, ?, ?, ?, ?, ?)", "treffen in muenchen", "a", "b", "or near and", "munchen")
	count := func(m string) (int, error) {
		rows, err := db.Query(`SELECT rowid FROM f WHERE f MATCH ?`, m)
		if err != nil {
			return 0, err
		}
		defer rows.Close()
		n := 0
		for rows.Next() {
			n++
		}
		return n, rows.Err()
	}
	t.Run("kein Syntaxfehler", func(t *testing.T) {
		for _, e := range boeseEingaben {
			m := BuildMatch(ParseQuery(e))
			if m == "" {
				continue
			}
			if _, err := count(m); err != nil {
				t.Errorf("%.40q -> %s: %v", e, m, err)
			}
		}
	})
	t.Run("Präfix und Umlaut-Varianten", func(t *testing.T) {
		for in, want := range map[string]string{
			"münch": `("muench"* OR "munch"*)`, "Rech 2024": `"rech"* AND "2024"*`, `"Gleis 12"`: `"gleis 12"`, `"Gleis 1`: `"gleis 1"`, "a": `"a"`,
			"rechnung -spam": `("rechnung"*) NOT ("spam"*)`, "OR": `"or"*`, "*:()": "",
		} {
			if got := BuildMatch(ParseQuery(in)); got != want {
				t.Errorf("BuildMatch(%q) = %q, erwartet %q", in, got, want)
			}
		}
	})
	t.Run("findet münchen/muenchen/munchen", func(t *testing.T) {
		for _, q := range []string{"münchen", "muenchen", "munchen", "Münch", "MUENCH"} {
			if n, err := count(BuildMatch(ParseQuery(q))); n != 1 || err != nil {
				t.Errorf("%s: %d %v", q, n, err)
			}
		}
	})
	t.Run("Segmente und Ausschnitt", func(t *testing.T) {
		m := MakeMatcher(ParseQuery("munchen gleis"))
		want := []Segment{{"In ", false}, {"München", true}, {" am ", false}, {"Gleis", true}}
		if got := Segments("In München am Gleis", m); !reflect.DeepEqual(got, want) {
			t.Errorf("Segments: %v", got)
		}
		lang := strings.Repeat("Füllwort ", 80) + "hier steht Gleis 12 in Muenchen " + strings.Repeat("Ende ", 80)
		s := Snippet(lang, m)
		if s[0].Text != "… " {
			t.Errorf("Ausschnitt beginnt mit %q", s[0].Text)
		}
		var hits []string
		var all strings.Builder
		for _, x := range s {
			if x.Hit {
				hits = append(hits, x.Text)
			}
			all.WriteString(x.Text)
		}
		if !reflect.DeepEqual(hits, []string{"Gleis", "Muenchen"}) || jsLen(all.String()) >= 260 {
			t.Errorf("Ausschnitt: %v (%d Zeichen)", hits, jsLen(all.String()))
		}
	})
}
