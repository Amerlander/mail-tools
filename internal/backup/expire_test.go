package backup

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"mail-tools/internal/accounts"
	"mail-tools/internal/home"
	"mail-tools/internal/imapx"
	"mail-tools/internal/imapx/imaptest"
)

// The period of the last place (expire.go): which mails it asks about, and what is deleted once the owner confirmed it (expiredelete.go).

const year = 366 * 24 * time.Hour

var mailboxA = accounts.Account{Name: "a", Method: accounts.BackupOnly, Imap: accounts.Imap{Host: "imap.example", User: "a@b.example"},
	Backup: accounts.Backup{Enabled: true, Match: accounts.MatchWeek}}

// passed: the mailbox was read as a whole just now, and only these mails are on the server.
func (e *upkeepEnv) passed(ids ...string) {
	e.t.Helper()
	there := map[string]bool{}
	for _, id := range ids {
		there[id] = true
	}
	if err := writeThere(e.data, "a", mailboxA.Imap, iso(time.Now().Add(e.later)), there); err != nil {
		e.t.Fatal(err)
	}
}

// newExpiring: mails of today, of three and of eleven years ago, the oldest one also on the server. withCopy: this computer keeps one year, the copy ten; else
// this computer keeps ten.
func newExpiring(t *testing.T, withCopy bool) (e *upkeepEnv, paths map[string]string) {
	e = newUpkeep(t)
	e.mailboxes = []accounts.Account{mailboxA}
	paths = map[string]string{}
	for id, m := range map[string]struct {
		folder string
		days   int
	}{"neu@x": {"INBOX", 1}, "drei@x": {"INBOX", 3 * 366}, "elf@x": {"Archiv", 11 * 366}, "elf2@x": {"Archiv/Alt", 11*366 + 9}, "server@x": {"Archiv", 12 * 366}} {
		paths[id] = e.saveFrom(m.folder, id, m.days)
	}
	e.passed("neu@x", "server@x")
	if withCopy {
		if err := e.SetCopyDir(e.dir); err != nil {
			t.Fatal(err)
		}
		e.Idle()
		e.keep(12)
	}
	e.last(120)
	return e, paths
}

func (e *upkeepEnv) last(months int) {
	e.t.Helper()
	if err := e.SetLast(months); err != nil {
		e.t.Fatal(err)
	}
	e.Idle()
}

// question: the open one, with the mails on its list.
func (e *upkeepEnv) question(want ...string) *ExpiryQuestion {
	e.t.Helper()
	q := e.status().Expiry.Question
	if q == nil {
		if len(want) > 0 {
			e.t.Fatalf("no question, want %v", want)
		}
		return nil
	}
	got := []string{}
	for _, m := range must(e.ExpiredMails(q.ID, "a")) {
		got = append(got, m.Key)
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) || q.N != len(want) {
		e.t.Fatalf("asks about %v (%d), want %v", got, q.N, want)
	}
	return q
}

func (e *upkeepEnv) confirm() {
	e.t.Helper()
	if err := e.DeleteExpired(e.status().Expiry.Question.ID, []string{"a"}); err != nil {
		e.t.Fatal(err)
	}
}

// has: where the mail is, in the backup folder and in the copy, by the files.
func (e *upkeepEnv) has(p string) string {
	at := func(root string) string {
		if exists(filepath.Join(root, "a", filepath.FromSlash(p))) {
			return "x"
		}
		return "-"
	}
	return at(e.data) + at(e.dir)
}

// lie checks that for several mails, and that the records say the same as the files.
func (e *upkeepEnv) lie(paths map[string]string, want map[string]string) {
	e.t.Helper()
	here, copied := must(LoadStates(StatesFileFor(e.data, "a"))), must(LoadStates(StatesFileFor(e.dir, "a")))
	for id, w := range want {
		p := paths[id]
		if got := e.has(p); got != w {
			e.t.Errorf("%s: %s, want %s", id, got, w)
		}
		m, ok := here.Get(p)
		if _, there := copied.Get(p); ok && !m.cold != (w[0] == 'x') || there != (w[1] == 'x') || !ok && w != "--" {
			e.t.Errorf("%s: recorded here %v (cold %v), in the copy %v", id, ok, m.cold, there)
		}
	}
	for _, dir := range []string{filepath.Join(e.data, placeDir), filepath.Join(e.dir, placeDir)} {
		if exists(dir) {
			e.t.Error("left behind:", dir)
		}
	}
}

// fine: neither the check here nor the one of the copy misses anything, and the copy lacks nothing.
func (e *upkeepEnv) fine() {
	e.t.Helper()
	e.runNow(true)
	if err := e.CheckCopy(); err != nil {
		e.t.Fatal(err)
	}
	e.Idle()
	if st := e.status(); len(st.Check.Findings)+len(st.Copy.Check.Findings) != 0 || st.Copy.Behind() || st.Copy.Lost != 0 {
		e.t.Errorf("not fine: %+v", st)
	}
}

func TestExpiredMailsGoOnlyAfterTheAnswer(t *testing.T) {
	e, paths := newExpiring(t, true)
	all := map[string]string{"neu@x": "xx", "drei@x": "-x", "elf@x": "-x", "elf2@x": "-x", "server@x": "-x"}
	e.lie(paths, all)
	q := e.question("elf@x", "elf2@x")
	if q.Months != 120 || q.Bytes == 0 || q.From >= q.To || len(q.Accounts) != 1 || q.Accounts[0].N != 2 {
		t.Errorf("%+v", q)
	}
	if m := must(e.ExpiredMails(q.ID, "a"))[0]; m.Key != "elf2@x" || m.Subject != "elf2@x" || !strings.Contains(m.From, "a@b.de") {
		t.Errorf("the oldest first, with what the owner knows it by: %+v", m)
	}
	if l := must(e.ExpiredMails(q.ID, "b")); len(l) != 0 {
		t.Error("another mailbox:", l)
	}

	// It goes on waiting, whatever expires meanwhile
	late := e.saveFrom("Archiv", "spaet@x", 11*366)
	paths["spaet@x"] = late
	e.later = 24 * time.Hour
	e.runNow(false)
	e.fresh()
	e.runNow(false)
	if again := e.question("elf@x", "elf2@x"); again.ID != q.ID {
		t.Error("another question")
	}
	all["spaet@x"] = "-x"
	e.lie(paths, all)

	for name, fn := range map[string]func() error{
		"another question":        func() error { return e.DeleteExpired("alt", []string{"a"}) },
		"no mailbox":              func() error { return e.DeleteExpired(q.ID, []string{"b"}) },
		"later, to another one":   func() error { return e.Postpone("alt") },
		"the list of another one": func() error { _, err := e.ExpiredMails("alt", "a"); return err },
	} {
		var refused *StatusError
		if err := fn(); !errors.As(err, &refused) {
			t.Errorf("%s: %v", name, err)
		}
	}

	// Confirmed: exactly the list
	told := make(chan struct{}, 9)
	e.OnDeleted(func() { told <- struct{}{} })
	e.confirm()
	e.Idle()
	all["elf@x"], all["elf2@x"] = "--", "--"
	e.lie(paths, all)
	<-told
	st := e.status().Expiry
	if st.Question != nil || st.Deleting != nil || st.Last == nil || st.Last.N != 2 || st.Last.Bytes != q.Bytes || st.Last.Kept+st.Last.Server+st.Last.Left != 0 || st.Last.Error != "" {
		t.Errorf("%+v %+v", st, st.Last)
	}
	for _, dir := range []string{filepath.Join(e.root, "Archiv/Alt"), filepath.Join(e.dir, "a/Archiv/Alt")} {
		if exists(dir) {
			t.Error("empty:", dir)
		}
	}
	if left := must(filepath.Glob(filepath.Join(e.home, "expired-*"))); len(left) != 0 {
		t.Error("the list names senders and subjects, it has to go:", left)
	}
	if err := e.ColdMails("a", func(eml string, _, _ int64) {
		if path.Dir(eml) == paths["elf@x"] {
			t.Error("the search still gets it")
		}
	}); err != nil {
		t.Error(err)
	}
	e.fine()
	if b := read(t, ExpiredFileFor(e.dir, "a")); strings.Count(b, "elf") != 4 || b != read(t, ExpiredFileFor(e.data, "a")) { // key and path of each
		t.Error("the copy knows it too:", b)
	}

	// The next question comes a month after that
	e.question()
	e.later = 20 * 24 * time.Hour
	e.runNow(false)
	e.question()
	e.later = 33 * 24 * time.Hour
	e.passed("neu@x", "server@x")
	e.runNow(false)
	e.question("spaet@x")
}

func TestExpiringWithoutACopy(t *testing.T) {
	e, paths := newExpiring(t, false)
	e.question("elf@x", "elf2@x")
	e.confirm()
	e.Idle()
	e.lie(paths, map[string]string{"neu@x": "x-", "drei@x": "x-", "elf@x": "--", "elf2@x": "--", "server@x": "x-"})
	if st := e.runNow(true); len(st.Check.Findings) != 0 || st.Expiry.Last.N != 2 {
		t.Errorf("%+v", st)
	}
}

func TestLaterAsksAgainInAMonth(t *testing.T) {
	e, paths := newExpiring(t, true)
	if err := e.Postpone(e.question("elf@x", "elf2@x").ID); err != nil {
		t.Fatal(err)
	}
	for _, days := range []int{0, 27} {
		e.later = time.Duration(days) * 24 * time.Hour
		e.runNow(false)
		e.question()
	}
	e.fresh()
	e.later = 32 * 24 * time.Hour
	e.runNow(false)
	q := e.question("elf@x", "elf2@x")

	// Without an answer everything stays, and after a month the list is made anew
	paths["spaet@x"] = e.saveFrom("Archiv", "spaet@x", 11*366)
	e.later = 65 * 24 * time.Hour
	e.passed("neu@x", "server@x")
	e.runNow(false)
	if again := e.question("elf@x", "elf2@x", "spaet@x"); again.ID == q.ID {
		t.Error("the same question")
	}
	e.lie(paths, map[string]string{"elf@x": "-x", "elf2@x": "-x", "spaet@x": "-x"})

	// Another period asks at once, „immer“ takes the question away
	e.last(24)
	e.question("elf@x", "elf2@x", "spaet@x", "drei@x")
	e.last(0)
	e.question()
	if st := e.status().Expiry; len(st.Unknown) != 0 {
		t.Errorf("%+v", st)
	}
}

// What the program does if it is cut off at any point: the owner's drive or the power goes, and it goes on when it is back.
func TestDeletionThatBrokeOff(t *testing.T) {
	for _, c := range []struct {
		name string
		cut  func(e *upkeepEnv, p string)
	}{
		{"after the line", func(e *upkeepEnv, p string) {}},
		{"the folder is on its way", func(e *upkeepEnv, p string) {
			tmp := filepath.Join(e.data, placeDir, "x1")
			os.MkdirAll(filepath.Dir(tmp), 0o755)
			if err := os.Rename(filepath.Join(e.root, filepath.FromSlash(p)), tmp); err != nil {
				e.t.Fatal(err)
			}
		}},
		{"gone here, still in the copy", func(e *upkeepEnv, p string) {
			os.RemoveAll(filepath.Join(e.root, filepath.FromSlash(p)))
			s := must(LoadStates(StatesFileFor(e.data, "a")))
			defer s.Close()
			s.Gone(p)
		}},
		{"on its way in the copy", func(e *upkeepEnv, p string) {
			os.RemoveAll(filepath.Join(e.root, filepath.FromSlash(p)))
			s := must(LoadStates(StatesFileFor(e.data, "a")))
			defer s.Close()
			s.Gone(p)
			tmp := filepath.Join(e.dir, placeDir, "x1")
			os.MkdirAll(filepath.Dir(tmp), 0o755)
			if err := os.Rename(filepath.Join(e.dir, "a", filepath.FromSlash(p)), tmp); err != nil {
				e.t.Fatal(err)
			}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			e, paths := newExpiring(t, true)
			e.keep(120) // so that both have the mails that go
			p := paths["elf@x"]
			hot := e.saveFrom("Archiv", "warm@x", 11*366)
			paths["warm@x"] = hot
			if err := e.Postpone(e.question("elf@x", "elf2@x").ID); err != nil {
				t.Fatal(err)
			}
			_ = p
			// A mail that is here and there: without a period of this computer it would not have left yet
			e.later = 32 * 24 * time.Hour
			u := e.Upkeep
			u.copyMu.Lock()
			u.copy.KeepMonths = 0
			u.copyMu.Unlock()
			e.runNow(false)
			e.question("elf@x", "elf2@x", "warm@x")
			if got := e.has(hot); got != "xx" {
				t.Fatal("prepared:", got)
			}
			e.Pause()
			e.Idle()
			e.confirm()
			if err := writeGone(ExpiredFileFor(e.data, "a"), []goneLine{{Key: "warm@x", Folder: "Archiv", Path: hot}}); err != nil {
				t.Fatal(err)
			}
			c.cut(e, hot)
			e.fresh()
			e.copySettings()
			e.Kick(false)
			e.Idle()
			e.lie(paths, map[string]string{"elf@x": "--", "elf2@x": "--", "warm@x": "--"})
			if st := e.status().Expiry; st.Deleting != nil || st.Last == nil || st.Last.N != 3 {
				t.Errorf("%+v %+v", st, st.Last)
			}
			e.fine()
		})
	}
}

// The copy is out of reach: nothing begins. It goes away midway: the rest waits.
func TestDeletingNeedsTheCopy(t *testing.T) {
	e, paths := newExpiring(t, true)
	q := e.question("elf@x", "elf2@x")
	away := e.dir + "-weg"
	move := func(from, to string) {
		t.Helper()
		if err := os.Rename(from, to); err != nil {
			t.Fatal(err)
		}
		e.reach = nil
	}
	move(e.dir, away)
	if err := e.DeleteExpired(q.ID, []string{"a"}); err == nil || !strings.Contains(err.Error(), "nicht erreichbar") {
		t.Errorf("out of reach: %v", err)
	}
	e.question("elf@x", "elf2@x")
	move(away, e.dir)
	e.Pause()
	e.Idle()
	e.confirm()
	move(e.dir, away)
	e.Resume()
	e.Idle()
	st := e.status().Expiry
	if st.Deleting == nil || !strings.Contains(st.Deleting.Error, "nicht erreichbar") || st.Last != nil || st.Question != nil {
		t.Errorf("%+v %+v", st, st.Deleting)
	}
	if m, ok := must(LoadStates(StatesFileFor(e.data, "a"))).Get(paths["elf@x"]); !ok || !m.cold {
		t.Error("began without the copy")
	}
	move(away, e.dir)
	e.runNow(false)
	e.lie(paths, map[string]string{"elf@x": "--", "elf2@x": "--", "drei@x": "-x"})
	e.fine()
}

// Another period or folder while it waits: what did not begin stays.
func TestAnotherPeriodStopsTheDeletion(t *testing.T) {
	e, paths := newExpiring(t, true)
	e.question("elf@x", "elf2@x")
	e.Pause()
	e.Idle()
	e.confirm()
	if err := writeGone(ExpiredFileFor(e.data, "a"), []goneLine{{Key: "elf@x", Folder: "Archiv", Path: paths["elf@x"]}}); err != nil {
		t.Fatal(err)
	}
	if err := e.SetLast(0); err != nil {
		t.Fatal(err)
	}
	e.Resume()
	e.Idle()
	e.lie(paths, map[string]string{"elf@x": "-x", "elf2@x": "-x"})
	if st := e.status().Expiry; st.Deleting != nil || st.Last.N != 0 || st.Last.Kept != 2 {
		t.Errorf("%+v %+v", st, st.Last)
	}
	if must(readGone(ExpiredFileFor(e.data, "a"))).gone("elf@x") {
		t.Error("its line says that it is gone")
	}
	e.fine()
}

// Between the question and the answer a mail came back to the server, one was restored, one changed and one has something of the owner's beside it.
func TestWhatStaysAfterTheAnswer(t *testing.T) {
	e, paths := newExpiring(t, false)
	for i, id := range []string{"zurueck@x", "restauriert@x", "geaendert@x", "notiz@x", "verschoben@x"} {
		paths[id] = e.saveFrom("Archiv", id, 11*366+20+i)
	}
	e.last(60) // asks anew
	e.last(120)
	e.question("elf@x", "elf2@x", "zurueck@x", "restauriert@x", "geaendert@x", "notiz@x", "verschoben@x")
	if err := addThere(e.data, "a", mailboxA.Imap, map[string]bool{"zurueck@x": true}); err != nil {
		t.Fatal(err)
	}
	write(t, RestoredFileFor(e.data, "a"), fmt.Sprintf("{\"meta\":\"start\",\"runId\":\"1\",\"at\":%q,\"folder\":\"Zurück\"}\n{\"key\":\"restauriert@x\",\"runId\":\"1\",\"folder\":\"Zurück\"}\n", iso(time.Now().Add(time.Minute))))
	changed := e.eml(e.root, paths["geaendert@x"])
	write(t, changed, read(t, changed)+"Nachtrag\r\n")
	write(t, filepath.Join(e.root, filepath.FromSlash(paths["notiz@x"]), "Notiz.txt"), "aufheben")
	to := "Kunden/" + path.Base(paths["verschoben@x"])
	from := filepath.Join(e.root, filepath.FromSlash(paths["verschoben@x"]))
	os.MkdirAll(filepath.Join(e.root, "Kunden"), 0o755)
	if err := os.Rename(from, filepath.Join(e.root, filepath.FromSlash(to))); err != nil {
		t.Fatal(err)
	}
	l := &StateLog{File: StatesFileFor(e.data, "a")}
	l.Moved(paths["verschoben@x"], to)
	l.Close()
	paths["verschoben@x"] = to
	e.confirm()
	e.Idle()
	e.lie(paths, map[string]string{"elf@x": "--", "elf2@x": "--", "zurueck@x": "x-", "restauriert@x": "x-", "geaendert@x": "x-", "notiz@x": "x-", "verschoben@x": "--"})
	if r := e.status().Expiry.Last; r.N != 3 || r.Server != 2 || r.Kept != 2 {
		t.Errorf("%+v", r)
	}
	noted := must(readGone(ExpiredFileFor(e.data, "a")))
	if noted.gone("notiz@x") || noted.gone("zurueck@x") || !noted.gone("verschoben@x") {
		t.Errorf("%+v", noted)
	}
}

// Nobody knows what is on the server: everything stays, and the page can say of whom and why.
func TestNothingExpiresWithoutAPass(t *testing.T) {
	e, _ := newExpiring(t, true)
	other := mailboxA
	other.Imap.User = "jemand@anders.example"
	paused := mailboxA
	paused.Paused, paused.Backup.Enabled = true, false
	for _, c := range []struct {
		name, why string
		list      []accounts.Account
		prepare   func()
	}{
		{"paused", "paused", []accounts.Account{paused}, nil},
		{"removed", "removed", nil, nil},
		{"another mailbox under the same name", "pass", []accounts.Account{other}, nil},
		{"the pass is too old", "pass", []accounts.Account{mailboxA}, func() { e.later = 63 * 24 * time.Hour }},
		{"its file lacks something", "", []accounts.Account{mailboxA}, func() {
			e.later = 0
			file := ThereFileFor(e.data, "a")
			write(t, file, strings.Replace(read(t, file), `"n":2`, `"n":3`, 1))
		}},
		{"never read", "pass", []accounts.Account{mailboxA}, func() { os.Remove(ThereFileFor(e.data, "a")) }},
	} {
		e.mailboxes = c.list
		if c.prepare != nil {
			c.prepare()
		}
		e.last(60)
		e.last(120)
		e.question()
		if u := e.status().Expiry.Unknown; c.why != "" && (len(u) != 1 || u[0] != ExpiryUnknown{"a", c.why}) {
			t.Errorf("%s: %+v", c.name, u)
		}
	}
	e.passed("neu@x")
	e.last(60)
	e.last(120)
	q := e.question("elf@x", "elf2@x", "server@x")

	// Paused after the question: the answer deletes nothing
	e.mailboxes = []accounts.Account{paused}
	if err := e.DeleteExpired(q.ID, []string{"a"}); err != nil {
		t.Fatal(err)
	}
	e.Idle()
	if r := e.status().Expiry.Last; r == nil || r.N != 0 || r.Kept != 3 {
		t.Errorf("%+v", r)
	}
}

func TestDatesThatDoNotExpire(t *testing.T) {
	e := newUpkeep(t)
	e.mailboxes = []accounts.Account{mailboxA}
	old := time.Now().Add(-11 * year)
	date := func(t time.Time) string { return t.Format(time.RFC1123Z) }
	came := func(t time.Time) string {
		return "Received: from a.example by mx.example; " + date(t) + "\r\n"
	}
	body := "\r\n\r\nHallo\r\n"
	mail := func(id, head string) {
		e.saveAs("INBOX", id, "Message-ID: <"+id+">\r\n"+head+"From: a@b.de\r\nSubject: "+id+body)
	}
	mail("alt@x", came(old.Add(time.Hour))+"Date: "+date(old)+"\r\n")
	mail("spaet@x", came(old.Add(5*24*time.Hour))+"Date: "+date(old)+"\r\n") // held up on its way
	mail("ohne@x", came(old))                                                // no date at all
	mail("unsinn@x", came(old)+"Date: neulich\r\n")                          // none that can be read
	mail("faelschung@x", came(time.Now())+"Date: "+date(old)+"\r\n")         // it only claims to be old
	mail("null@x", "Date: Thu, 01 Jan 1960 00:00:00 +0000\r\n")              // before there was mail
	limit, _ := atMidnight(DeleteCutoffFor(120, time.Now()))                 // the day of the period itself stays
	mail("grenze@x", "Date: "+date(limit)+"\r\n")
	mail("knapp@x", "Date: "+date(limit.Add(-time.Second))+"\r\n")
	src := "Date: " + date(old) + "\r\nFrom: a@b.de\r\nSubject: Ohne Kennung" + body
	key := KeyForMail([]byte(src), "")
	e.saveAs("INBOX", key, src)
	e.passed()
	e.last(120)
	e.question("alt@x", "spaet@x", "knapp@x")

	// Without a Message-ID only if the server ever had it under this key
	write(t, KnownFileFor(e.data, "a"), fmt.Sprintf("{\"key\":%q,\"at\":\"2026-01-01\"}\n", key))
	e.last(60)
	e.last(120)
	e.question("alt@x", "spaet@x", "knapp@x", key)
}

// The copy keeps at least as long as this computer, and each place its own period.
func TestLastPlaceSettings(t *testing.T) {
	e := newUpkeep(t)
	e.saveFrom("INBOX", "neu@x", 1)
	at := func(what string, keep, last int) {
		t.Helper()
		e.Idle()
		if c := e.status().Copy; c.KeepMonths != keep || c.LastMonths != last {
			t.Errorf("%s: this computer %d, last place %d, want %d and %d", what, c.KeepMonths, c.LastMonths, keep, last)
		}
	}
	refused := func(months int, text string) {
		t.Helper()
		if err := e.SetLast(months); err == nil || !strings.Contains(err.Error(), text) {
			t.Errorf("%d months: %v", months, err)
		}
	}
	refused(7, "Jahre wählen")
	refused(-12, "Jahre wählen")
	e.last(36)
	at("without a copy", 0, 36)
	if err := e.SetCopyDir(e.dir); err != nil {
		t.Fatal(err)
	}
	at("the copy is the last place now", 0, 0)
	refused(120, "auch in der zweiten Kopie")
	e.keep(24)
	refused(12, "mindestens so lange")
	e.last(24)
	at("as long", 24, 24)
	e.keep(12)
	at("shorter here", 12, 24)
	e.keep(48)
	at("longer here", 48, 60)
	e.keep(0)
	at("for good here", 0, 0)
	e.keep(12)
	e.last(60)
	if err := e.SetCopyDir(e.dir + "2"); err != nil {
		t.Fatal(err)
	}
	at("another folder", 12, 60)
	e.fresh()
	at("after a restart", 12, 60)
	if err := e.SetKeep(0); err != nil {
		t.Fatal(err)
	}
	e.Idle()
	e.last(0)
	if err := e.SetCopyDir(""); err != nil {
		t.Fatal(err)
	}
	at("no copy", 0, 0)
	for months, want := range map[int]int{0: 0, 1: 12, 12: 12, 13: 24, 61: 120, 120: 120} {
		if got := longEnough(months); got != want {
			t.Errorf("%d months: %d, want %d", months, got, want)
		}
	}
}

// The overview asks for the pass while another one takes its place.
func TestPassIsReadWhileItIsWritten(t *testing.T) {
	dir := t.TempDir()
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		for {
			select {
			case <-stop:
				return
			default:
				readThereHead(dir, "a")
				readThere(dir, "a")
			}
		}
	}()
	for range 100 {
		if err := writeThere(dir, "a", mailboxA.Imap, iso(time.Now()), map[string]bool{"x@x": true}); err != nil {
			t.Error(err)
			break
		}
	}
	close(stop)
	<-stopped
}

// --- With a mail server

// expiring gives the backup of the test an Upkeep with a period of ten years.
func (e *restoreEnv) expiring() *upkeepEnv {
	e.Helper()
	h := e.TempDir()
	u := NewUpkeep(UpkeepConfig{DataDir: func() (home.DataDir, error) { return home.DataDir{Path: e.dir}, nil },
		Accounts: func() ([]accounts.Account, error) { return []accounts.Account{e.account()}, nil }, CopyFile: filepath.Join(h, "copy.json")})
	e.upkeep = u
	e.Cleanup(func() { u.Pause(); u.Idle() })
	return &upkeepEnv{Upkeep: u, t: e.T, home: h, data: e.dir}
}

func (e *restoreEnv) there() string {
	e.Helper()
	_, keys, err := readThere(e.dir, restoreAccount)
	if err != nil {
		e.Fatal(err)
	}
	out := []string{}
	for k := range keys {
		out = append(out, k)
	}
	slices.Sort(out)
	return strings.Join(out, " ")
}

// A deleted mail: the match does not take it for one that vanished, and if it comes back to the server it is backed up anew.
func TestExpiredMailComesBack(t *testing.T) {
	e := newDraftEnv(t, "Kunden")
	e.state = t.TempDir()
	alt := func(id string) string { return rawMail(id, "b@b.de", "Alt "+id, "Tue, 2 Jan 2001 10:00:00 +0100") }
	for _, id := range []string{"weg@x", "bleibt@x"} {
		e.srv.Add(t, "INBOX", alt(id))
	}
	e.srv.Add(t, "INBOX", mailOf("neu@x"))
	e.follows(0)
	eq(t, e.there(), "bleibt@x neu@x weg@x") // the first backup saw everything
	e.srv.Add(t, "Kunden", mailOf("neuer@x"))
	e.follows(0)
	eq(t, e.there(), "bleibt@x neu@x neuer@x weg@x")
	e.deleteOnServer("INBOX", "weg@x")
	e.follows(0)
	eq(t, e.there(), "bleibt@x neu@x neuer@x weg@x") // only a pass sees that
	e.matches(MatchResult{Vanished: 1, Aside: 1})
	eq(t, e.there(), "bleibt@x neu@x neuer@x")

	u := e.expiring()
	u.last(120)
	q := u.status().Expiry.Question
	if q == nil || q.N != 1 {
		t.Fatalf("%+v", q)
	}
	if err := u.DeleteExpired(q.ID, []string{restoreAccount}); err != nil {
		t.Fatal(err)
	}
	u.Idle()
	u.Pause()
	eq(t, len(emlUnter(t, e.root())), 3)
	os.Remove(VanishedFileFor(e.dir, restoreAccount)) // its own line has to be enough
	e.matches(MatchResult{})
	eq(t, len(emlUnter(t, e.root())), 3)

	e.srv.Add(t, "Kunden", alt("weg@x"))
	e.follows(0)
	eq(t, len(emlUnter(t, e.root())), 4)
	e.lies(map[string]string{"weg@x": "Kunden", "bleibt@x": "INBOX"})
	if must(readGone(ExpiredFileFor(e.dir, restoreAccount))).gone("weg@x") {
		t.Error("its line was not taken back")
	}
	eq(t, e.there(), "bleibt@x neu@x neuer@x weg@x")
	u.Resume()
	u.Idle()
	if q := u.status().Expiry.Question; q != nil {
		t.Errorf("%+v", q)
	}
}

// Where nothing is matched a run looks once a month, and only while there is a period. A mailbox that cannot be read as a whole says nothing.
func TestPassWithoutAMatch(t *testing.T) {
	refuse := ""
	e := &restoreEnv{T: t, dir: t.TempDir(), state: t.TempDir(), method: accounts.SortBackup}
	e.srv = imaptest.Start(t, imaptest.Options{OnSelect: func(name string) error {
		if refuse == name {
			return errors.New("gesperrt")
		}
		return nil
	}})
	e.srv.Create(t, "Kunden")
	e.srv.Add(t, "INBOX", mailOf("a@x"))
	e.srv.Add(t, "Kunden", mailOf("b@x"))
	run := func() {
		t.Helper()
		if r := e.run(context.Background(), AccountOptions{}); r.Status != "ok" {
			t.Fatalf("%s %s", r.Status, strOr(r.Error))
		}
	}
	run()
	eq(t, e.there(), "a@x b@x")
	os.Remove(ThereFileFor(e.dir, restoreAccount)) // as after an update
	u := e.expiring()
	run()
	eq(t, e.there(), "")
	u.last(120)
	run()
	eq(t, e.there(), "a@x b@x")
	e.deleteOnServer("Kunden", "b@x")
	run()
	eq(t, e.there(), "a@x b@x")
	e.now = func() time.Time { return time.Now().AddDate(0, 0, 31) }
	run()
	eq(t, e.there(), "a@x")
	if h := readThereHead(e.dir, restoreAccount); !h.counts(e.account(), e.now()) || h.N != 1 {
		t.Errorf("%+v", h)
	}
	s := New(Config{StateDir: e.state, Upkeep: e.upkeep, IMAP: imapx.Options{Plain: true}, Now: func() time.Time { return time.Now().AddDate(0, 0, 80) }})
	refuse = "Kunden"
	before := read(t, ThereFileFor(e.dir, restoreAccount))
	log := ""
	s.passFor(context.Background(), e.dir, e.account(), AccountOptions{Password: imaptest.Password, Events: Events{Log: func(s string) { log += s + "\n" }}})
	if read(t, ThereFileFor(e.dir, restoreAccount)) != before || !strings.Contains(log, "bleiben sie alle im Backup") {
		t.Error("a folder could not be read:", log)
	}
}
