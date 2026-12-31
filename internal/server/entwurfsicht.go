package server

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"mail-tools/internal/accounts"
	"mail-tools/internal/lang"
	"mail-tools/internal/rules"
	"mail-tools/internal/sorter"
)

// --- The overview of the draft (entwurf.go): every target folder with its mails per account, the rules that lead there and why, the groups that are
// switched off with what they would take, and what the last change made different. All numbers come from the dry run; from the assistant comes only the
// note of a rule. Changing something here changes the draft, and the page then tries it again.

// entwurfZeile is a target folder of the draft. One that has no mail and is as today is left out.
type entwurfZeile struct {
	Key      string         `json:"key"` // one of the place, to change it
	Name     string         `json:"name"`
	Icon     string         `json:"icon"`
	Color    string         `json:"color"`
	New      bool           `json:"new,omitempty"`  // the rules of today have no such folder
	Was      string         `json:"was,omitempty"`  // its name there, if that is another one
	Keep     bool           `json:"keep,omitempty"` // Mail-Tools needs it, so it cannot be taken out
	Accounts []entwurfZiel  `json:"accounts"`
	Rules    []entwurfRegel `json:"rules"` // that are new or changed, or bring a mail that goes elsewhere today
	More     int            `json:"more"`  // others that lead here
}

// entwurfZiel: where the mails of a target go in an account, and how many.
type entwurfZiel struct {
	Account string `json:"account"`
	Folder  string `json:"folder"`
	State   string `json:"state"` // platzDa …
	New     int    `json:"new"`   // as in entwurfKonto
	Other   int    `json:"other"`
	Same    int    `json:"same"`
}

func (z entwurfZiel) alle() int { return z.New + z.Other + z.Same }

type entwurfRegel struct {
	At       string       `json:"at"`
	ID       string       `json:"id"`
	Account  string       `json:"account,omitempty"` // the only one it is for
	Text     string       `json:"text"`              // the rule in words (rules.Rule.Label)
	Sentence []rules.Part `json:"sentence"`
	Note     string       `json:"note,omitempty"`
	What     string       `json:"what,omitempty"` // „neu“, „geändert“, „gelöscht“; empty: as today
	Off      bool         `json:"off,omitempty"`
	N        int          `json:"n"`
}

// entwurfGruppe is a rule group that is off, or was until this draft.
type entwurfGruppe struct {
	Key   string           `json:"key"`
	Name  string           `json:"name"`
	Text  string           `json:"text"`
	On    bool             `json:"on"`
	Was   bool             `json:"was"` // today
	N     int              `json:"n"`   // mails it takes, or would take
	Mails []entwurfTreffer `json:"mails"`

	Unsure bool `json:"unsure,omitempty"` // of the group for spam: nobody can tell yet whom the owner knows (vorabBekannte)
}

type entwurfTreffer struct {
	Account string `json:"account"`
	From    string `json:"from"`
	Subject string `json:"subject"`
	Rule    string `json:"rule"`
	Date    string `json:"date,omitempty"`

	MessageID string `json:"messageId,omitempty"` // names it for mailStelle
}

const gruppeMails = 300 // of a group, for the page

// entwurfRoh: what the dry run found of an account, for the overview.
type entwurfRoh struct {
	name      string
	conf      sorter.Conf
	confHeute sorter.Conf
	regeln    []*rules.Rule // of the draft, those that apply here
	plan      *sorter.Plan
	zahlen    map[string]*entwurfZiel // rule -> its mails
}

func platzKey(places []rules.Place, key string) string {
	for _, p := range places {
		if slices.Contains(p.Keys, key) {
			return p.Keys[0]
		}
	}
	return ""
}

// zielOrt: where a target is on an account.
func zielOrt(list []sorter.FolderInfo, f rules.Folder, conf sorter.Conf) (path, state string) {
	r, err := sorter.ResolveFolders(list, rules.Folders{f}, conf)
	switch {
	case err != nil:
		return "", platzMehrere
	case r.Gone[f.Key] != "":
		return r.Gone[f.Key], platzWeg
	case r.Missing[f.Key] != "":
		return r.Missing[f.Key], platzNeu
	}
	return r.Resolved[f.Key], platzDa
}

// sicht fills the overview of the plan from what was found.
func (x *entwurfPlan) sicht(heute, neu rules.Source, roh []entwurfRoh) error {
	folders, err := neu.Folders()
	if err != nil {
		return err
	}
	vorher, err := heute.Folders()
	if err != nil {
		return err
	}
	alle, err := neu.Every()
	if err != nil {
		return err
	}
	alt, err := heute.Every()
	if err != nil {
		return err
	}
	type key struct{ at, id string }
	was, n, bewegt := map[key]string{}, map[key]int{}, map[key]bool{}
	fresh, other, gone := rules.Changed(alt, alle)
	for _, r := range fresh {
		was[key{r.At, r.ID}] = "neu"
	}
	grund, err := heute.Reasons()
	if err != nil {
		return err
	}
	for _, r := range other {
		if grund(r) != "" || !slices.ContainsFunc(alt, func(o *rules.Rule) bool { return o.At == r.At && o.ID == r.ID && o.Sorts(r) }) {
			was[key{r.At, r.ID}] = "geändert"
		}
	}
	places := folders.Places()
	x.ziele, x.kommt = map[string]string{}, map[string]map[string]int{}
	zahlen := map[string]map[string]*entwurfZiel{} // target -> account
	for _, r := range roh {
		nach := map[string]*rules.Rule{}
		for _, y := range r.regeln {
			if nach[y.ID] == nil {
				nach[y.ID] = y
			}
		}
		for id, z := range r.zahlen {
			ziel := rules.UnconfirmedKey
			if y := nach[id]; y != nil {
				ziel = y.Folder
				k := key{y.At, y.ID}
				n[k] += z.alle()
				bewegt[k] = bewegt[k] || z.New+z.Other > 0
			}
			ziel = platzKey(places, ziel)
			if zahlen[ziel] == nil {
				zahlen[ziel] = map[string]*entwurfZiel{}
			}
			if zahlen[ziel][r.name] == nil {
				zahlen[ziel][r.name] = &entwurfZiel{}
			}
			sum := zahlen[ziel][r.name]
			sum.New, sum.Other, sum.Same = sum.New+z.New, sum.Other+z.Other, sum.Same+z.Same
			if z.New+z.Other > 0 {
				if x.kommt[ziel] == nil {
					x.kommt[ziel] = map[string]int{}
				}
				x.kommt[ziel][r.name] += z.New + z.Other
			}
		}
	}
	zeile := func(y *rules.Rule, what string) entwurfRegel {
		v := rules.View([]*rules.Rule{y})[0]
		k := key{y.At, y.ID}
		return entwurfRegel{At: y.At, ID: y.ID, Account: cmp.Or(y.FileAccount(), y.Account), Text: y.Label(), Sentence: v.Sentence, Note: grund(y), What: what, Off: y.Disabled, N: n[k]}
	}
	x.zeilen = []*entwurfZeile{}
	for _, p := range places {
		z := &entwurfZeile{Key: p.Keys[0], Name: p.Name(), Icon: p.Icon, Color: p.Color, Accounts: []entwurfZiel{}, Rules: []entwurfRegel{},
			Keep: slices.Contains(p.Keys, rules.SpamKey) || slices.Contains(p.Keys, rules.UnconfirmedKey)}
		x.ziele[z.Key] = z.Name
		if f, ok := vorher.Get(z.Key); !ok {
			z.New = true
		} else if f.Name() != z.Name {
			z.Was = f.Name()
		}
		for _, y := range alle {
			if !slices.Contains(p.Keys, y.Folder) {
				continue
			}
			if k := (key{y.At, y.ID}); was[k] != "" || bewegt[k] {
				z.Rules = append(z.Rules, zeile(y, was[k]))
			} else if !y.Disabled {
				z.More++
			}
		}
		for _, y := range gone {
			if slices.Contains(p.Keys, y.Folder) {
				z.Rules = append(z.Rules, zeile(y, "gelöscht"))
			}
		}
		if len(z.Rules) == 0 && zahlen[z.Key] == nil && !z.New && z.Was == "" {
			continue
		}
		slices.SortStableFunc(z.Rules, func(a, b entwurfRegel) int { return b.N - a.N })
		for _, r := range roh {
			path, state := zielOrt(x.ordner[r.name], p.Folder, r.conf)
			o := entwurfZiel{Account: r.name, Folder: zielNamen(folders).name(path), State: state}
			if path == "" {
				o.Folder = z.Name
			}
			if y := zahlen[z.Key][r.name]; y != nil {
				o.New, o.Other, o.Same = y.New, y.Other, y.Same
			}
			z.Accounts = append(z.Accounts, o)
		}
		x.zeilen = append(x.zeilen, z)
	}
	return x.gruppenSicht(heute, neu, roh)
}

func (x *entwurfPlan) gruppenSicht(heute, neu rules.Source, roh []entwurfRoh) error {
	groups, err := neu.Groups()
	if err != nil {
		return err
	}
	alt, err := heute.Groups()
	if err != nil {
		return err
	}
	x.gruppen = []*entwurfGruppe{} // the page counts them, also when all are on
	for _, g := range groups {
		i := slices.IndexFunc(alt, func(a rules.Group) bool { return a.Key == g.Key })
		z := &entwurfGruppe{Key: g.Key, Name: g.Name, Text: g.Text, On: g.On, Was: i < 0 || alt[i].On, Mails: []entwurfTreffer{}}
		if z.On && z.Was {
			continue
		}
		if z.Key == spamGruppe && x.unsure {
			z.Unsure, z.Text = true, spamText()
		}
		add := func(account, rule string, m sorter.Mail) {
			z.N++
			z.Mails = append(z.Mails, entwurfTreffer{account, m.From, m.Subject, rule, isoZeit(m.Date), midVon(m.MessageID)})
		}
		for _, r := range roh {
			for _, m := range r.plan.Off {
				if m.Group == g.Name {
					add(r.name, m.RuleID, m.Mail)
				}
			}
			for _, m := range gruppeNimmt(r.plan, r.regeln, g.Name) {
				add(r.name, m.rule, m.Mail)
			}
		}
		slices.SortStableFunc(z.Mails, func(a, b entwurfTreffer) int { return strings.Compare(b.Date, a.Date) })
		z.Mails = z.Mails[:min(len(z.Mails), gruppeMails)]
		x.gruppen = append(x.gruppen, z)
	}
	return nil
}

// --- What a change made different

// entwurfBasis is the plan as it was before the last message to the assistant, or before the last change by hand.
type entwurfBasis struct {
	*entwurfPlan
	cause string // „message“, „hand“
	text  string // what the user wrote
}

type entwurfSeit struct {
	Cause   string           `json:"cause"`
	Text    string           `json:"text,omitempty"`
	Changes []entwurfSeitWas `json:"changes"`
}

// entwurfSeitWas: What is new, gone, renamed, count (of the mails), folder (in an account), group or inbox (mails that stay there).
type entwurfSeitWas struct {
	What    string `json:"what"`
	Name    string `json:"name,omitempty"`
	Account string `json:"account,omitempty"`
	From    string `json:"from,omitempty"`
	To      string `json:"to,omitempty"`
	N       int    `json:"n"`
	Was     int    `json:"was"`
}

// entwurfMerken: what comes next is to be compared with the numbers of now.
func (s *server) entwurfMerken(cause, text string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.entwurf.basis = nil
	if run := s.entwurfDryRun(); run != nil && !run.entwurf.taken {
		s.entwurf.basis = &entwurfBasis{run.entwurf, cause, kuerze(text, 300)}
	}
}

// seit compares, over the accounts both have.
func (x *entwurfPlan) seit(b *entwurfBasis) *entwurfSeit {
	if b == nil || b.entwurfPlan == x {
		return nil
	}
	beide := func(account string) bool {
		hat := func(k entwurfKonto) bool { return k.Account == account }
		return slices.ContainsFunc(x.konten, hat) && slices.ContainsFunc(b.konten, hat)
	}
	summe := func(z *entwurfZeile) (n int) {
		for _, a := range z.Accounts {
			if beide(a.Account) {
				n += a.alle()
			}
		}
		return n
	}
	liegt := func(p *entwurfPlan) (n int) {
		for _, k := range p.konten {
			if beide(k.Account) {
				n += k.Total - k.New - k.Other - k.Same
			}
		}
		return n
	}
	out := &entwurfSeit{Cause: b.cause, Text: b.text, Changes: []entwurfSeitWas{}}
	add := func(w entwurfSeitWas) { out.Changes = append(out.Changes, w) }
	vorher := map[string]*entwurfZeile{}
	for _, z := range b.zeilen {
		vorher[z.Key] = z
	}
	for _, z := range x.zeilen {
		alt := vorher[z.Key]
		delete(vorher, z.Key)
		n := summe(z)
		if name, da := b.ziele[z.Key]; !da {
			add(entwurfSeitWas{What: "new", Name: z.Name, N: n})
			continue
		} else if name != z.Name {
			add(entwurfSeitWas{What: "renamed", Name: z.Name, From: name, To: z.Name})
		} else if alt != nil {
			for _, a := range z.Accounts {
				i := slices.IndexFunc(alt.Accounts, func(o entwurfZiel) bool { return o.Account == a.Account })
				if i >= 0 && alt.Accounts[i].Folder != a.Folder {
					add(entwurfSeitWas{What: "folder", Name: z.Name, Account: a.Account, From: alt.Accounts[i].Folder, To: a.Folder})
				}
			}
		}
		war := 0
		if alt != nil {
			war = summe(alt)
		}
		if war != n {
			add(entwurfSeitWas{What: "count", Name: z.Name, N: n, Was: war})
		}
	}
	for _, z := range b.zeilen {
		if vorher[z.Key] == nil {
			continue
		}
		if x.ziele[z.Key] == "" {
			add(entwurfSeitWas{What: "gone", Name: z.Name, Was: summe(z)})
		} else if war := summe(z); war > 0 {
			add(entwurfSeitWas{What: "count", Name: z.Name, Was: war})
		}
	}
	aus := func(p *entwurfPlan) map[string]bool {
		m := map[string]bool{}
		for _, g := range p.gruppen { // those that are on, as today, are not in it
			if !g.On {
				m[g.Name] = true
			}
		}
		return m
	}
	jetzt, davor := aus(x), aus(b.entwurfPlan)
	for _, name := range slices.Sorted(maps.Keys(jetzt)) {
		if !davor[name] {
			add(entwurfSeitWas{What: "group", Name: name, To: "off"})
		}
	}
	for _, name := range slices.Sorted(maps.Keys(davor)) {
		if !jetzt[name] {
			add(entwurfSeitWas{What: "group", Name: name, To: "on"})
		}
	}
	if a, b := liegt(x), liegt(b.entwurfPlan); a != b {
		add(entwurfSeitWas{What: "inbox", N: a, Was: b})
	}
	return out
}

// --- Changing the draft on the page

// entwurfBearbeiten runs fn on the draft while nothing else works on it, and answers with the state after it. cause of the numbers that follow: by hand.
func (s *server) entwurfBearbeiten(w http.ResponseWriter, fn func() error) {
	if _, ok := s.entwurfOffen(w); !ok {
		return
	}
	if s.assistentArbeitet() {
		sendJSON(w, 409, apiError{Error: lang.Word(belegtAssistent)})
		return
	}
	s.exklusiv(w, func() {
		if err := fn(); err != nil {
			if _, ist := err.(*rules.InputError); ist {
				regelFehler(w, err) // with the field
				return
			}
			s.entwurfAntwort(w, err)
			return
		}
		s.entwurfMerken("hand", "")
		s.entwurfAntwort(w, nil)
	})
}

// entwurfAendern: { do: "rename", key, name }, { do: "folder", key, to } takes a folder out, its rules go or sort to another one, { do: "rule", at, id }
// takes a rule out, { do: "keep", at, id } brings a rule of today back as it is, { do: "group", key, on } switches a group, { do: "supplied", id, on }
// chooses between the user's version and the supplied one (neueregeln.go).
func (s *server) entwurfAendern(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Do, Key, Name, To, At, ID string
		On                        bool
	}
	if err := body(r, &b); err != nil {
		sendJSON(w, 400, apiError{Error: lang.T("Ungültige Anfrage: ") + err.Error()})
		return
	}
	s.entwurfBearbeiten(w, func() error {
		if b.Do == "supplied" {
			return s.neueWaehlen(b.ID, b.On)
		}
		return s.entwurf.box.Edit(func(t *rules.Tried, dir string) (string, error) {
			switch b.Do {
			case "rename":
				folders, err := t.Source.Folders()
				if err != nil {
					return "", err
				}
				f, ok := folders.Get(b.Key)
				if !ok {
					return "", &rules.InputError{Msg: lang.T("Diesen Ordner gibt es im Entwurf nicht mehr. Seite neu laden.")}
				}
				if _, err := t.EditFolder(dir, rules.FolderEdit{Do: rules.ChangeFolder, Key: b.Key, Name: b.Name, Icon: f.Icon, Color: f.Color}); err != nil {
					return "", err
				}
				return fmt.Sprintf("renamed the folder „%s“ to „%s“ (its key stays %s)", f.Name(), zeilenlos(b.Name, 200), b.Key), nil
			case "folder":
				name := t.FolderName(b.Key)
				p, err := t.EditFolder(dir, rules.FolderEdit{Do: rules.DeleteFolder, Key: b.Key, To: b.To})
				if err != nil {
					return "", err
				}
				if b.To != "" {
					return fmt.Sprintf("took out the folder „%s“ (%s); its %d rules sort to „%s“ (%s) now", name, b.Key, len(p.Affected), t.FolderName(b.To), b.To), nil
				}
				return fmt.Sprintf("took out the folder „%s“ (%s) with its %d rules: these mails are to stay in the inbox", name, b.Key, len(p.Affected)), nil
			case "rule":
				if _, err := t.EditRule(dir, rules.RuleEdit{Do: rules.DeleteRule, At: b.At, ID: b.ID}); err != nil {
					return "", err
				}
				return fmt.Sprintf("took out the rule %s (%s): not wanted", b.ID, b.At), nil
			case "keep":
				changed, err := t.KeepRule(dir, b.At, b.ID)
				if err != nil || !changed {
					return "", err
				}
				return fmt.Sprintf("put the rule %s (%s) back as it is today: it is to stay like that", b.ID, b.At), nil
			case "group":
				g, err := t.SwitchGroup(dir, b.Key, b.On)
				return fmt.Sprintf("switched the group „%s“ %s", g.Name, map[bool]string{true: "on", false: "off"}[b.On]), err
			}
			return "", &rules.InputError{Msg: lang.T("Unbekannte Änderung: ") + b.Do}
		})
	})
}

// --- Questions about the accounts (entwurffragen.go)

// entwurfAntworten: { id, take }, take is one of the options of the question.
func (s *server) entwurfAntworten(w http.ResponseWriter, r *http.Request) {
	var b struct{ ID, Take string }
	if err := body(r, &b); err != nil {
		sendJSON(w, 400, apiError{Error: lang.T("Ungültige Anfrage: ") + err.Error()})
		return
	}
	s.entwurfBearbeiten(w, func() error {
		weg := &rules.InputError{Msg: lang.T("Diese Frage stellt sich nicht mehr. Seite neu laden.")}
		s.mu.Lock()
		run := s.entwurfDryRun()
		s.mu.Unlock()
		d, err := s.entwurf.box.Open()
		if err != nil || d == nil || run == nil {
			return cmp.Or[error](err, weg)
		}
		list, err := s.Accounts.List()
		if err != nil {
			return err
		}
		t, err := d.Try(list)
		if err != nil {
			return err
		}
		folders, err := t.Source.Folders()
		if err != nil {
			return err
		}
		fragen := s.entwurfFragen(run.entwurf, folders, d, list)
		i := slices.IndexFunc(fragen, func(f entwurfFrage) bool { return f.ID == b.ID })
		if i < 0 {
			return weg
		}
		j := slices.IndexFunc(fragen[i].Options, func(o frageOption) bool { return o.Take == b.Take && o.Choose == "" })
		if j < 0 {
			return weg
		}
		places := folders.Places()
		p := places[slices.IndexFunc(places, func(p rules.Place) bool { return p.Keys[0] == fragen[i].Key })]
		ordner := fragen[i].Options[j].ordner
		if name := run.entwurf.neuerName(p, ordner); name != "" {
			if err := s.entwurf.box.Edit(func(t *rules.Tried, dir string) (string, error) {
				_, err := t.EditFolder(dir, rules.FolderEdit{Do: rules.ChangeFolder, Key: p.Keys[0], Name: name, Icon: p.Icon, Color: p.Color})
				return fmt.Sprintf("renamed the folder „%s“ to „%s“ (its key stays %s)", p.Name(), name, p.Keys[0]), err
			}); err != nil {
				return err
			}
			ordner = nil // found by its name
		}
		for _, name := range slices.Sorted(maps.Keys(ordner)) {
			k := list[slices.IndexFunc(list, func(k accounts.Account) bool { return k.Name == name })]
			dort := run.entwurf.ordner[name]
			path, neu, err := sorter.NewFolder(dort, ordner[name])
			if err != nil {
				return &rules.InputError{Msg: s.kontoName(name) + ": " + err.Error()}
			}
			z := mitOrdner(d.With(k).Sorter, dort, folders, p, path, neu)
			if err := s.entwurf.box.Choose(k, accounts.FolderChoice{FolderPaths: z.FolderPaths, NewFolders: z.NewFolders}); err != nil {
				return err
			}
		}
		if err := s.entwurf.box.Answer(b.ID, b.Take); err != nil {
			return err
		}
		return s.entwurf.box.Note(fmt.Sprintf("Mail-Tools asked: %s The user chose: %s", fragen[i].Title, fragen[i].Options[j].Text))
	})
}

// neuerName: a target that came with the draft takes the name an answer gives it in all accounts, instead of having another one than all its folders.
func (x *entwurfPlan) neuerName(p rules.Place, ordner map[string]string) string {
	i := slices.IndexFunc(x.zeilen, func(z *entwurfZeile) bool { return z.Key == p.Keys[0] })
	if i < 0 || !x.zeilen[i].New || len(p.Keys) != 1 {
		return ""
	}
	name := ""
	for _, z := range x.zeilen[i].Accounts {
		n := ordner[z.Account]
		if n == "" || name != "" && n != name || strings.Contains(n, "/") {
			return ""
		}
		name = n
	}
	if name == p.Name() || slices.ContainsFunc(x.zeilen, func(z *entwurfZeile) bool { return z.Name == name }) {
		return ""
	}
	return name
}

// --- What lies in a folder already, so that nothing is put among something else unasked

// ordnerInhalt: who wrote the mails of a folder.
type ordnerInhalt struct {
	n     int
	wer   map[string]int // domain, or address at a freemail provider
	namen []string       // of the most frequent
}

const (
	inhaltSeit  = 2 // years
	inhaltNamen = 3
)

func absenderWer(from string) string {
	_, address := absenderAdresse(from)
	_, domain, _ := strings.Cut(address, "@")
	if d := rules.OrgDomain(domain); d != "" && !rules.Freemail(d) {
		return d
	}
	return address
}

// entwurfInhalt reads who wrote what lies in the folder, once for as long as the mails of the draft are kept.
func (s *server) entwurfInhalt(ctx context.Context, c sorter.Client, account, path string) (*ordnerInhalt, error) {
	key := account + "|" + path
	s.mu.Lock()
	da := s.entwurf.inhalt[key]
	s.mu.Unlock()
	if da != nil {
		return da, nil
	}
	mails, err := c.ReadMessages(ctx, path, time.Now().AddDate(-inhaltSeit, 0, 0).Format("2006-01-02"))
	if err != nil {
		return nil, err
	}
	out, namen := &ordnerInhalt{n: len(mails), wer: map[string]int{}}, map[string]string{}
	for _, m := range mails {
		wer := absenderWer(m.From)
		name, address := absenderAdresse(m.From)
		out.wer[wer]++
		namen[wer] = cmp.Or(namen[wer], strings.Trim(name, `"`), address)
	}
	oft := slices.Sorted(maps.Keys(out.wer))
	slices.SortStableFunc(oft, func(a, b string) int { return out.wer[b] - out.wer[a] })
	for _, wer := range oft[:min(len(oft), inhaltNamen)] {
		out.namen = append(out.namen, namen[wer])
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.entwurf.inhalt == nil {
		s.entwurf.inhalt = map[string]*ordnerInhalt{}
	}
	s.entwurf.inhalt[key] = out
	return out, nil
}

// entwurfInhalte looks into the folders of an account that a new target of the draft is about to use although nobody chose them.
func (s *server) entwurfInhalte(ctx context.Context, c sorter.Client, x *entwurfPlan, name string, conf sorter.Conf, heute, neu rules.Folders, mails []entwurfMail) error {
	list := x.ordner[name]
	for _, p := range neu.Places() {
		if _, da := heute.Get(p.Keys[0]); da || conf.FolderPaths.Str(p.Keys[0]) != "" || !slices.ContainsFunc(mails, func(m entwurfMail) bool { return m.Key == p.Keys[0] }) {
			continue
		}
		path, state := zielOrt(list, p.Folder, conf)
		if state != platzDa {
			continue
		}
		inhalt, err := s.entwurfInhalt(ctx, c, name, path)
		if err != nil {
			return err
		}
		x.inhalt[name+"|"+path] = inhalt
	}
	return nil
}
