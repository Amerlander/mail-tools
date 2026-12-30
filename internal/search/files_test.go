package search

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"mail-tools/internal/filetext"
	"mail-tools/internal/filetext/filetest"
)

// TestMain: this test program is the process that reads the attachments, too. Files with a mark hang or crash it.
func TestMain(m *testing.M) {
	if filetext.IsChild(os.Args) {
		filetext.BeforeRead = func(pdf []byte) {
			switch {
			case bytes.Contains(pdf, []byte("%HANG")):
				time.Sleep(time.Hour)
			case bytes.Contains(pdf, []byte("%CRASH")):
				panic("crash")
			}
		}
		filetext.ChildMain(os.Args)
		return
	}
	os.Exit(m.Run())
}

type fileFixture struct {
	*fixture
	mu   sync.Mutex
	read []string // files handed to the reader (their text)
}

// spy notes what the reader gets to see
type spy struct {
	FileReader
	fx *fileFixture
}

func (s spy) Read(ctx context.Context, kind filetext.Kind, data []byte) (filetext.Result, error) {
	res, err := s.FileReader.Read(ctx, kind, data)
	s.fx.mu.Lock()
	s.fx.read = append(s.fx.read, strings.TrimSpace(res.Text))
	s.fx.mu.Unlock()
	return res, err
}

func newFileFixture(t *testing.T) *fileFixture {
	dir := t.TempDir()
	fx := &fileFixture{fixture: &fixture{t: t, dataDir: dir, dbFile: filepath.Join(dir, "search-index.sqlite")}}
	fx.s = New(Options{DataDir: func() (string, error) { return dir, nil }, IndexFile: func() string { return fx.dbFile }, Workers: 1,
		Hosts: func() (map[string]string, error) { return map[string]string{kontoA: netcup}, nil },
		NewFileReader: func() FileReader {
			return spy{filetext.New(filetext.Options{Hard: 5 * time.Second}), fx}
		}})
	t.Cleanup(fx.s.Close)
	return fx
}

// mail with PDFs; auth: result of the provider's check ("" = without the provider's lines)
func (fx *fileFixture) mail(folder, name, from, to, auth string, pdfs ...[]byte) string {
	var files []attachment
	for i, p := range pdfs {
		files = append(files, attachment{name + strings.Repeat("x", i) + ".pdf", "application/pdf", string(p)})
	}
	return fx.mailWith(folder, name, from, to, auth, files...)
}

func (fx *fileFixture) mailWith(folder, name, from, to, auth string, files ...attachment) string {
	raw := eml(emlOpts{from: from, to: to, subject: "Betreff " + name, msgid: name + "@example.org", text: "Text der Mail", attachments: files})
	if auth != "" {
		raw = strings.ReplaceAll(netcupTop+"Authentication-Results: mx2f44; "+auth+"\n", "\n", "\r\n") + raw
	}
	return writeMail(fx.t, fx.dataDir, kontoA, folder, "2026-12-01_10-00-00 "+name, raw)
}

func (fx *fileFixture) index(mode string) *JobInfo {
	fx.t.Helper()
	fx.read = nil
	if _, err := fx.s.StartIndex(mode, nil); err != nil {
		fx.t.Fatal(err)
	}
	fx.s.Idle()
	j := fx.s.Job()
	if j.Status != "done" {
		msg := ""
		if j.Error != nil {
			msg = *j.Error
		}
		fx.t.Fatalf("Job: %s %s", j.Status, msg)
	}
	return j
}

func (fx *fileFixture) pdfs() FileStatus {
	fx.t.Helper()
	st, err := fx.s.Status()
	if err != nil {
		fx.t.Fatal(err)
	}
	return *st.Files
}

func (fx *fileFixture) found(q string) []string {
	fx.t.Helper()
	return sorted(fx.subjects(Params{Q: q, ExcludeSpam: "0"}))
}

func TestPDFAttachments(t *testing.T) {
	fx := newFileFixture(t)
	const ich = "Ich <ich@example.net>"
	bank := "dkim=pass header.d=bank.example"
	fx.mail("INBOX", "bestaetigt", "Bank <info@bank.example>", ich, bank, filetest.PDF("Wärmepumpe von der Bank"))
	fx.mail("INBOX", "fremd", "Wer <wer@evil.example>", ich, "spf=pass smtp.mailfrom=wer@evil.example", filetest.PDF("Wärmepumpe von Fremden"))
	spam := fx.mail("Spam", "spam", "Bank <info@bank.example>", ich, bank, filetest.PDF("Wärmepumpe im Spam"))
	fx.mail("Trash", "weg", "Bank <info@bank.example>", ich, bank, filetest.PDF("Wärmepumpe im Papierkorb"))
	fx.mail("Sent", "eigen", ich, "Anna <Anna@example.org>, bernd@example.org", "", filetest.PDF("Wärmepumpe von mir"))
	fx.mail("INBOX", "bekannt", "Anna <anna@example.org>", ich, "", filetest.PDF("Wärmepumpe von Anna"))
	fx.mail("INBOX", "gefaelscht", "Anna <anna@example.org>", ich, "spf=fail smtp.mailfrom=anna@example.org", filetest.PDF("Wärmepumpe angeblich von Anna"))
	fx.mail("INBOX", "scan", "Bank <info@bank.example>", ich, bank, filetest.PDF(""))
	fx.mail("INBOX", "kaputt", "Bank <info@bank.example>", ich, bank, append(filetest.PDF("x"), "%HANG"...), append(filetest.PDF("y"), "%CRASH"...), filetest.PDF("Heizung hinter den kaputten"))

	j := fx.index("aktualisieren")
	want := []string{"Betreff bekannt", "Betreff bestaetigt", "Betreff eigen"}
	for _, q := range []string{"Wärmepumpe", "waermepumpe", "warmepumpe", "Wärmepum"} {
		eq(t, q, fx.found(q), want)
	}
	eq(t, "after the PDFs that hang and crash", fx.found("Heizung"), []string{"Betreff kaputt"})
	eq(t, "status", fx.pdfs(), FileStatus{Total: 11, Read: 4, NoText: 1, Unreadable: 2, Sender: 2, Folder: 2})
	eq(t, "mails read", j.Stats.FilesRead, 5)
	for _, x := range fx.read {
		if strings.Contains(x, "Fremden") || strings.Contains(x, "Spam") || strings.Contains(x, "Papierkorb") || strings.Contains(x, "angeblich") {
			t.Errorf("read, but must not: %q", x)
		}
	}

	t.Run("hit says that it is in the attachment", func(t *testing.T) {
		h := fx.search(Params{Q: "Bank Wärmepumpe"}).Hits[0]
		eq(t, "where", h.Where, []string{"absender", "anhang"})
		eq(t, "name", h.Attachment, "bestaetigt.pdf")
		if !h.FromAttachment || h.Snippet[0].Text != "Wärmepumpe" || !h.Snippet[0].Hit {
			t.Errorf("snippet: %+v", h.Snippet)
		}
		eq(t, "without umlaut", fx.search(Params{Q: "warmepumpe"}).Hits[0].Attachment != "", true)
		h = fx.search(Params{Q: "Mail Betreff bestaetigt"}).Hits[0]
		eq(t, "only in the mail", []any{h.Where, h.Attachment, h.FromAttachment}, []any{[]string{"betreff", "text", "datei"}, "", false})
		h = fx.search(Params{Q: "Wärmepumpe", Fuzzy: "1"}).Hits[0]
		eq(t, "fuzzy", []any{h.Where, h.FromAttachment}, []any{[]string{"anhang"}, true})
	})

	t.Run("nothing changed: nothing read", func(t *testing.T) {
		fx.index("aktualisieren")
		eq(t, "read", len(fx.read), 0)
	})

	t.Run("first mail to somebody, moved into and out of spam", func(t *testing.T) {
		fx.mail("Sent", "antwort", ich, "wer@evil.example", "")
		move := func(from, to string) {
			target := filepath.Join(fx.dataDir, kontoA, to, filepath.Base(filepath.Dir(from)))
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(filepath.Dir(from), target); err != nil {
				t.Fatal(err)
			}
		}
		move(spam, "INBOX")
		move(filepath.Join(fx.dataDir, kontoA, "INBOX", "2026-12-01_10-00-00 bekannt", "x"), "Spam")
		j := fx.index("aktualisieren")
		eq(t, "moved", j.Stats.Verschoben, 2)
		eq(t, "found", fx.found("Wärmepumpe"), []string{"Betreff bestaetigt", "Betreff eigen", "Betreff fremd", "Betreff spam"})
		eq(t, "read", len(fx.read), 2)
		eq(t, "words of the mail stay", fx.found("bekannt"), []string{"Betreff bekannt"})
		eq(t, "status", fx.pdfs(), FileStatus{Total: 11, Read: 5, NoText: 1, Unreadable: 2, Sender: 1, Folder: 2})
	})

	t.Run("rebuild: PDFs follow once the new index is in place", func(t *testing.T) {
		before := fx.pdfs()
		j := fx.index("neu")
		eq(t, "numbers of the whole run", []int{j.Stats.Neu, j.Stats.FileMails}, []int{10, 6})
		eq(t, "status", fx.pdfs(), before)
		eq(t, "found", len(fx.found("Wärmepumpe")), 4)
	})
}

// The names of all attachments can be searched, wherever they come from
func TestFileNames(t *testing.T) {
	fx := newFileFixture(t)
	const ich = "Ich <ich@example.net>"
	const zip = "application/zip"
	fx.mailWith("INBOX", "fremd", "Wer <wer@evil.example>", ich, "", attachment{"Baupläne_Werkstatt-2026.zip", zip, "x"}, attachment{"Notiz.txt", "text/plain", "Geheimwort"})
	fx.mailWith("Spam", "spam", "Wer <wer@evil.example>", ich, "", attachment{"Baupläne.exe", "application/octet-stream", "x"})
	fx.mailWith("Sent", "eigen", ich, "anna@example.org", "", attachment{"Baupläne Dach.docx", "application/octet-stream", string(filetest.Word("Der Dachstuhl"))})
	fx.mailWith("INBOX", "ohne", "Wer <wer@evil.example>", ich, "", attachment{"", "application/pdf", "x"})
	j := fx.index("aktualisieren")
	eq(t, "mails read", j.Stats.FilesRead, 1)
	eq(t, "status", fx.pdfs(), FileStatus{Total: 3, Read: 1, Sender: 2})

	for _, q := range []string{"Baupläne", "bauplaene", "bauplane", "Bauplä", "Baupläne zip", `"Werkstatt 2026"`} {
		if !strings.Contains(strings.Join(fx.found(q), ","), "Betreff fremd") {
			t.Errorf("%s: %v", q, fx.found(q))
		}
	}
	eq(t, "spam only on request", sorted(fx.subjects(Params{Q: "Baupläne"})), []string{"Betreff eigen", "Betreff fremd"})
	eq(t, "text of strangers", fx.search(Params{Q: "Geheimwort"}).Total, 0)

	h := fx.search(Params{Q: "Werkstatt"}).Hits[0]
	eq(t, "where", h.Where, []string{"datei"})
	eq(t, "name", h.FileName, []Segment{{"Baupläne_", false}, {"Werkstatt", true}, {"-2026.zip", false}})
	h = fx.search(Params{Q: "Dachstuhl Dach"}).Hits[0]
	eq(t, "name and text", []any{h.Where, h.Attachment, h.FromAttachment}, []any{[]string{"datei", "anhang"}, "Baupläne Dach.docx", true})

	// Typing errors and parts of words, as in subjects
	for _, q := range []string{"Bauplene", "pläne"} {
		r := fx.search(Params{Q: q})
		if len(r.Hits) != 2 || !r.Hits[0].Fuzzy || r.Hits[0].Where[0] != "datei" || len(r.Hits[0].FileName) < 2 {
			t.Errorf("%s: %+v", q, r.Hits)
		}
	}
	eq(t, "fuzzy", fx.search(Params{Q: "Baupläne", Fuzzy: "1"}).Hits[0].Where, []string{"datei"})
}

// Office files, text files and pictures, by the same rule as PDFs
func TestOtherAttachments(t *testing.T) {
	fx := newFileFixture(t)
	const ich = "Ich <ich@example.net>"
	bank := "dkim=pass header.d=bank.example"
	files := []attachment{
		{"Kurs.docx", "application/octet-stream", string(filetest.Word("Glasurkurs im Herbst"))},
		{"Liste.xlsx", "application/octet-stream", string(filetest.Excel("Teilnehmer", "Name\tBetrag\nSommerfeld\t118"))},
		{"Export.csv", "text/csv", "Datum;Zahlung\n1;Kaution"},
		{"Archiv.zip", "application/zip", "x"},
		{"Kaputt.docx", "application/octet-stream", "x"},
	}
	fx.mailWith("INBOX", "vertraut", "Bank <info@bank.example>", ich, bank, files...)
	fx.mailWith("INBOX", "fremd", "Wer <wer@evil.example>", ich, "", files...)
	fx.index("aktualisieren")
	eq(t, "status", fx.pdfs(), FileStatus{Total: 8, Read: 3, Unreadable: 1, Sender: 4})
	for _, q := range []string{"Glasurkurs", "Teilnehmer Sommerfeld 118", "Kaution"} {
		eq(t, q, fx.found(q), []string{"Betreff vertraut"})
	}
	eq(t, "file named", fx.search(Params{Q: "Kaution"}).Hits[0].Attachment, "Export.csv")

	if runtime.GOOS != "windows" && runtime.GOOS != "darwin" {
		t.Skip("no text recognition here")
	}
	fx.mailWith("INBOX", "scan", "Bank <info@bank.example>", ich, bank,
		attachment{"Scan_0815.pdf", "application/pdf", string(filetest.ScannedPDF("Quittung\nBrennofen gewartet"))},
		attachment{"IMG_4711.jpg", "image/jpeg", string(filetest.JPEG(filetest.Page("Aushang am Tor\nSommerfest der Werkstatt")))})
	fx.index("aktualisieren")
	eq(t, "status with scans", fx.pdfs(), FileStatus{Total: 10, Read: 5, Recognized: 2, Unreadable: 1, Sender: 4})
	eq(t, "scanned PDF", fx.search(Params{Q: "Brennofen"}).Hits[0].Attachment, "Scan_0815.pdf")
	eq(t, "photo", fx.search(Params{Q: "Sommerfest"}).Hits[0].Attachment, "IMG_4711.jpg")
	eq(t, "the names can still be found", fx.found("4711"), []string{"Betreff scan"})
}

func TestPDFReaderDoesNotStart(t *testing.T) {
	fx := newFileFixture(t)
	fx.mail("Sent", "eigen", "ich@example.net", "x@example.org", "", filetest.PDF("Wärmepumpe"))
	good := fx.s.o.NewFileReader
	fx.s.o.NewFileReader = func() FileReader { return filetext.New(filetext.Options{Exe: "gibt-es-nicht"}) }
	fx.index("aktualisieren")
	eq(t, "stays open", fx.pdfs(), FileStatus{Total: 1, Open: 1})
	eq(t, "mails are found", len(fx.found("eigen")), 1)
	fx.s.o.NewFileReader = good
	fx.index("aktualisieren")
	eq(t, "made up for", fx.pdfs(), FileStatus{Total: 1, Read: 1})
}
