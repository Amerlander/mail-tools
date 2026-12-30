package server

import (
	"context"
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
)

// --- Newsletters: who sends them, unsubscribing, and what the owner decided (newsletters.json in the data folder). Only
// newsletterAbmelden contacts a sender: after the owner's click, once, and only for a confirmed sender outside spam. The
// link that goes with it identifies the owner; it stays out of answers, messages and the file.

const (
	newsletterMonate = 6 // the senders of this time are shown
	// newsletterFrist: mails sent so soon after unsubscribing do not count as „schickt trotzdem weiter“. The large mail
	// providers give senders two days to act on it, one more is for what was under way.
	newsletterFrist = 3 * 24 * time.Hour
)

// newsletterEintrag is what the file keeps of a sender in one account.
type newsletterEintrag struct {
	Account      string `json:"account"`
	Address      string `json:"address"` // lower case
	Name         string `json:"name,omitempty"`
	KeptAt       string `json:"keptAt,omitempty"`
	Unsubscribed string `json:"unsubscribedAt,omitempty"`
	How          string `json:"how,omitempty"`     // klick: the sender confirmed the request; selbst: the owner says so
	TriedAt      string `json:"triedAt,omitempty"` // the last request, written before it is sent
	Problem      string `json:"problem,omitempty"` // why the last request does not count as unsubscribed
}

type newsletterDatei struct {
	Senders []newsletterEintrag `json:"senders"`
}

type newsletterZustand struct {
	mu     sync.Mutex
	sendet map[[2]string]bool // requests under way
}

const newsletterOffen = "Ob die letzte Anfrage ankam, ist unklar: Mail-Tools wurde beendet, bevor der Absender geantwortet hat."

var errNewsletterUnlesbar = lang.Error("Die Liste der Newsletter-Entscheidungen (newsletters.json im Datenordner) ist nicht lesbar. Die Datei reparieren oder löschen, dann erneut versuchen.")

// newsletterLaden: call under s.newsletter.mu. No file is an empty list.
func (s *server) newsletterLaden() ([]newsletterEintrag, error) {
	if s.NewsletterFile == "" {
		return nil, nil
	}
	b, err := os.ReadFile(s.NewsletterFile)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	var d newsletterDatei
	if err != nil || json.Unmarshal(b, &d) != nil || d.Senders == nil {
		return nil, errNewsletterUnlesbar
	}
	return d.Senders, nil
}

// newsletterAendern changes the entry of a sender (a new one if there is none) and saves it. An entry that says nothing
// any more is dropped. Call under s.newsletter.mu. Never writes over a file it cannot read.
func (s *server) newsletterAendern(account, address string, fn func(*newsletterEintrag)) error {
	if s.NewsletterFile == "" {
		return lang.Error("Kein Datenordner für die Newsletter-Entscheidungen.")
	}
	list, err := s.newsletterLaden()
	if err != nil {
		return err
	}
	i := newsletterSuchen(list, account, address)
	if i < 0 {
		i = len(list)
		list = append(list, newsletterEintrag{Account: account, Address: address})
	}
	fn(&list[i])
	if e := list[i]; e.KeptAt == "" && e.Unsubscribed == "" && e.TriedAt == "" {
		list = slices.Delete(list, i, i+1)
	}
	b, err := json.MarshalIndent(newsletterDatei{append([]newsletterEintrag{}, list...)}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.NewsletterFile), 0o755); err != nil {
		return err
	}
	tmp := s.NewsletterFile + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.NewsletterFile)
}

func newsletterSuchen(list []newsletterEintrag, account, address string) int {
	return slices.IndexFunc(list, func(e newsletterEintrag) bool { return e.Account == account && e.Address == address })
}

// newsletterAbsender is a row of the page.
type newsletterAbsender struct {
	Account   string          `json:"account"`
	Address   string          `json:"address"`
	Name      string          `json:"name,omitempty"`
	Count     int             `json:"count"`
	Date      string          `json:"date,omitempty"` // newest mail
	Subject   string          `json:"subject,omitempty"`
	Folder    string          `json:"folder,omitempty"` // where it is, in the backup
	Confirmed bool            `json:"confirmed"`
	Spam      bool            `json:"spam,omitempty"`
	Way       string          `json:"way"`   // klick, seite, mail, github, empty: not at all
	State     string          `json:"state"` // offen, weiter (sends in spite of it), abgemeldet, behalten (or an own rule)
	KeptAt    string          `json:"keptAt,omitempty"`
	UnsubAt   string          `json:"unsubscribedAt,omitempty"`
	How       string          `json:"how,omitempty"`
	Since     int             `json:"since,omitempty"`    // mails after unsubscribing that count
	UnderWay  int             `json:"underWay,omitempty"` // mails after unsubscribing that may have been under way
	TriedAt   string          `json:"triedAt,omitempty"`
	Problem   string          `json:"problem,omitempty"`
	Sending   bool            `json:"sending,omitempty"`
	Rule      *newsletterRule `json:"rule,omitempty"`
}

type newsletterRule struct {
	ID         string `json:"id"`
	FolderPath string `json:"folderPath"`
}

type newsletterAusgabe struct {
	Months  int                  `json:"months"`
	Grace   int                  `json:"graceDays"`
	Senders []newsletterAbsender `json:"senders"`
}

func newsletterSeit() time.Time { return time.Now().AddDate(0, -newsletterMonate, 0) }

// newsletterWeg: GitHub's notifications come from one address for everything, so they are turned down in GitHub's settings.
func newsletterWeg(n search.Newsletter) string {
	if n.Way != search.WayNone && strings.HasSuffix(n.Address, "@github.com") {
		return "github"
	}
	return n.Way
}

func (s *server) newsletterGet(w http.ResponseWriter, r *http.Request) {
	if s.Search == nil {
		sucheFehler(w, &search.Error{Status: 409, Msg: lang.T("Noch kein Suchindex vorhanden.")})
		return
	}
	list, err := s.Search.Newsletters(r.Context(), newsletterSeit())
	if err != nil {
		sucheFehler(w, err)
		return
	}
	s.newsletter.mu.Lock()
	eintraege, err := s.newsletterLaden()
	sendet := map[[2]string]bool{}
	for k := range s.newsletter.sendet {
		sendet[k] = true
	}
	s.newsletter.mu.Unlock()
	if err != nil {
		sendJSON(w, 500, apiError{Error: fehlertext(err)})
		return
	}

	out := newsletterAusgabe{Months: newsletterMonate, Grace: int(newsletterFrist.Hours() / 24), Senders: []newsletterAbsender{}}
	regeln := s.newsletterRegeln(list)
	gesehen := map[[2]string]bool{}
	for _, n := range list {
		k := [2]string{n.Account, n.Address}
		gesehen[k] = true
		var e newsletterEintrag
		if i := newsletterSuchen(eintraege, n.Account, n.Address); i >= 0 {
			e = eintraege[i]
		}
		out.Senders = append(out.Senders, newsletterZeile(n, e, regeln(n), sendet[k]))
	}
	for _, e := range eintraege { // unsubscribed, and nothing came since: what the owner hopes for
		if k := [2]string{e.Account, e.Address}; !gesehen[k] && e.Unsubscribed != "" {
			out.Senders = append(out.Senders, newsletterZeile(search.Newsletter{Account: e.Account, Address: e.Address, Name: e.Name}, e, nil, sendet[k]))
		}
	}
	sendJSON(w, 200, out)
}

func newsletterZeile(n search.Newsletter, e newsletterEintrag, regel *newsletterRule, sendet bool) newsletterAbsender {
	z := newsletterAbsender{Account: n.Account, Address: n.Address, Name: n.Name, Count: n.Count, Subject: n.Subject, Folder: n.Folder, Confirmed: n.Confirmed,
		Spam: n.Spam, Way: newsletterWeg(n), KeptAt: e.KeptAt, UnsubAt: e.Unsubscribed, How: e.How, TriedAt: e.TriedAt, Problem: e.Problem, Sending: sendet, Rule: regel}
	if n.Newest != 0 {
		z.Date = time.UnixMilli(n.Newest).UTC().Format(time.RFC3339)
	}
	if sendet {
		z.Problem = ""
	}
	if ab, err := time.Parse(time.RFC3339, e.Unsubscribed); err == nil {
		z.Since, z.UnderWay = newsletterDanach(n.Dates, ab)
	}
	switch {
	case z.UnsubAt != "" && z.Since > 0 && regel == nil && !n.Spam:
		z.State = "weiter"
	case z.UnsubAt != "":
		z.State = "abgemeldet"
	case z.KeptAt != "" || regel != nil:
		z.State = "behalten"
	default:
		z.State = "offen"
	}
	return z
}

// newsletterDanach: how many mails came after unsubscribing, and how many of them so soon that they may have been under way
func newsletterDanach(dates []int64, ab time.Time) (zaehlen, unterwegs int) {
	for _, d := range dates {
		switch t := time.UnixMilli(d); {
		case t.After(ab.Add(newsletterFrist)):
			zaehlen++
		case t.After(ab):
			unterwegs++
		}
	}
	return zaehlen, unterwegs
}

// newsletterRegeln: the own rule that takes the mails of a sender, if it looks at the sender only: then the owner has
// decided. A broken file of rules is reported where rules are shown and used.
func (s *server) newsletterRegeln(list []search.Newsletter) func(search.Newsletter) *newsletterRule {
	eigene := map[string][]*rules.Rule{}
	for _, n := range list {
		if _, ok := eigene[n.Account]; ok || s.Config.Rules == nil {
			continue
		}
		rs, _ := s.Rules().LoadOwn(n.Account)
		eigene[n.Account] = slices.DeleteFunc(rs, func(r *rules.Rule) bool {
			c := r.Simple()
			return c == nil || r.In() != "" || slices.ContainsFunc(c, func(c rules.Condition) bool { return c.Field != "from" && c.Field != rules.FieldDomain })
		})
	}
	return func(n search.Newsletter) *newsletterRule {
		m := &rules.Message{From: n.Name + " <" + n.Address + ">"}
		for _, r := range eigene[n.Account] {
			if r.When.Matches(m) {
				return &newsletterRule{r.ID, r.FolderName()}
			}
		}
		return nil
	}
}

type newsletterAnfrage struct {
	Account string `json:"account"`
	Address string `json:"address"`
	Name    string `json:"name"`
}

func (a *newsletterAnfrage) pruefen() error {
	a.Address = strings.ToLower(strings.TrimSpace(a.Address))
	if a.Account == "" || a.Address == "" {
		return lang.Error("Es fehlt der Absender oder das Postfach.")
	}
	return nil
}

// newsletterAbmelden sends the one-click request. The page says with stand which request it knows of as the last one; if
// there has been another one since (a second click, a second tab), nothing is sent. The answer says whether the sender
// confirmed it; if not, nothing is recorded as unsubscribed.
func (s *server) newsletterAbmelden(w http.ResponseWriter, r *http.Request) {
	var b struct {
		newsletterAnfrage
		Stand string `json:"stand"` // triedAt as the page knows it
	}
	err := body(r, &b)
	if err == nil {
		err = b.pruefen()
	}
	if err != nil {
		sendJSON(w, 400, apiError{Error: lang.T("Ungültige Anfrage: ") + err.Error()})
		return
	}
	if s.Unsub == nil || s.Search == nil {
		sendJSON(w, 409, apiError{Error: lang.T("Abmelden geht hier nicht.")})
		return
	}
	abgelehnt := func(status int, msg string) { sendJSON(w, status, apiError{Error: msg}) }
	list, err := s.Search.Newsletters(r.Context(), newsletterSeit())
	if err != nil {
		sucheFehler(w, err)
		return
	}
	i := slices.IndexFunc(list, func(n search.Newsletter) bool { return n.Account == b.Account && n.Address == b.Address })
	var n search.Newsletter
	if i >= 0 {
		n = list[i]
	}
	if newsletterWeg(n) == "github" {
		abgelehnt(409, lang.T("GitHub-Benachrichtigungen stellst du in den Einstellungen von GitHub ab."))
		return
	}
	link, way, err := s.Search.UnsubLink(r.Context(), b.Account, b.Address, newsletterSeit())
	if err != nil {
		sucheFehler(w, err)
		return
	}
	if way != search.WayClick {
		abgelehnt(409, lang.T("Dieser Absender nimmt keine Abmeldung mit einem Klick an."))
		return
	}

	// From here on only one request can be under way for this sender, and it is on record before it is sent: if
	// Mail-Tools is closed in between, the page knows that one may have arrived.
	k := [2]string{b.Account, b.Address}
	s.newsletter.mu.Lock()
	eintraege, err := s.newsletterLaden()
	var e newsletterEintrag
	if i := newsletterSuchen(eintraege, b.Account, b.Address); i >= 0 {
		e = eintraege[i]
	}
	ab, _ := time.Parse(time.RFC3339, e.Unsubscribed)
	danach, _ := newsletterDanach(n.Dates, ab)
	switch {
	case err != nil:
		s.newsletter.mu.Unlock()
		abgelehnt(500, lang.T("Nichts gesendet. ")+fehlertext(err))
		return
	case s.newsletter.sendet[k]:
		s.newsletter.mu.Unlock()
		abgelehnt(409, lang.T("Die Abmeldung ist schon unterwegs."))
		return
	case e.TriedAt != b.Stand, e.Unsubscribed != "" && danach == 0:
		s.newsletter.mu.Unlock()
		abgelehnt(409, lang.T("Nichts gesendet: Die Abmeldung wurde inzwischen schon verschickt, vielleicht in einem anderen Fenster."))
		return
	}
	if err := s.newsletterAendern(b.Account, b.Address, func(e *newsletterEintrag) {
		e.TriedAt, e.Problem = time.Now().UTC().Format(time.RFC3339Nano), newsletterOffen
		if b.Name != "" {
			e.Name = b.Name
		}
	}); err != nil {
		s.newsletter.mu.Unlock()
		abgelehnt(500, lang.T("Nichts gesendet, weil es sich nicht merken lässt. ")+fehlertext(err))
		return
	}
	if s.newsletter.sendet == nil {
		s.newsletter.sendet = map[[2]string]bool{}
	}
	s.newsletter.sendet[k] = true
	s.newsletter.mu.Unlock()

	// Not the context of the request: closing the page must not break off what the sender may already have received
	fehler := s.Unsub.OneClick(context.Background(), link) // its errors are written for the owner and never contain the link

	s.newsletter.mu.Lock()
	delete(s.newsletter.sendet, k)
	err = s.newsletterAendern(b.Account, b.Address, func(e *newsletterEintrag) {
		if fehler != nil {
			e.Problem = fehler.Error()
			return
		}
		e.Unsubscribed, e.How, e.KeptAt, e.Problem = isoNow(), "klick", "", ""
	})
	s.newsletter.mu.Unlock()
	switch {
	case err != nil && fehler == nil:
		abgelehnt(500, lang.T("Der Absender hat die Abmeldung bestätigt, sie lässt sich aber nicht merken. ")+fehlertext(err))
	case fehler != nil:
		sendJSON(w, 200, map[string]any{"confirmed": false, "message": fehler.Error()})
	default:
		sendJSON(w, 200, map[string]any{"confirmed": true})
	}
}

// newsletterMerken keeps a decision without contacting anybody: behalten; abgemeldet, which the owner did elsewhere; or
// offen, which takes either back.
func (s *server) newsletterMerken(w http.ResponseWriter, r *http.Request) {
	var b struct {
		newsletterAnfrage
		Was string `json:"was"`
	}
	err := body(r, &b)
	if err == nil {
		err = b.pruefen()
	}
	if err == nil && !slices.Contains([]string{"behalten", "abgemeldet", "offen"}, b.Was) {
		err = lang.Error("Unbekannte Entscheidung.")
	}
	if err != nil {
		sendJSON(w, 400, apiError{Error: lang.T("Ungültige Anfrage: ") + err.Error()})
		return
	}
	s.newsletter.mu.Lock()
	defer s.newsletter.mu.Unlock()
	if s.newsletter.sendet[[2]string{b.Account, b.Address}] {
		sendJSON(w, 409, apiError{Error: lang.T("Die Abmeldung ist noch unterwegs. Einen Moment, dann erneut versuchen.")})
		return
	}
	if err := s.newsletterAendern(b.Account, b.Address, func(e *newsletterEintrag) {
		e.KeptAt, e.Unsubscribed, e.How, e.Problem = "", "", "", ""
		if b.Name != "" {
			e.Name = b.Name
		}
		switch b.Was {
		case "behalten":
			e.KeptAt = isoNow()
		case "abgemeldet":
			e.Unsubscribed, e.How = isoNow(), "selbst"
		}
	}); err != nil {
		sendJSON(w, 500, apiError{Error: lang.T("Nichts gespeichert. ") + fehlertext(err)})
		return
	}
	sendJSON(w, 200, map[string]any{"ok": true})
}

// newsletterSeite sends the browser to the sender's page for unsubscribing. The link is only in this redirect, not in the
// page of Mail-Tools, and the sender does not learn where the browser came from.
func (s *server) newsletterSeite(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "no-store")
	q := r.URL.Query()
	b := newsletterAnfrage{Account: q.Get("account"), Address: q.Get("address")}
	err := b.pruefen()
	link := ""
	if err == nil && (s.Unsub == nil || s.Search == nil) {
		err = lang.Error("Abmelden geht hier nicht.")
	}
	if err == nil {
		link, _, err = s.Search.UnsubLink(r.Context(), b.Account, b.Address, newsletterSeit())
	}
	if err == nil {
		err = s.Unsub.CheckPage(r.Context(), link)
	}
	if err != nil {
		h.Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusConflict)
		w.Write([]byte(fehlertext(err)))
		return
	}
	h.Set("Location", link) // not http.Redirect: it writes the link into a page as well
	w.WriteHeader(http.StatusSeeOther)
}
