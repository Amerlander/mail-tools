package sorter

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"mail-tools/internal/rules"
)

// Between two runs Mail-Tools looks whether mails came into the default folder of an account or into one with rules of its own
// (internal/server/lookout.go). A plan for that (PlanOptions.New) goes by the same rules as that of a run, but reads only the new mails of
// these folders. What it knows nothing about stays as the last run wrote it down: mails that wait, those that are done with, suggestions.

// newReader is a client that reads only the mails from a UID on, as ReadMessages otherwise.
type newReader interface {
	ReadNew(ctx context.Context, mailbox, since string, first uint32) ([]Mail, error)
}

// ReadNew is ReadMessages for the mails from this UID on.
func (c *IMAP) ReadNew(ctx context.Context, mailbox, since string, first uint32) ([]Mail, error) {
	if _, err := c.Select(ctx, mailbox, true); err != nil {
		return nil, err
	}
	criteria := &imap.SearchCriteria{UID: []imap.UIDSet{{{Start: imap.UID(first), Stop: 0}}}}
	if since != "" {
		t, err := time.Parse("2006-01-02", since)
		if err != nil {
			return nil, err
		}
		criteria.Since = t
	}
	var uids []uint32
	err := c.Do(ctx, true, func(cl *imapclient.Client) error {
		data, err := cl.UIDSearch(criteria, nil).Wait()
		if err != nil {
			return err
		}
		for _, u := range data.AllUIDs() {
			if uint32(u) >= first { // "7:*" always names the last mail, also when that is mail 5
				uids = append(uids, uint32(u))
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return c.readUIDs(ctx, uids)
}

// newIn: from which UID on a folder is to be read; 0: not at all.
func (o *PlanOptions) newIn(path string) uint32 {
	for p, first := range o.New {
		if sameFolder(p, path) {
			return max(first, 1)
		}
	}
	return 0
}

// readNew: the new mails of a folder without those of Leave. newest: the highest UID there is, as far as is known.
func (o *PlanOptions) readNew(ctx context.Context, path, since string) (mails []Mail, newest uint32, err error) {
	first := o.newIn(path)
	if c, ok := o.Client.(newReader); ok {
		mails, err = c.ReadNew(ctx, path, since, first)
	} else {
		mails, err = o.Client.ReadMessages(ctx, path, since)
	}
	newest = first - 1
	for _, m := range mails {
		newest = max(newest, m.UID)
	}
	return slices.DeleteFunc(mails, func(m Mail) bool { return m.UID < first || m.MessageID != nil && o.Leave[*m.MessageID] }), newest, err
}

// WatchedFolders: the folders between two runs somebody has to look at: the default folders of the account first, then those with rules of their own
// that are there.
func WatchedFolders(list []FolderInfo, rs []*rules.Rule, conf Conf, unconfirmed rules.Folder) ([]string, error) {
	never, _, _, _ := resolveOne(list, unconfirmed, conf)
	at, err := newPlaces(list, rs, conf, never)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, path := range at.standard {
		if sameFolder(path, inbox) || hasFolder(list, path) {
			out = append(out, path)
		}
	}
	there, _ := at.folders()
	return append(out, there...), nil
}

// UndoneSince: the mails that were moved back since then because the owner undid a run, by Message-ID. The next run sorts them again; a look between two
// runs must not, or undoing would be of no use.
func UndoneSince(stateDir string, since time.Time) (map[string]bool, error) {
	fi, err := os.Stat(filepath.Join(stateDir, undoneFile))
	if err != nil || fi.ModTime().Before(since) {
		return nil, nil // most of the time
	}
	list, err := readUndone(stateDir)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, u := range list {
		if at, err := time.Parse(time.RFC3339, u.At); err == nil && !at.Before(since.Truncate(time.Second)) {
			for _, id := range u.Mails {
				out[id] = true
			}
			for _, id := range u.ToInbox {
				out[id] = true
			}
		}
	}
	return out, nil
}
