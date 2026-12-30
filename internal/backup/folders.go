package backup

import (
	"cmp"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/emersion/go-imap/v2"

	"mail-tools/internal/jsonx"
	"mail-tools/internal/search"
	"mail-tools/internal/sorter"
)

// One path per folder: FolderPath turns the path of a folder on the server into the one in the backup, for everything that puts mails
// there (backup run, re-sorting, following a move). Earlier versions of Mail-Tools took it as the server writes it in one place and with
// "/" in another, so that „INBOX.Projekte.Alpha“ and „Projekte/Alpha“ were there side by side (together.go brings them together).
//
// <dataDir>/<account>_folders.json, written by the backup run:
//
//	{"delimiter": ".", "belowInbox": true, "former": {"INBOX.Projekte.Alpha": "Projekte/Alpha"}, "own": ["Verschickt"], "junk": ["Weg damit"]}
//
// delimiter and belowInbox are what was last seen of the server: the log of the moves names its folders and not how they are to be read.
// former: other paths the same folder may have had in the backup. The logs of earlier runs go on naming those, and undoing such a run
// must not make the folder twice again. A path is only here if the server or the log of the moves names the folder: any other dot is part of
// a name.

// FoldersFileFor: <dataDir>/<account>_folders.json
func FoldersFileFor(dataDir, name string) string {
	return filepath.Join(dataDir, name+"_folders.json")
}

// FolderPath: where the mails of a folder of the server lie in the backup, relative to the account folder. "" for a path that leads out of
// it; the mails are not saved then.
func FolderPath(l sorter.Layout, mailbox string) string {
	var levels []string
	for _, s := range l.Levels(mailbox) {
		switch s {
		case "":
		case ".", "..":
			return ""
		default:
			levels = append(levels, s)
		}
	}
	if len(levels) == 0 {
		return "Undefined"
	}
	return TargetMailbox(levels)
}

// MailboxOf is FolderPath the other way round: how the server would write a folder of the backup. "" if it cannot, because a level has the character in
// its name that separates the levels there.
func MailboxOf(l sorter.Layout, folder string) string {
	delimiter := cmp.Or(l.Delimiter, "/")
	mailbox := strings.ReplaceAll(folder, "/", delimiter)
	if l.BelowInbox && !strings.EqualFold(folder, "INBOX") {
		mailbox = "INBOX" + delimiter + mailbox
	}
	if !pfadGleich(FolderPath(l, mailbox), folder) {
		return ""
	}
	return mailbox
}

func folderPaths(l sorter.Layout, mailboxes []string) []string {
	out := make([]string, len(mailboxes))
	for i, m := range mailboxes {
		out[i] = FolderPath(l, m)
	}
	return out
}

func layoutOf(list []*imap.ListData) sorter.Layout {
	infos := make([]sorter.FolderInfo, len(list))
	for i, l := range list {
		infos[i].Path = l.Mailbox
		if l.Delim != 0 {
			infos[i].Delimiter = string(l.Delim)
		}
	}
	return sorter.LayoutOf(infos)
}

// asWritten: the path as backup runs took it before there was FolderPath.
func asWritten(mailbox string) string { return filepath.ToSlash(filepath.Clean(mailbox)) }

// folderNames: what is known of the folder names of an account.
type folderNames struct {
	sorter.Layout
	Former map[string]string `json:"former,omitempty"`
	// Folders of the backup whose mails the rules leave alone, by the marks of the server and only where their name does not say so already: Own for sent
	// mails and drafts, Junk for spam and trash (own, aside)
	Own  []string `json:"own,omitempty"`
	Junk []string `json:"junk,omitempty"`

	byKey map[string]string // Former by pfadSchluessel
}

// mark notes which folders the server marks as Own and Junk.
func (f *folderNames) mark(list []*imap.ListData) {
	add := func(into *[]string, mailbox string, named func(string) bool) {
		if folder := FolderPath(f.Layout, mailbox); folder != "" && !named(folder) && !slices.Contains(*into, folder) {
			*into = append(*into, folder)
		}
	}
	f.Own, f.Junk = nil, nil
	for _, m := range slices.Concat(foldersFor(list, imap.MailboxAttrSent, search.IsSentFolder), draftFolders(list)) {
		add(&f.Own, m, search.IsOwnFolder)
	}
	for m, aside := range trashAndSpam(list) {
		if aside {
			add(&f.Junk, m, search.IsJunkFolder)
		}
	}
	slices.Sort(f.Own)
	slices.Sort(f.Junk)
}

// own: a folder of the backup for sent mails or drafts.
func (f folderNames) own(folder string) bool {
	return search.IsOwnFolder(folder) || slices.ContainsFunc(f.Own, func(x string) bool { return pfadGleich(x, folder) })
}

// aside: one for spam or trash.
func (f folderNames) aside(folder string) bool {
	return search.IsJunkFolder(folder) || slices.ContainsFunc(f.Junk, func(x string) bool { return pfadGleich(x, folder) })
}

// readFolders: without the file, or if it cannot be understood, nothing is known: the levels are separated by "/". The next backup run
// writes it anew.
func readFolders(dataDir, account string) (f folderNames, err error) {
	b, err := os.ReadFile(FoldersFileFor(dataDir, account))
	if errors.Is(err, os.ErrNotExist) {
		return f, nil
	}
	if err != nil {
		return f, err
	}
	if json.Unmarshal(b, &f) != nil {
		return folderNames{}, nil
	}
	f.key()
	return f, nil
}

func (f *folderNames) key() {
	f.byKey = map[string]string{}
	for old, now := range f.Former {
		f.byKey[pfadSchluessel(old)] = now
	}
}

// now: what a folder of the backup is called today.
func (f folderNames) now(folder string) string {
	if to, ok := f.byKey[pfadSchluessel(folder)]; ok {
		return to
	}
	return folder
}

// holds: is this folder of the backup the one for the mailbox on the server, under whatever name?
func (f folderNames) holds(folder, mailbox string) bool {
	return pfadGleich(f.now(folder), FolderPath(f.Layout, mailbox)) || pfadGleich(folder, asWritten(mailbox))
}

// learn adds what the server says now, and the folders it or the log of the moves names.
func (f folderNames) learn(l sorter.Layout, mailboxes []string) folderNames {
	next := folderNames{Layout: l, Former: map[string]string{}}
	present := map[string]bool{}
	for _, m := range mailboxes {
		present[pfadSchluessel(FolderPath(l, m))] = true
	}
	for _, m := range mailboxes {
		to := FolderPath(l, m)
		if to == "" {
			continue
		}
		// As a backup run wrote it, as following a run did, and as the server was read until now
		for _, old := range []string{asWritten(m), FolderPath(sorter.Layout{}, m), FolderPath(f.Layout, m)} {
			if old != "" && !present[pfadSchluessel(old)] {
				next.Former[old] = to
			}
		}
	}
	for old, to := range f.Former {
		if again, ok := next.Former[to]; ok {
			to = again
		}
		if _, ok := next.Former[old]; !ok && !present[pfadSchluessel(old)] && !pfadGleich(old, to) {
			next.Former[old] = to
		}
	}
	next.key()
	return next
}

func (f folderNames) equal(g folderNames) bool {
	return f.Layout == g.Layout && maps.Equal(f.Former, g.Former) && slices.Equal(f.Own, g.Own) && slices.Equal(f.Junk, g.Junk)
}

// KeepLayout notes how the server writes its paths, for the first moves the backup follows before a backup run has seen the server. Once
// something is known only a backup run changes it, because it moves what lies under another path then.
func KeepLayout(dataDir, account string, l sorter.Layout) error {
	root, err := AccountRoot(dataDir, account)
	if err != nil || !istOrdner(root) || l.Delimiter == "" {
		return err
	}
	f, err := readFolders(dataDir, account)
	if err != nil || f.Delimiter != "" {
		return err
	}
	f.Layout = l
	return writeJSON(FoldersFileFor(dataDir, account), f)
}

// --- Earlier runs

// logged: a mail a run moved in the backup, with its paths as they are today.
type logged struct {
	line             *jsonx.Object
	key              string
	from, to, origin string
}

// isJoined: a line of the sortlog that only gave a mail the present path of its folder (together.go). It belongs to no run.
func isJoined(z *jsonx.Object) bool {
	v, _ := z.Get("joined")
	return v == true
}

// linesOf the runs that want says, in the order of the log. Since then their folders may have been brought together with others.
func (f folderNames) linesOf(lines []*jsonx.Object, root string, cold map[string]MailState, want func(*jsonx.Object) bool) []*logged {
	var out []*logged
	at := map[string]*logged{} // by the path the mail went to
	for _, z := range lines {
		from, to := z.Str("from"), z.Str("to")
		if isJoined(z) {
			if l := at[pfadSchluessel(from)]; l != nil && l.key == z.Str("key") {
				delete(at, pfadSchluessel(from))
				l.to = to
				at[pfadSchluessel(to)] = l
			}
			continue
		}
		if !want(z) {
			continue
		}
		l := &logged{line: z, key: z.Str("key"), from: from, to: to, origin: f.now(z.Str("origin"))}
		out = append(out, l)
		at[pfadSchluessel(to)] = l
	}
	today := func(mail string) string {
		if at := f.now(path.Dir(mail)); at != path.Dir(mail) {
			return at + "/" + path.Base(mail)
		}
		return mail
	}
	for _, l := range out {
		l.from = today(l.from)
		if _, ok := cold[pfadSchluessel(l.to)]; !ok && !istOrdner(filepath.Join(root, filepath.FromSlash(l.to))) {
			l.to = today(l.to) // undone and made again since, under the new name
		}
	}
	return out
}

// within: a folder of the backup whose name may be one that SafeJoin does not take, because an earlier version made it on another system.
// "" if it leads out of root.
func within(root, folder string) string {
	for _, s := range strings.Split(folder, "/") {
		if s == "" || s == "." || s == ".." {
			return ""
		}
	}
	return filepath.Join(root, filepath.FromSlash(folder))
}
