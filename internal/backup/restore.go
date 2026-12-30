package backup

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	netmail "net/mail"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"mail-tools/internal/imapx"
	"mail-tools/internal/jsonx"
	"mail-tools/internal/lang"
	"mail-tools/internal/mailparse"
	"mail-tools/internal/rules"
	"mail-tools/internal/sorter"
)

// Restore: put mails from the backup back on the mail server. It only ever creates one new folder and appends mails to
// that folder; it never writes to a folder it did not create in the same run, and never moves, changes or deletes a mail.
// A second run gets a folder of its own, a cancelled one leaves what has arrived until then.
//
// <account>_restored.jsonl in the data folder (only appended to) records what was put on the server:
//
//	{"meta":"start","runId","at","folder","source","total"}   after the folder was created, before the first mail
//	{"key","runId","folder"}                                  before each mail is sent (key as in the duplicate index)
//	{"meta":"end","runId","at","status","restored","failed","missing"}
//
// The deletion period of a backup run spares these mails (Restored.Has): it judges by the date of the mail and would
// otherwise take the restored old mails off the server again.

// RestoredFileFor: <dataDir>/<account>_restored.jsonl
func RestoredFileFor(dataDir, name string) string {
	return filepath.Join(dataDir, name+"_restored.jsonl")
}

// Restored is what was ever restored to the server of an account.
type Restored struct {
	keys, folders map[string]bool
}

// ReadRestored reads the record. An unreadable file is an error, never an empty record: the caller is about to delete.
func ReadRestored(dataDir, name string) (*Restored, error) {
	lines, err := readJsonl(RestoredFileFor(dataDir, name))
	if err != nil {
		return nil, err
	}
	r := &Restored{keys: map[string]bool{}, folders: map[string]bool{}}
	for _, l := range lines {
		if f := l.Str("folder"); f != "" {
			r.folders[f] = true
		}
		if k := l.Str("key"); k != "" {
			r.keys[k] = true
		}
	}
	return r, nil
}

// Has: was this mail restored? Recognised by its key wherever it lies by now, or by the folder made for it (should the
// server have changed a mail without Message-ID, its key is another one).
func (r *Restored) Has(m *Message) bool {
	return r.folders[m.Mailbox.Path] || r.keys[KeyForMail(m.Source, m.Mail.MessageID)]
}

// --- What there is to restore

// RestoreFolder is a folder of the backup with the mails directly in it (without its subfolders).
type RestoreFolder struct {
	Folder string `json:"folder"`
	N      int    `json:"n"`
}

// reMailDir: a mail folder, by its name (folderTitle). Saves looking into each of tens of thousands of folders.
var reMailDir = regexp.MustCompile(`^(\d{4}-\d{2}-\d{2}_\d|NO_VALID_DATE)`)

// mailFile: where an .eml of the backup lies, in the backup folder or, if it is only there, in the second copy (cold.go).
func mailFile(u *Upkeep, root, account, eml string) (string, error) {
	abs := SafeJoin(root, eml)
	if abs == "" || exists(abs) {
		return abs, nil
	}
	if file, cold, err := u.ColdFile(account, eml); cold || err != nil {
		return file, err
	}
	return abs, nil
}

// RestoreFolders lists the folders of an account in the backup that hold mails, sorted by name. Mails that are only in
// the second copy count.
func RestoreFolders(dataDir, account string) ([]RestoreFolder, error) {
	root, err := AccountRoot(dataDir, account)
	if err != nil {
		return nil, err
	}
	cold, err := loadCold(dataDir, account)
	if err != nil {
		return nil, err
	}
	away, name := map[string]int{}, map[string]string{} // by pfadSchluessel(folder)
	for _, m := range cold {
		f := path.Dir(m.Path)
		away[pfadSchluessel(f)]++
		name[pfadSchluessel(f)] = f
	}
	out := []RestoreFolder{}
	if err := eachMail(root, func(folder, _ string) {
		if n := len(out); n > 0 && out[n-1].Folder == folder {
			out[n-1].N++
		} else {
			out = append(out, RestoreFolder{folder, 1})
		}
	}); err != nil {
		return nil, err
	}
	for i, f := range out {
		out[i].N += away[pfadSchluessel(f.Folder)]
		delete(away, pfadSchluessel(f.Folder))
	}
	for k, n := range away {
		if name[k] != "." {
			out = append(out, RestoreFolder{name[k], n})
		}
	}
	slices.SortFunc(out, func(a, b RestoreFolder) int { return strings.Compare(lc(a.Folder), lc(b.Folder)) })
	return out, nil
}

// eachMail names every mail folder of an account folder, with the folder of the backup it lies in; the mails of a folder one
// after another. Not those directly in the account folder: they belong to no folder.
func eachMail(root string, fn func(folder, name string)) error {
	var walk func(dir string) (isMail bool, err error)
	walk = func(dir string) (bool, error) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return false, err
		}
		var mails, sub []string
		for _, e := range entries {
			switch {
			case !e.IsDir():
				if strings.HasSuffix(lc(e.Name()), ".eml") {
					return true, nil
				}
			case reMailDir.MatchString(e.Name()):
				mails = append(mails, e.Name())
			default:
				sub = append(sub, e.Name())
			}
		}
		for _, s := range sub {
			mail, err := walk(filepath.Join(dir, s))
			if err != nil {
				return false, err
			}
			if mail {
				mails = append(mails, s)
			}
		}
		if dir != root {
			folder := relVon(root, dir)
			for _, m := range mails {
				fn(folder, m)
			}
		}
		return false, nil
	}
	if _, err := walk(root); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// RestoreExample shows the owner which mails are meant.
type RestoreExample struct {
	From    string `json:"from"`
	Subject string `json:"subject"`
	Date    string `json:"date,omitempty"`
}

const restoreExamples = 5

// RestorePlan is what the owner confirms: these mails, into this new folder of this account.
type RestorePlan struct {
	Account  string
	Source   string   // folder in the backup; "" for selected mails
	Target   string   // name of the new folder
	Files    []string // .eml relative to the account folder, oldest mail first
	Bytes    int64
	Examples []RestoreExample
	Former   []RestoreFolder // where those that vanished from the server lay before (gone.go), most mails first
}

// RestoreTarget names the new folder. Neither "." nor "/" may occur, they separate the levels on many servers.
func RestoreTarget(now time.Time) string {
	return lang.T("Wiederhergestellt %s", now.Local().Format("2006-01-02 15-04"))
}

// PlanRestoreFolder plans all mails directly in a folder of the backup. u knows the mails that are only in the second
// copy (nil: there are none).
func PlanRestoreFolder(u *Upkeep, dataDir, account, folder string, now time.Time) (*RestorePlan, error) {
	root, err := AccountRoot(dataDir, account)
	if err != nil {
		return nil, err
	}
	var files []string
	dir := SafeJoin(root, folder)
	if dir != "" {
		if err := u.ColdMails(account, func(eml string, _, _ int64) {
			if pfadGleich(path.Dir(path.Dir(eml)), folder) {
				files = append(files, eml)
			}
		}); err != nil {
			return nil, err
		}
	}
	if dir == "" || !istOrdner(dir) && len(files) == 0 {
		return nil, &StatusError{400, lang.T("Diesen Ordner gibt es im Backup nicht (mehr).")}
	}
	entries, err := os.ReadDir(dir)
	if err != nil && !(errors.Is(err, os.ErrNotExist) && len(files) > 0) {
		return nil, err
	}
	for _, e := range entries {
		if e.IsDir() {
			if eml, _, _ := mailDateien(filepath.Join(dir, e.Name())); eml != "" {
				files = append(files, relVon(root, filepath.Join(dir, e.Name(), eml)))
			}
		}
	}
	p, err := PlanRestoreMails(u, dataDir, account, files, now)
	if err != nil {
		return nil, err
	}
	p.Source = folder
	return p, nil
}

// PlanRestoreMails plans the given .eml files (relative to the account folder, with "/").
func PlanRestoreMails(u *Upkeep, dataDir, account string, files []string, now time.Time) (*RestorePlan, error) {
	root, err := AccountRoot(dataDir, account)
	if err != nil {
		return nil, err
	}
	p, err := planFiles(u, root, account, files, now)
	if err != nil {
		return nil, err
	}
	p.Account, p.Target = account, RestoreTarget(now)
	sm, err := ReadSortmap(dataDir, account)
	if err != nil {
		return nil, err
	}
	n := map[string]int{}
	for _, f := range p.Files {
		if was := sm.Former(path.Dir(f)); was != "" {
			n[was]++
		}
	}
	for folder, count := range n {
		p.Former = append(p.Former, RestoreFolder{Folder: folder, N: count})
	}
	slices.SortFunc(p.Former, func(a, b RestoreFolder) int { return cmp.Or(b.N-a.N, strings.Compare(a.Folder, b.Folder)) })
	return p, nil
}

var errMailMoved = &StatusError{409, "Eine der Mails liegt nicht mehr dort, wo sie gesichert war. Bitte neu auswählen."}

// planFiles: a plan without account and target.
func planFiles(u *Upkeep, root, account string, files []string, now time.Time) (*RestorePlan, error) {
	p := &RestorePlan{Examples: []RestoreExample{}}
	for _, f := range files {
		abs, err := mailFile(u, root, account, f)
		if err != nil {
			return nil, err
		}
		if abs == "" || !strings.HasSuffix(lc(f), ".eml") {
			return nil, &StatusError{400, lang.T("Ungültiger Pfad im Backup.")}
		}
		fi, err := os.Stat(abs)
		if err != nil || !fi.Mode().IsRegular() {
			return nil, errMailMoved
		}
		p.Bytes += fi.Size()
		p.Files = append(p.Files, f)
	}
	if len(p.Files) == 0 {
		return nil, &StatusError{400, lang.T("Hier gibt es keine Mails zum Wiederherstellen.")}
	}
	// the name of a mail folder starts with the date
	slices.SortStableFunc(p.Files, func(a, b string) int {
		return strings.Compare(path.Base(path.Dir(a)), path.Base(path.Dir(b)))
	})
	for _, f := range p.Files[:min(len(p.Files), restoreExamples)] {
		file, err := mailFile(u, root, account, f)
		if err != nil {
			return nil, err
		}
		head, _, err := mailparse.ReadMailHead(file)
		if err != nil {
			continue
		}
		x := RestoreExample{}
		if m, _, err := mailparse.HeadMessage(head); err == nil {
			x.From, x.Subject = m.From, m.Subject
		}
		if d := mailDate(parseHead(head), now); !d.IsZero() {
			x.Date = iso(d)
		}
		p.Examples = append(p.Examples, x)
	}
	return p, nil
}

// parseHead reads the header lines of a mail (nil if they cannot be read).
func parseHead(src []byte) *mailparse.Mail {
	if e := mailparse.HeadEnd(src); e >= 0 {
		src = src[:e]
	}
	m, err := mailparse.Parse(append(bytes.Clone(src), "\r\n\r\n"...), mailparse.Options{})
	if err != nil {
		return nil
	}
	return m
}

// mailDate: the date the mail had, which the server gets as the date of its arrival: the Date line, or if that is
// missing or makes no sense, when the last server received it. Zero if neither says.
func mailDate(m *mailparse.Mail, now time.Time) time.Time {
	if m == nil {
		return time.Time{}
	}
	sane := func(t time.Time) bool { return t.Year() >= 1970 && t.Before(now.AddDate(0, 0, 2)) }
	if m.HasDate && !m.DateInvalid && sane(m.Date) {
		return m.Date
	}
	if r := m.Headers.Get("received"); len(r) > 0 {
		if i := strings.LastIndexByte(r[0].Str, ';'); i >= 0 {
			if t, err := netmail.ParseDate(strings.TrimSpace(r[0].Str[i+1:])); err == nil && sane(t) {
				return t
			}
		}
	}
	return time.Time{}
}

// toCRLF: line ends as IMAP wants them (some servers refuse a bare LF).
func toCRLF(b []byte) []byte {
	bare := false
	for i, c := range b {
		if c == '\n' && (i == 0 || b[i-1] != '\r') {
			bare = true
			break
		}
	}
	if !bare {
		return b
	}
	out := make([]byte, 0, len(b)+len(b)/40+16)
	for i, c := range b {
		if c == '\n' && (i == 0 || b[i-1] != '\r') {
			out = append(out, '\r')
		}
		out = append(out, c)
	}
	return out
}

// --- Restoring

// RestoreResult: how far it got; also the progress while it runs.
type RestoreResult struct {
	Folder   string   `json:"folder"` // the new folder as the server calls it, "" until it exists
	Name     string   `json:"name"`   // the same without the server's prefix
	Total    int      `json:"total"`
	Done     int      `json:"done"`     // mails dealt with
	Restored int      `json:"restored"` // accepted by the server
	Failed   int      `json:"failed"`   // refused by the server
	Missing  int      `json:"missing"`  // not in the backup any more
	OnServer int      `json:"onServer"` // counted in the new folder at the end, -1 if that was not possible
	Refused  []string `json:"refused"`  // the first refused mails and why
}

// RestoreOptions for Restore. Connect is called again if the connection does not survive a refused mail.
type RestoreOptions struct {
	DataDir    string
	Plan       *RestorePlan
	RunID      string
	Connect    func(ctx context.Context) (*imapx.Conn, error)
	OnProgress func(RestoreResult)
	Upkeep     *Upkeep // knows the mails that are only in the second copy (nil: there are none)
}

const (
	maxRefused      = 5 // refused mails one after another before giving up
	maxRefusedShown = 10
	nameTries       = 20
)

// restoreGrace: how long a cancelled run may finish the mail it is sending before the connection is cut.
var restoreGrace = 10 * time.Second

// Restore puts the planned mails into a new folder. The result is valid with an error too. A cancelled ctx ends it after
// the mail being sent, with the error of ctx.
func Restore(ctx context.Context, o RestoreOptions) (res *RestoreResult, err error) {
	p := o.Plan
	res = &RestoreResult{Total: len(p.Files), OnServer: -1, Refused: []string{}}
	progress := func() {
		if o.OnProgress != nil {
			r := *res
			r.Refused = slices.Clone(res.Refused)
			o.OnProgress(r)
		}
	}
	root, err := AccountRoot(o.DataDir, p.Account)
	if err != nil {
		return res, err
	}
	// Opened first: without the record a later deletion period would take the mails off the server again
	record, err := oeffneAnhaenger(RestoredFileFor(o.DataDir, p.Account))
	if err != nil {
		return res, lang.Errorf("Protokoll der Wiederherstellung nicht beschreibbar: %w", err)
	}
	defer record.close()
	write := func(l *jsonx.Object) error {
		err := record.write(l)
		if err == nil {
			err = record.f.Sync()
		}
		if err != nil {
			return lang.Errorf("Protokoll der Wiederherstellung nicht beschreibbar: %w", err)
		}
		return nil
	}

	conn, err := o.Connect(ctx)
	if err != nil {
		return res, err
	}
	defer func() { conn.Logout() }()
	grace, done := imapx.WithGrace(ctx, restoreGrace)
	defer done()

	if res.Folder, res.Name, err = newFolder(ctx, grace, conn, p.Target); err != nil {
		return res, err
	}
	progress()
	if err := write(jsonx.NewObject().Set("meta", "start").Set("runId", o.RunID).Set("at", isoNow()).
		Set("folder", res.Folder).Set("source", p.Source).Set("total", res.Total)); err != nil {
		return res, err
	}
	defer func() {
		status := "ok"
		if ctx.Err() != nil {
			status = "abgebrochen"
		} else if err != nil {
			status = "fehler"
		}
		write(jsonx.NewObject().Set("meta", "end").Set("runId", o.RunID).Set("at", isoNow()).Set("status", status).
			Set("restored", res.Restored).Set("failed", res.Failed).Set("missing", res.Missing))
	}()

	inARow := 0
	for _, f := range p.Files {
		if ctx.Err() != nil {
			break
		}
		var src []byte
		abs, err := mailFile(o.Upkeep, root, p.Account, f)
		if err != nil { // the second copy went away: that is no missing mail
			return res, err
		}
		if abs != "" {
			src, _ = os.ReadFile(abs)
		}
		if len(bytes.TrimSpace(src)) == 0 {
			res.Missing++
			res.Done++
			progress()
			continue
		}
		src = toCRLF(src)
		m := parseHead(src)
		id := ""
		if m != nil {
			id = m.MessageID
		}
		if err := write(jsonx.NewObject().Set("key", KeyForMail(src, id)).Set("runId", o.RunID).Set("folder", res.Folder)); err != nil {
			return res, err
		}
		err = appendMail(grace, conn, res.Folder, src, mailDate(m, time.Now()))
		var no *imap.Error
		switch {
		case err == nil:
			res.Restored++
			inARow = 0
		case errors.As(err, &no) && conn.Err() == nil:
			res.Failed++
			inARow++
			if len(res.Refused) < maxRefusedShown {
				subject := lang.T("(ohne Betreff)")
				if m != nil && m.Subject != "" {
					subject = m.Subject
				}
				res.Refused = append(res.Refused, subject+": "+no.Text)
			}
			if no.Code == imap.ResponseCodeOverQuota || inARow >= maxRefused {
				res.Done++
				progress()
				return res, lang.Errorf("Der Server nimmt keine weiteren Mails an: %s", no.Text)
			}
			// go-imap closes the connection when the server refuses a mail before it was sent
			if noop(grace, conn) != nil {
				conn.Close()
				c, err := o.Connect(ctx)
				if err != nil {
					return res, err
				}
				conn = c
			}
		case ctx.Err() != nil: // cut while sending: this mail may have arrived or not
		default:
			return res, err
		}
		if ctx.Err() == nil || err == nil {
			res.Done++
		}
		progress()
	}
	if conn.Err() == nil {
		if n, err := messages(grace, conn, res.Folder); err == nil {
			res.OnServer = n
		}
	}
	return res, ctx.Err()
}

func noop(ctx context.Context, c *imapx.Conn) error {
	return c.Do(ctx, true, func(cl *imapclient.Client) error { return cl.Noop().Wait() })
}

// messages: how many mails the server counts in a folder.
func messages(ctx context.Context, c *imapx.Conn, folder string) (int, error) {
	n := 0
	err := c.Do(ctx, true, func(cl *imapclient.Client) error {
		d, err := cl.Status(folder, &imap.StatusOptions{NumMessages: true}).Wait()
		if err == nil && d.NumMessages == nil {
			err = lang.Error("STATUS ohne MESSAGES")
		}
		if err == nil {
			n = int(*d.NumMessages)
		}
		return err
	})
	return n, err
}

// newFolder creates a folder that did not exist before and makes sure it is empty. A name in use gets " 2", " 3" …
func newFolder(ctx, grace context.Context, conn *imapx.Conn, target string) (folder, name string, err error) {
	if err := conn.May(imapx.Add); err != nil {
		return "", "", err
	}
	list, err := (&sorter.IMAP{Conn: conn}).ListFolders(ctx)
	if err != nil {
		return "", "", err
	}
	_, prefix := sorter.Namespace(list)
	taken := map[string]bool{}
	for _, f := range list {
		taken[rules.JSLower(f.Path)] = true
	}
	for n := 1; n <= nameTries; n++ {
		if err := ctx.Err(); err != nil {
			return "", "", err
		}
		name = target
		if n > 1 {
			name = fmt.Sprintf("%s %d", target, n)
		}
		folder = prefix + name
		if taken[rules.JSLower(folder)] {
			continue
		}
		// Unlike the sorter's CreateFolder: that the folder exists already is no success here
		err := conn.Do(grace, true, func(cl *imapclient.Client) error { return cl.Create(folder, nil).Wait() })
		var no *imap.Error
		if errors.As(err, &no) && no.Code == imap.ResponseCodeAlreadyExists {
			continue
		}
		if err != nil {
			if no != nil {
				err = lang.Errorf("Der Server legt den Ordner „%s“ nicht an: %s", name, no.Text)
			}
			return "", "", err
		}
		// Subscribed, so that mail programs show it; that is optional
		conn.Do(grace, true, func(cl *imapclient.Client) error { return cl.Subscribe(folder).Wait() })
		count, err := messages(grace, conn, folder)
		if err != nil {
			return folder, name, err // the folder exists by now, the result has to say so
		}
		if count != 0 {
			return folder, name, lang.Errorf("Der Ordner „%s“ ist nicht leer, deshalb wird nichts hineingelegt", name)
		}
		return folder, name, nil
	}
	return "", "", lang.Errorf("Auf dem Server gibt es schon zu viele Ordner namens „%s“", target)
}

// appendMail sends one mail, marked as read: whether it was is not in the backup, and hundreds of unread old mails would
// only be in the way.
func appendMail(ctx context.Context, conn *imapx.Conn, folder string, src []byte, date time.Time) error {
	if err := conn.May(imapx.Add); err != nil {
		return err
	}
	return conn.Do(ctx, true, func(cl *imapclient.Client) error {
		cmd := cl.Append(folder, int64(len(src)), &imap.AppendOptions{Flags: []imap.Flag{imap.FlagSeen}, Time: date})
		_, werr := cmd.Write(src)
		cerr := cmd.Close()
		_, err := cmd.Wait() // the server's answer says more than a failed write
		return firstError(err, werr, cerr)
	})
}

func firstError(errs ...error) error {
	for _, e := range errs {
		if e != nil {
			return e
		}
	}
	return nil
}
