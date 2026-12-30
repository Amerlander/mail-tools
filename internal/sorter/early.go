package sorter

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"mail-tools/internal/rules"
	"mail-tools/internal/search"
)

// Whom the owner knows comes from the backup (NewSenders). Before the first one, the assistant for a new installation asks the mailbox itself, because
// the first sorting would else put mails of people the owner knows among the spam.

// Dealings: whom the owner has dealt with, as the folders on the server say.
type Dealings struct {
	Sent  bool     // the folder of the sent mails is there and could be read
	To    []string // recipients of the sent mails („Name <address>, …“ each)
	Filed []string // senders of mails that have lain in a folder for a while
}

// Limits for ReadDealings: somebody waits for it.
const (
	dealtSent   = 5000 // the newest sent mails
	dealtFiled  = 5000 // the filed ones, over all folders
	dealtFolder = 500  // of these in one folder
	dealtBatch  = 250
	dealtSoft   = 15 * time.Second // nothing more is asked for after that
	dealtHard   = 30 * time.Second // the server does not answer
)

// ReadDealings reads from the headers to whom the owner has written and whose mails they filed: what the index would tell after a backup
// (search.Service.Senders), but only from the newest mails. It wants a connection of its own, because one whose server does not answer is given
// up. After an error it gives what was read until then.
func ReadDealings(ctx context.Context, c *IMAP, conf Conf, targets rules.Folders) (d Dealings, err error) {
	return readDealings(ctx, c, asideFolders(conf, targets), dealtSoft)
}

func readDealings(ctx context.Context, c *IMAP, aside []string, soft time.Duration) (d Dealings, err error) {
	until := time.Now().Add(soft)
	ctx, cancel := context.WithTimeout(ctx, dealtHard)
	defer cancel()
	folders, err := c.ListFolders(ctx)
	if err != nil {
		return d, err
	}
	for _, f := range folders {
		if f.NoMails || f.SpecialUse != `\Sent` && !search.IsSentFolder(f.Path) {
			continue
		}
		if err := c.newest(ctx, f.Path, &imap.SearchCriteria{}, dealtSent-len(d.To), until, func(e *imap.Envelope) {
			d.To = append(d.To, addressText(slices.Concat(e.To, e.Cc, e.Bcc)))
		}); err != nil {
			d.Sent = false
			return d, err
		}
		d.Sent = true
	}
	old := &imap.SearchCriteria{SentBefore: time.Now().Add(-search.KnownAfter)}
	for _, f := range Sortable(folders) {
		if sameFolder(f.Path, inbox) || junk(folders, f.Path) || slices.ContainsFunc(aside, func(a string) bool { return search.SameMailbox(a, f.Path) }) {
			continue
		}
		if err := c.newest(ctx, f.Path, old, min(dealtFolder, dealtFiled-len(d.Filed)), until, func(e *imap.Envelope) {
			d.Filed = append(d.Filed, addressText(e.From))
		}); err != nil && c.Err() != nil { // else it is only this folder
			return d, err
		}
	}
	return d, nil
}

// newest gives the envelopes of the mails in the folder that match, the newest first and at most n, until the time is up.
func (c *IMAP) newest(ctx context.Context, mailbox string, criteria *imap.SearchCriteria, n int, until time.Time, on func(*imap.Envelope)) error {
	if n <= 0 || time.Now().After(until) {
		return nil
	}
	if _, err := c.Select(ctx, mailbox, true); err != nil {
		return err
	}
	var uids []imap.UID
	if err := c.Do(ctx, true, func(cl *imapclient.Client) error {
		data, err := cl.UIDSearch(criteria, nil).Wait()
		if err == nil {
			uids = data.AllUIDs()
		}
		return err
	}); err != nil {
		return err
	}
	slices.SortFunc(uids, func(a, b imap.UID) int { return cmp.Compare(b, a) })
	for batch := range slices.Chunk(uids[:min(n, len(uids))], dealtBatch) {
		if time.Now().After(until) {
			return nil
		}
		if err := c.FetchEach(ctx, imap.UIDSetNum(batch...), &imap.FetchOptions{UID: true, Envelope: true}, func(m *imapclient.FetchMessageBuffer) {
			if m.Envelope != nil {
				on(m.Envelope)
			}
		}); err != nil {
			return err
		}
	}
	return nil
}
