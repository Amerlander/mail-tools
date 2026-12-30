package backup

// Restoring against the IMAP server in memory: lost mails are back in a new folder with their date, nothing else on the
// server changes, second and cancelled runs do no harm, and the deletion period spares what was restored.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"mail-tools/internal/accounts"
	"mail-tools/internal/home"
	"mail-tools/internal/imapx"
	"mail-tools/internal/imapx/imaptest"
	"mail-tools/internal/sorter"
)

const restoreAccount = "konto"

// restoreNow: when the restoring is planned, it names the new folder. Not for a backup from the test server: mails arrive
// there at the real time, and a run with a fixed clock of the past would not find them.
var restoreNow = time.Date(2026, 12, 26, 14, 30, 0, 0, time.Local)

type onServer struct {
	subject, date string
	seen          bool
}

type restoreEnv struct {
	*testing.T
	srv    *imaptest.Server
	proxy  *imaptest.Proxy
	dir    string
	state  string // of the sorter ("": none)
	sorted bool   // the mailbox is sorted (accounts.SortServer)
	stay   bool   // vanished mails stay where they are (accounts.Backup.Stay)
	method accounts.Method
	filing FilingRules
	months int              // the deletion period (accounts.Backup.ServerMonths)
	now    func() time.Time // nil: the real time
	upkeep *Upkeep
}

// newRestoreEnv: a mailbox with a folder of old mails, backed up; then the old mails are lost on the server.
func newRestoreEnv(t *testing.T, o imaptest.Options) *restoreEnv {
	e := &restoreEnv{T: t, srv: imaptest.Start(t, o), dir: t.TempDir()}
	e.srv.Dated = true
	e.srv.Create(t, "Rechnungen")
	e.srv.Create(t, "Rechnungen/Alt")
	e.srv.Add(t, "INBOX", rawMail("neu@x", "Anna <anna@a.de>", "Neue Mail", "Fri, 25 Dec 2026 10:00:00 +0100"))
	e.srv.Add(t, "Rechnungen", rawMail("r2@x", "Bernd <b@b.de>", "Rechnung 2", "Wed, 1 Jan 2020 10:00:00 +0100"))
	e.srv.Add(t, "Rechnungen", rawMail("r1@x", "Bernd <b@b.de>", "Rechnung 1", "Tue, 2 Jan 2018 10:00:00 +0100"))
	// without Message-ID, a bare line feed in the text
	e.srv.Add(t, "Rechnungen", "From: c@c.de\r\nSubject: Rechnung 3\r\nDate: Thu, 4 Mar 2021 08:00:00 +0100\r\n\r\nohne Kennung\nzweite Zeile\r\n")
	e.srv.Add(t, "Rechnungen/Alt", rawMail("alt@x", "b@b.de", "Ganz alt", "Fri, 2 Jan 2015 10:00:00 +0100"))
	e.backup("")
	eq(t, len(emlUnter(t, filepath.Join(e.dir, restoreAccount))), 5)
	c := e.client()
	defer c.Logout()
	if _, err := c.DeleteByUID(context.Background(), "Rechnungen", []uint32{1, 2, 3}); err != nil {
		t.Fatal(err)
	}
	eq(t, e.srv.Count(t, "Rechnungen"), 0)
	return e
}

func (e *restoreEnv) client() *IMAPClient {
	return &IMAPClient{Conn: must(e.connect(context.Background()))}
}

func (e *restoreEnv) connect(ctx context.Context) (*imapx.Conn, error) {
	return e.dial(ctx, imapx.Add|imapx.Move|imapx.Delete)
}

func (e *restoreEnv) dial(ctx context.Context, access imapx.Access) (*imapx.Conn, error) {
	cred := e.srv.Credentials()
	if e.proxy != nil {
		cred = e.proxy.Credentials(e.srv)
	}
	return imapx.Dial(ctx, cred, imapx.Options{Plain: true, Access: access})
}

func (e *restoreEnv) account() accounts.Account {
	k := accounts.Account{Name: restoreAccount, Method: accounts.BackupOnly, Imap: accounts.Imap{Host: e.srv.Host, Port: e.srv.Port, User: e.srv.User},
		Backup: accounts.Backup{Enabled: true, Match: accounts.MatchWeek, Stay: e.stay, ServerMonths: e.months}}
	if e.sorted {
		k.Method, k.Sorter.Enabled = accounts.SortServer, true
	}
	if e.method != "" {
		k.Method = e.method
	}
	return k
}

// backup: the fast sync; with deleteOlder a look at everything, and then what is older goes from the server
func (e *restoreEnv) backup(deleteOlder string) Run {
	e.Helper()
	var r Run
	if deleteOlder == "" {
		r = e.run(context.Background(), AccountOptions{})
	} else {
		r = e.clears(context.Background(), deleteOlder)
	}
	if r.Status != "ok" || r.Clear != nil && r.Clear.Error != "" {
		e.Fatalf("backup: %s %s %+v", r.Status, strOr(r.Error), r.Clear)
	}
	return r
}

// clears runs what the full match does with a deletion period whose limit is this day. An account without a log of the moves (state) is not matched: then
// it is only a look at everything.
func (e *restoreEnv) clears(ctx context.Context, before string) Run {
	e.Helper()
	day, ok := atMidnight(before)
	if !ok {
		e.Fatal(before)
	}
	months, now := e.months, e.now
	defer func() { e.months, e.now = months, now }()
	e.months, e.now = 12, func() time.Time { return day.AddDate(1, 0, 0).Add(10 * time.Hour) }
	if e.state != "" {
		return e.run(ctx, AccountOptions{Mode: "voll"})
	}
	s, k, o := e.service(), e.account(), AccountOptions{Mode: "voll", Password: imaptest.Password}
	r := s.fetchAccount(ctx, k, o)
	if r.Status == "ok" {
		r.Clear = s.clear(ctx, e.dir, k, o)
	}
	return r
}

// again looks at every mail of the server, as the first sync does
func (e *restoreEnv) again() Run {
	e.Helper()
	r := e.service().fetchAccount(context.Background(), e.account(), AccountOptions{Mode: "voll", Password: imaptest.Password})
	if r.Status != "ok" {
		e.Fatalf("backup: %s %s", r.Status, strOr(r.Error))
	}
	return r
}

func (e *restoreEnv) service() *Service {
	return New(Config{
		DataDir:  func() (home.DataDir, error) { return home.DataDir{Path: e.dir}, nil },
		Accounts: func() ([]accounts.Account, error) { return []accounts.Account{e.account()}, nil },
		StateDir: e.state,
		IMAP:     imapx.Options{Plain: true},
		Now:      e.now,
		Upkeep:   e.upkeep,
		Images:   func(context.Context, string) ([]byte, error) { return nil, fmt.Errorf("aus") },
		Dial: func(ctx context.Context, _ accounts.Imap, _ string, access imapx.Access) (*imapx.Conn, error) {
			return e.dial(ctx, access)
		},
	})
}

func (e *restoreEnv) run(ctx context.Context, o AccountOptions) Run {
	o.Password, o.Filing = imaptest.Password, e.filing
	return e.service().BackupAccount(ctx, e.account(), o)
}

func (e *restoreEnv) plan(folder string) *RestorePlan {
	e.Helper()
	p, err := PlanRestoreFolder(nil, e.dir, restoreAccount, folder, restoreNow)
	if err != nil {
		e.Fatal(err)
	}
	return p
}

func (e *restoreEnv) restore(ctx context.Context, p *RestorePlan, onProgress func(RestoreResult)) (*RestoreResult, error) {
	return Restore(ctx, RestoreOptions{DataDir: e.dir, Plan: p, RunID: "lauf", Connect: e.connect, OnProgress: onProgress})
}

// server: every folder with its mails (subject, date of arrival, read)
func (e *restoreEnv) server() map[string][]onServer {
	e.Helper()
	c := &sorter.IMAP{Conn: must(imapx.Dial(context.Background(), e.srv.Credentials(), imapx.Options{Plain: true}))}
	defer c.Logout()
	out := map[string][]onServer{}
	for _, f := range must(c.ListFolders(context.Background())) {
		out[f.Path] = []onServer{}
		if e.srv.Count(e, f.Path) == 0 {
			continue
		}
		must(c.Select(context.Background(), f.Path, true))
		err := c.Do(context.Background(), true, func(cl *imapclient.Client) error {
			set := imap.SeqSet{}
			set.AddRange(1, 0)
			l, err := cl.Fetch(set, &imap.FetchOptions{Envelope: true, InternalDate: true, Flags: true}).Collect()
			for _, m := range l {
				out[f.Path] = append(out[f.Path], onServer{m.Envelope.Subject, m.InternalDate.UTC().Format("2006-01-02 15:04"), slices.Contains(m.Flags, imap.FlagSeen)})
			}
			return err
		})
		if err != nil {
			e.Fatal(err)
		}
	}
	return out
}

func (e *restoreEnv) same(before map[string][]onServer) {
	e.Helper()
	after := e.server()
	for f, l := range before {
		if !slices.Equal(l, after[f]) {
			e.Errorf("%s has changed: %v, was %v", f, after[f], l)
		}
	}
}

const restoreFolder = "Wiederhergestellt 2026-12-26 14-30"

var restoredMails = []onServer{{"Rechnung 1", "2018-01-02 09:00", true}, {"Rechnung 2", "2020-01-01 09:00", true}, {"Rechnung 3", "2021-03-04 07:00", true}}

func TestRestoreFolder(t *testing.T) {
	e := newRestoreEnv(t, imaptest.Options{})
	folders := must(RestoreFolders(e.dir, restoreAccount))
	eq(t, fmt.Sprint(folders), "[{INBOX 1} {Rechnungen 3} {Rechnungen/Alt 1}]")
	before := e.server()
	eml := emlUnter(t, filepath.Join(e.dir, restoreAccount))

	p := e.plan("Rechnungen")
	eq(t, p.Target, restoreFolder)
	eq(t, len(p.Files), 3) // not those of the subfolder
	eq(t, p.Examples[0].Subject+" "+p.Examples[0].Date, "Rechnung 1 2018-01-02T09:00:00.000Z")
	var steps []int
	r, err := e.restore(context.Background(), p, func(r RestoreResult) { steps = append(steps, r.Restored) })
	if err != nil {
		t.Fatal(err)
	}
	eq(t, fmt.Sprintf("%+v", *r), "{Folder:"+restoreFolder+" Name:"+restoreFolder+" Total:3 Done:3 Restored:3 Failed:0 Missing:0 OnServer:3 Refused:[]}")
	eq(t, fmt.Sprint(steps), "[0 1 2 3]")
	if got := e.server()[restoreFolder]; !slices.Equal(got, restoredMails) {
		t.Fatal(got)
	}
	e.same(before)
	if !slices.Equal(eml, emlUnter(t, filepath.Join(e.dir, restoreAccount))) {
		t.Fatal("the backup has changed")
	}

	// a second run, in the same minute: a folder of its own, the first one stays as it is
	before = e.server()
	if r, err = e.restore(context.Background(), p, nil); err != nil {
		t.Fatal(err)
	}
	eq(t, r.Folder, restoreFolder+" 2")
	e.same(before)
	if got := e.server()[r.Folder]; !slices.Equal(got, restoredMails) {
		t.Fatal(got)
	}
}

func TestRestoreSelected(t *testing.T) {
	e := newRestoreEnv(t, imaptest.Options{})
	root := filepath.Join(e.dir, restoreAccount)
	pick := func(part string) string {
		for _, f := range emlUnter(t, root) {
			if strings.Contains(filepath.ToSlash(f), part) {
				if filepath.IsAbs(f) {
					return relVon(root, f)
				}
				return filepath.ToSlash(f)
			}
		}
		t.Fatal(part, "not backed up")
		return ""
	}
	files := []string{pick("Rechnung_2"), pick("Ganz_alt")}
	p, err := PlanRestoreMails(nil, e.dir, restoreAccount, files, restoreNow)
	if err != nil {
		t.Fatal(err)
	}
	os.RemoveAll(filepath.Join(root, filepath.Dir(files[0]))) // gone between plan and run
	r, err := e.restore(context.Background(), p, nil)
	if err != nil {
		t.Fatal(err)
	}
	eq(t, fmt.Sprint(r.Restored, r.Missing, r.OnServer), "1 1 1")
	eq(t, e.server()[restoreFolder][0], onServer{"Ganz alt", "2015-01-02 09:00", true})

	for _, bad := range []string{"../accounts.json", "INBOX/../../x.eml", `C:\x.eml`, "INBOX/x.txt", ""} {
		if _, err := PlanRestoreMails(nil, e.dir, restoreAccount, []string{bad}, restoreNow); err == nil {
			t.Error(bad, "accepted")
		}
	}
	_, err = PlanRestoreFolder(nil, e.dir, restoreAccount, "..", restoreNow)
	wantStatus(t, err, 400, "gibt es im Backup nicht")
	_, err = PlanRestoreMails(nil, e.dir, restoreAccount, nil, restoreNow)
	wantStatus(t, err, 400, "keine Mails")
	_, err = PlanRestoreMails(nil, e.dir, restoreAccount, files[:1], restoreNow)
	wantStatus(t, err, 409, "liegt nicht mehr dort")
}

// The names a server offers decide about the new folder: never one that exists, whatever the case, and below the
// prefix the server wants.
func TestRestoreNeverIntoExisting(t *testing.T) {
	e := newRestoreEnv(t, imaptest.Options{})
	e.srv.Create(t, "INBOX/Privat") // the server keeps the folders of the user below INBOX
	e.srv.Create(t, "INBOX/WIEDERHERGESTELLT 2026-12-26 14-30")
	e.srv.Add(t, "INBOX/WIEDERHERGESTELLT 2026-12-26 14-30", rawMail("fremd@x", "a@a.de", "Fremd", "Fri, 25 Dec 2026 10:00:00 +0100"))
	before := e.server()
	r, err := e.restore(context.Background(), e.plan("Rechnungen"), nil)
	if err != nil {
		t.Fatal(err)
	}
	eq(t, r.Folder, "INBOX/"+restoreFolder+" 2")
	eq(t, r.Name, restoreFolder+" 2")
	e.same(before)
}

func TestRestoreSparedByDeletionPeriod(t *testing.T) {
	e := newRestoreEnv(t, imaptest.Options{})
	if _, err := e.restore(context.Background(), e.plan("Rechnungen"), nil); err != nil {
		t.Fatal(err)
	}
	// the owner tidies up: one restored mail goes to another folder
	e.srv.Create(t, "Steuer")
	c := e.client()
	if err := (&sorter.IMAP{Conn: c.Conn}).Move(context.Background(), restoreFolder, []uint32{1}, "Steuer"); err != nil {
		t.Fatal(err)
	}
	c.Logout()

	r := e.backup("2025-12-26")
	eq(t, r.Clear.Kept, ClearKept{Restored: 3})
	eq(t, r.Clear.N, 1) // „Ganz alt“ was not restored: deleted as before
	eq(t, e.srv.Count(t, "Rechnungen/Alt"), 0)
	eq(t, e.srv.Count(t, restoreFolder), 2)
	eq(t, e.srv.Count(t, "Steuer"), 1)
	eq(t, e.srv.Count(t, "INBOX"), 1)

	// Without the record the same run would have deleted them: the test means something
	os.Rename(RestoredFileFor(e.dir, restoreAccount), RestoredFileFor(e.dir, "weg"))
	eq(t, e.backup("2025-12-26").Clear.N, 3)
}

// An unreadable record must stop a run that deletes, one that does not delete does not need it.
func TestRestoreRecordUnreadable(t *testing.T) {
	e := newRestoreEnv(t, imaptest.Options{})
	if err := os.Mkdir(RestoredFileFor(e.dir, restoreAccount), 0o755); err != nil {
		t.Fatal(err)
	}
	before := e.server()
	if _, err := e.restore(context.Background(), e.plan("Rechnungen"), nil); err == nil || !strings.Contains(err.Error(), "Protokoll") {
		t.Fatal("restored without a record:", err)
	}
	e.same(before)
	eq(t, len(e.server()), len(before))
	e.backup("")
	if r := e.clears(context.Background(), "2025-12-26"); r.Status != "ok" || !strings.Contains(r.Clear.Error, "Protokoll") {
		t.Errorf("%+v %+v", r, r.Clear)
	}
	e.same(before)
}

func TestRestoreCancelled(t *testing.T) {
	e := newRestoreEnv(t, imaptest.Options{})
	before := e.server()
	p := e.plan("Rechnungen")
	ctx, cancel := context.WithCancel(context.Background())
	r, err := e.restore(ctx, p, func(r RestoreResult) {
		if r.Restored == 1 {
			cancel()
		}
	})
	eq(t, err, context.Canceled)
	eq(t, fmt.Sprint(r.Restored, r.Done, r.OnServer), "1 1 1")
	e.same(before)

	// again: a complete folder beside the partial one; both are spared by the deletion period
	r, err = e.restore(context.Background(), p, nil)
	if err != nil || r.Restored != 3 || r.Folder == restoreFolder {
		t.Fatal(r, err)
	}
	e.same(before)
	eq(t, e.backup("2025-12-26").Clear.Kept.Restored, 4)

	// cancelled before it began: nothing happens on the server
	before = e.server()
	if _, err = e.restore(ctx, p, nil); err == nil {
		t.Fatal("not cancelled")
	}
	eq(t, len(e.server()), len(before))
}

// The server falls silent in the middle of the run: cancelling still works, after a grace period.
func TestRestoreCancelledWhileServerSilent(t *testing.T) {
	alt := restoreGrace
	restoreGrace = 200 * time.Millisecond
	defer func() { restoreGrace = alt }()
	e := newRestoreEnv(t, imaptest.Options{})
	before := e.server()
	e.proxy = e.srv.Proxy(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error)
	go func() {
		_, err := e.restore(ctx, e.plan("Rechnungen"), func(r RestoreResult) {
			if r.Restored == 1 {
				e.proxy.Freeze()
				time.AfterFunc(50*time.Millisecond, cancel)
			}
		})
		done <- err
	}()
	select {
	case err := <-done:
		eq(t, err, context.Canceled)
	case <-time.After(10 * time.Second):
		t.Fatal("cancelling has no effect")
	}
	e.same(before)
}

// A mail the server refuses is counted, the others arrive (go-imap closes the connection, so it has to connect anew).
func TestRestoreRefusedMail(t *testing.T) {
	e := newRestoreEnv(t, imaptest.Options{AppendLimit: 300})
	p := e.plan("Rechnungen") // two mails are larger than 300 bytes, „Rechnung 3“ is not
	r, err := e.restore(context.Background(), p, nil)
	if err != nil {
		t.Fatal(err)
	}
	eq(t, fmt.Sprint(r.Restored, r.Failed, r.OnServer, len(r.Refused)), "1 2 1 2")
	if !strings.HasPrefix(r.Refused[0], "Rechnung 1: ") {
		t.Fatal(r.Refused)
	}

	p.Files = slices.Repeat(p.Files[:1], maxRefused+3) // refused one after another: it gives up
	r, err = e.restore(context.Background(), p, nil)
	if err == nil || !strings.Contains(err.Error(), "keine weiteren Mails") || r.Failed != maxRefused {
		t.Fatal(r, err)
	}
}

func TestMailDate(t *testing.T) {
	for head, want := range map[string]string{
		"Date: Tue, 2 Jan 2018 10:00:00 +0100\r\nReceived: from a by b; Wed, 3 Jan 2018 10:00:00 +0100":           "2018-01-02 09:00",
		"Received: from a by b; Wed, 3 Jan 2018 10:00:00 +0100\r\nReceived: by a; Tue, 2 Jan 2018 10:00:00 +0100": "2018-01-03 09:00",
		"Date: Quatsch\r\nReceived: from a by b; Wed, 3 Jan 2018 10:00:00 +0100":                                  "2018-01-03 09:00",
		"Date: Tue, 19 Jan 2038 03:14:07 +0000\r\nReceived: from a by b; Wed, 3 Jan 2018 10:00:00 +0100":          "2018-01-03 09:00",
		"Subject: x": "0001-01-01 00:00",
	} {
		eq(t, mailDate(parseHead([]byte(head+"\r\n\r\nText")), restoreNow).UTC().Format("2006-01-02 15:04"), want)
	}
	eq(t, string(toCRLF([]byte("a\r\nb\nc\n"))), "a\r\nb\r\nc\r\n")
}
