package search

import (
	"cmp"
	"context"
	"database/sql"
	"runtime"
	"slices"
	"sync"

	"mail-tools/internal/lang"
	"mail-tools/internal/rules"
)

// --- The backed-up mails a rule applies to, for the preview of a new rule. Read from the index: opening every mail
// file would take minutes.

// RuleMail is a mail in the backup as far as a simple rule looks at it (sender, recipient, subject).
type RuleMail struct {
	ID              int64 // for GetMessage
	Account, Folder string
	Msg             rules.Message
	File            string // the .eml; only for the newest ones, empty if it is no longer there
	Date            string // ISO, empty if unknown

	eml string
	ts  int64
}

// MailsMatching: the mails (of one account, or of all) for which match is true, newest first, with the files of the
// newest `files`. The owner's own mails (sent, drafts) are left out: no rule ever sees them.
func (s *Service) MailsMatching(ctx context.Context, account string, match func(*rules.Message) bool, files int) ([]RuleMail, error) {
	return s.mailsMatching(ctx, account, func(string, string) bool { return true }, match, files)
}

// MailsMatchingIn is MailsMatching for some folders of the backup only.
func (s *Service) MailsMatchingIn(ctx context.Context, account string, in func(account, folder string) bool, match func(*rules.Message) bool, files int) ([]RuleMail, error) {
	return s.mailsMatching(ctx, account, in, match, files)
}

func (s *Service) mailsMatching(ctx context.Context, account string, allowed func(account, folder string) bool, match func(*rules.Message) bool, files int) ([]RuleMail, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.bereit()
	if d == nil {
		return nil, fehler(409, lang.T("Noch kein Suchindex vorhanden. Bitte zuerst den Index aufbauen."))
	}
	dir, err := s.dataDir()
	if err != nil {
		return nil, err
	}
	q, args := `SELECT id, account, folder, eml, subject, sender_name, sender_addr, recipients, date_ts FROM docs`, []any{}
	if account != "" {
		q, args = q+` WHERE account = ?`, append(args, account)
	}
	rows, err := d.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RuleMail{}
	leave := map[[2]string]bool{} // account and folder -> left out: not allowed, or the owner's own mails
	for rows.Next() {
		var m RuleMail
		var name, addr string
		var ts sql.NullInt64
		if err := rows.Scan(&m.ID, &m.Account, &m.Folder, &m.eml, &m.Msg.Subject, &name, &addr, &m.Msg.To, &ts); err != nil {
			return nil, err
		}
		where := [2]string{m.Account, m.Folder}
		skip, known := leave[where]
		if !known {
			skip = IsOwnFolder(m.Folder) || !allowed(m.Account, m.Folder)
			leave[where] = skip
		}
		m.Msg.From = name + " <" + addr + ">" // as the sorter reads it
		if skip || !match(&m.Msg) {
			continue
		}
		if ts.Valid {
			m.ts, m.Date = ts.Int64, *jsISO(ts.Int64)
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	slices.SortFunc(out, func(a, b RuleMail) int { return cmp.Compare(b.ts, a.ts) })
	newest := make([]*RuleMail, min(len(out), files))
	for i := range newest {
		newest[i] = &out[i]
	}
	s.locate(ctx, dir, newest)
	return out, ctx.Err()
}

// Locate fills in the files of these mails (of MailsMatching), as that does for the newest.
func (s *Service) Locate(ctx context.Context, mails []*RuleMail) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	dir, err := s.dataDir()
	if err != nil {
		return err
	}
	s.locate(ctx, dir, mails)
	return ctx.Err()
}

// locate, several at a time: each takes a few questions to the disk, and nobody else can search meanwhile.
func (s *Service) locate(ctx context.Context, dir string, mails []*RuleMail) {
	workers := min(8, runtime.NumCPU())
	var wg sync.WaitGroup
	for w := range workers {
		wg.Go(func() {
			for i := w; i < len(mails) && ctx.Err() == nil; i += workers {
				mails[i].File, _, _ = s.find(dir, mails[i].Account, mails[i].eml)
			}
		})
	}
	wg.Wait()
}

// IsOwnFolder: a folder with the owner's own mails, sent ones or drafts. No rule ever sees them.
func IsOwnFolder(p string) bool { return isSentFolder(p) || IsDraftsFolder(p) }

// IsDraftsFolder: a folder for drafts, by its usual names
func IsDraftsFolder(p string) bool {
	return slices.ContainsFunc(segmente(p), func(s string) bool { return CanonSegment(s).Key == "entwuerfe" })
}
