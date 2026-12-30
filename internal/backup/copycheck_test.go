package backup

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mail-tools/internal/jsonx"
)

// Check of the second copy: damaged and missing mails there, those that are nowhere else, out of reach.

// inCopyDir is a mail folder in the second copy.
func (e *upkeepEnv) inCopyDir(p string) string {
	return filepath.Join(e.dir, "a", filepath.FromSlash(p))
}

// checkCopyNow does what „Kopie jetzt prüfen“ does.
func (e *upkeepEnv) checkCopyNow() CopyCheckStatus {
	e.t.Helper()
	if err := e.CheckCopy(); err != nil {
		e.t.Fatal(err)
	}
	e.Idle()
	return e.status().Copy.Check
}

func aside(t *testing.T, folder string) []string {
	t.Helper()
	m, err := filepath.Glob(filepath.Join(folder, "*.frueher-*"))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

const day = 24 * time.Hour

// The case the owner judges the work by: damaged on purpose in the copy, found in time, replaced from the backup.
func TestDamagedInTheCopyIsReplaced(t *testing.T) {
	e := newUpkeep(t)
	bad, gone, part, good := e.save("INBOX", "kaputt@x", "Kaputt", true), e.save("INBOX", "weg@x", "Weg", true), e.save("INBOX", "teil@x", "Teil", true), e.save("INBOX", "gut@x", "Gut", true)
	e.SetCopyDir(e.dir)
	e.Idle()
	if c := e.status().Copy.Check; c.Every != EveryMonth || c.FinishedAt == "" || c.Due || c.Mails != 4 || c.NextAt == "" || len(c.Findings) != 0 {
		t.Fatalf("first round: %+v", c)
	}
	backup, second := tree(t, e.root), tree(t, filepath.Join(e.dir, "a"))
	dst := e.eml(filepath.Join(e.dir, "a"), bad)
	damage(t, dst)
	broken := read(t, dst)
	os.RemoveAll(e.inCopyDir(gone))
	os.Remove(strings.TrimSuffix(e.eml(filepath.Join(e.dir, "a"), part), ".eml") + ".md")

	e.later = 25 * day // not due yet
	if c := e.runNow(false).Copy.Check; c.Repaired != 0 || read(t, dst) != broken {
		t.Fatalf("checked too early: %+v", c)
	}
	e.later = 32 * day
	st := e.runNow(false)
	if c := st.Copy.Check; c.Repaired != 3 || len(c.Findings) != 0 || c.Due || len(st.Check.Findings) != 0 {
		t.Errorf("a month later: %+v, backup %+v", c, st.Check.Findings)
	}
	m := aside(t, e.inCopyDir(bad))
	if len(m) != 1 || read(t, m[0]) != broken {
		t.Fatalf("damaged version: %v", m)
	}
	os.Remove(m[0])
	sameTree(t, "the copy", tree(t, filepath.Join(e.dir, "a")), second)
	sameTree(t, "the backup", tree(t, e.root), backup)
	e.eml(filepath.Join(e.dir, "a"), good)
	if c := e.checkCopyNow(); c.Repaired != 0 || len(c.Findings) != 0 {
		t.Errorf("next round: %+v", c)
	}
}

func TestCheckEveryIsKept(t *testing.T) {
	e := newUpkeep(t)
	p := e.save("INBOX", "eins@x", "Eins", true)
	e.SetCopyDir(e.dir)
	e.Idle()
	if err := e.SetCheckEvery("nie"); err == nil {
		t.Error("an unknown period")
	}
	set := func(every string) {
		t.Helper()
		if err := e.SetCheckEvery(every); err != nil {
			t.Fatal(err)
		}
		e.Idle()
	}
	set(EveryQuarter)
	e.fresh() // the program starts anew
	if c := e.status().Copy.Check; c.Every != EveryQuarter {
		t.Errorf("after a restart: %+v", c)
	}
	damage(t, e.eml(filepath.Join(e.dir, "a"), p))
	e.later = 80 * day
	if c := e.runNow(false).Copy.Check; c.Repaired != 0 {
		t.Errorf("after 80 days: %+v", c)
	}
	if set(EveryWeek); e.status().Copy.Check.Repaired != 1 { // due at once with the shorter period
		t.Errorf("weekly: %+v", e.status().Copy.Check)
	}
	other := filepath.Join(e.home, "Andere")
	if err := e.SetCopyDir(other); err != nil {
		t.Fatal(err)
	}
	e.Idle()
	if c := e.status().Copy.Check; c.Every != EveryWeek || c.Mails != 1 || c.Repaired != 0 || c.FinishedAt == "" {
		t.Errorf("another folder: %+v", c)
	}
}

// Mails that are only in the copy: damaged, missing, out of reach.
func TestCheckOfMailsOnlyInTheCopy(t *testing.T) {
	e, neu, alt := newCold(t)
	gone, uralt := e.saveFrom("Archiv", "weg@x", 300), e.saveFrom("Archiv", "uralt@x", 900)
	e.keep(3)
	if c := e.status().Copy; c.Cold != 3 || c.Check.FinishedAt == "" {
		t.Fatalf("status: %+v", c)
	}
	state := jsonx.NewObject()
	state.Set("deletedBefore", ymd(time.Now().AddDate(-2, 0, 0)))
	if err := writeState(e.data, "a", state); err != nil {
		t.Fatal(err)
	}
	if err := writeGone(DeletedFileFor(e.data, "a"), []goneLine{{Key: "weg@x", Folder: "Archiv"}}); err != nil { // by the deletion period
		t.Fatal(err)
	}
	before := e.status().Copy.Check.FinishedAt
	damage(t, e.eml(filepath.Join(e.dir, "a"), alt))
	damage(t, e.eml(filepath.Join(e.dir, "a"), uralt))
	os.RemoveAll(e.inCopyDir(gone))

	// Out of reach when the round is due: no finding, it is made up for later
	away := e.dir + "-weg"
	if err := os.Rename(e.dir, away); err != nil {
		t.Fatal(err)
	}
	e.later = 40 * day
	if c := e.runNow(false).Copy.Check; len(c.Findings) != 0 || !c.Due || c.FinishedAt != before {
		t.Errorf("out of reach: %+v", c)
	}
	e.reach = nil
	if err := e.CheckCopy(); err == nil || !strings.Contains(err.Error(), "nicht erreichbar") {
		t.Errorf("asked for while out of reach: %v", err)
	}
	if err := os.Rename(away, e.dir); err != nil {
		t.Fatal(err)
	}
	e.reach = nil
	st := e.runNow(false)
	c := st.Copy.Check
	got := map[string]Finding{}
	for _, f := range c.Findings {
		got[f.Path] = f
	}
	for p, want := range map[string]struct {
		kind   string
		server bool
	}{alt: {KindDamaged, true}, gone: {KindMissing, false}, uralt: {KindDamaged, false}} {
		if f := got[p]; f.Kind != want.kind || !f.Only || f.Server != want.server {
			t.Errorf("%s: %+v", p, f)
		}
	}
	if len(got) != 3 || c.Repaired != 0 || c.Due || c.FinishedAt <= before || c.Mails != 4 || len(st.Check.Findings) != 0 {
		t.Errorf("found: %+v, backup %+v", c, st.Check.Findings)
	}
	if len(aside(t, e.inCopyDir(alt))) != 0 || e.isHere(gone) {
		t.Error("something was changed although there is no intact version")
	}

	// Right again by hand: off the list the day after, without a whole round
	damage(t, e.eml(filepath.Join(e.dir, "a"), uralt)) // the same byte: back as it was
	e.later += day
	if c := e.runNow(false).Copy.Check; len(c.Findings) != 2 {
		t.Errorf("repaired by hand: %+v", c.Findings)
	}
	_ = neu
}

func (e *upkeepEnv) acceptCopy(p string) error {
	e.t.Helper()
	a, err := e.PrepareCopyAccept("a", p)
	if err != nil {
		return err
	}
	if err = a.Apply(); err == nil {
		e.Idle()
	}
	return err
}

func TestLettingGoOfWhatIsLost(t *testing.T) {
	e, neu, alt := newCold(t)
	pic := e.saveFrom("Archiv", "bild@x", 300)
	e.keep(3)
	dst := e.eml(filepath.Join(e.dir, "a"), alt)
	damage(t, dst)
	broken := read(t, dst)
	md := strings.TrimSuffix(e.eml(filepath.Join(e.dir, "a"), pic), ".eml") + ".md"
	os.Remove(md)
	if c := e.checkCopyNow(); len(c.Findings) != 2 {
		t.Fatalf("found: %+v", c.Findings)
	}
	if err := e.acceptCopy(neu); err == nil {
		t.Error("a mail that is not on the list")
	}
	away := e.dir + "-weg"
	if err := os.Rename(e.dir, away); err != nil {
		t.Fatal(err)
	}
	e.reach = nil
	if err := e.acceptCopy(alt); err == nil || !strings.Contains(err.Error(), "nichts geändert") || len(e.status().Copy.Check.Findings) != 2 {
		t.Errorf("out of reach: %v", err)
	}
	e.Idle()
	if err := os.Rename(away, e.dir); err != nil {
		t.Fatal(err)
	}
	e.reach = nil
	for _, p := range []string{alt, pic} {
		if err := e.acceptCopy(p); err != nil {
			t.Fatal(err)
		}
	}
	st := e.checkCopyNow()
	if c := e.status().Copy; len(st.Findings) != 0 || c.Cold != 1 || c.Lost != 0 || c.Error != "" || c.Pending != 0 || c.Behind() {
		t.Errorf("status: %+v", c)
	}
	if read(t, dst) != broken {
		t.Error("the damaged file is gone")
	}
	// The mail with its .eml intact stays, also after a restart; the lost one is saved again when the server still has it
	e.fresh()
	eml := pic + "/" + filepath.Base(e.eml(filepath.Join(e.dir, "a"), pic))
	if f, cold, err := e.ColdFile("a", eml); err != nil || !cold || !exists(f) {
		t.Errorf("without its .md: %q %v %v", f, cold, err)
	}
	again := e.saveFrom("Archiv", "alt@x", 200) // the name of the folder has the second of this test in it
	if !e.isHere(again) {
		t.Errorf("not saved again: %q", again)
	}
	if st := e.runNow(false); st.Copy.Error != "" || st.Copy.Cold != 2 || e.eml(filepath.Join(e.dir, "a"), again) == "" || len(st.Copy.Check.Findings) != 0 {
		t.Errorf("in the copy again: %+v", st.Copy)
	}
}

// Damaged in both places: one finding, on the list of the backup. Once the backup has it again, the copy gets it too.
func TestDamagedInBothPlaces(t *testing.T) {
	e := newUpkeep(t)
	p := e.save("INBOX", "eins@x", "Eins", true)
	e.SetCopyDir(e.dir)
	e.Idle()
	src, dst := e.eml(e.root, p), e.eml(filepath.Join(e.dir, "a"), p)
	intact := read(t, src)
	damage(t, src)
	damage(t, dst)
	c := e.checkCopyNow()
	if f := one(t, e.status()); f.Path != p || f.Copy != "" || len(c.Findings) != 0 || c.Repaired != 0 {
		t.Errorf("found: %+v, copy %+v", f, c)
	}
	if len(aside(t, filepath.Dir(dst))) != 0 {
		t.Error("the copy was changed")
	}
	os.WriteFile(src, []byte(intact), 0o644)
	e.later = day
	if st := e.runNow(false); len(st.Check.Findings) != 0 || len(st.Copy.Check.Findings) != 0 || read(t, dst) != intact {
		t.Errorf("backup intact again: %+v", st)
	}
}

func TestCopyCannotBeWritten(t *testing.T) {
	e := newUpkeep(t)
	p := e.save("INBOX", "eins@x", "Eins", true)
	e.SetCopyDir(e.dir)
	e.Idle()
	dst := e.eml(filepath.Join(e.dir, "a"), p)
	damage(t, dst)
	write(t, filepath.Join(dst+".mt-tmp", "x"), "im Weg")
	c := e.checkCopyNow()
	if len(c.Findings) != 1 || c.Findings[0].Only || !strings.Contains(c.Findings[0].Error, "gescheitert") || len(e.status().Check.Findings) != 0 {
		t.Fatalf("found: %+v", c.Findings)
	}
	if err := e.acceptCopy(p); err == nil {
		t.Error("let go of a mail the backup has")
	}
	os.RemoveAll(dst + ".mt-tmp")
	e.later = day
	if c := e.runNow(false).Copy.Check; len(c.Findings) != 0 || read(t, dst) != read(t, e.eml(e.root, p)) {
		t.Errorf("the day after: %+v", c)
	}
}

// Gone from the backup with the owner's consent: the copy has the only version. Saved again elsewhere: it does not.
func TestCheckOfMailsGoneFromTheBackup(t *testing.T) {
	e := newUpkeep(t)
	p, q := e.save("INBOX", "eins@x", "Eins", true), e.save("INBOX", "zwei@x", "Zwei", true)
	e.SetCopyDir(e.dir)
	e.Idle()
	for _, x := range []string{p, q} {
		os.RemoveAll(filepath.Join(e.root, filepath.FromSlash(x)))
	}
	e.runNow(true)
	for _, x := range []string{p, q} {
		if err := e.Accept("a", x); err != nil {
			t.Fatal(err)
		}
	}
	e.Idle()
	for _, x := range []string{p, q} {
		damage(t, e.eml(filepath.Join(e.dir, "a"), x))
	}
	if c := e.checkCopyNow(); len(c.Findings) != 2 || !c.Findings[0].Only {
		t.Errorf("found: %+v", c.Findings)
	}
	e.save("Archiv", "zwei@x", "Zwei", true)
	if c := e.runNow(false).Copy.Check; len(c.Findings) != 1 || c.Findings[0].Path != p {
		t.Errorf("one saved again: %+v", c.Findings)
	}
	if err := e.acceptCopy(p); err != nil || len(e.checkCopyNow().Findings) != 0 {
		t.Errorf("let go: %v", err)
	}
	if len(contents(t, e.dir)) != 3 {
		t.Error("something was deleted in the copy")
	}
}

// The load is spread: a portion each time, on where it was, also after a restart; a backup is never held up.
func TestCopyCheckGoesOnInPortions(t *testing.T) {
	e := newUpkeep(t)
	const n = 4*copyCheckBlock + 30
	for i := range n {
		write(t, filepath.Join(e.root, "INBOX", fmt.Sprintf("m%03d", i), "m.eml"), fmt.Sprintf("Message-ID: <m%d@x>\r\nSubject: %d\r\n\r\nText\r\n", i, i))
	}
	write(t, IndexFileFor(e.data, "a"), "")
	e.portion = 0 // one block each time
	e.SetCopyDir(e.dir)
	e.Idle()
	if c := e.status().Copy.Check; !c.Due || c.FinishedAt != "" {
		t.Fatalf("after the first portion: %+v", c)
	}
	damage(t, e.eml(filepath.Join(e.dir, "a"), "INBOX/m000")) // done already in this round
	damage(t, e.eml(filepath.Join(e.dir, "a"), "INBOX/m429"))
	for i := range 3 {
		if i == 1 {
			e.fresh()
			e.portion = 0
		}
		if c := e.runNow(false).Copy.Check; !c.Due || c.Repaired != 0 {
			t.Fatalf("portion %d: %+v", i+2, c)
		}
	}
	if c := e.runNow(false).Copy.Check; c.Due || c.Mails != n || c.Repaired != 1 || c.FinishedAt == "" {
		t.Fatalf("last portion: %+v", c)
	}

	// Asked for by the owner: in one go, however often a backup comes in between
	if err := e.CheckCopy(); err != nil {
		t.Fatal(err)
	}
	for range 5 {
		time.Sleep(10 * time.Millisecond)
		e.Pause()
		if err := os.Rename(filepath.Join(e.root, "INBOX"), filepath.Join(e.root, "X")); err != nil { // nobody holds a file open
			t.Fatal(err)
		}
		os.Rename(filepath.Join(e.root, "X"), filepath.Join(e.root, "INBOX"))
		e.Resume()
	}
	e.Idle()
	if c := e.status().Copy.Check; c.Due || c.Repaired != 1 || len(c.Findings) != 0 {
		t.Errorf("asked for: %+v", c)
	}
}

// A new round is open, however shortly after the last one it begins, and also when the clock was set back in between.
func TestRoundRightAfterTheLast(t *testing.T) {
	end := time.Now()
	for _, now := range []time.Time{end, end.Add(300 * time.Microsecond), end.Add(-time.Hour)} {
		f := copyCheckFile{checkFile: checkFile{StartedAt: iso(end), FinishedAt: iso(end)}}
		if f.begin(now); !f.open() || !f.dueNow(EveryMonth, now) {
			t.Errorf("%v after the last: %+v", now.Sub(end), f)
		}
	}
}

// stopWhen is a run that is stopped as soon as the condition holds.
type stopWhen struct {
	context.Context
	cond func() bool
}

func (c stopWhen) Err() error {
	if c.cond() {
		return context.Canceled
	}
	return nil
}

// A backup may come in between at any moment of a repair: the mail still counts, and once only.
func TestRepairedCountsOverInterruptions(t *testing.T) {
	for name, asides := range map[string]int{"after the first of two files": 1, "after the last file": 2} {
		t.Run(name, func(t *testing.T) {
			e := newUpkeep(t)
			p := e.save("INBOX", "eins@x", "Eins", true)
			e.save("INBOX", "zwei@x", "Zwei", true)
			e.SetCopyDir(e.dir)
			e.Idle()
			eml := e.eml(filepath.Join(e.dir, "a"), p)
			md := strings.TrimSuffix(eml, ".eml") + ".md"
			damage(t, eml)
			damage(t, md)
			names := []string{"a"}
			e.askCopyCheck(e.data, names)
			e.checkCopies(stopWhen{context.Background(), func() bool {
				return len(aside(t, filepath.Dir(eml))) == asides && exists(eml) && exists(md)
			}}, e.data, names, true)
			if c := e.status().Copy.Check; !c.Due || len(aside(t, filepath.Dir(eml))) != asides {
				t.Fatalf("not interrupted there: %+v", c)
			}
			e.fresh() // the program may even have been ended
			if c := e.runNow(false).Copy.Check; c.Due || c.Repaired != 1 || len(c.Findings) != 0 {
				t.Errorf("gone on: %+v", c)
			}
			if c := e.checkCopyNow(); c.Repaired != 0 {
				t.Errorf("counted again in the next round: %+v", c)
			}
		})
	}
}
