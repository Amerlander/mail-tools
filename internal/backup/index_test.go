package backup

// Portiert aus packages/backup/test/backup-index.test.js: Duplikat-Index ohne IMAP, Temp-Ordner, Mails als Quelltext,
// IMAP-Client gefaelscht.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/emersion/go-imap/v2"

	"mail-tools/internal/mailparse"
)

type mailOpts struct {
	id, subject, from, mailbox, body string
	noID                             bool
	uid                              uint32
}

func quelle(o mailOpts) string {
	s := ""
	if !o.noID {
		s = "Message-ID: <" + o.id + ">\r\n"
	}
	return s + "From: " + o.from + "\r\nTo: x@y.de\r\nSubject: " + o.subject + "\r\nDate: Tue, 2 Jan 2024 10:11:12 +0100\r\n\r\n" + o.body + "\r\n"
}

func testMail(t testing.TB, o mailOpts) *Message {
	t.Helper()
	if o.id == "" && !o.noID {
		o.id = "eins@test.de"
	}
	if o.subject == "" {
		o.subject = "Rechnung Oktober"
	}
	if o.from == "" {
		o.from = "a@b.de"
	}
	if o.mailbox == "" {
		o.mailbox = "INBOX"
	}
	if o.body == "" {
		o.body = "Hallo"
	}
	if o.uid == 0 {
		o.uid = 1
	}
	src := []byte(quelle(o))
	m, err := mailparse.Parse(src, mailparse.Options{})
	if err != nil {
		t.Fatal(err)
	}
	name := o.mailbox[strings.LastIndex(o.mailbox, "/")+1:]
	return &Message{Source: src, Mail: m, Mailbox: Mailbox{Path: o.mailbox, Name: name}, UID: o.uid}
}

func emlUnter(t testing.TB, d string) []string {
	var out []string
	filepath.WalkDir(d, func(p string, e os.DirEntry, err error) error {
		if err == nil && !e.IsDir() && strings.HasSuffix(p, ".eml") {
			out = append(out, p)
		}
		return nil
	})
	return out
}

type logger struct{ logs []string }

func (l *logger) log(s string) { l.logs = append(l.logs, s) }

func write(t testing.TB, file, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func dirs(t *testing.T) (dir, root, file string) {
	dir = t.TempDir()
	return dir, filepath.Join(dir, "konto"), filepath.Join(dir, "konto_index.jsonl")
}

func open(t testing.TB, file, root string) *Index {
	t.Helper()
	x, err := OpenIndex(context.Background(), file, root, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	return x
}

func save(t testing.TB, m *Message, root string, x *Index) SaveStatus {
	t.Helper()
	return SaveIfNotExist(context.Background(), m, root, SaveOptions{Index: x})
}

func eq[T comparable](t testing.TB, got, want T) {
	t.Helper()
	if got != want {
		t.Fatalf("erhalten %v, erwartet %v", got, want)
	}
}

func TestSchluessel(t *testing.T) {
	_, root, _ := dirs(t)
	eq(t, NormalizeMessageID("  <AbC@X.De> "), "abc@x.de")
	eq(t, NormalizeMessageID(""), "")
	f := filepath.Join(root, "a.eml")
	write(t, f, "From: a@b.de\r\nmessage-id:\r\n\t<Gefaltet@Host.DE>\r\nSubject: x\r\n\r\nText")
	k, _ := KeyForEmlFile(f)
	eq(t, k, "gefaltet@host.de")

	// gleicher Schluessel fuer abgerufene Mail und gespeicherte .eml, auch ohne Message-ID
	for _, noID := range []bool{false, true} {
		m := testMail(t, mailOpts{id: "x@y", noID: noID})
		f := filepath.Join(root, fmt.Sprintf("%v.eml", noID))
		write(t, f, string(m.Source))
		k, _ := KeyForEmlFile(f)
		eq(t, k, KeyForMail(m.Source, m.Mail.MessageID))
	}
	ohne := testMail(t, mailOpts{noID: true})
	k = KeyForMail(ohne.Source, ohne.Mail.MessageID)
	if !regexp.MustCompile(`^nomsgid:[0-9a-f]{40}$`).MatchString(k) {
		t.Fatal(k)
	}
	anders := testMail(t, mailOpts{noID: true, body: "anders"})
	if k == KeyForMail(anders.Source, anders.Mail.MessageID) {
		t.Fatal("gleicher Ersatzschluessel fuer verschiedene Mails")
	}
	// Bytes ausserhalb von ASCII wie latin1 in Node
	eq(t, KeyFromHead([]byte("Message-ID: <\xc3\xa4@X>\r\n\r\n"), 20), "ã¤@x")
}

func TestIndexAufbau(t *testing.T) {
	_, root, file := dirs(t)
	a := filepath.Join(root, "INBOX", "2020-01-01 alt")
	b := filepath.Join(root, "Archiv", "Sub", "2020-01-02 ohne")
	os.MkdirAll(filepath.Join(a, "assets"), 0o755)
	write(t, filepath.Join(a, "m.eml"), "Message-Id:\r\n  <ALT@Server.de>\r\nFrom: a@b.de\r\n\r\nx")
	write(t, filepath.Join(a, "m.md"), "# md")
	write(t, filepath.Join(b, "m.eml"), "From: c@d.de\r\nSubject: kein id\r\n\r\ny")
	log := &logger{}
	x := NewIndex(file, root)
	if _, err := x.Rebuild(context.Background(), log.log, 1); err != nil {
		t.Fatal(err)
	}
	e, _ := x.Get("alt@server.de")
	eq(t, e.Path, "INBOX/2020-01-01 alt")
	k, _ := KeyForEmlFile(filepath.Join(b, "m.eml"))
	if !strings.HasPrefix(k, "nomsgid:") {
		t.Fatal(k)
	}
	e, _ = x.Get(k)
	eq(t, e.Path, "Archiv/Sub/2020-01-02 ohne")
	if !slices.Contains(log.logs, "Index wird aufgebaut: 1 Dateien …") {
		t.Fatal(log.logs)
	}
	if !strings.Contains(log.logs[len(log.logs)-1], "2 Dateien gelesen, 2 verschiedene Mails") {
		t.Fatal(log.logs)
	}
	// geladen = aufgebaut; vorhandener Index wird nicht erneut gelesen
	geladen := open(t, file, root)
	k1, k2 := geladen.Keys(), x.Keys()
	slices.Sort(k1)
	slices.Sort(k2)
	if !slices.Equal(k1, k2) {
		t.Fatal(k1, k2)
	}
}

func TestIndexErsterLauf(t *testing.T) {
	_, root, file := dirs(t)
	x := open(t, file, root)
	eq(t, x.Size(), 0)
	if !exists(file) {
		t.Fatal("Indexdatei fehlt")
	}
	write(t, filepath.Join(root, "INBOX", "neu", "n.eml"), "Message-ID: <n@x>\r\n\r\n")
	eq(t, open(t, file, root).Size(), 0)
	y, err := OpenIndex(context.Background(), file, root, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	e, _ := y.Get("n@x")
	eq(t, e.Path, "INBOX/neu")
}

func TestGleicheMailZweiOrdner(t *testing.T) {
	_, root, file := dirs(t)
	x := open(t, file, root)
	eq(t, save(t, testMail(t, mailOpts{}), root, x), Saved)
	eq(t, save(t, testMail(t, mailOpts{mailbox: "Archiv/2024"}), root, x), Duplicate)
	eq(t, save(t, testMail(t, mailOpts{}), root, x), Exists)
	eq(t, len(emlUnter(t, root)), 1)
	if exists(filepath.Join(root, "Archiv")) {
		t.Fatal("Archiv angelegt")
	}
	ordner, _ := os.ReadDir(filepath.Join(root, "INBOX"))
	eq(t, len(ordner), 1)
	if !strings.HasSuffix(ordner[0].Name(), " "+ShortTag("eins@test.de")) {
		t.Fatal(ordner[0].Name())
	}
	// Mail-Ordner: .eml, .md und assets/, Name wie in Node
	name := ordner[0].Name()
	for _, f := range []string{name + ".eml", name + ".md", "assets"} {
		if !exists(filepath.Join(root, "INBOX", name, f)) {
			t.Fatal("fehlt:", f)
		}
	}
	if !regexp.MustCompile(`^2024-01-02_\d\d-\d\d-\d\d aATb\+de Rechnung_Oktober [0-9a-f]{8}$`).MatchString(name) {
		t.Fatal(name)
	}
}

func TestAltbestandOhneKennzeichen(t *testing.T) {
	_, root, file := dirs(t)
	eq(t, save(t, testMail(t, mailOpts{}), root, nil), SavedOld) // alter Weg ohne Index
	x := open(t, file, root)
	eq(t, save(t, testMail(t, mailOpts{mailbox: "Sortiert"}), root, x), Duplicate)
	eq(t, save(t, testMail(t, mailOpts{}), root, x), Exists)
	eq(t, len(emlUnter(t, root)), 1)
}

func TestIndexEintragOhneOrdner(t *testing.T) {
	_, root, file := dirs(t)
	x := open(t, file, root)
	save(t, testMail(t, mailOpts{mailbox: "Alt"}), root, x)
	os.RemoveAll(filepath.Join(root, "Alt"))
	eq(t, save(t, testMail(t, mailOpts{mailbox: "Neu"}), root, x), Saved)
	e, _ := x.Get("eins@test.de")
	if !strings.HasPrefix(e.Path, "Neu/") {
		t.Fatal(e.Path)
	}
	neu := open(t, file, root)
	e, _ = neu.Get("eins@test.de")
	if !strings.HasPrefix(e.Path, "Neu/") || !neu.IsPresent(e) {
		t.Fatal(e.Path)
	}
}

func TestKeineKollision(t *testing.T) {
	dir, root, file := dirs(t)
	x := open(t, file, root)
	eq(t, save(t, testMail(t, mailOpts{id: "a@x", body: "A"}), root, x), Saved)
	eq(t, save(t, testMail(t, mailOpts{id: "b@x", body: "B"}), root, x), Saved)
	eq(t, save(t, testMail(t, mailOpts{noID: true, body: "C"}), root, x), Saved)
	ordner, _ := os.ReadDir(filepath.Join(root, "INBOX"))
	eq(t, len(ordner), 3)
	// belegter Zielordner (andere Mail, gleicher Name, nicht im Index): Zaehler statt Ueberspringen
	m := testMail(t, mailOpts{id: "d@x", body: "D"})
	ziel := regexp.MustCompile(` [0-9a-f]{8}$`).ReplaceAllString(ordner[0].Name(), " "+ShortTag("d@x"))
	write(t, filepath.Join(root, "INBOX", ziel, "fremd.eml"), "Message-ID: <fremd@x>\r\n\r\n")
	eq(t, save(t, m, root, x), Saved)
	e, _ := x.Get("d@x")
	eq(t, e.Path, "INBOX/"+ziel+" 2")
	// alter Ordner ohne Kennzeichen mit einer anderen Mail blockiert ebenfalls nicht
	r2 := filepath.Join(dir, "k2")
	x2 := open(t, filepath.Join(dir, "k2.jsonl"), r2)
	save(t, testMail(t, mailOpts{id: "alt@x", body: "alt"}), r2, nil)
	x2.Rebuild(context.Background(), nil, 0)
	eq(t, save(t, testMail(t, mailOpts{id: "neu@x", body: "neu"}), r2, x2), Saved)
	eq(t, len(emlUnter(t, r2)), 2)
}

func TestFehlerBeimSpeichern(t *testing.T) {
	_, root, file := dirs(t)
	x := open(t, file, root)
	write(t, filepath.Join(root, "Kaputt"), "eine Datei statt Ordner")
	eq(t, save(t, testMail(t, mailOpts{mailbox: "Kaputt/Unter"}), root, x), NotSaved)
	if _, ok := x.Get("eins@test.de"); ok {
		t.Fatal("Eintrag trotz Fehler")
	}
	if _, ok := open(t, file, root).Get("eins@test.de"); ok {
		t.Fatal("Eintrag trotz Fehler")
	}
}

func TestOrdnerAusDemKontoHeraus(t *testing.T) {
	_, root, file := dirs(t)
	x := open(t, file, root)
	eq(t, save(t, testMail(t, mailOpts{mailbox: "../fremd"}), root, x), NotSaved)
	eq(t, save(t, testMail(t, mailOpts{mailbox: ".."}), root, x), NotSaved)
	if exists(filepath.Join(filepath.Dir(root), "fremd")) {
		t.Fatal("ausserhalb des Kontos geschrieben")
	}
}

func TestAbgebrochenerAufbau(t *testing.T) {
	_, root, file := dirs(t)
	write(t, filepath.Join(root, "INBOX", "x", "x.eml"), "Message-ID: <x@x>\r\n\r\n")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := OpenIndex(ctx, file, root, nil, false); err == nil || !strings.Contains(err.Error(), "abgebrochen") {
		t.Fatal(err)
	}
	if exists(file) || exists(file+".tmp") {
		t.Fatal("halber Index")
	}
	e, _ := open(t, file, root).Get("x@x")
	eq(t, e.Path, "INBOX/x")
}

func TestUnvollstaendigeLetzteZeile(t *testing.T) {
	_, root, file := dirs(t)
	x := open(t, file, root)
	save(t, testMail(t, mailOpts{id: "a@x"}), root, x)
	b, _ := os.ReadFile(file)
	write(t, file, string(b)+`{"id":"halb@x","pa`)
	x2 := open(t, file, root)
	if _, ok := x2.Get("halb@x"); ok {
		t.Fatal("halbe Zeile gelesen")
	}
	if _, ok := x2.Get("a@x"); !ok {
		t.Fatal("a@x fehlt")
	}
	save(t, testMail(t, mailOpts{id: "b@x", body: "B"}), root, x2)
	x3 := open(t, file, root)
	for _, k := range []string{"a@x", "b@x"} {
		if _, ok := x3.Get(k); !ok {
			t.Fatal(k, "fehlt")
		}
	}
}

// fakeClient wie in backup-index.test.js
type fakeClient struct {
	mails      []*Message
	abortAfter int
	cancel     context.CancelFunc
}

func (c *fakeClient) Mailboxes(context.Context) ([]*imap.ListData, error) {
	var out []*imap.ListData
	for _, m := range c.mails {
		if !slices.ContainsFunc(out, func(l *imap.ListData) bool { return l.Mailbox == m.Mailbox.Path }) {
			out = append(out, mb(m.Mailbox.Path))
		}
	}
	return out, nil
}

func (c *fakeClient) Open(context.Context, string) (uint32, uint32, error) { return 1, 0, nil }

func (c *fakeClient) Heads(_ context.Context, mailbox string, q HeadQuery) ([]Head, error) {
	var out []Head
	for _, m := range c.mails {
		if m.Mailbox.Path == mailbox && q.First > 0 && m.UID >= q.First {
			out = append(out, Head{UID: m.UID, Key: KeyForMail(m.Source, m.Mail.MessageID), Date: m.Mail.Date})
		}
	}
	return out, nil
}

func (c *fakeClient) Load(_ context.Context, mailbox string, uids []uint32, onMail func(uint32, []byte) error) error {
	for i, m := range c.mails {
		if m.Mailbox.Path != mailbox || !slices.Contains(uids, m.UID) {
			continue
		}
		if err := onMail(m.UID, m.Source); err != nil {
			return err
		}
		if c.abortAfter > 0 && i+1 >= c.abortAfter {
			c.cancel()
		}
	}
	return nil
}

func (c *fakeClient) Holds(context.Context, string, []string) (map[string]bool, error) {
	return nil, nil
}

func (c *fakeClient) Logout() {}

func connectTo(c Client) func(context.Context) (Client, error) {
	return func(context.Context) (Client, error) { return c, nil }
}

func TestAbbruchMittenImLauf(t *testing.T) {
	_, root, file := dirs(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := &fakeClient{mails: []*Message{testMail(t, mailOpts{id: "a@x", uid: 1}), testMail(t, mailOpts{id: "b@x", uid: 2, body: "B"}),
		testMail(t, mailOpts{id: "c@x", uid: 3, body: "C"})}, abortAfter: 1, cancel: cancel}
	x, _ := OpenIndex(ctx, file, root, nil, false)
	r, err := FetchAndBackup(ctx, FetchOptions{Connect: connectTo(c), Output: root, Index: x})
	if err != nil || !r.Aborted {
		t.Fatal(err, r)
	}
	y := open(t, file, root)
	if keys := y.Keys(); !slices.Equal(keys, []string{"a@x"}) {
		t.Fatal(keys)
	}
	e, _ := y.Get("a@x")
	if !y.IsPresent(e) {
		t.Fatal("nicht vorhanden")
	}
	eq(t, len(emlUnter(t, root)), 1)
}

func TestLoeschpfad(t *testing.T) {
	// Altbestand: x@x liegt in "Alt" (vorhanden), y@x stand im Index, Ordner ist aber weg
	_, root, file := dirs(t)
	x := open(t, file, root)
	save(t, testMail(t, mailOpts{id: "x@x", mailbox: "Alt"}), root, x)
	save(t, testMail(t, mailOpts{id: "y@x", mailbox: "Weg", body: "Y"}), root, x)
	os.RemoveAll(filepath.Join(root, "Weg"))
	write(t, filepath.Join(root, "Kaputt"), "Datei")

	c := &fakeClient{mails: []*Message{
		testMail(t, mailOpts{id: "neu@x", uid: 1, body: "N"}),
		testMail(t, mailOpts{id: "x@x", uid: 2}),           // in anderem Ordner vorhanden
		testMail(t, mailOpts{id: "y@x", uid: 3, body: "Y"}), // Eintrag ohne Ordner -> wird neu gespeichert
		testMail(t, mailOpts{id: "z@x", uid: 4, body: "Z", mailbox: "Kaputt/Unter"}), // Speichern schlaegt fehl
	}}
	stats := map[string]MailboxStats{}
	log := &logger{}
	r, err := FetchAndBackup(context.Background(), FetchOptions{Connect: connectTo(c), Output: root, Index: open(t, file, root),
		Events: Events{Log: log.log, Stats: func(mb string, st MailboxStats) { stats[mb] = st }}})
	if err != nil || r.Aborted {
		t.Fatal(err, r)
	}
	eq(t, stats["INBOX"], MailboxStats{Found: 3, Saved: 3, New: 2, Duplicates: 1})
	eq(t, stats["Kaputt/Unter"], MailboxStats{Found: 1})
	if !slices.Contains(log.logs, "1 bereits gesichert (in anderem Ordner)") {
		t.Fatal(log.logs)
	}
	y := open(t, file, root)
	for _, id := range []string{"neu@x", "x@x", "y@x"} {
		e, ok := y.Get(id)
		if !ok || !y.IsPresent(e) {
			t.Fatal(id, "nicht gesichert")
		}
	}
	if _, ok := y.Get("z@x"); ok {
		t.Fatal("z@x im Index")
	}
}

func TestDateinamen(t *testing.T) {
	eq(t, sanitizeFilename("Re: Größe @ 3.5 € 🎉"), "Re-_Gr--e_AT_3+5_-_--")
	eq(t, sanitizeFilename(""), "___")
	eq(t, sanitizeFilename("NO VALID DATE"), "NO_VALID_DATE")
	b, e := splitAtLastDot("bericht.final.pdf")
	eq(t, b+"|"+e, "bericht.final|pdf")
	b, e = splitAtLastDot("ohne")
	eq(t, b+"|"+e, "ohne|")
}
