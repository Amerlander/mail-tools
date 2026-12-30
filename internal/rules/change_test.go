package rules

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"mail-tools/internal/versions"
)

// newSupplied: a data folder with the general rules.
func newSupplied(t *testing.T) home {
	h := home{t, t.TempDir(), repoRules}
	h.create(true)
	return h
}

func (h home) texts() map[string]string {
	h.Helper()
	files, err := readFolder(os.DirFS(h.file("")))
	if err != nil {
		h.Fatal(err)
	}
	out := map[string]string{}
	for n, b := range files {
		out[n] = string(b)
	}
	return out
}

func (h home) apply(e RuleEdit) Planned {
	h.Helper()
	p, err := h.rules().ApplyEdit(e, "")
	if err == nil && !p.Done {
		p, err = h.rules().ApplyEdit(e, p.Token)
	}
	if err != nil || !p.Done {
		h.Fatalf("%s %s: done %v, %v", e.Do, e.ID, p.Done, err)
	}
	return p
}

func (h home) changes(i int) string {
	h.Helper()
	c, err := h.rules().ChangesOf(h.history().Versions[i].ID)
	if err != nil {
		h.Fatal(err)
	}
	var out []string
	for _, x := range c.Changes {
		if x.Thing != ThingCase {
			out = append(out, x.Thing+" "+x.What+" "+x.Name)
		}
	}
	return strings.Join(out, ", ")
}

// probe is a file of the tests' own among the supplied rules, before all others: what the real ones say may change at any time.
const (
	probe     = "common/01-probe.json"
	probeText = `{
		"about": "Rules of the tests.",
		"lists": {
			"codes": { "note": "Needed to sign in", "patterns": ["/\\blogin code\\b/i", "secret link"] },
			"other": { "patterns": ["nothing"] }
		},
		"rules": [
			{ "id": "probe-plain", "folder": "dev", "when": { "from": "plain.example" } },
			{ "id": "probe-tools", "folder": "dev", "note": "Codes stay", "when": { "all": [{ "from": ["alpha.example", "/[@.]beta\\.example/i", "gamma.example"] }, { "not": { "subject": "@codes" } }] } },
			{ "id": "probe-bots", "folder": "dev", "when": { "all": [{ "from": "bots.example" }, { "not": { "subject": "@codes" } }] } },
			{ "id": "probe-gone", "folder": "lesen", "when": { "from": "gone.example" } }
		]
	}`
	probeCases = `
  { "from": "Plain <x@plain.example>", "subject": "Hello", "expect": "dev" },
  { "from": "Beta <x@beta.example>", "subject": "Hello", "expect": "dev" },
  { "from": "Beta <x@beta.example>", "subject": "Your login code", "expect": null },
  { "from": "Gone <x@gone.example>", "subject": "Hello", "expect": "lesen" },`
)

// newProbe: a data folder with the general rules and probe, all of them supplied.
func newProbe(t *testing.T) home {
	set := fstest.MapFS{}
	for n, b := range must(readFolder(repoRules)) {
		set[n] = &fstest.MapFile{Data: b}
	}
	set[GuideFile] = &fstest.MapFile{Data: must(fs.ReadFile(repoRules, GuideFile))}
	set[probe] = &fstest.MapFile{Data: Format(mustParse(probeText))}
	set[CasesFile].Data = []byte(strings.Replace(string(set[CasesFile].Data), "[", "["+probeCases, 1))
	h := home{t, t.TempDir(), set}
	h.create(true)
	return h
}

// Of the supplied rules one with a pattern and a list is changed as text, another switched off and a third deleted: only that changes, the
// rest of the files keeps its text, the history says so and takes all of it back.
func TestChangeSupplied(t *testing.T) {
	t.Parallel()
	h := newProbe(t)
	before := h.texts()
	origin := func(id string) string {
		t.Helper()
		s := h.rules()
		of := must(s.Origins())
		for _, r := range must(s.Every()) {
			if r.ID == id {
				return of(r)
			}
		}
		return "gone"
	}
	if origin("probe-tools") != Supplied {
		t.Error("supplied")
	}

	src := must(h.rules().Text(probe, "probe-tools"))
	if !strings.Contains(src.Text, `"/[@.]beta\\.example/i"`) || !strings.Contains(src.Text, `"@codes"`) || !strings.Contains(src.Lists, `"/\\blogin code\\b/i"`) ||
		strings.Contains(src.Lists, "other") || len(src.Shared) != 1 || src.Shared[0] != (SharedList{"codes", 1}) {
		t.Fatalf("%+v", src)
	}
	same := func(want string) {
		t.Helper()
		flat := strings.NewReplacer("\n", "", " ", "").Replace
		if now := h.read(probe); flat(now) != flat(want) {
			t.Errorf("the order or something else in the file: %s", now)
		}
	}
	const sender, code = "Bot <x@build.example>", "Your login code"
	text := strings.Replace(src.Text, `"gamma.example"`, `"gamma.example", "/@build\\.example/i"`, 1)
	want := strings.Replace(before[probe], `"gamma.example"`, `"gamma.example", "/@build\\.example/i"`, 1)
	h.apply(RuleEdit{At: probe, ID: "probe-tools", Do: SetText, Text: text})
	if h.goes(sender) != "dev" || h.goes(sender, code) != "-" || origin("probe-tools") != SuppliedChanged || h.changes(0) != "rule geändert probe-tools" {
		t.Errorf("changed: %s, %s, %s, %s", h.goes(sender), h.goes(sender, code), origin("probe-tools"), h.changes(0))
	}
	same(want)

	// its list, which another rule names, too
	h.apply(RuleEdit{At: probe, ID: "probe-tools", Do: SetText, Text: text, Lists: strings.Replace(src.Lists, `"secret link"`, `"secret link", "door key"`, 1)})
	if h.goes(sender, "Your door key") != "-" || h.goes("x@bots.example", "Your door key") != "-" || h.goes(sender) != "dev" || h.changes(0) != "list geändert codes" {
		t.Errorf("list: %s, %s, %s, %s", h.goes(sender, "Your door key"), h.goes("x@bots.example", "Your door key"), h.goes(sender), h.changes(0))
	}
	if origin("probe-bots") != SuppliedChanged { // through the list it says something else, too
		t.Errorf("the other rule with the list: %s", origin("probe-bots"))
	}
	same(strings.Replace(want, `"secret link"`, `"secret link", "door key"`, 1))

	// off: its mails go wherever later rules take them, and no case is touched
	p := h.apply(RuleEdit{At: probe, ID: "probe-plain", Do: SwitchOff})
	if p.Cases != nil || h.changes(0) != "rule ausgeschaltet probe-plain" || !strings.Contains(h.read(probe), `{ "id": "probe-plain", "off": true, "folder": "dev"`) {
		t.Errorf("off: %+v %s\n%s", p.Cases, h.changes(0), h.read(probe))
	}
	if x := h.goes("Plain <x@plain.example>"); x == "dev" {
		t.Error("the rule still sorts")
	}
	if origin("probe-plain") != Supplied {
		t.Error("only switched off")
	}

	// deleted: its cases are shown, and go with it
	e := RuleEdit{At: probe, ID: "probe-gone", Do: DeleteRule}
	p = must(h.rules().ApplyEdit(e, ""))
	if p.Done || len(p.Cases) != 1 || p.Token == "" || origin("probe-gone") != Supplied {
		t.Fatalf("cases: %+v", p)
	}
	n := strings.Count(h.read(CasesFile), `"from"`)
	if q := must(h.rules().ApplyEdit(e, p.Token)); !q.Done || strings.Count(h.read(CasesFile), `"from"`) != n-len(p.Cases) || origin("probe-gone") != "gone" {
		t.Errorf("deleted: %+v", q)
	}
	for n, s := range h.texts() {
		if n != probe && n != CasesFile && s != before[n] {
			t.Errorf("%s changed", n)
		}
	}
	if out := h.git("status", "--porcelain"); out != "" {
		t.Errorf("git status: %s", out)
	}

	first := h.history().Versions[4].ID
	if err := h.rules().BringBack(first); err != nil {
		t.Fatal(err)
	}
	for n, s := range h.texts() {
		if s != before[n] {
			t.Errorf("%s is not back", n)
		}
	}
	if x := must(h.rules().ChangesOf(first)); !x.First || x.Rules < 50 || x.Folders < 5 {
		t.Errorf("the first version: %+v", x)
	}
}

// Every supplied rule can be opened as text and saved unchanged without a trace.
func TestTextRoundTrip(t *testing.T) {
	t.Parallel()
	h := newSupplied(t)
	s := h.rules()
	for _, r := range must(s.Every()) {
		x := must(s.Text(r.At, r.ID))
		p, err := s.DraftEdit(RuleEdit{At: r.At, ID: r.ID, Do: SetText, Text: x.Text, Lists: x.Lists})
		if err != nil {
			t.Fatalf("%s: %v", r.ID, err)
		}
		if a, b := s.FS.(memFS)[r.At], p.Rules.FS.(memFS)[r.At]; string(a) != string(b) {
			t.Errorf("%s: saved unchanged, the file differs", r.ID)
		}
	}
}

func TestTextMistakes(t *testing.T) {
	t.Parallel()
	h := newHome(t)
	h.write("common/50-listen.json", `{ "lists": { "a": { "patterns": ["eins", "@b"] }, "b": { "patterns": ["zwei"] }, "c": { "patterns": ["drei"] } },
		"rules": [ { "id": "x", "folder": "geld", "when": { "subject": "@a" } }, { "id": "y", "folder": "geld", "when": { "subject": ["@b", "@c"] } } ] }`)
	if x := must(h.rules().TakeOver("")); x.Title == "" {
		t.Fatalf("%+v", x)
	}
	at := "common/50-listen.json"
	x := must(h.rules().Text(at, "x"))
	if len(x.Shared) != 1 || x.Shared[0] != (SharedList{"b", 1}) || strings.Contains(x.Lists, "drei") || !strings.Contains(x.Lists, "eins") {
		t.Fatalf("lists: %+v", x)
	}
	rule := func(when string) string { return `{ "id": "x", "folder": "geld", "when": ` + when + ` }` }
	for name, c := range map[string]struct{ text, lists, field, want string }{
		"no JSON":        {"{\n  \"id\": \"x\"\n  \"folder\": \"geld\" }", "", "text", "Zeile 3"},
		"another id":     {`{ "id": "z", "folder": "geld", "when": { "from": "a" } }`, "", "text", "bleibt „x“"},
		"no such folder": {`{ "id": "x", "folder": "nix", "when": { "from": "a" } }`, "", "text", "Es gibt: dev, lesen"},
		"inbox":          {`{ "id": "x", "folder": "posteingang", "when": { "from": "a" } }`, "", "text", "nur auf Zeit"},
		"regex":          {rule(`{ "from": "/(/i" }`), "", "text", "when.from: kaputte Regex"},
		"key":            {rule(`{ "form": "a" }`), "", "text", "unbekannter Matcher"},
		"list":           {rule(`{ "subject": "@a" }`), `{ "a": { "patterns": ["/(/"] }, "b": { "patterns": ["zwei"] } }`, "lists", `Liste "a", patterns[0]`},
		"others need it": {rule(`{ "subject": "@a" }`), `{ "a": { "patterns": ["eins"] } }`, "lists", "„b“ fehlt"},
		"taken":          {rule(`{ "subject": "@a" }`), `{ "a": { "patterns": ["eins"] }, "b": { "patterns": ["zwei"] }, "c": { "patterns": ["neu"] } }`, "lists", "für andere Regeln"},
	} {
		_, err := h.rules().ApplyEdit(RuleEdit{At: at, ID: "x", Do: SetText, Text: c.text, Lists: c.lists}, "")
		var in *InputError
		if !errors.As(err, &in) || in.Field != c.field || !strings.Contains(in.Msg, c.want) {
			t.Errorf("%s: %+v", name, err)
		}
	}
	// a list of its own goes with the rule, a shared one stays; a new one comes
	h.apply(RuleEdit{At: at, ID: "x", Do: SetText, Text: rule(`{ "subject": ["@a", "@neu"] }`), Lists: `{ "a": { "patterns": ["eins"] }, "b": { "patterns": ["zwei", "2"] }, "neu": { "patterns": ["n"] } }`})
	if s := h.read(at); !strings.Contains(s, `"neu"`) || !strings.Contains(s, `"2"`) {
		t.Errorf("%s", s)
	}
	if got := h.changes(0); got != "rule geändert x, list geändert a, list geändert b, list neu neu" {
		t.Errorf("history: %s", got)
	}
	h.apply(RuleEdit{At: at, ID: "x", Do: DeleteRule})
	if s := h.read(at); strings.Contains(s, `"neu"`) || strings.Contains(s, "eins") || !strings.Contains(s, "zwei") || !strings.Contains(s, "drei") {
		t.Errorf("lists after deleting: %s", s)
	}
}

// What the dialog can say of a supplied rule is changed there, its case with it; the rest of the rule stays.
func TestChangeSimple(t *testing.T) {
	t.Parallel()
	h := newHome(t)
	h.write(CasesFile, "[\n  { \"from\": \"Laden <a@shop.example>\", \"subject\": \"Danke\", \"expect\": \"lesen\" },\n\n  { \"from\": \"x@y.example\",   \"subject\": \"Hallo\", \"expect\": null }\n]\n")
	h.edit(shop, `"folder": "lesen"`, `"folder": "lesen", "note": "Warum"`)
	must(h.rules().TakeOver(""))

	e := RuleEdit{At: shop, ID: "shop", Do: SetSimple, Rule: own("geld", "shop.example")}
	p := must(h.rules().ApplyEdit(e, ""))
	if p.Done || len(p.Cases) != 1 || p.Cases[0].Rule.Folder != "geld" || p.Gone {
		t.Fatalf("%+v", p)
	}
	if q := must(h.rules().ApplyEdit(RuleEdit{At: shop, ID: "shop", Do: SetSimple, Rule: own("dev", "shop.example")}, p.Token)); q.Done {
		t.Error("the answer to another question counted")
	}
	h.apply(e)
	if got := h.read(CasesFile); got != "[\n  { \"from\": \"Laden <a@shop.example>\", \"subject\": \"Danke\", \"expect\": \"geld\" },\n\n  { \"from\": \"x@y.example\",   \"subject\": \"Hallo\", \"expect\": null }\n]\n" {
		t.Errorf("cases by hand keep their form: %s", got)
	}
	if s := h.read(shop); !strings.Contains(s, `"note": "Warum"`) || !strings.Contains(s, `"folder": "geld"`) || !strings.HasPrefix(h.titles(), "Regel geändert: Absender „shop.example“ | ") {
		t.Errorf("%s %s", s, h.titles())
	}
	if _, err := h.rules().ApplyEdit(RuleEdit{At: shop, ID: "shop", Do: SetSimple, Rule: own(InboxKey, "shop.example")}, ""); err == nil {
		t.Error("the inbox is for own rules only")
	}
	for _, e := range []RuleEdit{{At: shop, ID: "nix", Do: SwitchOff}, {At: "../x.json", ID: "a", Do: SwitchOff}, {At: CasesFile, ID: "a", Do: SwitchOff}, {At: "common/nix.json", ID: "a", Do: SwitchOff}} {
		if _, err := h.rules().ApplyEdit(e, ""); !errors.Is(err, ErrNoRule) {
			t.Errorf("%+v: %v", e, err)
		}
	}

	// a file that was edited by hand gets the change, too, but not where this very rule was edited
	h.edit(shop, "Warum", "Darum")
	h.apply(RuleEdit{At: shop, ID: "shop", Do: SwitchOff})
	if s := h.read(shop); !strings.Contains(s, "Darum") || strings.Contains(s, `"off"`) || h.goes("a@shop.example") != "-" {
		t.Errorf("%s", s)
	}
}

// Own rules are switched and deleted the same way, also without versions.
func TestSwitchOwn(t *testing.T) {
	t.Parallel()
	h := newHome(t)
	for name, s := range map[string]Source{"versions": h.rules(), "without": ownSource(t)} {
		now := func() Source {
			if name == "versions" {
				return h.rules()
			}
			return s
		}
		r := must(s.SaveOwn("", own("geld", "bank.example")))
		p, err := now().ApplyEdit(RuleEdit{At: r.At, ID: r.ID, Do: SwitchOff}, "")
		if err != nil || !p.Done || p.Title != "Regel ausgeschaltet: bank.example" {
			t.Fatalf("%s: %+v %v", name, p, err)
		}
		if len(must(now().LoadOwn(""))) != 0 || len(must(now().AllOwn())) != 1 {
			t.Errorf("%s: still on", name)
		}
		twin := must(now().SaveOwn("", own("dev", "bank.example"))) // the other one is off
		if _, err := now().ApplyEdit(RuleEdit{At: r.At, ID: r.ID, Do: SwitchOn}, ""); err == nil {
			t.Errorf("%s: two rules for the same", name)
		}
		if err := now().DeleteOwn(twin.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := now().SaveOwn(r.ID, own("dev", "bank.example")); err != nil || !must(now().AllOwn())[0].Disabled {
			t.Errorf("%s: changed while off: %v", name, err)
		}
		if p, err := now().ApplyEdit(RuleEdit{At: r.At, ID: r.ID, Do: SwitchOn}, ""); err != nil || !p.Done || len(must(now().LoadOwn(""))) != 1 {
			t.Errorf("%s: on again: %v", name, err)
		}
		if p, err := now().ApplyEdit(RuleEdit{At: r.At, ID: r.ID, Do: DeleteRule}, ""); err != nil || !p.Done || len(must(now().AllOwn())) != 0 {
			t.Errorf("%s: deleted: %v", name, err)
		}
	}
	if _, err := ownSource(t).ApplyEdit(RuleEdit{At: "common/10-test.json", ID: "gh", Do: SwitchOff}, ""); err == nil {
		t.Error("files without versions")
	}
}

// A case of a rule that is off waits for it; it is a mistake only if it fails with all rules on as well.
func TestCasesOfRulesOff(t *testing.T) {
	t.Parallel()
	h := newHome(t)
	h.apply(RuleEdit{At: shop, ID: "shop", Do: SwitchOff})
	if x := must(h.rules().PlanEdit(RuleEdit{At: shop, ID: "shop", Do: SwitchOn})); x.Cases != nil {
		t.Errorf("on again: %+v", x.Cases)
	}
	if x := must(h.rules().PlanEdit(RuleEdit{At: shop, ID: "shop", Do: DeleteRule})); len(x.Cases) != 1 || !x.Gone {
		t.Errorf("deleted while off: %+v", x)
	}
}

func TestFolderEdits(t *testing.T) {
	t.Parallel()
	h := newSupplied(t)
	do := func(e FolderEdit) PlannedFolder {
		t.Helper()
		p, err := h.rules().ApplyFolder(e, "")
		if err == nil && !p.Done {
			p, err = h.rules().ApplyFolder(e, p.Token)
		}
		if err != nil || !p.Done {
			t.Fatalf("%+v: %v", e, err)
		}
		return p
	}
	names := func() string {
		t.Helper()
		var out []string
		l, _, err := h.rules().ListFolders()
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range l {
			out = append(out, fmt.Sprintf("%s[%s %d]", x.Name(), x.Color, x.Rules))
		}
		return strings.Join(out, ", ")
	}
	p := do(FolderEdit{Do: NewFolder, Name: "Verein / Rundbriefe", Icon: "buch", Color: "rot", Group: "newsletter"})
	q := do(FolderEdit{Do: NewFolder, Name: "verein/Beiträge", Icon: "euro", Color: "blau", Group: "geld"})
	if p.Key != "vereinRundbriefe" || q.Key != "vereinBeitraege" || !strings.Contains(names(), "Verein / Rundbriefe[rot 0], Verein / Beiträge[rot 0]") {
		t.Errorf("%s %s: %s", p.Key, q.Key, names())
	}
	if h.changes(0) != "folder neu Verein / Beiträge, group geändert Geld" {
		t.Errorf("history: %s", h.changes(0))
	}
	must(h.rules().SaveOwn("", own(p.Key, "verein.example")))

	// renamed: the subfolders and the colour come along, the keys stay
	bills, _ := must(h.rules().Folders()).Get("rechnungen")
	inBills := must(h.rules().SaveOwn("", OwnRule{Folder: "lesen", In: strings.Join(bills.Path, "/")}))
	do(FolderEdit{Do: ChangeFolder, Key: "bestellungen", Name: "Einkäufe", Icon: "paket", Color: "gruen"})
	for _, r := range must(h.rules().AllOwn()) { // a rule for a folder follows it
		if r.ID == inBills.ID && r.In() != "Einkäufe/Rechnungen" {
			t.Errorf("applies in %q", r.In())
		}
	}
	if !strings.Contains(names(), "Einkäufe[gruen ") || !strings.Contains(names(), "Einkäufe / Rechnungen[gruen ") || h.goes("REWE <ebon@mailing.rewe.de>") == "" {
		t.Errorf("%s", names())
	}
	do(FolderEdit{Do: ChangeFolder, Key: "server", Name: "Meldungen", Icon: "server", Color: "blau", Group: "newsletter"})
	if !strings.Contains(names(), "Meldungen[blau ") || strings.Contains(h.read(FoldersFile), `"benachrichtigungen"`) {
		t.Errorf("all keys of the place: %s", names())
	}

	for _, e := range []FolderEdit{
		{Do: NewFolder, Name: "Lesen", Icon: "buch", Color: "rot", Group: "geld"},
		{Do: NewFolder, Name: "Neu", Icon: "buch", Color: "rot"},
		{Do: NewFolder, Name: " / ", Icon: "buch", Color: "rot", Group: "geld"},
		{Do: NewFolder, Name: "Neu", Group: "geld"},
		{Do: ChangeFolder, Key: "lesen", Name: "Meldungen", Icon: "buch", Color: "rot"},
		{Do: ChangeFolder, Key: UnconfirmedKey, Name: "Neue", Icon: "buch", Color: "rot"},
		{Do: ChangeFolder, Key: "lesen", Name: "Lesen / Alt", Icon: "buch", Color: "rot"},
		{Do: DeleteFolder, Key: "spamPhishing"},
		{Do: DeleteFolder, Key: "lesen", To: "lesen"},
		{Do: DeleteFolder, Key: "nix"},
	} {
		if _, err := h.rules().ApplyFolder(e, ""); !errors.As(err, new(*InputError)) {
			t.Errorf("%+v: %v", e, err)
		}
	}

	// deleted, its rules sort elsewhere, and so do their cases; or they go, too
	x := must(h.rules().ApplyFolder(FolderEdit{Do: DeleteFolder, Key: "vereinRundbriefe", To: "lesen"}, ""))
	if !x.Done || len(x.Affected) != 1 || h.goes("x@verein.example") != "lesen" {
		t.Errorf("redirected: %+v %s", x, h.goes("x@verein.example"))
	}
	x = must(h.rules().ApplyFolder(FolderEdit{Do: DeleteFolder, Key: "geld", To: "lesen"}, ""))
	if !x.Done || strings.Contains(h.read("common/45-geld.json"), `"folder": "geld"`) || strings.Contains(h.read(CasesFile), `"expect": "geld"`) {
		t.Errorf("redirected: %+v", x.Cases)
	}
	x = must(h.rules().ApplyFolder(FolderEdit{Do: DeleteFolder, Key: "rechnungen"}, ""))
	if x.Done || len(x.Cases) == 0 || !x.Gone {
		t.Fatalf("with its rules: %+v", x)
	}
	do(FolderEdit{Do: DeleteFolder, Key: "rechnungen"})
	if strings.Contains(names(), "Rechnungen") || !strings.HasPrefix(h.titles(), "Ordner gelöscht: Einkäufe / Rechnungen | ") {
		t.Errorf("%s | %s", names(), h.titles())
	}
	if out := h.git("status", "--porcelain"); out != "" {
		t.Errorf("git status: %s", out)
	}
}

// Whoever began with rules of their own gets no labels.
func TestOriginsOwnSet(t *testing.T) {
	t.Parallel()
	h := newHome(t)
	dir := h.file("")
	os.RemoveAll(filepath.Join(dir, ".git"))
	repo := must(versions.Init(dir))
	files := map[string][]byte{}
	for n, s := range h.texts() {
		files[n] = []byte(s)
	}
	must(repo.Commit("", files, "Meine Regeln", nil))
	s := h.rules()
	of := must(s.Origins())
	for _, r := range must(s.Every()) {
		if of(r) != "" {
			t.Errorf("%s: %s", r.ID, of(r))
		}
	}
}

func TestDiffLines(t *testing.T) {
	var got []string
	for _, l := range diffLines("a\nb\nc\nd\ne\nf\ng", "a\nB\nc\nd\ne\nf\ng\nh") {
		got = append(got, l.Op+l.Text)
	}
	if s := strings.Join(got, "|"); s != " a|-b|+B| c|…| g|+h" {
		t.Error(s)
	}
}
