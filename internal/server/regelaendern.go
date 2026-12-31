package server

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"mail-tools/internal/backup"
	"mail-tools/internal/lang"
	"mail-tools/internal/rules"
	"mail-tools/internal/search"
	"mail-tools/internal/sorter"
	"mail-tools/internal/versions"
)

// --- API: changing any rule of the rule folder and its target folders (internal/rules/change.go, folderedit.go), where the mails in the
// backup would go then, and what a version changed. Nothing here moves a mail.

// inhaltProbe: newest mails whose text is read to say what becomes of the mails of a content rule.
const inhaltProbe = 1000

// aendernFehler: 409 where trying again helps, else as regelFehler says it, with the field.
func aendernFehler(w http.ResponseWriter, err error) {
	if errors.Is(err, versions.ErrBusy) || errors.Is(err, versions.ErrMoved) || errors.Is(err, rules.ErrOwnChanged) {
		sendJSON(w, 409, apiError{Error: fehlertext(err)})
		return
	}
	regelFehler(w, err)
}

type regelZeile struct {
	rules.RuleView
	Origin string `json:"origin,omitempty"` // rules.Supplied …; empty: there is nothing to say
	Label  string `json:"label"`            // what the history and the runs call it, for the search
}

// regelnAlle: every rule of every account, in the order they apply, with those that are switched off.
func (s *server) regelnAlle(w http.ResponseWriter, r *http.Request) {
	src := s.Rules()
	rs, err := src.Every()
	if err != nil {
		regelFehler(w, err)
		return
	}
	origin, err := src.Origins()
	if err != nil {
		regelFehler(w, err)
		return
	}
	out := struct {
		Rules    []regelZeile `json:"rules"`
		Editable bool         `json:"editable"` // not only the own ones
	}{[]regelZeile{}, src.Editable()}
	for i, v := range s.regelAnsicht(rs, "") {
		z := regelZeile{v, origin(rs[i]), rs[i].Label()}
		if a := rs[i].FileAccount(); a != "" {
			z.Account, z.FolderPath = a, s.ordnerName(a)(rs[i])
		}
		out.Rules = append(out.Rules, z)
	}
	sendJSON(w, 200, out)
}

// regelNamen: what the rules with these IDs are called, for the lists of runs, which know no more of them. One that is only in the open
// draft counts too, and of one that is gone the last version that had it.
func (s *server) regelNamen(w http.ResponseWriter, r *http.Request) {
	var b struct {
		IDs []string `json:"ids"`
	}
	if err := body(r, &b); err != nil {
		sendJSON(w, 400, apiError{Error: lang.T("Ungültige Anfrage: ") + err.Error()})
		return
	}
	var others []rules.Source
	if s.entwurf.box != nil {
		if d, _ := s.entwurf.box.Open(); d != nil {
			others = append(others, rules.Source{FS: os.DirFS(d.Dir), Path: d.Dir, Own: filepath.Join(d.Dir, rules.OwnFileName), Choice: filepath.Join(d.Dir, rules.ChoiceFileName)})
		}
	}
	type name struct {
		Text string `json:"text"`
		Gone bool   `json:"gone,omitempty"`
	}
	out := map[string]name{}
	for id, n := range s.Rules().Names(b.IDs, others...) {
		out[id] = name{n.Label, n.Gone}
	}
	sendJSON(w, 200, out)
}

func (s *server) regelAlsText(w http.ResponseWriter, r *http.Request) {
	t, err := s.Rules().Text(r.URL.Query().Get("at"), r.URL.Query().Get("id"))
	if err != nil {
		regelFehler(w, err)
		return
	}
	type liste struct {
		Name  string `json:"name"`
		Rules int    `json:"rules"`
	}
	shared := []liste{}
	for _, l := range t.Shared {
		shared = append(shared, liste(l))
	}
	sendJSON(w, 200, map[string]any{"text": t.Text, "lists": t.Lists, "shared": shared})
}

// regelWirkung: where the mails in the backup go that a changed rule takes, or took before.
type regelWirkung struct {
	Unchanged bool `json:"unchanged,omitempty"` // the rules mean what they did: nothing was looked at

	Total    int            `json:"total"`            // mails the rule applies to, now or then
	Newest   int            `json:"newest,omitempty"` // there were too many to look at: Total is among the newest so many that may match
	Checked  int            `json:"checked"`          // the newest of them, sorted by the rules now and then
	Now      int            `json:"now"`              // of those the rule itself sorts
	Then     int            `json:"then"`
	Moves    []regelWechsel `json:"moves"` // of those: that go elsewhere
	Same     int            `json:"same"`  // of those: that another rule takes, into the same folder
	Examples []wechselMail  `json:"examples"`
}

type regelWechsel struct {
	From string `json:"from"` // folder; empty: the inbox
	To   string `json:"to"`
	Rule string `json:"rule,omitempty"` // that takes them then
	Text string `json:"text,omitempty"` // that rule in words
	Self bool   `json:"self,omitempty"` // it is the one to be changed
	N    int    `json:"n"`
}

type wechselMail struct {
	ID      int64  `json:"id"` // in the search index
	Account string `json:"account"`
	Sender  string `json:"sender"`
	Subject string `json:"subject"`
	Date    string `json:"date,omitempty"`
	From    string `json:"from"`
	To      string `json:"to"`
}

func (s *server) regelAenderungVorschau(w http.ResponseWriter, r *http.Request) {
	var e rules.RuleEdit
	if err := body(r, &e); err != nil {
		sendJSON(w, 400, apiError{Error: lang.T("Ungültige Anfrage: ") + err.Error()})
		return
	}
	if err := s.regelKonto(e.Rule.Account); err != nil {
		regelFehler(w, err)
		return
	}
	src := s.Rules()
	p, err := src.DraftEdit(e)
	if err != nil {
		aendernFehler(w, err)
		return
	}
	out := struct {
		Rule     rules.RuleView `json:"rule"` // as it would be, or as it is if it goes
		Effect   *regelWirkung  `json:"effect,omitempty"`
		NoEffect string         `json:"noEffect,omitempty"` // why there is none
	}{}
	shown := p.After
	if shown == nil {
		shown = p.Before
	}
	out.Rule = s.regelAnsicht([]*rules.Rule{shown}, shown.FileAccount())[0]
	if s.Search == nil {
		out.NoEffect = lang.T("Noch kein Suchindex vorhanden.")
	} else if in := shown.In(); in != "" && in != rules.Inbox && p.Before.In() == in {
		out.NoEffect = lang.T("Die Regel gilt nur in „%s“.", rules.PlaceName(in)) // of the mails that pass there the backup knows nothing
	} else if out.Effect, err = s.regelWirkung(r.Context(), src, p); err != nil {
		var se *search.Error
		if !errors.As(err, &se) {
			regelFehler(w, err)
			return
		}
		out.NoEffect = se.Error()
	}
	sendJSON(w, 200, out)
}

// geaendert: the rules that mean something else after a change, as they were and as they are then. One with a list others name
// changes these, too.
func geaendert(src rules.Source, p rules.Planned) (out []*rules.Rule, err error) {
	before, err := src.Every()
	if err != nil {
		return nil, err
	}
	after, err := p.Rules.Every()
	if err != nil {
		return nil, err
	}
	type key struct{ at, id string }
	was := map[key]*rules.Rule{}
	for _, r := range before {
		was[key{r.At, r.ID}] = r
	}
	add := func(r *rules.Rule) {
		if r != nil && !r.Disabled {
			out = append(out, r)
		}
	}
	for _, r := range after {
		k := key{r.At, r.ID}
		if old := was[k]; old == nil || !old.Same(r) {
			add(old)
			add(r)
		}
		delete(was, k)
	}
	for _, r := range was {
		add(r)
	}
	return out, nil
}

func (s *server) regelWirkung(ctx context.Context, src rules.Source, p rules.Planned) (*regelWirkung, error) {
	changed, err := geaendert(src, p)
	if err != nil {
		return nil, err
	}
	v := &regelWirkung{Moves: []regelWechsel{}, Examples: []wechselMail{}}
	if len(changed) == 0 {
		v.Unchanged = true
		return v, nil
	}
	account, content := regelNur(changed[0]), false
	for _, r := range changed {
		if regelNur(r) != account {
			account = ""
		}
		content = content || r.UsesBody()
	}
	open := false
	mails, err := s.Search.MailsMatching(ctx, account, func(m *rules.Message) bool {
		found := false
		for _, r := range changed {
			may, sure := r.When.Indexed(m)
			if may && sure {
				return true
			}
			found = found || may
		}
		open = open || found
		return found
	}, regelKoepfe)
	if err != nil {
		return nil, err
	}
	probe := regelProbe
	if open {
		if limit := map[bool]int{true: inhaltProbe, false: regelKoepfe}[content]; len(mails) > limit {
			mails, v.Newest = mails[:limit], limit
		}
		probe = len(mails) // only reading them says which count
	}

	type satz struct {
		now, then []*rules.Rule
		senders   *search.Senders
	}
	saetze := map[string]satz{}
	for _, m := range mails[:min(len(mails), max(probe, regelProbe))] {
		if _, ok := saetze[m.Account]; ok {
			continue
		}
		var x satz
		if x.now, err = src.Load(m.Account); err != nil {
			return nil, err
		}
		if x.then, err = p.Rules.Load(m.Account); err != nil {
			return nil, err
		}
		if x.senders, err = s.bekannte(m.Account); err != nil {
			return nil, err
		}
		saetze[m.Account] = x
	}
	type ergebnis struct{ now, then *rules.Rule }
	probeMails := mails[:min(len(mails), probe)]
	erg := make([]ergebnis, len(probeMails))
	judges := s.judges(probeMails)
	if err := parallel(ctx, len(probeMails), func(i int) {
		m, x := probeMails[i], saetze[probeMails[i].Account]
		index := func(rs []*rules.Rule) *rules.Rule {
			msg := m.Msg
			r, _ := x.senders.Classify(rs, &msg, "INBOX")
			return r
		}
		if m.File == "" { // moved since the index was updated: what the index says has to do
			erg[i] = ergebnis{index(x.now), index(x.then)}
			return
		}
		_, now, err1 := backup.ClassifyFile(m.File, judges[m.Account], x.senders, x.now)
		_, then, err2 := backup.ClassifyFile(m.File, judges[m.Account], x.senders, x.then)
		if err1 == nil && err2 == nil {
			erg[i] = ergebnis{now, then}
		}
	}); err != nil {
		return nil, err
	}

	ziel := func(account string, r *rules.Rule) string {
		if r == nil || r.Off || r.Stays() {
			return ""
		}
		return s.ordnerName(account)(r)
	}
	ist := func(r *rules.Rule) bool { return r != nil && r.At == p.Before.At && r.ID == p.Before.ID }
	v.Total = len(mails) - len(probeMails)
	for i, e := range erg {
		m := probeMails[i]
		differ := (e.now == nil) != (e.then == nil) || e.now != nil && (e.now.ID != e.then.ID || e.now.Folder != e.then.Folder)
		if open && !differ && !ist(e.now) && !ist(e.then) {
			continue // the rule does not apply to it, or an earlier one takes it both times
		}
		v.Total++
		v.Checked++
		if ist(e.now) {
			v.Now++
		}
		if ist(e.then) {
			v.Then++
		}
		if !differ {
			continue
		}
		from, to := ziel(m.Account, e.now), ziel(m.Account, e.then)
		if from == to {
			v.Same++
			continue
		}
		x := regelWechsel{From: from, To: to}
		if e.then != nil {
			x.Rule, x.Text, x.Self = e.then.ID, e.then.Label(), ist(e.then)
		}
		j := slices.IndexFunc(v.Moves, func(y regelWechsel) bool { return y.From == x.From && y.To == x.To && y.Rule == x.Rule })
		if j < 0 {
			j = len(v.Moves)
			v.Moves = append(v.Moves, x)
		}
		v.Moves[j].N++
		if len(v.Examples) < regelBeispiele {
			v.Examples = append(v.Examples, wechselMail{m.ID, m.Account, strings.TrimSpace(m.Msg.From), m.Msg.Subject, m.Date, from, to})
		}
	}
	slices.SortStableFunc(v.Moves, func(a, b regelWechsel) int { return cmp.Compare(b.N, a.N) })
	return v, nil
}

// regelNur: the one account a rule applies to, empty: all.
func regelNur(r *rules.Rule) string { return cmp.Or(r.Account, r.FileAccount()) }

// regelGeaendert: what became of a change. Without title nothing happened yet: with token it does, and these cases are adapted, or
// deleted (gone).
type regelGeaendert struct {
	Title string      `json:"title,omitempty"`
	Cases []regelFall `json:"cases,omitempty"`
	Gone  bool        `json:"gone,omitempty"`
	Token string      `json:"token,omitempty"`
	Key   string      `json:"key,omitempty"` // of a folder
}

func (s *server) sendeAenderung(w http.ResponseWriter, p rules.Planned, key string) {
	out := regelGeaendert{Key: key}
	if p.Done {
		out.Title = p.Title
	} else {
		var err error
		if out.Cases, err = regelFaelle(s.Rules(), p.Cases); err != nil {
			regelFehler(w, err)
			return
		}
		out.Gone, out.Token = p.Gone, p.Token
	}
	sendJSON(w, 200, out)
}

func (s *server) regelAendern(w http.ResponseWriter, r *http.Request) {
	var b struct {
		rules.RuleEdit
		Token string `json:"token"`
		All   bool   `json:"all"` // for a rule in a folder: also for the mails that lie there already
	}
	if err := body(r, &b); err != nil {
		sendJSON(w, 400, apiError{Error: lang.T("Ungültige Anfrage: ") + err.Error()})
		return
	}
	if err := s.regelKonto(b.Rule.Account); err != nil {
		regelFehler(w, err)
		return
	}
	if d, err := s.Rules().DraftEdit(b.RuleEdit); err == nil { // what else is wrong ApplyEdit says
		if err := s.ortPruefen(d.After); err != nil {
			regelFehler(w, err)
			return
		}
	}
	p, err := s.Rules().ApplyEdit(b.RuleEdit, b.Token)
	if err == nil && p.Done {
		err = s.ortMerken(r.Context(), p.Before, p.After, b.All)
	}
	if err != nil {
		aendernFehler(w, err)
		return
	}
	s.sendeAenderung(w, p, "")
}

// --- The target folders

type zielOrdner struct {
	Key    string   `json:"key"`
	Name   string   `json:"name"`
	Icon   string   `json:"icon"`
	Color  string   `json:"color"`
	Groups []string `json:"groups"`
	Rules  int      `json:"rules"`
	Fixed  bool     `json:"fixed,omitempty"`  // the program sets it itself
	Needed bool     `json:"needed,omitempty"` // cannot be deleted
}

type zielGruppe struct {
	Key  string `json:"key"`
	Name string `json:"name"`
	On   bool   `json:"on"`
}

func (s *server) zielordner(w http.ResponseWriter, r *http.Request) {
	src := s.Rules()
	folders, groups, err := src.ListFolders()
	if err != nil {
		regelFehler(w, err)
		return
	}
	out := struct {
		Folders  []zielOrdner `json:"folders"`
		Groups   []zielGruppe `json:"groups"`
		Editable bool         `json:"editable"`
	}{[]zielOrdner{}, []zielGruppe{}, src.Editable()}
	for _, f := range folders {
		out.Folders = append(out.Folders, zielOrdner{f.Keys[0], f.Name(), f.Icon, f.Color, append([]string{}, f.Groups...), f.Rules, f.Fixed, f.Needed})
	}
	for _, g := range groups {
		out.Groups = append(out.Groups, zielGruppe{g.Key, g.Name, g.On})
	}
	sendJSON(w, 200, out)
}

func (s *server) zielordnerAendern(w http.ResponseWriter, r *http.Request) {
	var b struct {
		rules.FolderEdit
		Token string `json:"token"`
	}
	if err := body(r, &b); err != nil {
		sendJSON(w, 400, apiError{Error: lang.T("Ungültige Anfrage: ") + err.Error()})
		return
	}
	if b.Do != rules.DeleteFolder {
		if _, _, err := sorter.NewFolder(nil, b.Name); err != nil { // what no mail server takes
			sendJSON(w, 400, apiError{Error: fehlertext(err), Field: "name"})
			return
		}
	}
	p, err := s.Rules().ApplyFolder(b.FolderEdit, b.Token)
	if err != nil {
		aendernFehler(w, err)
		return
	}
	s.sendeAenderung(w, p.Planned, p.Key)
}

// --- What a version changed

type versionInhalt struct {
	First   bool            `json:"first,omitempty"`
	Rules   int             `json:"rules,omitempty"`
	Folders int             `json:"folders,omitempty"`
	Changes []versionStueck `json:"changes"`
	More    int             `json:"more,omitempty"` // so many are left out
}

type versionStueck struct {
	Thing    string           `json:"thing"`
	What     string           `json:"what"`
	Name     string           `json:"name"`
	File     string           `json:"file"`
	Sentence []rules.Part     `json:"sentence,omitempty"` // of a rule
	Folder   string           `json:"folder,omitempty"`   // of a rule, its target
	From     string           `json:"from,omitempty"`
	To       string           `json:"to,omitempty"`
	Lines    []rules.DiffLine `json:"lines,omitempty"`
}

const stueckeMax = 60

func (s *server) regelVersionInhalt(w http.ResponseWriter, r *http.Request) {
	c, err := s.Rules().ChangesOf(versions.ID(r.PathValue("id")))
	if err != nil {
		versionsFehler(w, err)
		return
	}
	out := versionInhalt{First: c.First, Rules: c.Rules, Folders: c.Folders, Changes: []versionStueck{}}
	for i, x := range c.Changes {
		if i == stueckeMax {
			out.More = len(c.Changes) - i
			break
		}
		y := versionStueck{Thing: x.Thing, What: x.What, Name: x.Name, File: x.File, From: x.From, To: x.To, Lines: x.Lines}
		if x.Rule != nil {
			y.Sentence, y.Folder = x.Rule.Sentence(), x.Rule.FolderName()
		}
		out.Changes = append(out.Changes, y)
	}
	sendJSON(w, 200, out)
}
