package sorter

import (
	"context"
	"encoding/json"
	"fmt"
	"mime"
	"net/mail"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/emersion/go-imap/v2"

	"mail-tools/internal/imapx"
	"mail-tools/internal/imapx/imaptest"
	"mail-tools/internal/jsonx"
	"mail-tools/internal/mailparse"
	"mail-tools/internal/rules"
	"mail-tools/internal/rules/rulestest"
)

// Ein Testserver im Speicher bekommt alle Beispielmails aus rules/fixtures.json als echte Mails (Kopfzeilen, Text
// oder HTML, einige markiert, einige ohne Message-ID).

const beispielKonto = "info_toepferei-holt.example"

type fixture struct {
	From    string            `json:"from"`
	To      string            `json:"to"`
	Subject string            `json:"subject"`
	Headers map[string]string `json:"headers"`
	Body    *string           `json:"body"`
}

func fixtures(t *testing.T) []fixture {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "rules", "fixtures.json"))
	if err != nil {
		t.Fatal(err)
	}
	var f []fixture
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	return f
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

// address schreibt eine Adresse wie ein Mailprogramm (Name kodiert, wenn noetig).
func address(s string) string {
	if isASCII(s) {
		return s
	}
	if a, err := mail.ParseAddress(s); err == nil {
		return a.String()
	}
	return mime.BEncoding.Encode("utf-8", s)
}

func rawMail(i int, f fixture) string {
	var b strings.Builder
	if i%23 != 7 {
		fmt.Fprintf(&b, "Message-ID: <fixture-%d@test.example>\r\n", i)
	}
	fmt.Fprintf(&b, "Date: Mon, 01 Jun 2026 10:%02d:00 +0200\r\n", i%60)
	fmt.Fprintf(&b, "From: %s\r\n", address(f.From))
	to := f.To
	if to == "" {
		to = "Mira Holt <info@toepferei-holt.example>"
	}
	fmt.Fprintf(&b, "To: %s\r\n", address(to))
	if i%5 == 0 {
		b.WriteString("Cc: Kopie <kopie@example.org>\r\n")
	}
	subject := f.Subject
	if !isASCII(subject) || i%4 == 0 {
		subject = mime.QEncoding.Encode("utf-8", subject)
	}
	fmt.Fprintf(&b, "Subject: %s\r\n", subject)
	keys := make([]string, 0, len(f.Headers))
	for k := range f.Headers {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Fprintf(&b, "%s: %s\r\n", k, f.Headers[k])
	}
	b.WriteString("MIME-Version: 1.0\r\n")
	body := "Hallo,\r\nnur ein Test.\r\n"
	if f.Body != nil {
		body = strings.ReplaceAll(*f.Body, "\n", "\r\n")
	}
	if i%2 == 1 {
		b.WriteString("Content-Type: text/html; charset=utf-8\r\nContent-Transfer-Encoding: 8bit\r\n\r\n")
		b.WriteString("<html><body><p>" + strings.ReplaceAll(body, "\r\n", "<br>\r\n") + "</p></body></html>\r\n")
	} else {
		b.WriteString("Content-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: 8bit\r\n\r\n")
		b.WriteString(body + "\r\n")
	}
	return b.String()
}

// befuellt einen Testserver mit den Beispielmails und einigen schon vorhandenen Zielordnern.
func befuellt(t *testing.T, o imaptest.Options) *imaptest.Server {
	t.Helper()
	s := imaptest.Start(t, o)
	for _, f := range []string{"5 Lesen", "6 Benachrichtigungen", "6 Benachrichtigungen/Dev & Code", "3 Geld und Verträge", "Spam"} {
		s.Create(t, f)
	}
	for i, f := range fixtures(t) {
		var flags []imap.Flag
		if i%17 == 5 {
			flags = append(flags, imap.FlagFlagged)
		}
		if i%3 == 0 {
			flags = append(flags, imap.FlagSeen)
		}
		s.Add(t, "INBOX", rawMail(i, f), flags...)
	}
	return s
}

func repoRules(t *testing.T) []*rules.Rule {
	t.Helper()
	rs, err := rules.Source{FS: rulestest.FS}.Load(beispielKonto)
	if err != nil {
		t.Fatal(err)
	}
	return rs
}

func goConnect(t *testing.T, s *imaptest.Server) *IMAP {
	t.Helper()
	c, err := Connect(context.Background(), s.Credentials(), imapx.Options{Plain: true, Access: imapx.Add | imapx.Move})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Logout)
	return c
}

func goPlan(t *testing.T, s *imaptest.Server, rs []*rules.Rule, limit int) *Plan {
	t.Helper()
	p, err := PlanAccount(context.Background(), PlanOptions{Account: beispielKonto, Conf: Conf{Sources: []string{"INBOX"}}, Limit: limit, Client: goConnect(t, s), Rules: rs})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func jsonlLines(t *testing.T, file string, drop ...string) []string {
	t.Helper()
	all, err := readJSONL(file)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, o := range all {
		for _, k := range drop {
			o.Delete(k)
		}
		b, _ := jsonx.Marshal(o, "")
		out = append(out, string(b))
	}
	slices.Sort(out)
	return out
}

func ordnerZahlen(t *testing.T, s *imaptest.Server, c *IMAP) map[string]int {
	t.Helper()
	list, err := c.ListFolders(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]int{}
	for _, f := range list {
		out[f.Path] = s.Count(t, f.Path)
	}
	return out
}

// Alle Beispielmails auf dem Testserver: Probelauf (mit und ohne Limit), Anwenden, Rueckgaengig. Danach liegen
// alle Mails mit Message-ID wieder im Posteingang (Rueckgaengig findet Mails ueber die Message-ID). Bis zum
// Umschalten lief derselbe Ablauf auch gegen Node und ergab dasselbe Ergebnis, dieselben Protokolle und Ordner.
func TestBeispielmailsIMAP(t *testing.T) {
	rs := repoRules(t)
	const runID = "2026-06-01T08:00:00.000Z"

	p40 := goPlan(t, befuellt(t, imaptest.Options{}), rs, 40)
	if p40.Moved == 0 || p40.Moved > 40 {
		t.Errorf("Plan mit Limit 40: %d verschoben", p40.Moved)
	}

	s := befuellt(t, imaptest.Options{})
	vorher := ordnerZahlen(t, s, goConnect(t, s))
	p := goPlan(t, s, rs, 5000)
	if p.Moved < 100 || p.BodyChecked == 0 || len(p.ToCreate) == 0 {
		t.Errorf("Plan zu duenn: %d verschoben, %d Texte, %v anzulegen", p.Moved, p.BodyChecked, p.ToCreate)
	}
	state := t.TempDir()
	r, err := Apply(context.Background(), p, goConnect(t, s), state, runID)
	if err != nil {
		t.Fatal(err)
	}
	if r.Moved != p.Moved || len(r.CreatedFolders) == 0 {
		t.Errorf("Apply: %+v", r)
	}
	if moves := jsonlLines(t, filepath.Join(state, movesFile)); len(moves) != r.Moved {
		t.Errorf("moves.jsonl: %d Zeilen, %d verschoben", len(moves), r.Moved)
	}
	nachher := ordnerZahlen(t, s, goConnect(t, s))
	if nachher["INBOX"] != vorher["INBOX"]-r.Moved {
		t.Errorf("INBOX nach Apply: %d, vorher %d, verschoben %d", nachher["INBOX"], vorher["INBOX"], r.Moved)
	}

	u, err := UndoRun(context.Background(), goConnect(t, s), state, beispielKonto, runID, nil)
	if err != nil {
		t.Fatal(err)
	}
	ohneID := u.NoID // Beispielmails ohne Message-ID
	if u.Total != r.Moved || u.Restored == 0 || u.Restored != u.Total-ohneID || ohneID == 0 || ohneID > len(fixtures(t))/23+1 { // see rawMail
		t.Errorf("Undo: %+v, verschoben %d", u, r.Moved)
	}
	if undone := jsonlLines(t, filepath.Join(state, undoneFile), "at"); len(undone) != 1 {
		t.Errorf("undone.jsonl: %d Zeilen", len(undone))
	}
	if danach := ordnerZahlen(t, s, goConnect(t, s)); danach["INBOX"] != vorher["INBOX"]-ohneID {
		t.Errorf("INBOX nach Undo: %d, vorher %d, ohne Message-ID %d", danach["INBOX"], vorher["INBOX"], ohneID)
	}
	runs, err := ListRuns(state, 40)
	if err != nil || len(runs) != 1 || runs[0].Undone == nil || runs[0].Count != r.Moved || runs[0].NoID != ohneID {
		t.Errorf("Laeufe: %s %v", jsonString(runs), err)
	}
}

// Kodierte Woerter im Umschlag: go-imap dekodiert sie mit mime.WordDecoder und den Zeichensaetzen aus
// mailparse. Der Testserver schickt nur UTF-8 (Q), deshalb hier direkt. Erwartet ist, was libmime.decodeWords
// in der Node-Fassung lieferte.
func TestDecodeWords(t *testing.T) {
	cases := [][2]string{
		{"Hallo Welt", "Hallo Welt"},
		{"=?utf-8?Q?Gr=C3=BC=C3=9Fe_aus_K=C3=B6ln?=", "Grüße aus Köln"},
		{"=?UTF-8?B?w4RyZ2VyIG1pdCDDnGJlcmdyw7bDn2U=?=", "Ärger mit Übergröße"},
		{"=?iso-8859-1?Q?M=FCnchen?= und =?iso-8859-1?Q?K=F6ln?=", "München und Köln"},
		{"=?windows-1252?Q?=80_und_=93Zitat=94?=", "€ und “Zitat”"},
		{"=?iso-8859-15?B?pA==?=", "€"},
		{"=?utf-8?B?8J+Ygg==?= =?utf-8?B?8J+Ygg==?=", "😂😂"},
		{"=?utf-8?Q?Rechnung?= Nr. 4711 =?utf-8?Q?f=C3=BCr_Mai?=", "Rechnung Nr. 4711 für Mai"},
		{"Re: =?koi8-r?B?8NLJ18XU?=", "Re: Привет"},
		{"=?gb2312?B?xOO6ww==?=", "你好"},
		{"=?Shift_JIS?B?gqCCooKk?=", "あいう"},
		{"=?utf-8?q?klein_q?=", "klein q"},
	}
	dec := &mime.WordDecoder{CharsetReader: mailparse.CharsetReader}
	for _, c := range cases {
		out, err := dec.DecodeHeader(c[0])
		if err != nil {
			out = c[0] // wie go-imap: bei Fehler bleibt der Text roh
		}
		if out != c[1] {
			t.Errorf("%s: %q, erwartet %q", c[0], out, c[1])
		}
	}
}
