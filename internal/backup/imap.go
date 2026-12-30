package backup

import (
	"context"
	"errors"
	"slices"
	"sort"
	"strings"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"mail-tools/internal/imapx"
	"mail-tools/internal/lang"
)

// Client holt Mails eines Kontos (in Tests ein Ersatz). It changes nothing on the server.
type Client interface {
	// Mailboxes: the folders of the account, with what the server says about them.
	Mailboxes(ctx context.Context) ([]*imap.ListData, error)
	// Open opens a folder for reading: its UIDVALIDITY and the number the next mail gets (0: the server does not say).
	Open(ctx context.Context, mailbox string) (validity, next uint32, err error)
	// Heads reads the header lines of mails in the folder, without loading them whole. One the server names but does not deliver has no key.
	Heads(ctx context.Context, mailbox string, q HeadQuery) ([]Head, error)
	// Load loads mails whole. One the server does not deliver is left out.
	Load(ctx context.Context, mailbox string, uids []uint32, onMail func(uid uint32, source []byte) error) error
	// Holds: which of these mails lie in the folder, whatever their date, by their keys in the index.
	Holds(ctx context.Context, mailbox string, keys []string) (map[string]bool, error)
	Logout()
}

// HeadQuery: which mails of a folder, and what to read of them besides the key.
type HeadQuery struct {
	First uint32   // all from this number on (0: none)
	Open  []uint32 // and these, as far as they are still there
	headFields
}

// IMAPClient ist der Client auf einer echten Verbindung (ImapClient.js).
type IMAPClient struct {
	*imapx.Conn
	Log Logf
}

// Connect verbindet und meldet an.
func Connect(ctx context.Context, cred imapx.Credentials, o imapx.Options, log Logf) (*IMAPClient, error) {
	c, err := imapx.Dial(ctx, cred, o)
	if err != nil {
		return nil, err
	}
	return &IMAPClient{Conn: c, Log: log}, nil
}

const (
	fetchBatch  = 50  // Mails je UID FETCH (eine einzige lange Liste lehnt der Server ab)
	deleteBatch = 200 // UIDs je Loeschbefehl
)

type mailboxInfo struct {
	path, name string
	rang       int
	skip       bool
}

// mailboxOrder: normale Ordner zuerst, "virtuelle" Sammelordner zuletzt. Bei Gmail liegt jede Mail zusaetzlich in
// "Alle Nachrichten" (\All), "Markiert" (\Flagged) und "Wichtig" (\Important). Weil der Duplikat-Index die erste
// gespeicherte Kopie behaelt, landet jede Mail so in ihrem Label-Ordner und nur Mails ohne Label (archiviert)
// unter "Alle Nachrichten". Erkennung ueber SPECIAL-USE (RFC 6154), nicht ueber den Hostnamen. Reine
// Sammelordner (\Noselect, \NonExistent) werden uebersprungen.
func mailboxOrder(list []*imap.ListData) []mailboxInfo {
	out := make([]mailboxInfo, 0, len(list))
	for _, l := range list {
		mb := mailboxInfo{path: l.Mailbox, name: l.Mailbox}
		if l.Delim != 0 {
			if i := strings.LastIndex(l.Mailbox, string(l.Delim)); i >= 0 {
				mb.name = l.Mailbox[i+1:]
			}
		}
		for _, a := range l.Attrs {
			switch {
			case a == imap.MailboxAttrNoSelect || a == imap.MailboxAttrNonExistent:
				mb.skip = true
			case strings.EqualFold(string(a), string(imap.MailboxAttrAll)):
				mb.rang = 3
			case strings.EqualFold(string(a), string(imap.MailboxAttrFlagged)) || strings.EqualFold(string(a), `\Important`):
				mb.rang = max(mb.rang, 2)
			}
		}
		out = append(out, mb)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].rang < out[j].rang })
	return out
}

func uidSet(uids []uint32) imap.UIDSet {
	var s imap.UIDSet
	for _, u := range uids {
		s.AddNum(imap.UID(u))
	}
	return s
}

func (c *IMAPClient) Open(ctx context.Context, mailbox string) (uint32, uint32, error) {
	validity, err := c.Select(ctx, mailbox, true)
	return validity, c.UIDNext(), err
}

func (c *IMAPClient) Heads(ctx context.Context, mailbox string, q HeadQuery) ([]Head, error) {
	if _, err := c.Select(ctx, mailbox, true); err != nil {
		return nil, err
	}
	var out []Head
	got := map[uint32]bool{}
	saw := func(h Head) {
		if !got[h.UID] {
			got[h.UID] = true
			out = append(out, h)
		}
	}
	var asked []uint32
	if q.First > 0 {
		uids, err := c.UIDsFrom(ctx, q.First)
		capped := errors.Is(err, imapx.ErrIncomplete)
		if err != nil && !capped {
			if c.Err() != nil {
				return nil, err
			}
			// Eine abgelehnte Suche darf nie als "0 Mails" gelten, sonst meldet der Lauf Erfolg, ohne geprueft zu haben
			return nil, lang.Errorf("IMAP-Suche in \"%s\" fehlgeschlagen (Server hat die Anfrage abgelehnt): %w", mailbox, err)
		}
		asked = uids
		// Ranges without a gap between them, the last one open: so a mail that the search left out is read too (some servers cap it)
		from := q.First
		for len(uids) > 0 || capped {
			to := uint32(0) // the last mail there is
			if len(uids) > checkBatch {
				to = uids[checkBatch-1]
			}
			set := imap.UIDSet{}
			set.AddRange(imap.UID(from), imap.UID(to))
			err := readHeads(ctx, c.Conn, set, q.headFields, func(h Head) {
				if h.UID >= q.First { // “n:*” always names the last mail
					saw(h)
				}
			})
			if err != nil {
				return nil, err
			}
			if to == 0 {
				break
			}
			from, uids = to+1, uids[checkBatch:]
		}
	}
	for part := range slices.Chunk(q.Open, fetchBatch) {
		if err := readHeads(ctx, c.Conn, uidSet(part), q.headFields, saw); err != nil {
			return nil, err
		}
	}
	// Deleted or moved by now, or did the server leave them out?
	missing := slices.DeleteFunc(slices.Concat(asked, q.Open), func(u uint32) bool { return got[u] })
	for part := range slices.Chunk(missing, fetchBatch) {
		err := c.Do(ctx, true, func(cl *imapclient.Client) error {
			data, err := cl.UIDSearch(&imap.SearchCriteria{UID: []imap.UIDSet{uidSet(part)}}, nil).Wait()
			if err != nil {
				return err
			}
			for _, u := range data.AllUIDs() {
				saw(Head{UID: uint32(u)})
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	slices.SortFunc(out, func(a, b Head) int { return int(int64(a.UID) - int64(b.UID)) })
	return out, nil
}

func (c *IMAPClient) Load(ctx context.Context, mailbox string, uids []uint32, onMail func(uint32, []byte) error) error {
	if _, err := c.Select(ctx, mailbox, true); err != nil {
		return err
	}
	type raw struct {
		uid uint32
		src []byte
	}
	for part := range slices.Chunk(uids, fetchBatch) {
		var got []raw
		whole := []*imap.FetchItemBodySection{{Peek: true}}
		err := c.FetchEach(ctx, uidSet(part), &imap.FetchOptions{UID: true, BodySection: whole}, func(m *imapclient.FetchMessageBuffer) {
			if len(m.BodySection) > 0 {
				got = append(got, raw{uint32(m.UID), m.BodySection[0].Bytes})
			}
		})
		if err != nil {
			return err
		}
		for _, m := range got {
			if err := onMail(m.uid, m.src); err != nil {
				return err
			}
		}
	}
	return nil
}

// DeleteByUID loescht Mails endgueltig (\Deleted setzen, dann UID EXPUNGE bzw. EXPUNGE), in Paketen. The latter, on a server without UIDPLUS, takes everything
// in the folder that is marked as deleted: if that is more than these mails, nothing is done. The number is right with an error too.
func (c *IMAPClient) DeleteByUID(ctx context.Context, mailbox string, uids []uint32) (int, error) {
	if len(uids) == 0 {
		return 0, nil
	}
	if err := c.May(imapx.Delete); err != nil {
		return 0, err
	}
	if _, err := c.Select(ctx, mailbox, false); err != nil {
		return 0, err
	}
	n := 0
	for part := range slices.Chunk(uids, deleteBatch) {
		set := uidSet(part)
		err := c.Do(ctx, false, func(cl *imapclient.Client) error {
			if !cl.Caps().Has(imap.CapUIDPlus) {
				marked, err := cl.UIDSearch(&imap.SearchCriteria{Flag: []imap.Flag{imap.FlagDeleted}}, nil).Wait()
				if err != nil {
					return err
				}
				if slices.ContainsFunc(marked.AllUIDs(), func(u imap.UID) bool { return !slices.Contains(uids, uint32(u)) }) {
					return lang.Errorf("im Ordner „%s“ sind schon andere Mails als gelöscht markiert, und der Server kann einzelne nicht getrennt löschen", mailbox)
				}
			}
			if err := cl.Store(set, &imap.StoreFlags{Op: imap.StoreFlagsAdd, Silent: true, Flags: []imap.Flag{imap.FlagDeleted}}, nil).Close(); err != nil {
				return err
			}
			if cl.Caps().Has(imap.CapUIDPlus) {
				return cl.UIDExpunge(set).Close()
			}
			return cl.Expunge().Close()
		})
		if err != nil {
			return n, err
		}
		n += len(part)
	}
	return n, nil
}

// searchedKeys: up to so many mails are searched for one by one. For more, one read of the whole folder is cheaper.
const searchedKeys = 10

// Holds searches for the Message-ID. A mail without one, or with one no search can be trusted with, needs a look at the whole folder.
func (c *IMAPClient) Holds(ctx context.Context, mailbox string, keys []string) (map[string]bool, error) {
	out := map[string]bool{}
	if len(keys) > searchedKeys || slices.ContainsFunc(keys, func(k string) bool {
		return isFallback(k) || strings.ContainsFunc(k, func(r rune) bool { return r <= ' ' || r > '~' })
	}) {
		all := map[string]bool{}
		if err := readFolderKeys(ctx, c.Conn, mailbox, func(key string, _ imap.UID) { all[key] = true }, func(int, int) {}); err != nil {
			return nil, err
		}
		for _, k := range keys {
			out[k] = all[k]
		}
		return out, nil
	}
	if _, err := c.Select(ctx, mailbox, true); err != nil {
		return nil, err
	}
	for _, k := range keys {
		err := c.Do(ctx, true, func(cl *imapclient.Client) error {
			data, err := cl.UIDSearch(&imap.SearchCriteria{Header: []imap.SearchCriteriaHeaderField{{Key: "Message-ID", Value: k}}}, nil).Wait()
			if err == nil {
				out[k] = len(data.AllUIDs()) > 0
			}
			return err
		})
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}
