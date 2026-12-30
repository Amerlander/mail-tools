package backup

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mail-tools/internal/home"
	"mail-tools/internal/imapx/imaptest"
	"mail-tools/internal/mailparse"
)

// Hot and cold: the backup folder keeps the last months, the second copy everything.

// saveFrom backs up a mail with a date this many days ago.
func (e *upkeepEnv) saveFrom(mailbox, id string, days int) string {
	e.t.Helper()
	return e.saveAs(mailbox, id, "Message-ID: <"+id+">\r\nFrom: a@b.de\r\nTo: x@y.de\r\nSubject: "+id+"\r\nDate: "+
		time.Now().AddDate(0, 0, -days).Format(time.RFC1123Z)+"\r\n\r\nHallo "+id+"\r\n")
}

// saveAs: id is its key.
func (e *upkeepEnv) saveAs(mailbox, id, source string) string {
	e.t.Helper()
	src := []byte(source)
	m, err := mailparse.Parse(src, mailparse.Options{})
	if err != nil {
		e.t.Fatal(err)
	}
	x := open(e.t, IndexFileFor(e.data, "a"), e.root)
	if err := x.AdoptCold(must(loadCold(e.data, "a"))); err != nil {
		e.t.Fatal(err)
	}
	l := &StateLog{File: StatesFileFor(e.data, "a")}
	defer l.Close()
	if s := SaveIfNotExist(context.Background(), &Message{Source: src, Mail: m, Mailbox: Mailbox{Path: mailbox}, UID: 1}, e.root, SaveOptions{Index: x, States: l}); s != Saved {
		e.t.Fatalf("%s: %q", id, s)
	}
	en, _ := x.Get(id)
	return en.Path
}

func (e *upkeepEnv) isHere(p string) bool {
	return exists(filepath.Join(e.root, filepath.FromSlash(p)))
}

func (e *upkeepEnv) keep(months int) *UpkeepStatus {
	e.t.Helper()
	if err := e.SetKeep(months); err != nil {
		e.t.Fatal(err)
	}
	e.Idle()
	return e.status()
}

// newCold: a copy that is complete, with a mail of today and one from 200 days ago.
func newCold(t *testing.T) (e *upkeepEnv, neu, alt string) {
	e = newUpkeep(t)
	neu, alt = e.saveFrom("INBOX", "neu@x", 1), e.saveFrom("Archiv", "alt@x", 200)
	if err := e.SetCopyDir(e.dir); err != nil {
		t.Fatal(err)
	}
	e.Idle()
	return e, neu, alt
}

func TestOldMailsOnlyInTheCopyAndBack(t *testing.T) {
	e, neu, alt := newCold(t)
	before, copied := tree(t, e.root), tree(t, filepath.Join(e.dir, "a"))
	if !e.isHere(alt) {
		t.Fatal("gone without a period")
	}
	st := e.keep(3)
	if e.isHere(alt) || !e.isHere(neu) || exists(filepath.Join(e.root, "Archiv")) || exists(filepath.Join(e.data, placeDir)) {
		t.Errorf("not in order: old here %v, new here %v", e.isHere(alt), e.isHere(neu))
	}
	if c := st.Copy; c.Cold != 1 || c.ColdBytes == 0 || c.Back != 0 || c.Mails != 2 || c.KeepMonths != 3 || c.Behind() || c.Error != "" {
		t.Errorf("status: %+v", c)
	}
	sameTree(t, "the copy", tree(t, filepath.Join(e.dir, "a")), copied)

	// Nobody misses it: neither the check, nor the next backup, not even one that builds its index anew
	e.later = CheckEvery + time.Hour
	if st := e.runNow(true); len(st.Check.Findings) != 0 || st.Check.Mails != 1 || st.Copy.Pending != 0 || st.Copy.Error != "" {
		t.Errorf("check: %+v", st)
	}
	e.later = 0
	os.Remove(IndexFileFor(e.data, "a"))
	x := open(t, IndexFileFor(e.data, "a"), e.root)
	if err := x.AdoptCold(must(loadCold(e.data, "a"))); err != nil {
		t.Fatal(err)
	}
	if en, ok := x.Get("alt@x"); !ok || !x.IsPresent(en) || en.Path != alt {
		t.Errorf("index: %+v %v", en, ok)
	}
	if y := open(t, IndexFileFor(e.data, "a"), e.root); y.Size() != 2 {
		t.Errorf("index file: %d mails", y.Size())
	}
	eml := alt + "/" + filepath.Base(e.eml(filepath.Join(e.dir, "a"), alt))
	if f, cold, err := e.ColdFile("a", eml); err != nil || !cold || !exists(f) {
		t.Errorf("file: %q %v %v", f, cold, err)
	}
	if f, cold, err := e.ColdFile("a", neu+"/x.eml"); f != "" || cold || err != nil {
		t.Errorf("not cold: %q %v %v", f, cold, err)
	}

	// Also after a restart: a longer period brings it back, exactly as it was
	e.fresh()
	if st := e.keep(12); st.Copy.Cold != 0 || st.Copy.Back != 0 || !e.isHere(alt) {
		t.Errorf("back: %+v", st.Copy)
	}
	sameTree(t, "the backup", tree(t, e.root), before)
	if st := e.runNow(true); len(st.Check.Findings) != 0 || st.Check.Mails != 2 || st.Copy.Error != "" {
		t.Errorf("check afterwards: %+v", st)
	}
}

// The owner's case: the copy is out of reach for longer than the period. Nothing is deleted before the copy has it.
func TestNothingGoesWhileTheCopyIsAway(t *testing.T) {
	e, neu, alt := newCold(t)
	e.keep(3)
	away := e.dir + "-weg"
	if err := os.Rename(e.dir, away); err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Millisecond)
	mid := e.saveFrom("INBOX", "mittel@x", 40)
	for _, months := range []int{0, 5, 12} { // half a year and more goes by
		e.later = time.Duration(months) * 31 * 24 * time.Hour
		st := e.runNow(false)
		if !e.isHere(neu) || !e.isHere(mid) || !strings.Contains(st.Copy.Error, "nicht erreichbar") || st.Copy.Pending != 1 || !st.Copy.Behind() {
			t.Fatalf("after %d months: new here %v, middle here %v, %+v", months, e.isHere(neu), e.isHere(mid), st.Copy)
		}
	}
	eml := alt + "/" + filepath.Base(e.eml(filepath.Join(away, "a"), alt))
	if _, cold, err := e.ColdFile("a", eml); !cold || err == nil || !strings.Contains(err.Error(), "zweiten Kopie") {
		t.Errorf("file out of reach: %v %v", cold, err)
	}
	// Another drive under the same name
	os.Mkdir(e.dir, 0o755)
	if e.runNow(false); !e.isHere(neu) || !e.isHere(mid) {
		t.Error("deleted for a foreign folder")
	}
	os.Remove(e.dir)
	if err := os.Rename(away, e.dir); err != nil {
		t.Fatal(err)
	}
	st := e.runNow(false)
	if e.isHere(neu) || e.isHere(mid) || st.Copy.Cold != 3 || st.Copy.Mails != 3 || st.Copy.Error != "" || len(contents(t, e.dir)) != 3 {
		t.Errorf("back again: %+v", st.Copy)
	}
}

// What must not go: a mail whose copy is damaged, one changed here, one with a file of the owner's in it.
func TestOnlyWhatTheCopyProvablyHasGoes(t *testing.T) {
	e, _, alt := newCold(t)
	changed, noted := e.saveFrom("INBOX", "geaendert@x", 300), e.saveFrom("INBOX", "notiz@x", 300)
	e.runNow(false)
	dst := e.eml(filepath.Join(e.dir, "a"), alt)
	intact := read(t, dst)
	damage(t, dst)
	src := e.eml(e.root, changed)
	os.WriteFile(src, []byte(read(t, src)+"ergänzt"), 0o644)
	write(t, filepath.Join(e.root, filepath.FromSlash(noted), "Notiz.txt"), "wichtig")
	st := e.keep(3)
	for _, p := range []string{alt, changed, noted} {
		if !e.isHere(p) {
			t.Errorf("%s is gone", p)
		}
	}
	if st.Copy.Cold != 0 {
		t.Errorf("status: %+v", st.Copy)
	}
	// The next run copies the damaged one again and keeps the other version, only then the mail goes
	if e.runNow(false); e.isHere(alt) || read(t, dst) != intact {
		t.Error("the damaged copy was not replaced")
	}
	if m, _ := filepath.Glob(filepath.Join(filepath.Dir(dst), "*.frueher-*")); len(m) != 1 {
		t.Errorf("former version: %v", m)
	}
	if read(t, filepath.Join(e.root, filepath.FromSlash(noted), "Notiz.txt")) != "wichtig" {
		t.Error("the note is gone")
	}
}

func TestDamagedInTheCopyDoesNotComeBack(t *testing.T) {
	e, _, alt := newCold(t)
	e.keep(3)
	damage(t, e.eml(filepath.Join(e.dir, "a"), alt))
	if st := e.keep(0); e.isHere(alt) || st.Copy.Stuck != 1 || st.Copy.Cold != 1 || st.Copy.Back != 1 {
		t.Errorf("status: %+v", st.Copy)
	}
}

func TestCutOffWhileLeaving(t *testing.T) {
	e, _, alt := newCold(t)
	// Recorded as gone, but the folder is still there, and half of another one lies about
	s := must(LoadStates(StatesFileFor(e.data, "a")))
	if err := s.setCold(alt, true); err != nil {
		t.Fatal(err)
	}
	s.Close()
	write(t, filepath.Join(e.data, placeDir, "1", "x.eml"), "halb")
	e.fresh()
	if st := e.keep(3); e.isHere(alt) || st.Copy.Cold != 1 || exists(filepath.Join(e.data, placeDir)) {
		t.Errorf("tidied up: %+v", st.Copy)
	}
}

// The folder of the copy cannot be left while mails are only there, unless the new one has them.
func TestCopyFolderHoldsTheOnlyMails(t *testing.T) {
	e, _, alt := newCold(t)
	e.keep(3)
	other := filepath.Join(e.home, "Andere")
	if err := e.SetCopyDir(""); err == nil || !strings.Contains(err.Error(), "1 Mail liegt nur noch") {
		t.Errorf("switched off: %v", err)
	}
	if err := e.SetCopyDir(other); err == nil || !strings.Contains(err.Error(), "ganzen Inhalt") || exists(other) {
		t.Errorf("empty folder: %v", err)
	}
	if err := os.CopyFS(other, os.DirFS(e.dir)); err != nil {
		t.Fatal(err)
	}
	if err := e.SetCopyDir(other); err != nil {
		t.Fatal(err)
	}
	e.Idle()
	if st := e.status(); st.Copy.Dir != other || st.Copy.KeepMonths != 3 || st.Copy.Cold != 1 || st.Copy.Error != "" || st.Copy.Lost != 0 {
		t.Errorf("moved: %+v", st.Copy)
	}
	if st := e.keep(0); !e.isHere(alt) || st.Copy.Cold != 0 {
		t.Errorf("back: %+v", st.Copy)
	}
	if err := e.SetCopyDir(""); err != nil {
		t.Errorf("switched off: %v", err)
	}
	if err := e.SetKeep(3); err == nil {
		t.Error("a period without a copy")
	}
}

// Re-sorting leaves mails alone that are only in the copy, does not take their place, and does not call them missing.
func TestReSortingWithColdMails(t *testing.T) {
	e := newUpkeep(t)
	for i := range 3 {
		e.saveFrom("INBOX", fmt.Sprintf("m%d@x", i), []int{1, 200, 200}[i])
	}
	e.SetCopyDir(e.dir)
	e.Idle()
	rs := compile(t, `{"rules": [{"id": "alles", "folder": "dev", "when": {"subject": "m"}}]}`)
	plan := func(want int) *ResortPlan {
		t.Helper()
		e.Pause()
		p := must(PlanAccount(context.Background(), PlanOptions{DataDir: e.data, Account: "a", Rules: rs}))
		if len(p.Items) != want || p.Missing != 0 {
			t.Fatalf("plan: %d mails, %d missing", len(p.Items), p.Missing)
		}
		return p
	}
	p := plan(3)
	e.Resume()
	if st := e.keep(3); st.Copy.Cold != 2 { // between dry run and apply
		t.Fatalf("status: %+v", st.Copy)
	}
	e.Pause()
	// A mail of the same name is only in the copy at the destination
	to := p.Items[0].ToMailbox
	neu := p.Items[0]
	for _, it := range p.Items {
		if e.isHere(it.Rel) {
			neu = it
		}
	}
	taken := map[string]MailState{pfadSchluessel(to + "/" + filepath.Base(neu.Rel)): {}}
	if _, rel, renamed, err := verschiebe(e.root, filepath.Join(e.root, filepath.FromSlash(neu.Rel)), to, filepath.Base(neu.Rel), taken); err != nil || !renamed || !strings.HasSuffix(rel, " 2") {
		t.Errorf("name in use: %q %v %v", rel, renamed, err)
	} else if err := os.Rename(filepath.Join(e.root, filepath.FromSlash(rel)), filepath.Join(e.root, "x")); err != nil {
		t.Fatal(err)
	} else if err := os.MkdirAll(filepath.Join(e.root, "INBOX"), 0o755); err != nil {
		t.Fatal(err)
	} else if err := os.Rename(filepath.Join(e.root, "x"), filepath.Join(e.root, filepath.FromSlash(neu.Rel))); err != nil {
		t.Fatal(err)
	}
	run := isoNow()
	r := must(ApplyAccount(context.Background(), e.data, p, run, nil))
	if r.Moved != 1 || r.SkippedCold != 2 || r.SkippedMissing != 0 {
		t.Errorf("applied: %+v", r)
	}
	plan(0)
	e.Resume()
	e.later = 100 * 24 * time.Hour // now the moved one goes too
	e.runNow(false)
	plan(0)
	if u := must(UndoResort(context.Background(), e.data, "a", run)); u.Restored != 0 || u.Cold != 1 || u.Missing != 0 {
		t.Errorf("undone: %+v", u)
	}
}

// Restoring to the server and deleting from it ask the second copy.
func TestServerWithColdMails(t *testing.T) {
	e := newRestoreEnv(t, imaptest.Options{})
	copyDir := filepath.Join(filepath.Dir(e.dir), "kopie-"+filepath.Base(e.dir))
	t.Cleanup(func() { os.RemoveAll(copyDir) })
	dataDir := func() (home.DataDir, error) { return home.DataDir{Path: e.dir}, nil }
	u := NewUpkeep(UpkeepConfig{DataDir: dataDir, CopyFile: filepath.Join(t.TempDir(), "copy.json"), Now: func() time.Time { return restoreNow }})
	if err := u.SetCopyDir(copyDir); err != nil {
		t.Fatal(err)
	}
	u.Idle()
	if err := u.SetKeep(12); err != nil {
		t.Fatal(err)
	}
	u.Idle()
	defer func() { u.Pause(); u.Idle() }()
	eq(t, len(emlUnter(t, filepath.Join(e.dir, restoreAccount))), 1)

	folders := map[string]int{}
	for _, f := range must(RestoreFolders(e.dir, restoreAccount)) {
		folders[f.Folder] = f.N
	}
	eq(t, folders["Rechnungen"], 3)
	p, err := PlanRestoreFolder(u, e.dir, restoreAccount, "Rechnungen", restoreNow)
	if err != nil || len(p.Files) != 3 || len(p.Examples) != 3 {
		t.Fatalf("plan: %+v %v", p, err)
	}

	backup := func() Run {
		t.Helper()
		e.upkeep = u
		return e.backup("2025-12-26")
	}
	// Out of reach: no plan, and the old mail stays on the server
	if err := os.Rename(copyDir, copyDir+"-weg"); err != nil {
		t.Fatal(err)
	}
	u.reach = nil
	if _, err := PlanRestoreFolder(u, e.dir, restoreAccount, "Rechnungen", restoreNow); err == nil || !strings.Contains(err.Error(), "zweiten Kopie") {
		t.Errorf("plan without the copy: %v", err)
	}
	if r := backup(); r.Clear.N != 0 || r.Clear.Kept != (ClearKept{Away: 1}) || r.Duplicates+r.Saved == 0 {
		t.Errorf("without the copy: %+v %+v", r, r.Clear)
	}
	eq(t, e.srv.Count(t, "Rechnungen/Alt"), 1)
	eq(t, len(emlUnter(t, filepath.Join(e.dir, restoreAccount))), 1) // not backed up a second time

	if err := os.Rename(copyDir+"-weg", copyDir); err != nil {
		t.Fatal(err)
	}
	u.reach = nil
	// Which are missing on the server? One of them is there again; without the copy there is no answer.
	e.srv.Add(t, "INBOX", rawR1)
	check := func() (*RestorePlan, RestoreCheck, error) {
		return PlanRestoreMissing(context.Background(), CheckOptions{DataDir: e.dir, Plan: p, Connect: e.connect, Upkeep: u})
	}
	if m, c, err := check(); err != nil || len(m.Files) != 2 || c != (RestoreCheck{Missing: 2, Present: 1}) {
		t.Errorf("missing on the server: %+v %+v %v", m, c, err)
	}
	if err := os.Rename(copyDir, copyDir+"-weg"); err != nil {
		t.Fatal(err)
	}
	for _, justGone := range []bool{true, false} { // true: what was said a moment ago still counts
		if !justGone {
			u.reach = nil
		}
		if m, c, err := check(); err == nil || m != nil || c != (RestoreCheck{}) || !strings.Contains(err.Error(), "nicht erreichbar") {
			t.Errorf("missing without the copy: %+v %+v %v", m, c, err)
		}
	}
	if err := os.Rename(copyDir+"-weg", copyDir); err != nil {
		t.Fatal(err)
	}
	u.reach = nil
	res, err := Restore(context.Background(), RestoreOptions{DataDir: e.dir, Plan: p, RunID: "lauf", Connect: e.connect, Upkeep: u})
	if err != nil || res.Restored != 3 || res.Missing != 0 {
		t.Errorf("restored: %+v %v", res, err)
	}
	if r := backup(); r.Clear.N != 1 || r.Clear.Kept != (ClearKept{Restored: 4}) {
		t.Errorf("with the copy: %+v", r.Clear)
	}
	eq(t, e.srv.Count(t, "Rechnungen/Alt"), 0)
}
