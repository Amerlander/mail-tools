package backup

import (
	"archive/zip"
	"compress/flate"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"mail-tools/internal/lang"
	"mail-tools/internal/mailparse"
	"mail-tools/internal/sorter"
)

var (
	reUnfold = regexp.MustCompile(`\r?\n[ \t]+`)
	reCRLF   = regexp.MustCompile(`\r?\n`)
)

// Message ist eine abgerufene Mail: Quelltext, gelesen mit mailparse, und woher sie kommt.
type Message struct {
	Source  []byte
	Mail    *mailparse.Mail
	Mailbox Mailbox
	UID     uint32
	Layout  sorter.Layout // of the paths on this server, for FolderPath
	// DraftFolders, TrashFolders: the folders of the backup for those the server says are for drafts and the trash (draftFolders,
	// trashFolders)
	DraftFolders, TrashFolders []string
	Aside                      bool // the folder is one for spam or trash, or lies in one (trashAndSpam)
	// SavedAt is set by SaveIfNotExist: the mail folder that holds this mail, relative as in the index
	SavedAt string
}

// Mailbox ist ein IMAP-Ordner: Path ("6 Benachrichtigungen/Dev & Code") und Name (letzte Ebene).
type Mailbox struct {
	Path string
	Name string
}

// SaveStatus: was SaveIfNotExist getan hat.
type SaveStatus string

const (
	NotSaved  SaveStatus = ""          // nicht gesichert (Fehler)
	Saved     SaveStatus = "saved"     // neu geschrieben
	Exists    SaveStatus = "exists"    // schon im selben Mailordner
	Duplicate SaveStatus = "duplicate" // schon in einem anderen Mailordner gesichert
	SavedOld  SaveStatus = "true"      // ohne Index: geschrieben oder Ordner gleichen Namens vorhanden (alter Weg)
)

// sanitizeFilename wie _sanitizeFilename: "." -> "+", "@" -> "AT", Leerraum -> "_", sonst alles ausser
// [0-9a-zA-Z+_] -> "-" (je UTF-16-Einheit, Zeichen ausserhalb der BMP also "--"). Leer: "___".
func sanitizeFilename(s string) string {
	if s == "" {
		return "___"
	}
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '.':
			b.WriteByte('+')
		case r == '@':
			b.WriteString("AT")
		case isJSSpace(r):
			b.WriteByte('_')
		case r == '+' || r == '_' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z':
			b.WriteRune(r)
		case r >= 0x10000:
			b.WriteString("--")
		default:
			b.WriteByte('-')
		}
	}
	return b.String()
}

func isJSSpace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ', 0xA0, 0x1680, 0x2028, 0x2029, 0x202F, 0x205F, 0x3000, 0xFEFF:
		return true
	}
	return r >= 0x2000 && r <= 0x200A
}

func splitAtLastDot(s string) (string, string) {
	if i := strings.LastIndexByte(s, '.'); i >= 0 {
		return s[:i], s[i+1:]
	}
	return s, ""
}

// DateString wie dateString in ImapClient.js: Datum aus toISOString (UTC), Uhrzeit aus toTimeString (lokal);
// ohne Datum "NO VALID DATE".
func DateString(m *mailparse.Mail) string {
	if !m.HasDate {
		return "NO VALID DATE"
	}
	return m.Date.UTC().Format("2006-01-02") + " " + m.Date.In(time.Local).Format("15:04:05")
}

func firstFromAddress(m *mailparse.Mail) string {
	if m.From == nil {
		return ""
	}
	for _, l := range append([]*mailparse.AddressList{m.From}, m.From.Lists...) {
		if l != nil && len(l.Value) > 0 {
			return l.Value[0].Address
		}
	}
	return ""
}

// folderTitle: Name des Mail-Ordners ohne Kennzeichen, wie sanitizedTitle in fetch-and-backup-email.js.
func folderTitle(m *mailparse.Mail) string {
	subject := sanitizeFilename(m.Subject)
	subject = subject[:min(len(subject), 25)]
	from := "NO-FROM"
	if a := firstFromAddress(m); a != "" {
		from = sanitizeFilename(a)
	}
	spam := ""
	if titleSpam(m.Headers) {
		spam = " _SPAM_ "
	}
	return sanitizeFilename(DateString(m)) + spam + " " + from + " " + subject
}

// titleSpam: what makes the name of a mail folder say _SPAM_. It stays as it is, names of earlier runs go by it.
func titleSpam(h *mailparse.Headers) bool { return h.String("x-spam") != "" || spamLevelLen(h) > 2 }

// spamLevelLen wie headers.get('x-spam-level')?.length: Laenge des Texts, bei mehreren Werten deren Zahl.
func spamLevelLen(h *mailparse.Headers) int {
	v := h.Get("x-spam-level")
	if len(v) == 1 {
		return len([]rune(v[0].Str))
	}
	return len(v)
}

// SaveOptions: Index (nil: alter Weg, Pruefung nur ueber den Ordnernamen), Log und Bilder-Abruf fuer das Markdown (nil: none are loaded;
// Spam says for which mails outside spam and trash none are either, images.go).
// States takes down what the files of a new mail look like (filestate.go; nil: nobody does).
type SaveOptions struct {
	States *StateLog
	Index  *Index
	Log    Logf
	Images ImageFetcher
	Spam   SpamCheck

	saving func(key string) // hears of a mail before it is written (filing.go; nil: nobody does)
}

// SaveIfNotExist sichert eine Mail, falls noch nicht vorhanden (wie _saveIfNotExist). root ist der Kontoordner.
func SaveIfNotExist(ctx context.Context, msg *Message, root string, o SaveOptions) SaveStatus {
	title := folderTitle(msg.Mail)
	root, _ = filepath.Abs(root)
	mbPath := FolderPath(msg.Layout, msg.Mailbox.Path)
	mailboxDir := SafeJoin(root, mbPath)
	// Ein Ordnerpfad vom Server darf nie aus dem Kontoordner herausfuehren
	if mailboxDir == "" {
		o.Log.log(lang.T("Ungültiger Ordnername vom Server, Mail nicht gesichert: %s", msg.Mailbox.Path))
		return NotSaved
	}
	legacyFolder := filepath.Join(mailboxDir, title)

	if o.Index == nil {
		if exists(legacyFolder) {
			return SavedOld
		}
		if writeMailFolder(ctx, msg, legacyFolder, title, o) {
			return SavedOld
		}
		return NotSaved
	}

	// Mit Index: Duplikate ueber die Message-ID erkennen, unabhaengig vom Mailordner. If the backup only has a draft under
	// this Message-ID, or one in the trash, it has to be the same version as well (drafts.go).
	key := KeyForMail(msg.Source, msg.Mail.MessageID)
	drafts, trash := isDrafts(mbPath, msg.DraftFolders), isTrash(mbPath, msg.TrashFolders)
	v := versionOf(msg, key, drafts || trash)
	e, known := o.Index.Get(key)
	known = known && o.Index.IsPresent(e)
	at := path.Dir(e.Path)
	onlyTrash := known && isTrash(at, msg.TrashFolders)
	onlyVersion := onlyTrash || known && isDrafts(at, msg.DraftFolders)
	saved := known && (!onlyVersion || o.Index.holds(e.Path, v))
	if !saved && onlyTrash && !trash && o.Index.thrownAway(e.Path, msg) { // taken out of the trash again
		saved = o.Index.holds(e.Path, versionOf(msg, key, true))
	}
	if saved {
		// Nur ein Eintrag, dessen Ordner mit .eml noch existiert, gilt als gesichert (wichtig fuer das Loeschen)
		msg.SavedAt = e.Path
		if samePath(filepath.Dir(o.Index.Abs(e)), mailboxDir) {
			return Exists
		}
		return Duplicate
	}
	// From here on the backup does not have the mail, or only another version of it: a draft or one in the trash (drafts.go)

	fail := func(err error) SaveStatus {
		// Mail evtl. auf der Platte, aber ohne Index-Eintrag: nicht als gesichert melden (der naechste Lauf erkennt sie)
		o.Log.log(lang.T("Index-Eintrag nicht geschrieben (%s): %v", title, err))
		return NotSaved
	}
	same := func(folder string) bool {
		if onlyVersion || drafts {
			return o.Index.holds(o.Index.Rel(folder), v)
		}
		return FolderHoldsKey(folder, key)
	}
	// found: the mail is in this folder already, although the index does not name it. Of several versions of a draft on the
	// server each is found in its own folder; the index stays with the one it has, unless only that is in the trash.
	found := func(folder string) SaveStatus {
		if !known || !trash && (onlyTrash || !drafts) {
			if err := o.Index.Add(key, folder); err != nil {
				return fail(err)
			}
		}
		msg.SavedAt = o.Index.Rel(folder)
		return Exists
	}
	// Alter Ordner ohne Kennzeichen mit genau dieser Mail (z. B. Index-Eintrag fehlte): uebernehmen
	if same(legacyFolder) {
		return found(legacyFolder)
	}
	// Ordnername mit Kennzeichen; ist er belegt (andere Mail), mit Zaehler ausweichen
	base := title + " " + ShortTag(key)
	name := base
	for n := 2; o.Index.taken(o.Index.Rel(filepath.Join(mailboxDir, name))); n++ {
		if same(filepath.Join(mailboxDir, name)) {
			return found(filepath.Join(mailboxDir, name))
		}
		name = fmt.Sprintf("%s %d", base, n)
	}
	// This version may be saved under another name (a new date) or in another folder (a draft thrown away since)
	if onlyVersion {
		if p := o.Index.versionAt(v, msg); p != "" {
			if onlyTrash && !isTrash(path.Dir(p), msg.TrashFolders) { // a draft comes before what is in the trash
				if err := o.Index.Add(key, o.Index.Abs(Entry{Path: p})); err != nil {
					return fail(err)
				}
			}
			msg.SavedAt = p
			if samePath(filepath.Dir(o.Index.Abs(Entry{Path: p})), mailboxDir) {
				return Exists
			}
			return Duplicate
		}
	}
	folder := filepath.Join(mailboxDir, name)
	if o.saving != nil {
		o.saving(key)
	}
	if !writeMailFolder(ctx, msg, folder, name, o) {
		return NotSaved
	}
	if !known || !trash {
		if err := o.Index.Add(key, folder); err != nil {
			return fail(err)
		}
	}
	msg.SavedAt = o.Index.Rel(folder)
	if drafts || trash {
		o.Index.addVersion(key, msg.SavedAt)
	}
	if o.States != nil {
		if err := recordSaved(o.States, o.Index, key, folder, name+".eml", msg.Source); err != nil { // the next check does it
			o.Log.log(lang.T("Zustand der Dateien nicht vermerkt (%s): %v", title, err))
		}
	}
	return Saved
}

// writeMailFolder schreibt einen neuen Mail-Ordner (.md, .eml, ggf. .zip). Bei Fehler wird der angefangene Ordner
// entfernt.
func writeMailFolder(ctx context.Context, msg *Message, folder, fileBase string, o SaveOptions) bool {
	angelegt := false
	err := func() error {
		if err := os.MkdirAll(filepath.Dir(folder), 0o755); err != nil {
			return err
		}
		if err := os.Mkdir(folder, 0o755); err != nil {
			return err
		}
		angelegt = true
		md := MailMarkdown(ctx, msg, filepath.Join(folder, "assets"), o.imagesOf(msg))
		if err := os.WriteFile(filepath.Join(folder, fileBase+".md"), []byte(md), 0o644); err != nil {
			return err
		}
		if err := writeOnDrive(filepath.Join(folder, fileBase+".eml"), msg.Source); err != nil {
			return err
		}
		return writeZip(filepath.Join(folder, fileBase+".zip"), msg.Mail.Attachments)
	}()
	if err != nil {
		o.Log.log(lang.T("Mail nicht gespeichert (%s): %v", filepath.Base(folder), err))
		if angelegt {
			os.RemoveAll(folder)
		}
		return false
	}
	o.Log.log("Saved: " + folder)
	return true
}

// writeOnDrive writes a file that is on the drive afterwards, whatever happens to the power: the run goes on to the next number of the server and
// does not look at this mail again (sync.go).
func writeOnDrive(file string, b []byte) error {
	f, err := os.Create(file)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	return errors.Join(err, f.Sync(), f.Close())
}

// writeZip packt die Anhaenge mit Dateinamen in eine ZIP (Namen bereinigt wie in Node). Ohne solche Anhaenge
// entsteht keine Datei.
func writeZip(file string, atts []*mailparse.Attachment) error {
	var list []*mailparse.Attachment
	for _, a := range atts {
		if a != nil && a.Filename != "" && len(a.Content) > 0 {
			list = append(list, a)
		}
	}
	if len(list) == 0 {
		return nil
	}
	f, err := os.Create(file)
	if err != nil {
		return err
	}
	zw := zip.NewWriter(f)
	zw.RegisterCompressor(zip.Deflate, func(out io.Writer) (io.WriteCloser, error) {
		return flate.NewWriter(out, flate.BestCompression)
	})
	for _, a := range list {
		base, ext := splitAtLastDot(a.Filename)
		w, err := zw.CreateHeader(&zip.FileHeader{Name: sanitizeFilename(base) + "." + sanitizeFilename(ext), Method: zip.Deflate, Modified: time.Now()})
		if err == nil {
			_, err = w.Write(a.Content)
		}
		if err != nil {
			zw.Close()
			f.Close()
			return err
		}
	}
	if err := zw.Close(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
