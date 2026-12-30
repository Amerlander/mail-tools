package rules

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"mail-tools/internal/jsonx"
	"mail-tools/internal/lang"
)

// Checking a whole set of rules, a folder like rules/ in the repository. The tests do this with the general rules, folder.go before a
// change applies, and „mail-tools rules“ and cmd/rules with any folder.

// CasesFile holds real or invented mails with the folder they belong into. Nothing is sorted by it.
const CasesFile = "fixtures.json"

// Case is one of these mails.
type Case struct {
	Account string            `json:"account"` // whose rules apply; without it the one account with rules, else the common ones
	From    string            `json:"from"`
	To      string            `json:"to"`
	Subject string            `json:"subject"`
	Headers map[string]string `json:"headers"`
	Origin  string            `json:"origin"` // what is known about the sender, for rules with "origin"
	Age     string            `json:"age"`    // how long ago it arrived ("14m"), for rules with "youngerThan"; without it they do not match
	Dated   string            `json:"dated"`  // how far its date is off from the delivery ("+3d" after it, "-30d" before), for rules with "datedAhead" and "datedBack"; without it it fits
	Read    bool              `json:"read"`   // the owner has read it, for rules with "read"; without it the mail is new
	Body    *string           `json:"body"`   // excerpt, for content rules, links as „[text](address)“; with it both passes run, without it only the first
	Expect  *string           `json:"expect"` // key of the folder; null: it stays in the inbox, no rule may move it
}

// Message is the mail as the rules see it, for all cases of the same day.
func (c Case) Message() *Message {
	h := c.Headers
	if h == nil {
		h = map[string]string{}
	}
	m := &Message{From: c.From, To: c.To, Subject: c.Subject, Date: time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC), Headers: h, Origin: c.Origin, Unread: !c.Read}
	if age, ok := parseAge(c.Age); ok {
		m.Now, m.Arrived = m.Date, m.Date.Add(-age)
	}
	m.Ahead, m.Back, _ = ParseDated(c.Dated)
	if c.Body != nil {
		m.Excerpt(*c.Body)
	}
	return m
}

// OnlyAccount: the account whose rules are meant when nobody says which: the only one that has any, else empty.
func (s Source) OnlyAccount() (string, error) {
	accounts, err := s.Accounts()
	if err != nil || len(accounts) != 1 {
		return "", err
	}
	return accounts[0], nil
}

// Report is what is wrong with a set of rules.
type Report struct {
	Cases    int          // how many there are
	Problems []error      // it cannot be used like this
	Failed   []FailedCase // it can, but these mails go elsewhere than expected
	Style    []error      // only the house style (Format)
}

// FailedCase is a case that does not go where it should.
type FailedCase struct {
	Case
	Index int   // in the file
	Rule  *Rule // the one that takes the mail; nil: none
	err   error
}

// Check says everything that is wrong with the set of rules in fsys, as errors. n is the number of cases.
func Check(fsys, general, ui fs.FS) (n int, problems []error) {
	r := Inspect(fsys, general, ui)
	problems = append(r.Problems, r.Style...)
	for _, f := range r.Failed {
		problems = append(problems, fmt.Errorf("%s: %s | %s: %w", CasesFile, f.From, f.Subject, f.err))
	}
	return r.Cases, problems
}

// Inspect looks at the set of rules in fsys: whether it loads for every account, the own rules and the choice of groups if they are in
// it, the house style, the cases, and with ui (packages/ui/public) also whether the interface knows icon and colour of the
// folders. general: the rules built in (Source.General).
//
// The cases say what the rule files do. The own rules are left out: whoever wants a mail elsewhere has not broken a rule. Rules that are
// switched off are no break either: a case also passes if it does with all of them on, so it waits there until its rule is on again.
func Inspect(fsys, general, ui fs.FS) (r Report) {
	add := func(err error) { r.Problems = append(r.Problems, err) }
	raw, err := readFolder(fsys)
	if err != nil {
		add(err)
		return r
	}
	for _, name := range slices.Sorted(maps.Keys(raw)) {
		if err := readable(name, raw[name]); err != nil {
			add(err)
		}
	}
	if r.Problems != nil {
		return r // loading would only repeat the first of them
	}
	files := raw.clean()
	s := Source{FS: files, General: general}
	folders, err := s.Folders()
	if err != nil {
		add(err)
		return r
	}
	if ui != nil {
		if err := folders.checkLook(ui); err != nil {
			add(err)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(files)) {
		if name == CasesFile {
			continue // written by hand, a line per mail
		}
		if err := checkStyle(name, files[name]); err != nil {
			r.Style = append(r.Style, err)
		}
	}
	own := s
	own.beside, own.Own, own.Choice = files, OwnFileName, ChoiceFileName
	if _, err := own.AllOwn(); err != nil {
		add(err)
	}
	if _, err := own.Switches(); err != nil {
		add(err)
	}
	accounts, err := s.Accounts()
	if err != nil {
		add(err)
		return r
	}
	loaded, enabled := map[string][]*Rule{}, map[string][]*Rule{} // all, and without those that are switched off
	for _, a := range append([]string{""}, accounts...) {
		if loaded[a], err = s.LoadAll(a); err != nil {
			add(err) // the cases would only repeat it
			return r
		}
		enabled[a] = Enabled(loaded[a])
	}
	if len(loaded[""]) == 0 {
		add(lang.Error("common/ hat keine Regeln"))
	}

	if files[CasesFile] == nil {
		return r
	}
	var cases []Case
	if err := json.Unmarshal(files[CasesFile], &cases); err != nil {
		add(fmt.Errorf("%s: %v", CasesFile, err))
		return r
	}
	r.Cases = len(cases)
	usual, _ := s.OnlyAccount()
	ask := newCaseCheck()
	for i, c := range cases {
		account := c.Account
		if account == "" {
			account = usual
		}
		if loaded[account] == nil {
			account = "" // an account without rules of its own
		}
		if c.Origin != "" && !contains(Origins, c.Origin) {
			add(lang.Errorf("%s: %s | %s: \"origin\" ist eines von %s", CasesFile, c.From, c.Subject, strings.Join(Origins, ", ")))
			continue
		}
		if _, ok := parseAge(c.Age); c.Age != "" && !ok {
			add(lang.Errorf("%s: %s | %s: \"age\" ist ein Alter wie 14m, 23h oder 2d", CasesFile, c.From, c.Subject))
			continue
		}
		if _, _, err := ParseDated(c.Dated); c.Dated != "" && err != nil {
			add(lang.Errorf("%s: %s | %s: \"dated\" ist eine Abweichung wie +3d oder -30d", CasesFile, c.From, c.Subject))
			continue
		}
		got, err := ask.check(c, enabled[account])
		if err != nil && len(enabled[account]) < len(loaded[account]) {
			if _, all := ask.check(c, loaded[account]); all == nil {
				continue
			}
		}
		if err != nil {
			r.Failed = append(r.Failed, FailedCase{c, i, got, err})
		}
	}
	return r
}

// readable: the file is text in UTF-8 and JSON, else in which line it stops being so.
func readable(name string, raw []byte) error {
	if !utf8.Valid(raw) {
		return lang.Errorf("%s ist nicht als UTF-8 gespeichert", name)
	}
	var x any
	var at *json.SyntaxError
	if err := json.Unmarshal(clean(raw), &x); errors.As(err, &at) {
		before := clean(raw)[:min(int(at.Offset), len(clean(raw)))]
		return lang.Errorf("%s, Zeile %d: kein gültiges JSON. Oft fehlt dort oder kurz davor ein Komma, ein Anführungszeichen oder eine Klammer, oder etwas davon steht zu viel da", name, 1+bytes.Count(bytes.TrimRight(before, "\n"), []byte("\n")))
	}
	return nil
}

// casesEdit makes the cases of adapt expect what the rules do now and takes out those of drop.
func casesEdit(adapt, drop []FailedCase) fileEdit {
	return editCases(func(c Case, x *jsonx.Object) *jsonx.Object {
		is := func(f FailedCase) bool { return reflect.DeepEqual(f.Case, c) }
		if slices.ContainsFunc(drop, is) {
			return nil
		}
		i := slices.IndexFunc(adapt, is)
		if i < 0 {
			return x
		}
		f := adapt[i]
		if f.Rule == nil || f.Rule.Stays() {
			return x.Set("expect", nil)
		}
		if !f.Rule.UsesBody() {
			x.Delete("body") // it is there to test a content rule, and none is asked any more
		}
		return x.Set("expect", f.Rule.Folder)
	})
}

// editCases changes single cases, by the object that stands in the file (nil: the case goes). All the others keep their text and
// their lines, because this file is often written by hand, a line per mail.
func editCases(change func(Case, *jsonx.Object) *jsonx.Object) fileEdit {
	return func(raw []byte) ([]byte, error) {
		if raw == nil {
			return nil, nil
		}
		list, head, tail, err := splitCases(raw)
		if err != nil {
			return nil, err
		}
		var kept []casePart
		for _, p := range list {
			var c Case
			if err := json.Unmarshal(p.text, &c); err != nil {
				return nil, fmt.Errorf("%s: %v", CasesFile, err)
			}
			was := flat(p.v)
			if p.v = change(c, p.v); p.v == nil {
				continue
			}
			switch {
			case flat(p.v) == was:
			case bytes.IndexByte(p.text, '\n') < 0:
				p.text = []byte(flat(p.v))
			default:
				var b bytes.Buffer
				writeBroken(&b, p.v, "  ", nil)
				p.text = b.Bytes()
			}
			kept = append(kept, p)
		}
		return joinCases(raw, head, kept, tail), nil
	}
}

// casePart is a case as it stands in the file.
type casePart struct {
	before []byte // the comma and the space
	text   []byte
	v      *jsonx.Object
}

// splitCases takes the file apart: what comes before the first case, the cases, the rest.
func splitCases(raw []byte) (list []casePart, head, tail []byte, err error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if t, err := dec.Token(); err != nil || t != json.Delim('[') {
		return nil, nil, nil, lang.Errorf("%s: erwartet eine Liste von Fällen", CasesFile)
	}
	done := int(dec.InputOffset())
	head = raw[:done]
	for dec.More() {
		var one json.RawMessage
		if err := dec.Decode(&one); err != nil {
			return nil, nil, nil, err
		}
		end := int(dec.InputOffset())
		v, err := jsonx.Parse(one)
		if err != nil {
			return nil, nil, nil, err
		}
		x, ok := v.(*jsonx.Object)
		if !ok {
			return nil, nil, nil, lang.Errorf("%s: jeder Fall ist ein Objekt", CasesFile)
		}
		list = append(list, casePart{raw[done : end-len(one)], one, x})
		done = end
	}
	return list, head, raw[done:], nil
}

// joinCases puts it together again, in the house style if raw, the file it was, had that.
func joinCases(raw, head []byte, list []casePart, tail []byte) []byte {
	if checkStyle(CasesFile, raw) == nil {
		all := []any{}
		for _, p := range list {
			all = append(all, p.v)
		}
		return Format(all)
	}
	out := bytes.NewBuffer(bytes.Clone(head))
	for i, p := range list {
		if comma := bytes.IndexByte(p.before, ',') >= 0; i == 0 && comma {
			p.before = bytes.Replace(p.before, []byte(","), nil, 1)
		} else if i > 0 && !comma {
			out.WriteByte(',')
		}
		out.Write(p.before)
		out.Write(p.text)
	}
	out.Write(tail)
	return out.Bytes()
}

// checkStyle: the file stands as Format writes it.
func checkStyle(name string, raw []byte) error {
	raw = bytes.ReplaceAll(raw, []byte("\r\n"), []byte("\n")) // git with autocrlf
	data, err := jsonx.Parse(raw)
	if err != nil {
		return nil // loading says so
	}
	want, got := strings.Split(string(Format(data)), "\n"), strings.Split(string(raw), "\n")
	for i := range max(len(want), len(got)) {
		if i >= len(want) || i >= len(got) || want[i] != got[i] {
			return lang.Errorf("%s steht nicht im Hausformat (rules.Format), erste Abweichung in Zeile %d", name, i+1)
		}
	}
	return nil
}

// checkLook: the interface has the icon and the colour of every folder, and subfolders have the colour of their top folder.
func (f Folders) checkLook(ui fs.FS) error {
	icons, err := fs.ReadFile(ui, "symbole.js")
	if err != nil {
		return err
	}
	css, err := fs.ReadFile(ui, "style.css")
	if err != nil {
		return err
	}
	color := map[string]string{} // top folder -> colour
	for _, x := range f {
		if !bytes.Contains(icons, []byte("\n  "+x.Icon+": ")) {
			return lang.Errorf("%s: das Symbol \"%s\" von \"%s\" gibt es nicht (symbole.js)", FoldersFile, x.Icon, x.Key)
		}
		if bytes.Count(css, []byte("--f-"+x.Color+": ")) != 2 || !bytes.Contains(css, []byte(".f-"+x.Color+" ")) { // light and dark
			return lang.Errorf("%s: die Farbe \"%s\" von \"%s\" gibt es nicht (style.css)", FoldersFile, x.Color, x.Key)
		}
		if c, ok := color[x.Path[0]]; ok && c != x.Color {
			return lang.Errorf("%s: \"%s\" ist %s, \"%s\" sonst aber %s", FoldersFile, x.Key, x.Color, path.Join(x.Path[0]), c)
		}
		color[x.Path[0]] = x.Color
	}
	return nil
}

// String: the mail and what is wrong with it, in one line.
func (f FailedCase) String() string { return fmt.Sprintf("%s | %s: %v", f.From, f.Subject, f.err) }
