package backup

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"hash/crc32"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"mail-tools/internal/mailparse"
	"mail-tools/internal/search"
)

// The attachments of a mail as files beside its text, so that links in the .md open them, and the step that brings mails saved before into this form.
//
// Everything here comes from the .eml, which is only read.

// attachDir (in a mail folder) holds the attachments.
const attachDir = search.AttachDir

const attachNameMax = 80 // characters; together with the name of the mail folder that is long enough for Windows

// attachmentLink is one attachment as the .md names it.
type attachmentLink struct {
	text string
	file string // relative to the mail folder: the attachment, or the ZIP it is in
}

type attachment struct {
	name   string
	data   []byte
	inText bool // an image that stands in the text already; it gets no link
}

// attachmentsOf: those with a name, as the ZIP always had them, and those without that are no image in the text (a forwarded mail, for example).
func attachmentsOf(m *mailparse.Mail) (out []attachment) {
	taken := map[string]bool{}
	for _, a := range m.Attachments {
		if a == nil || len(a.Content) == 0 || a.Filename == "" && a.Related && a.CID != "" {
			continue
		}
		name := attachmentName(a.Filename)
		if a.Filename == "" {
			t, _, _ := strings.Cut(strings.ToLower(a.ContentType), ";")
			name += namelessTypes[strings.TrimSpace(t)]
		}
		name = numbered(name, func(n string) bool { return taken[strings.ToLower(n)] })
		taken[strings.ToLower(name)] = true
		out = append(out, attachment{name, a.Content, m.HasHTML && a.Related && a.CID != "" && strings.HasPrefix(strings.ToLower(a.ContentType), "image/")})
	}
	return out
}

var namelessTypes = map[string]string{"message/rfc822": ".eml", "application/pdf": ".pdf", "image/png": ".png", "image/jpeg": ".jpg", "image/gif": ".gif",
	"text/plain": ".txt", "text/calendar": ".ics", "application/pgp-signature": ".asc"}

// numbered: name, or with 2, 3 … before the ending as long as it is taken.
func numbered(name string, taken func(string) bool) string {
	ext := path.Ext(name)
	is := name
	for n := 2; taken(is); n++ {
		is = strings.TrimSuffix(name, ext) + " " + strconv.Itoa(n) + ext
	}
	return is
}

// attachmentName is the name of an attachment as a file, on every system and in a link in Obsidian. What is not allowed becomes "_".
func attachmentName(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case unicode.Is(unicode.Cf, r): // invisible, and some turn the direction: „exe.pdf“ that is none
			return -1
		case unicode.IsControl(r), strings.ContainsRune(`<>:"/\|?*#^[]`, r), r == unicode.ReplacementChar:
			return '_'
		case unicode.IsSpace(r):
			return ' '
		}
		return r
	}, norm.NFC.String(s))
	s = strings.TrimRight(strings.TrimSpace(s), ". ")
	if strings.HasPrefix(s, ".") { // hidden on a Mac and in Obsidian
		s = "_" + s[1:]
	}
	if s == "" {
		return "attachment"
	}
	base, _, _ := strings.Cut(strings.ToUpper(s), ".")
	switch base = strings.TrimSpace(base); {
	case base == "CON", base == "PRN", base == "AUX", base == "NUL", len(base) == 4 && (base[:3] == "COM" || base[:3] == "LPT"): // devices on Windows
		s = "_" + s
	}
	ext := []rune(path.Ext(s))
	if len(ext) > 12 {
		ext = nil
	}
	stem := []rune(s)
	stem = stem[:len(stem)-len(ext)]
	if len(stem)+len(ext) > attachNameMax {
		stem = stem[:attachNameMax-len(ext)]
	}
	return strings.TrimRight(string(stem), " ") + string(ext)
}

// staysPacked: a file that runs something when it is opened stays in the ZIP. Mail brings such files from strangers, and a click on a link should not start one.
func staysPacked(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".exe", ".com", ".scr", ".pif", ".cpl", ".msi", ".msp", ".msc", ".bat", ".cmd", ".ps1", ".psm1", ".vb", ".vbs", ".vbe", ".js", ".jse", ".mjs", ".ws", ".wsf", ".wsh", ".hta",
		".chm", ".hlp", ".reg", ".inf", ".lnk", ".url", ".website", ".scf", ".library-ms", ".search-ms", ".settingcontent-ms", ".application", ".appref-ms", ".appx", ".appxbundle", ".msix",
		".jar", ".jnlp", ".iso", ".img", ".vhd", ".vhdx", ".one", ".xll", ".docm", ".dotm", ".xlsm", ".xltm", ".xlam", ".pptm", ".potm", ".ppam", ".ppsm",
		".htm", ".html", ".shtml", ".xhtml", ".mht", ".mhtml", ".svg", ".command", ".tool", ".workflow", ".app", ".dmg", ".pkg", ".sh", ".desktop":
		return true
	}
	return false
}

// unpack writes the attachments into the mail folder. packed: those that are to be in the ZIP, because of their kind or because the system did not let the file be
// written or took it away at once, as virus scanners do. files: what lies there now. What is there already with this content stays, so a second time changes nothing.
func unpack(folder string, all []attachment, zipName string) (links []attachmentLink, files []FileState, packed []attachment) {
	for _, a := range all {
		link := attachmentLink{a.name + " (ZIP)", zipName}
		if f, ok := unpackOne(folder, a); ok {
			files = append(files, f)
			link = attachmentLink{path.Base(f.Name), f.Name}
		} else {
			packed = append(packed, a)
		}
		if !a.inText {
			links = append(links, link)
		}
	}
	return links, files, packed
}

func unpackOne(folder string, a attachment) (FileState, bool) {
	if staysPacked(a.name) {
		return FileState{}, false
	}
	dir, sum := filepath.Join(folder, attachDir), checksum(a.data)
	is := func(name string) (FileState, bool) {
		f, err := sumState(folder, attachDir+"/"+name)
		return f, err == nil && f.Size == int64(len(a.data)) && f.Sum == sum
	}
	name := numbered(a.name, func(n string) bool { // a file of somebody else keeps its place
		_, err := os.Lstat(filepath.Join(dir, n))
		_, same := is(n)
		return err == nil && !same
	})
	if f, ok := is(name); ok {
		return f, true
	}
	file := filepath.Join(dir, name)
	if os.MkdirAll(dir, 0o755) != nil || replaceFile(file, a.data) != nil {
		return FileState{}, false
	}
	return is(name)
}

// replaceFile writes a file that has its name only once it is complete and on the drive.
func replaceFile(file string, b []byte) error {
	tmp := file + ".mt-tmp"
	err := writeSynced(tmp, b)
	if err == nil {
		err = os.Rename(tmp, file)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}

// zipOf: the name of the ZIP a mail may have, whether it has one or not.
func zipOf(m MailState) string {
	eml := m.eml()
	return strings.TrimSuffix(eml, path.Ext(eml)) + ".zip"
}

// zipHolds: has the ZIP nothing but these files? Compared by size and checksum, since it gave them other names.
func zipHolds(file string, all []attachment) bool {
	type content struct {
		size uint64
		crc  uint32
	}
	have := map[content]bool{}
	for _, a := range all {
		have[content{uint64(len(a.data)), crc32.ChecksumIEEE(a.data)}] = true
	}
	r, err := zip.OpenReader(file)
	if err != nil {
		return false
	}
	defer r.Close()
	return !slices.ContainsFunc(r.File, func(f *zip.File) bool { return !have[content{f.UncompressedSize64, f.CRC32}] })
}

// --- Mails saved before

const (
	textWorkers  = 3
	textPortion  = 3 * time.Minute // of a run; what is left goes on in the next one, which starts at once, so that the second copy does not have to wait
	textFailures = 20              // so many texts that cannot be written: the drive is full or gone
	textSlack    = time.Minute
	textFree     = 200 << 20 // less free space than this, and an attachment that cannot be written is no matter of its kind
)

// reformTexts brings the texts of all mails in the backup folder into the present form, and those of moved mails to the folder where they lie now. Returns whether
// mails are left for the next run. Mails that are only in the second copy stay as they are; once back, they get it too.
func (u *Upkeep) reformTexts(ctx context.Context, dataDir string, names []string) (left bool) {
	until := time.Now().Add(u.textPortion)
	for _, n := range names {
		stamp := stampOf(dataDir, n)
		if ctx.Err() != nil || stamp == "" || u.texts[filepath.Join(dataDir, n)] == stamp {
			continue
		}
		done, more := u.reformAccount(ctx, dataDir, n, until)
		left = left || more
		if done {
			if u.texts == nil {
				u.texts = map[string]string{}
			}
			u.texts[filepath.Join(dataDir, n)] = stampOf(dataDir, n)
		}
	}
	return left && ctx.Err() == nil
}

// outdated: does the text of this mail have to be written anew? Not one the owner changed.
func (m MailState) outdated() bool {
	return !m.cold && !m.Own && m.text() != "" && m.eml() != "" && (m.Form < textForm || m.In != path.Dir(m.Path))
}

// reformAccount: done if nothing is left to do, more if only the time was up.
func (u *Upkeep) reformAccount(ctx context.Context, dataDir, account string, until time.Time) (done, more bool) {
	root, err := AccountRoot(dataDir, account)
	if err != nil {
		return true, false
	}
	var states *States
	if !u.touch(ctx, func() { states, err = LoadStates(StatesFileFor(dataDir, account)) }) || err != nil {
		return false, false
	}
	defer states.Close()
	list := slices.DeleteFunc(states.All(), func(m MailState) bool { return !m.outdated() })
	if len(list) == 0 {
		return true, false
	}
	u.progress(stepTexts, account, 0, len(list))
	inner, cancel := context.WithCancel(ctx)
	defer cancel()
	var mu sync.Mutex
	n, failed := 0, 0
	inParallel(inner, textWorkers, list, func(m MailState) {
		if inner.Err() != nil {
			return
		}
		var err error
		if !u.touch(ctx, func() { err = reform(ctx, root, account, states, m) }) {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if n++; n%20 == 0 {
			u.progress(stepTexts, account, n, len(list))
		}
		if err != nil {
			failed++
		}
		if time.Now().After(until) && n < len(list) {
			more = true
			cancel()
		}
		if failed >= textFailures {
			cancel()
		}
	})
	if failed > 0 { // a file open in another program: the next run tries again
		return false, more && failed < textFailures
	}
	return n == len(list), more
}

// reform brings one mail into the present form. An error only if something could not be written; the mail is then complete all the same, and the next time goes on.
// The order: the attachments, the text, the ZIP they were in, the record. Cut off in between, the next time finds what is there already.
func reform(ctx context.Context, root, account string, states *States, m MailState) error {
	folder, in := SafeJoin(root, m.Path), path.Dir(m.Path)
	name := m.text()
	was, _ := m.file(name)
	if folder == "" {
		return nil
	}
	b, is, err := readState(folder, name)
	if err != nil {
		return nil // that it is gone is for the check
	}
	same := is.Size == was.Size && is.Sum == was.Sum
	write := func(b []byte) error {
		if fi, err := os.Stat(filepath.Join(folder, name)); err != nil || fi.Size() != is.Size || fi.ModTime().UnixMilli() != is.Mod {
			return errors.New("changed just now")
		}
		if err := replaceFile(filepath.Join(folder, name), b); err != nil {
			return err
		}
		is, err = sumState(folder, name)
		return err
	}
	m.Since = m.since()

	if m.Form == textForm { // only moved
		if !same { // written the last time, but not recorded?
			before, ok := inFolder(b, m.In)
			same = ok && int64(len(before)) == was.Size && checksum(before) == was.Sum
		}
		now, ok := inFolder(b, in)
		if !same || !ok {
			return keepOwn(states, m, was, is, b)
		}
		if !bytes.Equal(now, b) {
			if err := write(now); err != nil {
				return err
			}
		}
		m.In = in
		return states.Saved(m.with(is))
	}

	eml := m.eml()
	src, mail, err := readState(folder, eml)
	if want, _ := m.file(eml); err != nil || mail.Size != want.Size || mail.Sum != want.Sum {
		return nil // damaged: for the check too
	}
	parsed, err := mailparse.Parse(src, mailparse.Options{})
	if err != nil {
		return nil
	}
	files := attachmentsOf(parsed)
	zipName := zipOf(m)
	now, already := inFolder(b, in)
	assets := filepath.Join(folder, "assets")
	if !already && (!same || is.Mod > mail.Mod+textSlack.Milliseconds() && string(b) != legacyHead(parsed, legacyMailbox(b))+mailBody(ctx, parsed, assets, nil)) {
		return keepOwn(states, m, was, is, b) // the program writes the text before the mail: a later one was changed before there were records, unless it says the same
	}
	links, unpacked, packed := unpack(folder, files, zipName)
	if free, err := freeBytes(folder); err == nil && free < textFree && slices.ContainsFunc(packed, func(a attachment) bool { return !staysPacked(a.name) }) {
		return errors.New("no space left") // else they would stay in the ZIP for good
	}
	head := textHead(parsed, account, in, links)
	switch {
	case already:
		if !bytes.HasPrefix(now, []byte(head)) {
			return keepOwn(states, m, was, is, b)
		}
	case bytes.Contains(b, []byte(legacyBody)): // the text stays as it is, also with the images that were loaded then
		_, body, _ := bytes.Cut(b, []byte(legacyBody))
		now = append([]byte(head), body...)
	default:
		now = []byte(head + mailBody(ctx, parsed, assets, nil))
	}
	if !bytes.Equal(now, b) {
		if err := write(now); err != nil {
			return err
		}
	}
	m = m.with(is)
	for _, f := range unpacked {
		m = m.with(f)
	}
	zipFile := filepath.Join(folder, zipName)
	old, recorded := m.file(zipName)
	switch z, err := sumState(folder, zipName); {
	case err != nil && len(packed) == 0:
		if recorded && errors.Is(err, os.ErrNotExist) { // gone the last time
			m = m.without(zipName)
		}
	case err != nil: // files without a name had no place in the ZIP
		if errors.Is(err, os.ErrNotExist) && !recorded && writeZip(zipFile, packed) == nil {
			if z, err = sumState(folder, zipName); err == nil {
				m = m.with(z)
			}
		}
	case len(packed) == 0 && recorded && z.Size == old.Size && z.Sum == old.Sum && zipHolds(zipFile, files):
		if err := os.Remove(zipFile); err != nil {
			return err
		}
		m = m.without(zipName)
	}
	m.Form, m.In = textForm, in
	return states.Saved(m)
}

// keepOwn notes that the text belongs to the owner now. One that is damaged is for the check.
func keepOwn(states *States, m MailState, was, is FileState, b []byte) error {
	if is.Sum == was.Sum || ownText(was, is, b) {
		return states.Saved(m.ownedText(is))
	}
	return nil
}

// legacyMailbox: what a .md in the form of before names as its folder.
func legacyMailbox(md []byte) string {
	_, rest, _ := bytes.Cut(md, []byte("- **Mailbox:** "))
	line, _, _ := bytes.Cut(rest, []byte("\n"))
	return string(line)
}
