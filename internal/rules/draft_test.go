package rules

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type draftDir struct {
	home
	dir     string
	from    *DraftFiles
	decided map[string]string
}

func (h home) draft() draftDir {
	h.Helper()
	d := draftDir{h, filepath.Join(h.TempDir(), "rules"), nil, map[string]string{}}
	from, err := h.rules().ForDraft()
	return d.begin(from, err)
}

// begin writes what a draft begins with, as internal/ruledraft does.
func (d draftDir) begin(from *DraftFiles, err error) draftDir {
	d.Helper()
	if err != nil {
		d.Fatal(err)
	}
	d.from = from
	for dir, files := range map[string]map[string][]byte{d.dir: from.Files, d.dir + "-supplied": from.Supplied} {
		for n, b := range files {
			file := filepath.Join(dir, filepath.FromSlash(n))
			os.MkdirAll(filepath.Dir(file), 0o755)
			if err := os.WriteFile(file, b, 0o644); err != nil {
				d.Fatal(err)
			}
		}
	}
	return d
}

func (d draftDir) supplied() string {
	if d.from.Supplied == nil {
		return ""
	}
	return d.dir + "-supplied"
}

func (d draftDir) change(name, old, new string) {
	d.Helper()
	file := filepath.Join(d.dir, filepath.FromSlash(name))
	b, _ := os.ReadFile(file)
	if !strings.Contains(string(b), old) {
		d.Fatalf("%s has no %q:\n%s", name, old, b)
	}
	os.WriteFile(file, []byte(strings.Replace(string(b), old, new, 1)), 0o644)
}

func (d draftDir) try() *Tried {
	d.Helper()
	t, err := d.rules().TryDraft(d.dir, d.from.Base, d.decided)
	if err != nil {
		d.Fatal(err)
	}
	return t
}

func nothing([]Written, string) (func(), error) { return func() {}, nil }

func (d draftDir) take() (string, error) {
	d.Helper()
	return d.rules().TakeOverDraft(d.dir, d.from.Base, d.supplied(), d.decided, d.from.Edited, d.try().Token, nothing)
}

func listed(changes []Change) string {
	var out []string
	for _, c := range changes {
		out = append(out, c.What+" "+c.Name+" "+c.How)
	}
	return strings.Join(out, ", ")
}

const kurseRule = `, { "id": "kurse", "folder": "kurse", "when": { "from": "kurse@hof.example" } }]`

// kurse adds a folder and a rule for it.
func (d draftDir) kurse() {
	d.Helper()
	d.change(FoldersFile, `"folders": [`, `"folders": [{ "key": "kurse", "path": ["Kurse"], "icon": "buch", "color": "blau" },`)
	d.change(shop, `"shop.example" } }]`, `"shop.example" } }`+kurseRule)
}

// A draft shows what it changes, takes over as one version, and until then nothing is any different.
func TestDraft(t *testing.T) {
	t.Parallel()
	h := newHome(t)
	d := h.draft()
	if x := d.try(); x.Changes != nil || x.Problems != nil || x.Source.Sum() != h.rules().Sum() {
		t.Errorf("a fresh draft: %+v", x)
	}
	if b, _ := os.ReadFile(filepath.Join(d.dir, GuideFile)); len(b) == 0 {
		t.Error("no instructions in it")
	}
	if _, err := os.Stat(filepath.Join(d.dir, ".git")); err == nil {
		t.Error("the versions are in it")
	}
	d.kurse()
	x := d.try()
	if got := listed(x.Changes); got != "Ordner Kurse neu, Regel kurse neu" || x.Problems != nil {
		t.Fatalf("changes: %s %v", got, x.Problems)
	}
	if h.goes("kurse@hof.example") != "-" || h.edits() != "" {
		t.Error("it applies already")
	}
	title, err := d.take()
	if err != nil || title != "Entwurf: Ordner „Kurse“ neu, Regel neu (Absender „kurse@hof.example“)" {
		t.Fatalf("%q %v", title, err)
	}
	if h.goes("kurse@hof.example") != "kurse" || h.edits() != "" || !strings.Contains(h.read(shop), "kurse") {
		t.Errorf("after taking over: %s, edited %q", h.goes("kurse@hof.example"), h.edits())
	}
	if x.Source.Sum() != h.rules().Sum() {
		t.Error("the plan of the draft does not fit the rules it became")
	}
	if out := h.git("status", "--porcelain"); out != "" {
		t.Errorf("git status: %s", out)
	}
}

// What the interface changed meanwhile stays, and the draft is tried with it.
func TestDraftMeanwhile(t *testing.T) {
	t.Parallel()
	h := newHome(t)
	d := h.draft()
	d.kurse()
	if _, err := h.rules().SaveOwn("", own("geld", "bank@geld.example")); err != nil {
		t.Fatal(err)
	}
	h.edit(shop, `"shop.example" } }]`, `"shop.example" } }, { "id": "zwei", "folder": "lesen", "when": { "from": "zwei.example" } }]`)
	if _, err := h.rules().TakeOver(""); err != nil {
		t.Fatal(err)
	}
	x := d.try()
	if got := listed(x.Changes); got != "Ordner Kurse neu, Regel kurse neu" {
		t.Errorf("changes: %s", got)
	}
	if got := listed(x.Meanwhile); !strings.Contains(got, "Regel zwei neu") || !strings.Contains(got, "eigene:bank-geld-example neu") {
		t.Errorf("meanwhile: %s", got)
	}
	if x.Conflicts != nil {
		t.Fatalf("conflicts: %+v", x.Conflicts)
	}
	if _, err := d.take(); err != nil {
		t.Fatal(err)
	}
	for from, want := range map[string]string{"kurse@hof.example": "kurse", "bank@geld.example": "geld", "a@zwei.example": "lesen", "a@shop.example": "lesen"} {
		if got := h.goes(from); got != want {
			t.Errorf("%s goes to %s, want %s", from, got, want)
		}
	}
}

// Both changed the same rule: the page has to say so, and nothing is taken over until somebody decided.
func TestDraftConflict(t *testing.T) {
	t.Parallel()
	for take, want := range map[string]string{TakeDraft: "geld", TakeNow: "dev"} {
		h := newHome(t)
		d := h.draft()
		d.change(shop, `"folder": "lesen"`, `"folder": "geld"`)
		d.change(CasesFile, `"expect": "lesen"`, `"expect": "geld"`)
		h.edit(shop, `"folder": "lesen"`, `"folder": "dev"`)
		h.edit(CasesFile, `"expect": "lesen"`, `"expect": "dev"`)
		if x, err := h.rules().TakeOver(""); err != nil || x.Title == "" {
			t.Fatalf("%+v %v", x, err)
		}
		x := d.try()
		if len(x.Conflicts) != 2 || x.Conflicts[0].What != "Regel" || x.Conflicts[0].Name != "shop" || !strings.Contains(x.Conflicts[0].Now, "dev") || x.Conflicts[1].What != "Testfall" {
			t.Fatalf("conflicts: %+v", x.Conflicts)
		}
		var in *InputError
		if _, err := d.take(); !errors.As(err, &in) {
			t.Fatalf("taken over undecided: %v", err)
		}
		for _, c := range x.Conflicts {
			d.decided[c.ID] = take
		}
		if _, err := d.take(); err != nil && !(take == TakeNow && listed(d.try().Changes) == "") {
			t.Fatal(err)
		}
		if got := h.goes("a@shop.example"); got != want {
			t.Errorf("%s: goes to %s, want %s", take, got, want)
		}
	}
}

// A draft of files edited by hand takes them over; other edits stay as they are.
func TestDraftOfEdits(t *testing.T) {
	t.Parallel()
	h := newHome(t)
	h.edit(shop, `"from": "shop.example"`, `"from": "laden.example"`)
	d := h.draft()
	if got := listed(d.try().Changes); got != "Regel shop geändert" || len(d.try().Failed) != 1 {
		t.Fatalf("changes: %s, failed %v", got, d.try().Failed)
	}
	h.write(KindsFile, strings.Replace(h.read(KindsFile), "eine Rechnung", "ein Beleg", 1))
	d.change(shop, `"laden.example"`, `"markt.example"`)
	if _, err := d.take(); err != nil {
		t.Fatal(err)
	}
	if h.goes("a@markt.example") != "lesen" || !strings.Contains(h.read(shop), "markt.example") {
		t.Error("not taken over")
	}
	if h.edits() != KindsFile+" geändert" {
		t.Errorf("edited: %s", h.edits())
	}
	if !strings.Contains(h.read(CasesFile), `"expect": null`) {
		t.Errorf("the case is not adapted:\n%s", h.read(CasesFile))
	}
}

// Either half fails: nothing has happened.
func TestDraftAllOrNothing(t *testing.T) {
	t.Parallel()
	h := newHome(t)
	d := h.draft()
	d.kurse()
	before := h.read(shop)
	no := errors.New("accounts.json is read-only")
	if _, err := h.rules().TakeOverDraft(d.dir, d.from.Base, "", nil, nil, d.try().Token, func([]Written, string) (func(), error) { return nil, no }); !errors.Is(err, no) {
		t.Fatalf("%v", err)
	}
	// a file in the way of the last one to be written: what was written before it goes back, and so does the other half
	undone := false
	folders := h.read(FoldersFile)
	_, err := h.rules().TakeOverDraft(d.dir, d.from.Base, "", nil, nil, d.try().Token, func(files []Written, _ string) (func(), error) {
		if len(files) != 2 || files[1].File != FoldersFile {
			t.Errorf("to be written: %+v", files)
		}
		os.Remove(h.file(FoldersFile))
		os.MkdirAll(h.file(FoldersFile), 0o755)
		return func() { undone = true }, nil
	})
	if err == nil || !undone {
		t.Errorf("%v, undone %v", err, undone)
	}
	os.Remove(h.file(FoldersFile))
	h.write(FoldersFile, folders)
	if h.read(shop) != before || h.goes("kurse@hof.example") != "-" || h.titles() != firstTitle {
		t.Error("something of it happened")
	}
	if _, err := h.rules().TakeOverDraft(d.dir, d.from.Base, "", nil, nil, "old", nothing); !errors.Is(err, ErrDraftChanged) {
		t.Errorf("with an old token: %v", err)
	}
	d.change(shop, `"rules": [`, `"rules": [,`)
	if x := d.try(); len(x.Problems) != 1 || !strings.Contains(x.Problems[0].Error(), "40-shop.json, Zeile") {
		t.Errorf("typo: %v", x.Problems)
	}
}

func TestMergeOrder(t *testing.T) {
	t.Parallel()
	list := func(ids string) memFS {
		var out []string
		for _, id := range strings.Fields(ids) {
			out = append(out, `{ "id": "`+id+`" }`)
		}
		return memFS{"common/a.json": []byte(`{ "rules": [` + strings.Join(out, ", ") + `] }`)}
	}
	for _, c := range [][4]string{
		{"a b c", "a x b c", "a b c y", "a x b c y"},
		{"a b c", "c a b", "a b n c", "c a b n"}, // the draft moved c; n comes after b, where that is now
		{"a b c", "a c", "z a b c", "z a c"},     // b deleted in the draft
		{"a b", "x a b", "y a b", "x y a b"},     // both in front
		{"a b c", "a b", "b a c", "b a"},         // one moves, the other deletes
	} {
		got, conflicts, err := merge(list(c[0]), list(c[1]), list(c[2]), nil)
		if err != nil || conflicts != nil {
			t.Fatalf("%v: %v %v", c, conflicts, err)
		}
		if x := string(got["common/a.json"]); x != string(formatted(list(c[3])["common/a.json"])) {
			t.Errorf("%v: %s", c, x)
		}
	}
	if _, conflicts, _ := merge(list("a b c"), list("c a b"), list("b a c"), nil); len(conflicts) != 1 || conflicts[0].What != "Reihenfolge" {
		t.Errorf("both moved: %+v", conflicts)
	}
}

// The first switch writes the choice of all groups: only the one somebody switched is a change.
func TestSwitchedGroups(t *testing.T) {
	t.Parallel()
	set := func(choice string) memFS {
		fs := memFS{FoldersFile: []byte(`{ "groups": [{ "key": "a", "name": "A" }, { "key": "b", "name": "Spam", "on": false }] }`)}
		if choice != "" {
			fs[ChoiceFileName] = []byte(`{ "groups": ` + choice + ` }`)
		}
		return fs
	}
	if c := changes(set(""), set(`{ "a": true, "b": true }`)); len(c) != 1 || c[0] != (Change{ChoiceFileName, "Gruppe", "Spam", "eingeschaltet"}) {
		t.Errorf("first switch: %+v", c)
	}
	if c := changes(set(`{ "a": true, "b": true }`), set(`{ "a": false, "b": true }`)); len(c) != 1 || c[0].Name != "A" || c[0].How != "ausgeschaltet" {
		t.Errorf("off: %+v", c)
	}
	if c := changes(set(""), set(`{ "a": true, "b": false }`)); c == nil { // the files differ, so it has to be a version
		t.Error("a new file that switches nothing is no change")
	}
}

// A rule switched off in the draft says so, and stays off when today's rules changed the one beside it.
func TestSwitchedRule(t *testing.T) {
	t.Parallel()
	const file = "common/10-a.json"
	set := func(a, b string) memFS {
		return memFS{file: []byte(`{ "rules": [{ "id": "a"` + a + `, "folder": "x" }, { "id": "b", "folder": "` + b + `" }] }`)}
	}
	base, draft, now := set("", "x"), set(`, "off": true`, "x"), set("", "y")
	if c := changes(base, draft); len(c) != 1 || c[0] != (Change{file, "Regel", "a", "ausgeschaltet"}) {
		t.Errorf("off: %+v", c)
	}
	if c := changes(draft, base); len(c) != 1 || c[0].How != "eingeschaltet" {
		t.Errorf("on: %+v", c)
	}
	if c := changes(base, set(`, "off": true, "note": "n"`, "x")); len(c) != 1 || c[0].How != "geändert" {
		t.Errorf("off and more: %+v", c)
	}
	got, conflicts, err := merge(base, draft, now, nil)
	if c := changes(now, got); err != nil || conflicts != nil || len(c) != 1 || c[0].How != "ausgeschaltet" {
		t.Errorf("merged: %+v %v %v", c, conflicts, err)
	}
}

// Two new folders, one from each side, both go into the same group.
func TestMergeGroupFolders(t *testing.T) {
	t.Parallel()
	set := func(folders string) memFS {
		return memFS{FoldersFile: []byte(`{ "groups": [{ "key": "g", "name": "G", "folders": [` + folders + `] }] }`)}
	}
	got, conflicts, err := merge(set(`"a", "b"`), set(`"a", "b", "x"`), set(`"b", "y"`), nil)
	if err != nil || conflicts != nil || !strings.Contains(string(got[FoldersFile]), `["b", "y", "x"]`) {
		t.Errorf("%s %v %v", got[FoldersFile], conflicts, err)
	}
}

// A change of a rule is said in words: as the draft has it, a deleted one as it applies, and a new one as soon as it can be read.
func TestDraftLabels(t *testing.T) {
	t.Parallel()
	h := newProbe(t)
	d := h.draft()
	said := func(changes []Change, label func(file, id string) string) string {
		var out []string
		for _, c := range changes {
			if c.What == "Regel" {
				out = append(out, c.Name+" "+c.How+": "+label(c.File, c.Name))
			}
		}
		return strings.Join(out, " | ")
	}
	d.change(probe, `"plain.example"`, `"changed.example"`)
	h.apply(RuleEdit{At: probe, ID: "probe-gone", Do: DeleteRule})
	h.apply(RuleEdit{At: probe, ID: "probe-plain", Do: SwitchOff}) // a conflict: each list says its own
	x := d.try()
	if got := said(x.Changes, x.Label); got != "probe-plain geändert: Absender „changed.example“" {
		t.Errorf("changes: %s", got)
	}
	if got := said(x.Meanwhile, x.LabelNow); got != "probe-plain ausgeschaltet: Absender „plain.example“ | probe-gone gelöscht: Absender „gone.example“" {
		t.Errorf("meanwhile: %s", got)
	}

	d.change(probe, `"rules": [`, `"rules": [{ "id": "good", "folder": "dev", "when": { "from": "good.example" } }, { "id": "bad", "folder": "nowhere", "when": { "from": "bad.example" } },`)
	x = d.try()
	if x.Problems == nil {
		t.Error("no problem")
	}
	if got := said(x.Changes, x.Label); !strings.Contains(got, "good neu: Absender „good.example“ | bad neu:  | ") || !strings.Contains(got, "probe-plain geändert: Absender „changed.example“") {
		t.Errorf("with a mistake: %s", got)
	}
}

// A conflict about a rule is said in words: each side has its own rule, a folder the same name on both, and a list only one side still has is read there.
func TestDraftConflictSides(t *testing.T) {
	t.Parallel()
	h := newProbe(t)
	d := h.draft()
	d.change(probe, `"plain.example"`, `"changed.example"`)
	d.change(probe, `"gone.example"`, `"/later[.]example/i"`)
	d.change(probe, `"nothing"`, `"something"`)
	d.change(probe, `{ "all": [{ "from": "bots.example" }, { "not": { "subject": "@codes" } }] }`, `{ "subject": "@other" }`)
	h.apply(RuleEdit{At: probe, ID: "probe-plain", Do: SwitchOff})
	h.apply(RuleEdit{At: probe, ID: "probe-gone", Do: DeleteRule})
	h.apply(RuleEdit{At: probe, ID: "probe-bots", Do: SwitchOff})
	x := d.try()
	say := func(r *Rule) string {
		if r == nil {
			return "-"
		}
		out := words(r.Sentence()) + " -> " + r.FolderName()
		if r.Disabled {
			out += " (off)"
		}
		return out
	}
	dev, lesen := x.FolderName("dev"), x.FolderName("lesen")
	want := map[string][2]string{
		"probe-plain": {"Wenn der Absender „changed.example“ enthält -> " + dev, "Wenn der Absender „plain.example“ enthält -> " + dev + " (off)"},
		"probe-gone":  {"Wenn der Absender „later.example“ enthält -> " + lesen, "-"},
		"probe-bots":  {"Wenn der Betreff „something“ enthält -> " + dev, "Wenn der Absender „bots.example“ enthält und der Betreff nicht „login code“ oder „secret link“ enthält -> " + dev + " (off)"},
	}
	for _, c := range x.Conflicts {
		draft, now := x.Sides(c)
		if got := [2]string{say(draft), say(now)}; got != want[c.Name] {
			t.Errorf("%s %s: %q", c.What, c.Name, got)
		}
		delete(want, c.Name)
	}
	if len(want) > 0 {
		t.Errorf("no conflict: %v, %+v", want, x.Problems)
	}
	if r, _ := x.Sides(Conflict{File: probe, Draft: `{ "id": "x", "folder": "dev", "when": { "nonsense": 1 } }`}); r != nil {
		t.Errorf("read one with a mistake: %s", say(r))
	}
}
