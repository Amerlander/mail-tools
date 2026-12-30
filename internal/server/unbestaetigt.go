package server

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"mail-tools/internal/lang"
	"mail-tools/internal/rules"
	"mail-tools/internal/search"
	"mail-tools/internal/sorter"
)

// --- „Unbestätigt“ on the overview: the mails sorting has set aside (sorter/unconfirmed.go), by sender, until the owner says what
// they are. „Absender ist echt“ moves them to the inbox and makes an own rule that keeps the sender there. „Spam“ moves them to
// the spam and makes no rule, because such addresses rarely write twice. What is dealt with otherwise (dismissed, or no longer
// in the folder) is remembered in unconfirmed.json in the data folder.

const unbestaetigtTage = 30 // mails set aside longer ago are no longer asked about, they stay in the folder

type unbestaetigt struct {
	Count   int                    `json:"count"`          // mails
	Folder  string                 `json:"folder"`         // as the interface names it
	Senders []unbestaetigtAbsender `json:"senders"`        // warning signs (Failed, Own) first, then the newest
	UpTo    string                 `json:"upTo,omitempty"` // the newest run among them, which dismissing sends back
}

// unbestaetigtAbsender is one sender, however many accounts the mails are in. The answer goes to each of them (unbestaetigtPost).
type unbestaetigtAbsender struct {
	Accounts []string `json:"accounts"`
	Address  string   `json:"address"`
	Name     string   `json:"name,omitempty"`
	Subject  string   `json:"subject"` // of the newest mail
	N        int      `json:"n"`
	Failed   bool     `json:"failed,omitempty"` // the check of one of the mails failed
	Own      bool     `json:"own,omitempty"`    // it is one of the owner's addresses
}

type erledigteMail struct {
	Account   string `json:"account"`
	MessageID string `json:"messageId"`
	At        string `json:"at"`
}

type unbestaetigtZustand struct {
	mu      sync.Mutex
	geladen []geladeneMail // the last ones loaded from the mail server, the newest at the end; only in memory
}

// geladeneMail is what the dialog asks for after the mail itself has come.
type geladeneMail struct {
	key    string
	frames [2]search.Frame // without and with remote images
	files  []search.File   // the attachments
}

const geladenMax = 20 // so many the dialog may leaf through before the first has to be loaded again

var errUnbestaetigtUnlesbar = lang.Error("Die Liste der erledigten Mails (unconfirmed.json im Datenordner) ist nicht lesbar. Die Datei reparieren oder löschen, dann erneut versuchen.")

// erledigtLaden: no file is an empty list. Call under s.unbestaetigt.mu.
func (s *server) erledigtLaden() ([]erledigteMail, error) {
	if s.UnbestaetigtFile == "" {
		return nil, nil
	}
	b, err := os.ReadFile(s.UnbestaetigtFile)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	var d struct{ Done []erledigteMail }
	if err != nil || json.Unmarshal(b, &d) != nil {
		return nil, errUnbestaetigtUnlesbar
	}
	return d.Done, nil
}

// erledigtMerken never writes over a file it cannot read. Entries too old to matter go.
func (s *server) erledigtMerken(mails []sorter.AsideMail) error {
	if s.UnbestaetigtFile == "" || len(mails) == 0 {
		return nil
	}
	s.unbestaetigt.mu.Lock()
	defer s.unbestaetigt.mu.Unlock()
	list, err := s.erledigtLaden()
	if err != nil {
		return err
	}
	ab := time.Now().AddDate(0, 0, -2*unbestaetigtTage)
	list = slices.DeleteFunc(list, func(e erledigteMail) bool { return parseZeit(e.At).Before(ab) })
	for _, m := range mails {
		list = append(list, erledigteMail{m.Account, m.MessageID, isoNow()})
	}
	b, err := json.MarshalIndent(map[string]any{"done": list}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.UnbestaetigtFile), 0o755); err != nil {
		return err
	}
	tmp := s.UnbestaetigtFile + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.UnbestaetigtFile)
}

// unbestaetigtOffen: the mails the owner has not dealt with, the oldest first.
func (s *server) unbestaetigtOffen(now time.Time) ([]sorter.AsideMail, error) {
	mails, err := sorter.AsideSince(s.StateDir, now.AddDate(0, 0, -unbestaetigtTage))
	if err != nil || len(mails) == 0 {
		return nil, err
	}
	s.unbestaetigt.mu.Lock()
	list, err := s.erledigtLaden()
	s.unbestaetigt.mu.Unlock()
	if err != nil {
		return nil, err
	}
	weg := map[[2]string]bool{}
	for _, e := range list {
		weg[[2]string{e.Account, e.MessageID}] = true
	}
	konten, err := s.Accounts.List()
	if err != nil {
		return nil, err
	}
	da := map[string]bool{}
	for _, k := range konten {
		da[k.Name] = k.Sorter.Enabled // elsewhere the answer could not move them
	}
	return slices.DeleteFunc(mails, func(m sorter.AsideMail) bool { return !da[m.Account] || weg[[2]string{m.Account, m.MessageID}] }), nil
}

// eigeneAdressen: the addresses of all accounts, lower case.
func (s *server) eigeneAdressen() (map[string]bool, error) {
	konten, err := s.Accounts.List()
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, k := range konten {
		out[strings.ToLower(k.Imap.User)] = true
	}
	return out, nil
}

func (s *server) uebersichtUnbestaetigt(now time.Time) (*unbestaetigt, error) {
	u := &unbestaetigt{Senders: []unbestaetigtAbsender{}}
	mails, err := s.unbestaetigtOffen(now)
	if err != nil || len(mails) == 0 {
		return u, err
	}
	eigene, err := s.eigeneAdressen()
	if err != nil {
		return nil, err
	}
	for _, m := range slices.Backward(mails) {
		name, address := absenderAdresse(m.From)
		i := slices.IndexFunc(u.Senders, func(a unbestaetigtAbsender) bool { return a.Address == address })
		if i < 0 {
			i = len(u.Senders)
			u.Senders = append(u.Senders, unbestaetigtAbsender{Address: address, Name: name, Subject: m.Subject, Own: eigene[address]})
		}
		if !slices.Contains(u.Senders[i].Accounts, m.Account) {
			u.Senders[i].Accounts = append(u.Senders[i].Accounts, m.Account)
		}
		u.Senders[i].N++
		u.Senders[i].Failed = u.Senders[i].Failed || m.Rule == sorter.FailedRule
		u.UpTo = max(u.UpTo, m.RunID)
	}
	u.Count, u.Folder = len(mails), s.zielNamen().name(mails[len(mails)-1].Dest)
	rang := func(a unbestaetigtAbsender) int {
		if a.Failed || a.Own {
			return 0
		}
		return 1
	}
	slices.SortStableFunc(u.Senders, func(a, b unbestaetigtAbsender) int { return rang(a) - rang(b) })
	return u, nil
}

// nurAbsender keeps the mails of one sender in one account.
func nurAbsender(mails []sorter.AsideMail, account, address string) []sorter.AsideMail {
	return slices.DeleteFunc(mails, func(m sorter.AsideMail) bool {
		_, a := absenderAdresse(m.From)
		return m.Account != account || a != address
	})
}

type unbestaetigtMail struct {
	ID        int64  `json:"id,omitempty"` // in the search index, for /api/suche/mail/{id}; without one the mail is not backed up yet
	MessageID string `json:"messageId"`    // names it for unbestaetigtLaden
	Subject   string `json:"subject"`
}

// offeneMails: those the owner is asked about, set aside or (spam) maybe genuine (keinspam.go).
func (s *server) offeneMails(spam bool) ([]sorter.AsideMail, error) {
	if !spam {
		return s.unbestaetigtOffen(time.Now())
	}
	list, err := s.keinSpamOffen(time.Now())
	var out []sorter.AsideMail
	for _, f := range list {
		out = append(out, f.beiseite())
	}
	return out, err
}

// unbestaetigtMails: the open mails of a sender to look at, the newest first. ?spam=1: those of „Vielleicht kein Spam“.
func (s *server) unbestaetigtMails(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	mails, err := s.offeneMails(q.Get("spam") != "")
	if err != nil {
		sendJSON(w, 500, apiError{Error: fehlertext(err)})
		return
	}
	out := []unbestaetigtMail{}
	for _, m := range slices.Backward(nurAbsender(mails, q.Get("account"), strings.ToLower(q.Get("address")))) {
		x := unbestaetigtMail{MessageID: m.MessageID, Subject: m.Subject}
		if s.Search != nil {
			if x.ID, err = s.Search.MailID(m.Account, m.MessageID); err != nil {
				sucheFehler(w, err)
				return
			}
		}
		out = append(out, x)
	}
	sendJSON(w, 200, out)
}

// unbestaetigtLaden fetches one open mail from the mail server, for one that is not backed up yet; it stays unread there. Only on a
// click, because Windows Hello may ask. It only reads, over a connection of its own, so it need not wait for a job. The mail is not
// written anywhere. The answer is that of /api/suche/mail/{id}, with the addresses of the frame and of the attachments.
func (s *server) unbestaetigtLaden(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Account, MessageID string
		Spam               bool // of „Vielleicht kein Spam“
		Suggested          bool // of „Zum Durchgehen“ (vorschlaege.go)
	}
	if err := body(r, &b); err != nil {
		sendJSON(w, 400, apiError{Error: lang.T("Ungültige Anfrage: ") + err.Error()})
		return
	}
	offen := func() ([]sorter.AsideMail, error) { return s.offeneMails(b.Spam) }
	if b.Suggested {
		offen = s.vorgeschlagen
	}
	mails, err := offen()
	if err != nil {
		sendJSON(w, 500, apiError{Error: fehlertext(err)})
		return
	}
	i := slices.IndexFunc(mails, func(m sorter.AsideMail) bool { return m.Account == b.Account && m.MessageID == b.MessageID })
	if i < 0 {
		sendJSON(w, 409, apiError{Error: lang.T("Diese Mail ist nicht mehr offen.")})
		return
	}
	c, _, err := s.postfach(r.Context(), b.Account)
	if err != nil {
		sendJSON(w, 502, apiError{Error: fehlertext(err)})
		return
	}
	defer c.Logout()
	raw, err := sorter.LoadAside(r.Context(), c, mails[i])
	if err != nil {
		var weg *sorter.GoneError
		if errors.As(err, &weg) {
			sendJSON(w, 404, apiError{Error: lang.T("Die Mail liegt nicht mehr in „%s“. Du hast sie wohl schon selbst verschoben oder gelöscht.", s.zielNamen().wort(weg.Folder))})
			return
		}
		sendJSON(w, 502, apiError{Error: fehlertext(err)})
		return
	}
	msg, frames, files, err := s.Search.Preview(b.Account, raw)
	if err != nil {
		sendJSON(w, 500, apiError{Error: fehlertext(err)})
		return
	}
	g := geladeneMail{rand.Text(), frames, files}
	s.unbestaetigt.mu.Lock()
	s.unbestaetigt.geladen = append(s.unbestaetigt.geladen, g)
	if n := len(s.unbestaetigt.geladen); n > geladenMax {
		s.unbestaetigt.geladen = slices.Delete(s.unbestaetigt.geladen, 0, n-geladenMax)
	}
	s.unbestaetigt.mu.Unlock()
	regeln, err := s.mailRegeln(b.Account, "", raw)
	if err != nil {
		regeln = nil // the mail is worth seeing without them
	}
	sendJSON(w, 200, struct {
		*search.Message
		Frame string      `json:"frame"`
		Files string      `json:"files"`
		Rules *mailRegeln `json:"rules,omitempty"`
	}{msg, "/api/unbestaetigt/mail/" + g.key + "/koerper", "/api/unbestaetigt/mail/" + g.key + "/anhang", regeln})
}

// geladeneMail: one of those unbestaetigtLaden has fetched, by the key in the address
func (s *server) geladeneMail(r *http.Request) (geladeneMail, error) {
	s.unbestaetigt.mu.Lock()
	defer s.unbestaetigt.mu.Unlock()
	i := slices.IndexFunc(s.unbestaetigt.geladen, func(g geladeneMail) bool { return g.key == r.PathValue("key") })
	if i < 0 {
		return geladeneMail{}, &search.Error{Status: 404, Msg: lang.T("Die Mail ist nicht mehr geladen. Den Dialog schließen und sie erneut laden.")}
	}
	return s.unbestaetigt.geladen[i], nil
}

// unbestaetigtKoerper: the body of a mail unbestaetigtLaden has fetched, sent like sucheKoerper.
func (s *server) unbestaetigtKoerper(w http.ResponseWriter, r *http.Request) {
	g, err := s.geladeneMail(r)
	if r.URL.Query().Get("images") == "1" {
		sendeRahmen(w, g.frames[1], err)
	} else {
		sendeRahmen(w, g.frames[0], err)
	}
}

// unbestaetigtAnhang: an attachment of such a mail, sent like sucheAnhang.
func (s *server) unbestaetigtAnhang(w http.ResponseWriter, r *http.Request) {
	g, err := s.geladeneMail(r)
	if err != nil {
		sucheFehler(w, err)
		return
	}
	f, err := search.PickFile(g.files, anhangNr(r))
	sendeAnhang(w, r, f, err)
}

// unbestaetigtFertig: „Nicht Bestätigte ausblenden“, the mails stay where they are. Those of a run after upTo were not on the page yet.
func (s *server) unbestaetigtFertig(w http.ResponseWriter, r *http.Request) {
	var b struct{ UpTo string }
	if err := body(r, &b); err != nil || b.UpTo == "" {
		sendJSON(w, 400, apiError{Error: lang.T("Ungültige Anfrage.")})
		return
	}
	mails, err := s.unbestaetigtOffen(time.Now())
	if err == nil {
		err = s.erledigtMerken(slices.DeleteFunc(mails, func(m sorter.AsideMail) bool { return m.RunID > b.UpTo }))
	}
	if err != nil {
		sendJSON(w, 500, apiError{Error: fehlertext(err)})
		return
	}
	sendJSON(w, 200, map[string]any{"ok": true})
}

// beiseiteVerschieben: sorter.MoveAside, and the backup follows.
func (s *server) beiseiteVerschieben(ctx context.Context, c *sorter.IMAP, conf sorter.Conf, account string, mails []sorter.AsideMail, folder string, ziele rules.Folders) (*sorter.Correction, []sorter.AsideMail, string, error) {
	s.folgeKorrektur(account, "", sorter.Layout{}, false) // what came before
	k, moved, err := sorter.MoveAside(ctx, c, s.StateDir, conf, mails, folder, ziele)
	s.ordnerNachVerschieben(account, k, err)
	imBackup := backupOhne
	if k != nil {
		imBackup = s.folgeKorrektur(account, k.RunID, k.Layout, false)
	}
	return k, moved, imBackup, err
}

// schlechter: what to say about the backup of two runs.
func schlechter(a, b string) string {
	rang := []string{backupOhne, backupGefolgt, backupKalt, backupSpaeter, backupFehler}
	if slices.Index(rang, b) > slices.Index(rang, a) {
		return b
	}
	return a
}

// absenderEcht makes the own rule that keeps this sender in the inbox. false: there is one already, or it is one of the owner's own
// addresses, for which a rule would let every forgery of it through.
func (s *server) absenderEcht(src rules.Source, address string) (bool, error) {
	eigene, err := s.eigeneAdressen()
	if err != nil || eigene[address] {
		return false, err
	}
	_, err = src.SaveOwn("", rules.FromAddress(address, rules.InboxKey))
	var schon *rules.InputError
	if errors.As(err, &schon) {
		return false, nil
	}
	return err == nil, err
}

// unbestaetigtPost: the owner's word on a sender.
func (s *server) unbestaetigtPost(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Account, Address string
		Genuine          bool // „Absender ist echt“, else „Spam“
	}
	if err := body(r, &b); err != nil {
		sendJSON(w, 400, apiError{Error: lang.T("Ungültige Anfrage: ") + err.Error()})
		return
	}
	address := strings.ToLower(strings.TrimSpace(b.Address))
	if b.Account == "" || address == "" {
		sendJSON(w, 400, apiError{Error: lang.T("Postfach und Adresse angeben.")})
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
		mails, err := s.unbestaetigtOffen(time.Now())
		if err != nil {
			return fail(500, err)
		}
		mails = nurAbsender(mails, b.Account, address)
		if len(mails) == 0 {
			return fail(409, lang.Error("Von diesem Absender ist nichts mehr offen."))
		}
		src := s.Rules()
		ziele, err := src.Folders()
		if err != nil {
			return fail(500, err)
		}
		folder := rules.SpamKey
		if b.Genuine {
			folder = rules.InboxKey
		}
		ctx := context.Background() // closing the page must not cut it off halfway
		c, conf, err := s.postfachZumSortieren(ctx, b.Account)
		if err != nil {
			return fail(502, err)
		}
		defer c.Logout()
		k, moved, imBackup, moveErr := s.beiseiteVerschieben(ctx, c, conf, b.Account, mails, folder, ziele)
		geaendert := imBackup != backupOhne
		if moveErr != nil {
			fail(502, moveErr)
			return geaendert
		}
		regel := false
		if b.Genuine {
			if regel, err = s.absenderEcht(src, address); err != nil {
				fail(500, err)
				return geaendert
			}
		}
		// Of the moved ones the log knows; undone, they are asked about again
		gone := slices.DeleteFunc(slices.Clone(mails), func(m sorter.AsideMail) bool {
			return slices.ContainsFunc(moved, func(x sorter.AsideMail) bool { return x.MessageID == m.MessageID })
		})
		if err := s.erledigtMerken(gone); err != nil {
			fail(500, err)
			return geaendert
		}
		out := map[string]any{"moved": len(moved), "gone": len(gone), "rule": regel, "backup": imBackup}
		if k != nil {
			out["runId"], out["folder"] = k.RunID, zielNamen(ziele).name(k.Dest)
		}
		sendJSON(w, 200, out)
		return geaendert
	})
}
