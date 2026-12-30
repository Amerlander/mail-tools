// Package transfer copies the mails of one account into another: when changing the provider, or to make one account out of two.
//
// First a check reads both accounts (Read): the key of every mail in every folder, opened with EXAMINE. From that a plan
// (plan.go) says for every folder where its mails go, which are already there and which are missing. Run (run.go) copies
// the missing ones with their date and their flags. It only ever creates folders and adds mails in the account the mails go
// to; the other one is only read. What was copied is recorded (record.go).
//
// A transfer can be repeated at any time: whatever is there already is not copied again. That is also how an interrupted
// one goes on, and how mails that still arrived at the old address follow later.
package transfer

import (
	"cmp"
	"context"
	"crypto/sha1"
	"errors"
	"fmt"
	netmail "net/mail"
	"slices"
	"strings"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"mail-tools/internal/backup"
	"mail-tools/internal/imapx"
	"mail-tools/internal/lang"
	"mail-tools/internal/search"
	"mail-tools/internal/sorter"
)

// Kinds of folders that every account has under a name of its own.
const (
	Inbox   = "inbox"
	Sent    = "sent"
	Drafts  = "drafts"
	Archive = "archive"
	Trash   = "trash"
	Spam    = "spam"
	All     = "all" // a view of all mails (Gmail); only those that are in no other folder count here
)

// Key names a mail. Unlike in the backup, a Message-ID alone is not enough: some senders give every mail the same one, and the
// old account may be closed after the transfer.
type Key [sha1.Size]byte

// Mail is a mail in a folder.
type Mail struct {
	UID  uint32
	Size int64
	Key  Key
}

// Folder is a folder of an account.
type Folder struct {
	Path        string
	Segments    []string // without the server's prefix ("INBOX.", "[Gmail]/")
	Kind        string   // "" for the owner's own folders
	UIDValidity uint32
	Mails       []Mail // without those marked as deleted; for All without those in other folders

	group string
	next  uint32 // the first UID not read yet (follow.go)
}

// Mailbox is an account as the check found it.
type Mailbox struct {
	Folders   []*Folder
	delimiter string
	prefix    string          // new folders need it
	exists    map[string]bool // every path, those that hold no mails too
}

// Progress: how far reading an account has got.
type Progress struct {
	Folders     int    `json:"folders"`
	FoldersDone int    `json:"foldersDone"`
	Folder      string `json:"folder"` // being read
	Total       int    `json:"total"`  // mails in it
	Done        int    `json:"done"`
}

const readBatch = 1000 // mails per FETCH of the header lines

var keyLines = []string{"Message-ID", "Date", "From", "To", "Subject"}

func keyOf(header []byte, size int64) Key {
	h := backup.ParseHeaders(header)
	line := func(name string) string { return strings.Join(strings.Fields(h[name]), " ") }
	date := line("date")
	if t, err := netmail.ParseDate(date); err == nil {
		date = fmt.Sprint(t.Unix())
	}
	id := backup.NormalizeMessageID(h["message-id"])
	switch {
	case id != "":
		return sha1.Sum([]byte("id\x00" + id + "\x00" + date))
	case date != "":
		size = 0
	}
	return sha1.Sum(fmt.Appendf(nil, "no\x00%s\x00%s\x00%s\x00%s\x00%d", date, line("from"), line("to"), line("subject"), size))
}

// Read reads a whole account. It changes nothing on the server. A folder that cannot be read ends it with an error: mails
// that nobody knows about would be left behind.
func Read(ctx context.Context, conn *imapx.Conn, progress func(Progress)) (*Mailbox, error) {
	return readFrom(ctx, conn, nil, progress)
}

// readFrom reads each folder from its place on.
func readFrom(ctx context.Context, conn *imapx.Conn, places map[string]Place, progress func(Progress)) (*Mailbox, error) {
	list, err := conn.Mailboxes(ctx)
	if err != nil {
		return nil, readError(ctx, "", err)
	}
	mb := newMailbox(list)
	// Views of all mails first: a mail that arrives meanwhile is then found in its own folder, not only in the view
	order := slices.Clone(mb.Folders)
	slices.SortStableFunc(order, func(a, b *Folder) int { return cmp.Compare(b2i(b.Kind == All), b2i(a.Kind == All)) })
	for i, f := range order {
		err := readFolder(ctx, conn, f, places[f.Path], func(done, total int) {
			progress(Progress{Folders: len(mb.Folders), FoldersDone: i, Folder: f.Path, Total: total, Done: done})
		})
		if err != nil {
			return nil, readError(ctx, f.Path, err)
		}
	}
	mb.reduceViews()
	return mb, nil
}

func readError(ctx context.Context, folder string, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	where := lang.T("die Ordnerliste")
	if folder != "" {
		where = lang.T("der Ordner „%s“", folder)
	}
	var no *imap.Error
	switch {
	case errors.Is(err, imapx.ErrIncomplete):
		return lang.Errorf("Der Server hat nicht alle Mails genannt, als %s gelesen wurde. So könnten Mails fehlen, deshalb endet der Vergleich hier", where)
	case errors.As(err, &no):
		return lang.Errorf("Der Server meldet einen Fehler, als %s gelesen wurde: %s", where, no.Text)
	}
	return lang.Errorf("Die Verbindung brach ab, als %s gelesen wurde (%w)", where, err)
}

// newMailbox sorts out the folders that hold mails. Views of single marks (\Flagged, \Important) are left out: their mails are
// in other folders too, and the star goes along as a flag.
func newMailbox(list []*imap.ListData) *Mailbox {
	infos := make([]sorter.FolderInfo, len(list))
	mb := &Mailbox{exists: map[string]bool{}}
	for i, l := range list {
		infos[i] = sorter.FolderInfo{Path: l.Mailbox}
		if l.Delim != 0 {
			infos[i].Delimiter = string(l.Delim)
		}
		mb.exists[l.Mailbox] = true
	}
	mb.delimiter, mb.prefix = sorter.Namespace(infos)
	marked := map[*Folder]bool{}
	for _, l := range list {
		f := &Folder{Path: l.Mailbox, Segments: mb.segments(l.Mailbox)}
		skip := false
		for _, a := range l.Attrs {
			has := func(attrs ...imap.MailboxAttr) bool {
				return slices.ContainsFunc(attrs, func(b imap.MailboxAttr) bool { return strings.EqualFold(string(a), string(b)) })
			}
			switch {
			case has(imap.MailboxAttrNoSelect, imap.MailboxAttrNonExistent, imap.MailboxAttrFlagged, `\Important`):
				skip = true
			case has(imap.MailboxAttrSent):
				f.Kind = Sent
			case has(imap.MailboxAttrDrafts):
				f.Kind = Drafts
			case has(imap.MailboxAttrArchive):
				f.Kind = Archive
			case has(imap.MailboxAttrTrash):
				f.Kind = Trash
			case has(imap.MailboxAttrJunk):
				f.Kind = Spam
			case has(imap.MailboxAttrAll):
				f.Kind = All
			}
		}
		if skip {
			continue
		}
		marked[f] = f.Kind != ""
		if strings.EqualFold(f.Path, "INBOX") {
			f.Kind = Inbox
		} else if f.Kind == "" && len(f.Segments) == 1 {
			f.Kind = kindByName(f.Segments[0])
		}
		f.group = groupOf(f.Kind, f.Segments)
		mb.Folders = append(mb.Folders, f)
	}
	// Two folders with the same meaning: the one with the server's mark, else the first. The other one is like any other
	for _, kind := range []string{Sent, Drafts, Archive} {
		var same []*Folder
		for _, f := range mb.Folders {
			if f.Kind == kind {
				same = append(same, f)
			}
		}
		one := max(0, slices.IndexFunc(same, func(f *Folder) bool { return marked[f] }))
		for i, f := range same {
			if i != one {
				f.Kind = ""
			}
		}
	}
	return mb
}

// DraftsFolder finds the folder for drafts: the one the server marks, otherwise the one with a usual name. name is how to call
// it, without the server's prefix. Both are empty if there is none.
func DraftsFolder(list []*imap.ListData) (path, name string) { return folderOf(list, Drafts) }

// TrashFolder finds the trash in the same way.
func TrashFolder(list []*imap.ListData) (path, name string) {
	for _, l := range list { // several may look like one
		if slices.ContainsFunc(l.Attrs, func(a imap.MailboxAttr) bool { return strings.EqualFold(string(a), string(imap.MailboxAttrTrash)) }) {
			if path, name = folderOf([]*imap.ListData{l}, Trash); path != "" {
				return path, name
			}
		}
	}
	return folderOf(list, Trash)
}

func folderOf(list []*imap.ListData, kind string) (path, name string) {
	for _, f := range newMailbox(list).Folders {
		if f.Kind == kind {
			return f.Path, strings.Join(f.Segments, "/")
		}
	}
	return "", ""
}

func (mb *Mailbox) segments(path string) []string {
	if strings.EqualFold(path, "INBOX") {
		return []string{"INBOX"}
	}
	s := strings.Split(strings.TrimPrefix(path, mb.prefix), mb.delimiter)
	if len(s) > 1 && (strings.EqualFold(s[0], "[Gmail]") || strings.EqualFold(s[0], "[Google Mail]")) {
		s = s[1:]
	}
	return s
}

func kindByName(name string) string {
	return map[string]string{"gesendet": Sent, "entwuerfe": Drafts, "archiv": Archive, "papierkorb": Trash, "spam": Spam}[search.CanonSegment(name).Key]
}

// groupOf: a mail counts as already there only in a folder of the same group. A mail from one account to the other is in Sent
// here and in the inbox there; both are to be kept. All other folders are one group (""), so that a mail that was sorted
// after the last transfer is found again.
func groupOf(kind string, segments []string) string {
	switch kind {
	case Sent, Drafts, Trash, Spam:
		return kind
	}
	path := strings.Join(segments, "/")
	switch {
	case search.IsTrashFolder(path):
		return Trash
	case search.IsSpamFolder(path):
		return Spam
	}
	for _, s := range segments {
		if k := kindByName(s); k == Sent || k == Drafts {
			return k
		}
	}
	return ""
}

func aside(group string) bool { return group == Trash || group == Spam }

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// readFolder reads size and key of every mail in a folder, from the place on if that is still valid.
func readFolder(ctx context.Context, conn *imapx.Conn, f *Folder, since Place, progress func(done, total int)) error {
	var err error
	if f.UIDValidity, err = conn.Select(ctx, f.Path, true); err != nil {
		return err
	}
	f.next = 1
	if since.UIDValidity == f.UIDValidity {
		f.next = max(1, since.Next)
	}
	first := f.next
	uids, err := conn.UIDsFrom(ctx, first)
	if err != nil {
		return err
	}
	if len(uids) > 0 {
		f.next = uids[len(uids)-1] + 1
	}
	progress(0, len(uids))
	read := make(map[uint32]bool, len(uids))
	for i := 0; i < len(uids); i += readBatch {
		batch := uids[i:min(i+readBatch, len(uids))]
		// A range, however many gaps it has: some servers refuse long lists
		if err := readKeys(ctx, conn, batch[0], batch[len(batch)-1], func(m Mail, deleted bool) {
			if !read[m.UID] && !deleted {
				f.Mails = append(f.Mails, m)
			}
			read[m.UID] = true
		}); err != nil {
			return err
		}
		progress(i+len(batch), len(uids))
	}
	if len(read) >= len(uids) {
		return nil
	}
	// Deleted or moved by now, or did the server leave them out?
	still, err := conn.UIDsFrom(ctx, first)
	if err != nil {
		return err
	}
	for _, u := range still {
		if _, known := slices.BinarySearch(uids, u); known && !read[u] {
			return imapx.ErrIncomplete
		}
	}
	return nil
}

// readKeys reads the mails of the selected folder from one UID to another (0: to the last one).
func readKeys(ctx context.Context, conn *imapx.Conn, from, to uint32, fn func(m Mail, deleted bool)) error {
	set := imap.UIDSet{}
	set.AddRange(imap.UID(from), imap.UID(to))
	lines := &imap.FetchItemBodySection{Specifier: imap.PartSpecifierHeader, HeaderFields: keyLines, Peek: true}
	return conn.FetchEach(ctx, set, &imap.FetchOptions{UID: true, Flags: true, RFC822Size: true, BodySection: []*imap.FetchItemBodySection{lines}},
		func(m *imapclient.FetchMessageBuffer) {
			if m.UID == 0 || len(m.BodySection) == 0 { // a change of flags the server reports in between
				return
			}
			fn(Mail{UID: uint32(m.UID), Size: m.RFC822Size, Key: keyOf(m.BodySection[0].Bytes, m.RFC822Size)}, hasFlag(m.Flags, imap.FlagDeleted))
		})
}

func hasFlag(flags []imap.Flag, f imap.Flag) bool {
	return slices.ContainsFunc(flags, func(x imap.Flag) bool { return strings.EqualFold(string(x), string(f)) })
}

// reduceViews leaves in the views of all mails only those that are in no other folder.
func (mb *Mailbox) reduceViews() {
	elsewhere := map[Key]bool{}
	for _, f := range mb.Folders {
		if f.Kind != All {
			for _, m := range f.Mails {
				elsewhere[m.Key] = true
			}
		}
	}
	for _, f := range mb.Folders {
		if f.Kind == All {
			f.Mails = slices.DeleteFunc(f.Mails, func(m Mail) bool { return elsewhere[m.Key] })
		}
	}
}
