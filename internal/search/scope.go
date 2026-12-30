package search

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"mail-tools/internal/lang"
	"mail-tools/internal/mailparse"
	"mail-tools/internal/rules"
)

// Scope is what an AI agent may see: the mails of its accounts, never spam and trash. It is the one place that decides
// this; every tool asks it (internal/server/mcptools.go).
type Scope struct{ accounts []string }

// NewScope for these accounts. Without any it allows nothing.
func NewScope(accounts []string) Scope { return Scope{slices.Clone(accounts)} }

// Accounts it allows.
func (c Scope) Accounts() []string { return slices.Clone(c.accounts) }

// Account: is this one allowed?
func (c Scope) Account(name string) bool { return slices.Contains(c.accounts, name) }

// Folder: may it see what is in this folder?
func (c Scope) Folder(account, folder string) bool {
	return c.Account(account) && !IsSpamFolder(folder) && !IsTrashFolder(folder)
}

// errOutside is the answer to a mail that is not there and to one that is not allowed alike: which of the two is nothing
// an agent should learn.
var errOutside = &Error{404, "There is no such mail (any more). Mail ids change when the search index is rebuilt: search again and use the new id."}

// ScopedHit is a hit of ScopedSearch. Ref is the id to read the mail with.
type ScopedHit struct {
	Ref string
	Hit
}

// ScopedResult: Result without what covers more than the scope (numbers per account and folder, hidden spam).
type ScopedResult struct {
	Total int
	Hits  []ScopedHit
	Fuzzy bool // nothing or little was found, so similar words count too
}

// ScopedSearch is Search within a scope. p.Accounts may narrow it, but never widen it.
func (s *Service) ScopedSearch(c Scope, p Params) (*ScopedResult, error) {
	allowed := []string{}
	for _, a := range c.accounts {
		if KontoRE.MatchString(a) && (len(p.Accounts) == 0 || slices.Contains(p.Accounts, a)) {
			allowed = append(allowed, a)
		}
	}
	if len(allowed) == 0 { // an empty list would mean all accounts
		return nil, &Error{403, "None of these accounts is open to this agent."}
	}
	p.Accounts, p.ExcludeSpam, p.ExcludeTrash, p.scoped = allowed, "1", "1", true
	s.mu.Lock() // hits and ids from the same index
	defer s.mu.Unlock()
	res, err := s.search(p)
	if err != nil {
		return nil, err
	}
	out := &ScopedResult{Total: res.Total, Fuzzy: res.FuzzyCount != nil}
	ids := []int64{}
	for _, h := range res.Hits {
		if c.Folder(h.Account, h.Folder) && !h.Spam && !h.Trash {
			ids = append(ids, h.ID)
		}
	}
	refs, err := s.refs(ids)
	if err != nil {
		return nil, err
	}
	for _, h := range res.Hits {
		ref := refs[h.ID]
		if ref == "" {
			continue
		}
		if h.FromAttachment { // of attachments an agent gets name, type and size, not the text
			h.Snippet = nil
		}
		out.Hits = append(out.Hits, ScopedHit{ref, h})
	}
	return out, nil
}

// ScopedFolders: the folders with mails, and how many.
func (s *Service) ScopedFolders(c Scope) ([]Group, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.bereit()
	if d == nil {
		return nil, fehler(409, lang.T("Noch kein Suchindex vorhanden."))
	}
	all, err := s.facetGroups(d, "", NormParams(Params{ExcludeSpam: "1", ExcludeTrash: "1"}), true)
	if err != nil {
		return nil, err
	}
	out := []Group{}
	for _, g := range all {
		if c.Folder(g.Account, g.Folder) {
			out = append(out, g)
		}
	}
	slices.SortFunc(out, func(a, b Group) int {
		if x := strings.Compare(a.Account, b.Account); x != 0 {
			return x
		}
		return localeCompare(a.Folder, b.Folder)
	})
	return out, nil
}

// --- Ids for agents: the number in the index and a mark of the mail itself. A rebuilt index hands out the numbers anew;
// without the mark an id from before would lead to another mail.

const refSQL = `SELECT id, account, folder, spam, trash, coalesce(msgid, ''), sender_addr, subject, coalesce(date_ts, 0) FROM docs WHERE id IN (`

type refRow struct {
	id              int64
	account, folder string
	spam, trash     bool
	mark            string
}

func scanRef(r interface{ Scan(...any) error }) (refRow, error) {
	var x refRow
	var msgid, from, subject string
	var date int64
	if err := r.Scan(&x.id, &x.account, &x.folder, &x.spam, &x.trash, &msgid, &from, &subject, &date); err != nil {
		return x, err
	}
	h := sha256.Sum256(fmt.Appendf(nil, "%q %q %q %q %d", x.account, msgid, from, subject, date))
	x.mark = hex.EncodeToString(h[:6])
	return x, nil
}

// refs under s.mu.
func (s *Service) refs(ids []int64) (map[int64]string, error) {
	out := map[int64]string{}
	d := s.bereit()
	if len(ids) == 0 || d == nil {
		return out, nil
	}
	ph, args := placeholders(ids)
	rows, err := d.QueryContext(context.Background(), refSQL+ph+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		x, err := scanRef(rows)
		if err != nil {
			return nil, err
		}
		out[x.id] = fmt.Sprintf("%d-%s", x.id, x.mark)
	}
	return out, rows.Err()
}

// ScopedMessage reads a mail by its Ref. What the scope does not allow is not even opened.
func (s *Service) ScopedMessage(c Scope, ref string) (*Message, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	number, err := s.scoped(c, ref)
	if err != nil {
		return nil, err
	}
	return s.message(number)
}

// ScopedMail is the same mail as it was parsed, with its account. Others read it too: not to be changed.
func (s *Service) ScopedMail(c Scope, ref string) (account string, m *mailparse.Mail, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	number, err := s.scoped(c, ref)
	if err != nil {
		return "", nil, err
	}
	r, m, err := s.geparst(number)
	if err != nil {
		return "", nil, err
	}
	return r.account, m, nil
}

// scoped: the number of a mail in the index, if the scope allows it. Under s.mu.
func (s *Service) scoped(c Scope, ref string) (string, error) {
	number, mark, ok := strings.Cut(ref, "-")
	id, err := strconv.ParseInt(number, 10, 64)
	if !ok || err != nil || !reID.MatchString(number) {
		return "", errOutside
	}
	d := s.bereit()
	if d == nil {
		return "", fehler(409, lang.T("Noch kein Suchindex vorhanden."))
	}
	x, err := scanRef(d.QueryRowContext(context.Background(), refSQL+`?)`, id))
	if err == sql.ErrNoRows {
		return "", errOutside
	}
	if err != nil {
		return "", err
	}
	if x.mark != mark || x.spam || x.trash || !c.Folder(x.account, x.folder) {
		return "", errOutside
	}
	return number, nil
}

// SentAs: name and address in the sender field of the newest mail the account has sent under a name, from this address if one
// is given. Both are empty if there is none.
func (s *Service) SentAs(account, address string) (name, from string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.bereit()
	if d == nil {
		return "", "", nil
	}
	rows, err := d.QueryContext(context.Background(), `SELECT folder, sender_name, sender_addr FROM docs
		WHERE account = ? AND spam = 0 AND trash = 0 AND sender_addr != '' AND (? = '' OR sender_addr = ?) ORDER BY date_ts DESC`,
		account, address, strings.ToLower(address))
	if err != nil {
		return "", "", err
	}
	defer rows.Close()
	for rows.Next() {
		var folder, n, a string
		if err := rows.Scan(&folder, &n, &a); err != nil {
			return "", "", err
		}
		if n != "" && !strings.Contains(n, "@") && isSentFolder(folder) { // some programs put the address there
			return n, a, nil
		}
	}
	return "", "", rows.Err()
}

// ScopedMailsMatching is MailsMatching within a scope.
func (s *Service) ScopedMailsMatching(ctx context.Context, c Scope, account string, match func(*rules.Message) bool, files int) ([]RuleMail, error) {
	return s.mailsMatching(ctx, account, c.Folder, match, files)
}

// ScopedMailsMatchingIn is MailsMatchingIn within a scope.
func (s *Service) ScopedMailsMatchingIn(ctx context.Context, c Scope, account string, in func(account, folder string) bool, match func(*rules.Message) bool, files int) ([]RuleMail, error) {
	return s.mailsMatching(ctx, account, func(account, folder string) bool { return c.Folder(account, folder) && in(account, folder) }, match, files)
}
