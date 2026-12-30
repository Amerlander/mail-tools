package rules

import (
	"os"
	"strings"
	"testing"

	"mail-tools/internal/lang"
)

// A rule may say what stands out about a mail, in one text or in both languages; without that it is named by its label.
func TestSays(t *testing.T) {
	t.Cleanup(func() { lang.Set(lang.German) })
	folders := must(Source{FS: os.DirFS("../../rules")}.Folders())
	rule := func(says string) (*Rule, error) {
		rs, err := compileFile(mustParse(`{ "rules": [{ "id": "x", "folder": "dev", `+says+`"when": { "from": "a.example" } }] }`), "common/x.json", folders, nil, nil, false)
		if err != nil {
			return nil, err
		}
		return rs[0], nil
	}
	for says, want := range map[string][2]string{
		``:                     {"Absender „a.example“", "Sender “a.example”"},
		`"says": "Ein Satz", `: {"Ein Satz", "Ein Satz"},
		`"says": { "de": "Ein Satz", "en": "A sentence" }, `: {"Ein Satz", "A sentence"},
	} {
		r, err := rule(says)
		if err != nil {
			t.Errorf("%s: %v", says, err)
			continue
		}
		lang.Set(lang.German)
		de := r.OnMail()
		lang.Set(lang.English)
		if got := [2]string{de, r.OnMail()}; got != want {
			t.Errorf("%s: %q", says, got)
		}
		lang.Set(lang.German)
	}
	for _, says := range []string{`"says": "", `, `"says": 5, `, `"says": null, `, `"says": {}, `, `"says": { "de": "Ein Satz" }, `, `"says": { "de": "Ein Satz", "en": 1 }, `, `"says": { "de": "a", "en": "b", "fr": "c" }, `} {
		if _, err := rule(says); err == nil {
			t.Errorf("%s was taken", says)
		}
	}
}

// Every supplied rule for spam says in both languages what stands out about the mail.
func TestSpamSays(t *testing.T) {
	t.Parallel()
	n := 0
	for _, r := range must(Source{FS: os.DirFS("../../rules")}.LoadAll("")) {
		if !strings.HasPrefix(r.Folder, "spam") {
			continue
		}
		n++
		if r.Says.de == "" || r.Says.de == r.Says.en {
			t.Errorf("%s (%s) does not say in both languages what stands out", r.ID, r.File)
		}
		for _, s := range []string{r.Says.de, r.Says.en} {
			if len([]rune(s)) > 120 || strings.HasSuffix(s, ".") {
				t.Errorf("%s: one short sentence without a full stop: %q", r.ID, s)
			}
		}
	}
	if n < 40 {
		t.Errorf("only %d rules for spam", n)
	}
}

// The dialog does not show the sentence, so one about conditions that are no longer there goes; with another folder alone it stays.
func TestSaysWithNewCondition(t *testing.T) {
	t.Parallel()
	h := newProbe(t)
	h.edit(probe, `"id": "probe-plain", "folder": "dev"`, `"id": "probe-plain", "folder": "dev", "says": "Alter Satz"`)
	if _, err := h.rules().TakeOver(""); err != nil {
		t.Fatal(err)
	}
	h.apply(RuleEdit{At: probe, ID: "probe-plain", Do: SetSimple, Rule: own("lesen", "plain.example")})
	if !strings.Contains(h.read(probe), "Alter Satz") {
		t.Error("another folder: the sentence is gone")
	}
	h.apply(RuleEdit{At: probe, ID: "probe-plain", Do: SetSimple, Rule: own("lesen", "other.example")})
	if strings.Contains(h.read(probe), "Alter Satz") {
		t.Error("another condition: the sentence is still there")
	}

	s := ownSource(t)
	r := must(s.SaveOwn("", own("dev", "shop.example")))
	raw := string(must(os.ReadFile(s.Own)))
	os.WriteFile(s.Own, []byte(strings.Replace(raw, `"folder": "dev"`, `"folder": "dev", "says": "Alter Satz"`, 1)), 0o644)
	if must(s.SaveOwn(r.ID, own("lesen", "shop.example"))); must(s.AllOwn())[0].OnMail() != "Alter Satz" {
		t.Error("own rule, another folder: the sentence is gone")
	}
	if must(s.SaveOwn(r.ID, own("lesen", "other.example"))); must(s.AllOwn())[0].Says.String() != "" {
		t.Error("own rule, another condition: the sentence is still there")
	}
}
