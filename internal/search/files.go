package search

import (
	"context"
	"errors"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"

	"mail-tools/internal/filetext"
	"mail-tools/internal/lang"
	"mail-tools/internal/mailparse"
)

// Attachments in the index (table files). The names of all of them can be searched, wherever the mail lies. The text of
// those that can be read (filetext.KindOf) is read only from the owner's own sent mails, from confirmed senders and from
// people the owner has written to, never in spam and trash. Each update decides anew: a mail moved out of spam is read
// then, one moved into it loses the text of its attachments, and the first mail to somebody makes what they sent earlier
// searchable.

// Values of files.state
const (
	fileOpen       = 0 // to be read
	fileRead       = 1
	filePartly     = 2 // searchable, but some of the text is missing (very long file)
	fileNoText     = 3 // a photo, say, or a scan where there is no text recognition
	fileUnreadable = 4 // damaged, protected by a password, or the reader hung or crashed on it
	fileTooBig     = 5
	fileSender     = 6 // passed over: sender neither confirmed nor known
	fileFolder     = 7 // passed over: spam or trash
	fileRecognized = 8 // searchable, by text recognition
)

// FileReader reads the text of one file after the other (filetext.Reader)
type FileReader interface {
	Read(ctx context.Context, kind filetext.Kind, data []byte) (filetext.Result, error)
	Close()
}

// fileReaders: so many processes read at the same time
const fileReaders = 2

// fileBadMax: after so many unreadable files in one mail the rest of it is not tried, so that a mail full of files that
// hang the reader does not hold up the index for hours
const fileBadMax = 3

type fileName struct {
	name string // "" if the sender gave none
	kind filetext.Kind
}

// embedded: an image that is shown in the text of the mail, no attachment for the reader
func embedded(m *mailparse.Mail, a *mailparse.Attachment) bool {
	return a.Related && a.CID != "" && hasHTML(m) && filetext.KindOf(a.Filename, a.ContentType) != filetext.PDF
}

// filesOf: the attachments of a mail, as the preview lists them, too
func filesOf(m *mailparse.Mail) []*mailparse.Attachment {
	var out []*mailparse.Attachment
	for _, a := range m.Attachments {
		if !embedded(m, a) {
			out = append(out, a)
		}
	}
	return out
}

// shownName: the name of an attachment for people
func shownName(name string) string {
	if name == "" {
		return lang.T("(ohne Namen)")
	}
	return name
}

// isSentFolder: a folder with the owner's own sent mails
func isSentFolder(p string) bool {
	for _, s := range segmente(p) {
		if CanonSegment(s).Key == "gesendet" {
			return true
		}
	}
	return false
}

// reRecipient: an address in docs.recipients ("Name <a@b>, c@d", see addressTexts)
var reRecipient = regexp.MustCompile(`(?:^|, )([^\s<>,"]+@[^\s<>,"]+)(?:, |$)|<([^\s<>,"]+@[^\s<>,"]+)>(?:, |$)`)

func recipientAddrs(recipients string) []string {
	var out []string
	for {
		m := reRecipient.FindStringSubmatchIndex(recipients)
		if m == nil {
			return out
		}
		k := 2
		if m[2] < 0 {
			k = 4
		}
		out = append(out, strings.ToLower(recipients[m[k]:m[k+1]]))
		recipients = recipients[m[k+1]:] // the comma may begin the next one
		recipients = strings.TrimPrefix(recipients, ">")
	}
}

// contacts: everybody the owner has written to, from the sent folders of these accounts (nil: of all)
func contacts(d *dbConn, accounts []string) (map[string]bool, error) {
	bg := context.Background()
	rows, err := d.QueryContext(bg, `SELECT fid, account, folder FROM folders`)
	if err != nil {
		return nil, err
	}
	var sent []int64
	for rows.Next() {
		var fid int64
		var account, folder string
		if err := rows.Scan(&fid, &account, &folder); err != nil {
			rows.Close()
			return nil, err
		}
		if isSentFolder(folder) && ordnerFlags(folder) == 0 && (accounts == nil || slices.Contains(accounts, account)) {
			sent = append(sent, fid)
		}
	}
	rows.Close()
	out := map[string]bool{}
	for _, fid := range sent {
		rows, err := d.QueryContext(bg, `SELECT d.recipients FROM dm m JOIN docs d ON d.id = m.id WHERE m.fid = ?`, fid)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var r string
			if err := rows.Scan(&r); err != nil {
				rows.Close()
				return nil, err
			}
			for _, a := range recipientAddrs(r) {
				out[a] = true
			}
		}
		rows.Close()
	}
	return out, nil
}

// fileWanted: fileOpen = read the attachments of this mail, else why not
func fileWanted(folder string, note int, sender string, known map[string]bool) int {
	switch {
	case ordnerFlags(folder) != 0:
		return fileFolder
	case isSentFolder(folder), note == noteConfirmed, note != noteFailed && known[sender]:
		return fileOpen
	}
	return fileSender
}

// fileDoc: a mail with attachments that can be read
type fileDoc struct {
	id           int64
	account, eml string
	files        []fileResult
}

// fileResult: number of the attachment in the mail, and what is known about its text
type fileResult struct {
	nr, state int
	text      string
}

// readFiles brings the texts in line with the selection: reads those that are missing, drops those that no longer
// belong in. What was read stays when cancelled; the next update goes on there.
func (x *indexRun) readFiles(db *dbConn) error {
	x.mu.Lock()
	x.stats.Phase = "anhaenge"
	x.mu.Unlock()
	x.melde(true)
	known, err := contacts(db, nil)
	if err != nil {
		return err
	}
	bg := context.Background()
	rows, err := db.QueryContext(bg, `SELECT f.doc, f.nr, f.state, d.account, d.folder, d.eml, d.sender_addr, d.note
    FROM files f JOIN docs d ON d.id = f.doc WHERE f.kind > 0 ORDER BY f.doc, f.nr`)
	if err != nil {
		return err
	}
	var read []*fileDoc
	drop := map[int]([]*fileDoc){} // new state -> mails
	var cur *fileDoc
	want := 0
	finish := func() {
		if cur == nil {
			return
		}
		change := false
		for _, f := range cur.files {
			if want == fileOpen {
				change = change || f.state == fileOpen || f.state == fileSender || f.state == fileFolder
			} else {
				change = change || f.state != want
			}
		}
		switch {
		case change && want == fileOpen:
			read = append(read, cur)
		case change:
			drop[want] = append(drop[want], cur)
		}
	}
	for rows.Next() {
		var id int64
		var nr, state, note int
		var account, folder, eml, sender string
		if err := rows.Scan(&id, &nr, &state, &account, &folder, &eml, &sender, &note); err != nil {
			rows.Close()
			return err
		}
		if cur == nil || cur.id != id {
			finish()
			cur = &fileDoc{id: id, account: account, eml: eml}
			want = fileWanted(folder, note, sender, known)
		}
		cur.files = append(cur.files, fileResult{nr: nr, state: state})
	}
	finish()
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}

	w, err := newWriter(bg, db)
	if err != nil {
		return err
	}
	defer w.close()
	for _, state := range []int{fileSender, fileFolder} {
		list := drop[state]
		for k := 0; k < len(list); k += x.BatchSize {
			if x.aborted() {
				return errAbbruch
			}
			if err := tx(db, func() error {
				for _, d := range list[k:min(k+x.BatchSize, len(list))] {
					res := make([]fileResult, len(d.files))
					for i, f := range d.files {
						res[i] = fileResult{nr: f.nr, state: state}
					}
					if err := w.setFiles(d, res); err != nil {
						return err
					}
				}
				return nil
			}); err != nil {
				return err
			}
		}
	}
	if x.NewFileReader == nil || len(read) == 0 {
		return nil // without a reader they stay open; the status shows it
	}

	x.mu.Lock()
	x.stats.FileMails = len(read)
	x.mu.Unlock()
	x.melde(true)
	type done struct {
		d   *fileDoc
		res []fileResult
	}
	jobs, results := make(chan *fileDoc), make(chan done)
	ctx, stop := context.WithCancel(x.ctx)
	defer stop()
	go func() {
		defer close(jobs)
		for _, d := range read {
			select {
			case jobs <- d:
			case <-ctx.Done():
				return
			}
		}
	}()
	var wg sync.WaitGroup
	for i := 0; i < min(fileReaders, len(read)); i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := x.NewFileReader()
			defer r.Close()
			for d := range jobs {
				res, err := x.readMail(ctx, r, d)
				if errors.Is(err, filetext.ErrNotStarted) { // nothing wrong with the files: they stay open
					x.fehler(filepath.Join(x.DataDir, d.account, filepath.FromSlash(d.eml)), err)
					stop()
					return
				}
				if err != nil && ctx.Err() == nil { // file gone or changed since: next update
					x.fehler(filepath.Join(x.DataDir, d.account, filepath.FromSlash(d.eml)), err)
				}
				if ctx.Err() != nil {
					return
				}
				results <- done{d, res}
			}
		}()
	}
	go func() { wg.Wait(); close(results) }()

	var batch []done
	flush := func() error {
		b := batch
		batch = nil
		return tx(db, func() error {
			for _, r := range b {
				if err := w.setFiles(r.d, r.res); err != nil {
					return err
				}
			}
			return nil
		})
	}
	var werr error
	for r := range results {
		if werr != nil {
			continue // only empties the channel
		}
		if r.res != nil {
			batch = append(batch, r)
		}
		x.mu.Lock()
		x.stats.FilesRead++
		x.mu.Unlock()
		x.melde(false)
		if len(batch) >= 50 {
			if werr = flush(); werr != nil {
				stop()
			}
		}
	}
	if werr == nil {
		werr = flush()
	}
	if werr != nil {
		return werr
	}
	if x.aborted() {
		return errAbbruch
	}
	return nil
}

// readMail reads the attachments of one mail
func (x *indexRun) readMail(ctx context.Context, r FileReader, d *fileDoc) ([]fileResult, error) {
	file, err := x.find(d.account, d.eml)
	if err != nil { // only in the second copy, which is out of reach: stays open for a later update
		return nil, nil
	}
	m, err := ParseMessageFile(file)
	if err != nil {
		return nil, err
	}
	list := filesOf(m)
	res := make([]fileResult, len(d.files))
	bad := 0
	for i, f := range d.files {
		res[i].nr = f.nr
		kind := filetext.None
		if f.nr < len(list) {
			kind = filetext.KindOf(list[f.nr].Filename, list[f.nr].ContentType)
		}
		if kind == filetext.None {
			return nil, lang.Error("Mail inzwischen geändert")
		}
		data := list[f.nr].Content
		switch {
		case len(data) > filetext.MaxSize:
			res[i].state = fileTooBig
			continue
		case bad >= fileBadMax:
			res[i].state = fileUnreadable
			continue
		}
		t, err := r.Read(ctx, kind, data)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if errors.Is(err, filetext.ErrNotStarted) {
			return nil, err
		}
		if err != nil {
			res[i].state = fileUnreadable
			bad++
			continue
		}
		res[i].text = jsTrim(jsSpaces.ReplaceAllString(t.Text, " "))
		switch {
		case t.Partly:
			res[i].state = filePartly
		case res[i].text == "":
			res[i].state = fileNoText
		case t.Recognized:
			res[i].state = fileRecognized
		default:
			res[i].state = fileRead
		}
	}
	return res, nil
}

func hasText(state int) bool {
	return state == fileRead || state == filePartly || state == fileRecognized
}

// setFiles writes states and texts of the attachments of a mail. Call inside a transaction.
func (w *writer) setFiles(d *fileDoc, res []fileResult) error {
	text := false
	var all []string
	for i, r := range res {
		if _, err := w.exec("updateFile", r.state, r.text, d.id, r.nr); err != nil {
			return err
		}
		text = text || r.text != "" || hasText(d.files[i].state)
		if r.text != "" {
			all = append(all, r.text)
		}
	}
	if !text {
		return nil // the words of the mail stay the same
	}
	bg := context.Background()
	r := &Record{}
	if err := w.stmts["selectTexts"].QueryRowContext(bg, d.id).Scan(&r.Subject, &r.SenderName, &r.SenderAddr, &r.Recipients, &r.Body); err != nil {
		return err
	}
	rows, err := w.stmts["selectNames"].QueryContext(bg, d.id)
	if err != nil {
		return err
	}
	for rows.Next() {
		var f fileName
		if err := rows.Scan(&f.name); err != nil {
			rows.Close()
			return err
		}
		r.files = append(r.files, f)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	if _, err := w.exec("deleteFts", d.id); err != nil {
		return err
	}
	return w.insertFts(d.id, ftsTexts(r, all...))
}

// FileStatus: of how many attachments the text can be searched, how many were passed over and why. Those of which only
// the name counts (a zip, say) are not in it.
type FileStatus struct {
	Total      int `json:"total"`
	Read       int `json:"read"`       // searchable, with Partly and Recognized
	Partly     int `json:"partly"`     // of these: only the beginning
	Recognized int `json:"recognized"` // of these: by text recognition
	NoText     int `json:"noText"`
	Unreadable int `json:"unreadable"`
	TooBig     int `json:"tooBig"`
	Sender     int `json:"sender"`
	Folder     int `json:"folder"`
	Open       int `json:"open"`
}

func fileStatus(d *dbConn) (*FileStatus, error) {
	rows, err := d.QueryContext(context.Background(), `SELECT state, count(*) FROM files WHERE kind > 0 GROUP BY state`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	s := &FileStatus{}
	for rows.Next() {
		var state, n int
		if err := rows.Scan(&state, &n); err != nil {
			return nil, err
		}
		s.Total += n
		if hasText(state) {
			s.Read += n
		}
		switch state {
		case fileOpen:
			s.Open = n
		case filePartly:
			s.Partly = n
		case fileRecognized:
			s.Recognized = n
		case fileNoText:
			s.NoText = n
		case fileUnreadable:
			s.Unreadable = n
		case fileTooBig:
			s.TooBig = n
		case fileSender:
			s.Sender = n
		case fileFolder:
			s.Folder = n
		}
	}
	return s, rows.Err()
}

// addFileNames enters the names of their attachments in the rows (DocRow.Files)
func addFileNames(d *dbConn, list []*DocRow) error {
	byID := make(map[int64]*DocRow, len(list))
	for _, r := range list {
		byID[r.ID] = r
	}
	rows, err := d.QueryContext(context.Background(), `SELECT doc, name FROM files WHERE name != ''`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			return err
		}
		if r := byID[id]; r != nil {
			r.Files += name + "\n"
		}
	}
	return rows.Err()
}

// fileText: an attachment of a hit
type fileText struct{ name, body string }

// filesOfHits: the attachments of these mails with their names, and with their text if one of the words is in it
func filesOfHits(d *dbConn, parsed Parsed, ids []int64) (map[int64][]fileText, error) {
	out := map[int64][]fileText{}
	var terms []string
	for _, t := range parsed.Terms {
		if !t.Neg {
			terms = append(terms, termExpr(t))
		}
	}
	if len(terms) == 0 || len(ids) == 0 {
		return out, nil
	}
	ph, args := placeholders(ids)
	// alt: "munchen" finds "München" there; whether that word is in the attachment, hitFrom sees in the text
	found, err := idsOf(d, `SELECT rowid FROM fts WHERE fts MATCH ? AND rowid IN (`+ph+`) AND rowid IN (SELECT doc FROM files WHERE body != '')`,
		append([]any{`{att alt} : (` + strings.Join(terms, " OR ") + `)`}, args...)...)
	if err != nil {
		return nil, err
	}
	read := func(column string, ids []int64) error {
		if len(ids) == 0 {
			return nil
		}
		ph, args := placeholders(ids)
		rows, err := d.QueryContext(context.Background(), `SELECT doc, name, `+column+` FROM files WHERE doc IN (`+ph+`) ORDER BY doc, nr`, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id int64
			var t fileText
			if err := rows.Scan(&id, &t.name, &t.body); err != nil {
				return err
			}
			out[id] = append(out[id], t)
		}
		return rows.Err()
	}
	rest := slices.DeleteFunc(slices.Clone(ids), func(id int64) bool { return slices.Contains(found, id) })
	return out, errors.Join(read(`body`, found), read(`''`, rest))
}
