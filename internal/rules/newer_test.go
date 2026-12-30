package rules

import (
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"mail-tools/internal/lang"
	"mail-tools/internal/rules/oldrules"
)

const mixed = "common/50-mixed.json"

// oldSet and newSet: the supplied rules of two versions of the program, with a rule for each line of the table in newer.go.
func oldSet() memFS {
	set := must(readFolder(builtIn())).clean()
	delete(set, OwnFileName)
	set[FoldersFile] = Format(mustParse(`{ "folders": [
		{ "key": "dev", "path": ["Technik"], "icon": "code", "color": "blau" },
		{ "key": "lesen", "path": ["Lesen"], "icon": "buch", "color": "tuerkis" },
		{ "key": "geld", "path": ["Geld"], "icon": "euro", "color": "gruen" },
		{ "key": "spamWerbung", "path": ["Spam"], "icon": "gesperrt", "color": "grau" }],
	  "groups": [
		{ "key": "alltag", "name": "Alltag", "text": "Alles Mögliche.", "folders": ["dev", "lesen", "geld"] },
		{ "key": "spam", "name": "Spam", "text": "Weg damit.", "folders": ["spamWerbung"] }] }`))
	set[mixed] = Format(mustParse(`{ "$schema": "../rules.schema.json",
	  "lists": { "words": { "patterns": ["gewinn", "lotto"] } },
	  "rules": [
		{ "id": "plain", "folder": "lesen", "when": { "from": "plain.example" } },
		{ "id": "off", "folder": "lesen", "when": { "from": "off.example" } },
		{ "id": "mine", "folder": "lesen", "when": { "from": "mine.example" } },
		{ "id": "gone", "folder": "lesen", "when": { "from": "gone.example" } },
		{ "id": "dropped", "folder": "lesen", "when": { "from": "dropped.example" } },
		{ "id": "dropped-mine", "folder": "lesen", "when": { "from": "dropped-mine.example" } },
		{ "id": "words", "folder": "spamWerbung", "when": { "subject": "@words" } }] }`))
	set[CasesFile] = Format(mustParse(`[
		{ "from": "a@plain.example", "subject": "Hallo", "expect": "lesen" },
		{ "from": "a@mine.example", "subject": "Hallo", "expect": "lesen" },
		{ "from": "a@gone.example", "subject": "Hallo", "expect": "lesen" },
		{ "from": "a@dropped.example", "subject": "Hallo", "expect": "lesen" }]`))
	return set
}

func newSet() memFS {
	set := oldSet()
	set[FoldersFile] = Format(mustParse(strings.NewReplacer(
		`{ "key": "geld", "path": ["Geld"], "icon": "euro", "color": "gruen" }`, `{ "key": "geld", "path": ["Geld"], "usual": ["Finanzen"], "icon": "euro", "color": "gruen" }, { "key": "neu", "path": ["Neues"], "icon": "buch", "color": "gelb" }`,
		`"geld"]`, `"geld", "neu"]`).Replace(string(set[FoldersFile]))))
	set[mixed] = Format(mustParse(`{ "$schema": "../rules.schema.json",
	  "lists": { "words": { "patterns": ["gewinn", "lotto", "jackpot"] }, "more": { "patterns": ["gone.example", "gone2.example"] } },
	  "rules": [
		{ "id": "plain", "folder": "geld", "when": { "from": "plain.example" } },
		{ "id": "off", "folder": "geld", "when": { "from": "off.example" } },
		{ "id": "mine", "folder": "geld", "when": { "from": "mine.example" } },
		{ "id": "gone", "folder": "geld", "when": { "from": "@more" } },
		{ "id": "neu", "folder": "neu", "when": { "from": "neu.example" } },
		{ "id": "words", "folder": "spamWerbung", "when": { "subject": "@words" } }] }`))
	set[CasesFile] = Format(mustParse(`[
		{ "from": "a@plain.example", "subject": "Hallo", "expect": "geld" },
		{ "from": "a@mine.example", "subject": "Hallo", "expect": "geld" },
		{ "from": "a@gone.example", "subject": "Hallo", "expect": "geld" },
		{ "from": "a@neu.example", "subject": "Hallo", "expect": "neu" }]`))
	return set
}

// tree: a set that a folder can be made of.
func (m memFS) tree() fs.FS {
	out := fstest.MapFS{GuideFile: {Data: []byte("# Anleitung\n")}, EnglishGuideFile: {Data: []byte("# Guide\n")}}
	for n, b := range m {
		out[n] = &fstest.MapFile{Data: b}
	}
	return out
}

func setHome(t *testing.T, set fs.FS) home {
	h := home{t, t.TempDir(), set}
	h.create(true)
	return h
}

// updated: the user has made the rules theirs, and the program comes in a newer version.
func updated(t *testing.T) home {
	h := setHome(t, oldSet().tree())
	h.edit(mixed, `"id": "off",`, `"id": "off", "off": true,`)
	h.edit(mixed, `"from": "mine.example"`, `"from": "mine2.example"`)
	h.edit(mixed, "    { \"id\": \"gone\", \"folder\": \"lesen\", \"when\": { \"from\": \"gone.example\" } },\n", "")
	h.edit(mixed, `"from": "dropped-mine.example"`, `"from": "dropped2.example"`)
	h.edit(mixed, `"lotto"`, `"lotto", "tombola"`)
	h.edit(CasesFile, `"from": "a@mine.example"`, `"from": "a@mine2.example"`)
	h.edit(CasesFile, ",\n  { \"from\": \"a@gone.example\", \"subject\": \"Hallo\", \"expect\": \"lesen\" }", "")
	h.edit(FoldersFile, `["Geld"]`, `["Finanzen"]`)
	if x, err := h.rules().TakeOver(""); err != nil || x.Title == "" {
		t.Fatalf("%+v %v", x, err)
	}
	must(h.rules().ApplyFolder(FolderEdit{Do: NewFolder, Name: "Töpferhof", Icon: "ordner", Color: "rot", Group: "alltag"}, ""))
	if _, _, err := h.rules().CreateOwn(own("lesen", "oma@example.org")); err != nil {
		t.Fatal(err)
	}
	if n := must(h.rules().News()); n.Any() {
		t.Fatalf("news without a newer program: %+v", n)
	}
	h.set = newSet()
	return h
}

func (h home) newer() draftDir {
	h.Helper()
	return (draftDir{h, filepath.Join(h.TempDir(), "rules"), nil, map[string]string{}}).begin(h.rules().ForDraftNewer())
}

func (d draftDir) offers() string {
	d.Helper()
	list, err := d.try().Offers(d.supplied(), d.from.Base)
	if err != nil {
		d.Fatal(err)
	}
	var out []string
	for _, o := range list {
		s := o.Name
		if o.Deleted {
			s += " deleted"
		}
		if o.Taken {
			s += " taken"
		}
		if o.What == "Liste" {
			s += " " + strings.Join(o.OnlyMine.Values, "+") + "/" + strings.Join(o.OnlyNew.Values, "+")
		}
		for _, r := range o.Users {
			s += " " + r.ID
		}
		out = append(out, s)
	}
	return strings.Join(out, ", ")
}

func (d draftDir) choose(id string, on bool) {
	d.Helper()
	if _, changed, err := d.try().Take(d.dir, d.supplied(), d.from.Base, id, on); err != nil || !changed {
		d.Fatalf("%s: %v %v", id, changed, err)
	}
}

// where the rules of the draft sort, as Rule.ID=folder, those that are off in brackets.
func (d draftDir) where() string {
	d.Helper()
	t := d.try()
	if t.Problems != nil {
		d.Fatal(t.Problems)
	}
	var out []string
	for _, r := range must(t.Source.Every()) {
		if r.At != mixed && !r.Own {
			continue
		}
		s := r.ID + "=" + r.Folder
		if r.Disabled {
			s = "(" + s + ")"
		}
		if r.Own {
			s = "own"
		}
		out = append(out, s)
	}
	return strings.Join(out, " ")
}

func (h home) labels() string {
	h.Helper()
	label := must(h.rules().Origins())
	var out []string
	for _, r := range must(h.rules().Every()) {
		if r.At == mixed {
			out = append(out, r.ID+":"+label(r))
		}
	}
	return strings.Join(out, " ")
}

// The table in newer.go, line by line.
func TestNewerSupplied(t *testing.T) {
	t.Parallel()
	h := updated(t)
	if n := must(h.rules().News()); n.New != 1 || n.Better != 4 { // plain, off, mine, words
		t.Errorf("news: %+v", n)
	}
	before := h.read(mixed)
	d := h.newer()
	if h.read(mixed) != before {
		t.Error("the draft changed the rules")
	}
	const merged = "own plain=geld (off=geld) mine=lesen neu=neu dropped-mine=lesen words=spamWerbung"
	if got := d.where(); got != merged {
		t.Errorf("rules: %s", got)
	}
	if got := d.offers(); got != "mine, gone deleted, words „tombola“/„jackpot“ words" {
		t.Errorf("offers: %s", got)
	}
	x := d.try()
	if x.Failed != nil {
		t.Errorf("cases: %v", x.Failed)
	}
	folders := must(x.Source.Folders())
	if got := places(folders); got != "Technik, Lesen, Finanzen, Neues, Spam, Töpferhof, Unbestätigt" {
		t.Errorf("folders: %s", got)
	}
	if f, _ := folders.Get("geld"); !slices.Equal(f.Usual, []string{"Finanzen"}) {
		t.Errorf("usual names: %v", f.Usual)
	}
	if s := string(x.files[mixed]); strings.Contains(s, `"more"`) || !strings.Contains(s, "tombola") || strings.Contains(s, "jackpot") {
		t.Errorf("lists: %s", s)
	}

	// „Doch nehmen“ and back, the new one instead of the user's and back
	d.choose("Regel|gone", true)
	if got := d.where(); !strings.Contains(got, "gone=geld") || !strings.Contains(d.offers(), "gone deleted taken") {
		t.Errorf("rules: %s, offers: %s", got, d.offers())
	}
	if x := d.try(); x.Failed != nil || !strings.Contains(string(x.files[CasesFile]), "a@gone.example") || !strings.Contains(string(x.files[mixed]), `"more"`) {
		t.Errorf("%v %s", x.Failed, x.files[CasesFile])
	}
	d.choose("Regel|gone", false)
	d.choose("Regel|mine", true)
	if got := d.where(); !strings.Contains(got, "mine=geld") || strings.Contains(got, "gone") {
		t.Errorf("rules: %s", got)
	}
	d.choose("Regel|mine", false)
	d.choose("Liste|"+mixed+"|words", true)
	if s := string(d.try().files[mixed]); strings.Contains(s, "tombola") || !strings.Contains(s, "jackpot") {
		t.Errorf("lists: %s", s)
	}
	d.choose("Liste|"+mixed+"|words", false)
	if got := d.where(); got != merged {
		t.Errorf("rules after all of this: %s", got)
	}
	d.choose("Regel|gone", true)

	title, err := d.take()
	if err != nil || title == "" {
		t.Fatal(title, err)
	}
	if n := must(h.rules().News()); n.Any() {
		t.Errorf("news after taking it over: %+v", n)
	}
	if got := h.labels(); got != "plain:supplied off:supplied mine:suppliedChanged gone:supplied neu:supplied dropped-mine:yours words:suppliedChanged" {
		t.Errorf("labels: %s", got)
	}
	if h.goes("a@gone.example") != "geld" || h.goes("a@mine2.example") != "lesen" || h.goes("oma@example.org") != "lesen" || h.goes("a@off.example") != "-" {
		t.Error("the rules do not sort like that")
	}
	if e := h.edits(); e != "" {
		t.Errorf("edited: %s", e)
	}
	if _, err := h.rules().ForDraftNewer(); err == nil {
		t.Error("a second draft with nothing new")
	}

	// An earlier version knows its own state, so the news is back with it
	log := h.history().Versions
	if err := h.rules().BringBack(log[1].ID); err != nil {
		t.Fatal(err)
	}
	if n := must(h.rules().News()); n.New != 1 || n.Better != 4 {
		t.Errorf("news after going back: %+v", n)
	}
	if got := h.labels(); !strings.Contains(got, "dropped-mine:suppliedChanged") || !strings.Contains(got, "plain:supplied ") {
		t.Errorf("labels after going back: %s", got)
	}
}

// Whoever keeps their versions everywhere can finish, too.
func TestNewerNothingTaken(t *testing.T) {
	t.Parallel()
	h := setHome(t, oldSet().tree())
	h.edit(mixed, `"from": "plain.example"`, `"from": "plain2.example"`)
	h.edit(CasesFile, `"from": "a@plain.example"`, `"from": "a@plain2.example"`)
	if x, err := h.rules().TakeOver(""); err != nil || x.Title == "" {
		t.Fatalf("%+v %v", x, err)
	}
	set := oldSet()
	set[mixed] = []byte(strings.Replace(string(set[mixed]), `"from": "plain.example"`, `"from": "better.example"`, 1))
	set[CasesFile] = []byte(strings.Replace(string(set[CasesFile]), `a@plain.example`, `a@better.example`, 1))
	h.set = set
	if n := must(h.rules().News()); n.New != 0 || n.Better != 1 {
		t.Errorf("news: %+v", n)
	}
	d := h.newer()
	if x := d.try(); x.Changes != nil || x.Failed != nil {
		t.Errorf("changes: %s, %v", listed(x.Changes), x.Failed)
	}
	before := h.read(mixed)
	if title, err := d.take(); err != nil || title != h.history().Versions[0].Title {
		t.Fatal(title, err)
	}
	if n := must(h.rules().News()); n.Any() || h.read(mixed) != before {
		t.Errorf("news: %+v", n)
	}
	if c := must(h.rules().ChangesOf(h.history().Applied)); c.Changes != nil || c.First {
		t.Errorf("it changed %+v", c)
	}
	h.set = oldSet() // and an improvement that comes later is news again
	if n := must(h.rules().News()); n.Better != 1 {
		t.Errorf("news: %+v", n)
	}
}

// The rules that began with something else have no news.
func TestNewsOfOwnRules(t *testing.T) {
	t.Parallel()
	h := setHome(t, oldSet().tree())
	h.set = newSet()
	s := h.rules()
	if n := must(s.News()); !n.Any() {
		t.Error("no news")
	}
	if n := must((Source{FS: oldSet()}).News()); n.Any() {
		t.Error("news without a folder")
	}
}

// Rules that moved from one file to another, by either side, are there once.
func TestNewerMoved(t *testing.T) {
	t.Parallel()
	h := setHome(t, oldSet().tree())
	line := "    { \"id\": \"plain\", \"folder\": \"lesen\", \"when\": { \"from\": \"plain.example\" } },\n"
	h.edit(mixed, line, "")
	h.edit(mixed, `"id": "off",`, `"id": "off", "off": true,`)
	h.write("common/90-mine.json", string(Format(mustParse(`{ "$schema": "../rules.schema.json", "rules": [`+strings.TrimSuffix(strings.TrimSpace(line), ",")+`] }`))))
	if x, err := h.rules().TakeOver(""); err != nil || x.Title == "" {
		t.Fatalf("%+v %v", x, err)
	}
	set := newSet()
	line = "    { \"id\": \"off\", \"folder\": \"geld\", \"when\": { \"from\": \"off.example\" } },\n"
	if !strings.Contains(string(set[mixed]), line) {
		t.Fatalf("%s", set[mixed])
	}
	set[mixed] = []byte(strings.Replace(string(set[mixed]), line, "", 1))
	set["common/51-new.json"] = Format(mustParse(`{ "$schema": "../rules.schema.json", "rules": [` + strings.TrimSuffix(strings.TrimSpace(line), ",") + `] }`))
	h.set = set
	d := h.newer()
	at := map[string]string{}
	for _, r := range must(d.try().Source.Every()) {
		if at[r.ID] != "" {
			t.Errorf("%s is there twice", r.ID)
		}
		at[r.ID] = r.At + " " + r.Folder + map[bool]string{true: " off"}[r.Disabled]
	}
	if at["plain"] != "common/90-mine.json lesen" || at["off"] != "common/51-new.json geld off" {
		t.Errorf("plain: %s, off: %s", at["plain"], at["off"])
	}
	d.choose("Regel|plain", true)
	if got := d.where(); !strings.Contains(got, "plain=geld") {
		t.Errorf("rules: %s", got)
	}
}

// Folder names in English are no change of the user's.
func TestNewerInEnglish(t *testing.T) {
	speak(t, lang.English)
	old := must(readFolder(repoRules)).clean()
	set := memFS{FoldersFile: old[FoldersFile], KindsFile: old[KindsFile], "common/10-a.json": Format(mustParse(`{ "$schema": "../rules.schema.json", "rules": [{ "id": "a", "folder": "geld", "when": { "from": "a.example" } }] }`))}
	h := home{t, t.TempDir(), set.tree()}
	must(CreateFor(true, h.dir, h.set, nil))
	names := places(must(h.rules().Folders()))
	next := maps.Clone(set)
	next["common/10-a.json"] = []byte(strings.Replace(string(set["common/10-a.json"]), "a.example", "b.example", 1))
	h.set = next
	d := h.newer()
	x := d.try()
	if got := places(must(x.Source.Folders())); got != names || !strings.Contains(names, "Money") {
		t.Errorf("%s, before %s", got, names)
	}
	if got := listed(x.Changes); got != "Regel a geändert" {
		t.Errorf("changes: %s, %v", got, x.Problems)
	}
}

// The rules as they were at the end of December 2026, with one changed, one switched off, one deleted and one own, and those of today.
func TestNewerRealRules(t *testing.T) {
	t.Parallel()
	h := setHome(t, must(oldrules.Open(filepath.Join("..", ".."), repoRules)))
	h.set = repoRules
	news := must(h.rules().News())
	if news.New == 0 || news.Better < 4 {
		t.Fatalf("news: %d new, %d better", news.New, news.Better)
	}
	var three []*Rule // improved since, and nobody else uses their lists
	for _, r := range must(h.rules().Every()) {
		if text, err := h.rules().Text(r.At, r.ID); err == nil && news.Rules[r.ID] != "" && text.Shared == nil && len(three) < 3 {
			three = append(three, r)
		}
	}
	changed, off, gone := three[0], three[1], three[2]
	for _, e := range []RuleEdit{
		{At: changed.At, ID: changed.ID, Do: SetText, Text: strings.Replace(must(h.rules().Text(changed.At, changed.ID)).Text, `"when":`, `"suggest": true, "when":`, 1)},
		{At: off.At, ID: off.ID, Do: SwitchOff}, {At: gone.At, ID: gone.ID, Do: DeleteRule},
	} {
		p, err := h.rules().ApplyEdit(e, "")
		if err == nil && !p.Done {
			p, err = h.rules().ApplyEdit(e, p.Token)
		}
		if err != nil || !p.Done {
			t.Fatalf("%s %s: %v", e.Do, e.ID, err)
		}
	}
	mine, _, err := h.rules().CreateOwn(own("lesen", "oma@example.org"))
	if err != nil {
		t.Fatal(err)
	}
	if n := must(h.rules().News()); n.New != news.New || n.Better != news.Better-1 {
		t.Errorf("news: %+v", n)
	}

	d := h.newer()
	x := d.try()
	if x.Problems != nil || x.Failed != nil {
		t.Fatalf("%v %v", x.Problems, x.Failed)
	}
	if got, want := d.offers(), []string{changed.ID, gone.ID + " deleted"}; !slices.Equal(slices.Sorted(slices.Values(strings.Split(got, ", "))), slices.Sorted(slices.Values(want))) {
		t.Errorf("offers: %s, want %v", got, want)
	}
	check := func(got map[string]*Rule, taken bool) {
		t.Helper()
		for id, r := range must((&folder{general: repoRules}).byID(must(readFolder(repoRules)).clean())) {
			switch n := got[id]; {
			case id == gone.ID && !taken:
				if n != nil {
					t.Errorf("%s is back", id)
				}
			case n == nil:
				t.Errorf("%s is missing", id)
			case id == changed.ID:
				if !n.Suggest {
					t.Errorf("%s is not the user's any more", id)
				}
			case n.meaning() != r.meaning() || n.Disabled != (id == off.ID):
				t.Errorf("%s is not as it comes with Mail-Tools, or not off or on as before", id)
			}
		}
	}
	check(must(d.folder().byID(x.files)), false)
	d.choose("Regel|"+gone.ID, true)
	if _, err := d.take(); err != nil {
		t.Fatal(err)
	}
	check(must(d.folder().byID(d.rules().FS.(memFS))), true)
	if n := must(h.rules().News()); n.Any() {
		t.Errorf("news after taking it over: %+v", n)
	}
	label := must(h.rules().Origins())
	for _, r := range must(h.rules().Every()) {
		want := Supplied
		switch r.ID {
		case changed.ID:
			want = SuppliedChanged
		case mine.ID:
			want = Yours
		}
		if label(r) != want {
			t.Errorf("%s: %s", r.ID, label(r))
		}
	}
}

func (h home) folder() *folder { return h.rules().folder }
