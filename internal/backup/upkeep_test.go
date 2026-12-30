package backup

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mail-tools/internal/accounts"
	"mail-tools/internal/home"
)

// Records of the files, file check and second copy.

type upkeepEnv struct {
	*Upkeep
	t               *testing.T
	home, data, dir string        // dir: the second copy
	root            string        // account folder „a“ in the backup
	later           time.Duration // the clock is this much ahead
	mailboxes       []accounts.Account
}

func newUpkeep(t *testing.T) *upkeepEnv {
	t.Parallel()
	h := t.TempDir()
	e := &upkeepEnv{t: t, home: h, data: filepath.Join(h, "MAIL"), dir: filepath.Join(h, "Kopie")}
	e.root = filepath.Join(e.data, "a")
	e.fresh()
	t.Cleanup(func() { e.Pause(); e.Idle() })
	return e
}

// fresh starts the program anew.
func (e *upkeepEnv) fresh() {
	if e.Upkeep != nil {
		e.Pause()
		e.Idle()
	}
	e.Upkeep = NewUpkeep(UpkeepConfig{DataDir: func() (home.DataDir, error) { return home.DataDir{Path: e.data}, nil },
		Accounts: func() ([]accounts.Account, error) { return e.mailboxes, nil },
		CopyFile: filepath.Join(e.home, "copy.json"), Now: func() time.Time { return time.Now().Add(e.later) }})
}

// save backs up a mail the way a run does. recorded: with the state of its files.
func (e *upkeepEnv) save(mailbox, id, subject string, recorded bool) string {
	e.t.Helper()
	x := open(e.t, IndexFileFor(e.data, "a"), e.root)
	o := SaveOptions{Index: x}
	if recorded {
		l := &StateLog{File: StatesFileFor(e.data, "a")}
		defer l.Close()
		o.States = l
	}
	if s := SaveIfNotExist(context.Background(), testMail(e.t, mailOpts{id: id, subject: subject, mailbox: mailbox}), e.root, o); s != Saved {
		e.t.Fatalf("%s: %q", id, s)
	}
	en, _ := x.Get(id)
	return en.Path
}

func (e *upkeepEnv) runNow(check bool) *UpkeepStatus {
	e.t.Helper()
	e.Kick(check)
	e.Idle()
	return e.status()
}

func (e *upkeepEnv) status() *UpkeepStatus {
	e.t.Helper()
	st, err := e.Status()
	if err != nil {
		e.t.Fatal(err)
	}
	return st
}

func (e *upkeepEnv) eml(root, path string) string {
	e.t.Helper()
	f := firstEml(filepath.Join(root, filepath.FromSlash(path)))
	if f == "" {
		e.t.Fatalf("no mail in %s", path)
	}
	return f
}

func read(t *testing.T, file string) string {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// contents: every version of every mail under dir, however it is called.
func contents(t *testing.T, dir string) map[string]int {
	t.Helper()
	out := map[string]int{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() && strings.Contains(d.Name(), ".eml") {
			out[read(t, p)]++
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// damage writes other bytes of the same length and leaves the time as it was, as a failing drive does.
func damage(t *testing.T, file string) {
	t.Helper()
	fi, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	b := []byte(read(t, file))
	b[len(b)-3] ^= 0x20
	os.WriteFile(file, b, 0o644)
	os.Chtimes(file, fi.ModTime(), fi.ModTime())
}

func one(t *testing.T, st *UpkeepStatus) Finding {
	t.Helper()
	if len(st.Check.Findings) != 1 {
		t.Fatalf("findings: %+v", st.Check.Findings)
	}
	return st.Check.Findings[0]
}

// The case the owner judges the work by: damaged on purpose, found, intact in the copy.
func TestDamagedFileIsFoundAndIntactInCopy(t *testing.T) {
	e := newUpkeep(t)
	old := e.save("INBOX", "alt@x", "Alter Bestand", false) // from before there were records
	neu := e.save("INBOX", "neu@x", "Neue Mail", true)
	if err := e.SetCopyDir(e.dir); err != nil {
		t.Fatal(err)
	}
	e.Idle()
	st := e.status()
	if st.Copy.Mails != 2 || st.Copy.Pending != 0 || st.Copy.Behind() || st.Copy.CompleteAt == "" || len(st.Check.Findings) != 0 || st.Check.Mails != 2 {
		t.Fatalf("after the first run: %+v", st)
	}
	for _, p := range []string{old, neu} {
		t.Run(p[:5], func(t *testing.T) {
			src, dst := e.eml(e.root, p), e.eml(filepath.Join(e.dir, "a"), p)
			intact := read(t, src)
			damage(t, src)
			f := one(t, e.runNow(true))
			if f.Path != p || f.Kind != KindDamaged || len(f.Files) != 1 || !isEml(f.Files[0]) || f.Subject == "" {
				t.Errorf("finding: %+v", f)
			}
			if f.Copy != filepath.Dir(dst) {
				t.Errorf("intact version: %q, want %q", f.Copy, filepath.Dir(dst))
			}
			if read(t, dst) != intact {
				t.Error("the copy lost the intact version")
			}
			// Repaired by hand: the list forgets it without a complete check
			os.WriteFile(src, []byte(intact), 0o644)
			if st := e.runNow(false); len(st.Check.Findings) != 0 {
				t.Errorf("still on the list: %+v", st.Check.Findings)
			}
		})
	}
}

func TestDamagedBeforeCopyIsHeldBack(t *testing.T) {
	e := newUpkeep(t)
	good, bad := e.save("INBOX", "gut@x", "Gut", true), e.save("INBOX", "kaputt@x", "Kaputt", true)
	src := e.eml(e.root, bad)
	intact := read(t, src)
	damage(t, src)
	e.SetCopyDir(e.dir)
	e.Idle()
	st := e.status()
	if f := one(t, st); f.Path != bad || f.Kind != KindDamaged {
		t.Errorf("finding: %+v", f)
	}
	if st.Copy.Held != 1 || st.Copy.Pending != 0 || st.Copy.Mails != 1 || st.Copy.Behind() {
		t.Errorf("copy: %+v", st.Copy)
	}
	e.eml(filepath.Join(e.dir, "a"), good)
	if firstEml(filepath.Join(e.dir, "a", filepath.FromSlash(bad))) != "" {
		t.Error("a damaged file went into the copy")
	}
	os.WriteFile(src, []byte(intact), 0o644)
	if st = e.runNow(true); st.Copy.Held != 0 || st.Copy.Mails != 2 || len(st.Check.Findings) != 0 {
		t.Errorf("after the repair: %+v", st)
	}
}

func TestKindsOfFindings(t *testing.T) {
	e := newUpkeep(t)
	paths := map[string]string{}
	for _, id := range []string{"weg", "geaendert", "leer", "ordner", "gut"} {
		paths[id] = e.save("INBOX", id+"@x", id, true)
	}
	e.runNow(false)
	os.Remove(e.eml(e.root, paths["weg"]))
	os.RemoveAll(filepath.Join(e.root, filepath.FromSlash(paths["ordner"])))
	os.WriteFile(e.eml(e.root, paths["leer"]), nil, 0o644)
	src := e.eml(e.root, paths["geaendert"])
	os.WriteFile(src, []byte(read(t, src)+"von Hand ergänzt\r\n"), 0o644)
	later := time.Now().Add(time.Hour)
	os.Chtimes(src, later, later)

	// Not due yet: nothing is checked by itself. A week later it is.
	if st := e.runNow(false); len(st.Check.Findings) != 0 {
		t.Fatalf("checked too early: %+v", st.Check)
	}
	e.later = CheckEvery + time.Hour
	st := e.runNow(false)
	got := map[string]string{}
	for _, f := range st.Check.Findings {
		got[f.Path] = f.Kind
	}
	for id, kind := range map[string]string{"weg": KindMissing, "ordner": KindMissing, "leer": KindDamaged, "geaendert": KindChanged, "gut": ""} {
		if got[paths[id]] != kind {
			t.Errorf("%s: %q, want %q", id, got[paths[id]], kind)
		}
	}

	// Accept: only what the owner named
	if err := e.Accept("a", paths["gut"]); err == nil {
		t.Error("accepted a mail that is not on the list")
	}
	for _, id := range []string{"geaendert", "ordner"} {
		if err := e.Accept("a", paths[id]); err != nil {
			t.Errorf("%s: %v", id, err)
		}
	}
	e.Idle()
	if st = e.runNow(true); len(st.Check.Findings) != 2 {
		t.Errorf("after accepting: %+v", st.Check.Findings)
	}
}

// An accepted change goes into the copy, beside the version of before.
func TestCopySetsFormerVersionAside(t *testing.T) {
	e := newUpkeep(t)
	p := e.save("INBOX", "eins@x", "Eins", true)
	e.SetCopyDir(e.dir)
	e.Idle()
	src := e.eml(e.root, p)
	before := read(t, src)
	os.WriteFile(src, []byte(before+"neu\r\n"), 0o644)
	one(t, e.runNow(true))
	if n := contents(t, e.dir); len(n) != 1 || n[before] != 1 {
		t.Fatalf("an unconfirmed change reached the copy: %v", n)
	}
	if err := e.Accept("a", p); err != nil {
		t.Fatal(err)
	}
	e.Idle()
	if n := contents(t, e.dir); len(n) != 2 || n[before] != 1 || n[before+"neu\r\n"] != 1 {
		t.Errorf("versions in the copy: %v", n)
	}
	// Accepted as gone: stays in the copy
	os.RemoveAll(filepath.Dir(src))
	one(t, e.runNow(true))
	if err := e.Accept("a", p); err != nil {
		t.Fatal(err)
	}
	e.Idle()
	if n := contents(t, e.dir); len(n) != 2 {
		t.Errorf("deleted in the copy: %v", n)
	}
}

func TestReSortingMovesInTheCopyToo(t *testing.T) {
	e := newUpkeep(t)
	var paths []string
	for i := range 3 {
		paths = append(paths, e.save("INBOX", fmt.Sprintf("m%d@x", i), fmt.Sprintf("Rechnung %d", i), true))
	}
	e.SetCopyDir(e.dir)
	e.Idle()
	before := contents(t, e.dir)
	rs := compile(t, `{"rules": [{"id": "rechnung", "folder": "dev", "when": {"subject": "Rechnung"}}]}`)
	e.Pause()
	plan, err := PlanAccount(context.Background(), PlanOptions{DataDir: e.data, Account: "a", Rules: rs})
	if err != nil {
		t.Fatal(err)
	}
	write(t, RestoredFileFor(e.data, "a"), `{"key":"k","runId":"r","folder":"f"}`+"\n")
	run := isoNow()
	res, err := ApplyAccount(context.Background(), e.data, plan, run, nil)
	if err != nil || res.Moved != 3 {
		t.Fatalf("moved: %+v %v", res, err)
	}
	damage(t, e.eml(e.root, plan.Items[0].ToMailbox+"/"+filepath.Base(plan.Items[0].Rel))) // and one is damaged at the same time
	e.Resume()
	e.Idle()
	same := func(what string) {
		t.Helper()
		after := contents(t, e.dir)
		if len(after) != len(before) {
			t.Errorf("%s: %d different mails in the copy, want %d", what, len(after), len(before))
		}
		for c, n := range before {
			if after[c] != n {
				t.Errorf("%s: a mail is there %d times, want %d", what, after[c], n)
			}
		}
	}
	same("re-sorted")
	for _, f := range []func(string, string) string{IndexFileFor, SortmapFileFor, SortlogFileFor, RestoredFileFor} {
		if want, got := read(t, f(e.data, "a")), read(t, f(e.dir, "a")); got != want {
			t.Errorf("%s in the copy: %q, want %q", filepath.Base(f(e.dir, "a")), got, want)
		}
	}
	for _, it := range plan.Items {
		e.eml(filepath.Join(e.dir, "a"), it.ToMailbox+"/"+filepath.Base(it.Rel))
	}
	if st := e.runNow(true); one(t, st).Copy == "" || st.Copy.Pending != 0 {
		t.Errorf("status: %+v", st)
	}

	e.Pause()
	if u, err := UndoResort(context.Background(), e.data, "a", run); err != nil || u.Restored != 3 {
		t.Fatalf("undo: %+v %v", u, err)
	}
	e.Resume()
	e.Idle()
	same("undone")
	for _, p := range paths {
		e.eml(filepath.Join(e.dir, "a"), p)
	}
}

// A finding goes with its mail when re-sorting or its undo moves it: right path, right place in the second copy. Only a
// mail that is fine again, or was fetched again, leaves the list.
func TestFindingFollowsReSorting(t *testing.T) {
	e := newUpkeep(t)
	bad, gone, good := e.save("INBOX", "kaputt@x", "Rechnung 1", true), e.save("INBOX", "weg@x", "Rechnung 2", true), e.save("INBOX", "gut@x", "Rechnung 3", true)
	e.SetCopyDir(e.dir)
	e.Idle()
	intact := read(t, e.eml(e.root, bad))
	damage(t, e.eml(e.root, bad))
	os.Remove(strings.TrimSuffix(e.eml(e.root, gone), ".eml") + ".md")
	since := map[string]string{}
	for _, f := range e.runNow(true).Check.Findings {
		since[filepath.Base(f.Path)] = f.FoundAt
	}
	rs := compile(t, `{"rules": [{"id": "rechnung", "folder": "dev", "when": {"subject": "Rechnung"}}]}`)
	resort := func() (string, string) {
		t.Helper()
		plan, err := PlanAccount(context.Background(), PlanOptions{DataDir: e.data, Account: "a", Rules: rs})
		if err != nil {
			t.Fatal(err)
		}
		run := isoNow()
		if res, err := ApplyAccount(context.Background(), e.data, plan, run, nil); err != nil || res.Moved != 3 {
			t.Fatalf("moved: %+v %v", res, err)
		}
		return run, plan.Items[0].ToMailbox
	}
	undo := func(run string) {
		t.Helper()
		if u, err := UndoResort(context.Background(), e.data, "a", run); err != nil || u.Restored != 3 {
			t.Fatalf("undo: %+v %v", u, err)
		}
	}
	// listed: both are on the list in this folder, and the copy has them in that one
	listed := func(what, mailbox, inCopy string) {
		t.Helper()
		e.Idle()
		got := map[string]Finding{}
		for _, f := range e.status().Check.Findings {
			got[f.Path] = f
		}
		if len(got) != 2 {
			t.Fatalf("%s: %+v", what, got)
		}
		for p, kind := range map[string]string{bad: KindDamaged, gone: KindMissing} {
			name := filepath.Base(p)
			f := got[mailbox+"/"+name]
			if want := filepath.Join(e.dir, "a", filepath.FromSlash(inCopy), name); f.Kind != kind || f.Copy != want || f.FoundAt != since[name] {
				t.Errorf("%s: %s: %+v, want %s in %s", what, name, f, kind, want)
			}
			if firstEml(f.Copy) == "" {
				t.Errorf("%s: no mail in %s", what, f.Copy)
			}
		}
	}
	listed("checked", "INBOX", "INBOX")

	e.Pause()
	run, to := resort()
	e.Resume()
	listed("re-sorted", to, to)
	e.Pause()
	undo(run)
	e.Resume()
	listed("undone", "INBOX", "INBOX")

	// Moved three times before the upkeep gets to it, while the copy is away
	away := e.dir + "-weg"
	if err := os.Rename(e.dir, away); err != nil {
		t.Fatal(err)
	}
	e.Pause()
	run, _ = resort()
	undo(run)
	run, _ = resort()
	e.Resume()
	e.Idle()
	if f := e.status().Check.Findings; len(f) != 2 || path.Dir(f[0].Path) != to || path.Dir(f[1].Path) != to {
		t.Errorf("copy out of reach: %+v", f)
	}
	if err := os.Rename(away, e.dir); err != nil {
		t.Fatal(err)
	}
	e.runNow(false)
	listed("copy back again", to, to)

	// A complete check comes first, before the list is looked at
	e.Pause()
	undo(run)
	e.Kick(true)
	e.Resume()
	listed("undone and checked", "INBOX", "INBOX")

	// Fine at the new place, or fetched again: off the list
	e.Pause()
	resort()
	os.WriteFile(e.eml(e.root, to+"/"+filepath.Base(bad)), []byte(intact), 0o644)
	os.RemoveAll(filepath.Join(e.root, filepath.FromSlash(to), filepath.Base(gone)))
	e.save("Archiv", "weg@x", "Rechnung 2", true)
	e.Resume()
	e.Idle()
	if st := e.status(); len(st.Check.Findings) != 0 {
		t.Errorf("still on the list: %+v", st.Check.Findings)
	}
	e.eml(e.root, to+"/"+filepath.Base(good))
}

func TestCopyOutOfReach(t *testing.T) {
	e := newUpkeep(t)
	e.save("INBOX", "eins@x", "Eins", true)
	e.SetCopyDir(e.dir)
	e.Idle()
	away := e.dir + "-weg"
	if err := os.Rename(e.dir, away); err != nil {
		t.Fatal(err)
	}
	if st := e.runNow(false); st.Copy.Behind() { // nothing new: the copy still has everything
		t.Errorf("behind without new mails: %+v", st.Copy)
	}
	time.Sleep(5 * time.Millisecond)
	e.save("INBOX", "zwei@x", "Zwei", true)
	st := e.runNow(false)
	if !st.Copy.Behind() || st.Copy.Pending != 1 || !strings.Contains(st.Copy.Error, "nicht erreichbar") || exists(e.dir) {
		t.Errorf("out of reach: %+v", st.Copy)
	}
	// Another drive under the same name: nothing is written there
	os.Mkdir(e.dir, 0o755)
	if st = e.runNow(false); !strings.Contains(st.Copy.Error, copyMarker) || !st.Copy.Behind() {
		t.Errorf("foreign folder: %+v", st.Copy)
	}
	if l, _ := os.ReadDir(e.dir); len(l) != 0 {
		t.Errorf("written into a foreign folder: %v", l)
	}
	os.Remove(e.dir)
	if err := os.Rename(away, e.dir); err != nil {
		t.Fatal(err)
	}
	e.fresh() // also after a restart
	if st = e.runNow(false); st.Copy.Behind() || st.Copy.Error != "" || st.Copy.Mails != 2 || len(contents(t, e.dir)) != 2 {
		t.Errorf("back again: %+v", st.Copy)
	}
}

// A copy made by hand before, partly with other content: equal files are taken over, others set aside.
func TestCopyIntoFilledFolder(t *testing.T) {
	e := newUpkeep(t)
	a, b := e.save("INBOX", "a@x", "A", true), e.save("INBOX", "b@x", "B", true)
	for _, p := range []string{a, b} {
		src := e.eml(e.root, p)
		write(t, filepath.Join(e.dir, "a", filepath.FromSlash(p), filepath.Base(src)), read(t, src))
	}
	dst := e.eml(filepath.Join(e.dir, "a"), b)
	os.WriteFile(dst, []byte("etwas anderes"), 0o644)
	e.SetCopyDir(e.dir)
	e.Idle()
	n := contents(t, e.dir)
	if len(n) != 3 || n["etwas anderes"] != 1 || read(t, dst) != read(t, e.eml(e.root, b)) {
		t.Errorf("contents: %v", n)
	}
}

func TestCopyFolderChoice(t *testing.T) {
	e := newUpkeep(t)
	e.save("INBOX", "a@x", "A", true)
	for dir, text := range map[string]string{
		"Kopie":                         "ganzen Pfad",
		e.data:                          "außerhalb des Backups",
		filepath.Join(e.data, "Kopie"):  "außerhalb des Backups",
		e.home:                          "außerhalb des Backups",
		filepath.Join(e.dir, "x", "yz"): "nicht erreichbar",
	} {
		if err := e.SetCopyDir(dir); err == nil || !strings.Contains(err.Error(), text) {
			t.Errorf("%s: %v", dir, err)
		}
	}
	if err := e.SetCopyDir(` "` + e.dir + `" `); err != nil {
		t.Fatal(err)
	}
	e.Idle()
	if err := e.SetCopyDir(""); err != nil {
		t.Fatal(err)
	}
	e.Idle()
	if st := e.status(); st.Copy.Dir != "" || st.Copy.Behind() || len(contents(t, e.dir)) != 1 {
		t.Errorf("switched off: %+v", st.Copy)
	}
}

// A folder moved by hand is the same mail; one the backup fetched again is not missing.
func TestMovedByHandAndFetchedAgain(t *testing.T) {
	e := newUpkeep(t)
	p := e.save("INBOX", "a@x", "A", true)
	q := e.save("INBOX", "b@x", "B", true)
	e.runNow(false)
	os.MkdirAll(filepath.Join(e.root, "Eigenes"), 0o755)
	to := filepath.Join(e.root, "Eigenes", filepath.Base(p))
	if err := os.Rename(filepath.Join(e.root, filepath.FromSlash(p)), to); err != nil {
		t.Fatal(err)
	}
	if st := e.runNow(true); len(st.Check.Findings) != 0 || st.Check.Mails != 2 {
		t.Errorf("moved: %+v", st.Check)
	}
	damage(t, firstEml(to))
	if f := one(t, e.runNow(true)); f.Path != "Eigenes/"+filepath.Base(p) {
		t.Errorf("damaged after the move: %+v", f)
	}
	os.RemoveAll(filepath.Dir(to))
	os.RemoveAll(filepath.Join(e.root, filepath.FromSlash(q)))
	if st := e.runNow(true); len(st.Check.Findings) != 2 {
		t.Errorf("gone: %+v", st.Check.Findings)
	}
	e.save("Archiv", "a@x", "A", true)
	e.save("Archiv", "b@x", "B", true)
	if st := e.runNow(false); len(st.Check.Findings) != 0 {
		t.Errorf("fetched again: %+v", st.Check.Findings)
	}
}

func TestPauseAndResume(t *testing.T) {
	e := newUpkeep(t)
	const n = 230
	for i := range n {
		write(t, filepath.Join(e.root, "INBOX", fmt.Sprintf("m%03d", i), "m.eml"), fmt.Sprintf("Message-ID: <m%d@x>\r\nSubject: %d\r\n\r\nText\r\n", i, i))
	}
	write(t, IndexFileFor(e.data, "a"), "")
	e.SetCopyDir(e.dir)
	for range 8 { // interrupted again and again, it still finishes
		time.Sleep(15 * time.Millisecond)
		e.Pause()
		if r, err := os.OpenFile(filepath.Join(e.root, "INBOX"), os.O_RDONLY, 0); err == nil {
			r.Close()
		}
		if err := os.Rename(filepath.Join(e.root, "INBOX"), filepath.Join(e.root, "X")); err != nil { // nobody holds a file open
			t.Fatal(err)
		}
		os.Rename(filepath.Join(e.root, "X"), filepath.Join(e.root, "INBOX"))
		e.Resume()
	}
	e.Idle()
	st := e.status()
	if st.Check.Mails != n || len(st.Check.Findings) != 0 || st.Copy.Mails != n || st.Copy.Pending != 0 || len(contents(t, e.dir)) != n {
		t.Errorf("status: %+v", st)
	}
	damage(t, e.eml(e.root, "INBOX/m229"))
	e.Kick(true)
	e.Pause()
	e.fresh() // asked for, stopped, and the program restarted
	e.Kick(false)
	e.Idle()
	if st := e.status(); len(st.Check.Findings) > 1 {
		t.Errorf("findings: %+v", st.Check.Findings)
	}
	one(t, e.runNow(true))
}

func TestStatesFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "a_files.jsonl")
	l := &StateLog{File: file}
	l.Saved(MailState{Path: "INBOX/Ä & B", ID: "1", Files: []FileState{{"x.eml", 3, "aa", 5}}})
	l.Saved(MailState{Path: "INBOX/C", ID: "2"})
	l.Moved("INBOX/Ä & B", "Ziel/Ä & B")
	l.Gone("INBOX/C")
	l.Close()
	f, _ := os.OpenFile(file, os.O_APPEND|os.O_WRONLY, 0o644)
	f.WriteString(`{"path":"halb`)
	f.Close()
	l.Saved(MailState{Path: "INBOX/D", ID: "3"})
	l.Moved("Ziel/Ä & B", "INBOX/C") // the place of another
	l.Moved("INBOX/C", "Ziel/Ä & B")
	l.Moved("INBOX/E", "Ziel/E") // never recorded
	l.Close()
	s, err := LoadStates(file)
	if err != nil || s.Size() != 2 {
		t.Fatalf("%v %+v", err, s.All())
	}
	if m, ok := s.Get("Ziel/Ä & B"); !ok || m.ID != "1" || m.eml() != "x.eml" || m.movedAt == "" {
		t.Errorf("moved: %+v", m)
	}
	for from, want := range map[string]string{"INBOX/Ä & B": "Ziel/Ä & B", "Ziel/Ä & B": "Ziel/Ä & B", "INBOX/C": "Ziel/Ä & B", "INBOX/E": "Ziel/E", "x": "x"} {
		if got := s.Now(from); got != want {
			t.Errorf("%s is now %s, want %s", from, got, want)
		}
	}
}
