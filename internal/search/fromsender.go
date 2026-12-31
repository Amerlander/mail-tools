package search

import (
	"context"
	"database/sql"

	"mail-tools/internal/lang"
)

// SenderMail is a mail in the backup as a list names it.
type SenderMail struct {
	ID      int64   `json:"id"` // for GetMessage
	Account string  `json:"account"`
	From    string  `json:"from"`
	Subject string  `json:"subject"`
	Date    *string `json:"date"` // ISO
}

// FromSender: the mails this address has sent, in every account and folder, the newest first, limit of them from offset on, and how many there are.
func (s *Service) FromSender(ctx context.Context, address string, offset, limit int) (mails []SenderMail, total int, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.bereit()
	if d == nil {
		return nil, 0, fehler(409, lang.T("Noch kein Suchindex vorhanden. Bitte zuerst den Index aufbauen."))
	}
	const where = ` FROM docs WHERE sender_addr = ? COLLATE NOCASE`
	if err := d.QueryRowContext(ctx, `SELECT count(*)`+where, address).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := d.QueryContext(ctx, `SELECT id, account, subject, sender_name, sender_addr, date_ts`+where+` ORDER BY date_ts DESC, id DESC LIMIT ? OFFSET ?`, address, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	mails = []SenderMail{}
	for rows.Next() {
		var m SenderMail
		var name, addr string
		var ts sql.NullInt64
		if err := rows.Scan(&m.ID, &m.Account, &m.Subject, &name, &addr, &ts); err != nil {
			return nil, 0, err
		}
		if m.From = addr; name != "" {
			m.From = name + " <" + addr + ">"
		}
		if ts.Valid {
			m.Date = jsISO(ts.Int64)
		}
		mails = append(mails, m)
	}
	return mails, total, rows.Err()
}
