package server

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"mail-tools/internal/lang"
	"mail-tools/internal/rules"
	"mail-tools/internal/sorter"
)

// --- „Vielleicht kein Spam“ on the overview: genuine mails the provider or another program took for spam. Every sync looks
// through what is new in the spam folders (sorter.LookThroughSpam) and only says what it found; nothing moves until the owner answers, by
// sender. „Ist echt“ moves the mails to where they belong and lets the sender through from then on. „Ist Spam“ leaves them, and this sender
// is not asked about again. The findings, up to where each folder was looked through and the answers are in maybe-genuine.json in the data folder.

const (
	schrittSpam   = "spam" // step of LaufFehler, and of the sync that is under way
	keinSpamTage  = 30     // the first look goes back so far, and older findings are no longer asked about
	keinSpamFrist = 2 * time.Minute
)

type keinSpamZustand struct {
	mu        sync.Mutex
	abbrechen context.CancelFunc // of the look that is under way
}

type keinSpamDatei struct {
	Marks  map[string]map[string]sorter.SpamMark `json:"marks,omitempty"` // account -> folder
	Found  []keinSpamFund                        `json:"found,omitempty"`
	IsSpam []keinSpamAbsage                      `json:"isSpam,omitempty"` // senders the owner has called spam
}

type keinSpamFund struct {
	Account   string `json:"account"`
	Folder    string `json:"folder"` // on the server
	MessageID string `json:"messageId"`
	From      string `json:"from"`
	Subject   string `json:"subject"`
	Arrived   string `json:"arrived"`
	Why       string `json:"why"`             // sorter.WhyGenuine or WhyNetwork
	To        string `json:"to"`              // key of the folder its rule files it in, rules.InboxKey without one
	RunID     string `json:"runId,omitempty"` // the run that took it out of spam; undone, the mail is open again
}

type keinSpamAbsage struct {
	Address string `json:"address"`
	At      string `json:"at"`
}

type vielleichtEcht struct {
	Count   int                      `json:"count"` // mails
	Senders []vielleichtEchtAbsender `json:"senders"`
}

type vielleichtEchtAbsender struct {
	Accounts []string `json:"accounts"`
	Address  string   `json:"address"`
	Name     string   `json:"name,omitempty"`
	Subject  string   `json:"subject"` // of the newest mail
	N        int      `json:"n"`
	Network  bool     `json:"network,omitempty"` // a machine in the owner's network, which nobody can confirm
}

var errKeinSpamUnlesbar = lang.Error("Die Liste „Vielleicht kein Spam“ (maybe-genuine.json im Datenordner) ist nicht lesbar. Die Datei reparieren oder löschen, dann erneut versuchen.")

// keinSpamLaden: no file is an empty list. Call under s.keinSpam.mu.
func (s *server) keinSpamLaden() (*keinSpamDatei, error) {
	d := &keinSpamDatei{}
	if s.KeinSpamFile == "" {
		return d, nil
	}
	b, err := os.ReadFile(s.KeinSpamFile)
	if errors.Is(err, fs.ErrNotExist) {
		return d, nil
	}
	if err != nil || json.Unmarshal(b, d) != nil {
		return nil, errKeinSpamUnlesbar
	}
	return d, nil
}

// keinSpamAendern never writes over a file it cannot read.
func (s *server) keinSpamAendern(fn func(*keinSpamDatei)) error {
	if s.KeinSpamFile == "" {
		return nil
	}
	s.keinSpam.mu.Lock()
	defer s.keinSpam.mu.Unlock()
	d, err := s.keinSpamLaden()
	if err != nil {
		return err
	}
	fn(d)
	b, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.KeinSpamFile), 0o755); err != nil {
		return err
	}
	tmp := s.KeinSpamFile + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.KeinSpamFile)
}

func (d *keinSpamDatei) istSpam(from string) bool {
	_, address := absenderAdresse(from)
	return slices.ContainsFunc(d.IsSpam, func(x keinSpamAbsage) bool { return x.Address == address })
}

// keinSpamOffen: the findings the owner has not answered, the oldest first.
func (s *server) keinSpamOffen(now time.Time) ([]keinSpamFund, error) {
	s.keinSpam.mu.Lock()
	d, err := s.keinSpamLaden()
	s.keinSpam.mu.Unlock()
	if err != nil || len(d.Found) == 0 {
		return nil, err
	}
	konten, err := s.Accounts.List()
	if err != nil {
		return nil, err
	}
	da := map[string]bool{}
	for _, k := range konten {
		da[k.Name] = k.Sorter.Enabled // elsewhere the answer could not move them
	}
	undone, err := sorter.UndoneRuns(s.StateDir)
	if err != nil {
		return nil, err
	}
	ab := now.AddDate(0, 0, -keinSpamTage)
	out := slices.DeleteFunc(d.Found, func(f keinSpamFund) bool {
		return !da[f.Account] || d.istSpam(f.From) || parseZeit(f.Arrived).Before(ab) || f.RunID != "" && !undone[f.Account+"|"+f.RunID]
	})
	slices.SortStableFunc(out, func(a, b keinSpamFund) int { return strings.Compare(a.Arrived, b.Arrived) })
	return out, nil
}

func (s *server) uebersichtKeinSpam(now time.Time) (*vielleichtEcht, error) {
	u := &vielleichtEcht{Senders: []vielleichtEchtAbsender{}}
	list, err := s.keinSpamOffen(now)
	if err != nil {
		return u, err
	}
	for _, f := range slices.Backward(list) {
		name, address := absenderAdresse(f.From)
		i := slices.IndexFunc(u.Senders, func(a vielleichtEchtAbsender) bool { return a.Address == address })
		if i < 0 {
			i = len(u.Senders)
			u.Senders = append(u.Senders, vielleichtEchtAbsender{Address: address, Name: name, Subject: f.Subject})
		}
		a := &u.Senders[i]
		if !slices.Contains(a.Accounts, f.Account) {
			a.Accounts = append(a.Accounts, f.Account)
		}
		a.N++
		a.Network = a.Network || f.Why == sorter.WhyNetwork
	}
	u.Count = len(list)
	return u, nil
}

// beiseite: the finding as a mail that was set aside, which the dialog and MoveAside know how to handle.
func (f keinSpamFund) beiseite() sorter.AsideMail {
	return sorter.AsideMail{RunKey: sorter.RunKey{Account: f.Account}, MovedMail: sorter.MovedMail{Dest: f.Folder, From: f.From, Subject: f.Subject, MessageID: f.MessageID}}
}

// keinSpamVerschoben: a run took these mails out of spam. If they were asked about, that is answered, unless the run is undone.
func (s *server) keinSpamVerschoben(account, runID string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	return s.keinSpamAendern(func(d *keinSpamDatei) {
		for i := range d.Found {
			if f := &d.Found[i]; f.Account == account && slices.Contains(ids, f.MessageID) {
				f.RunID = runID
			}
		}
	})
}

// ausSpam: the mails the plan takes out of spam, or the trash.
func ausSpam(p *sorter.Plan) (ids []string) {
	for _, src := range p.Sources {
		for _, it := range src.Items {
			if it.Why != "" && it.MessageID != nil {
				ids = append(ids, *it.MessageID)
			}
		}
	}
	return ids
}

// spamDurchsehen is the last step of a sync. It only reads. false: the owner has cancelled the run.
func (a *ablauf) spamDurchsehen() bool {
	s := a.s
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.keinSpam.mu.Lock()
	s.keinSpam.abbrechen = cancel
	s.keinSpam.mu.Unlock()
	if !a.weiter(schrittSpam) {
		return false
	}
	neu, fehler := 0, 0
	for _, name := range a.names {
		n, err := s.spamPruefen(ctx, name, a.wissen[name])
		if ctx.Err() != nil {
			a.status = "cancelled"
			return false
		}
		if neu += n; err != nil {
			a.merke(schrittSpam, name, fehlertext(err))
			fehler++
		}
	}
	if neu > 0 {
		a.teil("%s im Spam vielleicht echt", mailsText(neu))
	}
	if fehler > 0 {
		a.teil("Spam nicht ganz durchgesehen (Details unter „Postfächer“)")
	}
	return true
}

// spamPruefen looks through what is new in the spam folders of one account. neu: how many findings are new.
func (s *server) spamPruefen(ctx context.Context, name string, w kontoWissen) (neu int, err error) {
	if w.senders == nil {
		return 0, nil // nobody is known yet (the first run): with a mark set now, this spam would never be looked through
	}
	s.keinSpam.mu.Lock()
	d, err := s.keinSpamLaden()
	s.keinSpam.mu.Unlock()
	if err != nil {
		return 0, err
	}
	rs, err := s.Rules().Load(name)
	if err != nil {
		return 0, err
	}
	origins, err := sorter.ReadOrigins(s.StateDir, name)
	if err != nil {
		return 0, err
	}
	ctx, cancel := context.WithTimeout(ctx, keinSpamFrist)
	defer cancel()
	c, conf, err := s.postfach(ctx, name)
	if err != nil {
		return 0, err
	}
	defer c.Logout()
	marks := maps.Clone(d.Marks[name])
	if marks == nil {
		marks = map[string]sorter.SpamMark{}
	}
	now := time.Now()
	list, err := sorter.LookThroughSpam(ctx, sorter.PlanOptions{Account: name, Conf: conf, Client: c, Rules: rs, Origins: origins, Judge: w.judge, Senders: w.senders,
		Since: now.AddDate(0, 0, -keinSpamTage).Format("2006-01-02")}, marks)
	if ctx.Err() != nil {
		return 0, ctx.Err()
	}
	da := s.spamNochDa(ctx, c, name, d.Found)
	if ctx.Err() != nil {
		return 0, ctx.Err()
	}
	if werr := s.keinSpamAendern(func(d *keinSpamDatei) {
		if d.Marks == nil {
			d.Marks = map[string]map[string]sorter.SpamMark{}
		}
		d.Marks[name] = marks
		ab := now.AddDate(0, 0, -keinSpamTage)
		d.Found = slices.DeleteFunc(d.Found, func(f keinSpamFund) bool {
			return parseZeit(f.Arrived).Before(ab) || f.Account == name && f.RunID == "" && !da(f)
		})
		for _, m := range list {
			f := keinSpamFund{Account: name, Folder: m.Folder, MessageID: *m.MessageID, From: m.From, Subject: m.Subject,
				Arrived: m.Arrived.UTC().Format("2006-01-02T15:04:05.000Z"), Why: m.Why, To: m.To}
			i := slices.IndexFunc(d.Found, func(x keinSpamFund) bool { return x.Account == name && x.MessageID == f.MessageID })
			if i >= 0 {
				d.Found[i] = f
				continue
			}
			d.Found = append(d.Found, f)
			if !d.istSpam(f.From) {
				neu++
			}
		}
	}); err == nil {
		err = werr
	}
	return neu, err
}

// spamNochDa says of a finding whether it still lies where it was found. If the server does not tell, it does.
func (s *server) spamNochDa(ctx context.Context, c *sorter.IMAP, name string, list []keinSpamFund) func(keinSpamFund) bool {
	ids := map[string][]string{}
	for _, f := range list {
		if f.Account == name && f.RunID == "" {
			ids[f.Folder] = append(ids[f.Folder], f.MessageID)
		}
	}
	weg := map[string]bool{}
	for folder, x := range ids {
		found, err := c.FindIDs(ctx, folder, x)
		if err != nil {
			continue
		}
		for _, id := range x {
			if len(found[id]) == 0 {
				weg[id] = true
			}
		}
	}
	return func(f keinSpamFund) bool { return !weg[f.MessageID] }
}

// keinSpamPost: the owner's word on a sender. „Ist Spam“ holds for all accounts.
func (s *server) keinSpamPost(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Account, Address string
		Genuine          bool // „Ist echt“, else „Ist Spam“
	}
	if err := body(r, &b); err != nil {
		sendJSON(w, 400, apiError{Error: lang.T("Ungültige Anfrage: ") + err.Error()})
		return
	}
	address := strings.ToLower(strings.TrimSpace(b.Address))
	if address == "" || b.Genuine && b.Account == "" {
		sendJSON(w, 400, apiError{Error: lang.T("Postfach und Adresse angeben.")})
		return
	}
	if !b.Genuine {
		if err := s.keinSpamAendern(func(d *keinSpamDatei) {
			if !d.istSpam(address) {
				d.IsSpam = append(d.IsSpam, keinSpamAbsage{address, isoNow()})
			}
		}); err != nil {
			sendJSON(w, 500, apiError{Error: fehlertext(err)})
			return
		}
		sendJSON(w, 200, map[string]any{"ok": true})
		return
	}
	if err := s.pruefeKonten([]string{b.Account}); err != nil {
		sendJSON(w, 400, apiError{Error: fehlertext(err)})
		return
	}
	s.mitKorrektur(w, func() bool {
		fail := func(code int, err error) bool {
			sendJSON(w, code, apiError{Error: fehlertext(err)})
			return false
		}
		list, err := s.keinSpamOffen(time.Now())
		if err != nil {
			return fail(500, err)
		}
		src := s.Rules()
		ziele, err := src.Folders()
		if err != nil {
			return fail(500, err)
		}
		nach := map[string][]sorter.AsideMail{} // by the key of the folder
		alle := []string{}
		for _, f := range list {
			if _, a := absenderAdresse(f.From); f.Account != b.Account || a != address {
				continue
			}
			to := f.To
			if _, ok := ziele.Get(to); !ok {
				to = rules.InboxKey // its folder is gone since
			}
			nach[to] = append(nach[to], f.beiseite())
			alle = append(alle, f.MessageID)
		}
		if len(alle) == 0 {
			return fail(409, lang.Error("Von diesem Absender ist nichts mehr offen."))
		}
		ctx := context.Background() // closing the page must not cut it off halfway
		c, conf, err := s.postfachZumSortieren(ctx, b.Account)
		if err != nil {
			return fail(502, err)
		}
		defer c.Logout()
		imBackup, da := backupOhne, map[string]bool{}
		type wohin struct {
			RunID  string `json:"runId"`
			Folder string `json:"folder"`
			N      int    `json:"n"`
		}
		runs := []wohin{}
		for _, to := range slices.Sorted(maps.Keys(nach)) {
			k, moved, x, err := s.beiseiteVerschieben(ctx, c, conf, b.Account, nach[to], to, ziele)
			imBackup = schlechter(imBackup, x)
			if k != nil {
				ids := []string{}
				for _, m := range moved {
					ids, da[m.MessageID] = append(ids, m.MessageID), true
				}
				if merr := s.keinSpamVerschoben(b.Account, k.RunID, ids); err == nil {
					err = merr
				}
				runs = append(runs, wohin{k.RunID, zielNamen(ziele).name(k.Dest), len(moved)})
			}
			if err != nil {
				fail(502, err)
				return imBackup != backupOhne
			}
		}
		// Who files the mails elsewhere by a rule lets the sender through already, and a rule for the inbox would come before that one
		regel := false
		if len(nach[rules.InboxKey]) == len(alle) {
			if regel, err = s.absenderEcht(src, address); err != nil {
				fail(500, err)
				return imBackup != backupOhne
			}
		}
		gone := len(alle) - len(da)
		if err := s.keinSpamAendern(func(d *keinSpamDatei) {
			d.Found = slices.DeleteFunc(d.Found, func(f keinSpamFund) bool {
				return f.Account == b.Account && slices.Contains(alle, f.MessageID) && !da[f.MessageID]
			})
		}); err != nil {
			fail(500, err)
			return imBackup != backupOhne
		}
		sendJSON(w, 200, map[string]any{"moved": len(da), "gone": gone, "rule": regel, "backup": imBackup, "runs": runs})
		return imBackup != backupOhne
	})
}
