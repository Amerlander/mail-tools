package backup

import (
	"archive/zip"
	"context"
	"encoding/base64"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"mail-tools/internal/mailparse"
)

// The text of a mail for Obsidian, its attachments as files, and the mails saved before.

type part struct{ head, body string }

func file(name, body string) part {
	return part{"Content-Type: application/octet-stream\r\nContent-Disposition: attachment; filename*=UTF-8''" + name, body}
}

func withParts(id, subject, text string, parts ...part) *Message {
	b := "Message-ID: <" + id + ">\r\nFrom: \"Nina: Blum\" <nina@x.example>\r\nTo: Juna <juna@y.example>, team@y.example\r\nCc: Bo <bo@y.example>\r\n" +
		"Subject: " + subject + "\r\nDate: Tue, 2 Jan 2024 10:11:12 +0100\r\nMIME-Version: 1.0\r\nContent-Type: multipart/related; boundary=b\r\n\r\n" +
		"--b\r\nContent-Type: text/html\r\n\r\n" + text + "\r\n"
	for _, p := range parts {
		b += "--b\r\n" + p.head + "\r\nContent-Transfer-Encoding: base64\r\n\r\n" + base64.StdEncoding.EncodeToString([]byte(p.body)) + "\r\n"
	}
	src := []byte(b + "--b--\r\n")
	return &Message{Source: src, Mail: must(mailparse.Parse(src, mailparse.Options{})), Mailbox: Mailbox{Path: "INBOX", Name: "INBOX"}, UID: 1}
}

func invoice(id string) *Message {
	return withParts(id, `Rechnung "März": 50 %`, "<p>Hallo <b>Juna</b></p>", file("Rechnung%20M%C3%A4rz%20(1).pdf", "eins"), file("rechnung%20m%C3%A4rz%20(1).PDF", "zwei"), file("a%2Fb%23c.txt", "drei"))
}

// put saves a mail as a run does. legacy: as an earlier version left it, with the old head, a ZIP and no attachments beside it.
func (e *upkeepEnv) put(msg *Message, recorded, legacy bool) string {
	e.t.Helper()
	x := open(e.t, IndexFileFor(e.data, "a"), e.root)
	o := SaveOptions{Index: x}
	if recorded && !legacy {
		o.States = &StateLog{File: StatesFileFor(e.data, "a")}
		defer o.States.Close()
	}
	if s := SaveIfNotExist(context.Background(), msg, e.root, o); s != Saved {
		e.t.Fatalf("%q", s)
	}
	if !legacy {
		return msg.SavedAt
	}
	folder := filepath.Join(e.root, filepath.FromSlash(msg.SavedAt))
	os.RemoveAll(filepath.Join(folder, attachDir))
	base := filepath.Join(folder, path.Base(msg.SavedAt))
	write(e.t, base+".md", legacyHead(msg.Mail, msg.Mailbox.Name)+mailBody(context.Background(), msg.Mail, folder, nil)+"\n![](./assets/1.png)")
	write(e.t, filepath.Join(folder, "assets", "1.png"), "PNG")
	f := must(os.Create(base + ".zip"))
	defer f.Close()
	z := zip.NewWriter(f)
	for _, a := range msg.Mail.Attachments {
		if a.Filename != "" {
			must(must(z.Create(sanitizeFilename(a.Filename))).Write(a.Content))
		}
	}
	z.Close()
	for i, ext := range []string{".md", ".eml"} {
		at := time.Now().Add(time.Duration(i)*time.Second - time.Hour).Truncate(time.Second)
		os.Chtimes(base+ext, at, at)
	}
	if recorded {
		l := &StateLog{File: StatesFileFor(e.data, "a")}
		defer l.Close()
		m := must(mailStateOf(folder, msg.SavedAt, NormalizeMessageID(msg.Mail.MessageID)))
		if err := l.Saved(m); err != nil {
			e.t.Fatal(err)
		}
	}
	return msg.SavedAt
}

func (e *upkeepEnv) file(p, ext string) string {
	return filepath.Join(e.root, filepath.FromSlash(p), path.Base(p)+ext)
}

func (e *upkeepEnv) state(p string) MailState {
	e.t.Helper()
	m, ok := must(LoadStates(StatesFileFor(e.data, "a"))).Get(p)
	if !ok {
		e.t.Fatalf("no record of %s", p)
	}
	return m
}

// edit writes into a text the way Obsidian does.
func edit(t *testing.T, file, add string) string {
	t.Helper()
	s, later := read(t, file)+add, must(os.Stat(file)).ModTime().Add(2*time.Minute)
	write(t, file, s)
	os.Chtimes(file, later, later)
	return s
}

const invoiceHead = `---
subject: "Rechnung \"März\": 50 %"
from: "Nina: Blum <nina@x.example>"
to:
  - "Juna <juna@y.example>"
  - "team@y.example"
cc:
  - "Bo <bo@y.example>"
date: 2024-01-02T10:11:12
folder: "INBOX"
account: "a"
---

**Attachments:** [Rechnung März (1).pdf](./attachments/Rechnung%20März%20%281%29.pdf), [rechnung märz (1) 2.PDF](./attachments/rechnung%20märz%20%281%29%202.PDF), [a_b_c.txt](./attachments/a_b_c.txt)

`

func wantHead(m *mailparse.Mail) string { // the time is that of this computer
	return strings.Replace(invoiceHead, "2024-01-02T10:11:12", m.Date.In(time.Local).Format("2006-01-02T15:04:05"), 1)
}

func TestTextForObsidian(t *testing.T) {
	e := newUpkeep(t)
	msg := invoice("eins@x")
	p := e.put(msg, true, false)
	eq(t, read(t, e.file(p, ".md")), wantHead(msg.Mail)+"Hallo **Juna**")
	for name, want := range map[string]string{"Rechnung März (1).pdf": "eins", "rechnung märz (1) 2.PDF": "zwei", "a_b_c.txt": "drei"} {
		eq(t, read(t, filepath.Join(e.root, filepath.FromSlash(p), "attachments", name)), want)
	}
	if exists(e.file(p, ".zip")) {
		t.Error("a ZIP beside the files")
	}
	before := tree(t, e.root)
	if st := e.runNow(true); len(st.Check.Findings) != 0 {
		t.Errorf("%+v", st.Check.Findings)
	}
	sameTree(t, "written anew", tree(t, e.root), before)
}

func TestAttachmentNames(t *testing.T) {
	for in, want := range map[string]string{
		"Bericht.pdf": "Bericht.pdf", `C:\tmp\x.pdf`: "C__tmp_x.pdf", "../../x": "_._.._x", ".htaccess": "_htaccess", "con.txt": "_con.txt", "COM1": "_COM1", "x. . ": "x",
		"  ": "attachment", "a|b[1].pdf": "a_b_1_.pdf", "\u202egpj.exe": "gpj.exe", "Gro\u0308\u00dfe.txt": "Gr\u00f6\u00dfe.txt", "zwei\r\nZeilen.txt": "zwei__Zeilen.txt",
		strings.Repeat("ä", 200) + ".pdf": strings.Repeat("ä", 76) + ".pdf",
	} {
		if got := attachmentName(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

// What runs something stays in the ZIP, an image shown in the text gets no link, and a forwarded mail without a name is a file too, but no mail of the backup.
func TestWhatStaysPacked(t *testing.T) {
	e := newUpkeep(t)
	p := e.put(withParts("eins@x", "Alles", `<p>Logo <img src="cid:logo"></p>`, file("setup.exe", "MZ"), file("plan.pdf", "PDF"),
		part{"Content-Type: image/png; name=logo.png\r\nContent-ID: <logo>\r\nContent-Disposition: inline; filename=logo.png", "PNG"},
		part{"Content-Type: message/rfc822\r\nContent-Disposition: attachment", "Message-ID: <innen@x>\r\nSubject: innen\r\n\r\nx"}), true, false)
	name := strings.ReplaceAll(path.Base(p), " ", "%20")
	md := read(t, e.file(p, ".md"))
	if want := "**Attachments:** [setup.exe (ZIP)](./" + name + ".zip), [plan.pdf](./attachments/plan.pdf), [attachment.eml](./attachments/attachment.eml)\n"; !strings.Contains(md, want) {
		t.Errorf("%s\nwant %s", md, want)
	}
	z := must(zip.OpenReader(e.file(p, ".zip")))
	defer z.Close()
	if len(z.File) != 1 || z.File[0].Name != "setup.exe" || exists(filepath.Join(e.root, filepath.FromSlash(p), "attachments", "setup.exe")) {
		t.Errorf("ZIP: %v", z.File)
	}
	// Neither the check nor a new index takes the attached mail for one of the backup, not even once the .eml of the mail is gone
	os.Remove(e.file(p, ".eml"))
	if f := one(t, e.runNow(true)); f.Path != p || f.Kind != KindMissing || !slices.Equal(f.Files, []string{path.Base(p) + ".eml"}) {
		t.Errorf("%+v", f)
	}
	os.Remove(IndexFileFor(e.data, "a"))
	if x := open(t, IndexFileFor(e.data, "a"), e.root); x.Size() != 0 {
		t.Errorf("index: %v", x.Keys())
	}
}

func TestOldMailsGetTheNewForm(t *testing.T) {
	for name, recorded := range map[string]bool{"recorded": true, "from before there were records": false} {
		t.Run(name, func(t *testing.T) { oldMailsGetTheNewForm(t, recorded) })
	}
}

func oldMailsGetTheNewForm(t *testing.T, recorded bool) {
	e := newUpkeep(t)
	msg := invoice("eins@x")
	p := e.put(msg, recorded, true)
	plain := e.put(testMail(t, mailOpts{id: "zwei@x", subject: "Ohne Anhang"}), recorded, true)
	eml, fi := read(t, e.file(p, ".eml")), must(os.Stat(e.file(p, ".eml")))
	e.SetCopyDir(e.dir)
	e.Idle()
	if st := e.status(); len(st.Check.Findings) != 0 || st.Copy.Pending != 0 || st.Copy.Held != 0 {
		t.Fatalf("%+v", st)
	}
	// Head new, text as it was, with the image loaded back then
	eq(t, read(t, e.file(p, ".md")), wantHead(msg.Mail)+"Hallo **Juna**\n![](./assets/1.png)")
	if md := read(t, e.file(plain, ".md")); !strings.HasPrefix(md, "---\nsubject: \"Ohne Anhang\"\n") || strings.Contains(md, "Email Metadata") || strings.Contains(md, "Attachments") || !strings.Contains(md, "\n---\n\nHallo") {
		t.Errorf("without attachments: %s", md)
	}
	eq(t, read(t, filepath.Join(e.root, filepath.FromSlash(p), "attachments", "Rechnung März (1).pdf")), "eins")
	if now := must(os.Stat(e.file(p, ".eml"))); read(t, e.file(p, ".eml")) != eml || !now.ModTime().Equal(fi.ModTime()) {
		t.Error("the .eml was touched")
	}
	if exists(e.file(p, ".zip")) {
		t.Error("the ZIP is still there")
	}
	sameTree(t, "copy", tree(t, filepath.Join(e.dir, "a")), tree(t, e.root))
	before := tree(t, e.root)
	e.fresh()
	if st := e.runNow(true); len(st.Check.Findings) != 0 {
		t.Errorf("%+v", st.Check.Findings)
	}
	sameTree(t, "a second time", tree(t, e.root), before)
}

// A copy that was made before: the old text and the ZIP go there too, nothing piles up.
func TestNewFormReachesTheCopy(t *testing.T) {
	e := newUpkeep(t)
	p := e.put(invoice("eins@x"), true, true)
	e.textPortion = -1 // one mail at a time
	e.put(testMail(t, mailOpts{id: "zwei@x", subject: "Ohne Anhang"}), true, true)
	if err := os.CopyFS(filepath.Join(e.dir, "a"), os.DirFS(e.root)); err != nil {
		t.Fatal(err)
	}
	write(t, StatesFileFor(e.dir, "a"), read(t, StatesFileFor(e.data, "a")))
	at := e.state(p).At
	e.SetCopyDir(e.dir)
	e.Idle()
	words := func(dir string) map[string]string { // the times of the files copied by hand are others
		out := tree(t, dir)
		for p, s := range out {
			_, out[p], _ = strings.Cut(s, "\n")
		}
		return out
	}
	sameTree(t, "copy", words(filepath.Join(e.dir, "a")), words(e.root))
	if m := e.state(p); m.Form != textForm || m.since() != at || exists(e.file(p, ".zip")) {
		t.Errorf("%+v", m)
	}
}

func TestOwnTextIsNoDamage(t *testing.T) {
	e := newUpkeep(t)
	old, neu := e.put(invoice("alt@x"), true, true), e.put(invoice("neu@x"), true, false)
	early := e.put(invoice("vorher@x"), false, true) // changed before there were records
	mine := map[string]string{}
	for _, p := range []string{old, neu, early} {
		mine[p] = edit(t, e.file(p, ".md"), "\n\nMeine Notiz")
	}
	e.SetCopyDir(e.dir)
	e.Idle()
	if st := e.runNow(true); len(st.Check.Findings) != 0 || st.Copy.Pending != 0 || st.Copy.Held != 0 {
		t.Fatalf("%+v", st)
	}
	for p, s := range mine {
		if read(t, e.file(p, ".md")) != s {
			t.Errorf("%s: overwritten", p)
		}
		if got := read(t, filepath.Join(e.dir, "a", filepath.FromSlash(p), path.Base(p)+".md")); got != s {
			t.Errorf("%s: not in the copy", p)
		}
	}
	if !exists(e.file(old, ".zip")) || exists(filepath.Join(e.root, filepath.FromSlash(old), "attachments")) {
		t.Error("a mail with a text of the owner's was changed")
	}

	// Again, and emptied: the copy keeps the version of before beside it
	edit(t, e.file(neu, ".md"), " und noch eine")
	if st := e.runNow(true); len(st.Check.Findings) != 0 || st.Copy.Pending != 0 {
		t.Errorf("%+v", st)
	}
	e.Idle()
	e.runNow(false)
	if l, _ := filepath.Glob(filepath.Join(e.dir, "a", "INBOX", "*", "*.md.frueher-*")); len(l) != 1 || read(t, l[0]) != mine[neu] {
		t.Errorf("set aside: %v", l)
	}
	write(t, e.file(neu, ".md"), "")
	later := time.Now().Add(time.Hour)
	os.Chtimes(e.file(neu, ".md"), later, later)
	if st := e.runNow(true); len(st.Check.Findings) != 0 {
		t.Errorf("emptied: %+v", st.Check.Findings)
	}

	// The mail itself is checked as strictly as ever, also with a note in the text, and so is a text nobody wrote into
	damage(t, e.file(old, ".eml"))
	src := e.file(early, ".eml")
	write(t, src, read(t, src)+"von Hand\r\n")
	os.Chtimes(src, later, later)
	damage(t, e.file(old, ".md"))
	got := map[string]Finding{}
	for _, f := range e.runNow(true).Check.Findings {
		got[f.Path] = f
	}
	if len(got) != 2 || got[old].Kind != KindDamaged || len(got[old].Files) != 2 || got[early].Kind != KindChanged {
		t.Errorf("%+v", got)
	}
}

func TestTextFollowsTheMail(t *testing.T) {
	e := newUpkeep(t)
	msg := invoice("eins@x")
	p, q := e.put(msg, true, false), e.put(invoice("zwei@x"), true, false)
	e.runNow(false)
	mine := edit(t, e.file(q, ".md"), "Notiz")
	l := &StateLog{File: StatesFileFor(e.data, "a")}
	defer l.Close()
	move := func(from string) string {
		to := "6 Dev & Code/" + path.Base(from)
		os.MkdirAll(filepath.Join(e.root, "6 Dev & Code"), 0o755)
		if err := os.Rename(filepath.Join(e.root, filepath.FromSlash(from)), filepath.Join(e.root, filepath.FromSlash(to))); err != nil {
			t.Fatal(err)
		}
		if err := l.Moved(from, to); err != nil {
			t.Fatal(err)
		}
		return to
	}
	p, q = move(p), move(q)
	e.runNow(false)
	eq(t, read(t, e.file(p, ".md")), strings.Replace(wantHead(msg.Mail), `folder: "INBOX"`, `folder: "6 Dev & Code"`, 1)+"Hallo **Juna**")
	eq(t, read(t, e.file(q, ".md")), mine)
	if m := e.state(q); !m.Own {
		t.Errorf("%+v", m)
	}
	if st := e.runNow(true); len(st.Check.Findings) != 0 {
		t.Errorf("%+v", st.Check.Findings)
	}
}

// Cut off at any step, the next run finishes: here everything but the record is done.
func TestNewFormAfterACrash(t *testing.T) {
	for name, zipGone := range map[string]bool{"before the ZIP went": false, "after": true} {
		t.Run(name, func(t *testing.T) { newFormAfterACrash(t, zipGone) })
	}
}

func newFormAfterACrash(t *testing.T, zipGone bool) {
	e := newUpkeep(t)
	p := e.put(invoice("eins@x"), true, true)
	records, old := read(t, StatesFileFor(e.data, "a")), read(t, e.file(p, ".zip"))
	e.runNow(false)
	want := tree(t, e.root)
	write(t, StatesFileFor(e.data, "a"), records)
	if !zipGone {
		write(t, e.file(p, ".zip"), old)
	}
	e.fresh()
	e.runNow(false)
	if st := e.runNow(true); len(st.Check.Findings) != 0 {
		t.Errorf("%+v", st.Check.Findings)
	}
	sameTree(t, "finished", tree(t, e.root), want)
	if m := e.state(p); m.Own || m.Form != textForm || len(m.Files) != 6 {
		t.Errorf("%+v", m)
	}
}

// Nothing is taken away that lies nowhere else: a ZIP with something of its own in it, a damaged mail, a file in the way.
func TestNewFormLeavesWhatItDoesNotKnow(t *testing.T) {
	e := newUpkeep(t)
	p, bad, busy := e.put(invoice("eins@x"), false, true), e.put(invoice("kaputt@x"), true, true), e.put(invoice("belegt@x"), true, true)
	f := must(os.Create(e.file(p, ".zip")))
	z := zip.NewWriter(f)
	must(must(z.Create("fremd.txt")).Write([]byte("nur hier")))
	z.Close()
	f.Close()
	damage(t, e.file(bad, ".eml"))
	os.MkdirAll(filepath.Join(e.root, filepath.FromSlash(busy), "attachments"), 0o755)
	write(t, filepath.Join(e.root, filepath.FromSlash(busy), "attachments", "a_b_c.txt"), "von mir")
	was := read(t, e.file(bad, ".md"))
	e.runNow(false)
	if !exists(e.file(p, ".zip")) || !strings.HasPrefix(read(t, e.file(p, ".md")), "---\n") {
		t.Error("ZIP with a file of its own")
	}
	if read(t, e.file(bad, ".md")) != was || !exists(e.file(bad, ".zip")) {
		t.Error("a damaged mail was touched")
	}
	dir := filepath.Join(e.root, filepath.FromSlash(busy), "attachments")
	if read(t, filepath.Join(dir, "a_b_c.txt")) != "von mir" || read(t, filepath.Join(dir, "a_b_c 2.txt")) != "drei" || !strings.Contains(read(t, e.file(busy, ".md")), "(./attachments/a_b_c%202.txt)") {
		t.Error("the file in the way")
	}
	if g := one(t, e.runNow(true)); g.Path != bad {
		t.Errorf("%+v", g)
	}
}

// An old mail with a note leaves this computer and comes back with it, and the question what is to be deleted for good passes it over.
func TestOwnTextOnlyInTheCopy(t *testing.T) {
	e, _, alt := newCold(t)
	mine := edit(t, e.file(alt, ".md"), "Notiz")
	e.keep(3)
	e.runNow(false)
	e.Idle()
	inCopy := filepath.Join(e.dir, "a", filepath.FromSlash(alt), path.Base(alt)+".md")
	if e.isHere(alt) || read(t, inCopy) != mine {
		t.Fatalf("here %v, in the copy %q", e.isHere(alt), read(t, inCopy))
	}
	mine = edit(t, inCopy, " dort ergänzt")
	if c := e.checkCopyNow(); len(c.Findings) != 0 {
		t.Errorf("%+v", c.Findings)
	}
	if st := e.keep(0); !e.isHere(alt) || read(t, e.file(alt, ".md")) != mine || st.Copy.Stuck != 0 || st.Copy.Error != "" {
		t.Errorf("back: %+v", st.Copy)
	}
	if st := e.runNow(true); len(st.Check.Findings) != 0 || st.Copy.Pending != 0 {
		t.Errorf("%+v", st)
	}
}
