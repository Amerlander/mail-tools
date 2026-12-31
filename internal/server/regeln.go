package server

import (
	"cmp"
	"context"
	"errors"
	"math"
	"net/http"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"mail-tools/internal/backup"
	"mail-tools/internal/lang"
	"mail-tools/internal/rules"
	"mail-tools/internal/search"
	"mail-tools/internal/sorter"
)

// --- API: the own rules (eigene-regeln.json, internal/rules/own.go): list, create, change, delete, and what a
// rule would do with the mails in the backup before it is saved. Nothing here moves a mail; a rule applies from the
// next run on.

const (
	regelProbe     = 500 // newest hits that are read from their files and compared with the other rules
	regelBeispiele = 5
)

// regelKoepfe: newest mails whose headers are read, where the index alone cannot tell whether the rule applies. A variable for the tests.
var regelKoepfe = 2000

// regelFehler: 400 for input that cannot be saved (with the field), 404 for a rule that is gone.
func regelFehler(w http.ResponseWriter, err error) {
	var in *rules.InputError
	switch {
	case errors.As(err, &in):
		sendJSON(w, 400, apiError{Error: fehlertext(err), Field: in.Field})
	case errors.Is(err, rules.ErrNoOwnRule), errors.Is(err, rules.ErrNoRule):
		sendJSON(w, 404, apiError{Error: fehlertext(err)})
	default:
		sendJSON(w, 500, apiError{Error: fehlertext(err)})
	}
}

func (s *server) regelnEigene(w http.ResponseWriter, r *http.Request) {
	rs, err := s.Rules().AllOwn()
	if err != nil {
		regelFehler(w, err)
		return
	}
	sendJSON(w, 200, s.regelAnsicht(rs, ""))
}

func (s *server) regelSpeichern(w http.ResponseWriter, r *http.Request) {
	var b struct {
		rules.OwnRule
		All bool `json:"all"` // with In: also for the mails that lie in the folder already
	}
	if err := body(r, &b); err != nil {
		sendJSON(w, 400, apiError{Error: lang.T("Ungültige Anfrage: ") + err.Error()})
		return
	}
	if err := s.regelKonto(b.Account); err != nil {
		regelFehler(w, err)
		return
	}
	id := r.PathValue("id") // none: a new rule
	var vorher *rules.Rule
	if b.In != "" {
		rule, err := s.regelProbeweise(id, b.OwnRule)
		if err == nil {
			err = s.ortPruefen(rule)
		}
		var rs []*rules.Rule
		if err == nil {
			rs, err = s.Rules().AllOwn()
		}
		if err != nil {
			regelFehler(w, err)
			return
		}
		if i := slices.IndexFunc(rs, func(r *rules.Rule) bool { return r.ID == id }); i >= 0 {
			vorher = rs[i]
		}
	}
	rule, err := s.Rules().SaveOwn(id, b.OwnRule)
	if err == nil {
		err = s.ortMerken(r.Context(), vorher, rule, b.All)
	}
	if err != nil {
		regelFehler(w, err)
		return
	}
	sendJSON(w, 200, s.regelAnsicht([]*rules.Rule{rule}, "")[0])
}

// absenderSpam: „Als Spam markieren“ under „Braucht dich“. An own rule like any other, for exactly this address, that
// moves its mails to the spam folder for advertising; deleting the rule takes the mark back.
func (s *server) absenderSpam(w http.ResponseWriter, r *http.Request) {
	var b struct{ Address string }
	if err := body(r, &b); err != nil {
		sendJSON(w, 400, apiError{Error: lang.T("Ungültige Anfrage: ") + err.Error()})
		return
	}
	if strings.TrimSpace(b.Address) == "" {
		sendJSON(w, 400, apiError{Error: lang.T("Es fehlt die Adresse des Absenders.")})
		return
	}
	src := s.Rules().Titled(func(string) string { return lang.T("Als Spam markiert: ") + strings.TrimSpace(b.Address) })
	rule, err := src.SaveOwn("", rules.FromAddress(b.Address, rules.SpamKey))
	if err != nil {
		regelFehler(w, err)
		return
	}
	sendJSON(w, 200, s.regelAnsicht([]*rules.Rule{rule}, "")[0])
}

// regelKonto: a rule for an account that does not exist would never apply.
func (s *server) regelKonto(account string) error {
	if account == "" {
		return nil
	}
	konten, err := s.Accounts.List()
	if err != nil {
		return err
	}
	for _, k := range konten {
		if k.Name == account {
			return nil
		}
	}
	return &rules.InputError{Field: "account", Msg: lang.T("Unbekanntes Postfach: ") + account}
}

func (s *server) regelLoeschen(w http.ResponseWriter, r *http.Request) {
	if err := s.Rules().DeleteOwn(r.PathValue("id")); err != nil {
		regelFehler(w, err)
		return
	}
	sendJSON(w, 200, map[string]bool{"ok": true})
}

// regelVorschau: what a rule would catch in the backup.
type regelVorschau struct {
	Total    int             `json:"total"`   // mails in the backup the rule applies to
	Checked  int             `json:"checked"` // the newest of them, compared with the other rules
	Earlier  int             `json:"earlier"` // of those: another own rule comes first, this one has no say
	Other    []andereRegel   `json:"other"`   // of those: rules that sort them now
	Examples []regelBeispiel `json:"examples"`

	// For a rule that asks for the kind of mail or the origin of the sender
	Newest int  `json:"newest,omitempty"` // there were too many to look at: Total is what the rule applies to among the newest so many that may match
	Known  *int `json:"known,omitempty"`  // of Total: from senders the owner knows; nil if that cannot be told

	// For a rule that asks for mails that were read
	Held int `json:"held,omitempty"` // of Checked: they stay in the inbox while they are unread. All, unless an own rule in front puts them among the spam

	// For a rule that asks for old mails. The backup does not know when a mail arrived, so its date has to do
	Young  int           `json:"young,omitempty"`  // more mails that meet the rest of the conditions, but are not old enough yet; not in Total
	Sooner []andereRegel `json:"sooner,omitempty"` // of Checked: rules that sort them before they are old enough, so this one never gets them. Not in Other
}

type andereRegel struct {
	Rule       string `json:"rule"`
	FolderPath string `json:"folderPath"`
	Own        bool   `json:"own,omitempty"`
	N          int    `json:"n"`
}

type regelBeispiel struct {
	ID      int64  `json:"id,omitempty"` // in the search index; an agent gets none
	Account string `json:"account"`
	Folder  string `json:"folder"` // in the backup
	From    string `json:"from"`
	Subject string `json:"subject"`
	Date    string `json:"date,omitempty"`
	Rule    string `json:"rule,omitempty"` // the rule that sorts it now
}

func (s *server) regelVorschau(w http.ResponseWriter, r *http.Request) {
	var b struct {
		ID string `json:"id"` // the rule being changed, empty for a new one
		rules.OwnRule
	}
	if err := body(r, &b); err != nil {
		sendJSON(w, 400, apiError{Error: lang.T("Ungültige Anfrage: ") + err.Error()})
		return
	}
	if b.Folder == "" {
		b.Folder = rules.InboxKey // the preview does not depend on it, and it is chosen last
		if b.In != "" {
			b.Folder = rules.SpamKey // a rule for a folder leaves nothing in the inbox
		}
	}
	if err := s.regelKonto(b.Account); err != nil {
		regelFehler(w, err)
		return
	}
	rule, err := s.regelProbeweise(b.ID, b.OwnRule)
	if err != nil {
		regelFehler(w, err)
		return
	}
	if s.Search == nil {
		sucheFehler(w, &search.Error{Status: 409, Msg: lang.T("Noch kein Suchindex vorhanden.")})
		return
	}
	v, err := s.regelTreffer(r.Context(), rule, s.sucheFuer(rule), true)
	if err != nil {
		var se *search.Error
		if errors.As(err, &se) {
			sucheFehler(w, err)
			return
		}
		regelFehler(w, err)
		return
	}
	sendJSON(w, 200, v)
}

// mailsWie finds the mails a rule applies to: search.MailsMatching, or for an agent only those it may see.
type mailsWie func(ctx context.Context, account string, match func(*rules.Message) bool, files int) ([]search.RuleMail, error)

// regelProbeweise: the rule as it would be if it were saved.
func (s *server) regelProbeweise(id string, o rules.OwnRule) (*rules.Rule, error) {
	src := s.Rules()
	folders, err := src.Folders()
	if err != nil {
		return nil, err
	}
	kinds, err := src.Kinds()
	if err != nil {
		return nil, err
	}
	return o.Compile(id, folders, kinds...)
}

// parallel runs fn for 0 to n-1, several at a time, until ctx ends.
func parallel(ctx context.Context, n int, fn func(i int)) error {
	jobs := make(chan int)
	var wg sync.WaitGroup
	for range min(8, runtime.NumCPU()) {
		wg.Go(func() {
			for i := range jobs {
				fn(i)
			}
		})
	}
	for i := range n {
		if ctx.Err() != nil {
			break
		}
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	return ctx.Err()
}

// regelMails: the mails in the backup the rule applies to, newest first. Where the index cannot tell, the headers of the newest
// decide; then newest says among how many, if there are more. The backup does not say what was read: all are taken to be as the rule wants them.
func (s *server) regelMails(ctx context.Context, rule *rules.Rule, suche mailsWie) (mails []search.RuleMail, newest int, err error) {
	files, heads, open, unread := regelProbe, regelKoepfe, false, rule.ReadState() == rules.Unread
	if rule.AsksDated() {
		heads = math.MaxInt // a mail dated far back is never among the newest, so that would be no answer
	}
	if rule.Uses(rules.FieldKind) || rule.Uses(rules.FieldOrigin) || rule.AsksDated() {
		files = heads
	}
	mails, err = suche(ctx, rule.Account, func(m *rules.Message) bool {
		m.Unread = unread
		may, sure := rule.When.Indexed(m)
		open = open || may && !sure
		return may
	}, files)
	if err != nil || !open {
		return mails, 0, err
	}
	if len(mails) > heads {
		mails, newest = mails[:heads], heads
	}
	hits := make([]bool, len(mails))
	judges := s.judges(mails)
	if err := parallel(ctx, len(mails), func(i int) {
		if mails[i].File == "" { // moved since the index was updated: nobody can tell
			return
		}
		msg, err := backup.ReadMessage(mails[i].File, judges[mails[i].Account])
		if err == nil {
			msg.Unread = unread
			hits[i] = rule.When.Matches(msg)
		}
	}); err != nil {
		return nil, 0, err
	}
	out := []search.RuleMail{}
	for i, m := range mails {
		if hits[i] {
			out = append(out, m)
		}
	}
	return out, newest, nil
}

// judges of the accounts these mails are in
func (s *server) judges(mails []search.RuleMail) map[string]*search.Judge {
	out := map[string]*search.Judge{}
	for _, m := range mails {
		if out[m.Account] == nil {
			out[m.Account] = s.Search.Judge(m.Account)
		}
	}
	return out
}

// bekannte: whom the owner knows in this account; nil if that cannot be told, also for an account that is gone while its backup is
// still there.
func (s *server) bekannte(account string) (*search.Senders, error) {
	k, err := s.Accounts.Get(account)
	if err != nil {
		return nil, nil
	}
	folders, err := s.Rules().Folders()
	if err != nil {
		return nil, err
	}
	return sorter.NewSenders(s.Search, s.Accounts, account, sorter.Conf{FolderPaths: k.Sorter.FolderPaths}, folders)
}

// regelBekannte: how many of the mails are from senders the owner knows, nil if that cannot be told for one of their accounts.
func (s *server) regelBekannte(mails []search.RuleMail) (*int, error) {
	n, senders := 0, map[string]*search.Senders{}
	for _, m := range mails {
		x, ok := senders[m.Account]
		if !ok {
			var err error
			if x, err = s.bekannte(m.Account); err != nil {
				return nil, err
			}
			senders[m.Account] = x
		}
		if x == nil {
			return nil, nil
		}
		if x.Known(m.Msg.From) {
			n++
		}
	}
	return &n, nil
}

// regelTreffer: known says whether the senders the owner knows play a part: they are counted, and spam rules pass them over. Not for an
// agent: whom the owner writes to in accounts that are not open to it is none of its business.
func (s *server) regelTreffer(ctx context.Context, rule *rules.Rule, suche mailsWie, known bool) (*regelVorschau, error) {
	mails, newest, err := s.regelMails(ctx, rule, suche)
	if err != nil {
		return nil, err
	}
	all, age := len(mails), rule.OlderThan()
	if age > 0 {
		since := time.Now().Add(-age)
		mails = slices.DeleteFunc(mails, func(m search.RuleMail) bool { return parseZeit(m.Date).After(since) })
	}
	young := all - len(mails)
	probe := mails[:min(len(mails), regelProbe)]
	if young > 0 { // the files are known of the newest only, and these were left out
		var ohne []*search.RuleMail
		for i := range probe {
			if probe[i].File == "" {
				ohne = append(ohne, &probe[i])
			}
		}
		if err := s.Search.Locate(ctx, ohne); err != nil {
			return nil, err
		}
	}
	in := gleicherOrt(rule.In())
	if in != "" {
		rule = ohneOrt(rule)
	}

	// The rules of every account that has hits, without the one being changed
	src := s.Rules()
	andere, vorher := map[string][]*rules.Rule{}, map[*rules.Rule]bool{}
	dann := map[string][]*rules.Rule{} // with it, once it is saved
	senders := map[string]*search.Senders{}
	for _, m := range probe {
		if _, ok := andere[m.Account]; ok {
			continue
		}
		rs, err := src.Load(m.Account)
		if err != nil {
			return nil, err
		}
		if in != "" {
			rs = amOrt(rs, in)
		}
		i := max(0, slices.IndexFunc(rs, func(r *rules.Rule) bool { return r.ID == rule.ID })) // a new one goes to the front
		for _, r := range rs[:i] {
			vorher[r] = true
		}
		rs = slices.DeleteFunc(rs, func(r *rules.Rule) bool { return r.ID == rule.ID })
		andere[m.Account], dann[m.Account] = rs, slices.Insert(slices.Clone(rs), i, rule)
		if known {
			if senders[m.Account], err = s.bekannte(m.Account); err != nil {
				return nil, err
			}
		}
	}

	type ergebnis struct {
		trifft bool
		jetzt  *rules.Rule
		vorab  *rules.Rule // regelVorschau.Sooner
		wartet bool        // regelVorschau.Held
	}
	vorAlter := age - time.Minute // the last moment before the rule matches
	sortiert := func(r *rules.Rule) *rules.Rule {
		if r == nil || r.Off || r.Stays() || r.Suggest {
			return nil
		}
		return r
	}
	erg := make([]ergebnis, len(probe))
	judges := s.judges(probe)
	state := rule.ReadState()
	classify := backup.ClassifyFile
	if state == rules.Unread {
		classify = backup.ClassifyUnread
	}
	if err := parallel(ctx, len(probe), func(i int) {
		m := probe[i]
		if m.File == "" { // moved since the index was updated: what the index says has to do
			jetzt, _ := senders[m.Account].Classify(andere[m.Account], &m.Msg, "INBOX")
			erg[i] = ergebnis{trifft: true, jetzt: jetzt}
			if state == rules.Read {
				m.Msg.Unread = true
				r, _ := senders[m.Account].Classify(dann[m.Account], &m.Msg, "INBOX")
				erg[i].wartet = r != nil && r.Stays()
			}
			if age > 0 {
				msg := probe[i].Msg
				msg.Now = time.Now()
				msg.Arrived = msg.Now.Add(-vorAlter)
				r, _ := senders[m.Account].Classify(andere[m.Account], &msg, "INBOX")
				erg[i].vorab = sortiert(r)
			}
			return
		}
		msg, jetzt, err := classify(m.File, judges[m.Account], senders[m.Account], andere[m.Account])
		if err != nil {
			erg[i] = ergebnis{trifft: true}
			return
		}
		erg[i] = ergebnis{trifft: rule.When.Matches(msg), jetzt: jetzt} // the index knows recipients (Bcc) the sorter does not look at
		if state == rules.Read {
			_, r, _ := backup.ClassifyUnread(m.File, judges[m.Account], senders[m.Account], dann[m.Account])
			erg[i].wartet = r != nil && r.Stays()
		}
		if age > 0 {
			_, r, _ := backup.ClassifyAged(m.File, judges[m.Account], senders[m.Account], andere[m.Account], vorAlter)
			erg[i].vorab = sortiert(r)
		}
	}); err != nil {
		return nil, err
	}

	zaehle := func(list []andereRegel, r *rules.Rule) []andereRegel {
		j := slices.IndexFunc(list, func(a andereRegel) bool { return a.Rule == r.ID })
		if j < 0 {
			j = len(list)
			list = append(list, andereRegel{Rule: r.ID, FolderPath: r.FolderName(), Own: r.Own})
		}
		list[j].N++
		return list
	}
	v := &regelVorschau{Total: len(mails), Young: young, Newest: newest, Other: []andereRegel{}, Examples: []regelBeispiel{}}
	treffer := slices.Clone(mails[len(probe):])
	for i, e := range erg {
		if !e.trifft {
			v.Total--
			continue
		}
		treffer = append(treffer, probe[i])
		if e.jetzt != nil && e.jetzt.Off { // it matches, but sorts nothing
			e.jetzt = nil
		}
		v.Checked++
		if e.wartet {
			v.Held++
		}
		if len(v.Examples) < regelBeispiele {
			m := probe[i]
			b := regelBeispiel{ID: m.ID, Account: m.Account, Folder: m.Folder, From: strings.TrimSpace(m.Msg.From), Subject: m.Msg.Subject, Date: m.Date}
			if e.jetzt != nil {
				b.Rule = e.jetzt.ID
			}
			v.Examples = append(v.Examples, b)
		}
		switch {
		case e.vorab != nil:
			v.Sooner = zaehle(v.Sooner, e.vorab)
		case e.jetzt == nil:
		case vorher[e.jetzt] || e.jetzt.Keeps(): // that one goes before every rule that sorts
			v.Earlier++
		default:
			v.Other = zaehle(v.Other, e.jetzt)
		}
	}
	for _, list := range [][]andereRegel{v.Other, v.Sooner} {
		slices.SortStableFunc(list, func(a, b andereRegel) int { return cmp.Compare(b.N, a.N) })
	}
	if known && len(treffer) > 0 && (rule.Uses(rules.FieldKind) || rule.Uses(rules.FieldOrigin) || rule.AsksDated()) {
		if v.Known, err = s.regelBekannte(treffer); err != nil {
			return nil, err
		}
	}
	return v, nil
}
