package rules

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

const groupFolders = `"folders": [
	{ "key": "lesen", "path": ["Lesen"], "icon": "buch", "color": "tuerkis" },
	{ "key": "dev", "path": ["Technik"], "icon": "code", "color": "blau" },
	{ "key": "spamWerbung", "path": ["Spam"], "icon": "gesperrt", "color": "grau" }
]`

// groupSource: a set with two groups, the second suggested as off, and a place for the choice.
func groupSource(t *testing.T) Source {
	t.Helper()
	dir := t.TempDir()
	return Source{Own: filepath.Join(dir, OwnFileName), Choice: filepath.Join(dir, ChoiceFileName), FS: fstest.MapFS{
		FoldersFile: {Data: []byte(`{ ` + groupFolders + `, "groups": [
			{ "key": "post", "name": "Post", "text": "x", "folders": ["lesen", "dev"] },
			{ "key": "spam", "name": "Spam", "text": "x", "folders": ["spamWerbung"], "on": false }
		] }`)},
		"common/10-test.json": {Data: []byte(`{ "rules": [
			{ "id": "falsch", "folder": "spamWerbung", "when": { "from": "bank@fake" } },
			{ "id": "bank", "folder": "lesen", "when": { "from": "bank" } }
		] }`)},
	}}
}

func offRules(t *testing.T, s Source) string {
	t.Helper()
	rs, err := s.Load("")
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, r := range rs {
		if r.Off {
			out = append(out, r.ID+"="+r.Group)
		}
	}
	return strings.Join(out, " ")
}

// Off as the rules suggest until somebody chooses; the choice stays and holds for every group.
func TestGroupChoice(t *testing.T) {
	s := groupSource(t)
	if got := offRules(t, s); got != "falsch=Spam" {
		t.Fatalf("as suggested: %q", got)
	}
	// A rule that is off still matches, so its mails do not slide to the next one
	rs, _ := s.Load("")
	if r := Classify(rs, &Message{From: "Bank <bank@fake.example>"}, "INBOX"); r == nil || r.ID != "falsch" || !r.Off {
		t.Errorf("match: %+v", r)
	}
	if f := FoldersOf(rs); len(f) != 1 || f[0].Key != "lesen" { // a folder nothing goes to need not be found on the server
		t.Errorf("folders in use: %+v", f)
	}

	g, err := s.SetGroups(map[string]bool{"post": false})
	if err != nil || len(g) != 3 || g[0].On || g[1].On || !g[2].On {
		t.Fatalf("switched off: %+v %v", g, err)
	}
	if got := offRules(t, s); got != "falsch=Spam bank=Post" {
		t.Errorf("both off: %q", got)
	}
	if _, err := s.SetGroups(map[string]bool{"post": true, "spam": true}); err != nil || offRules(t, s) != "" {
		t.Errorf("both on: %q %v", offRules(t, s), err)
	}
	if off, err := s.OffFolders(); err != nil || off != nil {
		t.Errorf("folders off: %v %v", off, err)
	}
	var in *InputError
	if _, err := s.SetGroups(map[string]bool{"nichts": true}); !errors.As(err, &in) {
		t.Errorf("unknown group: %v", err)
	}

	// Own rules belong to no group
	s.SetGroups(map[string]bool{"post": false})
	save(t, s, "", OwnRule{Folder: "lesen", Conditions: from("bank")})
	rs, _ = s.Load("")
	if r := Classify(rs, &Message{From: "Bank <x@bank.example>"}, "INBOX"); r == nil || !r.Own || r.Off {
		t.Errorf("own rule into the folder of a group that is off: %+v", r)
	}
}

// The switch for new senders: a choice from before it was there says yes. It is no group, so it changes no rule and no fingerprint, and
// a set without groups has it too.
func TestSetsNewAside(t *testing.T) {
	grouped, plain := groupSource(t), Source{FS: testRepo, Choice: filepath.Join(t.TempDir(), ChoiceFileName)}
	for _, s := range []Source{grouped, plain} {
		for _, c := range []struct {
			file string
			want bool
		}{
			{"", true},
			{`{ "groups": {} }`, true},
			{`{ "groups": { "spam": false } }`, true},
			{`{ "groups": { "neueAbsender": true } }`, true},
			{`{ "groups": { "neueAbsender": false } }`, false},
		} {
			os.Remove(s.Choice)
			if c.file != "" {
				os.WriteFile(s.Choice, []byte(c.file), 0o644)
			}
			if got, err := s.SetsNewAside(); err != nil || got != c.want {
				t.Errorf("%q: %v %v", c.file, got, err)
			}
		}
		os.WriteFile(s.Choice, []byte(`{ "groups": { "neueAbsender": "nein" } }`), 0o644)
		if _, err := s.SetsNewAside(); err == nil {
			t.Error("a choice that says neither yes nor no")
		}
		os.Remove(s.Choice)

		off, _ := s.OffFolders()
		g, err := s.SetGroups(map[string]bool{NewSendersKey: false})
		if err != nil || g[len(g)-1].Key != NewSendersKey || g[len(g)-1].On {
			t.Fatalf("switched off: %+v %v", g, err)
		}
		if got, err := s.SetsNewAside(); err != nil || got {
			t.Errorf("after switching it off: %v %v", got, err)
		}
		if after, _ := s.OffFolders(); strings.Join(after, " ") != strings.Join(off, " ") {
			t.Errorf("folders off: %v, before %v", after, off)
		}
	}
	// Switching a group of an older choice writes down that new senders are set aside, as they were
	os.WriteFile(grouped.Choice, []byte(`{ "groups": { "spam": true } }`), 0o644)
	if _, err := grouped.SetGroups(map[string]bool{"spam": false}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(grouped.Choice); !strings.Contains(string(b), `"neueAbsender": true`) {
		t.Errorf("written: %s", b)
	}
}

// A choice that cannot be read stops everything and is never overwritten; a set without groups does not even look at it.
func TestGroupChoiceBroken(t *testing.T) {
	s, plain := groupSource(t), Source{FS: testRepo}
	plain.Choice = s.Choice
	for _, content := range []string{"", "{", "[]", "{}", `{ "groups": [] }`, `{ "groups": { "spam": "nein" } }`} {
		os.WriteFile(s.Choice, []byte(content), 0o644)
		if _, err := s.Load(""); err == nil || !strings.Contains(err.Error(), s.Choice) {
			t.Errorf("%q: load: %v", content, err)
		}
		if _, err := s.SetGroups(map[string]bool{"spam": true}); err == nil {
			t.Errorf("%q: overwritten", content)
		}
		if b, _ := os.ReadFile(s.Choice); string(b) != content {
			t.Errorf("%q became %q", content, b)
		}
		if got := offRules(t, plain); got != "" {
			t.Errorf("%q: without groups: %s", content, got)
		}
		if g, err := plain.Groups(); g != nil || err != nil {
			t.Errorf("%q: without groups: %v %v", content, g, err)
		}
	}
	os.WriteFile(s.Choice, []byte("\ufeff"+`{ "groups": { "spam": true, "frueher": false } }`), 0o644) // a group of another version of the rules
	if got := offRules(t, s); got != "" {
		t.Errorf("chosen by hand: %q", got)
	}
	if _, err := plain.SetGroups(map[string]bool{"spam": true}); err == nil {
		t.Error("switched a group the set does not have")
	}
}

func TestParseGroups(t *testing.T) {
	group := func(key, folders string) string {
		return fmt.Sprintf(`{ "key": %q, "name": "N", "text": "T", "folders": [%s] }`, key, folders)
	}
	all := group("a", `"lesen", "dev", "spamWerbung"`)
	for _, c := range []struct{ list, want string }{
		{``, "keine nicht leere Liste"},
		{group("a", `"lesen", "dev"`), `"spamWerbung" gehoert zu keiner Gruppe`},
		{all + `, ` + group("b", `"dev"`), `"dev" gehoert schon zu "a"`},
		{all + `, ` + group("a", `"dev"`), `Gruppe "a" gibt es doppelt`},
		{group("a", `"x"`), `den Ordner "x" gibt es nicht`},
		{group("a", ``), `"folders" fehlt`},
		{group("A b", `"dev"`), `"key" aus`},
		{`{ "key": "a", "text": "T", "folders": ["dev"] }`, `"name" und "text" fehlen`},
		{`{ "key": "a", "name": "N", "text": "T", "folders": ["dev"], "on": 1 }`, `true oder false`},
		{`{ "key": "a", "name": "N", "text": "T", "ordner": ["dev"] }`, `unbekannter Schluessel "ordner"`},
	} {
		if _, err := ParseFolders([]byte(`{ ` + groupFolders + `, "groups": [` + c.list + `] }`)); err == nil || !strings.HasPrefix(err.Error(), "folders.json: ") || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", c.want, err)
		}
	}
	// The folder for unconfirmed senders needs no group, whether the set names it or the program adds it: no rule leads there
	named := strings.TrimSuffix(groupFolders, "]") + `, { "key": "unbestaetigt", "path": ["Fremde"], "icon": "schild", "color": "gelb" }]`
	for _, folders := range []string{groupFolders, named} {
		if f, err := ParseFolders([]byte(`{ ` + folders + `, "groups": [` + all + `] }`)); err != nil || len(f) != 4 {
			t.Errorf("%d folders, %v", len(f), err)
		}
	}
}

// The general rules: five groups, every rule in one of them, only spam off at first.
func TestGroupsOfRepository(t *testing.T) {
	s := Source{FS: repoRules}
	groups, err := s.Groups()
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, g := range groups {
		got = append(got, fmt.Sprintf("%s=%v", g.Key, g.On))
	}
	if want := "newsletter=true bestellungen=true geld=true benachrichtigungen=true spam=false"; strings.Join(got, " ") != want {
		t.Errorf("groups: %s", got)
	}
	rs, err := s.Load("")
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rs {
		if r.Waits() { // sorts into no folder, so there is no group to switch it off with
			if r.Group != "" || r.Off {
				t.Errorf("%s waits: group %q, off %v", r.ID, r.Group, r.Off)
			}
			continue
		}
		if r.Group == "" || r.Off != (r.Group == "Spam und Betrug") {
			t.Errorf("%s: group %q, off %v", r.ID, r.Group, r.Off)
		}
	}
}
