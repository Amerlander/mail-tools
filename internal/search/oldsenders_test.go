package search

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"mail-tools/internal/filetext/filetest"
	"mail-tools/internal/sendercheck"
	"mail-tools/internal/sendercheck/sendertest"
)

// oldWorld: a backup with old mails of an account whose provider notes nothing, and an invented DNS
type oldWorld struct {
	*fixture
	*sendertest.DNS
	raw  map[string]string // by domain
	cold *awayCopy

	mu      sync.Mutex
	answers int // see hold
}

// awayCopy: a second copy that holds the only version of these mails
type awayCopy struct {
	mails map[string]string // eml relative to the account: file in the copy
	away  bool
	asked int
}

func (c *awayCopy) ColdMails(string, func(string, int64, int64)) error { return nil }

func (c *awayCopy) ColdFile(account, eml string) (string, bool, error) {
	file, cold := c.mails[eml]
	c.asked++
	if cold && c.away {
		return "", true, errors.New("the drive is not there")
	}
	return file, cold, nil
}

func newOldWorld(t *testing.T) *oldWorld {
	dir := t.TempDir()
	w := &oldWorld{fixture: &fixture{t: t, dataDir: dir, dbFile: filepath.Join(dir, "search-index.sqlite")}, DNS: sendertest.New(), raw: map[string]string{},
		cold: &awayCopy{mails: map[string]string{}}, answers: -1}
	w.start()
	t.Cleanup(func() { w.s.Close() })
	return w
}

// start the program, again if it ran before
func (w *oldWorld) start() {
	if w.s != nil {
		w.s.Close()
	}
	w.s = New(Options{DataDir: func() (string, error) { return w.dataDir, nil }, IndexFile: func() string { return w.dbFile }, Workers: 1,
		Hosts:        func() (map[string]string, error) { return map[string]string{kontoA: "imap.example.org"}, nil },
		SenderChecks: sendercheck.Open(filepath.Join(w.dataDir, sendercheck.FileName)), Cold: w.cold, KeyLookup: w.ask})
}

const oneClick = "List-Unsubscribe: <https://%s/u>\r\nList-Unsubscribe-Post: List-Unsubscribe=One-Click\r\n"

// add a mail from a@domain; its subject is the domain
func (w *oldWorld) add(folder, domain string, days int, sign bool) {
	m := "Message-ID: <" + domain + "@x>\r\nDate: " + ago(days).Format(time.RFC1123Z) + "\r\n" + letter(domain, domain, fmt.Sprintf(oneClick, domain))
	if sign {
		m = w.Sign(m, domain)
	}
	w.raw[domain] = received(m, ago(days))
	w.write(folder, domain, days)
}

func (w *oldWorld) write(folder, domain string, days int) {
	writeMail(w.t, w.dataDir, kontoA, folder, ago(days).Format("2006-01-02")+"_10-00-00 "+domain, w.raw[domain])
}

// index updates the index; the check of the old mails begins at its end.
func (w *oldWorld) index() {
	w.t.Helper()
	if _, err := w.s.StartIndex("", nil); err != nil {
		w.t.Fatal(err)
	}
	w.s.Idle()
	if j := w.s.Job(); j.Status != "done" {
		w.t.Fatalf("index: %+v", j)
	}
}

// idle waits for the end of the check.
func (w *oldWorld) idle() OldStatus {
	w.s.mu.Lock()
	done := w.s.old.done
	w.s.mu.Unlock()
	if done != nil {
		<-done
	}
	w.s.mu.Lock()
	defer w.s.mu.Unlock()
	return w.s.old.OldStatus
}

func (w *oldWorld) origin(domain string) string {
	return w.s.Judge(kontoA).Origin([]byte(w.raw[domain]), "a@"+domain).State
}

// notes: note and unsub in the index, by domain
func (w *oldWorld) notes() map[string]string {
	w.t.Helper()
	db, err := sql.Open("sqlite", w.dbFile)
	if err != nil {
		w.t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.Query(`SELECT subject, note, unsub FROM docs`)
	if err != nil {
		w.t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var subject string
		var note, unsub int
		if err := rows.Scan(&subject, &note, &unsub); err != nil {
			w.t.Fatal(err)
		}
		out[subject] = fmt.Sprint(note, unsub)
	}
	return out
}

// Old mails are checked once, and that can only confirm them.
func TestOldSenders(t *testing.T) {
	w := newOldWorld(t)
	w.s.o.SenderChecks.PutTest(kontoA, 20, 0) // else nothing could turn out „not confirmed“ anyway
	w.add("INBOX", "signed.example", 50, true)
	w.add("Reisen", "ancient.example", 900, true)
	w.add("INBOX", "unsigned.example", 30, false)
	w.add("INBOX", "gone.example", 40, true)
	w.Withdraw("gone.example")
	w.add("INBOX", "changed.example", 40, true)
	w.raw["changed.example"] += "added\r\n"
	w.write("INBOX", "changed.example", 40)
	w.add("INBOX", "disturbed.example", 40, true)
	w.Disturb("disturbed.example", true)
	w.add("Spam", "spam.example", 40, true)
	w.add("Papierkorb", "trash.example", 40, true)
	w.index()
	w.Asked()
	st := w.idle()
	good, open := fmt.Sprint(noteConfirmed, unsubClick), fmt.Sprint(noteNone, unsubPage)
	check := func(when string, disturbed string) {
		t.Helper()
		notes := w.notes()
		for domain, want := range map[string]string{"signed.example": good, "ancient.example": good, "unsigned.example": open, "gone.example": open,
			"changed.example": open, "disturbed.example": disturbed, "spam.example": open, "trash.example": open} {
			if notes[domain] != want {
				t.Errorf("%s, %s: %s, want %s", when, domain, notes[domain], want)
			}
			state := map[bool]string{true: OriginConfirmed, false: OriginUnchecked}[want == good]
			if got := w.origin(domain); got != state {
				t.Errorf("%s, %s: %s, want %s", when, domain, got, state)
			}
		}
	}
	check("first", open)
	if st.Running || st.Confirmed != 2 || st.Total != 6 || st.Done != 6 {
		t.Errorf("%+v", st)
	}

	// Every clear answer is remembered; a disturbed DNS is asked again, but not at once
	w.Asked()
	w.index()
	if st := w.idle(); st.Total != 0 {
		t.Errorf("looked at again: %+v", st)
	}
	w.Disturb("disturbed.example", false)
	db, err := openWrite(w.dbFile)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(context.Background(), `UPDATE old_checks SET again = again - ? WHERE again > 0`, oldAgain.Milliseconds()); err != nil {
		t.Fatal(err)
	}
	db.Close()
	w.s.CheckOld()
	if st := w.idle(); st.Total != 1 {
		t.Errorf("a day later: %+v", st)
	}
	if asked := w.Asked(); !slices.Equal(asked, []string{"disturbed.example"}) {
		t.Errorf("asked again: %v", asked)
	}
	check("a day later", good)

	// An index built anew takes everything from what is kept
	if _, err := w.s.StartIndex("neu", nil); err != nil {
		t.Fatal(err)
	}
	w.s.Idle()
	w.idle()
	if asked := w.Asked(); len(asked) > 0 {
		t.Errorf("asked for the new index: %v", asked)
	}
	check("a new index", good)
}

// A learned note comes first. If it turns out not to count, the mails it spoke of are checked after all.
func TestOldSendersLearnedNote(t *testing.T) {
	w := newOldWorld(t)
	places := OpenPlaces(filepath.Join(w.dataDir, PlacesFile))
	w.s.o.SenderNotes = places
	const domain = "noted.example"
	mail := w.Sign("Message-ID: <n@x>\r\n"+letter(domain, domain, ""), domain)
	w.raw[domain] = deliver(strings.ReplaceAll(likeBelow, "{note}", note("mx3", "dkim=none; spf=pass smtp.mailfrom=a@other.example")), mail, "out."+domain, ago(40))
	w.write("INBOX", domain, 40)
	today := time.Now().Format(time.DateOnly)
	put := func(l Learned) {
		t.Helper()
		if err := places.Put(kontoA, l); err != nil {
			t.Fatal(err)
		}
	}
	put(Learned{State: NotesLearned, Day: today, Places: []Place{{Name: nameLabel, Server: "post.example", Below: true, First: dayOf(ago(100))}}})
	w.index()
	w.idle()
	if asked := w.Asked(); w.origin(domain) != OriginUnconfirmed || len(asked) > 0 {
		t.Fatalf("with the note: %s, asked %v", w.origin(domain), asked)
	}
	put(Learned{State: NotesNone, Day: today})
	w.index()
	if st := w.idle(); w.origin(domain) != OriginConfirmed || st.Confirmed != 1 {
		t.Errorf("without it: %s, %+v", w.origin(domain), st)
	}
}

// Mails that only just stopped being new are left alone for two days: checked on that day, they could turn out „not confirmed“.
func TestOldSendersJustOld(t *testing.T) {
	w := newOldWorld(t)
	w.s.o.SenderChecks.PutTest(kontoA, 20, 0)
	now := time.Now()
	w.raw["a.example"] = received(letter("a.example", "a.example", ""), now.Add(-newFor-time.Minute))
	w.write("INBOX", "a.example", 14)
	w.raw["b.example"] = received(letter("b.example", "b.example", ""), now.Add(-oldFrom-time.Minute))
	w.write("INBOX", "b.example", 16)
	w.index()
	w.idle()
	for _, d := range []string{"a.example", "b.example"} {
		if got := w.origin(d); got != OriginUnchecked {
			t.Errorf("%s: %s", d, got)
		}
		if _, kept, _ := w.s.o.SenderChecks.Get([]byte(w.raw[d])); kept != (d == "b.example") {
			t.Errorf("%s: checked %v", d, kept)
		}
	}
}

// The PDFs of a sender confirmed late are read by the next update.
func TestOldSendersPDF(t *testing.T) {
	w := newOldWorld(t)
	fx := newFileFixture(t)
	w.s.o.NewFileReader = fx.s.o.NewFileReader
	raw := eml(emlOpts{from: "Bank <a@bank.example>", subject: "bank.example", date: ago(60).Format(time.RFC1123Z), attachments: []attachment{{"a.pdf", "application/pdf", string(filetest.PDF("Wärmepumpe"))}}})
	w.raw["bank.example"] = received(w.Sign(raw, "bank.example"), ago(60))
	w.write("INBOX", "bank.example", 60)
	w.index()
	w.idle()
	if got := w.subjects(Params{Q: "Wärmepumpe"}); len(got) != 0 || w.origin("bank.example") != OriginConfirmed {
		t.Fatalf("before the next update: %v, %s", got, w.origin("bank.example"))
	}
	w.index()
	if got := w.subjects(Params{Q: "Wärmepumpe"}); !slices.Equal(got, []string{"bank.example"}) {
		t.Errorf("after it: %v", got)
	}
}

// hold: the DNS answers n more queries, then each one hangs. A negative n: it answers all.
func (w *oldWorld) hold(n int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.answers = n
}

func (w *oldWorld) ask(ctx context.Context, name string) ([]string, error) {
	w.mu.Lock()
	n := w.answers
	w.answers = max(n-1, min(n, 0))
	w.mu.Unlock()
	if n == 0 {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return w.Lookup(ctx, name)
}

// begun waits until the first batch of a run is done.
func (w *oldWorld) begun(total int) {
	w.t.Helper()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		st, err := w.s.Status()
		if err != nil {
			w.t.Fatal(err)
		}
		if st.Old.Running && st.Old.Done == oldBatch && st.Old.Total == total {
			return
		}
	}
	w.t.Fatalf("no first batch of %d", total)
}

// left: so many mails are not confirmed yet
func (w *oldWorld) left() (n int) {
	for _, v := range w.notes() {
		if !strings.HasPrefix(v, fmt.Sprint(noteConfirmed)) {
			n++
		}
	}
	return n
}

// Cancelled it goes on after the next update of the index, stopped for something else by itself. Nothing is done twice.
func TestOldSendersGoOn(t *testing.T) {
	w := newOldWorld(t)
	const n = 3*oldBatch + 10
	for i := range n {
		w.add("INBOX", fmt.Sprintf("d%d.example", i), 31+i, true)
	}
	left := n
	stopped := func(what string, stop func()) {
		t.Helper()
		w.hold(oldBatch + 10) // so it hangs in the second batch
		w.index()
		w.begun(left)
		t0 := time.Now()
		stop()
		w.idle()
		if d := time.Since(t0); d > 2*time.Second {
			t.Errorf("%s: took %v", what, d)
		}
		l := w.left()
		if l > left-oldBatch || l < left-oldBatch-10 {
			t.Errorf("%s: %d of %d left", what, l, left)
		}
		left = l
		w.hold(-1)
		w.s.CheckOld()
		if w.idle(); w.left() != left {
			t.Errorf("%s: goes on at once", what)
		}
	}
	stopped("cancelled", func() {
		if !w.s.CancelOld() {
			t.Error("nothing to cancel")
		}
	})
	if st := w.idle(); !st.Cancelled || st.Running {
		t.Errorf("cancelled: %+v", st)
	}
	stopped("a backup starts", w.s.PauseOld)
	w.s.ResumeOld()
	if st := w.idle(); st.Cancelled || st.Total != left || st.Confirmed != n {
		t.Errorf("after the backup: %+v, want %d", st, left)
	}
	if asked := w.Asked(); w.left() != 0 || len(asked) != n {
		t.Errorf("%d left, %d keys asked for, want %d", w.left(), len(asked), n)
	}
}

func TestOldSendersRestart(t *testing.T) {
	w := newOldWorld(t)
	const n = oldBatch + 20
	for i := range n {
		w.add("INBOX", fmt.Sprintf("d%d.example", i), 31+i, true)
	}
	w.hold(oldBatch)
	w.index()
	w.begun(n)
	w.start()
	w.hold(-1)
	w.s.CheckOld()
	if st := w.idle(); st.Total != n-oldBatch || st.Confirmed != n-oldBatch || w.left() != 0 {
		t.Errorf("after the restart: %+v, %d left", st, w.left())
	}
	if asked := w.Asked(); len(asked) != n {
		t.Errorf("%d keys asked for, want %d", len(asked), n)
	}
}

// Without any DNS it stops soon and tries again later, with all but the first mails as if nothing had happened.
func TestOldSendersNoDNS(t *testing.T) {
	w := newOldWorld(t)
	const n = 4 * oldBatch
	disturb := func(down bool) {
		for i := range n {
			w.Disturb(fmt.Sprintf("d%d.example", i), down)
		}
	}
	for i := range n {
		w.add("INBOX", fmt.Sprintf("d%d.example", i), 31+i, true)
	}
	disturb(true)
	w.index()
	if st := w.idle(); st.Done != oldBatch || st.Confirmed != 0 {
		t.Errorf("%+v", st)
	}
	disturb(false)
	w.s.CheckOld()
	if st := w.idle(); st.Confirmed != 0 {
		t.Errorf("tried again at once: %+v", st)
	}
	w.s.old.notBefore = time.Time{}
	w.s.CheckOld()
	if st := w.idle(); st.Confirmed != n-oldBatch {
		t.Errorf("later: %+v", st)
	}
}

// Mails that are only in the second copy wait while it is out of reach.
func TestOldSendersCold(t *testing.T) {
	w := newOldWorld(t)
	w.s.PauseOld()
	w.add("INBOX", "here.example", 40, true)
	for i := range 5 {
		w.add("INBOX", fmt.Sprintf("cold%d.example", i), 50+i, true)
	}
	w.index()
	copied := t.TempDir()
	for i := range 5 {
		name := ago(50+i).Format("2006-01-02") + fmt.Sprintf("_10-00-00 cold%d.example", i)
		eml := "INBOX/" + name + "/" + name + ".eml"
		file := filepath.Join(copied, kontoA, filepath.FromSlash(eml))
		if err := errors.Join(os.MkdirAll(filepath.Dir(file), 0o755), os.Rename(filepath.Join(w.dataDir, kontoA, filepath.FromSlash(eml)), file)); err != nil {
			t.Fatal(err)
		}
		w.cold.mails[eml] = file
	}
	w.cold.away = true
	w.s.ResumeOld()
	if st := w.idle(); st.Confirmed != 1 || w.cold.asked != 1 {
		t.Errorf("out of reach: %+v, asked %d times", st, w.cold.asked)
	}
	w.s.CheckOld()
	if st := w.idle(); st.Total != 0 || w.cold.asked != 2 {
		t.Errorf("still out of reach: %+v, asked %d times", st, w.cold.asked)
	}
	w.cold.away = false
	w.s.CheckOld()
	if st := w.idle(); st.Confirmed != 6 || w.left() != 0 {
		t.Errorf("there again: %+v", st)
	}
}
