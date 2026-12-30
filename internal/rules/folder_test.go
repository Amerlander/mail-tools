package rules

import (
	"archive/zip"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"mail-tools/internal/jsonx"
	"mail-tools/internal/versions"
)

// builtIn: a small set as the program brings it, with cases, a group and a spam folder.
func builtIn() fstest.MapFS {
	set := ownSet("v1")
	set["common/40-shop.json"] = &fstest.MapFile{Data: []byte("{\n  \"$schema\": \"../rules.schema.json\",\n  \"rules\": [{ \"id\": \"shop\", \"folder\": \"lesen\", \"when\": { \"from\": \"shop.example\" } }]\n}\n")}
	delete(set, "accounts/konto/05-k.json")
	for _, f := range set { // so that they catch none of the mails here
		f.Data = []byte(strings.Replace(string(f.Data), `"from": "x"`, `"from": "nobody@"`, 1))
	}
	set[FoldersFile] = &fstest.MapFile{Data: Format(mustParse(string(testRepo[FoldersFile].Data)))}
	set[CasesFile] = &fstest.MapFile{Data: []byte("[\n  { \"from\": \"Laden <a@shop.example>\", \"subject\": \"Danke\", \"expect\": \"lesen\" }\n]\n")}
	set[KindsFile] = &fstest.MapFile{Data: Format(mustParse(`{ "kinds": [{ "key": "invoice", "name": "eine Rechnung", "when": { "subject": "Rechnung" } }] }`))}
	set[GuideFile] = &fstest.MapFile{Data: []byte("# Anleitung\r\n")}
	set[EnglishGuideFile] = &fstest.MapFile{Data: []byte("# Guide\r\n")}
	set["CLAUDE.md"] = &fstest.MapFile{Data: []byte("of the repository")}
	return set
}

func mustParse(s string) any {
	v, err := jsonx.Parse([]byte(s))
	if err != nil {
		panic(err)
	}
	return v
}

type home struct {
	*testing.T
	dir string // data folder
	set fs.FS
}

func newHome(t *testing.T) home {
	h := home{t, t.TempDir(), builtIn()}
	h.create(true)
	return h
}

func (h home) create(want bool) {
	h.Helper()
	if created, err := Create(h.dir, h.set, nil); err != nil || created != want {
		h.Fatalf("created %v, %v", created, err)
	}
}
func (h home) rules() Source { return Locate(h.dir, h.set, nil) }
func (h home) file(name string) string {
	return filepath.Join(h.dir, "rules", filepath.FromSlash(name))
}

func (h home) read(name string) string {
	b, _ := os.ReadFile(h.file(name))
	return string(b)
}

func (h home) edit(name, old, new string) {
	h.Helper()
	s := h.read(name)
	if !strings.Contains(s, old) {
		h.Fatalf("%s has no %q:\n%s", name, old, s)
	}
	h.write(name, strings.Replace(s, old, new, 1))
}

func (h home) write(name, s string) {
	h.Helper()
	if err := os.WriteFile(h.file(name), []byte(s), 0o644); err != nil {
		h.Fatal(err)
	}
}

func (h home) git(args ...string) string {
	h.Helper()
	out, err := exec.Command("git", append([]string{"-C", h.file(""), "-c", "user.name=Mira Holt", "-c", "user.email=mira@toepferei-holt.example", "-c", "core.autocrlf=true"}, args...)...).CombinedOutput()
	if err != nil {
		h.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (h home) history() *History {
	h.Helper()
	x, err := h.rules().History()
	if err != nil {
		h.Fatal(err)
	}
	return x
}

func (h home) titles() string {
	h.Helper()
	var out []string
	for _, v := range h.history().Versions {
		out = append(out, v.Title)
	}
	return strings.Join(out, " | ")
}

func (h home) edits() string {
	h.Helper()
	var out []string
	for _, e := range h.history().Edits {
		out = append(out, e.File+" "+e.What)
	}
	return strings.Join(out, ", ")
}

// goes: the folder for a mail from this sender, with this subject.
func (h home) goes(from string, subject ...string) string {
	h.Helper()
	rs, err := h.rules().Load("")
	if err != nil {
		h.Fatal(err)
	}
	if r := Classify(rs, &Message{From: from, Subject: strings.Join(subject, ""), Unread: true}, "INBOX"); r != nil && !r.Off {
		return r.Folder
	}
	return "-"
}

func own(folder, from string) OwnRule {
	return OwnRule{Folder: folder, Conditions: []Condition{{Field: "from", Value: from}}}
}

const shop = "common/40-shop.json"

// A new installation gets the folder with everything built in and a first version; Git has nothing to say about it.
func TestCreate(t *testing.T) {
	t.Parallel()
	h := newHome(t)
	h.create(false)
	if s := h.rules(); s.Path != h.file("") || h.goes("a@shop.example") != "lesen" {
		t.Errorf("%s %s", s.Path, h.goes("a@shop.example"))
	}
	if got := h.titles(); got != firstTitle {
		t.Errorf("versions: %s", got)
	}
	if h.read(GuideFile) != "# Anleitung\n" || !strings.Contains(h.read("CLAUDE.md"), GuideFile) || h.read(CasesFile) == "" {
		t.Error("not everything is in it")
	}
	if out := h.git("status", "--porcelain"); out != "" {
		t.Errorf("git status: %s", out)
	}
	if h.edits() != "" {
		t.Errorf("edited: %s", h.edits())
	}
	entries, _ := os.ReadDir(h.dir)
	if len(entries) != 2 { // rules, rules-folder.json
		t.Errorf("left behind: %v", entries)
	}
}

// The folder of a new installation says from its first version on that new senders are not set aside; that of an older one says nothing,
// and they are.
func TestCreateForNew(t *testing.T) {
	t.Parallel()
	h := home{t, t.TempDir(), repoRules}
	if created, err := CreateFor(true, h.dir, h.set, nil); err != nil || !created {
		t.Fatal(created, err)
	}
	if must(h.rules().SetsNewAside()) || h.titles() != firstTitle || h.edits() != "" {
		t.Errorf("new: %s, edited %q", h.titles(), h.edits())
	}
	for _, g := range must(h.rules().Groups()) {
		if g.On != (g.Key != "spam") {
			t.Errorf("%s: %v", g.Key, g.On)
		}
	}
	must(h.rules().SetGroups(map[string]bool{NewSendersKey: true}))
	if !must(h.rules().SetsNewAside()) || h.titles() != "Eingeschaltet: "+newSendersName+" | "+firstTitle {
		t.Errorf("switched on: %s", h.titles())
	}
	v := h.history().Versions
	c := must(h.rules().ChangesOf(v[0].ID)).Changes
	if len(c) != 1 || c[0].Thing != ThingGroup || c[0].Name != newSendersName || c[0].What != "eingeschaltet" {
		t.Errorf("what it changed: %+v", c)
	}

	old := newHome(t)
	if !must(old.rules().SetsNewAside()) || old.read(ChoiceFileName) != "" {
		t.Error("an older installation stops setting new senders aside")
	}
}

// An installation with own rules and switches takes them along, and the mails go where they went before.
func TestCreateMovesIn(t *testing.T) {
	t.Parallel()
	h := home{t, t.TempDir(), builtIn()}
	before := h.rules()
	if _, err := before.SaveOwn("", own("geld", "a@shop.example")); err != nil {
		t.Fatal(err)
	}
	change := OwnChange{ID: "eigene:a-shop-example", After: must(before.OwnNow())["eigene:a-shop-example"]}
	h.create(true)
	if got := h.goes("a@shop.example"); got != "geld" {
		t.Errorf("goes to %s", got)
	}
	if got := h.titles(); got != movedTitle+" | "+firstTitle {
		t.Errorf("versions: %s", got)
	}
	if _, err := os.Stat(filepath.Join(h.dir, OwnFileName)); err == nil {
		t.Error("the own rules are in two places")
	}
	// what an agent did before the move can still be taken back
	if err := h.rules().ApplyOwn(change.Back()); err != nil || h.goes("a@shop.example") != "lesen" {
		t.Errorf("%v %s", err, h.goes("a@shop.example"))
	}

	// interrupted after the folder had its name: the next start tidies up, and leaves alone what no version has
	os.WriteFile(filepath.Join(h.dir, OwnFileName), []byte(`{ "about": "x", "rules": [] }`), 0o644)
	os.Remove(filepath.Join(h.dir, markerFile))
	h.create(false)
	if _, err := os.Stat(filepath.Join(h.dir, OwnFileName)); err != nil {
		t.Error("a file with something else in it was deleted")
	}
	if m, _ := readMarker(h.dir); !m.Versions {
		t.Error("no marker")
	}
}

func must[T any](x T, err error) T {
	if err != nil {
		panic(err)
	}
	return x
}

// If it cannot be created, the old state applies, and nothing of the attempt stays.
func TestCreateFails(t *testing.T) {
	t.Parallel()
	h := home{t, t.TempDir(), builtIn()}
	os.WriteFile(filepath.Join(h.dir, OwnFileName), []byte("{"), 0o644)
	if created, err := Create(h.dir, h.set, nil); created || err == nil || !strings.Contains(err.Error(), OwnFileName) {
		t.Errorf("%v %v", created, err)
	}
	os.WriteFile(filepath.Join(h.dir, OwnFileName), []byte(`{ "rules": [] }`), 0o644)
	broken := builtIn()
	delete(broken, FoldersFile)
	if _, err := Create(h.dir, broken, nil); err == nil {
		t.Error("created without folders")
	}
	if entries, _ := os.ReadDir(h.dir); len(entries) != 1 {
		t.Errorf("left behind: %v", entries)
	}
	if h.goes("a@shop.example") != "lesen" {
		t.Error("the rules built in do not apply")
	}

	// a folder that was put there by hand is left as it is
	h2 := home{t, t.TempDir(), builtIn()}
	byHand(t, ownSet("v1"), h2.dir)
	h2.create(false)
	if versions.Exists(h2.file("")) || idsIn(t, h2.dir) != "v1-k v1-a v1-b v1-c" {
		t.Error("a folder put there by hand was touched")
	}
}

// If the versions are gone or cannot be read, everything stops; nothing falls back to the rules built in.
func TestVersionsGone(t *testing.T) {
	t.Parallel()
	for name, breakIt := range map[string]func(h home){
		"the folder":  func(h home) { os.RemoveAll(h.file("")) },
		"its history": func(h home) { os.RemoveAll(h.file(".git")) },
		"the branch":  func(h home) { os.Remove(h.file(".git/refs/heads/main")) },
		"the objects": func(h home) {
			known.Lock()
			delete(known.at, filepath.Join(h.dir, rulesDir)) // as after a restart
			known.Unlock()
			os.RemoveAll(h.file(".git/objects"))
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := newHome(t)
			breakIt(h)
			s := h.rules()
			_, e1 := s.Load("")
			_, e2 := s.SaveOwn("", own("geld", "x@shop.example"))
			_, e3 := s.History()
			_, e4 := s.With(t.TempDir()).AllOwn()
			for i, err := range []error{e1, e2, e3, e4} {
				if err == nil || !strings.Contains(err.Error(), "lassen sich nicht lesen") {
					t.Errorf("%d: %v", i, err)
				}
			}
			h.create(false)
			if _, err := h.rules().Load(""); err == nil {
				t.Error("a start brought other rules")
			}
		})
	}
}

// What is edited in the files applies only once it was taken over; a mistake stops only that.
func TestTakeOver(t *testing.T) {
	t.Parallel()
	h := newHome(t)
	h.edit(shop, `"shop.example"`, `"laden.example"`)
	h.write("common/50-neu.json", "\ufeff{\"rules\":[\r\n{\"id\":\"neu\",\"folder\":\"geld\",\"when\":{\"from\":\"bank.example\"}}]}")
	if h.goes("a@shop.example") != "lesen" || h.goes("a@bank.example") != "-" {
		t.Error("an edit applies at once")
	}
	if got := h.edits(); got != shop+" geändert, common/50-neu.json neu" {
		t.Errorf("edits: %s", got)
	}

	// the case for the shop would go nowhere now: shown first, adapted on request
	x := must(h.rules().TakeOver(""))
	if x.Title != "" || len(x.Failed) != 1 || x.Failed[0].Rule != nil || x.Token == "" || h.goes("a@bank.example") != "-" {
		t.Fatalf("%+v", x)
	}
	h.edit("common/50-neu.json", "bank.example", "kasse.example")
	y := must(h.rules().TakeOver(x.Token)) // not what was shown
	if y.Title != "" || y.Token == x.Token {
		t.Fatalf("%+v", y)
	}
	z := must(h.rules().TakeOver(y.Token))
	if z.Title != "Von Hand geändert: 40-shop.json, 50-neu.json" || h.goes("a@shop.example") != "-" || h.goes("a@kasse.example") != "geld" {
		t.Errorf("%+v", z)
	}
	if h.edits() != "" || h.read("common/50-neu.json") != "{\n  \"rules\": [{ \"id\": \"neu\", \"folder\": \"geld\", \"when\": { \"from\": \"kasse.example\" } }]\n}\n" {
		t.Errorf("house style: %s %q", h.edits(), h.read("common/50-neu.json"))
	}
	if !strings.Contains(h.read(CasesFile), `"expect": null`) {
		t.Errorf("cases: %s", h.read(CasesFile))
	}
	if out := h.git("status", "--porcelain"); out != "" {
		t.Errorf("git status: %s", out)
	}
	if x := must(h.rules().TakeOver("")); x.Title != "" || x.Problems != nil || x.Failed != nil {
		t.Errorf("nothing to take over: %+v", x)
	}

	// mistakes: the line for a typo, the reason for the rest
	n := len(h.history().Versions)
	for name, c := range map[string][2]string{
		"typo":    {"{\n  \"rules\": [\n    { \"id\": \"neu\" \"folder\": \"geld\" }\n  ]\n}\n", "common/50-neu.json, Zeile 3"},
		"folder":  {`{ "rules": [{ "id": "neu", "folder": "nix", "when": { "from": "x" } }] }`, `"nix"`},
		"twice":   {`{ "rules": [{ "id": "v1-a", "folder": "geld", "when": { "from": "x" } }] }`, "Doppelte Regel-ID"},
		"latin-1": {"{ \"rules\": [{ \"id\": \"neu\", \"folder\": \"geld\", \"when\": { \"from\": \"\xe4\" } }] }", "UTF-8"},
	} {
		h.write("common/50-neu.json", c[0])
		x := must(h.rules().TakeOver(""))
		if len(x.Problems) == 0 || !strings.Contains(x.Problems[0].Error(), c[1]) || h.goes("a@kasse.example") != "geld" {
			t.Errorf("%s: %+v", name, x)
		}
	}
	os.Remove(h.file(FoldersFile))
	if x := must(h.rules().TakeOver("")); len(x.Problems) == 0 {
		t.Error("taken over without folders")
	}
	if len(h.history().Versions) != n || h.goes("a@kasse.example") != "geld" {
		t.Error("a mistake changed something")
	}
}

// What the interface changes makes a version of its own and never takes edits along; nor do they take it back later.
func TestChangeBesideEdits(t *testing.T) {
	t.Parallel()
	h := newHome(t)
	a := must(h.rules().SaveOwn("", own("geld", "a@bank.example")))
	h.edit(shop, `"shop.example"`, `"laden.example"`)                          // another file
	h.edit(OwnFileName, `"from": "a@bank.example"`, `"from": "@bank.example"`) // the same: does not even load
	h.edit(OwnFileName, `"@bank.example"`, `"@liste"`)
	must(h.rules().SaveOwn("", own("dev", "b@bank.example")))
	if h.goes("b@bank.example") != "dev" || h.goes("a@bank.example") != "geld" || h.goes("a@shop.example") != "lesen" {
		t.Error("more than the change applies")
	}
	if got := h.edits(); got != shop+" geändert, "+OwnFileName+" geändert" || strings.Contains(h.read(OwnFileName), "b@bank") {
		t.Errorf("edits: %s\n%s", got, h.read(OwnFileName))
	}

	// an edit that can be read gets the change as well
	h.edit(OwnFileName, `"@liste"`, `"kasse.example"`)
	c := must(h.rules().SaveOwn("", own("dev", "c@bank.example")))
	if s := h.read(OwnFileName); !strings.Contains(s, "c@bank.example") || !strings.Contains(s, "kasse.example") || h.goes("a@kasse.example") != "-" {
		t.Errorf("%s", s)
	}
	if err := h.rules().DeleteOwn(c.ID); err != nil || strings.Contains(h.read(OwnFileName), "c@bank") || !strings.Contains(h.read(OwnFileName), "kasse.example") {
		t.Errorf("%v %s", err, h.read(OwnFileName))
	}
	if got := h.titles(); got != "Regel gelöscht: c@bank.example | Neue Regel: c@bank.example | Neue Regel: b@bank.example | Neue Regel: a@bank.example | "+firstTitle {
		t.Errorf("titles: %s", got)
	}
	src := h.rules().Titled(func(s string) string { return s + " (Claude)" })
	if _, err := src.SaveOwn(a.ID, own("dev", "a@bank.example")); err != nil || !strings.HasPrefix(h.titles(), "Regel geändert: a@bank.example (Claude)") {
		t.Errorf("%v %s", err, h.titles())
	}
	// refused, as without versions, and with the message for the user
	if _, err := h.rules().SaveOwn("", own("dev", "b@bank.example")); err == nil || !errors.As(err, new(*InputError)) {
		t.Errorf("twin: %v", err)
	}
	if err := h.rules().DeleteOwn("eigene:nix"); !errors.Is(err, ErrNoOwnRule) {
		t.Errorf("%v", err)
	}
}

// An earlier version comes back as a new one; edits that were not taken over stay edits.
func TestBringBack(t *testing.T) {
	t.Parallel()
	h := newHome(t)
	first := h.history().Versions[0].ID
	must(h.rules().SaveOwn("", own("geld", "a@shop.example")))
	h.write("common/50-neu.json", `{ "rules": [{ "id": "neu", "folder": "geld", "when": { "from": "bank.example" } }] }`)
	must(h.rules().TakeOver(""))
	h.edit(shop, `"id": "shop"`, `"id": "laden"`)
	if err := h.rules().BringBack(first); err != nil {
		t.Fatal(err)
	}
	if h.goes("a@shop.example") != "lesen" || h.goes("a@bank.example") != "-" {
		t.Error("not as in the first version")
	}
	if got := h.edits(); got != shop+" geändert" {
		t.Errorf("edits: %s", got)
	}
	if _, err := os.Stat(h.file(OwnFileName)); err == nil {
		t.Error("the file with own rules is still there")
	}
	v := h.history().Versions
	if len(v) != 4 || !strings.HasPrefix(v[0].Title, "Zurückgeholt: Stand vom ") || v[3].ID != first {
		t.Errorf("history: %s", h.titles())
	}
	if err := h.rules().BringBack(v[1].ID); err != nil || h.goes("a@bank.example") != "geld" || h.goes("a@shop.example") != "geld" {
		t.Errorf("%v: the later version does not come back", err)
	}
	if err := h.rules().BringBack("0123"); !errors.As(err, new(*InputError)) {
		t.Errorf("%v", err)
	}
}

// A commit made with ordinary Git applies once it passes the check. One that does not leaves the version before it in force, and what
// the interface changes goes on top of that.
func TestOrdinaryCommit(t *testing.T) {
	t.Parallel()
	h := newHome(t)
	h.edit("common/30-c.json", `"from": "nobody@"`, `"from": "mira.example"`)
	h.git("commit", "-qam", "Mira")
	if h.goes("a@mira.example") != "dev" || h.edits() != "" {
		t.Errorf("a good commit does not apply: %s %s", h.goes("a@mira.example"), h.edits())
	}
	h.edit(shop, `"shop.example"`, `"laden.example"`) // the case does not pass
	h.git("commit", "-qam", "Laden")
	x := h.history()
	if h.goes("a@shop.example") != "lesen" || x.Refused == nil || len(x.Refused.Failed) != 1 || x.Applied != x.Versions[1].ID || h.edits() != shop+" geändert" {
		t.Errorf("a bad commit: %+v", x)
	}
	must(h.rules().SaveOwn("", own("geld", "a@bank.example")))
	x = h.history()
	if h.goes("a@shop.example") != "lesen" || h.goes("a@bank.example") != "geld" || x.Refused != nil || h.edits() != shop+" geändert" {
		t.Errorf("a change on top of it: %+v", x)
	}
	if out := h.git("status", "--porcelain"); out != "M "+shop {
		t.Errorf("git status: %q", out)
	}
	y := must(h.rules().TakeOver(""))
	if must(h.rules().TakeOver(y.Token)).Title == "" || h.goes("a@laden.example") != "lesen" {
		t.Error("cannot be taken over")
	}

	// on another branch nothing counts, and nothing is taken from there
	h.git("checkout", "-qb", "versuch")
	h.edit(shop, "laden.example", "versuch.example")
	h.git("commit", "-qam", "Versuch")
	if h.goes("a@laden.example") != "lesen" || h.history().Branch != "versuch" {
		t.Error("another branch counts")
	}
	if _, err := h.rules().TakeOver(""); err == nil || !strings.Contains(err.Error(), "versuch") {
		t.Errorf("%v", err)
	}
	// a clone knows no applied version: the newest that passes
	clone := t.TempDir()
	h.git("checkout", "-q", "main")
	h.write(shop, "{")
	h.git("commit", "-qam", "kaputt")
	h.git("clone", "-q", h.file(""), filepath.Join(clone, "rules"))
	if s := Locate(clone, h.set, nil); len(must(s.Load(""))) != 5 {
		t.Error("the clone")
	}
}

// Two programs change rules at the same time: both changes are there afterwards.
func TestChangeMeanwhile(t *testing.T) {
	t.Parallel()
	h := newHome(t)
	old := h.rules()
	must(h.rules().SaveOwn("", own("geld", "a@bank.example")))
	must(old.SaveOwn("", own("geld", "b@bank.example")))
	if h.goes("a@bank.example") != "geld" || h.goes("b@bank.example") != "geld" {
		t.Error("a change was lost")
	}
}

// The switches make versions that say what was switched.
func TestGroupVersions(t *testing.T) {
	t.Parallel()
	h := home{t, t.TempDir(), repoRules}
	h.create(true)
	s := h.rules()
	g := must(s.Groups())
	must(s.SetGroups(map[string]bool{g[0].Key: !g[0].On}))
	must(s.SetGroups(map[string]bool{g[0].Key: !g[0].On}))
	must(s.SetGroups(map[string]bool{g[0].Key: g[0].On}))
	if got := h.titles(); got != "Eingeschaltet: "+g[0].Name+" | Ausgeschaltet: "+g[0].Name+" | "+firstTitle {
		t.Errorf("%s", got)
	}
	if !strings.HasPrefix(h.read(ChoiceFileName), "{\n") {
		t.Error("no file")
	}
}

// The files of the folder count for the fingerprint as if the schema still lay outside it.
func TestSchemaAsBefore(t *testing.T) {
	for in, want := range map[[2]string]string{
		{"common/10-a.json", `"$schema": "../rules.schema.json"`}:            `"$schema": "../../rules.schema.json"`,
		{"common/10-a.json", `"$schema": "../../rules.schema.json"`}:         `"$schema": "../../rules.schema.json"`,
		{"accounts/konto/05-k.json", `"$schema": "../../rules.schema.json"`}: `"$schema": "../../../rules.schema.json"`,
		{"kinds.json", `"$schema": "kinds.schema.json"`}:                     `"$schema": "../kinds.schema.json"`,
		{"kinds.json", `"$schema": "../kinds.schema.json"`}:                  `"$schema": "../kinds.schema.json"`,
	} {
		if got := string(schemaAsBefore(in[0], []byte(in[1]))); got != want {
			t.Errorf("%v: %s", in, got)
		}
	}
}

// Every rule folder that was ever created has to go on working: it never gets a new file from an update. One archive for each state of the
// supplied rules that users have; add the present one before a release, never change an old one.
func TestOldFolders(t *testing.T) {
	t.Parallel()
	archives, _ := filepath.Glob(filepath.Join("testdata", "folder-*.zip"))
	if len(archives) == 0 {
		t.Fatal("no archives")
	}
	for _, a := range archives {
		set := must(zip.OpenReader(a))
		defer set.Close()
		if r := Inspect(set, set, os.DirFS(filepath.Join("..", "..", "packages", "ui", "public"))); r.Problems != nil || r.Failed != nil || r.Cases < 100 {
			t.Errorf("%s: %d cases, %v %v", a, r.Cases, r.Problems, r.Failed)
		}
	}
}
