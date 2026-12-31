package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"mail-tools/internal/accounts"
	"mail-tools/internal/lang"
	"mail-tools/internal/ruledraft"
	"mail-tools/internal/rules"
	"mail-tools/internal/search"
	"mail-tools/internal/sorter"
)

// --- API: the draft of the rules (internal/ruledraft): what it changes, a dry run with it over the whole inbox of all accounts compared with
// today, taking it over or throwing it away, and moving the mails afterwards (entwurf.js).
//
// The dry run is one like those of „Probelauf“, but its plans hold only the mails for which the draft makes a difference. Nobody can apply it
// before the draft is taken over, and afterwards only as long as rules and folders are still the ones it was made with.

type entwurfZustand struct {
	box     *ruledraft.Box // nil: no drafts here
	gelesen map[string]*sorter.Kept
	inhalt  map[string]*ordnerInhalt // account|path, what lies there already (entwurfsicht.go)
	vergiss *time.Timer              // empties both when nobody has tried anything for a while
	basis   *entwurfBasis            // the numbers before the last change
}

// entwurfPlan: what a dry run with the draft found.
type entwurfPlan struct {
	at      time.Time
	regeln  string            // rules.Source.Sum of the rules it was made with
	orte    map[string]string // account -> ortVon
	konten  []entwurfKonto
	mails   []entwurfKontoMails
	taken   bool // the draft applies now, so the mails can be moved
	version string
	unsure  bool // vorabBekannte, for an account with mails

	// For the overview (entwurfsicht.go) and its questions (entwurffragen.go)
	zeilen  []*entwurfZeile
	gruppen []*entwurfGruppe
	ziele   map[string]string         // key of every target of the draft -> its name
	kommt   map[string]map[string]int // target -> account -> mails that go there only with the draft
	ordner  map[string][]sorter.FolderInfo
	inhalt  map[string]*ordnerInhalt // account|path
	alte    *entwurfAlte             // what becomes of the rules of today (entwurfregeln.go)

	assistent bool                     // made for the assistant, over the accounts it may see
	blick     map[string]*entwurfBlick // what it looked at there
}

// entwurfBlick: an account as the assistant sees it (assistentwerkzeuge.go).
type entwurfBlick struct {
	mails             []blickMails
	heute, entwurf    *sorter.Plan
	zieleHeute, ziele zielNamen
	ordner            []sorter.FolderInfo
	unsure            bool // vorabBekannte
}

type blickMails struct {
	source string
	mails  []sorter.Mail
}

type entwurfKonto struct {
	Account string `json:"account"`
	Total   int    `json:"total"`           // mails in the inbox
	New     int    `json:"new"`             // stay today, the draft sorts them
	Other   int    `json:"other"`           // go elsewhere than today
	Stay    int    `json:"stay"`            // are sorted today, the draft leaves them in the inbox
	Same    int    `json:"same"`            // are sorted today as well, to the same folder
	First   bool   `json:"first,omitempty"` // still in the assistant for a new installation: nothing sorts it today, so every mail that gets a folder is New
}

type entwurfKontoMails struct {
	Account string        `json:"account"`
	Mails   []entwurfMail `json:"mails"` // newest first
}

// entwurfMail: a mail for which the draft makes a difference.
type entwurfMail struct {
	ID        int    `json:"id"`               // position in the plan (sorter.Plan.Without); -1: it is not moved
	Folder    string `json:"folder,omitempty"` // empty: stays in the inbox
	NewFolder bool   `json:"newFolder,omitempty"`
	Key       string `json:"key,omitempty"` // of the target (entwurfZeile)
	Was       string `json:"was,omitempty"` // the folder it goes to today; empty: it stays
	Rule      string `json:"rule"`          // of the draft, or the one of today where the draft has none
	From      string `json:"from"`
	Subject   string `json:"subject"`
	Date      string `json:"date,omitempty"`
	MessageID string `json:"messageId,omitempty"` // names it for mailStelle

	via []sorter.Hop // by rules for folders: where it passes, and the rule that puts it there
}

type entwurfAus struct {
	Open       bool               `json:"open"`
	Possible   bool               `json:"possible"` // these rules can have one
	Dir        string             `json:"dir,omitempty"`
	CreatedAt  string             `json:"createdAt,omitempty"`
	Edited     bool               `json:"edited,omitempty"` // it began with files that were edited by hand in the rule folder
	Changes    []entwurfAenderung `json:"changes"`
	Folders    []entwurfOrdner    `json:"folders"`
	Meanwhile  []entwurfAenderung `json:"meanwhile"`
	Conflicts  []entwurfKonflikt  `json:"conflicts"`
	Problems   []string           `json:"problems"`
	Cases      []regelFall        `json:"cases"`
	Questions  []entwurfFrage     `json:"questions"`
	NewSenders *regelGruppe       `json:"newSenders,omitempty"` // only in the setup, which offers this switch by hand, too (setupZahlen)
	Token      string             `json:"token,omitempty"`
	Plan       *entwurfPlanAus    `json:"plan,omitempty"`
	Page       *entwurfSeiteAus   `json:"page,omitempty"` // entwurfseite.go; nil: nobody can build one

	Supplied *entwurfMitgeliefert `json:"supplied,omitempty"` // it puts newer supplied rules in (neueregeln.go)
}

type entwurfAenderung struct {
	What string `json:"what"`
	Name string `json:"name"`
	Rule bool   `json:"rule,omitempty"` // it is a rule, and Name its ID
	Case bool   `json:"case,omitempty"` // it is an example mail
	Text string `json:"text,omitempty"` // the rule in words; empty: it cannot be read
	How  string `json:"how"`
}

// entwurfOrdner: a folder chosen for an account, by the names of the interface.
type entwurfOrdner struct {
	Account string `json:"account"`
	Target  string `json:"target"`
	Folder  string `json:"folder"`
	Now     string `json:"now"`
	New     bool   `json:"new,omitempty"`
}

type entwurfKonflikt struct {
	ID    string `json:"id"`
	What  string `json:"what"`
	Name  string `json:"name"`
	Rule  bool   `json:"rule,omitempty"` // as in entwurfAenderung
	Text  string `json:"text,omitempty"`
	Draft string `json:"draft"`
	Now   string `json:"now"`
	Take  string `json:"take,omitempty"`

	// Of a rule: what it does on either side. Missing: it is gone there (Draft, Now empty) or cannot be read
	DraftRule *entwurfRegelSeite `json:"draftRule,omitempty"`
	NowRule   *entwurfRegelSeite `json:"nowRule,omitempty"`
	File      string             `json:"file,omitempty"`
}

type entwurfRegelSeite struct {
	Sentence []rules.Part `json:"sentence"`
	Folder   string       `json:"folder"`
	Off      bool         `json:"off,omitempty"`
	Suggest  bool         `json:"suggest,omitempty"` // it only suggests to move its mails
	Account  string       `json:"account,omitempty"`
	Note     string       `json:"note,omitempty"`
}

func regelSeite(r *rules.Rule) *entwurfRegelSeite {
	if r == nil {
		return nil
	}
	return &entwurfRegelSeite{Sentence: r.Sentence(), Folder: r.FolderName(), Off: r.Disabled, Suggest: r.Suggest, Account: r.Account, Note: r.Note}
}

type entwurfPlanAus struct {
	DryRunID string           `json:"dryRunId"`
	At       string           `json:"at"`
	Stale    bool             `json:"stale,omitempty"`  // something has changed since, the numbers do not fit any more
	Taken    bool             `json:"taken,omitempty"`  // the draft was taken over, as this version
	Partly   bool             `json:"partly,omitempty"` // the assistant made it, without the accounts it may not see
	Version  string           `json:"version,omitempty"`
	Accounts []entwurfKonto   `json:"accounts"`
	Targets  []*entwurfZeile  `json:"targets"`
	Groups   []*entwurfGruppe `json:"groups"`
	Since    *entwurfSeit     `json:"since,omitempty"` // what the last change made different
	Rules    *entwurfAlte     `json:"rules,omitempty"` // what becomes of the rules of today; missing if nothing does
}

// ortVon names what decides where the mails of an account go, besides the rules.
func ortVon(k accounts.Account) string {
	paths := map[string]string{}
	for _, key := range k.Sorter.FolderPaths.Keys() {
		paths[key] = k.Sorter.FolderPaths.Str(key)
	}
	b, _ := json.Marshal([]any{k.Imap.Host, k.Imap.User, k.Sorter.Sources, paths})
	return string(b)
}

// einAus: a switch in a conflict, said in the chosen language; anything else stands there as it is in the file.
func einAus(s string) string {
	if s == "ein" || s == "aus" {
		return lang.Word(s)
	}
	return s
}

func aenderungen(list []rules.Change, label func(file, id string) string) []entwurfAenderung {
	out := []entwurfAenderung{}
	for _, c := range list {
		if c.What == "Feld" && c.Name == "$schema" {
			continue
		}
		x := entwurfAenderung{What: lang.Word(c.What), Name: c.Said(), How: lang.Word(c.How), Case: c.What == "Testfall"}
		if c.What == "Regel" {
			x.Name, x.Rule, x.Text = c.Name, true, label(c.File, c.Name)
		}
		out = append(out, x)
	}
	return out
}

// reihenfolge: a list of IDs as the rules in words, a line for each.
func reihenfolge(t *rules.Tried, file, list string) string {
	var ids []string
	if json.Unmarshal([]byte(list), &ids) != nil {
		return list
	}
	for i, id := range ids {
		ids[i] = fmt.Sprintf("%d. %s", i+1, cmp.Or(t.Label(file, id), id))
	}
	return strings.Join(ids, "\n")
}

// entwurfDryRun: the last dry run with the draft. Call under s.mu.
func (s *server) entwurfDryRun() *dryRun {
	s.aufraeumen()
	for _, d := range s.dryRuns {
		if d.entwurf != nil {
			return d
		}
	}
	return nil
}

// entwurfVergessen drops the last dry run, and with alles the mails read for it.
func (s *server) entwurfVergessen(alles bool) {
	if alles {
		s.seiteVergessen()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, d := range s.dryRuns {
		if d.entwurf != nil {
			delete(s.dryRuns, id)
		}
	}
	if alles {
		s.entwurf.gelesen, s.entwurf.inhalt, s.entwurf.basis = nil, nil, nil
	}
}

func (s *server) entwurfOffen(w http.ResponseWriter) (*ruledraft.Draft, bool) {
	if s.entwurf.box == nil {
		sendJSON(w, 404, apiError{Error: fehlertext(ruledraft.ErrNone)})
		return nil, false
	}
	d, err := s.entwurf.box.Open()
	if err == nil && d == nil {
		sendJSON(w, 404, apiError{Error: fehlertext(ruledraft.ErrNone)})
		return nil, false
	}
	if err != nil {
		regelFehler(w, err)
		return nil, false
	}
	return d, true
}

func (s *server) entwurfGet(w http.ResponseWriter, r *http.Request) {
	out, err := s.entwurfStand()
	if err != nil {
		regelFehler(w, err)
		return
	}
	sendJSON(w, 200, out)
}

func (s *server) entwurfAntwort(w http.ResponseWriter, err error) {
	if errors.Is(err, ruledraft.ErrNone) {
		sendJSON(w, 404, apiError{Error: fehlertext(err)})
		return
	}
	if errors.Is(err, ruledraft.ErrOpen) || errors.Is(err, rules.ErrDraftChanged) {
		sendJSON(w, 409, apiError{Error: fehlertext(err)})
		return
	}
	if err != nil {
		versionsFehler(w, err)
		return
	}
	s.entwurfGet(w, nil)
}

func (s *server) entwurfStand() (*entwurfAus, error) {
	out := &entwurfAus{Changes: []entwurfAenderung{}, Folders: []entwurfOrdner{}, Meanwhile: []entwurfAenderung{}, Conflicts: []entwurfKonflikt{}, Problems: []string{}, Cases: []regelFall{},
		Questions: []entwurfFrage{}}
	if s.entwurf.box == nil {
		return out, nil
	}
	out.Possible = s.Rules().Versioned()
	s.mu.Lock()
	run, basis := s.entwurfDryRun(), s.entwurf.basis
	s.mu.Unlock()
	if run != nil {
		p := run.entwurf
		out.Plan = &entwurfPlanAus{DryRunID: run.id, At: p.at.UTC().Format(time.RFC3339), Taken: p.taken, Version: p.version, Accounts: p.konten, Partly: p.assistent && s.fehltEinKonto(p),
			Targets: p.zeilen, Groups: p.gruppen, Since: p.seit(basis), Rules: p.alte}
	}
	d, err := s.entwurf.box.Open()
	if err != nil {
		return nil, err
	}
	if d == nil {
		if run != nil {
			out.Plan.Stale = s.entwurfGilt(run.entwurf) != nil
		}
		return out, nil
	}
	list, err := s.Accounts.List()
	if err != nil {
		return nil, err
	}
	t, err := d.Try(list)
	if err != nil {
		return nil, err
	}
	out.Open, out.Dir, out.CreatedAt, out.Edited, out.Token = true, d.Dir, d.CreatedAt.Format(time.RFC3339), len(d.Edited) > 0, t.Token
	out.Changes, out.Meanwhile, out.Problems = aenderungen(t.Changes, t.Label), aenderungen(t.Meanwhile, t.LabelNow), fehlerTexte(t.Problems)
	if out.Supplied, err = mitgeliefert(d, t); err != nil {
		return nil, err
	}
	for _, c := range t.Conflicts {
		k := entwurfKonflikt{ID: c.ID, What: lang.Word(c.What), Name: lang.Word(c.Name), Draft: einAus(c.Draft), Now: einAus(c.Now), Take: c.Take}
		if c.What == "Regel" {
			k.Name, k.Rule, k.Text, k.File = c.Name, true, t.Label(c.File, c.Name), c.File
			draft, now := t.Sides(c)
			k.DraftRule, k.NowRule = regelSeite(draft), regelSeite(now)
		} else if c.What == "Reihenfolge" && c.Name == "Regel" { // its values are the IDs in their order
			k.Draft, k.Now = reihenfolge(t.Tried, c.File, c.Draft), reihenfolge(t.Tried, c.File, c.Now)
		}
		out.Conflicts = append(out.Conflicts, k)
	}
	for _, f := range t.Failed {
		x := regelFall{From: f.From, Subject: f.Subject}
		if f.Expect != nil {
			x.Want = t.FolderName(*f.Expect)
		}
		if f.Rule != nil {
			x.Got, x.Rule, x.Text = f.Rule.FolderName(), f.Rule.ID, f.Rule.Label()
		}
		out.Cases = append(out.Cases, x)
	}
	ziele := s.zielNamen()
	folders, err := t.Source.Folders()
	if err == nil {
		ziele = zielNamen(folders)
	}
	for _, x := range t.Folders {
		name := func(path string) string {
			if path == "" {
				return t.FolderName(x.Key)
			}
			return ziele.name(path)
		}
		o := entwurfOrdner{Account: x.Account, Target: t.FolderName(x.Key), Folder: name(x.Path), Now: name(x.Now), New: x.New}
		if x.Conflict == nil {
			if !slices.Contains(out.Folders, o) { // several keys can lead to one folder
				out.Folders = append(out.Folders, o)
			}
			continue
		}
		k := entwurfKonflikt{ID: x.Conflict.ID, What: lang.T("Ordner bei %s", s.kontoName(x.Account)), Name: o.Target, Draft: o.Folder, Now: o.Now, Take: x.Conflict.Take}
		if !slices.ContainsFunc(out.Conflicts, func(y entwurfKonflikt) bool { return y.ID == k.ID }) {
			out.Conflicts = append(out.Conflicts, k)
		}
	}
	if len(s.setupMitKI()) > 0 && folders != nil && t.Problems == nil {
		groups, err := t.Source.Switches()
		if err != nil {
			return nil, err
		}
		x := gruppenAusgabe(groups[len(groups)-1:], folders)[0]
		out.NewSenders = &x
	}
	gilt := func(regeln string, orte map[string]string) bool {
		if t.Problems != nil || regeln != t.Source.Sum() {
			return false
		}
		for name, ort := range orte {
			i := slices.IndexFunc(list, func(k accounts.Account) bool { return k.Name == name })
			if i < 0 || ortVon(d.With(list[i])) != ort {
				return false
			}
		}
		return true
	}
	var aktuell *entwurfPlan
	if run != nil {
		out.Plan.Stale = run.entwurf.taken || !gilt(run.entwurf.regeln, run.entwurf.orte)
		if !out.Plan.Stale {
			aktuell = run.entwurf
		}
		if folders != nil && t.Problems == nil {
			out.Questions = s.entwurfFragen(run.entwurf, folders, d, list)
		}
	}
	out.Page = s.seiteAus(d, aktuell, gilt)
	return out, nil
}

// fehltEinKonto: there are accounts to sort the assistant was not to see.
func (s *server) fehltEinKonto(p *entwurfPlan) bool {
	names, err := s.regelKonten()
	return err == nil && slices.ContainsFunc(names, func(n string) bool {
		return !slices.ContainsFunc(p.konten, func(k entwurfKonto) bool { return k.Account == n })
	})
}

// entwurfNeu begins a draft; { newer: true } one with the newer supplied rules.
func (s *server) entwurfNeu(w http.ResponseWriter, r *http.Request) {
	var b struct{ Newer bool }
	if err := body(r, &b); err != nil {
		sendJSON(w, 400, apiError{Error: lang.T("Ungültige Anfrage: ") + err.Error()})
		return
	}
	if s.entwurf.box == nil {
		sendJSON(w, 404, apiError{Error: fehlertext(ruledraft.ErrNone)})
		return
	}
	start := s.entwurf.box.Start
	if b.Newer {
		start = s.entwurf.box.StartNewer
	}
	err := start()
	if err == nil {
		s.entwurfVergessen(true) // of a draft before this one
	}
	s.entwurfAntwort(w, err)
}

func (s *server) entwurfWeg(w http.ResponseWriter, r *http.Request) {
	if s.entwurf.box != nil {
		if d, err := s.entwurf.box.Open(); d == nil && err == nil {
			sendJSON(w, 404, apiError{Error: fehlertext(ruledraft.ErrNone)})
			return
		}
	} else if _, ok := s.entwurfOffen(w); !ok {
		return
	}
	if s.assistentArbeitet() { // it works in this folder
		sendJSON(w, 409, apiError{Error: lang.Word(belegtAssistent)})
		return
	}
	s.exklusiv(w, func() { // also one that cannot be read any more
		err := s.entwurf.box.Discard()
		if err == nil {
			s.entwurfVergessen(true)
		}
		s.entwurfAntwort(w, err)
	})
}

// entwurfEntscheiden: { "decide": { "<conflict>": "draft" | "now" } }
func (s *server) entwurfEntscheiden(w http.ResponseWriter, r *http.Request) {
	var b struct{ Decide map[string]string }
	if err := body(r, &b); err != nil {
		sendJSON(w, 400, apiError{Error: lang.T("Ungültige Anfrage: ") + err.Error()})
		return
	}
	if _, ok := s.entwurfOffen(w); !ok {
		return
	}
	for id, take := range b.Decide {
		if err := s.entwurf.box.Decide(id, take); err != nil {
			s.entwurfAntwort(w, err)
			return
		}
	}
	s.entwurfAntwort(w, nil)
}

// entwurfProbelauf tries the draft on all accounts its rules are for (regelKonten).
func (s *server) entwurfProbelauf(w http.ResponseWriter, r *http.Request) {
	d, ok := s.entwurfOffen(w)
	if !ok {
		return
	}
	names, err := s.regelKonten()
	if err == nil && len(names) == 0 {
		err = lang.Error("Kein Postfach wird sortiert. Eine Methode dafür wählst du unter „Postfächer“.")
	}
	if err == nil {
		err = s.pruefeRegelKonten(names)
	}
	if err != nil {
		sendJSON(w, 400, apiError{Error: fehlertext(err)})
		return
	}
	j, grund, err := s.entwurfLauf(d, names, nil)
	if err != nil {
		sendJSON(w, 400, apiError{Error: fehlertext(err)})
		return
	}
	antwortStart(w, j, grund)
}

// entwurfLauf plans every one of these accounts twice, with the rules of today and with the draft, on the same mails. grund: something else runs, so it
// has not started. scope: for the assistant (assistent.go), never out of spam or trash.
func (s *server) entwurfLauf(d *ruledraft.Draft, names []string, scope *search.Scope) (_ *job, grund string, err error) {
	list, err := s.Accounts.List()
	if err != nil {
		return nil, "", err
	}
	t, err := d.Try(list)
	if err != nil {
		return nil, "", err
	}
	if t.Problems != nil {
		return nil, "", lang.Errorf("So lässt sich der Entwurf nicht ausprobieren: %w", t.Problems[0])
	}
	erste, err := s.setupErste()
	if err != nil {
		return nil, "", err
	}
	einrichten := s.setupMitKI()
	if len(einrichten) > 0 { // in this order they get each other's folder names (ordnerFuerEntwurf)
		names = slices.Clone(names)
		slices.SortStableFunc(names, func(a, b string) int { return slices.Index(einrichten, a) - slices.Index(einrichten, b) })
	}
	since := ""
	j := &job{Kind: "dryrun", Account: "all", Since: &since, Draft: true}
	return j, s.startJob(j, func(ctx context.Context, j *job) error {
		heute := s.Rules()
		x := &entwurfPlan{at: time.Now(), regeln: t.Source.Sum(), orte: map[string]string{}, assistent: scope != nil, blick: map[string]*entwurfBlick{},
			ordner: map[string][]sorter.FolderInfo{}, inhalt: map[string]*ordnerInhalt{}}
		plans := map[string]*sorter.Plan{}
		var roh []entwurfRoh
		var davor []accounts.Account // of the setup, done with here
		for i, name := range names {
			s.setCurrent(j, name)
			s.fortschritt(j, phaseLesen, 0, 0)
			k := list[slices.IndexFunc(list, func(k accounts.Account) bool { return k.Name == name })]
			c, conf, err := s.verbinden(ctx, j, name)
			if err != nil {
				return err
			}
			if i == 0 { // before the first plan, because whom the owner wrote to from one account is known in the others too
				if err := s.vorabLesen(ctx, j, slices.DeleteFunc(slices.Clone(names), func(n string) bool { _, setup := erste[n]; return !setup })); err != nil {
					c.Logout()
					return err
				}
				s.fortschritt(j, phaseLesen, 0, 0)
			}
			c.OnRead = func(done, total int) { s.fortschritt(j, phaseLesen, done, total) }
			s.logf(j, "%s: lese und prüfe …", s.kontoName(name))
			pass := s.entwurfGelesen(k).Pass(c)
			if x.ordner[name], err = pass.ListFolders(ctx); err == nil && erste[name] && slices.Contains(einrichten, name) {
				var folders rules.Folders
				if folders, err = t.Source.Folders(); err == nil {
					d, err = s.ordnerFuerEntwurf(d, k, davor, x.ordner[name], folders)
				}
				davor = append(davor, k)
			}
			if err != nil {
				c.Logout()
				return cmp.Or(ctx.Err(), err)
			}
			neu := d.With(k)
			neueConf, blick := sorter.ConfOf(neu), &entwurfBlick{}
			if scope != nil {
				conf.Sources, neueConf.Sources = scopeQuellen(scope, name, conf.Sources), scopeQuellen(scope, name, neueConf.Sources)
			}
			total := 0
			plan := func(src rules.Source, conf sorter.Conf) (*sorter.Plan, rules.Folders, []*rules.Rule, error) {
				rs, err := src.Load(name)
				if err != nil {
					return nil, nil, nil, err
				}
				folders, err := src.Folders()
				if err != nil {
					return nil, nil, nil, err
				}
				origins, err := sorter.ReadOrigins(s.StateDir, name)
				if err != nil {
					return nil, nil, nil, err
				}
				var senders *search.Senders // whom the owner knows
				var early bool              // vorabBekannte
				if _, setup := erste[name]; setup {
					senders, early, blick.unsure, err = s.vorabBekannte(name, conf, folders)
				} else {
					senders, err = sorter.NewSenders(s.Search, s.Accounts, name, conf, folders)
				}
				if err != nil {
					return nil, nil, nil, err
				}
				unconfirmed := folders.Unconfirmed()
				if early {
					unconfirmed = rules.Folder{} // new senders are set aside only once there is a backup
				}
				newAside, err := src.SetsNewAside()
				if err != nil {
					return nil, nil, nil, err
				}
				conf.Since, total, blick.mails = "", 0, nil
				p, err := sorter.PlanAccount(ctx, sorter.PlanOptions{Account: name, Conf: conf, Limit: math.MaxInt, MaxBodyChecks: math.MaxInt, Client: pass, Rules: rs,
					Origins: origins, Judge: s.Search.Judge(name), Senders: senders, SentRead: early, Unconfirmed: unconfirmed, NewAside: newAside,
					OnRead: func(source string, m []sorter.Mail) {
						total += len(m)
						if scope != nil {
							blick.mails = append(blick.mails, blickMails{source, slices.Clone(m)})
						}
					},
					OnProgress: func(p sorter.Progress) { s.fortschritt(j, phaseText, p.Done, p.Total) }})
				return p, folders, rs, err
			}
			vorher, ordnerVorher, _, err := plan(heute, conf)
			var nachher *sorter.Plan
			var folders rules.Folders
			var regeln []*rules.Rule
			if err == nil {
				nachher, folders, regeln, err = plan(t.Source, neueConf)
			}
			var vgl entwurfVergleich
			if err == nil {
				heute := vorher
				if erste[name] {
					heute = &sorter.Plan{}
				}
				vgl = vergleiche(heute, nachher, zielNamen(ordnerVorher), zielNamen(folders), regeln)
				vgl.konto.First = erste[name]
				err = s.entwurfInhalte(ctx, c, x, name, neueConf, ordnerVorher, folders, vgl.mails)
			}
			c.Logout()
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil {
				return err
			}
			if err := s.ordnerNachPlan(name, vorher); err != nil {
				return err
			}
			x.unsure = x.unsure || blick.unsure && total > 0
			vgl.konto.Account, vgl.konto.Total = name, total
			x.konten, x.mails = append(x.konten, vgl.konto), append(x.mails, entwurfKontoMails{name, vgl.mails})
			x.orte[name], plans[name] = ortVon(neu), vgl.nur
			roh = append(roh, entwurfRoh{name: name, conf: neueConf, confHeute: conf, regeln: regeln, plan: nachher, zahlen: vgl.regeln})
			if scope != nil {
				blick.heute, blick.entwurf, blick.zieleHeute, blick.ziele, blick.ordner = vorher, nachher, zielNamen(ordnerVorher), zielNamen(folders), x.ordner[name]
				x.blick[name] = blick
			}
			s.mu.Lock()
			j.konten = append(j.konten, laufSort(name, nachher))
			s.mu.Unlock()
		}
		s.setCurrent(j, "")
		if err := x.sicht(heute, t.Source, roh); err != nil {
			return err
		}
		if err := s.alteRegeln(ctx, x, t.Source, roh); err != nil {
			return err
		}
		s.entwurfVergessen(false)
		s.mu.Lock()
		defer s.mu.Unlock()
		now := time.Now()
		run := &dryRun{id: newID(), expiresAt: now.Add(planTTL), account: "all", names: names, plans: plans, konten: j.konten, entwurf: x}
		s.dryRuns[run.id] = run
		j.DryRunID, j.CreatedAt, j.ExpiresAt = run.id, isoNow(), run.expiresAt.UTC().Format("2006-01-02T15:04:05.000Z")
		return nil
	}), nil
}

// scopeQuellen: the folders an account sorts, without spam and trash.
func scopeQuellen(scope *search.Scope, account string, sources []string) []string {
	if sources == nil {
		sources = []string{"INBOX"}
	}
	return slices.DeleteFunc(slices.Clone(sources), func(f string) bool { return !scope.Folder(account, f) })
}

// entwurfGelesen: what earlier passes read of this account.
func (s *server) entwurfGelesen(k accounts.Account) *sorter.Kept {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := &s.entwurf
	if e.gelesen == nil {
		e.gelesen = map[string]*sorter.Kept{}
	}
	key := k.Name + "|" + k.Imap.User + "|" + k.Imap.Host
	if e.gelesen[key] == nil {
		e.gelesen[key] = &sorter.Kept{}
	}
	if e.vergiss != nil {
		e.vergiss.Stop()
	}
	e.vergiss = time.AfterFunc(planTTL, func() {
		s.mu.Lock()
		e.gelesen, e.inhalt = nil, nil
		s.mu.Unlock()
	})
	return e.gelesen[key]
}

// entwurfVergleich: what is different with the draft in an account.
type entwurfVergleich struct {
	konto  entwurfKonto
	regeln map[string]*entwurfZiel // rule of the draft -> its mails
	mails  []entwurfMail
	nur    *sorter.Plan // that of the draft with only these mails
}

func vergleiche(vorher, nachher *sorter.Plan, zieleVorher, ziele zielNamen, regeln []*rules.Rule) entwurfVergleich {
	var k entwurfKonto
	places, keys, zahlen := rules.Folders(ziele).Places(), map[string]string{}, map[string]*entwurfZiel{}
	for _, r := range regeln {
		if keys[r.ID] == "" {
			keys[r.ID] = platzKey(places, r.Folder)
		}
	}
	type wo struct {
		source string
		uid    uint32
	}
	heute := map[wo]sorter.Item{}
	for _, q := range vorher.Sources {
		for _, it := range q.Items {
			heute[wo{q.Source, it.UID}] = it
		}
	}
	mails, skip, n := []entwurfMail{}, map[int]bool{}, 0
	for _, q := range nachher.Sources {
		for _, it := range q.Items {
			alt, sortiert := heute[wo{q.Source, it.UID}]
			delete(heute, wo{q.Source, it.UID})
			n++
			z := zahlen[it.RuleID]
			if z == nil {
				z = &entwurfZiel{}
				zahlen[it.RuleID] = z
			}
			if sortiert && alt.Dest == it.Dest {
				skip[n-1] = true
				k.Same++
				z.Same++
				continue
			}
			m := entwurfMail{ID: len(mails), Folder: ziele.name(it.Dest), NewFolder: slices.Contains(nachher.ToCreate, it.Dest), Rule: it.RuleID,
				From: it.From, Subject: it.Subject, Date: isoZeit(it.Date), MessageID: midVon(it.MessageID), Key: keys[it.RuleID], via: it.Via}
			if m.Key == "" { // put aside by Mail-Tools itself
				m.Key = platzKey(places, rules.UnconfirmedKey)
			}
			if sortiert {
				m.Was = zieleVorher.name(alt.Dest)
				k.Other++
				z.Other++
			} else {
				k.New++
				z.New++
			}
			mails = append(mails, m)
		}
	}
	for _, it := range heute {
		mails = append(mails, entwurfMail{ID: -1, Was: zieleVorher.name(it.Dest), Rule: it.RuleID, From: it.From, Subject: it.Subject, Date: isoZeit(it.Date), MessageID: midVon(it.MessageID)})
		k.Stay++
	}
	slices.SortFunc(mails, func(a, b entwurfMail) int {
		return cmp.Or(strings.Compare(b.Date, a.Date), cmp.Compare(a.ID, b.ID), strings.Compare(a.From+a.Subject, b.From+b.Subject))
	})
	return entwurfVergleich{k, zahlen, mails, nachher.Without(skip, nil)}
}

// entwurfMails: the mails behind the numbers.
func (s *server) entwurfMails(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	d := s.entwurfDryRun()
	s.mu.Unlock()
	if d == nil || d.id != r.URL.Query().Get("dryRunId") {
		sendJSON(w, 410, apiError{Error: lang.T("Der Probelauf ist abgelaufen. Bitte noch einmal starten.")})
		return
	}
	sendJSON(w, 200, d.entwurf.mails)
}

// entwurfUebernehmen makes the draft apply. A dry run made with it can move the mails from now on.
func (s *server) entwurfUebernehmen(w http.ResponseWriter, r *http.Request) {
	var b struct{ Token string }
	if err := body(r, &b); err != nil {
		sendJSON(w, 400, apiError{Error: lang.T("Ungültige Anfrage: ") + err.Error()})
		return
	}
	d, ok := s.entwurfOffen(w)
	if !ok {
		return
	}
	if s.assistentArbeitet() {
		sendJSON(w, 409, apiError{Error: lang.Word(belegtAssistent)})
		return
	}
	s.exklusiv(w, func() { // no run may be under way: it would go by the rules and folders of before
		vorher, vorherErr := s.Rules().Every()
		title, err := s.entwurf.box.TakeOver(b.Token)
		if err != nil {
			s.entwurfAntwort(w, err)
			return
		}
		if vorherErr == nil {
			if err := s.orteNachEntwurf(r.Context(), vorher); err != nil {
				fmt.Fprintln(os.Stderr, "rule-folders.json:", err) // the rules apply all the same; the next run writes it down
			}
		}
		s.mu.Lock()
		run := s.entwurfDryRun()
		s.mu.Unlock()
		if folders, err := s.Rules().Folders(); err == nil {
			for name := range d.Folders { // other previews still name the folders of before
				if k, err := s.Accounts.Get(name); err == nil {
					s.vorschauenNachOrdner(k, folders)
				}
			}
		}
		s.entwurfVergessen(true)
		if run != nil {
			x, neu := *run.entwurf, *run // a stored dry run never changes, somebody may be reading it
			x.taken, x.version = true, title
			neu.entwurf, neu.expiresAt = &x, time.Now().Add(planTTL)
			if s.entwurfGilt(&x) == nil {
				s.mu.Lock()
				s.dryRuns[neu.id] = &neu
				s.mu.Unlock()
			} else {
				run = nil
			}
		}
		if err := s.setupUebernommen(run); err != nil {
			fmt.Fprintln(os.Stderr, "setup.json:", err) // the rules apply all the same; the assistant offers its choice again
		}
		out, err := s.entwurfStand()
		if err != nil {
			regelFehler(w, err)
			return
		}
		sendJSON(w, 200, map[string]any{"title": title, "stand": out})
	})
}

// entwurfGilt: the plan can move the mails; otherwise why not.
func (s *server) entwurfGilt(x *entwurfPlan) error {
	if !x.taken {
		return lang.Error("Der Entwurf gilt noch nicht. Erst übernehmen, dann verschieben.")
	}
	err := lang.Error("Seit dem Probelauf haben sich die Regeln oder die Ordner geändert. Was jetzt gilt, zeigt „Neu sortieren …“ unter „Postfächer“.")
	if s.Rules().Sum() != x.regeln {
		return err
	}
	for name, ort := range x.orte {
		if k, e := s.Accounts.Get(name); e != nil || ortVon(k) != ort {
			return err
		}
	}
	return nil
}

// entwurfVerschieben moves the mails of the dry run without the ones unticked, in the accounts sorted on the server. The others were tried as well
// (regelKonten), and stay as they are.
func (s *server) entwurfVerschieben(w http.ResponseWriter, r *http.Request) {
	var b struct {
		DryRunID string
		Exclude  map[string][]int
	}
	if err := bodyBis(r, &b, 8<<20); err != nil {
		sendJSON(w, 400, apiError{Error: lang.T("Ungültige Anfrage: ") + err.Error()})
		return
	}
	j, status, err := s.startApply(anwenden{dryRunID: b.DryRunID, weg: b.Exclude, eigenerLauf: true, entwurf: true, danach: func(j *job) {
		if s.SetupFile == "" || !s.setupLesen().neueInstallation() {
			return
		}
		if err := s.setupNachEntwurf(j); err != nil {
			j.Log = append(j.Log, lang.T("Der Stand der Einrichtung ließ sich nicht speichern: ")+fehlertext(err))
		}
	}})
	if err != nil {
		sendJSON(w, status, apiError{Error: err.Error()})
		return
	}
	sendJSON(w, 200, map[string]string{"id": j.ID})
}

// regelnFuer: the rules and the settings of the account for the choice of folders, those of today or (?entwurf) those of the draft.
func (s *server) regelnFuer(r *http.Request, k accounts.Account) (rules.Source, accounts.Account, error) {
	if !r.URL.Query().Has("entwurf") {
		return s.Rules(), k, nil
	}
	if s.entwurf.box == nil {
		return rules.Source{}, k, ruledraft.ErrNone
	}
	d, err := s.entwurf.box.Open()
	if err == nil && d == nil {
		err = ruledraft.ErrNone
	}
	if err != nil {
		return rules.Source{}, k, err
	}
	t, err := d.Try([]accounts.Account{k})
	if err == nil && t.Problems != nil {
		err = lang.Errorf("Der Entwurf hat noch einen Fehler: %w", t.Problems[0])
	}
	if err != nil {
		return rules.Source{}, k, err
	}
	return t.Source, d.With(k), nil
}
