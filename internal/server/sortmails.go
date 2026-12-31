package server

import (
	"errors"
	"net/http"
	"path"
	"slices"
	"strings"
	"time"

	"mail-tools/internal/backup"
	"mail-tools/internal/lang"
	"mail-tools/internal/sorter"
)

// --- API: the mails behind the numbers. The lists are requests of their own, not part of the job: the interface asks for
// the job every second, and a list can hold thousands of mails.

// vorschauMail: a mail the dry run would move. ID is its position in the plan of the account (sorter.Plan.Without).
type vorschauMail struct {
	ID        int    `json:"id"`
	Folder    string `json:"folder"`
	NewFolder bool   `json:"newFolder,omitempty"` // moving creates the folder
	Rule      string `json:"rule"`
	Content   bool   `json:"content,omitempty"`
	From      string `json:"from"`
	Subject   string `json:"subject"`
	Date      string `json:"date,omitempty"`
	Source    string `json:"source,omitempty"` // of a folder sorted again: its name
	Filed     bool   `json:"filed,omitempty"`  // and the mail was not put there by a run (sorter.Item.Filed)

	Way []string `json:"way,omitempty"` // by rules for folders: where it lies and the folders between there and Folder

	Offered bool   `json:"offered,omitempty"` // it moves only if the owner ticks it
	Why     string `json:"why,omitempty"`     // out of spam or trash: what the check found (sorter.Why…)
	WhyRule string `json:"whyRule,omitempty"` // the spam rule that matches
	Trash   bool   `json:"trash,omitempty"`   // with Why: it lies in the trash, not in spam

	OnlyBackup bool `json:"onlyBackup,omitempty"` // of an account sorted on the server: it is not there any more

	MessageID string `json:"messageId,omitempty"` // names it for mailStelle
	Path      string `json:"path,omitempty"`      // of a mail in the backup: its folder there, which names it for mailStelle
}

func midVon(m *string) string {
	if m == nil {
		return ""
	}
	return *m
}

// bleibtMail: a mail the dry run leaves where it is.
type bleibtMail struct {
	From    string `json:"from"`
	Subject string `json:"subject"`
	Date    string `json:"date,omitempty"`
	Star    bool   `json:"star,omitempty"`
	ByHand  bool   `json:"byHand,omitempty"`  // the owner put it back there (korrektur.go)
	Rule    string `json:"rule,omitempty"`    // the own rule that wants it in the inbox, or with Group the one that would move it
	Group   string `json:"group,omitempty"`   // the group of that rule, switched off
	Gone    string `json:"gone,omitempty"`    // the folder that rule sorts into, not there any more
	Known   bool   `json:"known,omitempty"`   // the owner knows the sender, so that spam rule does not count
	Until   string `json:"until,omitempty"`   // it only waits there so long, by that rule or because none matches before
	Read    bool   `json:"read,omitempty"`    // it only waits there until the owner has read it (with Until: not before that either)
	Then    string `json:"then,omitempty"`    // the folder it goes to after that; with Group none, because that is switched off
	Suggest bool   `json:"suggest,omitempty"` // that rule only suggests to move it to Then
	In      string `json:"in,omitempty"`      // it waits in this folder, by a rule for it, and not in the default folder

	MessageID string `json:"messageId,omitempty"` // names it for mailStelle

	thenRule string // the rule that sorts it there
}

type vorschauKonto struct {
	Account string         `json:"account"`
	Home    string         `json:"home,omitempty"` // the default folder, where what stays lies, if it is not the inbox
	Mails   []vorschauMail `json:"mails"`          // newest first
	Stay    []bleibtMail   `json:"stay"`           // newest first
}

func isoZeit(t *time.Time) string {
	if t == nil || t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

// via: the folders a mail passed, by their names.
func (z zielNamen) via(hops []sorter.Hop) (out []string) {
	for _, h := range hops {
		out = append(out, z.name(h.Folder))
	}
	return out
}

func (z zielNamen) vorschau(name string, p *sorter.Plan) vorschauKonto {
	k := vorschauKonto{Account: name, Mails: []vorschauMail{}, Stay: []bleibtMail{}}
	for _, s := range p.Sources {
		if !s.Own && k.Home == "" && !istPosteingang(s.Source) {
			k.Home = z.name(s.Source)
		}
		for _, it := range s.Items {
			m := vorschauMail{ID: len(k.Mails), Folder: z.name(it.Dest), NewFolder: slices.Contains(p.ToCreate, it.Dest),
				Rule: it.RuleID, Content: it.ByContent, From: it.From, Subject: it.Subject, Date: isoZeit(it.Date), MessageID: midVon(it.MessageID)}
			if s.Own || len(it.Via) > 0 {
				m.Way = append([]string{z.name(s.Source)}, z.via(it.Via)...)
			}
			k.Mails = append(k.Mails, m)
		}
	}
	bleibt := func(m sorter.Mail) bleibtMail {
		return bleibtMail{From: m.From, Subject: m.Subject, Date: isoZeit(m.Date), MessageID: midVon(m.MessageID)}
	}
	for _, m := range p.Unmatched {
		k.Stay = append(k.Stay, bleibt(m))
	}
	for _, m := range p.Starred {
		b := bleibt(m)
		b.Star = true
		k.Stay = append(k.Stay, b)
	}
	for _, m := range p.Kept {
		b := bleibt(m)
		b.ByHand = true
		k.Stay = append(k.Stay, b)
	}
	for _, m := range p.Stay {
		b := bleibt(m.Mail)
		b.Rule = m.RuleID
		k.Stay = append(k.Stay, b)
	}
	wartet := func(m sorter.StayMail, in string) {
		b := bleibt(m.Mail)
		b.Rule, b.Group, b.Until, b.Read, b.thenRule, b.In = m.RuleID, m.Group, isoZeit(&m.Until), m.Read, m.Then, in
		if m.Folder != "" {
			b.Then = z.name(m.Folder)
		}
		k.Stay = append(k.Stay, b)
	}
	for _, m := range p.Waiting {
		wartet(m, "")
	}
	for _, m := range p.Later {
		wartet(m, z.name(m.Source))
	}
	for _, m := range p.Suggest {
		b := bleibt(m.Mail)
		b.Rule, b.Suggest, b.Then = m.RuleID, true, z.name(m.Folder)
		k.Stay = append(k.Stay, b)
	}
	for _, m := range p.Off {
		b := bleibt(m.Mail)
		b.Rule, b.Group = m.RuleID, m.Group
		k.Stay = append(k.Stay, b)
	}
	for _, m := range p.Gone {
		b := bleibt(m.Mail)
		b.Rule, b.Gone = m.RuleID, z.name(m.Folder)
		k.Stay = append(k.Stay, b)
	}
	for _, m := range p.Spared {
		b := bleibt(m.Mail)
		b.Rule, b.Known = m.RuleID, true
		k.Stay = append(k.Stay, b)
	}
	slices.SortStableFunc(k.Mails, func(a, b vorschauMail) int { return strings.Compare(b.Date, a.Date) })
	slices.SortStableFunc(k.Stay, func(a, b bleibtMail) int { return strings.Compare(b.Date, a.Date) })
	return k
}

// vorschauSeite: a dry run as the page shows it, with what is asked before moving (Backup). neu: folders sorted again; the mails without a
// rule are left out of the list then, they are most of what lies there.
func (s *server) vorschauSeite(ziele zielNamen, name string, p *sorter.Plan, neu bool) vorschauKonto {
	gezeigt := *p
	if neu {
		gezeigt.Unmatched = nil
	}
	type stelle struct {
		sorter.Item
		source string
	}
	var alle []stelle // by ID
	for _, src := range p.Sources {
		for _, it := range src.Items {
			alle = append(alle, stelle{it, src.Source})
		}
	}
	k := ziele.vorschau(name, &gezeigt)
	if neu {
		k.Home = "" // the folders are any
	}
	for i := range k.Mails {
		m := &k.Mails[i]
		it := alle[m.ID]
		if neu {
			m.Source, m.Filed, m.Offered = ziele.name(it.source), it.Filed, it.Offered
			m.Why, m.WhyRule, m.Trash = it.Why, it.WhyRule, it.Why != "" && sorter.IsTrash(p.Folders, it.source)
		}
	}
	return k
}

// sorterVorschau: the mails of a dry run that can still be applied.
func (s *server) sorterVorschau(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	d := s.dryRuns[r.PathValue("id")]
	s.mu.Unlock()
	if d == nil || d.agent != "" || d.setup != nil || d.entwurf != nil {
		sendJSON(w, 404, apiError{Error: lang.T("Den Vergleich gibt es nicht mehr. Bitte neu vergleichen.")})
		return
	}
	ziele := s.zielNamen()
	out := []vorschauKonto{} // a dry run never changes once it is stored
	for _, name := range d.names {
		k := s.vorschauSeite(ziele, name, d.plans[name], d.neu != nil)
		d.imBackup[name].vorschau(ziele, &k)
		out = append(out, k)
	}
	sendJSON(w, 200, out)
}

// vorschau adds the mails that would move in the backup. Their positions go on after those on the server (ohneAbgewaehlte).
func (b *neuImBackup) vorschau(z zielNamen, k *vorschauKonto) {
	ab := len(k.Mails)
	for i, it := range b.items() {
		m := vorschauMail{ID: ab + i, Folder: z.name(it.ToMailbox), Rule: sorter.BackRule, From: it.From, Subject: it.Subject, Date: isoZeit(&it.Date),
			Source: z.name(path.Dir(it.Rel)), Filed: it.Offered, Offered: it.Offered, OnlyBackup: !b.allein, NewFolder: b.neuerOrdner(it.ToMailbox), Path: it.Rel}
		if it.Rule != nil {
			m.Rule, m.Content = *it.Rule, it.ByContent
		}
		k.Mails = append(k.Mails, m)
	}
	slices.SortStableFunc(k.Mails, func(a, b vorschauMail) int { return strings.Compare(b.Date, a.Date) })
}

// neuerOrdner: an account sorted only in the backup has no such folder yet. Of the others the server says that.
func (b *neuImBackup) neuerOrdner(folder string) bool {
	_, da := backup.CountIn(b.counts, folder)
	return b.allein && !da && !strings.EqualFold(folder, "INBOX")
}

// ohneAbgewaehlte: the plans of the dry run without the unticked mails (positions by account), and without the offers (sorter.Item.Offered)
// but for those in dazu. The positions of the mails in the backup go on after those on the server; imBackup has only plans with mails to move. Anything the
// dry run does not know is an error: better move nothing than a mail that was meant to stay.
func (d *dryRun) ohneAbgewaehlte(weg, dazu map[string][]int) (plans map[string]*sorter.Plan, imBackup map[string]*backup.ResortPlan, err error) {
	for _, wahl := range []map[string][]int{weg, dazu} {
		for name, ids := range wahl {
			p := d.plans[name]
			if p == nil {
				return nil, nil, errors.New(lang.T("Abgewählt sind Mails eines Postfachs, das nicht in der Vorschau steht: ") + name)
			}
			alle := p.Moved + p.Offered + len(d.imBackup[name].items())
			if slices.ContainsFunc(ids, func(id int) bool { return id < 0 || id >= alle }) {
				return nil, nil, lang.Error("Abgewählt sind Mails, die nicht im Vergleich stehen. Bitte neu vergleichen.")
			}
		}
	}
	menge := func(ids []int, ab int) map[int]bool {
		m := map[int]bool{}
		for _, id := range ids {
			m[id-ab] = true
		}
		return m
	}
	plans, imBackup = map[string]*sorter.Plan{}, map[string]*backup.ResortPlan{}
	angebote, n := 0, 0
	for name, p := range d.plans {
		plans[name] = p.Without(menge(weg[name], 0), menge(dazu[name], 0))
		angebote, n = angebote+p.Offered, n+plans[name].Moved
		if len(d.imBackup[name].items()) == 0 {
			continue
		}
		ab := p.Moved + p.Offered
		b := d.imBackup[name].plan.Without(menge(weg[name], ab), menge(dazu[name], ab))
		angebote, n = angebote+d.imBackup[name].plan.Offered, n+len(b.Items)
		if len(b.Items) > 0 {
			imBackup[name] = b
		}
	}
	if n == 0 && (len(weg) > 0 || angebote > 0) {
		return nil, nil, lang.Error("Keine Mail ausgewählt.")
	}
	return plans, imBackup, nil
}

// laufMail: a mail an earlier run moved.
type laufMail struct {
	Folder    string   `json:"folder"`
	Rule      string   `json:"rule"`
	From      string   `json:"from"`
	Subject   string   `json:"subject"`
	MessageID string   `json:"messageId,omitempty"` // names it for „Falscher Ordner“, which needs one
	ByHand    *vonHand `json:"byHand,omitempty"`    // where the owner has put it since
	Via       []string `json:"via,omitempty"`       // the folders whose rules sent it on to Folder
}

type laufMails struct {
	Account string     `json:"account"`
	RunID   string     `json:"runId"`
	Undone  bool       `json:"undone,omitempty"`
	Mails   []laufMail `json:"mails"`           // newest first
	Total   int        `json:"total,omitempty"` // with ?seit=: mails of the whole run, also those before that place
	Filed   bool       `json:"filed,omitempty"` // no run: filed in the backup when they were saved. Then Total is all of them, and Mails the newest (gefiledMax)

	InBackup *kontoImBackup `json:"inBackup,omitempty"` // with ?zeitraum=: a run that moved mails in the backup alone; it has no Mails
}

const laufMailsMax = 200 // runs in one request

func (z zielNamen) lauf(l *sorter.RunMails) laufMails {
	o := laufMails{Account: l.Account, RunID: l.RunID, Undone: l.Undone, Mails: []laufMail{}}
	for _, m := range slices.Backward(l.Mails) {
		o.Mails = append(o.Mails, z.mail(m))
	}
	return o
}

func (z zielNamen) mail(m sorter.MovedMail) laufMail {
	return laufMail{z.name(m.Dest), m.Rule, m.From, m.Subject, m.MessageID, z.vonHand(m.ByHand), z.via(m.Via)}
}

// sorterRunMails: what earlier runs moved, from the log (?run=<account>|<runId>, repeatable, ?seit=<place>, gesehen.go, or ?zeitraum=<from>..<to>, laufzeitraum.go).
func (s *server) sorterRunMails(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Has("seit") {
		s.sorterMailsSeit(w, r.URL.Query().Get("seit"), r.URL.Query().Get("backup"))
		return
	}
	if r.URL.Query().Has("zeitraum") {
		s.sorterMailsZeitraum(w, r.URL.Query().Get("zeitraum"))
		return
	}
	var keys []sorter.RunKey
	for _, v := range r.URL.Query()["run"] {
		account, runID, ok := strings.Cut(v, "|")
		if !ok || account == "" || runID == "" {
			sendJSON(w, 400, apiError{Error: lang.T("Postfach und Lauf angeben.")})
			return
		}
		if k := (sorter.RunKey{Account: account, RunID: runID}); !slices.Contains(keys, k) {
			keys = append(keys, k)
		}
	}
	if len(keys) == 0 || len(keys) > laufMailsMax {
		sendJSON(w, 400, apiError{Error: lang.T("Einen bis %d Läufe angeben.", laufMailsMax)})
		return
	}
	runs, err := sorter.MailsOf(s.StateDir, keys)
	if err != nil {
		sendJSON(w, 500, apiError{Error: fehlertext(err)})
		return
	}
	ziele := s.zielNamen()
	out := []laufMails{}
	for _, l := range runs {
		out = append(out, ziele.lauf(l))
	}
	sendJSON(w, 200, out)
}
