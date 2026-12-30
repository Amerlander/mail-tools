package rules

import (
	"bytes"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"mail-tools/internal/lang"
)

// The folders of the general rules, as somebody sees them who set Mail-Tools up in this language.
var (
	germanFolders  = "Lesen, Bestellungen und Belege, Bestellungen und Belege / Rechnungen, Geld und Verträge, Benachrichtigungen, Spam, Unbestätigt"
	englishFolders = "Reading, Orders and receipts, Orders and receipts / Invoices, Money and contracts, Notifications, Spam, Unconfirmed"
)

func places(f Folders) string {
	var out []string
	for _, p := range f.Places() {
		out = append(out, p.Name())
	}
	return strings.Join(out, ", ")
}

func (h home) places() string { h.Helper(); return places(must(h.rules().Folders())) }

// speak: the interface in this language. Not for a parallel test.
func speak(t *testing.T, l lang.Language) {
	lang.Set(l)
	t.Cleanup(func() { lang.Set(lang.German) })
}

// newIn: a new installation with the general rules, set up in this language.
func newIn(t *testing.T, l lang.Language) home {
	t.Helper()
	speak(t, l)
	h := home{t, t.TempDir(), repoRules}
	if created, err := CreateFor(true, h.dir, h.set, nil); err != nil || !created {
		t.Fatal(created, err)
	}
	return h
}

// The general rules are in order with the English names too: they load in the house style, and every case lands in the same folder.
func TestFixturesEnglish(t *testing.T) {
	german := must(readFolder(repoRules)).clean()
	english := maps.Clone(german)
	english[FoldersFile] = must(named(german[FoldersFile], german[FoldersFile], lang.English))
	n, problems := Check(english, repoRules, os.DirFS(filepath.Join("..", "..", "packages", "ui", "public")))
	for _, err := range problems {
		t.Error(err)
	}
	if n < 100 {
		t.Errorf("only %d cases", n)
	}
	folders := must(Source{FS: english}.Folders())
	if places(testFolders) != germanFolders || places(folders) != englishFolders {
		t.Errorf("German: %s\nEnglish: %s", places(testFolders), places(folders))
	}
	for i, f := range folders {
		g := testFolders[i]
		if f.Key != g.Key || f.Icon != g.Icon || f.Color != g.Color {
			t.Errorf("%s is more than named anew: %+v", g.Key, f)
		}
		// the search and the sorting tell such a folder by the beginning of its name (search.IsSpamFolder)
		if g.NotJunk != nil && (len(f.NotJunk) != 1 || !strings.HasPrefix(f.NotJunk[0], "Spam ") || slices.Equal(f.NotJunk, g.NotJunk)) {
			t.Errorf("%s beside the provider's own spam folder: %v", f.Key, f.NotJunk)
		}
		if g.Usual != nil && !slices.Contains(f.Usual, g.Path[len(g.Path)-1]) {
			t.Errorf("%s: the folder of a German installation would not be suggested: %v", f.Key, f.Usual)
		}
	}
	if back := must(named(english[FoldersFile], german[FoldersFile], lang.German)); !bytes.Equal(back, german[FoldersFile]) {
		t.Errorf("not the German file again:\n%s", back)
	}
}

// A new installation has the names of its language from the first version on. Only folders.json differs, and in German nothing does.
func TestCreateNames(t *testing.T) {
	general := must(readFolder(repoRules)).clean()
	for l, want := range map[lang.Language]string{lang.German: germanFolders, lang.English: englishFolders} {
		h := newIn(t, l)
		if h.places() != want || h.titles() != firstTitle || h.edits() != "" {
			t.Errorf("%s: %s, versions %s, edited %q", l, h.places(), h.titles(), h.edits())
		}
		for n, b := range must(readSet(os.DirFS(h.file("")))) {
			if same := bytes.Equal(b, general[n]); same != (n != FoldersFile || l == lang.German) {
				t.Errorf("%s: %s as in the general rules: %v", l, n, same)
			}
		}

		// another language afterwards says nothing about the folders
		lang.Set(map[lang.Language]lang.Language{lang.German: lang.English, lang.English: lang.German}[l])
		h.create(false)
		if h.places() != want || h.titles() != firstTitle {
			t.Errorf("%s, then the other language: %s, versions %s", l, h.places(), h.titles())
		}
	}

	// one that gets its rule folder only now has sorted by the German names
	speak(t, lang.English)
	old := home{t, t.TempDir(), repoRules}
	if old.places() != germanFolders {
		t.Errorf("without a rule folder: %s", old.places())
	}
	old.create(true)
	if old.places() != germanFolders {
		t.Errorf("an older installation: %s", old.places())
	}
}

// Before anything is sorted, the first page of the setup can still change the language, and the names with it.
func TestNameFolders(t *testing.T) {
	h := newIn(t, lang.German)
	german := h.read(FoldersFile)
	for _, step := range []struct {
		to     lang.Language
		want   string
		titles string
	}{
		{lang.German, germanFolders, firstTitle},
		{lang.English, englishFolders, englishTitle + " | " + firstTitle},
		{lang.English, englishFolders, englishTitle + " | " + firstTitle},
		{lang.German, germanFolders, germanTitle + " | " + englishTitle + " | " + firstTitle},
	} {
		if err := h.rules().NameFolders(step.to); err != nil {
			t.Fatal(err)
		}
		if h.places() != step.want || h.titles() != step.titles || h.edits() != "" {
			t.Errorf("%s: %s, versions %s, edited %q", step.to, h.places(), h.titles(), h.edits())
		}
	}
	if h.read(FoldersFile) != german {
		t.Error("the German file is not as it was")
	}

	// once the rules are the user's, the names are too
	must(h.rules().SetGroups(map[string]bool{"spam": true}))
	if err := h.rules().NameFolders(lang.English); err != nil || h.places() != germanFolders {
		t.Errorf("after a change of the rules: %s %v", h.places(), err)
	}
}

// The instructions for the user and their agents are in the language of the installation, and change with it like the names.
func TestInstructions(t *testing.T) {
	check := func(h home, l lang.Language) {
		t.Helper()
		guide, other, words := GuideFile, EnglishGuideFile, "Vor jeder Änderung"
		if l == lang.English {
			guide, other, words = EnglishGuideFile, GuideFile, "before any change"
		}
		if h.read(guide) != string(clean(must(fs.ReadFile(repoRules, guide)))) || h.read(other) != "" {
			t.Errorf("%s: not just %s", l, guide)
		}
		for _, n := range []string{"CLAUDE.md", "AGENTS.md"} {
			if s := h.read(n); !strings.Contains(s, words) || !strings.Contains(s, "`"+guide+"`") {
				t.Errorf("%s: %s says %q", l, n, s)
			}
		}
		if h.edits() != "" {
			t.Errorf("%s: edited %q", l, h.edits())
		}
	}
	for _, l := range []lang.Language{lang.German, lang.English} {
		h := newIn(t, l)
		check(h, l)
		for _, to := range []lang.Language{lang.English, lang.German, lang.English} {
			if err := h.rules().NameFolders(to); err != nil {
				t.Fatal(err)
			}
			check(h, to)
		}
	}

	// what the user made of one stays
	h := newIn(t, lang.German)
	h.write("CLAUDE.md", "my own")
	if err := h.rules().NameFolders(lang.English); err != nil {
		t.Fatal(err)
	}
	if h.read("CLAUDE.md") != "my own" || h.read(EnglishGuideFile) == "" || h.read(GuideFile) != "" {
		t.Errorf("CLAUDE.md %q", h.read("CLAUDE.md"))
	}
}

// Beginning with the supplied rules again keeps to the names the installation has, whatever the interface speaks now.
func TestDraftSuppliedNames(t *testing.T) {
	for l, want := range map[lang.Language]string{lang.German: germanFolders, lang.English: englishFolders} {
		speak(t, l)
		small := builtIn() // the folders of the general rules, but few rules: that is quicker
		small[FoldersFile].Data = must(fs.ReadFile(repoRules, FoldersFile))
		h := home{t, t.TempDir(), small}
		must(CreateFor(true, h.dir, h.set, nil))
		lang.Set(map[lang.Language]lang.Language{lang.German: lang.English, lang.English: lang.German}[l])
		must(h.rules().ApplyFolder(FolderEdit{Do: NewFolder, Name: "Töpferhof", Icon: "ordner", Color: "rot", Group: "newsletter"}, ""))

		// a newer Mail-Tools knows a folder more, with a rule
		set := must(readFolder(small)).clean()
		set[FoldersFile] = Format(mustParse(strings.NewReplacer(
			`{ "key": "server",`, `{ "key": "neu", "path": ["Geld und Verträge", "Rechnungen"], "icon": "beleg", "color": "gruen" }, { "key": "server",`,
			`"folders": ["geld"]`, `"folders": ["geld", "neu"]`).Replace(string(set[FoldersFile]))))
		set["common/99-neu.json"] = []byte("{\n  \"$schema\": \"../rules.schema.json\",\n  \"rules\": [{ \"id\": \"neu\", \"folder\": \"neu\", \"when\": { \"from\": \"neu.example\" } }]\n}\n")
		h.set = fs.FS(set)

		d, err := h.rules().ForDraftSupplied()
		if err != nil {
			t.Fatal(l, err)
		}
		folders := must(ParseFolders(d.Files[FoldersFile]))
		for _, name := range append(strings.Split(want, ", "), "Töpferhof", map[lang.Language]string{lang.German: "Geld und Verträge / Rechnungen", lang.English: "Money and contracts / Invoices"}[l]) {
			if !slices.ContainsFunc(folders, func(f Folder) bool { return f.Name() == name }) {
				t.Errorf("%s: no folder %s in %s", l, name, places(folders))
			}
		}
		if n := len(folders.Places()); n != 9 {
			t.Errorf("%s: %d folders: %s", l, n, places(folders))
		}
	}
}

func TestLanguageOfFolders(t *testing.T) {
	const spam = `"folders": [{ "key": "spamWerbung", "path": ["Spam"], "icon": "gesperrt", "color": "grau" }]`
	for language, want := range map[string]string{"": "Unbestätigt", `"language": "de",`: "Unbestätigt", `"language": "en",`: "Unconfirmed"} {
		f, err := ParseFolders([]byte(`{ ` + language + spam + ` }`))
		if err != nil || f.Unconfirmed().Name() != want {
			t.Errorf("%s: %s %v", language, f.Unconfirmed().Name(), err)
		}
	}
	for _, l := range []string{`"fr"`, `1`, `null`} {
		if _, err := ParseFolders([]byte(`{ "language": ` + l + `, ` + spam + ` }`)); err == nil || !strings.Contains(err.Error(), `"language" ist`) {
			t.Errorf("%s: %v", l, err)
		}
	}
}
