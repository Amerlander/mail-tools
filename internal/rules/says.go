package rules

import (
	"cmp"
	"strings"

	"mail-tools/internal/jsonx"
	"mail-tools/internal/lang"
)

// What a rule says about a mail it matches, in a short sentence for whoever reads the mail: „Im Namen steht eine bekannte Marke, die Adresse
// gehört aber nicht zu ihr“. The label (label.go) names what a rule looks for, and that says nothing about the suspicion where it is a
// pattern. Optional: "says": "…", or in both languages "says": { "de": "…", "en": "…" }. It stands in the rule and not in the catalog
// (internal/lang), because a rule folder keeps the sentence of its time, which a later catalog would not know any more.

// Says is that sentence, empty if the rule has none.
type Says struct{ de, en string }

func (s Says) String() string {
	if lang.Current() == lang.English {
		return s.en
	}
	return s.de
}

// says reads it. One in a single language is said in both.
func (c *compiler) says(ro *jsonx.Object, at string) Says {
	v, has := ro.Get("says")
	if !has {
		return Says{}
	}
	var s Says
	switch x := v.(type) {
	case string:
		s = Says{x, x}
	case *jsonx.Object:
		if x != nil {
			c.onlyKeys(x, []string{"de", "en"}, at+", says")
			s = Says{c.text(x, "de", at+", says"), c.text(x, "en", at+", says")}
		}
	}
	if strings.TrimSpace(s.de) == "" || strings.TrimSpace(s.en) == "" {
		c.fail(at, lang.T(`"says" ist ein Satz oder { "de": "…", "en": "…" } mit einem in jeder Sprache`))
	}
	return s
}

// OnMail: how the rule is named beside a mail it matches, by what it says or else by its label.
func (r *Rule) OnMail() string { return cmp.Or(r.Says.String(), r.Label()) }
