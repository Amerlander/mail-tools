package rules

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

const other = "common/50-other.json"

const sharedText = `{ "$schema": "lists.schema.json", "about": "For several files.", "lists": {
	"clay": { "note": "Who sells it", "patterns": ["ton.example", "@glaze"] },
	"glaze": { "patterns": ["glasur.example"] },
	"spare": { "patterns": ["spare.example"] } } }`

// withShared: a small set in which two files use the same lists.
func withShared() fstest.MapFS {
	set := builtIn()
	delete(set, OwnFileName)
	put := func(name, text string) { set[name] = &fstest.MapFile{Data: Format(mustParse(text))} }
	put(ListsFile, sharedText)
	put(shop, `{ "$schema": "../rules.schema.json",
	  "lists": { "kiln": { "patterns": ["ofen.example"] } },
	  "rules": [
		{ "id": "shop", "folder": "lesen", "when": { "from": "shop.example" } },
		{ "id": "ton", "folder": "geld", "when": { "from": "@clay" } },
		{ "id": "ofen", "folder": "geld", "when": { "from": "@kiln" } }] }`)
	put(other, `{ "$schema": "../rules.schema.json", "rules": [
		{ "id": "glasur", "folder": "dev", "when": { "subject": "@glaze" } },
		{ "id": "betreff", "folder": "dev", "when": { "subject": "@clay" } }] }`)
	return set
}

func sharedHome(t *testing.T) home {
	h := home{t, t.TempDir(), withShared()}
	h.create(true)
	return h
}

// Where a name is looked up: in the file, then among the shared lists. These see only each other, and the kinds of mail none of them.
func TestSharedListsLookup(t *testing.T) {
	goes := func(set fs.FS, from string) string {
		t.Helper()
		if r := Classify(must(Source{FS: set}.Load("")), &Message{From: from}, "INBOX"); r != nil {
			return r.ID
		}
		return "-"
	}
	set := withShared()
	if a, b, c := goes(set, "a@ton.example"), goes(set, "a@glasur.example"), goes(set, "a@spare.example"); a != "ton" || b != "ton" || c != "-" {
		t.Error(a, b, c)
	}

	// The list of the file wins for its rules, but not for a shared list, which means the same everywhere
	text := string(set[shop].Data)
	set[shop].Data = []byte(strings.Replace(text, `"lists": { `, `"lists": { "glaze": { "patterns": ["mine.example"] }, `, 1))
	if x, y := goes(set, "a@glasur.example"), goes(set, "a@mine.example"); x != "ton" || y != "-" {
		t.Error(x, y)
	}
	set[shop].Data = []byte(strings.Replace(text, `"lists": { `, `"lists": { "clay": { "patterns": ["mine.example", "@glaze"] }, `, 1))
	if x, y, z := goes(set, "a@ton.example"), goes(set, "a@mine.example"), goes(set, "a@glasur.example"); x != "-" || y != "ton" || z != "ton" {
		t.Error(x, y, z)
	}

	for name, c := range map[string]struct{ file, old, new, want string }{
		"a list of a rule file": {ListsFile, `"@glaze"`, `"@kiln"`, `lists.json, Liste "clay", patterns[1]: unbekannte Liste "@kiln": Eine gemeinsame Liste kann nur andere gemeinsame einbinden`},
		"a circle":              {ListsFile, `"glasur.example"`, `"@clay"`, `lists.json, Liste "`},
		"no lists":              {ListsFile, `"lists"`, `"list"`, `lists.json: erwartet ein Objekt { "lists": {...} }`},
		"no JSON":               {ListsFile, `"lists"`, `lists`, `lists.json: kein gueltiges JSON`},
		"something else":        {ListsFile, `"about"`, `"rules"`, `lists.json`},
		"unknown":               {other, `"@glaze"`, `"@glace"`, `unbekannte Liste "@glace"`},
		"kinds of mail":         {KindsFile, `"Rechnung" }`, `"@clay" }`, `unbekannte Liste "@clay"`},
	} {
		set := withShared()
		s := strings.Replace(string(set[c.file].Data), c.old, c.new, 1)
		if s == string(set[c.file].Data) {
			t.Fatalf("%s: nothing replaced", name)
		}
		set[c.file].Data = []byte(s)
		src := Source{FS: set}
		_, err := src.Load("")
		if err == nil {
			_, err = src.Kinds()
		}
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", name, err)
		}
		if r := Inspect(set, nil, nil); r.Problems == nil {
			t.Errorf("%s: the check says nothing", name)
		}
	}
}

// A list of a rule file with the name of a shared one is named by the check, which passes all the same.
func TestShadows(t *testing.T) {
	set := withShared()
	if x := must(Shadows(set)); x != nil {
		t.Errorf("none: %v", x)
	}
	set[shop].Data = Format(mustParse(strings.Replace(string(set[shop].Data), `"lists": { `, `"lists": { "clay": { "note": "Another", "patterns": ["ton.example", "glasur.example"] }, "glaze": { "patterns": ["nur-hier.example"] }, `, 1)))
	want := []Shadow{{shop, "clay", true}, {shop, "glaze", false}}
	if x := must(Shadows(set)); !slices.Equal(x, want) {
		t.Errorf("%+v", x)
	}
	if r := Inspect(set, nil, nil); r.Problems != nil || r.Failed != nil || r.Style != nil {
		t.Errorf("the check: %+v", r)
	}
	if a, b := want[0].String(), want[1].String(); !strings.Contains(a, "überflüssig") || !strings.Contains(b, "gilt die eigene") {
		t.Error(a, b)
	}
	delete(set, ListsFile)
	set[other].Data = []byte(`{ "rules": [] }`)
	if x := must(Shadows(set)); x != nil {
		t.Errorf("without the file: %v", x)
	}
}

// The dialog shows the shared lists of a rule like those of its file and says how many rules in all files go by them. Changed there, they change for
// all of them, in one version.
func TestSharedListsInDialog(t *testing.T) {
	t.Parallel()
	h := sharedHome(t)
	h.write(OwnFileName, string(Format(mustParse(`{ "rules": [{ "id": "eigene:x", "folder": "lesen", "when": { "subject": "@spare" } }, { "id": "eigene:y", "folder": "lesen", "when": { "subject": "@glaze" } }] }`))))
	if x, err := h.rules().TakeOver(""); err != nil || x.Title == "" {
		t.Fatalf("%+v %v", x, err)
	}
	src := must(h.rules().Text(shop, "ton"))
	if !strings.Contains(src.Lists, `"clay"`) || !strings.Contains(src.Lists, `"glaze"`) || strings.Contains(src.Lists, "spare") || strings.Contains(src.Lists, "kiln") ||
		!slices.Equal(src.Shared, []SharedList{{"clay", 1}, {"glaze", 3}}) {
		t.Fatalf("%+v", src)
	}
	if x := must(h.rules().Text(OwnFileName, "eigene:x")); !strings.Contains(x.Lists, `"spare"`) || x.Shared != nil {
		t.Errorf("an own rule: %+v", x)
	}

	versions, text, lists := len(h.history().Versions), h.read(shop), h.read(ListsFile)
	e := RuleEdit{At: shop, ID: "ton", Do: SetText, Text: src.Text, Lists: strings.Replace(src.Lists, `"glasur.example"`, `"glasur.example", "neu.example"`, 1)}
	h.apply(e)
	if n := len(h.history().Versions); n != versions+1 || h.changes(0) != "list geändert glaze" || h.read(shop) != text ||
		h.read(ListsFile) != strings.Replace(lists, `"glasur.example"`, `"glasur.example", "neu.example"`, 1) {
		t.Errorf("%d versions, %s\n%s\n%s", n-versions, h.changes(0), h.read(shop), h.read(ListsFile))
	}
	if a, b := h.goes("a@neu.example"), h.goes("a@nobody.example", "neu.example"); a != "geld" || b != "lesen" {
		t.Error(a, b)
	}

	// The rule and a shared list at once are one version, too, and that takes both back
	e.Text, e.Lists = strings.Replace(src.Text, `"geld"`, `"lesen"`, 1), src.Lists
	h.apply(e)
	if n := len(h.history().Versions); n != versions+2 || h.changes(0) != "rule geändert ton, list geändert glaze" || h.goes("a@ton.example") != "lesen" || h.goes("a@neu.example") != "-" {
		t.Errorf("%d versions, %s", n-versions, h.changes(0))
	}
	if err := h.rules().BringBack(h.history().Versions[2].ID); err != nil {
		t.Fatal(err)
	}
	if h.read(shop) != text || h.read(ListsFile) != lists {
		t.Error("not taken back")
	}

	refused := func(text, lists, want string) {
		t.Helper()
		if _, err := h.rules().ApplyEdit(RuleEdit{At: shop, ID: "ton", Do: SetText, Text: text, Lists: lists}, ""); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v", want, err)
		}
	}
	refused(src.Text, strings.Replace(src.Lists, `"glaze": {`, `"spare": { "patterns": ["x"] }, "glaze": {`, 1), "gibt es schon gemeinsam für alle Regeln")
	refused(src.Text, strings.Replace(src.Lists, `"glaze": {`, `"kiln": { "patterns": ["x"] }, "glaze": {`, 1), "hat diese Datei schon")
	refused(src.Text, `{ "glaze": { "patterns": ["x"] } }`, "Die Liste „clay“ fehlt")
	refused(src.Text, strings.Replace(src.Lists, `"glasur.example"`, `"@kiln"`, 1), "gemeinsame")
	refused(src.Text, strings.Replace(src.Lists, `"glasur.example"`, `"/(/"`, 1), "")

	// A list of its own instead: the shared one stays as it is, for the others
	h.apply(RuleEdit{At: shop, ID: "ton", Do: SetText, Text: strings.Replace(src.Text, "@clay", "@mine", 1), Lists: `{ "mine": { "patterns": ["mine.example"] } }`})
	if h.read(ListsFile) != lists || h.goes("a@mine.example") != "geld" || h.goes("a@ton.example") != "-" {
		t.Errorf("its own list:\n%s\n%s", h.read(ListsFile), h.read(shop))
	}
}

// A shared list goes with no rule, also if nobody names it any more. Those of the file do.
func TestSharedListsStay(t *testing.T) {
	t.Parallel()
	h := sharedHome(t)
	lists := h.read(ListsFile)
	for _, x := range [][2]string{{shop, "ton"}, {shop, "ofen"}, {other, "glasur"}, {other, "betreff"}} {
		h.apply(RuleEdit{At: x[0], ID: x[1], Do: DeleteRule})
	}
	if h.read(ListsFile) != lists || strings.Contains(h.read(shop), "lists") {
		t.Errorf("%s\n%s", h.read(ListsFile), h.read(shop))
	}
}

// A draft and a change of the interface to different shared lists come together; to the same one the user decides.
func TestDraftSharedLists(t *testing.T) {
	t.Parallel()
	h := sharedHome(t)
	d := h.draft()
	d.change(ListsFile, `"glasur.example"`, `"entwurf.example"`)
	src := must(h.rules().Text(shop, "ton"))
	h.apply(RuleEdit{At: shop, ID: "ton", Do: SetText, Text: src.Text, Lists: strings.Replace(src.Lists, `"ton.example"`, `"ton.example", "lehm.example"`, 1)})
	x := d.try()
	if x.Problems != nil || len(x.Conflicts) != 0 || listed(x.Changes) != "Liste glaze geändert" {
		t.Fatalf("%v %+v %s", x.Problems, x.Conflicts, listed(x.Changes))
	}
	if _, err := d.take(); err != nil {
		t.Fatal(err)
	}
	if a, b, c := h.goes("a@entwurf.example"), h.goes("a@lehm.example"), h.goes("a@glasur.example"); a != "geld" || b != "geld" || c != "-" {
		t.Error(a, b, c)
	}

	d = h.draft()
	d.change(ListsFile, `"entwurf.example"`, `"zwei.example"`)
	h.edit(ListsFile, `"entwurf.example"`, `"drei.example"`)
	if x, err := h.rules().TakeOver(""); err != nil || x.Title == "" {
		t.Fatalf("%+v %v", x, err)
	}
	if x := d.try(); len(x.Conflicts) != 1 {
		t.Errorf("conflicts: %+v", x.Conflicts)
	}
}

// Keeping a rule of today in a draft: a shared list it names stays shared if it says the same. If the draft has changed it, the rule gets that of today
// under a name that hides nothing; if it is gone, it comes back.
func TestDraftKeepShared(t *testing.T) {
	t.Parallel()
	h := sharedHome(t)
	d := h.draft()
	files := []string{shop, other, ListsFile}
	state := func() (out string) {
		for _, n := range files {
			out += d.read(n)
		}
		return out
	}
	before := state()
	d.drop("ton")
	if x := d.keep(shop, "ton"); len(x.Changes) != 0 || state() != before {
		t.Errorf("unchanged: %s\n%s", listed(x.Changes), state())
	}

	d.change(ListsFile, `"glasur.example"`, `"glasur.example", "neu.example"`)
	d.keep(shop, "ton")
	s := d.read(shop)
	if !strings.Contains(s, `"@clay-2"`) || !strings.Contains(s, `"@glaze-2"`) || strings.Contains(s, `"clay":`) || strings.Contains(s, `"glaze":`) || !strings.Contains(d.read(ListsFile), "neu.example") {
		t.Errorf("changed:\n%s\n%s", s, d.read(ListsFile))
	}
	if x := must(Shadows(d.try().files)); x != nil {
		t.Errorf("it hides %v", x)
	}
	was, _ := h.rules().Every()
	now, _ := d.try().Source.Every()
	if neu, changed, gone := Changed(was, now); neu != nil || gone != nil || ids(changed) != "glasur betreff" {
		t.Errorf("changed: %s", ids(changed))
	}

	// gone from lists.json, and then the whole file
	for _, all := range []bool{false, true} {
		d := h.draft()
		d.change(other, `"@glaze"`, `"glasur.example"`)
		d.change(other, `"@clay"`, `"ton.example"`)
		d.change(shop, `"@clay"`, `"ton.example"`)
		var err error
		if file := filepath.Join(d.dir, ListsFile); all {
			err = os.Remove(file)
		} else {
			err = os.WriteFile(file, []byte(`{ "lists": { "spare": { "patterns": ["spare.example"] } } }`), 0o644)
		}
		if err != nil {
			t.Fatal(err)
		}
		d.keep(shop, "ton")
		if s := d.read(ListsFile); d.read(shop) != h.read(shop) || !strings.Contains(s, `"clay"`) || !strings.Contains(s, `"glaze"`) || strings.Contains(s, "spare") == all {
			t.Errorf("gone, all %v:\n%s\n%s", all, d.read(shop), s)
		}
	}
}

// Newer supplied rules whose lists have moved from the rule files into lists.json, for somebody who has changed one of these lists, has a rule of
// their own with another and one of the same name that means something else.
func TestNewerListsMoved(t *testing.T) {
	t.Parallel()
	const second = "common/60-second.json"
	was, is := oldSet(), oldSet()
	set := func(m memFS, name, text string) { m[name] = Format(mustParse(text)) }
	const rulesOf = `"rules": [{ "id": "%", "folder": "lesen", "when": { "from": "%.example", "subject": ["@both", "@%"] } }] }`
	text := func(id, lists string) string {
		return `{ "$schema": "../rules.schema.json", ` + lists + strings.ReplaceAll(rulesOf, "%", id)
	}
	const both, one, two = `"both": { "patterns": ["eins", "zwei"] }`, `"one": { "patterns": ["a", "b"] }`, `"two": { "patterns": ["c"] }`
	set(was, shop, text("one", `"lists": { `+both+`, `+one+` }, `))
	set(was, second, text("two", `"lists": { `+both+`, `+two+` }, `))
	set(is, shop, text("one", ""))
	set(is, second, text("two", `"lists": { `+two+` }, `))
	set(is, ListsFile, `{ "$schema": "lists.schema.json", "about": "Shared.", "lists": { "both": { "patterns": ["eins", "zwei", "drei"] }, `+one+` } }`)
	subject := func(h home, from, subject string) string { return h.goes("x@"+from+".example", subject) }

	// Nothing of one's own: the new files as they are
	h := setHome(t, was.tree())
	h.set = is.tree()
	if n := must(h.rules().News()); n.New != 0 || n.Better != 2 {
		t.Errorf("news: %+v", n)
	}
	d := h.newer()
	if x := d.try(); x.Problems != nil {
		t.Fatal(x.Problems)
	}
	if _, err := d.take(); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{shop, second, ListsFile} {
		if h.read(n) != string(is[n]) {
			t.Errorf("%s:\n%s", n, h.read(n))
		}
	}
	if n := must(h.rules().News()); n.Any() {
		t.Errorf("news afterwards: %+v", n)
	}

	// The user has added a pattern to "one", and a rule with "both" beside the supplied ones
	h = setHome(t, was.tree())
	h.edit(shop, `"b"`, `"b", "mein"`)
	h.edit(second, `"rules": [`, `"rules": [{ "id": "meine", "folder": "geld", "when": { "subject": "@both" } }, `)
	if x, err := h.rules().TakeOver(""); err != nil || x.Title == "" {
		t.Fatalf("%+v %v", x, err)
	}
	h.set = is.tree()
	d = h.newer()
	if x := d.try(); x.Problems != nil {
		t.Fatal(x.Problems)
	}
	if _, err := d.take(); err != nil {
		t.Fatal(err)
	}
	if subject(h, "one", "mein") != "lesen" || subject(h, "one", "drei") != "lesen" || subject(h, "two", "drei") != "geld" || subject(h, "x", "eins") != "geld" {
		t.Errorf("%s %s %s %s\n%s\n%s\n%s", subject(h, "one", "mein"), subject(h, "one", "drei"), subject(h, "two", "drei"), subject(h, "x", "eins"), h.read(shop), h.read(second), h.read(ListsFile))
	}

	// A list of the user's in a file of theirs has the name of one that is shared by now: it goes on meaning what it meant
	const mine = "common/90-mine.json"
	h = setHome(t, was.tree())
	h.write(mine, string(Format(mustParse(`{ "$schema": "../rules.schema.json", "lists": { "both": { "patterns": ["ganz anders"] } }, "rules": [{ "id": "meine", "folder": "geld", "when": { "subject": "@both" } }] }`))))
	if x, err := h.rules().TakeOver(""); err != nil || x.Title == "" {
		t.Fatalf("%+v %v", x, err)
	}
	theirs := h.read(mine)
	h.set = is.tree()
	if _, err := h.newer().take(); err != nil {
		t.Fatal(err)
	}
	if h.read(mine) != theirs || subject(h, "x", "ganz anders") != "geld" || subject(h, "x", "eins") != "-" || subject(h, "one", "drei") != "lesen" {
		t.Errorf("their own list:\n%s", h.read(mine))
	}
}

// A shared list that both have changed is kept as the user has it, and the newer one is offered, with the rules in all files that go by it.
func TestNewerSharedOffer(t *testing.T) {
	t.Parallel()
	h := sharedHome(t)
	h.edit(ListsFile, `"glasur.example"`, `"glasur.example", "mein.example"`)
	if x, err := h.rules().TakeOver(""); err != nil || x.Title == "" {
		t.Fatalf("%+v %v", x, err)
	}
	set := withShared()
	set[ListsFile].Data = []byte(strings.Replace(string(set[ListsFile].Data), `"glasur.example"`, `"glasur.example", "neu.example"`, 1))
	h.set = set
	d := h.newer()
	if got := d.offers(); got != "glaze „mein.example“/„neu.example“ ton glasur betreff" {
		t.Errorf("offers: %s", got)
	}
	d.choose("Liste|"+ListsFile+"|glaze", true)
	if s := d.read(ListsFile); !strings.Contains(s, "neu.example") || strings.Contains(s, "mein.example") {
		t.Errorf("taken:\n%s", s)
	}
	d.choose("Liste|"+ListsFile+"|glaze", false)
	if s := d.read(ListsFile); strings.Contains(s, "neu.example") || !strings.Contains(s, "mein.example") {
		t.Errorf("back:\n%s", s)
	}
}
