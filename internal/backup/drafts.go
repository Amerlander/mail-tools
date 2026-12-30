package backup

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/emersion/go-imap/v2"

	"mail-tools/internal/mailparse"
	"mail-tools/internal/search"
)

// Drafts: some mail programs send a draft under the Message-ID it had, and change it under this ID as well. So the same key
// may stand for several versions of a mail, and "saved already" has to mean this version (docs/backup.md, "Drafts"):
//
//   - a mail outside the drafts folder is saved beside its draft and takes its place in the index;
//   - so does a draft whose content was changed;
//   - a version in the trash is saved as well, but the draft keeps its place, so that the sent mail is still recognised.
//
// If the index knows only what is in the trash (the folders are read in the server's order, and old versions of a draft may
// lie there), any other version is saved too. One outside the trash takes that place, another one in the trash does not.
//
// The index names one version, so before another is saved, the drafts and the trash of the backup are searched for it
// (versionAt): no run saves a version again.
//
// This holds only while the index knows nothing but a draft or the trash. Once it has the mail itself, everything else is a
// duplicate.
//
// The mail itself may lie in the trash too, once the backup followed it there (thrownAway). There, only what a reader sees counts for a mail
// outside the trash as well: the server may have written its source anew when the owner took it back out.

// draftFolders: where the account keeps its drafts, with everything below. By the server's mark, or without one by the usual
// names (as transfer.DraftsFolder).
func draftFolders(list []*imap.ListData) []string {
	return foldersFor(list, imap.MailboxAttrDrafts, search.IsDraftsFolder)
}

// trashFolders: the same for the trash.
func trashFolders(list []*imap.ListData) []string {
	return foldersFor(list, imap.MailboxAttrTrash, search.IsTrashFolder)
}

func foldersFor(list []*imap.ListData, mark imap.MailboxAttr, named func(string) bool) []string {
	var out []string
	for _, l := range list {
		if !slices.ContainsFunc(l.Attrs, func(a imap.MailboxAttr) bool { return strings.EqualFold(string(a), string(mark)) }) {
			continue
		}
		for _, x := range list {
			if x.Mailbox == l.Mailbox || l.Delim != 0 && strings.HasPrefix(x.Mailbox, l.Mailbox+string(l.Delim)) {
				out = append(out, x.Mailbox)
			}
		}
	}
	if len(out) > 0 {
		return out
	}
	for _, l := range list {
		name := l.Mailbox
		if l.Delim != 0 {
			name = strings.ReplaceAll(name, string(l.Delim), "/")
		}
		if named(name) {
			out = append(out, l.Mailbox)
		}
	}
	return out
}

// isDrafts: is this folder of the backup or the server one for drafts? marked: those the server names (draftFolders; nil:
// not asked). The usual names count too: a draft may come from a program with a folder of its own.
func isDrafts(folder string, marked []string) bool {
	return search.IsDraftsFolder(folder) || slices.ContainsFunc(marked, func(f string) bool { return pfadGleich(f, folder) })
}

// isTrash: the same for the trash.
func isTrash(folder string, marked []string) bool {
	return search.IsTrashFolder(folder) || slices.ContainsFunc(marked, func(f string) bool { return pfadGleich(f, folder) })
}

// standing says which of several versions of a mail the index names: the mail itself before a draft, a draft before what is
// in the trash. mail is its folder in the backup.
func standing(mail string) int {
	switch folder := path.Dir(mail); {
	case isTrash(folder, nil):
		return 0
	case isDrafts(folder, nil):
		return 1
	}
	return 2
}

// sameMail: do two records stand for the same mail, so that one of them is enough? The version of a draft is not the mail
// that was sent, although both have the same key.
func sameMail(a, b MailState) bool {
	if a.ID != b.ID {
		return false
	}
	if standing(a.Path) == 2 && standing(b.Path) == 2 {
		return true
	}
	x, okx := a.file(a.eml())
	y, oky := b.file(b.eml())
	return okx && oky && x.Size == y.Size && x.Sum == y.Sum
}

// version is a mail from the server, to be compared with what is saved.
type version struct {
	key    string
	source []byte
	shown  string // what somebody who reads it sees; empty: every byte counts
}

func versionOf(msg *Message, key string, onlyShown bool) version {
	v := version{key: key, source: msg.Source}
	if onlyShown { // some servers write the source anew at every fetch, programs save an unchanged draft with a new date
		v.shown = shownContent(msg.Mail)
	}
	return v
}

func shownContent(m *mailparse.Mail) string {
	h := sha256.New()
	put := func(s string) { fmt.Fprintf(h, "%d:%s", len(s), s) }
	put(m.Subject)
	for _, l := range []*mailparse.AddressList{m.From, m.To, m.Cc, m.Bcc} {
		if l == nil {
			put("")
			continue
		}
		put(l.Text)
	}
	put(m.Text)
	put(m.HTML)
	for _, a := range m.Attachments {
		if a != nil {
			put(a.Filename)
			put(string(a.Content))
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

// holds: does the mail folder at p (relative, as in an entry) have this version? Of a mail that is only in the second copy
// the checksum is known; what it shows is read there, if that is within reach.
func (x *Index) holds(p string, v version) bool {
	var b []byte
	var err error
	if m, ok := x.Cold(Entry{Path: p}); ok {
		f, ok := m.file(m.eml())
		is := func(b []byte) bool { return f.Size == int64(len(b)) && f.Sum == checksum(b) }
		// restoring turns bare line feeds into CRLF
		if ok && (is(v.source) || is(bytes.ReplaceAll(v.source, []byte("\r\n"), []byte("\n")))) {
			return true
		}
		if !ok || v.shown == "" || x.ReadCold == nil {
			return false
		}
		b, err = x.ReadCold(m.Path + "/" + f.Name)
	} else {
		file := firstEml(x.Abs(Entry{Path: p}))
		if file == "" {
			return false
		}
		b, err = os.ReadFile(file)
	}
	if err != nil {
		return false
	}
	if bytes.Equal(toCRLF(b), toCRLF(v.source)) {
		return true
	}
	if v.shown == "" {
		return false
	}
	m, err := mailparse.Parse(b, mailparse.Options{})
	return err == nil && KeyForMail(b, m.MessageID) == v.key && shownContent(m) == v.shown
}

// taken: a mail folder lies at p, here or in the second copy.
func (x *Index) taken(p string) bool {
	e := Entry{Path: p}
	_, cold := x.Cold(e)
	return cold || exists(x.Abs(e))
}

// versionAt: the mail folder among the drafts or in the trash of the backup that has this version ("": none).
func (x *Index) versionAt(v version, msg *Message) string {
	if x.versions == nil {
		x.readVersions(func(folder string) bool {
			return isDrafts(folder, msg.DraftFolders) || isTrash(folder, msg.TrashFolders)
		})
	}
	for _, p := range x.versions[ShortTag(v.key)] {
		if x.holds(p, v) {
			return p
		}
	}
	return ""
}

// thrownAway: this mail in the trash of the backup is the mail itself and no old version of a draft, because it was moved there and lay in an
// ordinary folder before. One that was only ever saved from the trash may be either.
func (x *Index) thrownAway(p string, msg *Message) bool {
	if !x.movesRead {
		x.movesRead = true
		x.moves, _ = ReadSortmap(filepath.Dir(x.File), filepath.Base(x.RootDir)) // without it every byte counts, and at worst the mail is saved once more
	}
	if x.moves == nil {
		return false
	}
	z, ok := x.moves.Current(p)
	ordinary := func(folder string) bool {
		return !isTrash(folder, msg.TrashFolders) && !isDrafts(folder, msg.DraftFolders)
	}
	return ok && (ordinary(z.Str("origin")) || ordinary(path.Dir(z.Str("prev"))))
}

// addVersion: a mail folder came to the drafts or the trash.
func (x *Index) addVersion(key, p string) {
	if x.versions != nil {
		tag := ShortTag(key)
		x.versions[tag] = append(x.versions[tag], p)
	}
}

// readVersions notes the mail folders in the folders of the backup that in names, once in a run. Only the names are read,
// and of old mail folders without a tag the head of the mail.
func (x *Index) readVersions(in func(folder string) bool) {
	x.versions = map[string][]string{}
	var walk func(folder string)
	walk = func(folder string) {
		entries, _ := os.ReadDir(x.Abs(Entry{Path: folder}))
		here := folder != "" && in(folder)
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			p := path.Join(folder, e.Name())
			tag, mail := tagOf(e.Name())
			if !mail {
				walk(p)
				continue
			}
			if !here {
				continue
			}
			if tag == "" {
				eml := firstEml(x.Abs(Entry{Path: p}))
				key, err := KeyForEmlFile(eml)
				if eml == "" || err != nil {
					continue
				}
				tag = ShortTag(key)
			}
			x.versions[tag] = append(x.versions[tag], p)
		}
	}
	walk("")
	x.mu.Lock()
	defer x.mu.Unlock()
	for _, m := range x.cold {
		if m.ID != "" && in(path.Dir(m.Path)) {
			x.versions[ShortTag(m.ID)] = append(x.versions[ShortTag(m.ID)], m.Path)
		}
	}
}

var reMailDate = regexp.MustCompile(`^(\d{4}-\d\d-\d\d_|NO_VALID_DATE$)`)

// tagOf reads the name of a folder in the backup: is it that of a mail (folderTitle: date, sender, subject, none with a
// space in it), and which tag does it have (ShortTag; "" for an old one without)?
func tagOf(name string) (tag string, mail bool) {
	f := strings.Fields(name)
	if len(f) > 1 && f[1] == "_SPAM_" {
		f = slices.Delete(f, 1, 2)
	}
	if len(f) < 3 || !reMailDate.MatchString(f[0]) {
		return "", false
	}
	if len(f) > 3 && len(f[3]) == 8 {
		return f[3], true
	}
	return "", true
}
