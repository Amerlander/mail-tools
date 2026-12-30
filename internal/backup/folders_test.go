package backup

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/emersion/go-imap/v2"

	"mail-tools/internal/home"
	"mail-tools/internal/imapx/imaptest"
	"mail-tools/internal/jsonx"
	"mail-tools/internal/rules"
	"mail-tools/internal/rules/rulestest"
	"mail-tools/internal/sorter"
)

var (
	dots  = sorter.Layout{Delimiter: "."}
	below = sorter.Layout{Delimiter: ".", BelowInbox: true} // „INBOX.“ as a namespace
	slash = sorter.Layout{Delimiter: "/"}
)

func TestFolderPath(t *testing.T) {
	for _, c := range []struct {
		l         sorter.Layout
		mailbox   string
		in, marke string
	}{
		{slash, "INBOX", "INBOX", ""},
		{slash, "INBOX/Projekte", "INBOX/Projekte", ""},
		{slash, "6 Benachrichtigungen/Dev & Code", "6 Benachrichtigungen/Dev & Code", ""},
		{slash, "Version 1.2", "Version 1.2", "a dot is part of a name"},
		{slash, "[Gmail]/Alle Nachrichten", "[Gmail]/Alle Nachrichten", ""},
		{slash, "Was?/Wo: hier", "Was_/Wo_ hier", "made safe"},
		{slash, "../fremd", "", "leads out"},
		{slash, "", "Undefined", ""},
		{sorter.Layout{}, "A/B", "A/B", "not known"},
		{dots, "Projekte.Alpha", "Projekte/Alpha", ""},
		{dots, "INBOX.Projekte", "INBOX/Projekte", "a real subfolder"},
		{dots, "Rein/Raus", "Rein_Raus", "a slash in a name"},
		{below, "INBOX", "INBOX", ""},
		{below, "INBOX.Projekte.Alpha", "Projekte/Alpha", ""},
		{below, "INBOX.INBOX.Alt", "INBOX/Alt", "only the first level"},
		{sorter.Layout{Delimiter: "/", BelowInbox: true}, "INBOX/Projekte", "Projekte", ""},
	} {
		if got := FolderPath(c.l, c.mailbox); got != c.in {
			t.Errorf("%+v %q: %q, want %q (%s)", c.l, c.mailbox, got, c.in, c.marke)
		}
	}
}

func TestLayoutOfTheServer(t *testing.T) {
	at := func(delim rune, folders ...string) sorter.Layout {
		var l []*imap.ListData
		for _, f := range folders {
			l = append(l, &imap.ListData{Mailbox: f, Delim: delim})
		}
		return layoutOf(l)
	}
	eq(t, at('.', "INBOX", "INBOX.Sent", "INBOX.Projekte.Alpha"), below)
	eq(t, at('.', "INBOX", "INBOX.Projekte", "Sent"), dots)
	eq(t, at('.', "INBOX"), dots)
	eq(t, at('/', "INBOX", "INBOX/Projekte", "Sent"), slash)
	eq(t, at('/', "Archiv", "INBOX"), slash)
}

// Which other paths a folder may have had, also after the server changed how it writes them.
func TestFormerNames(t *testing.T) {
	want := func(f folderNames, former map[string]string) {
		t.Helper()
		if !maps.Equal(f.Former, former) {
			t.Errorf("former %v, want %v", f.Former, former)
		}
	}
	var none folderNames
	want(none.learn(slash, []string{"INBOX", "A/B", "Version 1.2", "INBOX/C"}), map[string]string{})
	want(none.learn(dots, []string{"INBOX", "INBOX.C", "A.B"}), map[string]string{"INBOX.C": "INBOX/C", "A.B": "A/B"})
	f := none.learn(below, []string{"INBOX", "INBOX.C"})
	want(f, map[string]string{"INBOX.C": "C"})
	// The first folder beside the inbox: it was no namespace. And back again
	g := f.learn(dots, []string{"INBOX", "INBOX.C", "D"})
	want(g, map[string]string{"INBOX.C": "INBOX/C", "C": "INBOX/C"})
	want(g.learn(below, []string{"INBOX", "INBOX.C"}), map[string]string{"INBOX.C": "C", "INBOX/C": "C"})
	// … but not if there is another one of that name by now
	want(f.learn(dots, []string{"INBOX", "INBOX.C", "C"}), map[string]string{"INBOX.C": "INBOX/C"})
	// Another server, with "/": what was known of the old paths stays
	want(f.learn(slash, []string{"INBOX", "C", "D"}), map[string]string{"INBOX.C": "C"})
}

func (e *restoreEnv) root() string { return filepath.Join(e.dir, restoreAccount) }

// here: how many mails lie in which folder of the backup
func (e *restoreEnv) here() string {
	e.Helper()
	var out []string
	for _, f := range must(RestoreFolders(e.dir, restoreAccount)) {
		out = append(out, fmt.Sprintf("%s %d", f.Folder, f.N))
	}
	return strings.Join(out, ", ")
}

// where: the folder the index names for a mail, which has to be there
func (e *restoreEnv) where(id string) string {
	e.Helper()
	x := open(e, IndexFileFor(e.dir, restoreAccount), e.root())
	en, ok := x.Get(id)
	if !ok || firstEml(x.Abs(en)) == "" {
		e.Errorf("%s: index %+v, but no mail there", id, en)
	}
	return path.Dir(en.Path)
}

func mailOf(id string) string {
	return rawMail(id, "Anna <anna@a.de>", "Mail "+id, "Mon, 5 Oct 2026 10:00:00 +0200")
}

// asBefore puts a mail into the backup as earlier versions did, in a folder of exactly this name.
func (e *restoreEnv) asBefore(folder, id string) {
	e.Helper()
	l := &StateLog{File: StatesFileFor(e.dir, restoreAccount)}
	defer l.Close()
	x := open(e, IndexFileFor(e.dir, restoreAccount), e.root())
	m := testMail(e.T, mailOpts{id: id, subject: "Mail " + id, mailbox: folder})
	if s := SaveIfNotExist(context.Background(), m, e.root(), SaveOptions{Index: x, States: l}); s != Saved {
		e.Fatalf("%s: %q", id, s)
	}
}

// ranBefore moves mails in the backup as a run of an earlier version did.
func (e *restoreEnv) ranBefore(runID, to string, follows bool, ids ...string) {
	e.Helper()
	x := open(e, IndexFileFor(e.dir, restoreAccount), e.root())
	p := &ResortPlan{Account: restoreAccount, SourceDirs: []string{}}
	for _, id := range ids {
		en, _ := x.Get(id)
		rule := "regel"
		p.Items = append(p.Items, ResortItem{Rel: en.Path, Key: id, Origin: path.Dir(en.Path), Rule: &rule, ToMailbox: to})
	}
	if r := must(ApplyAccount(context.Background(), e.dir, p, runID, nil)); r.Moved != len(ids) {
		e.Fatalf("%s: %+v", runID, r)
	}
	if follows {
		f := SortlogFileFor(e.dir, restoreAccount)
		write(e.T, f, strings.ReplaceAll(read(e.T, f), `{"runId":"`+runID+`",`, `{"runId":"`+runID+`","follows":true,`))
	}
}

func newDots(t *testing.T, folders ...string) *restoreEnv {
	e := &restoreEnv{T: t, srv: imaptest.Start(t, imaptest.Options{Delim: '.'}), dir: t.TempDir(), state: t.TempDir()}
	for _, f := range folders {
		e.srv.Create(t, f)
	}
	return e
}

// A backup of an earlier version in which folders are twice has each of them once after the next run, with as many mails, and one more run
// moves nothing. Index, records, second copy and earlier runs go along.
func TestFoldersBroughtTogether(t *testing.T) {
	e := newDots(t, "INBOX.Projekte.Alpha", "INBOX.Papierkorb", "INBOX.Lesen")
	e.asBefore("INBOX", "ein@x")
	e.asBefore("INBOX.Projekte.Alpha", "a1@x")
	e.asBefore("INBOX.Projekte.Alpha", "a2@x")
	e.asBefore("INBOX.Projekte.Alpha", "a3@x")
	e.asBefore("Projekte/Alpha", "b1@x")
	e.asBefore("INBOX.Weg", "w@x")             // gone from the server, but the log of the moves knows it
	e.asBefore("INBOX.Von Hand", "h@x")        // nobody names it
	e.asBefore("6 Notizen/Version 1.2", "v@x") // a dot in a name
	e.asBefore("INBOX.Papierkorb", "p@x")
	e.ranBefore("lauf-1", "INBOX.Projekte.Alpha", true, "ein@x")
	e.ranBefore("lauf-2", "Lesen", false, "a3@x")
	// the same mail in both, and one so old that it has no .eml
	twice := filepath.Join(e.root(), "Projekte", "Alpha", filepath.Base(filepath.Dir(emlUnter(t, filepath.Join(e.root(), "INBOX.Projekte.Alpha"))[0])))
	if err := os.CopyFS(twice, os.DirFS(filepath.Dir(emlUnter(t, filepath.Join(e.root(), "INBOX.Projekte.Alpha"))[0]))); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(e.root(), "INBOX.Projekte.Alpha", "2015-01-01_alt a b", "alt.md"), "# Alt")
	write(t, filepath.Join(e.state, "moves.jsonl"), `{"runId":"1","account":"konto","source":"INBOX","dest":"INBOX.Weg","rule":"r","messageId":"<w@x>"}`+"\n")
	log := serverLog{t, e.state, restoreAccount}
	log.moved("lauf-1", "INBOX", "INBOX.Projekte.Alpha", "ein@x")
	eq(t, e.here(), "6 Notizen/Version 1.2 1, INBOX.Papierkorb 1, INBOX.Projekte.Alpha 3, INBOX.Von Hand 1, INBOX.Weg 1, Lesen 1, Projekte/Alpha 2")
	mails, all := contents(t, e.root()), len(jsonl(t, IndexFileFor(e.dir, restoreAccount)))

	// The second copy has everything as it was
	u := NewUpkeep(UpkeepConfig{DataDir: func() (home.DataDir, error) { return home.DataDir{Path: e.dir}, nil }, CopyFile: filepath.Join(t.TempDir(), "copy.json")})
	t.Cleanup(func() { u.Pause(); u.Idle() })
	copyDir := t.TempDir()
	if err := u.SetCopyDir(filepath.Join(copyDir, "Kopie")); err != nil {
		t.Fatal(err)
	}
	u.Idle()

	e.srv.Add(t, "INBOX.Projekte.Alpha", mailOf("neu@x"))
	e.srv.Add(t, "INBOX.Projekte.Alpha", mailOf("a1@x"))
	e.counts(e.again(), 2, 2, 0, 0)
	const after = "6 Notizen/Version 1.2 1, INBOX.Von Hand 1, Lesen 1, Papierkorb 1, Projekte/Alpha 6, Weg 1"
	eq(t, e.here(), after)
	now := contents(t, e.root())
	for text := range now {
		if strings.Contains(text, "neu@x") {
			delete(now, text)
		}
	}
	if !maps.Equal(now, mails) {
		t.Errorf("%d mails, before %d", len(now), len(mails))
	}
	for id, want := range map[string]string{"ein@x": "Projekte/Alpha", "a1@x": "Projekte/Alpha", "a3@x": "Lesen", "b1@x": "Projekte/Alpha", "neu@x": "Projekte/Alpha",
		"w@x": "Weg", "h@x": "INBOX.Von Hand", "p@x": "Papierkorb"} {
		eq(t, e.where(id), want)
	}
	if exists(filepath.Join(e.root(), "INBOX.Projekte.Alpha")) || exists(filepath.Join(e.root(), "INBOX.Weg")) {
		t.Error("an empty folder is left")
	}
	if n := len(jsonl(t, IndexFileFor(e.dir, restoreAccount))); n != all+6 { // five moved, one new
		t.Errorf("index: %d lines, before %d", n, all)
	}
	if runs := must(ListResortRuns(e.dir, []string{restoreAccount}, 10)); len(runs) != 1 || runs[0].RunID != "lauf-2" {
		t.Errorf("runs: %+v", runs)
	}
	// A mail kept in both folders cannot be told apart by the records, all others move in the copy
	u.Kick(true)
	u.Idle()
	if st := must(u.Status()); len(st.Check.Findings) != 0 || st.Copy.Pending != 0 || st.Copy.Error != "" {
		t.Errorf("check and copy: %+v %+v", st.Check, st.Copy)
	}
	for _, id := range []string{"a2@x", "w@x", "p@x"} {
		en, _ := open(t, IndexFileFor(e.dir, restoreAccount), e.root()).Get(id)
		if firstEml(filepath.Join(copyDir, "Kopie", restoreAccount, filepath.FromSlash(en.Path))) == "" {
			t.Errorf("not in the copy: %s", en.Path)
		}
	}
	if !exists(FoldersFileFor(filepath.Join(copyDir, "Kopie"), restoreAccount)) {
		t.Error("the copy does not know the names")
	}

	quiet := func() {
		t.Helper()
		before, log := e.here(), read(t, SortlogFileFor(e.dir, restoreAccount))
		e.counts(e.again(), 2, 2, 0, 0)
		eq(t, e.here(), before)
		eq(t, read(t, SortlogFileFor(e.dir, restoreAccount)), log)
	}
	quiet()

	// Runs from before go back, one whose folder is called otherwise now and one that came from there
	log.undone("lauf-1", nil, "ein@x")
	if r, err := (Follow{DataDir: e.dir, StateDir: e.state, Account: restoreAccount}).Run(); err != nil || r.Undone["lauf-1"] != (FollowCount{Moved: 1}) {
		t.Errorf("followed run: %+v %v", r, err)
	}
	eq(t, e.where("ein@x"), "INBOX")
	if r, err := UndoResort(t.Context(), e.dir, restoreAccount, "lauf-2"); err != nil || r.Restored != 1 {
		t.Errorf("re-sorting: %+v %v", r, err)
	}
	eq(t, e.where("a3@x"), "Projekte/Alpha")
	eq(t, e.here(), "6 Notizen/Version 1.2 1, INBOX 1, INBOX.Von Hand 1, Papierkorb 1, Projekte/Alpha 6, Weg 1")
	quiet()
}

// Backup, re-sorting and a followed run have one path for a folder, whatever the server puts between the levels.
func TestOnePathWhateverTheDelimiter(t *testing.T) {
	src := rules.Source{FS: fstest.MapFS{
		rules.FoldersFile:     {Data: rulestest.FoldersFile},
		"common/10-test.json": {Data: []byte(`{"rules":[{"id":"gh","folder":"dev","when":{"from":"anna@a.de"}}]}`)},
	}}
	for _, c := range []struct {
		delim         rune
		prefix, other string // other: a folder of the same account
		in            string // where the backup keeps Kunden/Nord
	}{
		{'.', "INBOX.", "INBOX.Gesendet", "Kunden/Nord"},
		{'.', "", "Gesendet", "Kunden/Nord"},
		{'.', "INBOX.", "Gesendet", "INBOX/Kunden/Nord"},
		{'/', "", "Gesendet", "Kunden/Nord"},
		{'/', "INBOX/", "Gesendet", "INBOX/Kunden/Nord"},
	} {
		d := string(c.delim)
		chosen := c.prefix + "Kunden" + d + "Nord"
		t.Run(chosen+" "+c.other, func(t *testing.T) {
			e := &restoreEnv{T: t, srv: imaptest.Start(t, imaptest.Options{Delim: c.delim}), dir: t.TempDir(), state: t.TempDir()}
			e.srv.Create(t, chosen)
			e.srv.Create(t, c.other)
			e.srv.Add(t, "INBOX", mailOf("resort@x"))
			e.srv.Add(t, "INBOX", mailOf("follow@x"))
			e.srv.Add(t, "INBOX", mailOf("hand@x"))
			e.srv.Add(t, chosen, mailOf("saved@x"))
			e.backup("")
			eq(t, e.where("saved@x"), c.in)

			log := serverLog{t, e.state, restoreAccount}
			log.moved(run1, "INBOX", chosen, "follow@x", "saved@x")
			log.moved(run2, "INBOX", chosen, "hand@x")
			r1, err := Follow{DataDir: e.dir, StateDir: e.state, Account: restoreAccount}.Run()
			if err != nil || r1.FollowCount != (FollowCount{Moved: 2}) { // saved@x is there already
				t.Fatalf("follow: %+v %v", r1, err)
			}
			eq(t, e.where("follow@x"), c.in)
			eq(t, e.where("hand@x"), c.in)

			r := Rules{Source: src, FolderPaths: map[string]*jsonx.Object{restoreAccount: jsonx.NewObject().Set("dev", chosen)}, DataDir: e.dir}
			q, err := r.Plan(t.Context(), PlanOptions{DataDir: e.dir, StateDir: e.state, Account: restoreAccount, Sorted: true})
			if err != nil || len(q.Items) != 1 || q.Items[0].ToMailbox != c.in {
				t.Fatalf("re-sorting: %+v %v", q, err)
			}
			must(ApplyAccount(t.Context(), e.dir, q, "nach", nil))
			eq(t, e.where("resort@x"), c.in)
			before := e.here()
			e.byHand("INBOX", chosen, "follow@x", "hand@x", "resort@x") // on the server too, and the backup sees them in the same folder
			e.follows(0)
			eq(t, e.here(), before)
		})
	}
}

// A folder the account sorts from and that is no longer called as before: its mails are found, and go back to the present one.
func TestResortFromARenamedSource(t *testing.T) {
	e := newDots(t, "INBOX.Eingang.Alt")
	e.asBefore("INBOX.Eingang.Alt", "a@x")
	e.asBefore("INBOX.Eingang.Alt", "b@x")
	e.ranBefore("lauf", "Lesen", false, "a@x")
	e.backup("")
	eq(t, e.here(), "Eingang/Alt 1, Lesen 1")
	p, err := PlanAccount(t.Context(), PlanOptions{DataDir: e.dir, Account: restoreAccount, Standard: "INBOX.Eingang.Alt"})
	if err != nil || p.Considered != 2 || len(p.Items) != 1 || p.Items[0].ToMailbox != "Eingang/Alt" || !slices.Contains(p.SourceDirs, "Eingang/Alt") {
		t.Fatalf("%+v %v", p, err)
	}
	must(ApplyAccount(t.Context(), e.dir, p, "zurueck", nil))
	eq(t, e.here(), "Eingang/Alt 2")
}

// Between moving a mail and writing it down the program ended: nothing is saved twice.
func TestBroughtTogetherAfterACrash(t *testing.T) {
	e := newDots(t, "INBOX.Alpha")
	e.asBefore("INBOX.Alpha", "a@x")
	mail := filepath.Dir(emlUnter(t, e.root())[0])
	if err := os.Mkdir(filepath.Join(e.root(), "Alpha"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(mail, filepath.Join(e.root(), "Alpha", filepath.Base(mail))); err != nil {
		t.Fatal(err)
	}
	e.srv.Add(t, "INBOX.Alpha", mailOf("a@x"))
	e.counts(e.again(), 1, 1, 0, 0)
	eq(t, e.here(), "Alpha 1")
	eq(t, e.where("a@x"), "Alpha")
	if s := must(LoadStates(StatesFileFor(e.dir, restoreAccount))); s.Size() != 1 || path.Dir(s.All()[0].Path) != "Alpha" {
		t.Errorf("records: %+v", s.All())
	}
}

// A mail that is only in the second copy keeps its folder there, and comes back into the present one.
func TestColdMailsKeepTheirFormerFolder(t *testing.T) {
	e := newUpkeep(t)
	e.saveFrom("INBOX.Alpha", "neu@x", 1)
	alt := e.saveFrom("INBOX.Alpha", "alt@x", 200)
	if err := e.SetCopyDir(e.dir); err != nil {
		t.Fatal(err)
	}
	e.Idle()
	if st := e.keep(3); st.Copy.Cold != 1 || e.isHere(alt) {
		t.Fatalf("%+v", st.Copy)
	}
	together := func() {
		t.Helper()
		x := open(t, IndexFileFor(e.data, "a"), e.root)
		cold := must(loadCold(e.data, "a"))
		if err := x.AdoptCold(cold); err != nil {
			t.Fatal(err)
		}
		l := &StateLog{File: StatesFileFor(e.data, "a")}
		defer l.Close()
		j := &joining{dataDir: e.data, account: "a", root: e.root, index: x, states: l, cold: cold}
		if err := j.run(t.Context(), list(&imap.ListData{Mailbox: "INBOX", Delim: '.'}, &imap.ListData{Mailbox: "INBOX.Alpha", Delim: '.'})); err != nil {
			t.Fatal(err)
		}
	}
	at := func(id string) string {
		en, _ := open(t, IndexFileFor(e.data, "a"), e.root).Get(id)
		return path.Dir(en.Path)
	}
	together()
	eq(t, at("neu@x"), "Alpha")
	eq(t, at("alt@x"), "INBOX.Alpha")
	if st := e.keep(12); st.Copy.Cold != 0 || !e.isHere(alt) {
		t.Fatalf("back: %+v", st.Copy)
	}
	together()
	eq(t, at("alt@x"), "Alpha")
	if exists(filepath.Join(e.root, "INBOX.Alpha")) {
		t.Error("the former folder is left")
	}
}

// The folder the server marks for drafts, and the trash by its name, are recognised under their path in the backup.
func TestDraftsAndTrashBelowTheInbox(t *testing.T) {
	e := newDots(t, "INBOX.Gesendet", "INBOX.Papierkorb")
	e.srv.CreateMarked(t, "INBOX.Brouillons", imap.MailboxAttrDrafts)
	e.asBefore("INBOX.Brouillons", "alt@x")
	e.srv.Add(t, "INBOX.Brouillons", ofDraft(draftDate, "Entwurf"))
	e.srv.Add(t, "INBOX.Papierkorb", ofDraft(draftDate, "Verworfen"))
	e.backup("")
	eq(t, e.here(), "Brouillons 2, Papierkorb 1")
	e.srv.Add(t, "INBOX.Gesendet", ofDraft(sentDate, "Gesendet"))
	e.backup("")
	eq(t, e.here(), "Brouillons 2, Gesendet 1, Papierkorb 1")
	eq(t, e.inIndex(), "Gesendet")

	// Of the sent mail the server only has the draft: it is missing there. The draft itself is not
	c := e.client()
	defer c.Logout()
	must(c.DeleteByUID(t.Context(), "INBOX.Gesendet", []uint32{1}))
	must(c.DeleteByUID(t.Context(), "INBOX.Papierkorb", []uint32{1}))
	a := must(CheckAccount(t.Context(), CheckOptions{DataDir: e.dir, Connect: e.connect}, restoreAccount, ""))
	missing := map[string]int{}
	for _, f := range a.Folders {
		if f.Aside != (f.Folder == "Papierkorb") {
			t.Errorf("%s: aside %v", f.Folder, f.Aside)
		}
		if !f.Aside {
			missing[f.Folder] = f.Missing
		}
	}
	if want := map[string]int{"Brouillons": 1, "Gesendet": 1}; !maps.Equal(missing, want) { // alt@x is not on the server
		t.Errorf("missing: %v, want %v", missing, want)
	}
}

// MailboxOf leads back to the folder it came from, or says that the server cannot write it.
func TestMailboxOf(t *testing.T) {
	below, plain := sorter.Layout{Delimiter: ".", BelowInbox: true}, sorter.Layout{}
	for _, c := range []struct {
		layout       sorter.Layout
		folder, want string
	}{
		{below, "INBOX", "INBOX"},
		{below, "Einkauf/2026", "INBOX.Einkauf.2026"},
		{below, "Dr. Holt", ""},
		{sorter.Layout{Delimiter: "."}, "Einkauf/2026", "Einkauf.2026"},
		{plain, "Dr. Holt/2026", "Dr. Holt/2026"},
	} {
		got := MailboxOf(c.layout, c.folder)
		if got != c.want || got != "" && FolderPath(c.layout, got) != c.folder {
			t.Errorf("%+v %q: %q, want %q", c.layout, c.folder, got, c.want)
		}
	}
}
