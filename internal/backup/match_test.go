package backup

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"

	"mail-tools/internal/accounts"
	"mail-tools/internal/imapx"
	"mail-tools/internal/imapx/imaptest"
	"mail-tools/internal/lang"
)

// The full match (match.go), as a backup run does it.

const vanishDir = "Auf dem Server gelöscht"

func (e *restoreEnv) match() *MatchResult {
	e.Helper()
	r := e.run(context.Background(), AccountOptions{Mode: "voll"})
	if r.Status != "ok" || r.Match == nil {
		e.Fatalf("%s %s, match %+v", r.Status, strOr(r.Error), r.Match)
	}
	return r.Match
}

// matches runs one that gets to its end with these numbers.
func (e *restoreEnv) matches(want MatchResult) {
	e.Helper()
	m := e.match()
	if (m.RunID != "") != (want.Moved+want.Aside > 0) {
		e.Errorf("run %q", m.RunID)
	}
	want.RunID, want.done = m.RunID, true
	if *m != want {
		e.Errorf("match %+v\nwant  %+v", *m, want)
	}
}

func (e *restoreEnv) answerMoves() {
	e.Helper()
	if err := AnswerMoves(e.dir, e.account()); err != nil {
		e.Fatal(err)
	}
}

func (e *restoreEnv) stand() MatchState {
	e.Helper()
	return must(ReadMatch(e.dir, e.account()))
}

func (e *restoreEnv) deleteOnServer(folder string, ids ...string) {
	e.Helper()
	c := e.client()
	defer c.Logout()
	heads := must(c.Heads(context.Background(), folder, HeadQuery{First: 1}))
	var uids []uint32
	for _, h := range heads {
		if slices.Contains(ids, h.Key) {
			uids = append(uids, h.UID)
		}
	}
	if len(uids) != len(ids) {
		e.Fatalf("%d of %v in %s", len(uids), ids, folder)
	}
	must(c.DeleteByUID(context.Background(), folder, uids))
}

// notes: the mails noted as gone, with where they were and went
func (e *restoreEnv) notes(file string) string {
	e.Helper()
	g := must(readGone(file))
	out := []string{}
	for key, z := range g {
		if g.gone(key) {
			s := key + ": " + z.Folder
			if z.To != "" {
				s += " > " + z.To
			}
			if z.Before {
				s += " (before)"
			}
			out = append(out, s)
		}
	}
	slices.Sort(out)
	return strings.Join(out, ", ")
}

// A mail that vanished, one archived at Gmail, one that moves just as the match reads, one from the trash and a draft, with both settings.
func TestMatch(t *testing.T) {
	for _, stay := range []bool{false, true} {
		t.Run(fmt.Sprint("stay ", stay), func(t *testing.T) {
			e := &restoreEnv{T: t, dir: t.TempDir(), state: t.TempDir(), stay: stay}
			var opened func()
			e.srv = imaptest.Start(t, imaptest.Options{OnSelect: func(name string) error {
				if fn := opened; name == "Kunden" && fn != nil {
					opened = nil
					fn()
				}
				return nil
			}})
			for _, f := range []string{"Ablage", "Kunden", "Papierkorb", "Spam"} {
				e.srv.Create(t, f)
			}
			e.srv.CreateMarked(t, "Entwürfe", imap.MailboxAttrDrafts)
			e.srv.CreateMarked(t, "Alle Nachrichten", imap.MailboxAttrAll)
			for _, id := range []string{"bleibt@x", "fort@x", "archiv@x"} {
				e.srv.Add(t, "INBOX", mailOf(id))
			}
			e.srv.Add(t, "Kunden", mailOf("wandert@x"))
			e.srv.Add(t, "Papierkorb", mailOf("muell@x"))
			e.srv.Add(t, "Entwürfe", ofDraft(draftDate, "Entwurf"))
			for _, id := range []string{"bleibt@x", "archiv@x"} {
				e.srv.Add(t, "Alle Nachrichten", mailOf(id))
			}
			e.follows(0)
			if m := e.stand(); !m.Moves || m.MatchedAt == "" || m.Baseline == "" {
				t.Fatalf("the first backup saw everything: %+v", m)
			}
			e.matches(MatchResult{})

			e.deleteOnServer("INBOX", "fort@x", "archiv@x")
			e.deleteOnServer("Papierkorb", "muell@x")
			e.deleteOnServer("Entwürfe", "ton@beispiel.de")
			// After „Ablage“ was read, and before „Kunden“ is: first by the fast sync, then by the match
			opened = func() {
				opened = func() { e.byHand("Kunden", "Ablage", "wandert@x") }
			}
			want := MatchResult{Vanished: 1, Aside: 1}
			at, note := vanishDir, "fort@x: INBOX > "+vanishDir
			if stay {
				want.Aside, at, note = 0, "INBOX", "fort@x: INBOX"
			}
			r := e.match()
			if r.Vanished != 1 || r.Aside != want.Aside || opened != nil {
				t.Fatalf("%+v", r)
			}
			e.lies(map[string]string{"bleibt@x": "INBOX", "archiv@x": "INBOX", "fort@x": at, "muell@x": "Papierkorb", "ton@beispiel.de": "Entwürfe"})
			eq(t, e.notes(VanishedFileFor(e.dir, restoreAccount)), note+", muell@x: Papierkorb")
			e.match() // the mail that moved meanwhile lay in both folders for the one before
			e.lies(map[string]string{"wandert@x": "Ablage"})
			e.matches(MatchResult{}) // nobody looks for them again
			e.lies(map[string]string{"fort@x": at})

			// There again, somewhere else: the backup follows with the next fast sync, and it can vanish anew
			e.srv.Add(t, "Ablage", mailOf("fort@x"))
			e.follows(1)
			e.lies(map[string]string{"fort@x": "Ablage"})
			eq(t, e.notes(VanishedFileFor(e.dir, restoreAccount)), "muell@x: Papierkorb")
			e.deleteOnServer("Ablage", "fort@x")
			e.matches(want)
		})
	}
}

// both puts many mails on the server and into the backup, without the time a backup takes for so many small files.
func (e *restoreEnv) both(folder string, ids ...string) {
	e.Helper()
	var index strings.Builder
	for _, id := range ids {
		e.srv.Add(e, folder, mailOf(id))
		at := folder + "/2026-10-05_10-00-00 " + ShortTag(id)
		write(e, filepath.Join(e.root(), at, "mail.eml"), mailOf(id))
		index.Write(append(indexLine(id, at, isoNow()), '\n'))
	}
	file := IndexFileFor(e.dir, restoreAccount)
	write(e, file, read(e.T, file)+index.String())
}

// Whatever is conspicuous moves nothing: 101 of 500 mails gone at once, until the owner says so or they are back.
func TestTooManyVanished(t *testing.T) {
	e := newLookEnv(t, []string{"Kunden"}, "hand@x")
	var gone, ids []string
	for i := range 499 {
		ids = append(ids, fmt.Sprintf("m%03d@x", i))
	}
	gone = ids[:101]
	e.both("INBOX", ids...)
	e.matches(MatchResult{})
	e.deleteOnServer("INBOX", gone...)
	e.srv.Add(t, "Kunden", mailOf("hand@x"))
	e.follows(0)
	e.deleteOnServer("INBOX", "hand@x")
	before := tree(t, e.root())
	for range 2 {
		m := e.match()
		if m.Missing == nil || m.Missing.N != 101 || m.Missing.Of != 500 || m.Moved != 0 || m.done {
			t.Fatalf("%+v %+v", m, m.Missing)
		}
		sameTree(t, "the backup", tree(t, e.root()), before)
		eq(t, e.notes(VanishedFileFor(e.dir, restoreAccount)), "")
	}
	if s := e.stand(); s.Missing == nil || s.Due(accounts.MatchWeek, time.Now()) || !s.Due(accounts.MatchWeek, time.Now().AddDate(0, 0, 7)) {
		t.Errorf("%+v", s)
	}
	// Nor is anything deleted on the server
	r := e.clears(context.Background(), "2030-01-01")
	if r.Status != "ok" || !strings.Contains(r.Clear.Error, "auffällig viele") {
		t.Errorf("%s %+v", r.Status, r.Clear)
	}
	eq(t, e.srv.Count(t, "INBOX"), 398)

	// Something was wrong: they are back, and the question goes by itself
	for _, id := range gone[:50] {
		e.srv.Add(t, "INBOX", mailOf(id))
	}
	e.matches(MatchResult{Moved: 1, Vanished: 51, Aside: 51})
	if s := e.stand(); s.Missing != nil {
		t.Errorf("%+v", s.Missing)
	}

	// They really are gone
	var more []string
	for i := 101; i < 251; i++ {
		more = append(more, fmt.Sprintf("m%03d@x", i))
	}
	e.deleteOnServer("INBOX", more...)
	if m := e.match(); m.Missing == nil || m.Missing.N != 150 {
		t.Fatalf("%+v", m)
	}
	if err := AnswerGone(e.dir, e.account()); err != nil {
		t.Fatal(err)
	}
	if s := e.stand(); !s.Due(accounts.MatchWeek, time.Now()) {
		t.Errorf("the answer waits for the next sync: %+v", s)
	}
	e.matches(MatchResult{Vanished: 150, Aside: 150})
}

// A folder that cannot be read, a lost connection and a cancelled run move nothing, and the schedule tries again only a day later.
func TestMatchThatFails(t *testing.T) {
	refuse := ""
	e := &restoreEnv{T: t, dir: t.TempDir(), state: t.TempDir()}
	e.srv = imaptest.Start(t, imaptest.Options{OnSelect: func(name string) error {
		if name == refuse {
			return &imap.Error{Type: imap.StatusResponseTypeNo, Text: "gesperrt"}
		}
		return nil
	}})
	e.srv.Create(t, "Kunden")
	e.srv.Add(t, "INBOX", mailOf("a@x"))
	e.srv.Add(t, "INBOX", mailOf("b@x"))
	e.follows(0)
	e.deleteOnServer("INBOX", "a@x")
	before := tree(t, e.root())
	at := e.stand().MatchedAt

	k := e.account()
	s := New(Config{StateDir: e.state, IMAP: imapx.Options{Plain: true}})
	fails := func(what, text string, ctx context.Context) {
		t.Helper()
		m := s.match(ctx, e.dir, k, AccountOptions{Password: imaptest.Password}, func() Run { t.Error("nothing to load"); return Run{} })
		sameTree(t, what, tree(t, e.root()), before)
		st := e.stand()
		if m.done || !strings.Contains(m.Error, text) || st.Error != m.Error || st.TriedAt == "" || st.MatchedAt != at {
			t.Errorf("%s: %+v %+v", what, m, st)
		}
		now, later := time.Now(), time.Now().AddDate(0, 0, 10)
		tried := must(time.Parse(time.RFC3339Nano, st.TriedAt))
		if st.Due(accounts.MatchWeek, now) || !st.Due(accounts.MatchWeek, later) {
			t.Errorf("%s: %+v", what, st)
		}
		st.MatchedAt = ""
		if st.Due(accounts.MatchWeek, tried.Add(23*time.Hour)) || !st.Due(accounts.MatchWeek, tried.Add(25*time.Hour)) {
			t.Errorf("%s: again after a day", what)
		}
	}
	refuse = "Kunden"
	fails("a folder that cannot be read", "Kunden", context.Background())
	refuse = ""
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	fails("cancelled", "", ctx)
	s.c.Dial = func(context.Context, accounts.Imap, string, imapx.Access) (*imapx.Conn, error) { return nil, errors.New("weg") }
	fails("no connection", "weg", context.Background())

	e.matches(MatchResult{Vanished: 1, Aside: 1})
	if st := e.stand(); st.Error != "" || st.TriedAt != "" {
		t.Errorf("%+v", st)
	}
}

// Mail-Tools writes down what it deletes before it does. A crash in between, or a server that refuses, leaves the line although the mail is still there: the
// next match takes it back, so that a later deletion by the owner counts as theirs.
func TestDeletedMailsDoNotVanish(t *testing.T) {
	e := newLookEnv(t, nil, "neu@x", "absturz@x")
	e.srv.Add(t, "INBOX", rawMail("alt@x", "b@b.de", "Alt", "Tue, 2 Jan 2018 10:00:00 +0100"))
	e.srv.Add(t, "INBOX", rawMail("alt2@x", "b@b.de", "Alt 2", "Tue, 2 Jan 2018 11:00:00 +0100"))
	e.follows(0)
	file := DeletedFileFor(e.dir, restoreAccount)
	if err := writeGone(file, []goneLine{{Key: "absturz@x", Folder: "INBOX"}}); err != nil { // the power went off here
		t.Fatal(err)
	}
	eq(t, e.notes(file), "absturz@x: INBOX")

	r := e.backup("2026-01-01")
	eq(t, r.Clear.N, 2)
	eq(t, e.notes(file), "alt2@x: INBOX, alt@x: INBOX")
	e.matches(MatchResult{})
	e.lies(map[string]string{"alt@x": "INBOX", "alt2@x": "INBOX", "absturz@x": "INBOX"})
	eq(t, e.notes(file), "alt2@x: INBOX, alt@x: INBOX")

	e.deleteOnServer("INBOX", "absturz@x")
	e.matches(MatchResult{Vanished: 1, Aside: 1})
	e.lies(map[string]string{"alt@x": "INBOX", "absturz@x": vanishDir})

	// Without its line nothing is deleted
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(file, 0o755); err != nil {
		t.Fatal(err)
	}
	e.srv.Add(t, "INBOX", rawMail("alt3@x", "b@b.de", "Alt 3", "Tue, 2 Jan 2018 12:00:00 +0100"))
	e.follows(0)
	c := &clearing{conn: e.client(), out: &Cleared{}, dataDir: e.dir, account: restoreAccount, holds: func() bool { return true }}
	defer c.conn.Logout()
	heads := must(c.conn.Heads(context.Background(), "INBOX", HeadQuery{First: 1}))
	validity, _, _ := c.conn.Open(context.Background(), "INBOX")
	last, n := heads[len(heads)-1], e.srv.Count(t, "INBOX")
	if err := c.delete(context.Background(), "INBOX", validity, []uint32{last.UID}, map[uint32]string{last.UID: last.Key}); err == nil || c.out.N != 0 {
		t.Errorf("%+v %v", c.out, err)
	}
	eq(t, e.srv.Count(t, "INBOX"), n)
}

// An existing backup is not touched before its preview was answered, and what was gone by then stays for good.
func TestFirstMatchAsks(t *testing.T) {
	e := newLookEnv(t, []string{"Kunden", "Papierkorb"}, "hand@x", "sortiert@x", "schon-fort@x", "bleibt@x")
	e.ranBefore("lauf-1", "Lesen", false, "sortiert@x")
	e.srv.Add(t, "Kunden", mailOf("hand@x"))
	e.follows(0)
	e.deleteOnServer("INBOX", "hand@x", "schon-fort@x")
	e.neverMatched()
	before := tree(t, e.root())
	if !e.stand().Due(accounts.MatchWeek, time.Now()) {
		t.Error("never matched is due")
	}
	for range 2 {
		m := e.match()
		if m.done || m.Preview == nil || m.Preview.Moves != 2 || m.Preview.Resorted != 1 || m.Vanished != 0 {
			t.Fatalf("%+v %+v", m, m.Preview)
		}
		sameTree(t, "the backup", tree(t, e.root()), before)
	}
	st := e.stand()
	if st.Preview == nil || st.Due(accounts.MatchWeek, time.Now().AddDate(1, 0, 0)) || st.MatchedAt != "" {
		t.Errorf("the schedule waits for the answer: %+v", st)
	}
	eq(t, e.notes(VanishedFileFor(e.dir, restoreAccount)), "schon-fort@x: INBOX (before)")
	r := e.clears(context.Background(), "2030-01-01")
	if r.Status != "ok" || !strings.Contains(r.Clear.Error, "Zuerst fragt die Übersicht") || e.srv.Count(t, "INBOX") != 2 {
		t.Errorf("deleted before the answer: %s %+v", r.Status, r.Clear)
	}
	e.byHand("INBOX", "Papierkorb", "bleibt@x")
	e.follows(1) // the fast sync goes on

	e.answerMoves()
	if !e.stand().Due(accounts.MatchWeek, time.Now()) {
		t.Error("answered: with the next sync")
	}
	e.matches(MatchResult{Moved: 2})
	e.lies(map[string]string{"hand@x": "Kunden", "sortiert@x": "INBOX", "schon-fort@x": "INBOX", "bleibt@x": "Papierkorb"})

	// From now on without asking, until the rules sort the backup or somebody takes a match back
	e.srv.Add(t, "INBOX", mailOf("hand@x"))
	e.follows(0)
	e.deleteOnServer("Kunden", "hand@x")
	m := e.match()
	if m.Moved != 1 || m.RunID == "" {
		t.Fatalf("%+v", m)
	}
	must(UndoResort(context.Background(), e.dir, restoreAccount, m.RunID))
	e.lies(map[string]string{"hand@x": "Kunden"})
	if m := e.match(); m.Preview == nil || m.Preview.Moves != 1 {
		t.Errorf("%+v", m)
	}

	// Another mailbox under the same name begins anew
	k := e.account()
	k.Imap.User = "jemand@anders.example"
	if st := must(ReadMatch(e.dir, k)); st.Moves || st.Baseline != "" {
		t.Errorf("%+v", st)
	}
}

// Mails the backup does not have are saved first: one whose folder somebody deleted in the backup, and one a fast sync cannot see.
func TestMatchSavesWhatIsMissing(t *testing.T) {
	e := newLookEnv(t, []string{"Kunden"}, "a@x", "b@x")
	x := open(t, IndexFileFor(e.dir, restoreAccount), e.root())
	at, _ := x.Get("a@x")
	if err := os.RemoveAll(x.Abs(at)); err != nil {
		t.Fatal(err)
	}
	e.follows(0)
	r := e.run(context.Background(), AccountOptions{Mode: "voll"})
	if r.Status != "ok" || r.Loaded != 1 || !r.Match.done {
		t.Fatalf("%+v %+v", r, r.Match)
	}
	e.lies(map[string]string{"a@x": "INBOX", "b@x": "INBOX"})
	eq(t, e.run(context.Background(), AccountOptions{Mode: "voll"}).Loaded, 0)
}

// The folder for vanished mails is one of the backup only, whatever the server calls its own.
func TestVanishFolder(t *testing.T) {
	e := newLookEnv(t, []string{"Kunden"}, "a@x", "b@x", "c@x", "d@x", "e@x", "f@x", "g@x", "h@x", "i@x", "j@x")
	e.srv.Create(t, vanishDir)
	e.deleteOnServer("INBOX", "a@x")
	e.matches(MatchResult{Vanished: 1, Aside: 1})
	e.lies(map[string]string{"a@x": vanishDir + " 2"})

	// Neither the rules nor the next match take it for an ordinary folder
	rs := compile(t, `{"rules": [{"id": "anna", "folder": "lesen", "when": {"from": "anna@a.de"}}]}`)
	p := must(PlanAccount(context.Background(), PlanOptions{DataDir: e.dir, Account: restoreAccount, Rules: rs}))
	if slices.ContainsFunc(p.Items, func(it ResortItem) bool { return it.Key == "a@x" }) || len(p.Items) != 9 {
		t.Errorf("%+v", p.Items)
	}
	runs := must(ListResortRuns(e.dir, []string{restoreAccount}, 0))
	if len(runs) != 1 || !runs[0].Compare || runs[0].Rules.Get(VanishRule) != 1 {
		t.Errorf("%+v", runs)
	}
	sm := must(ReadSortmap(e.dir, restoreAccount))
	x := open(t, IndexFileFor(e.dir, restoreAccount), e.root())
	at, _ := x.Get("a@x")
	eq(t, sm.Former(at.Path), "INBOX")

	// The name stays, also in another language
	lang.Set(lang.English)
	defer lang.Set(lang.German)
	e.deleteOnServer("INBOX", "b@x")
	e.matches(MatchResult{Vanished: 1, Aside: 1})
	e.lies(map[string]string{"b@x": vanishDir + " 2"})

	// Taken back it stays where it was, although it is gone
	m := must(ListResortRuns(e.dir, []string{restoreAccount}, 1))[0]
	must(UndoResort(context.Background(), e.dir, restoreAccount, m.RunID))
	e.matches(MatchResult{})
	e.lies(map[string]string{"b@x": "INBOX"})

	// Restored: its new folder on the server is no place, so it goes back to where it was
	back := must(PlanRestoreMails(nil, e.dir, restoreAccount, []string{e.eml("a@x"), e.eml("c@x")}, restoreNow))
	eq(t, fmt.Sprint(back.Former), "[{INBOX 1}]") // c@x is still there
	if _, err := e.restore(context.Background(), must(PlanRestoreMails(nil, e.dir, restoreAccount, []string{e.eml("a@x")}, restoreNow)), nil); err != nil {
		t.Fatal(err)
	}
	e.follows(0)
	e.matches(MatchResult{Moved: 1})
	e.lies(map[string]string{"a@x": "INBOX"})

	// A new installation in English
	if name := (&look{}).nameOf(t); name != "No longer on the server" || isTrash(name, nil) {
		t.Error(name)
	}
	// A crash after the move, before its line
	e.deleteOnServer("INBOX", "c@x")
	e.matches(MatchResult{Vanished: 1, Aside: 1})
	file := VanishedFileFor(e.dir, restoreAccount)
	was := read(t, file)
	write(t, file, was[:strings.LastIndex(strings.TrimSuffix(was, "\n"), "\n")+1])
	e.matches(MatchResult{})
	if n := e.notes(file); !strings.Contains(n, "c@x: INBOX > "+vanishDir+" 2") {
		t.Error(n)
	}
}

func (l *look) nameOf(t *testing.T) string {
	name, _ := l.vanishFolder(t.TempDir(), nil, must(ReadSortmap(t.TempDir(), "konto")))
	return name
}

func TestMatchDue(t *testing.T) {
	at := func(s string) string { return iso(must(time.ParseInLocation("2006-01-02 15:04", s, time.Local))) }
	now := must(time.ParseInLocation("2006-01-02 15:04", "2026-12-28 09:00", time.Local))
	for _, c := range []struct {
		name        string
		m           MatchState
		week, month bool
	}{
		{"never", MatchState{}, true, true},
		{"a week ago to the day, later that day", MatchState{MatchedAt: at("2026-12-21 23:00")}, true, false},
		{"six days ago", MatchState{MatchedAt: at("2026-12-22 01:00")}, false, false},
		{"a month ago", MatchState{MatchedAt: at("2026-11-28 23:00")}, true, true},
		{"failed this morning", MatchState{MatchedAt: at("2026-10-01 09:00"), TriedAt: at("2026-12-28 05:00"), Error: "weg"}, false, false},
		{"failed the day before", MatchState{MatchedAt: at("2026-10-01 09:00"), TriedAt: at("2026-12-27 08:00"), Error: "weg"}, true, true},
		{"the clock was wrong", MatchState{MatchedAt: at("2026-10-01 09:00"), TriedAt: at("2027-12-27 08:00")}, true, true},
		{"asks", MatchState{Preview: &MatchPreview{}}, false, false},
		{"too many, found yesterday", MatchState{MatchedAt: at("2026-10-01 09:00"), Missing: &MatchMissing{At: at("2026-12-27 08:00"), N: 101}}, false, false},
		{"too many, answered", MatchState{Missing: &MatchMissing{At: at("2026-12-27 08:00"), N: 101, Accepted: 101}}, true, true},
	} {
		if w, m := c.m.Due(accounts.MatchWeek, now), c.m.Due(accounts.MatchMonth, now); w != c.week || m != c.month {
			t.Errorf("%s: week %v, month %v", c.name, w, m)
		}
		if c.m.Due(accounts.MatchNever, now) {
			t.Errorf("%s: due although never", c.name)
		}
	}
	for n, of := range map[int]int{100: 100, 101: 1010, 150: 1500} {
		if tooMany(n, of) {
			t.Errorf("%d of %d", n, of)
		}
	}
	if !tooMany(101, 1009) || !tooMany(101, 101) {
		t.Error("101 of 1009")
	}
}

// Where the rules sort the backup nothing is matched: a full check only saves what is missing.
func TestNoMatchWhereTheRulesSortTheBackup(t *testing.T) {
	e := newLookEnv(t, nil, "a@x")
	k := e.account()
	k.Method = accounts.SortBackup
	if Matches(k) {
		t.Error("matched")
	}
	k.Method, k.Backup.Enabled = accounts.SortServer, false
	if Matches(k) {
		t.Error("paused")
	}
	x := open(t, IndexFileFor(e.dir, restoreAccount), e.root())
	at, _ := x.Get("a@x")
	if err := os.RemoveAll(x.Abs(at)); err != nil {
		t.Fatal(err)
	}
	e.method = accounts.SortBackup
	r := e.run(context.Background(), AccountOptions{Mode: "voll"})
	if r.Status != "ok" || r.Match != nil || r.Loaded != 1 {
		t.Errorf("%+v", r)
	}
}
