package backup

import (
	"encoding/json"
	"os"
	"path"
	"path/filepath"
	"slices"
	"time"

	"github.com/emersion/go-imap/v2"

	"mail-tools/internal/accounts"
	"mail-tools/internal/jsonx"
	"mail-tools/internal/sorter"
)

// The fast sync: a run looks in every folder only at what came after the last number (fetch.go). The server numbers the mails of a folder one
// after the other (UID), and a mail that is moved, copied or arrives gets the next number of its new folder, however old it is. So "what is
// new" shows every move as well. It reads the header lines of these mails and loads only those whole that the backup does not have.
//
// What it does not see is a mail that leaves a folder without getting a number elsewhere: one deleted for good, one archived at Gmail (it was
// in „Alle Nachrichten“ all along), and one that lay in two folders before and is taken out of one of them. That is for the full
// match (match.go).
//
// <account>_sync.json in the backup folder says up to where each folder was looked through:
//
//	{"server": "…", "user": "…", "folders": {"<path on the server>": {"uidValidity": 1, "next": 4711, "open": [12]}}}
//
// It is written only once a run got to its end and the backup followed what it saw. The full match adds mails to "open" that it finds missing. So a run that was cancelled misses nothing: the next one
// reads the same header lines again, and loads only what is not saved by then. If the file is missing, unreadable or of another mailbox, or a
// folder has another UIDVALIDITY, all header lines are read once.
//
// The second copy leaves the file out. Taking its place, the backup has to look at everything once, since it may lack the newest mails.

// SyncMark is up to where a folder of the server was looked through.
type SyncMark struct {
	UIDValidity uint32 `json:"uidValidity"`
	Next        uint32 `json:"next"` // the first number not looked at yet
	// Open: mails before that which have to be looked at again. They could not be saved, or it was not clear yet where they lie.
	Open []uint32 `json:"open,omitempty"`
}

func (m SyncMark) same(o SyncMark) bool {
	return m.UIDValidity == o.UIDValidity && m.Next == o.Next && slices.Equal(m.Open, o.Open)
}

type syncState struct {
	// Under the same name the account may be another mailbox today, and some servers give every folder the UIDVALIDITY 1
	Server  string              `json:"server"`
	User    string              `json:"user"`
	Folders map[string]SyncMark `json:"folders"`
}

// SyncFileFor: <dataDir>/<account>_sync.json
func SyncFileFor(dataDir, name string) string { return filepath.Join(dataDir, name+"_sync.json") }

// readSync: the marks of this mailbox, nil without any that can be used.
func readSync(dataDir, account string, k accounts.Imap) map[string]SyncMark {
	b, err := os.ReadFile(SyncFileFor(dataDir, account))
	if err != nil {
		return nil
	}
	var s syncState
	if json.Unmarshal(b, &s) != nil || s.Server != k.Host || s.User != k.User || len(s.Folders) == 0 {
		return nil
	}
	return s.Folders
}

func writeSync(dataDir, account string, k accounts.Imap, marks map[string]SyncMark) error {
	return writeJSON(SyncFileFor(dataDir, account), syncState{k.Host, k.User, marks})
}

// Looks: what a run looks at.
type Looks struct {
	Marks map[string]SyncMark // by the path of the folder on the server; nil: there are none
	Whole bool                // at every mail, whatever the marks say
	// Since is for a folder that cannot be compared with the last run, because there are no marks yet or the server numbered it anew. All its
	// mails are saved, but only those that arrived from then on are followed: the others may lie elsewhere in the backup for long, and moving
	// them is for the comparison with its preview. Zero: all are followed.
	Since time.Time
}

// folderLook: how one folder is looked at.
type folderLook struct {
	Looks
	mark    SyncMark
	known   bool // the numbers of the mark hold
	another bool // the account has marks, but none for this folder: it is new, and so are all its mails
	open    map[uint32]bool
}

func (o Looks) at(mailbox string, validity, next uint32) folderLook {
	m, ok := o.Marks[mailbox]
	f := folderLook{Looks: o, mark: m, open: map[uint32]bool{}, another: len(o.Marks) > 0 && !ok}
	// A server that counts from further down than before gives numbers away twice, whatever UIDVALIDITY says
	f.known = ok && m.UIDValidity == validity && m.Next > 0 && (next == 0 || next >= m.Next)
	if f.known {
		for _, u := range m.Open {
			f.open[u] = true
		}
	}
	return f
}

// query: the mails to look at.
func (f folderLook) query() HeadQuery {
	q := HeadQuery{First: 1, headFields: headFields{Arrived: !f.known && !f.another && !f.Since.IsZero()}}
	if f.known && !f.Whole {
		q.First, q.Open = f.mark.Next, f.mark.Open
	}
	return q
}

// fresh: the mail came to this folder since the last run, or that run could not finish with it.
func (f folderLook) fresh(h Head) bool {
	switch {
	case f.another:
		return true
	case f.known:
		return h.UID >= f.mark.Next || f.open[h.UID]
	}
	return !h.Arrived.Before(f.Since)
}

// marked: the mark once these mails were looked at. open is still empty.
func (f folderLook) marked(validity uint32, heads []Head) SyncMark {
	m := SyncMark{UIDValidity: validity, Next: 1}
	if f.known {
		m.Next = f.mark.Next
	}
	for _, h := range heads {
		m.Next = max(m.Next, h.UID+1)
	}
	return m
}

// again: these mails are looked at in the next run too.
func again(marks map[string]SyncMark, mailbox string, uids ...uint32) {
	m := marks[mailbox]
	m.Open = slices.Compact(slices.Sorted(slices.Values(append(m.Open, uids...))))
	marks[mailbox] = m
}

// followSince: from when on the mails of an account without marks are followed (Looks.Since). The version before this one looked at what had
// arrived from two days before „gesichert bis“ on, so nothing gets lost between the two. In a backup that never was complete nothing has lain
// elsewhere for long.
func followSince(state *jsonx.Object) time.Time {
	t, ok := parseISO(state.Str("coveredUntil"))
	if !ok {
		return time.Time{}
	}
	day, _ := atMidnight(ymd(t.In(time.Local).AddDate(0, 0, -2)))
	return day
}

// folderSide: what the list of folders says about the mails in one of them (Message).
type folderSide struct {
	layout        sorter.Layout
	drafts, trash []string
	aside         map[string]bool
}

func sideOf(list []*imap.ListData) folderSide {
	layout := layoutOf(list)
	return folderSide{layout, folderPaths(layout, draftFolders(list)), folderPaths(layout, trashFolders(list)), trashAndSpam(list)}
}

func (s folderSide) message(mb mailboxInfo, uid uint32, src []byte) *Message {
	return &Message{Source: src, Mailbox: Mailbox{Path: mb.path, Name: mb.name}, UID: uid, Layout: s.layout, DraftFolders: s.drafts,
		TrashFolders: s.trash, Aside: s.aside[mb.path]}
}

// savedByKey: the mail folder of a mail the backup has, going by its key alone. If the index names a draft or a version in the trash, only the
// content tells whether it is the same one (drafts.go), so the mail has to be loaded.
func (x *Index) savedByKey(key string, s folderSide) (string, bool) {
	e, ok := x.Get(key)
	if !ok {
		return "", false
	}
	at := path.Dir(e.Path)
	if isDrafts(at, s.drafts) || isTrash(at, s.trash) || !x.IsPresent(e) {
		return "", false
	}
	return e.Path, true
}
