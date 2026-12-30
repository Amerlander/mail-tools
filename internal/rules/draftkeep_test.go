package rules

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const keepRules = `{
  "$schema": "../rules.schema.json",
  "lists": {
    "ton": { "patterns": ["ton.example", "@glasur"] },
    "glasur": { "patterns": ["glasur.example"] },
    "markt": { "patterns": ["markt.example"] }
  },
  "rules": [
    { "id": "shop", "folder": "lesen", "when": { "from": "shop.example" } },
    { "id": "ton", "folder": "geld", "note": "Material", "when": { "from": "@ton" } },
    { "id": "ofen", "folder": "geld", "when": { "from": "ofen.example" } },
    { "id": "glasur", "folder": "dev", "when": { "subject": "@glasur" } },
    { "id": "markt", "folder": "dev", "when": { "from": "@markt" } }
  ]
}
`

// By hand, a line per mail and some space between.
const keepCases = `[
  { "from": "a@ton.example", "subject": "Erster",   "expect": "geld" },
  { "from": "a@shop.example", "subject": "Danke", "expect": "lesen" },

  { "from": "b@glasur.example", "subject": "Zweiter", "expect": "geld" },
  { "from": "c@markt.example", "subject": "Dritter", "expect": "dev" },
  { "from": "d@ofen.example", "subject": "Vierter", "expect": "geld" }
]
`

func keepHome(t *testing.T) (home, draftDir) {
	h := newHome(t)
	h.write(shop, keepRules)
	h.write(CasesFile, keepCases)
	if x, err := h.rules().TakeOver(""); err != nil || x.Problems != nil {
		t.Fatal(x.Problems, err)
	}
	return h, h.draft()
}

func (d draftDir) read(name string) string {
	b, _ := os.ReadFile(filepath.Join(d.dir, filepath.FromSlash(name)))
	return string(b)
}

func (d draftDir) drop(ids ...string) {
	d.Helper()
	for _, id := range ids {
		if _, err := d.try().EditRule(d.dir, RuleEdit{Do: DeleteRule, At: shop, ID: id}); err != nil {
			d.Fatal(err)
		}
	}
}

func (d draftDir) keep(at, id string) *Tried {
	d.Helper()
	if changed, err := d.try().KeepRule(d.dir, at, id); err != nil || !changed {
		d.Fatalf("%s: %v %v", id, changed, err)
	}
	x := d.try()
	if x.Problems != nil || x.Failed != nil {
		d.Fatalf("%s: %v %v", id, x.Problems, x.Failed)
	}
	return x
}

func (d draftDir) order() string {
	d.Helper()
	all, err := d.try().Source.LoadAll("")
	if err != nil {
		d.Fatal(err)
	}
	var out []*Rule
	for _, r := range all {
		if r.At == shop {
			out = append(out, r)
		}
	}
	return ids(out)
}

// Rules that go come back one by one, each at its place, with their lists and cases. With all of them back the files are as they were, to the letter.
func TestDraftKeep(t *testing.T) {
	t.Parallel()
	h, d := keepHome(t)
	rules, cases := d.read(shop), d.read(CasesFile)
	d.drop("shop", "ton", "ofen", "markt")
	if s := d.read(shop); d.order() != "glasur" || strings.Contains(s, "@ton") || strings.Contains(s, "markt.example") || strings.Contains(d.read(CasesFile), "from") {
		t.Fatalf("taken out:\n%s\n%s", s, d.read(CasesFile))
	}

	d.keep(shop, "ton")
	if s := d.read(CasesFile); d.order() != "ton glasur" || strings.Count(s, "from") != 2 || !strings.Contains(s, `"Erster",   "expect": "geld"`) || !strings.Contains(s, "Zweiter") {
		t.Errorf("one back: %s\n%s", d.order(), s)
	}
	if changed, err := d.try().KeepRule(d.dir, shop, "ton"); changed || err != nil {
		t.Errorf("once more: %v %v", changed, err)
	}
	if d.keep(shop, "markt"); d.order() != "ton glasur markt" {
		t.Errorf("order: %s", d.order())
	}
	if d.keep(shop, "ofen"); d.order() != "ton ofen glasur markt" {
		t.Errorf("order: %s", d.order())
	}
	if x := d.keep(shop, "shop"); len(x.Changes) != 0 || d.read(shop) != rules || d.read(CasesFile) != cases {
		t.Errorf("all back: %s\n%s\n%s", listed(x.Changes), d.read(shop), d.read(CasesFile))
	}
	if _, err := d.try().KeepRule(d.dir, shop, "nie"); err == nil {
		t.Error("no such rule")
	}
	if h.edits() != "" {
		t.Error("the rules that apply were touched")
	}

	// Taken over, the rule that was kept still applies, and what the draft changes besides, too
	d.drop("ton", "markt")
	d.keep(shop, "ton")
	if title, err := d.take(); err != nil || title != "Entwurf: Liste „markt“ gelöscht, Regel gelöscht (Absender „markt.example“), Testfall „c@markt.example | Dritter“ gelöscht" {
		t.Fatalf("%q %v", title, err)
	}
	if h.goes("x@glasur.example") != "geld" || h.goes("x@markt.example") != "-" {
		t.Errorf("after: %s %s", h.goes("x@glasur.example"), h.goes("x@markt.example"))
	}
}

// A rule that is switched off, changed or moved is as today again. What the draft put before it stays there and takes its mails first.
func TestDraftKeepChanged(t *testing.T) {
	t.Parallel()
	_, d := keepHome(t)
	rules, cases := d.read(shop), d.read(CasesFile)

	if _, err := d.try().EditRule(d.dir, RuleEdit{Do: SwitchOff, At: shop, ID: "ton"}); err != nil {
		t.Fatal(err)
	}
	if x := d.keep(shop, "ton"); len(x.Changes) != 0 || d.read(shop) != rules {
		t.Errorf("switched on: %s", listed(x.Changes))
	}

	// Another folder: its cases went along and come back
	if _, err := d.try().EditRule(d.dir, RuleEdit{Do: SetSimple, At: shop, ID: "ofen", Rule: OwnRule{Folder: "dev", Conditions: from("ofen.example")}}); err != nil {
		t.Fatal(err)
	}
	if s := d.read(CasesFile); !strings.Contains(s, `"Vierter", "expect": "dev"`) {
		t.Fatalf("cases: %s", s)
	}
	if x := d.keep(shop, "ofen"); len(x.Changes) != 0 || d.read(CasesFile) != cases {
		t.Errorf("the folder of today: %s\n%s", listed(x.Changes), d.read(CasesFile))
	}

	// A rule of the draft before it
	d.change(shop, `{ "id": "ofen",`, `{ "id": "vorher", "folder": "lesen", "when": { "subject": "Vierter" } }, { "id": "ofen", "off": true,`)
	d.change(CasesFile, `"Vierter", "expect": "geld"`, `"Vierter", "expect": "lesen"`)
	if d.keep(shop, "ofen"); d.order() != "shop ton vorher ofen glasur markt" || !strings.Contains(d.read(CasesFile), `"Vierter", "expect": "lesen"`) {
		t.Errorf("with one before it: %s\n%s", d.order(), d.read(CasesFile))
	}

	// Moved to another file, and its old one is gone
	os.Remove(filepath.Join(d.dir, filepath.FromSlash(shop)))
	const other = "common/45-neu.json"
	os.WriteFile(filepath.Join(d.dir, filepath.FromSlash(other)), []byte(`{ "rules": [
		{ "id": "neu", "folder": "dev", "when": { "from": "neu.example" } }, { "id": "ofen", "folder": "dev", "when": { "from": "ofen.example" } }] }`), 0o644)
	os.WriteFile(filepath.Join(d.dir, CasesFile), []byte("[]\n"), 0o644)
	if x := d.keep(shop, "ofen"); d.order() != "ofen" || strings.Contains(d.read(other), "ofen") || !strings.Contains(d.read(other), "neu.example") || strings.Contains(d.read(shop), "lists") ||
		len(x.Meanwhile) != 0 || d.read(CasesFile) != "[\n  { \"from\": \"d@ofen.example\", \"subject\": \"Vierter\", \"expect\": \"geld\" }\n]\n" {
		t.Errorf("moved: %s\n%s\n%s\n%s", d.order(), d.read(shop), d.read(other), d.read(CasesFile))
	}
}

// A list that others name stays as the draft has it; the rule that is kept gets the one of today beside it.
func TestDraftKeepList(t *testing.T) {
	t.Parallel()
	_, d := keepHome(t)
	rules := d.read(shop)
	d.change(shop, `["glasur.example"]`, `["glasur.example", "neu.example"]`)
	x := d.keep(shop, "ton")
	if s := d.read(shop); !strings.Contains(s, `"@ton"`) || !strings.Contains(s, `"@glasur-2"`) || !strings.Contains(s, `"glasur.example", "neu.example"`) || !strings.Contains(s, `"subject": "@glasur"`) {
		t.Errorf("both lists:\n%s", s)
	}
	before, _ := d.rules().Every()
	after, _ := x.Source.Every()
	if neu, other, gone := Changed(before, after); neu != nil || gone != nil || ids(other) != "glasur" {
		t.Errorf("changed: %s", ids(other))
	}
	// Nobody else needs the changed one any more
	if d.keep(shop, "glasur"); !strings.Contains(d.read(shop), `"subject": "@glasur-2"`) && !strings.Contains(d.read(shop), `"subject": "@glasur"`) || strings.Contains(d.read(shop), "neu.example") {
		t.Errorf("one list:\n%s", d.read(shop))
	}

	d.change(shop, d.read(shop), rules)
	d.change(shop, `"markt.example"`, `"messe.example"`)
	if x := d.keep(shop, "markt"); len(x.Changes) != 0 {
		t.Errorf("only its own: %s", listed(x.Changes))
	}
}

// The folder comes back with the rule, in its group and with its cases.
func TestDraftKeepFolder(t *testing.T) {
	t.Parallel()
	h, _ := keepHome(t)
	h.edit(FoldersFile, "\n  ]\n}", `
  ], "groups": [
    { "key": "alles", "name": "Alles", "text": "Alles andere", "folders": ["dev", "lesen", "spamWerbung"] },
    { "key": "geld", "name": "Geld", "text": "Rechnungen", "folders": ["geld"] }
  ]
}`)
	if x, err := h.rules().TakeOver(""); err != nil || x.Problems != nil {
		t.Fatal(x.Problems, err)
	}
	d := h.draft()
	if _, err := d.try().EditFolder(d.dir, FolderEdit{Do: DeleteFolder, Key: "geld"}); err != nil {
		t.Fatal(err)
	}
	if d.order() != "shop glasur markt" {
		t.Fatal(d.order())
	}
	if x := d.keep(shop, "ofen"); d.order() != "shop ofen glasur markt" || x.FolderName("geld") != "Geld" || d.read(FoldersFile) != string(formatted([]byte(h.read(FoldersFile)))) {
		t.Errorf("%s\n%s", d.order(), d.read(FoldersFile))
	}
	if x := d.keep(shop, "ton"); len(x.Changes) != 0 {
		t.Errorf("all back: %s", listed(x.Changes))
	}

	// With another target its rules had only moved
	if _, err := d.try().EditFolder(d.dir, FolderEdit{Do: DeleteFolder, Key: "geld", To: "lesen"}); err != nil {
		t.Fatal(err)
	}
	if d.keep(shop, "ofen"); !strings.Contains(d.read(CasesFile), `"Vierter", "expect": "geld"`) || !strings.Contains(d.read(CasesFile), `"Erster", "expect": "lesen"`) {
		t.Errorf("cases:\n%s", d.read(CasesFile))
	}
}

// An own rule, and the only one of its file: beside it stands what the draft added.
func TestDraftKeepOwn(t *testing.T) {
	t.Parallel()
	h := newHome(t)
	for _, x := range []string{"c@hof.example", "b@hof.example", "a@hof.example"} { // the newest first
		if _, err := h.rules().SaveOwn("", own("geld", x)); err != nil {
			t.Fatal(err)
		}
	}
	d := h.draft()
	before := d.read(OwnFileName)
	for _, id := range []string{"eigene:a-hof-example", "eigene:b-hof-example"} {
		if _, err := d.try().EditRule(d.dir, RuleEdit{Do: DeleteRule, At: OwnFileName, ID: id}); err != nil {
			t.Fatal(err)
		}
	}
	d.keep(OwnFileName, "eigene:b-hof-example")
	if x := d.keep(OwnFileName, "eigene:a-hof-example"); len(x.Changes) != 0 || d.read(OwnFileName) != before {
		t.Errorf("%s\n%s", listed(x.Changes), d.read(OwnFileName))
	}
}
