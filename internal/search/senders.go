package search

import (
	"context"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"mail-tools/internal/rules"
)

// Where a mail comes from, for the preview and for sorting: what the owner's mail provider says about its sender
// (authnote.go) or the own check has found (judge.go), and whether the owner has dealt with that sender before. „Not confirmed“ alone means little, because
// authorities, museums and small firms often do not sign their mail; only together with a new sender does it tell
// something. Measured on two months of the owner's mail (December 2026): of 670 spam mails the rules had left in the inbox, 555
// were from new senders that were not confirmed, against 16 genuine mails from 6 senders.

// States of an Origin
const (
	OriginConfirmed   = rules.OriginConfirmed // the domain in From is genuine
	OriginUnconfirmed = "unconfirmed"         // nothing confirms it: not signed, or signed by somebody else
	OriginFailed      = rules.OriginFailed    // a check failed
	OriginUnchecked   = rules.OriginUnchecked // nobody could tell: no note of the provider, and not checked, or checked too late to say
)

// Reasons of an Origin
const (
	WhyUnsigned  = "unsigned"  // no valid signature
	WhyForeign   = "foreign"   // signed, but by another domain (Signer; empty if nobody has checked that signature)
	WhyServer    = "server"    // SPF: the server may not send for the domain
	WhySignature = "signature" // DKIM: the signature does not fit the mail; failed by the provider's check, else only unconfirmed
	WhyPolicy    = "policy"    // DMARC: the domain itself says that such a mail is not its own
)

// Origin says what is known about the sender of a mail (Judge).
type Origin struct {
	State  string `json:"state"`
	Domain string `json:"domain,omitempty"` // the registrable domain in From
	Why    string `json:"why,omitempty"`    // unconfirmed, failed
	Signer string `json:"signer,omitempty"` // WhyForeign: who signed instead
}

// originOf: what the mail provider (nil: an unknown one) says about the sender of a mail. from is the address in From.
func originOf(h []headerLine, p *provider, from string) Origin {
	o := Origin{State: OriginUnchecked, Domain: fromOrg(h, from)}
	if p == nil {
		return o
	}
	switch senderNote(h, p, from) {
	case noteConfirmed:
		o.State = OriginConfirmed
		return o
	case noteFailed:
		o.State, o.Why = OriginFailed, WhySignature
		for _, l := range h {
			if !p.wrote(l) {
				continue
			}
			res, _ := parseNote(l.value)
			for _, r := range res {
				switch {
				case r.method == "dmarc" && fails([]noteResult{r}):
					o.Why = WhyPolicy
				case r.method == "spf" && o.Why != WhyPolicy && fails([]noteResult{r}):
					o.Why = WhyServer
				}
			}
		}
		return o
	}
	notes := p.trusted(h)
	if len(notes) == 0 {
		return o
	}
	o.State, o.Why = OriginUnconfirmed, WhyUnsigned
	for _, v := range notes {
		res, _ := parseNote(v)
		for _, r := range res {
			if r.method == "spf" { // what follows may be the sender's own words, as in confirms
				break
			}
			if r.method == "dkim" && r.result == "pass" && o.Signer == "" {
				d := r.props["header.d"]
				if d == "" {
					d = domainOf(r.props["header.i"])
				}
				if o.Signer = rules.OrgDomain(d); o.Signer != "" {
					o.Why = WhyForeign
				}
			}
		}
	}
	return o
}

// headMax: longer than any header the backup holds.
const headMax = 1 << 20

// origin of a mail in the index; nil for the owner's own mails, and where it cannot be told. The preview goes on without it.
func (s *Service) origin(id string) *Origin {
	r, abs, err := s.datei(id)
	if err != nil || isSentFolder(r.folder) || IsDraftsFolder(r.folder) || s.o.Hosts == nil {
		return nil
	}
	f, err := os.Open(abs)
	if err != nil {
		return nil
	}
	defer f.Close()
	head, err := io.ReadAll(io.LimitReader(f, headMax))
	if err != nil {
		return nil
	}
	o := s.Judge(r.account).Origin(head, r.from)
	return &o
}

// privateNames: names that exist only in one's own network. Machines there (a server that reports a full disk) never sign.
var privateNames = []string{"lan", "local", "localdomain", "internal", "intranet", "home", "home.arpa", "corp", "fritz.box"}

// KnownAfter: filed mail makes its sender known only once it is this old, so that a wave of spam that a rule files wrongly does
// not vouch for itself.
const KnownAfter = 30 * 24 * time.Hour

// Senders knows whom the owner has dealt with, for one account.
type Senders struct {
	own   map[string]bool // the owner's addresses
	known map[string]bool // addresses, and the domains of those that are no freemail
}

// Senders: nil without an error if the index cannot tell who is known. That is so before the first backup of the account and
// while the backup holds no sent mail at all; then everybody would look like a stranger. own: the owner's addresses. aside:
// paths of the folders whose mails say nothing about their senders, because that is where strangers are put.
func (s *Service) Senders(account string, own, aside []string) (*Senders, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.bereit()
	if d == nil {
		return nil, nil
	}
	list, err := s.ordner(d)
	if err != nil {
		return nil, err
	}
	if !slices.ContainsFunc(list, func(f folderRow) bool { return f.account == account }) {
		return nil, nil
	}
	x := newSenders(own)
	if some, err := x.fromIndex(d, aside); err != nil || !some {
		return nil, err
	}
	return x, nil
}

// EarlySenders is Senders for an account that is not in the index yet: what the index says of the other accounts, and what the mailboxes themselves
// say. to: recipients of mails the owner sent, from: senders of mails filed for KnownAfter („Name <address>“ each). nil if nobody was written to, as
// there. It also works without an index, on a nil *Service.
func (s *Service) EarlySenders(own, aside, to, from []string) (*Senders, error) {
	x, some := newSenders(own), false
	if s != nil {
		s.mu.Lock()
		defer s.mu.Unlock()
		if d := s.bereit(); d != nil {
			var err error
			if some, err = x.fromIndex(d, aside); err != nil {
				return nil, err
			}
		}
	}
	for _, r := range to {
		some = x.Wrote(r) || some
	}
	if !some {
		return nil, nil
	}
	for _, f := range from {
		if a := senderAddress(f); a != "" {
			x.know(a)
		}
	}
	return x, nil
}

func newSenders(own []string) *Senders {
	x := &Senders{own: map[string]bool{}, known: map[string]bool{}}
	for _, a := range own {
		x.own[strings.ToLower(a)] = true
	}
	return x
}

// fromIndex: whom the owner has written to and whose mails were filed, by the mails of all accounts. some: somebody was written to.
func (x *Senders) fromIndex(d *dbConn, aside []string) (some bool, err error) {
	written, err := contacts(d, nil)
	if err != nil || len(written) == 0 {
		return false, err
	}
	for a := range written {
		x.know(a)
	}
	bg := context.Background()
	rows, err := d.QueryContext(bg, `SELECT DISTINCT sender_addr, folder FROM docs WHERE spam = 0 AND trash = 0 AND sender_addr <> '' AND date_ts > 0 AND date_ts < ?`,
		time.Now().Add(-KnownAfter).UnixMilli())
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var a, folder string
		if err := rows.Scan(&a, &folder); err != nil {
			return false, err
		}
		if !slices.ContainsFunc(append([]string{"INBOX"}, aside...), func(f string) bool { return SameMailbox(folder, f) }) {
			x.know(a)
		}
	}
	return true, rows.Err()
}

// Contacts: whom the owner has written to. Narrower than Senders.Known, which also takes filed mail and everybody else at the same domain: having
// asked a shop something makes nobody of its newsletter.
type Contacts struct {
	accounts map[string]bool // those the index holds mails of
	written  map[string]bool
}

// Contacts: from the sent folders of these accounts, nil for all. Nil without an error until the index has taken in a backup completely; halfway
// through, the inbox may be in it and the sent mails not yet. The answer is kept until the index changes.
func (s *Service) Contacts(accounts []string) (*Contacts, error) {
	if s == nil {
		return nil, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.bereit()
	if d == nil || getMeta(d, "last_update_at") == nil {
		return nil, nil
	}
	key := "all"
	if accounts != nil {
		key = "of " + strings.Join(accounts, "\x00")
	}
	if c := s.contactsC[key]; c != nil {
		return c, nil
	}
	list, err := s.ordner(d)
	if err != nil {
		return nil, err
	}
	c := &Contacts{accounts: map[string]bool{}}
	for _, f := range list {
		c.accounts[f.account] = true
	}
	if c.written, err = contacts(d, accounts); err != nil {
		return nil, err
	}
	s.contactsC[key] = c
	return c, nil
}

// Covers: the index holds mails of the account, so whoever is not in Contacts is really somebody the owner has not written to.
func (c *Contacts) Covers(account string) bool { return c != nil && c.accounts[account] }

// WroteTo: the owner has written to exactly this address. Without Contacts to nobody.
func (c *Contacts) WroteTo(address string) bool {
	return c != nil && c.written[strings.ToLower(address)]
}

// SameMailbox: with or without the prefix some servers put before all folders.
func SameMailbox(a, b string) bool {
	norm := func(s string) string {
		s = strings.ToLower(s)
		for _, p := range []string{"inbox/", "inbox."} {
			s = strings.TrimPrefix(s, p)
		}
		return strings.ReplaceAll(s, ".", "/")
	}
	return norm(a) == norm(b)
}

func (x *Senders) know(address string) {
	address = strings.ToLower(address)
	x.known[address] = true
	if org := rules.OrgDomain(domainOf(address)); org != "" && !rules.Freemail(org) {
		x.known[org] = true
	}
}

// Wrote: the owner has written to these recipients („Name <address>, …“) since the index was updated. some: there is
// an address among them.
func (x *Senders) Wrote(recipients string) (some bool) {
	for _, a := range recipientAddrs(recipients) {
		x.know(a)
		some = true
	}
	return some
}

// senderAddress: the address in „Name <address>“, as the sorter has the sender; lower case, "" if there is not exactly one.
func senderAddress(from string) string {
	i := strings.LastIndexByte(from, '<')
	if i < 0 || !strings.HasSuffix(from, ">") {
		return ""
	}
	a := strings.ToLower(strings.TrimSpace(from[i+1 : len(from)-1]))
	if strings.Count(a, "@") != 1 || strings.Contains(from[:i], ">, ") {
		return ""
	}
	return a
}

// Known: the owner has written to the sender, or had filed mail from it for a while. Not one of the owner's own addresses, which
// anybody can put there. Less than the opposite of Stranger, which gives the benefit of the doubt.
func (x *Senders) Known(from string) bool {
	a := senderAddress(from)
	return a != "" && !x.own[a] && (x.known[a] || x.known[rules.OrgDomain(domainOf(a))])
}

// Own: one of the owner's addresses stands in From.
func (x *Senders) Own(from string) bool { return x.own[senderAddress(from)] }

// Stranger: the owner has neither written to the sender nor had filed mail from it for a while. Machines in one's own network are
// none, nor is a sender whose address cannot be told.
func (x *Senders) Stranger(from string) bool {
	a := senderAddress(from)
	if a == "" || x.own[a] {
		return false
	}
	return !OwnNetwork(from) && !x.known[a] && !x.known[rules.OrgDomain(domainOf(a))]
}

// OwnNetwork: the sender's address has a name that exists only in one's own network, so nobody can confirm it.
func OwnNetwork(from string) bool {
	domain := domainOf(senderAddress(from))
	return slices.ContainsFunc(privateNames, func(p string) bool { return domain == p || strings.HasSuffix(domain, "."+p) })
}

// IsSentFolder: a folder with the owner's own sent mails.
func IsSentFolder(p string) bool { return isSentFolder(p) && ordnerFlags(p) == 0 }
