package rules_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mail-tools/internal/jsonx"
	. "mail-tools/internal/rules"
	"mail-tools/internal/rules/rulestest"
)

func placeRules(t *testing.T, list string) ([]*Rule, error) {
	t.Helper()
	v, err := jsonx.Parse([]byte(`{ "rules": [` + list + `] }`))
	if err != nil {
		t.Fatal(err)
	}
	return CompileFile(v, "common/x.json", rulestest.Folders)
}

// In a folder only the rules count that name it, in the default folder only those that name none.
func TestAtPlace(t *testing.T) {
	rs, err := placeRules(t, `
		{ "id": "all", "folder": "lesen", "when": {}, "sources": ["Kunden / Muster"] },
		{ "id": "both", "folder": "geld", "when": { "from": "a" }, "sources": ["INBOX", "kunden/muster"] },
		{ "id": "none", "folder": "geld", "when": { "from": "a" } },
		{ "id": "inbox", "folder": "geld", "when": {}, "sources": ["INBOX"] }`)
	if err != nil {
		t.Fatal(err)
	}
	at := func(standard bool, folder string) string {
		var ids []string
		for _, r := range AtPlace(rs, standard, func(name string) bool { return PlaceKey(name) == PlaceKey(folder) }) {
			ids = append(ids, r.ID)
		}
		return strings.Join(ids, " ")
	}
	for _, x := range []struct {
		standard     bool
		folder, want string
	}{
		{true, "INBOX", "both none"}, // a rule for all mails never empties the default folder
		{false, "INBOX", "both inbox"},
		{false, "INBOX/Kunden/Muster", "all both"},
		{true, "Kunden/Muster", "both none"},
		{false, "Kunden", ""},
	} {
		if got := at(x.standard, x.folder); got != x.want {
			t.Errorf("%s (default: %v): %q, want %q", x.folder, x.standard, got, x.want)
		}
	}
	if got := strings.Join(Places(rs), ", "); got != "Kunden / Muster, INBOX" {
		t.Errorf("places: %s", got)
	}
	m := &Message{From: "a"}
	if r := Classify(rs, m, "INBOX"); r == nil || r.ID != "both" {
		t.Errorf("in the inbox: %v", r)
	}
}

func TestPlaceErrors(t *testing.T) {
	for list, want := range map[string]string{
		`{ "id": "x", "folder": "lesen", "when": {} }`:                                                                          "leere Bedingung",
		`{ "id": "x", "folder": "lesen", "when": { "not": {} }, "sources": ["A"] }`:                                             "leere Bedingung",
		`{ "id": "x", "folder": "lesen", "suggest": true, "when": {}, "sources": ["A"] }`:                                       `"suggest" gibt es nicht`,
		`{ "id": "x", "folder": "posteingang", "when": { "youngerThan": "1d" }, "sources": ["A"] }`:                             `"posteingang" gibt es nicht`,
		`{ "id": "x", "folder": "posteingang", "when": { "youngerThan": "1d" }, "sources": ["INBOX"] }`:                         "",
		`{ "id": "x", "folder": "lesen", "suggest": true, "when": { "youngerThan": "1d", "from": "a" }, "sources": ["INBOX"] }`: "",
	} {
		_, err := placeRules(t, list)
		if got := ""; err != nil {
			got = err.Error()
			if want == "" || !strings.Contains(got, want) {
				t.Errorf("%s\n%s", list, got)
			}
		} else if want != "" {
			t.Errorf("%s: no error", list)
		}
	}
}

func words(parts []Part) string {
	var b strings.Builder
	for _, p := range parts {
		b.WriteString(strings.Join(p.Values, " oder ") + p.Text)
	}
	return b.String()
}

func TestPlaceInWords(t *testing.T) {
	rs, err := placeRules(t, `
		{ "id": "all", "folder": "lesen", "when": {}, "sources": ["Kunden/Muster"] },
		{ "id": "some", "folder": "lesen", "when": { "subject": "Rechnung" }, "sources": ["A", "B"] },
		{ "id": "either", "folder": "lesen", "when": { "any": [{ "subject": "Rechnung" }, { "from": "a@" }] }, "sources": ["A"] },
		{ "id": "inbox", "folder": "lesen", "when": { "subject": "Rechnung" }, "sources": ["INBOX"] }`)
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range [][2]string{
		{"Wenn die Mail in „Kunden / Muster“ liegt", "alle Mails in „Kunden / Muster“"},
		{"Wenn die Mail in „A“ oder „B“ liegt und der Betreff „Rechnung“ enthält", "in „A“ oder „B“: Betreff „Rechnung“"},
		{"Wenn die Mail in „A“ liegt und (der Betreff „Rechnung“ enthält oder der Absender „a@“ enthält)", "in „A“: Betreff „Rechnung“ oder Absender „a@“"},
		{"Wenn die Mail im Posteingang liegt und der Betreff „Rechnung“ enthält", "Betreff „Rechnung“"},
	} {
		if got := [2]string{words(rs[i].Sentence()), rs[i].Label()}; got != want {
			t.Errorf("%s:\n%q\nwant\n%q", rs[i].ID, got, want)
		}
	}
}

// The dialog makes and changes rules for a folder, and says what cannot be.
func TestOwnRulesForFolders(t *testing.T) {
	src := Source{FS: rulestest.FS, Own: filepath.Join(t.TempDir(), OwnFileName)}
	bills := OwnRule{Folder: "rechnungen", In: " Kunden/Muster ", Conditions: []Condition{{Field: "subject", Value: "Rechnung"}}}
	r, err := src.SaveOwn("", bills)
	if err != nil {
		t.Fatal(err)
	}
	if r.In() != "Kunden/Muster" || len(r.Simple()) != 1 {
		t.Errorf("saved: %q %v", r.In(), r.Simple())
	}
	// the same condition for the default folder is another rule, for the same folder it is not
	bills.In = ""
	if _, err := src.SaveOwn("", bills); err != nil {
		t.Error(err)
	}
	bills.In = "kunden/muster"
	if _, err := src.SaveOwn("", bills); err == nil {
		t.Error("the same rule twice")
	}
	all, err := src.SaveOwn("", OwnRule{Folder: "lesen", In: "Zur Buchhaltung"})
	if err != nil {
		t.Fatal(err)
	}
	if all.ID != "eigene:zur-buchhaltung" || all.Simple() == nil || len(all.Simple()) != 0 || View([]*Rule{all})[0].In != "Zur Buchhaltung" {
		t.Errorf("all mails: %s %v", all.ID, all.Simple())
	}
	if _, err := src.SaveOwn(all.ID, OwnRule{Folder: "lesen", In: "Zur Buchhaltung", Conditions: []Condition{{Field: "from", Value: "bank"}}}); err != nil {
		t.Error(err)
	}
	raw, err := os.ReadFile(src.Own)
	if err != nil || !strings.Contains(string(raw), `"sources": ["Zur Buchhaltung"]`) {
		t.Errorf("%s %v", raw, err)
	}

	for _, x := range []struct {
		rule        OwnRule
		field, want string
	}{
		{OwnRule{Folder: "lesen"}, "conditions", "mindestens eine Bedingung"},
		{OwnRule{Folder: InboxKey, In: "A"}, "folder", "nicht im Posteingang lassen"},
		{OwnRule{Folder: "lesen", In: "A", Suggest: true}, "", "Nur vorschlagen"},
		{OwnRule{Folder: "lesen", In: "5 lesen"}, "folder", "liegen die Mails schon"},
		{OwnRule{Folder: "lesen", In: "Spam/Werbung"}, "in", "keine eigenen Regeln"},
		{OwnRule{Folder: "lesen", In: "Unbestätigt"}, "in", "keine eigenen Regeln"},
		{OwnRule{Folder: "lesen", In: "A//B"}, "in", "einen Ordner wählen"},
	} {
		_, err := src.SaveOwn("", x.rule)
		in, ok := err.(*InputError)
		if !ok || in.Field != x.field || !strings.Contains(in.Msg, x.want) {
			t.Errorf("%+v: %v", x.rule, err)
		}
	}
}
