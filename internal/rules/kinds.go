package rules

import (
	"errors"
	"io/fs"
	"slices"

	"mail-tools/internal/jsonx"
	"mail-tools/internal/lang"
)

// The kinds of mail (invoice, newsletter, …) are data and come with the rules, in kinds.json beside folders.json: how invoices
// look depends on the language and on who gets them. A rule names one with "kind", so that the same sign can count against an
// invoice and mean nothing with a newsletter, and every rule means the same by the word.
//
//	{ "lists": {…}, "kinds": [{ "key": "invoice", "name": "eine Rechnung", "note": "…", "when": {…} }, …] }
//
// The condition is one like in a rule, with the lists of this file, and may name the kinds before it. A mail can be of several
// kinds, or of none. For a set without the file those of the general rules apply, as the program that
// reads it has them.

// KindsFile lies in the rule folder, next to common/.
const KindsFile = "kinds.json"

// Kind is a kind of mail.
type Kind struct {
	Key  string
	Name string // in a sentence of the interface: „die Mail ist eine Rechnung“
	Note string
	When *Cond
}

// ParseKinds reads kinds.json.
func ParseKinds(raw []byte) (kinds []*Kind, err error) {
	data, err := jsonx.Parse(raw)
	if err != nil {
		return nil, lang.Errorf("%s: kein gueltiges JSON (%v)", KindsFile, err)
	}
	c := &compiler{file: KindsFile, resolved: map[string][]Pattern{}, resolving: map[string]bool{}}
	defer func() {
		if r := recover(); r != nil {
			kinds, err = nil, failure(r)
		}
	}()
	o, ok := data.(*jsonx.Object)
	if !ok || o == nil {
		c.fail("", lang.T(`erwartet ein Objekt { "kinds": [...] }`))
	}
	c.onlyKeys(o, []string{"$schema", "about", "lists", "kinds"}, "")
	c.text(o, "about", "")
	c.readLists(o)
	list, ok := get(o, "kinds").([]any)
	if !ok || len(list) == 0 {
		c.fail("", lang.T(`"kinds" fehlt oder ist keine nicht leere Liste`))
	}
	for i, x := range list {
		at := lang.T("Art Nr. %d", i+1)
		e, ok := x.(*jsonx.Object)
		if !ok || e == nil {
			c.fail(at, lang.T("muss ein Objekt sein"))
		}
		k := &Kind{Key: c.text(e, "key", at), Name: lang.Word(c.text(e, "name", at)), Note: c.text(e, "note", at)}
		if k.Key != "" {
			at = lang.T("Art \"%s\"", k.Key)
		}
		c.onlyKeys(e, []string{"key", "name", "note", "when"}, at)
		if !groupKey.MatchString(k.Key) {
			c.fail(at, lang.T(`"key" aus a-z, 0-9 und -`))
		}
		if slices.ContainsFunc(c.kinds, func(x *Kind) bool { return x.Key == k.Key }) {
			c.fail(at, lang.T("gibt es doppelt"))
		}
		if k.Name == "" {
			c.fail(at, lang.T(`"name" fehlt`))
		}
		w, ok := e.Get("when")
		if !ok {
			c.fail(at, lang.T(`"when" fehlt`))
		}
		k.When = c.when(w, at+", when")
		c.kinds = append(c.kinds, k)
	}
	c.checkLists()
	return c.kinds, nil
}

// kindsFile: the text of the file that applies; own: it is the one of the set. nil if there is none at all (tests).
func (s Source) kindsFile() (raw []byte, own bool, err error) {
	if s.err != nil {
		return nil, false, s.err
	}
	raw, err = fs.ReadFile(s.FS, KindsFile)
	if !errors.Is(err, fs.ErrNotExist) {
		return raw, true, err
	}
	if s.General == nil {
		return nil, false, nil
	}
	raw, err = fs.ReadFile(s.General, KindsFile)
	return raw, false, err
}

// Kinds: the kinds of mail that rules can name, those of the set or else the general ones.
func (s Source) Kinds() ([]*Kind, error) {
	raw, own, err := s.kindsFile()
	if err != nil || raw == nil {
		return nil, err
	}
	kinds, err := ParseKinds(raw)
	if err != nil && own && s.Path != "" {
		err = lang.Errorf("Regelordner %s: %w", s.Path, err)
	}
	return kinds, err
}

// KindsText: the file as far as it counts for the fingerprint of the rules of an account, else nil. That of the set always does.
// The general one only if a rule names a kind: otherwise nothing depends on it, and the backup would seem to be sorted by
// other rules with every version of the program that changes it.
func (s Source) KindsText(account string) ([]byte, error) {
	raw, own, err := s.kindsFile()
	raw = schemaAsBefore(KindsFile, raw)
	if err != nil || own || raw == nil {
		return raw, err
	}
	rs, err := s.Load(account)
	if err != nil {
		return nil, err
	}
	if !slices.ContainsFunc(rs, func(r *Rule) bool { return r.When.kinds() != nil }) {
		return nil, nil
	}
	return raw, nil
}
