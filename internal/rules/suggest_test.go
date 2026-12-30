package rules

import (
	"strings"
	"testing"
)

// "suggest" is kept through saving, reading and changing a rule, own or in a file, and goes when the rule is saved without it.
func TestSuggest(t *testing.T) {
	s := ownSource(t)
	o := OwnRule{Folder: "lesen", Suggest: true, Conditions: from("club@verein.example")}
	r := save(t, s, "", o)
	stored := func() *Rule {
		t.Helper()
		rs, err := s.AllOwn()
		if err != nil || len(rs) != 1 {
			t.Fatalf("own rules: %s %v", ids(rs), err)
		}
		return rs[0]
	}
	if got := stored(); !got.Suggest || !View([]*Rule{got})[0].Suggest {
		t.Errorf("saved: %+v", got)
	}
	o.Suggest = false
	if save(t, s, r.ID, o); stored().Suggest {
		t.Error("switched off, and it still only suggests")
	}
	// In the inbox there is nothing to suggest
	o.Suggest, o.Folder = true, InboxKey
	if save(t, s, r.ID, o); stored().Suggest {
		t.Error("a rule for the inbox suggests")
	}

	for src, want := range map[string]string{
		`{ "id": "a", "folder": "lesen", "suggest": "yes", "when": { "from": "x" } }`: `"suggest" ist true oder false`,
		`{ "id": "a", "folder": "lesen", "suggest": false, "when": { "from": "x" } }`: "",
		`{ "id": "a", "folder": "lesen", "suggest": true, "when": { "from": "x" } }`:  "",
	} {
		_, err := CompileFile(parse(t, `{ "rules": [`+src+`] }`), "common/99-test.json", testFolders)
		if (err == nil) != (want == "") || err != nil && !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", src, err)
		}
	}
}

// The simple dialog changes it in a file of the rule folder too.
func TestSuggestInFile(t *testing.T) {
	t.Parallel()
	h := newHome(t)
	must(h.rules().TakeOver(""))
	o := own("lesen", "shop.example")
	o.Suggest = true
	h.apply(RuleEdit{At: shop, ID: "shop", Do: SetSimple, Rule: o})
	if s := h.read(shop); !strings.Contains(s, `"suggest": true`) {
		t.Errorf("on: %s", s)
	}
	o.Suggest = false
	h.apply(RuleEdit{At: shop, ID: "shop", Do: SetSimple, Rule: o})
	if s := h.read(shop); strings.Contains(s, "suggest") {
		t.Errorf("off: %s", s)
	}
}
