package imapx

import (
	"context"
	"slices"
	"time"

	"mail-tools/internal/lang"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

// Reading whole accounts, for whoever has to know every mail in them (internal/backup/missing.go, internal/transfer).

// ErrIncomplete: the server left out mails that it has.
var ErrIncomplete = lang.Error("unvollständige Antwort")

// Mailboxes: all folders, with the server's marks (SPECIAL-USE) where it has them.
func (c *Conn) Mailboxes(ctx context.Context) ([]*imap.ListData, error) {
	var list []*imap.ListData
	err := c.Do(ctx, true, func(cl *imapclient.Client) error {
		var opts *imap.ListOptions
		if cl.Caps().Has(imap.CapSpecialUse) {
			opts = &imap.ListOptions{ReturnSpecialUse: true}
		}
		var err error
		list, err = cl.List("", "*", opts).Collect()
		return err
	})
	return list, err
}

// AllUIDs of the selected folder, ascending. Fewer than the server counts in it is an error (some servers cap a search).
func (c *Conn) AllUIDs(ctx context.Context) ([]uint32, error) {
	var uids []uint32
	err := c.Do(ctx, true, func(cl *imapclient.Client) error {
		before := c.NumMessages()
		data, err := cl.UIDSearch(&imap.SearchCriteria{}, nil).Wait()
		if err != nil {
			return err
		}
		for _, u := range data.AllUIDs() {
			uids = append(uids, uint32(u))
		}
		after := before
		if mb := cl.Mailbox(); mb != nil { // with what the server reported meanwhile; the search is answered, so it is this folder
			after = int(mb.NumMessages)
		}
		if len(uids) < min(before, after) {
			return ErrIncomplete
		}
		return nil
	})
	slices.Sort(uids)
	return uids, err
}

// UIDsFrom: the UIDs of the selected folder from this one on, ascending.
func (c *Conn) UIDsFrom(ctx context.Context, first uint32) ([]uint32, error) {
	if first <= 1 {
		return c.AllUIDs(ctx)
	}
	var uids []uint32
	err := c.Do(ctx, true, func(cl *imapclient.Client) error {
		set := imap.UIDSet{}
		set.AddRange(imap.UID(first), 0)
		data, err := cl.UIDSearch(&imap.SearchCriteria{UID: []imap.UIDSet{set}}, nil).Wait()
		if err != nil {
			return err
		}
		for _, u := range data.AllUIDs() {
			if uint32(u) >= first { // "n:*" always names the last mail
				uids = append(uids, uint32(u))
			}
		}
		return nil
	})
	slices.Sort(uids)
	return uids, err
}

// FetchEach fetches from the selected folder, one mail after another.
func (c *Conn) FetchEach(ctx context.Context, set imap.UIDSet, o *imap.FetchOptions, fn func(*imapclient.FetchMessageBuffer)) error {
	return c.Do(ctx, true, func(cl *imapclient.Client) error {
		cmd := cl.Fetch(set, o)
		for {
			msg := cmd.Next()
			if msg == nil {
				return cmd.Close()
			}
			m, err := msg.Collect()
			if err != nil {
				cmd.Close()
				return err
			}
			fn(m)
		}
	})
}

// WithGrace: a context that ends d after ctx, for finishing the mail being sent when a run is cancelled.
func WithGrace(ctx context.Context, d time.Duration) (context.Context, func()) {
	out, cancel := context.WithCancel(context.WithoutCancel(ctx))
	stop := context.AfterFunc(ctx, func() {
		select {
		case <-time.After(d):
			cancel()
		case <-out.Done():
		}
	})
	return out, func() { stop(); cancel() }
}
