package search

import (
	"cmp"
	"context"
	"os"
	"slices"
	"strings"
	"time"

	"mail-tools/internal/lang"
)

// --- Senders of newsletters: whose mails offer to unsubscribe (docs.unsub). A sender counts per account, because the
// link in a mail unsubscribes the address it was sent to and no other.

// How a sender can be unsubscribed from (Newsletter.Way)
const (
	WayNone  = ""      // not at all: not confirmed, or in spam
	WayMail  = "mail"  // only by a mail to the sender
	WayPage  = "seite" // on a page of the sender
	WayClick = "klick" // with one request (RFC 8058)
)

var unsubWays = map[int]string{unsubNone: WayNone, unsubMail: WayMail, unsubPage: WayPage, unsubClick: WayClick}

// Newsletter is one sender in one account.
type Newsletter struct {
	Account, Address string
	Name, Subject    string // of the newest mail
	Recipients       string
	Folder           string // where the newest mail is, in the backup
	Newest           int64  // Unix ms
	Count            int    // mails outside spam and trash
	Confirmed        bool   // the sender is confirmed (Judge), at least for one mail
	Spam             bool   // the newest confirmed mail is in spam
	Way              string
	Dates            []int64 // of the confirmed mails outside spam and trash, newest first
}

// Newsletters: the senders with such mails since the given time, those with the most mails first. The owner's own mails
// and the trash are left out. Spam only tells that a sender ends up there: whoever has nothing but spam is not listed.
func (s *Service) Newsletters(ctx context.Context, since time.Time) ([]Newsletter, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.newsletters(ctx, since, "", "")
}

func (s *Service) newsletters(ctx context.Context, since time.Time, account, address string) ([]Newsletter, error) {
	d := s.bereit()
	if d == nil {
		return nil, fehler(409, lang.T("Noch kein Suchindex vorhanden."))
	}
	q := `SELECT account, sender_addr, sender_name, subject, recipients, folder, date_ts, spam, note, unsub FROM docs
    WHERE unsub > 0 AND trash = 0 AND sender_addr <> '' AND date_ts >= ?`
	args := []any{since.UnixMilli()}
	if address != "" {
		q, args = q+` AND account = ? AND sender_addr = ?`, append(args, account, address)
	}
	rows, err := d.QueryContext(ctx, q+` ORDER BY date_ts DESC, id DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type sender struct {
		Newsletter
		best int  // the best way among the confirmed mails
		seen bool // a confirmed mail came by, so the newest of them is known
	}
	all := map[[2]string]*sender{}
	for rows.Next() {
		var m Newsletter
		var spam bool
		var note, unsub int
		if err := rows.Scan(&m.Account, &m.Address, &m.Name, &m.Subject, &m.Recipients, &m.Folder, &m.Newest, &spam, &note, &unsub); err != nil {
			return nil, err
		}
		if isSentFolder(m.Folder) || IsDraftsFolder(m.Folder) {
			continue
		}
		confirmed := note == noteConfirmed
		if spam && !confirmed {
			continue // may be forged, says nothing about the sender
		}
		k := [2]string{m.Account, m.Address}
		n := all[k]
		if n == nil {
			n = &sender{Newsletter: m}
			all[k] = n
		}
		if confirmed && !n.seen {
			n.seen, n.Spam = true, spam
		}
		if spam {
			continue
		}
		n.Count++
		if confirmed {
			n.Confirmed, n.best = true, max(n.best, unsub)
			n.Dates = append(n.Dates, m.Newest)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := []Newsletter{}
	for _, n := range all {
		if n.Count == 0 {
			continue
		}
		if !n.Spam {
			n.Way = unsubWays[n.best]
		}
		out = append(out, n.Newsletter)
	}
	slices.SortFunc(out, func(a, b Newsletter) int {
		return cmp.Or(cmp.Compare(b.Count, a.Count), cmp.Compare(b.Newest, a.Newest), cmp.Compare(a.Address, b.Address), cmp.Compare(a.Account, b.Account))
	})
	return out, nil
}

// unsubTries: so many mails are opened to find the link, if the newest ones are gone or have changed
const unsubTries = 10

// UnsubLink: the link to unsubscribe the account from a sender, and the way it is meant for (WayClick, WayPage). It comes
// from the newest mail that offers the best way; mail, provider's note and own check are read anew, the index
// alone does not decide it. The link identifies the owner to the sender: it goes to the sender or the browser, never into
// a log or a message.
func (s *Service) UnsubLink(ctx context.Context, account, address string, since time.Time) (link, way string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	list, err := s.newsletters(ctx, since, account, address)
	if err != nil {
		return "", "", err
	}
	if len(list) == 0 {
		return "", "", fehler(404, lang.T("Von diesem Absender gibt es keine Newsletter mehr im Archiv."))
	}
	switch n := list[0]; {
	case n.Spam:
		return "", "", fehler(409, lang.T("Dieser Absender landet im Spam. Eine Abmeldung würde ihm nur verraten, dass es die Adresse gibt."))
	case !n.Confirmed:
		return "", "", fehler(409, lang.T("Dieser Absender ist nicht bestätigt. An ihn geht keine Abmeldung."))
	case n.Way != WayClick && n.Way != WayPage:
		return "", "", fehler(409, lang.T("Dieser Absender nimmt Abmeldungen nur per Mail an."))
	}
	dir, err := s.dataDir()
	if err != nil {
		return "", "", err
	}
	j := s.Judge(account)
	rows, err := s.db.QueryContext(ctx, `SELECT folder, eml FROM docs WHERE unsub >= ? AND note = ? AND spam = 0 AND trash = 0 AND date_ts >= ?
    AND account = ? AND sender_addr = ? ORDER BY unsub DESC, date_ts DESC, id DESC`, unsubPage, noteConfirmed, since.UnixMilli(), account, address)
	if err != nil {
		return "", "", err
	}
	var files []string
	for rows.Next() {
		var folder, eml string
		if err := rows.Scan(&folder, &eml); err != nil {
			rows.Close()
			return "", "", err
		}
		if len(files) < unsubTries && !isSentFolder(folder) && !IsDraftsFolder(folder) {
			files = append(files, eml)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return "", "", err
	}
	var away error // a mail is only in the second copy, which is out of reach
	for _, eml := range files {
		abs, _, err := s.find(dir, account, eml)
		if err != nil {
			away = err
		}
		if abs == "" {
			continue
		}
		raw, err := os.ReadFile(abs)
		if err != nil {
			continue
		}
		r, err := ExtractRecord(raw)
		if err != nil || !strings.EqualFold(r.SenderAddr, address) || j.note(raw, address) != noteConfirmed {
			continue
		}
		if kind, link := unsubOf(raw, j, address); link != "" {
			return link, unsubWays[kind], nil
		}
	}
	if away != nil {
		return "", "", fehler(409, away.Error())
	}
	return "", "", fehler(409, lang.T("Die Mails mit dem Link zum Abmelden liegen nicht mehr dort, wo der Suchindex sie kennt. Nach dem nächsten Lauf erneut versuchen."))
}
