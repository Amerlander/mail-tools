package backup

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"mail-tools/internal/imapx"
	"mail-tools/internal/lang"
	"mail-tools/internal/search"
)

// Which mails of a restore plan, or of the whole account in the backup, are missing on the server? The check reads the key (as in the duplicate index) of every
// mail in every folder of the account and compares. It opens folders with EXAMINE and reads with BODY.PEEK, so nothing
// changes on the server. A folder that cannot be read ends it with an error: half a result would call mails missing that
// are there.

// RestoreCheck: what the check found about the planned mails.
type RestoreCheck struct {
	Missing int `json:"missing"` // in no folder of the account, trash and spam aside
	Trashed int `json:"trashed"` // of these: still in trash or spam
	Present int `json:"present"`
}

// CheckProgress: how far the check has got on the server.
type CheckProgress struct {
	Folders     int    `json:"folders"`
	FoldersDone int    `json:"foldersDone"`
	Folder      string `json:"folder"` // being read
	Total       int    `json:"total"`  // mails in it
	Done        int    `json:"done"`
}

// CheckOptions for PlanRestoreMissing and CheckAccount.
type CheckOptions struct {
	DataDir    string
	Plan       *RestorePlan // only for PlanRestoreMissing
	Connect    func(ctx context.Context) (*imapx.Conn, error)
	OnRead     func(done, total int) // mails read in the backup, before the server is asked
	OnProgress func(CheckProgress)
	Upkeep     *Upkeep // knows the mails that are only in the second copy (nil: there are none)

	cleared goneLines // mails the deletion period took off the server (CheckAccount)
}

const (
	checkBatch  = 1000 // mails per FETCH of the Message-ID line
	checkReader = 8    // backup files read at a time
)

// PlanRestoreMissing reduces a plan to the mails that are missing on the server. The plan is nil if none is.
func PlanRestoreMissing(ctx context.Context, o CheckOptions) (*RestorePlan, RestoreCheck, error) {
	c := RestoreCheck{}
	root, err := AccountRoot(o.DataDir, o.Plan.Account)
	if err != nil {
		return nil, c, err
	}
	places, err := o.look(ctx, root, o.Plan.Account, o.Plan.Files, time.Time{})
	if err != nil {
		return nil, c, err
	}
	var files []string
	for i, f := range o.Plan.Files {
		if c.count(places[i]) {
			files = append(files, f)
		}
	}
	if len(files) == 0 {
		return nil, c, nil
	}
	p, err := PlanRestoreMails(o.Upkeep, o.DataDir, o.Plan.Account, files, time.Now())
	if err != nil {
		return nil, c, err
	}
	p.Source, p.Target = o.Plan.Source, o.Plan.Target
	return p, c, nil
}

// place: where a mail of the backup is on the server
type place int

const (
	placePresent place = iota
	placeGone
	placeTrashed // only in trash or spam
	placeOlder   // not looked for: older than the date asked for, or taken off the server by the deletion period
)

// count adds a mail to the numbers. True if it is missing.
func (c *RestoreCheck) count(p place) bool {
	switch p {
	case placePresent:
		c.Present++
	case placeTrashed:
		c.Trashed++
		c.Missing++
	case placeGone:
		c.Missing++
	}
	return p == placeGone || p == placeTrashed
}

// look finds out where each of the files is on the server. Mails older than from (zero: none) are left out.
func (o *CheckOptions) look(ctx context.Context, root, account string, files []string, from time.Time) ([]place, error) {
	onRead := o.OnRead
	if onRead == nil {
		onRead = func(int, int) {}
	}
	mails, err := backupKeys(ctx, o.Upkeep, root, account, files, from, onRead)
	if err != nil {
		return nil, err
	}
	conn, err := o.Connect(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Logout()
	progress := o.OnProgress
	if progress == nil {
		progress = func(CheckProgress) {}
	}
	srv, err := readServerKeys(ctx, conn, progress)
	if err != nil {
		return nil, err
	}
	out := make([]place, len(files))
	for i, m := range mails {
		trashed := anyOf(srv.trash, m.keys)
		draft := isDrafts(mailFolder(files[i]), srv.draftFolders)
		switch {
		case m.older:
			out[i] = placeOlder
		case anyOf(srv.folders, m.keys) || (draft && anyOf(srv.drafts, m.keys)) || (anyOf(srv.views, m.keys) && !trashed):
			out[i] = placePresent
		case trashed:
			out[i] = placeTrashed
		case slices.ContainsFunc(m.keys, o.cleared.gone):
			out[i] = placeOlder
		default:
			out[i] = placeGone
		}
	}
	return out, nil
}

func anyOf(set map[string]bool, keys []string) bool {
	for _, k := range keys {
		if set[k] {
			return true
		}
	}
	return false
}

// --- The whole account

// FolderCheck: a folder of the backup in which mails are missing on the server.
type FolderCheck struct {
	Folder string `json:"folder"`
	Aside  bool   `json:"aside"` // trash or spam, by its name: not part of the sum
	RestoreCheck
	files []string // the missing mails
}

// AccountCheck: what is missing in the whole account.
type AccountCheck struct {
	Account string         `json:"account"`
	Since   string         `json:"since"`   // YYYY-MM-DD, "": all mails
	Folders []*FolderCheck `json:"folders"` // only those in which something is missing, the largest gap first
	Present int            `json:"present"` // mails still there, trash and spam folders of the backup aside
}

// CheckAccount looks for every mail of an account in the backup, but for those the deletion period took off the server (clear.go). With since (YYYY-MM-DD) only
// for those from that day on: an earlier version did not write down what it deleted there, only up to which day.
func CheckAccount(ctx context.Context, o CheckOptions, account, since string) (*AccountCheck, error) {
	var from time.Time
	if since != "" {
		var err error
		if from, err = time.Parse("2006-01-02", since); err != nil { // as in FetchAndBackup
			return nil, &StatusError{400, lang.T("Ungültiges Datum: ") + since}
		}
	}
	root, err := AccountRoot(o.DataDir, account)
	if err != nil {
		return nil, err
	}
	files, err := accountMails(ctx, o.Upkeep, root, account)
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, &StatusError{400, lang.T("Von diesem Postfach ist noch nichts gesichert.")}
	}
	if o.cleared, err = readGone(DeletedFileFor(o.DataDir, account)); err != nil {
		return nil, err
	}
	places, err := o.look(ctx, root, account, files, from)
	if err != nil {
		return nil, err
	}
	out := &AccountCheck{Account: account, Since: since, Folders: []*FolderCheck{}}
	byFolder := map[string]*FolderCheck{}
	for i, eml := range files {
		name := mailFolder(eml)
		f := byFolder[pfadSchluessel(name)]
		if f == nil {
			f = &FolderCheck{Folder: name, Aside: search.IsTrashFolder(name) || search.IsSpamFolder(name)}
			byFolder[pfadSchluessel(name)] = f
		}
		if f.count(places[i]) {
			f.files = append(f.files, eml)
		}
	}
	for _, f := range byFolder {
		if !f.Aside {
			out.Present += f.Present
		}
		if f.Missing > 0 {
			out.Folders = append(out.Folders, f)
		}
	}
	slices.SortFunc(out.Folders, func(a, b *FolderCheck) int {
		return cmp.Or(b.Missing-a.Missing, strings.Compare(lc(a.Folder), lc(b.Folder)))
	})
	return out, nil
}

// PlanFolder plans exactly the mails that CheckAccount found missing in a folder.
func (c *AccountCheck) PlanFolder(u *Upkeep, dataDir string, f *FolderCheck, now time.Time) (*RestorePlan, error) {
	p, err := PlanRestoreMails(u, dataDir, c.Account, f.files, now)
	if errors.Is(err, errMailMoved) {
		return nil, &StatusError{409, lang.T("Eine der Mails liegt nicht mehr dort, wo sie bei der Prüfung lag. Bitte das Postfach neu prüfen.")}
	}
	if err != nil {
		return nil, err
	}
	p.Source = f.Folder
	return p, nil
}

// mailFolder: the folder of the backup in which a mail lies ("." for the account folder itself)
func mailFolder(eml string) string { return path.Dir(path.Dir(eml)) }

// accountMails lists the .eml of every mail in the folders of an account, those that are only in the second copy too.
func accountMails(ctx context.Context, u *Upkeep, root, account string) ([]string, error) {
	var cold []string
	addCold := func(eml string, _, _ int64) { cold = append(cold, eml) }
	// Before and after looking here: meanwhile a mail may leave for the second copy or come back from it
	if err := u.ColdMails(account, addCold); err != nil {
		return nil, err
	}
	var dirs []string
	if err := eachMail(root, func(folder, name string) { dirs = append(dirs, folder+"/"+name) }); err != nil {
		return nil, err
	}
	here := make([]string, len(dirs))
	inParallel(ctx, checkReader, upTo(len(dirs)), func(i int) {
		if eml, _, _ := mailDateien(filepath.Join(root, dirs[i])); eml != "" {
			here[i] = dirs[i] + "/" + eml
		}
	})
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err := u.ColdMails(account, addCold); err != nil {
		return nil, err
	}
	var out []string
	seen := map[string]bool{}
	for _, eml := range append(here, cold...) {
		if k := pfadSchluessel(path.Dir(eml)); eml != "" && !seen[k] && mailFolder(eml) != "." {
			seen[k] = true
			out = append(out, eml)
		}
	}
	return out, nil
}

// --- The backup's side

// backupMail: what there is to compare of a mail
type backupMail struct {
	keys  []string // it may have on the server
	older bool     // than the date asked for
}

// backupKeys reads the keys of each file, and whether it is older than from (zero: none is). No keys for a file that cannot
// be read: it counts as missing, and restoring says that it is no longer in the backup. But if the second copy is out of
// reach, its mails are not missing: that is an error.
func backupKeys(ctx context.Context, u *Upkeep, root, account string, files []string, from time.Time, onRead func(done, total int)) ([]backupMail, error) {
	inner, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	out := make([]backupMail, len(files))
	var done atomic.Int64
	inParallel(inner, checkReader, upTo(len(files)), func(i int) {
		if n := int(done.Add(1)); n%100 == 0 {
			onRead(n, len(files))
		}
		abs, err := mailFile(u, root, account, files[i])
		if err == nil && abs != "" {
			out[i] = readBackupMail(abs, from)
			if out[i].keys == nil && abs != SafeJoin(root, files[i]) { // unreadable there, or did the drive go away just now?
				_, err = readMark(u.copySettings().Dir)
			}
		}
		if err != nil {
			stop(err)
		}
	})
	return out, context.Cause(inner)
}

// upTo: 0 to n-1
func upTo(n int) []int {
	out := make([]int, n)
	for i := range out {
		out[i] = i
	}
	return out
}

func readBackupMail(file string, from time.Time) backupMail {
	head, size, err := readHead(file, HeadBytes)
	if err != nil {
		return backupMail{}
	}
	return backupMail{keysOfFile(file, head, size), !from.IsZero() && olderThan(head, from)}
}

// olderThan: an earlier version whose deletion period had this limit took the mail off the server. One without a valid date it left there.
func olderThan(head []byte, limit time.Time) bool {
	m := parseHead(head)
	return m != nil && m.HasDate && !m.DateInvalid && m.Date.Before(limit)
}

func keysOfFile(file string, head []byte, size int64) []string {
	if k := KeyFromHead(head, size); !isFallback(k) {
		return []string{k}
	}
	src, err := os.ReadFile(file)
	if err != nil {
		return nil
	}
	id := ""
	if m := parseHead(src); m != nil {
		id = m.MessageID
	}
	// Restoring turns bare line feeds into CRLF. Without Message-ID that gives another key.
	return []string{KeyForMail(src, id), KeyForMail(toCRLF(src), id)}
}

// isFallback: the key of a mail without Message-ID
func isFallback(key string) bool { return strings.HasPrefix(key, "nomsgid:") }

// --- The server's side

// serverKeys: the keys of all mails of an account, by the kind of folder they lie in.
type serverKeys struct {
	folders map[string]bool
	// Views over other folders (\All, \Flagged, \Important). On some servers they show trash and spam too, so a mail
	// that is otherwise only there does not count as present.
	views map[string]bool
	trash map[string]bool // trash and spam
	// Under a draft's Message-ID the backup may have the mail that was sent (drafts.go). The draft alone does not make it
	// present.
	drafts       map[string]bool
	draftFolders []string // of the backup
}

func readServerKeys(ctx context.Context, conn *imapx.Conn, progress func(CheckProgress)) (*serverKeys, error) {
	list, err := conn.Mailboxes(ctx)
	if err != nil {
		return nil, checkError(ctx, "", err)
	}
	trash := trashAndSpam(list)
	draftsThere := draftFolders(list)
	k := &serverKeys{map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}, folderPaths(layoutOf(list), draftsThere)}
	err = readAllKeys(ctx, conn, list, progress, func(mb mailboxInfo) func(string, imap.UID) {
		set := k.folders
		if trash[mb.path] {
			set = k.trash
		} else if slices.Contains(draftsThere, mb.path) {
			set = k.drafts
		} else if mb.rang > 0 {
			set = k.views
		}
		return func(key string, _ imap.UID) { set[key] = true }
	})
	if err != nil {
		return nil, err
	}
	return k, nil
}

// readAllKeys reads the key of every mail in every folder of the list. saw says what to do with those of a folder.
func readAllKeys(ctx context.Context, conn *imapx.Conn, list []*imap.ListData, progress func(CheckProgress), saw func(mailboxInfo) func(key string, uid imap.UID)) error {
	var boxes []mailboxInfo
	for _, mb := range mailboxOrder(list) {
		if !mb.skip {
			boxes = append(boxes, mb)
		}
	}
	for i, mb := range boxes {
		err := readFolderKeys(ctx, conn, mb.path, saw(mb), func(done, total int) {
			progress(CheckProgress{Folders: len(boxes), FoldersDone: i, Folder: mb.path, Total: total, Done: done})
		})
		if err != nil {
			return checkError(ctx, mb.path, err)
		}
	}
	return nil
}

func checkError(ctx context.Context, folder string, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	where := lang.T("beim Lesen der Ordnerliste")
	if folder != "" {
		where = lang.T("beim Ordner „%s“", folder)
	}
	var no *imap.Error
	switch {
	case errors.Is(err, imapx.ErrIncomplete):
		return lang.Errorf("Der Server hat %s nicht alle Mails genannt. Deshalb gibt es kein Ergebnis", where)
	case errors.As(err, &no):
		return lang.Errorf("Der Server meldet %s einen Fehler (%s). Deshalb gibt es kein Ergebnis", where, no.Text)
	}
	return lang.Errorf("Die Verbindung zum Server brach %s ab (%w)", where, err)
}

// trashAndSpam: the folders whose mails do not count as present, by the server's mark or by name, with everything below.
func trashAndSpam(list []*imap.ListData) map[string]bool {
	marked := func(l *imap.ListData) bool {
		return slices.ContainsFunc(l.Attrs, func(a imap.MailboxAttr) bool {
			return strings.EqualFold(string(a), string(imap.MailboxAttrTrash)) || strings.EqualFold(string(a), string(imap.MailboxAttrJunk))
		})
	}
	var roots []string
	for _, l := range list {
		if l.Delim != 0 && marked(l) {
			roots = append(roots, l.Mailbox+string(l.Delim))
		}
	}
	out := map[string]bool{}
	for _, l := range list {
		name := l.Mailbox
		if l.Delim != 0 {
			name = strings.ReplaceAll(name, string(l.Delim), "/")
		}
		out[l.Mailbox] = marked(l) || search.IsTrashFolder(name) || search.IsSpamFolder(name) ||
			slices.ContainsFunc(roots, func(r string) bool { return strings.HasPrefix(l.Mailbox, r) })
	}
	return out
}

// Head: what the header lines of a mail say.
type Head struct {
	UID uint32
	Key string // as in the index; "": the server did not deliver the lines
	// Only if asked for (headFields)
	Arrived time.Time // when it came to this account; a move keeps that
	Date    time.Time // its Date line, zero without a valid one
	Flagged bool      // it has a star
}

type headFields struct{ Arrived, Date, Flags bool }

// readHeads tells saw the header lines of these mails of the selected folder.
func readHeads(ctx context.Context, conn *imapx.Conn, set imap.UIDSet, f headFields, saw func(Head)) error {
	fields := []string{"Message-ID"}
	if f.Date {
		fields = append(fields, "Date")
	}
	lines := &imap.FetchItemBodySection{Specifier: imap.PartSpecifierHeader, HeaderFields: fields, Peek: true}
	without := map[uint32]Head{} // mails without Message-ID
	err := conn.FetchEach(ctx, set, &imap.FetchOptions{UID: true, InternalDate: f.Arrived, Flags: f.Flags, BodySection: []*imap.FetchItemBodySection{lines}}, func(m *imapclient.FetchMessageBuffer) {
		if len(m.BodySection) == 0 {
			return
		}
		h := Head{UID: uint32(m.UID), Key: KeyFromHead(m.BodySection[0].Bytes, 0), Arrived: m.InternalDate, Flagged: isFlagged(m.Flags)}
		if f.Date {
			if p := parseHead(m.BodySection[0].Bytes); p != nil && p.HasDate && !p.DateInvalid {
				h.Date = p.Date
			}
		}
		if isFallback(h.Key) {
			without[h.UID] = h
		} else {
			saw(h)
		}
	})
	if err != nil {
		return err
	}
	start := &imap.FetchItemBodySection{Partial: &imap.SectionPartial{Offset: 0, Size: HeadBytes}, Peek: true}
	for part := range slices.Chunk(slices.Sorted(maps.Keys(without)), fetchBatch) {
		err := conn.FetchEach(ctx, uidSet(part), &imap.FetchOptions{UID: true, RFC822Size: true, BodySection: []*imap.FetchItemBodySection{start}}, func(m *imapclient.FetchMessageBuffer) {
			h, ok := without[uint32(m.UID)]
			if !ok || len(m.BodySection) == 0 || (len(m.BodySection[0].Bytes) == 0 && m.RFC822Size > 0) {
				return
			}
			head := m.BodySection[0].Bytes
			h.Key = KeyFromHead(head, m.RFC822Size)
			if p := parseHead(head); p != nil {
				if id := NormalizeMessageID(p.MessageID); id != "" { // as in KeyForMail
					h.Key = id
				}
			}
			saw(h)
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// readFolderKeys tells saw the key of every mail in a folder.
func readFolderKeys(ctx context.Context, conn *imapx.Conn, folder string, saw func(key string, uid imap.UID), progress func(done, total int)) error {
	if _, err := conn.Select(ctx, folder, true); err != nil {
		return err
	}
	uids, err := conn.AllUIDs(ctx)
	if err != nil {
		return err
	}
	progress(0, len(uids))
	read := map[uint32]bool{}
	for i := 0; i < len(uids); i += checkBatch {
		batch := uids[i:min(i+checkBatch, len(uids))]
		// A range, however many gaps it has: some servers refuse long lists
		all := imap.UIDSet{}
		all.AddRange(imap.UID(batch[0]), imap.UID(batch[len(batch)-1]))
		if err := readHeads(ctx, conn, all, headFields{}, func(h Head) {
			saw(h.Key, imap.UID(h.UID))
			read[h.UID] = true
		}); err != nil {
			return err
		}
		progress(i+len(batch), len(uids))
	}
	if len(read) >= len(uids) {
		return nil
	}
	// Deleted or moved by now, or did the server leave them out?
	still, err := conn.AllUIDs(ctx)
	if err != nil {
		return err
	}
	known := map[uint32]bool{}
	for _, u := range uids {
		known[u] = true
	}
	for _, u := range still {
		if known[u] && !read[u] {
			return imapx.ErrIncomplete
		}
	}
	return nil
}
