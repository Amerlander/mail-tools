package backup

// Portiert aus packages/backup/test/resort.test.js: Backup nachsortieren ohne IMAP, Temp-Datenordner mit
// Fixture-.eml (Umlaute, Listen-Kopfzeilen), Regeln eingesetzt.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
	"testing/fstest"

	mailtools "mail-tools"
	"mail-tools/internal/jsonx"
	"mail-tools/internal/mailparse"
	"mail-tools/internal/rules"
	"mail-tools/internal/rules/rulestest"
	"mail-tools/internal/search"
)

var reNonASCII = regexp.MustCompile(`[^\x20-\x7E]`)

func b64(s string) string { return "=?UTF-8?B?" + base64.StdEncoding.EncodeToString([]byte(s)) + "?=" }

func kodiert(s string) string {
	if reNonASCII.MatchString(s) {
		return b64(s)
	}
	return s
}

type emlOpts struct {
	id, from, to, cc, subject, date, body string
	noTo                                  bool
	headers                               [][2]string
}

var reFromHdr = regexp.MustCompile(`^(.*?)\s*<([^>]+)>\s*$`)

func eml(o emlOpts) string {
	if o.to == "" && !o.noTo {
		o.to = "info@toepferei-holt.example"
	}
	if o.date == "" {
		o.date = "Tue, 2 Jan 2024 10:11:12 +0100"
	}
	if o.body == "" {
		o.body = "Hallo Jüri,\nText mit Umlauten: äöüß."
	}
	from := o.from
	if m := reFromHdr.FindStringSubmatch(o.from); m != nil {
		name := ""
		if m[1] != "" {
			if reNonASCII.MatchString(m[1]) {
				name = b64(m[1])
			} else {
				name = `"` + strings.ReplaceAll(m[1], `"`, "") + `"`
			}
		}
		from = name + " <" + m[2] + ">"
	}
	var z []string
	if o.id != "" {
		z = append(z, "Message-ID: <"+o.id+">")
	}
	z = append(z, "From: "+from)
	if o.to != "" {
		z = append(z, "To: "+o.to)
	}
	if o.cc != "" {
		z = append(z, "Cc: "+o.cc)
	}
	z = append(z, "Subject: "+kodiert(o.subject), "Date: "+o.date, "MIME-Version: 1.0", "Content-Type: text/plain; charset=utf-8")
	for _, h := range o.headers {
		z = append(z, h[0]+": "+h[1])
	}
	return strings.Join(z, "\r\n") + "\r\n\r\n" + regexp.MustCompile(`\r?\n`).ReplaceAllString(o.body, "\r\n") + "\r\n"
}

type resortEnv struct {
	dataDir, root string
}

func newResort(t *testing.T) *resortEnv {
	d := t.TempDir()
	e := &resortEnv{d, filepath.Join(d, "konto")}
	os.MkdirAll(e.root, 0o755)
	return e
}

// lege: Mail-Ordner wie vom Backup: <mailbox>/<name>/<name>.eml, .md, assets/
func (e *resortEnv) lege(t *testing.T, mailbox, name string, o emlOpts) string {
	dir := filepath.Join(e.root, filepath.FromSlash(mailbox), name)
	os.MkdirAll(filepath.Join(dir, "assets"), 0o755)
	write(t, filepath.Join(dir, name+".eml"), eml(o))
	write(t, filepath.Join(dir, name+".md"), "# "+o.subject)
	return dir
}

func (e *resortEnv) da(rel string) bool {
	return exists(filepath.Join(e.root, filepath.FromSlash(rel)))
}

func (e *resortEnv) baum() []string {
	var out []string
	filepath.WalkDir(e.root, func(p string, d os.DirEntry, err error) error {
		if p != e.root {
			r, _ := filepath.Rel(e.root, p)
			out = append(out, r)
		}
		return nil
	})
	sort.Strings(out)
	return out
}

func jsonl(t *testing.T, file string) []*jsonx.Object {
	z, err := readJsonl(file)
	if err != nil {
		t.Fatal(err)
	}
	return z
}

func compile(t *testing.T, src string) []*rules.Rule {
	t.Helper()
	v, err := jsonx.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	rs, err := rules.CompileFile(v, "test.json", rulestest.Folders)
	if err != nil {
		t.Fatal(err)
	}
	return rs
}

const testRegeln = `{"rules": [
  {"id": "dev-github", "folder": "dev", "when": {"from": "notifications@github.com"}},
  {"id": "news-header", "folder": "lesen", "when": {"header": {"list-unsubscribe": "/./"}}}
]}`

const dev = "6 Benachrichtigungen/Dev & Code"

func gh(id string, subject ...string) emlOpts {
	s := "Re: [owner/repo] Änderung (#1)"
	if len(subject) > 0 {
		s = subject[0]
	}
	return emlOpts{id: id, from: "Jürgen Müller <notifications@github.com>", subject: s}
}

// folders: only what lies in these; none: everywhere
func (e *resortEnv) plan(t *testing.T, rs []*rules.Rule, folders ...string) *ResortPlan {
	t.Helper()
	p, err := PlanAccount(context.Background(), PlanOptions{DataDir: e.dataDir, Account: "konto", Folders: folders, Rules: rs})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func (e *resortEnv) apply(t *testing.T, p *ResortPlan, runID string) *ApplyResult {
	t.Helper()
	if runID == "" {
		runID = isoNow()
	}
	r, err := ApplyAccount(context.Background(), e.dataDir, p, runID, nil)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// lastMeta: the last line about re-sorting itself in the sortmap, which says by which rules it was. nil: none.
func lastMeta(t *testing.T, dataDir, account string) *jsonx.Object {
	t.Helper()
	lines, err := readJsonl(SortmapFileFor(dataDir, account))
	if err != nil {
		t.Fatal(err)
	}
	for _, z := range slices.Backward(lines) {
		if z.Str("meta") == "resort" {
			return z
		}
	}
	return nil
}

func rels(p *ResortPlan) []string {
	var out []string
	for _, it := range p.Items {
		out = append(out, it.Rel)
	}
	sort.Strings(out)
	return out
}

func summary(c interface{ MarshalJSON() ([]byte, error) }) string {
	b, _ := c.MarshalJSON()
	return string(b)
}

func TestKlassifizierungWieLive(t *testing.T) {
	src := eml(emlOpts{id: "x1@test", from: "Jürgen Müller <j@beispiel.de>", to: "a@b.de", cc: "Zoë <c@d.de>", subject: "Größe prüfen",
		headers: [][2]string{{"List-Unsubscribe", "<mailto:u@kiwi.com>"}, {"List-Id", "Liste <l.x.de>"}, {"X-Original-To", "shop@toepferei-holt.example"},
			{"Delivered-To", "info@toepferei-holt.example"}, {"Precedence", "bulk"}}})
	msg, _, err := mailparse.HeadMessage([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	// wie readMessages im Live-Sortierer: from "Name <adresse>", to aus To, Cc, X-Original-To, Delivered-To
	eq(t, msg.From, "Jürgen Müller <j@beispiel.de>")
	eq(t, msg.To, " <a@b.de>, Zoë <c@d.de>, shop@toepferei-holt.example, info@toepferei-holt.example")
	eq(t, msg.Subject, "Größe prüfen")
	eq(t, fmt.Sprint(msg.Headers), "map[delivered-to:info@toepferei-holt.example list-id:Liste <l.x.de> list-unsubscribe:<mailto:u@kiwi.com> message-id:<x1@test> precedence:bulk x-original-to:shop@toepferei-holt.example]")
	// A rule for an address of one's own domain, also when it stands only in X-Original-To
	shop := compile(t, `{"rules": [{"id": "shop", "folder": "lesen", "when": {"to": "shop@toepferei-holt.example"}}]}`)
	eq(t, rules.Classify(shop, msg, "INBOX").Folder, "lesen")
}

// A stranger in To proves nothing: forwarded voicemail notices and circulars look the same. fixtures.json has no
// X-Original-To, so it is checked here.
func TestStrangerAsRecipient(t *testing.T) {
	rs, err := rules.Source{FS: mailtools.Rules}.Load("")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ to, via string }{
		{"post@club.example", "webdesign"},
		{"webdesign@toepferei-holt.example", "webdesign"},
		{"4933000000000+SprachBox@t-online.de", "telekom"},
	} {
		msg, _, err := mailparse.HeadMessage([]byte(eml(emlOpts{id: "s@t", from: "Points <news@points.example>", to: c.to, subject: "Hello",
			headers: [][2]string{{"X-Original-To", c.via + "@toepferei-holt.example"}, {"Delivered-To", "info@toepferei-holt.example"}}})))
		if err != nil {
			t.Fatal(err)
		}
		if r := rules.Classify(rs, msg, "INBOX"); r != nil {
			t.Errorf("To %s via %s: %s", c.to, c.via, r.ID)
		}
	}
}

// Links far down in a mail count as when sorting on the server.
func TestLinksFurtherDown(t *testing.T) {
	rs := compile(t, `{"rules": [{"id": "links", "folder": "spamPhishing", "when": {"links": "other"}}]}`)
	long := "https://evil.example\n" + strings.Repeat("Text und noch mehr Text.\n", 1500)
	for body, want := range map[string]bool{long: true, long + "https://shop.example\n": false} {
		file := filepath.Join(t.TempDir(), "a.eml")
		if err := os.WriteFile(file, []byte(eml(emlOpts{id: "l@t", from: "Shop <a@shop.example>", subject: "Hallo", body: body})), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, r, err := ClassifyFile(file, nil, nil, rs); err != nil || (r != nil) != want {
			t.Errorf("%d bytes: %v %v", len(body), r, err)
		}
	}
}

func TestEchteRegelnAlleBeispiele(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "rules", "fixtures.json"))
	if err != nil {
		t.Fatal(err)
	}
	var fixtures []struct {
		From, To, Subject, Origin, Age, Dated string
		Read                                  bool
		Headers                               map[string]string
		Body                                  *string
		Expect                                *string
	}
	json.Unmarshal(raw, &fixtures)
	rs, _ := rules.Source{FS: mailtools.Rules}.Load("")
	var abweichend []string
	for i, f := range fixtures {
		if f.Age != "" && f.Expect == nil {
			continue // stays while it is young, and the backup does not know when a mail arrived
		}
		o := emlOpts{id: fmt.Sprintf("f%d@t", i), from: f.From, to: f.To, noTo: f.To == "", subject: f.Subject, date: "Mon, 1 Jun 2026 00:00:00 +0000"}
		keys := make([]string, 0, len(f.Headers))
		for k := range f.Headers {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			o.headers = append(o.headers, [2]string{k, f.Headers[k]})
		}
		if f.Body != nil {
			o.body = *f.Body
		}
		src := []byte(eml(o))
		msg, _, err := mailparse.HeadMessage(src)
		if err != nil {
			t.Fatal(err)
		}
		msg.Origin, msg.Unread = f.Origin, !f.Read // the backup itself knows nothing of either
		if f.Dated != "" {
			if msg.Ahead, msg.Back, err = rules.ParseDated(f.Dated); err != nil {
				t.Fatal(err)
			}
		}
		// Fixtures mit Textauszug: Text wie im Nachsortieren aus der .eml (zweiter Durchgang)
		if f.Body != nil {
			body, err := mailparse.ReadBody(src, rules.BodyMaxChars, false)
			if err != nil {
				t.Fatal(err)
			}
			msg.Body, msg.Links = &body.Text, body.Links
		}
		ist, soll := "", ""
		if r := rules.Classify(rs, msg, "INBOX"); r != nil {
			ist = r.Folder
		}
		if f.Expect != nil {
			soll = *f.Expect
		}
		if ist != soll {
			abweichend = append(abweichend, fmt.Sprintf("%s | %s: %q statt %q", f.From, f.Subject, ist, soll))
		}
	}
	if len(abweichend) > 0 {
		t.Fatal(strings.Join(abweichend, "\n"))
	}
}

// Re-sorting reads the origin and Reply-To from the file, like sorting from the server.
func TestPlanOrigin(t *testing.T) {
	e := newResort(t)
	mail := func(name, results, replyTo string) {
		e.lege(t, "INBOX", name, emlOpts{id: name + "@t", from: "Shop <a@shop.example>", subject: "Rechnung", headers: [][2]string{
			{"Received", "from out.example (out.example [192.0.2.7]) by mx2f44.netcup.net (Postfix) with ESMTPS id A; Tue, 1 Dec 2026 10:00:00 +0100"},
			{"Authentication-Results", "mx2f44; " + results}, {"Reply-To", replyTo}}})
	}
	mail("forged", "dkim=none; spf=fail smtp.mailfrom=a@shop.example", "x@other.example")
	mail("forged-same", "dkim=none; spf=fail smtp.mailfrom=a@shop.example", "x@shop.example")
	mail("genuine", "dkim=pass header.d=shop.example", "x@other.example")
	rs := compile(t, `{"rules": [{"id": "r", "folder": "spamPhishing", "when": {"replyTo": "other", "origin": "failed"}}]}`)
	for host, want := range map[string]string{"mx2f44.netcup.net": "[INBOX/forged]", "imap.example.org": "[]"} {
		s := search.New(search.Options{Hosts: func() (map[string]string, error) { return map[string]string{"konto": host}, nil }})
		p, err := PlanAccount(context.Background(), PlanOptions{DataDir: e.dataDir, Account: "konto", Judge: s.Judge("konto"), Rules: rs})
		if err != nil {
			t.Fatal(err)
		}
		eq(t, fmt.Sprint(rels(p)), want)
	}
}

func TestPlanQuellordner(t *testing.T) {
	e := newResort(t)
	rs := compile(t, testRegeln)
	e.lege(t, "INBOX", "a", gh("a@t"))
	e.lege(t, "Spam", "b", gh("b@t"))
	e.lege(t, "Trash", "c", gh("c@t"))
	e.lege(t, "INBOX.Projekte", "d", gh("d@t"))
	eq(t, strings.Join(rels(e.plan(t, rs)), ","), "INBOX.Projekte/d,INBOX/a") // spam and trash keep what they hold
	p := e.plan(t, rs, "INBOX", "Spam")
	eq(t, strings.Join(rels(p), ","), "INBOX/a,Spam/b")
	eq(t, [2]int{p.Offered, p.Moves()}, [2]int{1, 1}) // unless the owner chose them, and then it is an offer
	eq(t, NormMailbox("INBOX.Projekte"), NormMailbox("projekte"))
}

func TestPlanSchreibtNichts(t *testing.T) {
	e := newResort(t)
	rs := compile(t, testRegeln)
	e.lege(t, "INBOX", "a", gh("a@t"))
	e.lege(t, "INBOX", "b", emlOpts{id: "b@t", from: "Newsletter <n@shop.de>", subject: "Angebote für Sie", headers: [][2]string{{"List-Unsubscribe", "<mailto:x@shop.de>"}}})
	e.lege(t, "INBOX", "c", emlOpts{id: "c@t", from: "Oma <oma@familie.de>", subject: "Grüße"})
	write(t, filepath.Join(e.root, "INBOX", "alt-ohne-eml", "alt.md"), "x")
	vorher := e.baum()
	p := e.plan(t, rs)
	if !slices.Equal(e.baum(), vorher) {
		t.Fatal("Baum geaendert")
	}
	names, _ := os.ReadDir(e.dataDir)
	eq(t, len(names), 1)
	eq(t, summary(p.Summary), `{"dev-github":1,"news-header":1}`)
	eq(t, p.Unmatched, 1)
	eq(t, p.Back, 0)
	eq(t, p.NoEml, 0) // the index does not name it
	eq(t, p.Considered, 3)
	eq(t, fmt.Sprint(p.Examples["dev-github"]), "[{Jürgen Müller <notifications@github.com> Re: [owner/repo] Änderung (#1)}]")
	for _, it := range p.Items {
		if it.Rule != nil && *it.Rule == "dev-github" {
			eq(t, it.ToMailbox, dev)
		}
	}
}

func TestAnwendenGenauDerPlan(t *testing.T) {
	e := newResort(t)
	rs := compile(t, testRegeln)
	e.lege(t, "INBOX", "a", gh("a@t"))
	e.lege(t, "INBOX", "b", gh("b@t"))
	p := e.plan(t, rs)
	e.lege(t, "INBOX", "neu", gh("neu@t"))
	os.RemoveAll(filepath.Join(e.root, "INBOX", "b"))
	r := e.apply(t, p, "R1")
	eq(t, [3]int{r.Planned, r.Moved, r.SkippedMissing}, [3]int{2, 1, 1})
	if !e.da(dev+"/a/a.eml") || !e.da(dev+"/a/assets") || !e.da("INBOX/neu") {
		t.Fatal(e.baum())
	}
	log := jsonl(t, SortlogFileFor(e.dataDir, "konto"))
	eq(t, len(log), 1)
	b, _ := jsonx.Marshal(log[0], "")
	if !regexp.MustCompile(`^\{"runId":"R1","account":"konto","key":"a@t","from":"INBOX/a","to":"6 Benachrichtigungen/Dev & Code/a","rule":"dev-github","origin":"INBOX","at":"[^"]+"\}$`).Match(b) {
		t.Fatal(string(b))
	}
	sm, _ := ReadSortmap(e.dataDir, "konto")
	eq(t, len(sm.Entries()), 1)
	m := sm.Entries()[0]
	eq(t, m.Str("key")+"|"+m.Str("origin")+"|"+m.Str("current"), "a@t|INBOX|"+dev+"/a")
}

func TestNamenskollision(t *testing.T) {
	e := newResort(t)
	e.lege(t, "INBOX", "a", gh("a@t"))
	e.lege(t, dev, "a", gh("anders@t"))
	r := e.apply(t, e.plan(t, compile(t, testRegeln)), "")
	eq(t, [2]int{r.Moved, r.Renamed}, [2]int{1, 1})
	if !e.da(dev + "/a 2/a.eml") {
		t.Fatal(e.baum())
	}
	b, _ := os.ReadFile(filepath.Join(e.root, filepath.FromSlash(dev), "a", "a.eml"))
	if !strings.Contains(string(b), "anders@t") {
		t.Fatal("ueberschrieben")
	}
}

func TestGeaenderteRegeln(t *testing.T) {
	e := newResort(t)
	e.lege(t, "INBOX", "a", gh("a@t", "Re: [owner/repo] Newsletter"))
	e.lege(t, "INBOX", "b", gh("b@t"))
	e.apply(t, e.plan(t, compile(t, testRegeln)), "R1")
	if !e.da(dev+"/a") || !e.da(dev+"/b") {
		t.Fatal(e.baum())
	}
	neu := compile(t, `{"rules": [{"id": "lesen-newsletter", "folder": "lesen", "when": {"subject": "Newsletter"}}]}`)
	p := e.plan(t, neu)
	eq(t, summary(p.Summary), `{"lesen-newsletter":1}`)
	eq(t, p.Back, 1)
	r := e.apply(t, p, "R2")
	eq(t, [2]int{r.Moved, r.Back}, [2]int{2, 1})
	if !e.da("5 Lesen/a") || !e.da("INBOX/b") || e.da("6 Benachrichtigungen") || !e.da("INBOX") {
		t.Fatal(e.baum())
	}
	// dritter Lauf mit denselben Regeln: nichts mehr zu tun
	p3 := e.plan(t, neu)
	eq(t, len(p3.Items), 0)
	eq(t, p3.AlreadySorted, 1)
}

// An own rule for the inbox: mails sorted before it go back to where they came from, the others stay.
func TestEigeneRegelPosteingang(t *testing.T) {
	e := newResort(t)
	rs := compile(t, testRegeln)
	e.lege(t, "INBOX", "a", gh("a@t"))
	e.apply(t, e.plan(t, rs), "R1")
	e.lege(t, "INBOX", "b", gh("b@t"))
	own, err := rules.OwnRule{Folder: rules.InboxKey, Conditions: []rules.Condition{{Field: "from", Value: "notifications@github.com"}}}.Compile("eigene:gh", nil)
	if err != nil {
		t.Fatal(err)
	}
	rs = append([]*rules.Rule{own}, rs...)
	p := e.plan(t, rs)
	eq(t, summary(p.Summary), `{"eigene:gh":1}`)
	eq(t, [4]int{len(p.Items), p.Back, p.Unmatched, p.AlreadySorted}, [4]int{1, 0, 0, 1})
	eq(t, p.Folders["eigene:gh"], "INBOX")
	eq(t, e.apply(t, p, "R2").Moved, 1)
	if !e.da("INBOX/a/a.eml") || !e.da("INBOX/b/b.eml") {
		t.Fatal(e.baum())
	}
	eq(t, len(e.plan(t, rs).Items), 0)
}

func TestRueckgaengig(t *testing.T) {
	e := newResort(t)
	rs := compile(t, testRegeln)
	e.lege(t, "INBOX", "a", gh("a@t"))
	e.lege(t, "INBOX", "b", emlOpts{id: "b@t", from: "X <x@y.de>", subject: "Liste", headers: [][2]string{{"List-Unsubscribe", "<mailto:u@y.de>"}}})
	e.apply(t, e.plan(t, rs), "R1")
	if e.da("INBOX/a") || e.da("INBOX/b") {
		t.Fatal(e.baum())
	}
	u, err := UndoResort(context.Background(), e.dataDir, "konto", "R1")
	if err != nil {
		t.Fatal(err)
	}
	eq(t, [3]int{u.Total, u.Restored, u.Missing}, [3]int{2, 2, 0})
	if !e.da("INBOX/a/a.eml") || !e.da("INBOX/b/b.eml") || e.da("5 Lesen") || e.da("6 Benachrichtigungen") {
		t.Fatal(e.baum())
	}
	runs, _ := ListResortRuns(e.dataDir, []string{"konto"}, 40)
	eq(t, len(runs), 1)
	eq(t, runs[0].RunID+fmt.Sprint(runs[0].Count), "R12")
	if runs[0].Undone == nil || runs[0].Undone.Restored != any(float64(2)) {
		t.Fatal(runs[0].Undone)
	}
	_, err = UndoResort(context.Background(), e.dataDir, "konto", "R1")
	wantStatus(t, err, 409, "schon rückgängig")
	var zurueck []string
	for _, z := range jsonl(t, SortlogFileFor(e.dataDir, "konto")) {
		if z.Str("undoOf") == "R1" {
			zurueck = append(zurueck, z.Str("to"))
		}
	}
	sort.Strings(zurueck)
	eq(t, strings.Join(zurueck, ","), "INBOX/a,INBOX/b")
	// danach: erneuter Plan sieht die Mails wieder am Ursprung
	eq(t, strings.Join(rels(e.plan(t, rs)), ","), "INBOX/a,INBOX/b")
	_, err = UndoResort(context.Background(), e.dataDir, "konto", "gibtsnicht")
	wantStatus(t, err, 400, "nicht gefunden")
}

func TestDuplikatIndexBeimNachsortieren(t *testing.T) {
	e := newResort(t)
	rs := compile(t, testRegeln)
	e.lege(t, "INBOX", "a", gh("a@t"))
	e.lege(t, "INBOX", "b", gh("b@t"))
	e.lege(t, "Archiv", "b-kopie", gh("b@t"))
	x := open(t, IndexFileFor(e.dataDir, "konto"), e.root)
	// Index zeigt fuer b auf die Kopie im Archiv
	x.Add("b@t", filepath.Join(e.root, "Archiv", "b-kopie"))
	r := e.apply(t, e.plan(t, rs), "R1")
	eq(t, [2]int{r.Moved, r.IndexUpdated}, [2]int{2, 2})
	eq(t, r.IndexMissing, false)
	neu := NewIndex(IndexFileFor(e.dataDir, "konto"), e.root)
	neu.Load()
	a, _ := neu.Get("a@t")
	eq(t, a.Path, dev+"/a")
	if !neu.IsPresent(a) {
		t.Fatal("a fehlt")
	}
	b, _ := neu.Get("b@t")
	eq(t, b.Path, dev+"/b-kopie")
	if !e.da("INBOX/b") {
		t.Fatal("a mail folder the index does not name was moved")
	}
	UndoResort(context.Background(), e.dataDir, "konto", "R1")
	neu.Load()
	a, _ = neu.Get("a@t")
	eq(t, a.Path, "INBOX/a")
}

func TestOhneIndexdatei(t *testing.T) {
	e := newResort(t)
	e.lege(t, "INBOX", "a", gh("a@t"))
	r := e.apply(t, e.plan(t, compile(t, testRegeln)), "")
	eq(t, r.IndexMissing, true)
	if exists(IndexFileFor(e.dataDir, "konto")) {
		t.Fatal("Index angelegt")
	}
}

func TestPfadschutz(t *testing.T) {
	e := newResort(t)
	for _, n := range []string{"..", "../x"} {
		if _, err := AccountRoot(e.dataDir, n); err == nil {
			t.Fatal(n)
		}
	}
	for _, rel := range []string{"../anderes/x", "INBOX/../../x", "C:/Windows", `a\..\..\b`} {
		if SafeJoin(e.root, rel) != "" {
			t.Fatal(rel)
		}
	}
	eq(t, SafeJoin(e.root, "INBOX/a"), filepath.Join(e.root, "INBOX", "a"))
	eq(t, SanitizeSegment(".."), "_")
	eq(t, SanitizeSegment("a:b*c?. "), "a_b_c_")
	eq(t, TargetMailbox([]string{"6 Benachrichtigungen", "Dev & Code"}), dev)
	// praeparierte sortmap mit Ausbruchsversuch: wird ignoriert, nichts ausserhalb angefasst
	aussen := filepath.Join(e.dataDir, "fremd", "x")
	write(t, filepath.Join(aussen, "x.eml"), eml(gh("x@t")))
	write(t, SortmapFileFor(e.dataDir, "konto"), `{"key":"x@t","origin":"INBOX","current":"../fremd/x","rule":"dev-github"}`+"\n"+
		`{"key":"y@t","origin":"../fremd","current":"INBOX/y","rule":null}`+"\n")
	p := e.plan(t, compile(t, testRegeln))
	eq(t, len(p.Items), 0)
	e.lege(t, "INBOX", "y", emlOpts{id: "y@t", from: "Oma <oma@familie.de>", subject: "Grüße"})
	p = e.plan(t, compile(t, testRegeln))
	eq(t, len(p.Items), 0) // it does not go back to where the line says it came from
	e.apply(t, p, "")
	if !exists(filepath.Join(aussen, "x.eml")) {
		t.Fatal("ausserhalb angefasst")
	}
}

func TestRegelFingerabdruck(t *testing.T) {
	e := newResort(t)
	rulesRoot := t.TempDir()
	regeln := func(id, folder string) string {
		return fmt.Sprintf(`{"rules":[{"id":%q,"folder":%q,"when":{"from":"notifications@github.com"}}]}`+"\n", id, folder)
	}
	datei := filepath.Join(rulesRoot, "common", "10-test.json")
	write(t, datei, regeln("gh", "dev"))
	write(t, filepath.Join(rulesRoot, rules.FoldersFile), string(rulestest.FoldersFile))
	os.MkdirAll(filepath.Join(rulesRoot, "accounts", "konto"), 0o755)
	r := Rules{Source: rules.Source{FS: os.DirFS(rulesRoot)}}
	fp1, err := RulesFingerprint(r.Source, "konto")
	if err != nil {
		t.Fatal(err)
	}
	e.lege(t, "INBOX", "a", gh("a@t"))
	plan, err := r.Plan(context.Background(), PlanOptions{DataDir: e.dataDir, Account: "konto"})
	if err != nil {
		t.Fatal(err)
	}
	eq(t, *plan.Fingerprint, fp1)
	eq(t, summary(plan.Summary), `{"gh":1}`)
	e.apply(t, plan, "")
	eq(t, lastMeta(t, e.dataDir, "konto").Str("fingerprint"), fp1)

	// The kinds of mail count as well
	kinds := filepath.Join(rulesRoot, rules.KindsFile)
	write(t, kinds, `{"kinds":[{"key":"invoice","name":"eine Rechnung","when":{"subject":"Rechnung"}}]}`)
	if fp, err := RulesFingerprint(r.Source, "konto"); err != nil || fp == fp1 {
		t.Fatal("kinds.json does not count", err)
	}
	os.Remove(kinds)

	// So do the shared lists, and without the file the value is the one from before there was one
	lists := filepath.Join(rulesRoot, rules.ListsFile)
	seen := map[string]bool{fp1: true}
	for _, pattern := range []string{"a", "b"} {
		write(t, lists, `{"lists":{"shared":{"patterns":["`+pattern+`"]}}}`)
		if fp, err := RulesFingerprint(r.Source, "konto"); err != nil || seen[fp] {
			t.Fatal("lists.json does not count", err)
		} else {
			seen[fp] = true
		}
	}
	os.Remove(lists)
	if fp, err := RulesFingerprint(r.Source, "konto"); err != nil || fp != fp1 {
		t.Fatal("without lists.json", err)
	}

	write(t, datei, regeln("gh2", "lesen"))
	fp2, _ := RulesFingerprint(r.Source, "konto")
	if fp2 == fp1 {
		t.Fatal("Fingerabdruck unveraendert")
	}
	plan, _ = r.Plan(context.Background(), PlanOptions{DataDir: e.dataDir, Account: "konto"})
	eq(t, summary(plan.Summary), `{"gh2":1}`)
	eq(t, plan.Items[0].Rel+"|"+plan.Items[0].ToMailbox, dev+"/a|5 Lesen")

	write(t, filepath.Join(rulesRoot, "accounts", "konto", "05-x.json"), "{ \"rules\": [] }\n")
	fp3, _ := RulesFingerprint(r.Source, "konto")
	if fp3 == fp2 {
		t.Fatal("Fingerabdruck unveraendert")
	}
	fpAnders, _ := RulesFingerprint(r.Source, "anderes")
	eq(t, fpAnders, fp2)

	// Another name for a folder counts, another icon does not
	folders := func(old, new string) string {
		write(t, filepath.Join(rulesRoot, rules.FoldersFile), strings.Replace(string(rulestest.FoldersFile), old, new, 1))
		fp, err := RulesFingerprint(r.Source, "anderes")
		if err != nil {
			t.Fatal(err)
		}
		return fp
	}
	eq(t, folders(`"icon": "buch"`, `"icon": "glocke"`), fp2)
	if folders("5 Lesen", "Lesen") == fp2 {
		t.Error("the name of a folder does not count")
	}
}

// The backup follows the folder chosen for the account: into the one that mails of the server's folder are backed up into. A
// choice counts as changed rules, none (or the folder the rules name anyway) leaves everything as it was.
func TestResortChosenFolder(t *testing.T) {
	e := newResort(t)
	src := rules.Source{FS: fstest.MapFS{
		rules.FoldersFile:     {Data: rulestest.FoldersFile},
		"common/10-test.json": {Data: []byte(`{"rules":[{"id":"gh","folder":"dev","when":{"from":"notifications@github.com"}}]}`)},
	}}
	with := func(path string) Rules {
		return Rules{Source: src, FolderPaths: map[string]*jsonx.Object{"konto": jsonx.NewObject().Set("dev", path)}}
	}
	o := PlanOptions{DataDir: e.dataDir, Account: "konto"}
	fp, err := RulesFingerprint(src, "konto")
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range []Rules{{Source: src}, with(""), with(dev)} {
		if got, err := r.Fingerprint("konto"); err != nil || got != fp {
			t.Errorf("fingerprint without a choice: %s %v", got, err)
		}
	}
	e.lege(t, "INBOX", "a", gh("a@t"))
	plan, err := Rules{Source: src}.Plan(t.Context(), o)
	if err != nil {
		t.Fatal(err)
	}
	e.apply(t, plan, "")

	r := with("INBOX/Firma/Code")
	if got, err := r.Fingerprint("konto"); err != nil || got == fp {
		t.Errorf("a choice is no change: %s %v", got, err)
	}
	if plan, err = r.Plan(t.Context(), o); err != nil || len(plan.Items) != 1 {
		t.Fatal(plan, err)
	}
	eq(t, plan.Items[0].ToMailbox, "INBOX/Firma/Code")
	e.apply(t, plan, "")
	if !e.da("INBOX/Firma/Code/a/a.eml") {
		t.Error(e.baum())
	}
	if plan, err = r.Plan(t.Context(), o); err != nil || len(plan.Items) != 0 {
		t.Errorf("once more: %+v %v", plan, err)
	}
	other, _ := r.Fingerprint("anderes")
	eq(t, other, fp)
}

// Without own rules the fingerprint is byte for byte the one of the version before there were any (the values here come
// from its code): otherwise every backup would claim that its rules have changed.
func TestFingerprintOwnRules(t *testing.T) {
	const konto, anderes = "6581cc6e21a432d9c42db2325e33da874a3eaf1cd6f5b3acf2f1c0e6fdd4cf47", "8636636f1e50639790ad50a9e85321f097a8cdcf461c8a189ac7f440e731d26d"
	src := rules.Source{Own: filepath.Join(t.TempDir(), rules.OwnFileName), FS: fstest.MapFS{
		rules.FoldersFile:             {Data: rulestest.FoldersFile},
		"common/10-test.json":         {Data: []byte(`{ "rules": [{ "id": "gh", "folder": "dev", "when": { "from": "github" } }] }` + "\n")},
		"accounts/konto/05-test.json": {Data: []byte(`{ "rules": [{ "id": "k", "folder": "lesen", "when": { "to": "news@" } }] }` + "\n")},
	}}
	fp := func(account string) string {
		t.Helper()
		s, err := RulesFingerprint(src, account)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	eq(t, fp("konto"), konto)
	eq(t, fp("anderes"), anderes)

	// A rule for one account changes only its fingerprint
	o := rules.OwnRule{Folder: "geld", Account: "konto", Conditions: []rules.Condition{{Field: "from", Value: "bank"}}}
	r, err := src.SaveOwn("", o)
	if err != nil {
		t.Fatal(err)
	}
	one := fp("konto")
	if one == konto {
		t.Error("an own rule does not count")
	}
	eq(t, fp("anderes"), anderes)
	o.Folder = "lesen"
	src.SaveOwn(r.ID, o)
	if fp("konto") == one {
		t.Error("changing an own rule does not count")
	}

	// After the last one is deleted the file is there without rules: as if there was none
	if err := src.DeleteOwn(r.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(src.Own); err != nil {
		t.Error(err)
	}
	eq(t, fp("konto"), konto)
	eq(t, fp("anderes"), anderes)
}

// The kinds built in count for a set without its own only once a rule names one: a new version of the program does not make
// every backup seem to be sorted by other rules.
func TestFingerprintGeneralKinds(t *testing.T) {
	kinds := func(pattern string) fstest.MapFS {
		return fstest.MapFS{rules.KindsFile: {Data: []byte(`{ "kinds": [{ "key": "invoice", "name": "eine Rechnung", "when": { "subject": "` + pattern + `" } }] }`)}}
	}
	src := rules.Source{Own: filepath.Join(t.TempDir(), rules.OwnFileName), FS: fstest.MapFS{
		rules.FoldersFile:     {Data: rulestest.FoldersFile},
		"common/10-test.json": {Data: []byte(`{ "rules": [{ "id": "gh", "folder": "dev", "when": { "from": "github" } }] }` + "\n")},
	}}
	fp := func(general fstest.MapFS) string {
		t.Helper()
		s := src
		if general != nil {
			s.General = general
		}
		f, err := RulesFingerprint(s, "konto")
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	without := fp(nil)
	eq(t, fp(kinds("rechnung")), without)

	s := src
	s.General = kinds("rechnung")
	if _, err := s.SaveOwn("", rules.OwnRule{Folder: "geld", Conditions: []rules.Condition{{Field: "kind", Value: "invoice"}, {Field: "origin", Value: "confirmed"}}}); err != nil {
		t.Fatal(err)
	}
	with := fp(kinds("rechnung"))
	if with == without || fp(kinds("invoice")) == with {
		t.Error("the kind a rule names does not count")
	}
}

// Only groups that are off count in the fingerprint: with all of them on it is the one of the same rules without groups.
func TestFingerprintGroups(t *testing.T) {
	ordner := string(rulestest.FoldersFile)
	gruppen := strings.TrimSuffix(strings.TrimSpace(ordner), "}") + `, "groups": [
		{ "key": "post", "name": "Post", "text": "x", "folders": ["geld", "lesen", "dev", "server", "konten", "bestellungen", "rechnungen"] },
		{ "key": "spam", "name": "Spam", "text": "x", "folders": ["spamPhishing", "spamGesund", "spamWerbung"] }] }`
	src := func(folders string) rules.Source {
		return rules.Source{Choice: filepath.Join(t.TempDir(), rules.ChoiceFileName), FS: fstest.MapFS{
			rules.FoldersFile:     {Data: []byte(folders)},
			"common/10-test.json": {Data: []byte(testRegeln)},
		}}
	}
	fp := func(s rules.Source) string {
		t.Helper()
		f, err := RulesFingerprint(s, "konto")
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	ohne, mit := src(ordner), src(gruppen)
	eq(t, fp(mit), fp(ohne))
	stand := map[string]bool{fp(mit): true}
	for _, on := range []map[string]bool{{"spam": false}, {"post": false}, {"spam": true}} { // spam off, both off, post off
		if _, err := mit.SetGroups(on); err != nil {
			t.Fatal(err)
		}
		if f := fp(mit); stand[f] {
			t.Errorf("%v does not count", on)
		} else {
			stand[f] = true
		}
	}
	mit.SetGroups(map[string]bool{"post": true})
	eq(t, fp(mit), fp(ohne))
	os.WriteFile(ohne.Choice, []byte(`{ "groups": { "spam": false } }`), 0o644) // nothing to switch here
	eq(t, fp(ohne), fp(mit))
}

// A group that is off leaves its mails where they are, in the folder of an earlier run as well as in the inbox.
func TestGruppeAus(t *testing.T) {
	e := newResort(t)
	e.lege(t, "INBOX", "alt", gh("alt@t"))
	rs := compile(t, testRegeln)
	e.apply(t, e.plan(t, rs), "r1")
	e.lege(t, "INBOX", "neu", gh("neu@t"))
	e.lege(t, "INBOX", "news", emlOpts{id: "n@t", from: "Verein <news@verein.example>", subject: "Rundbrief", headers: [][2]string{{"List-Unsubscribe", "<https://x.example>"}}})
	rs[0].Group, rs[0].Off = "Benachrichtigungen", true
	p := e.plan(t, rs)
	eq(t, [5]int{len(p.Items), p.Back, p.Unmatched, p.AlreadySorted, p.Off}, [5]int{1, 0, 0, 0, 2})
	e.apply(t, p, "r2")
	if !e.da(dev+"/alt") || !e.da("INBOX/neu") || !e.da("5 Lesen/news") {
		t.Error(e.baum())
	}
}

func TestInhaltsregeln(t *testing.T) {
	inhalt := compile(t, `{"rules": [
  {"id": "dev-github", "folder": "dev", "when": {"from": "notifications@github.com"}},
  {"id": "news-header", "folder": "lesen", "when": {"header": {"list-unsubscribe": "/./"}}},
  {"id": "inhalt-werbung", "folder": "spamWerbung", "when": {"body": "diese e-mail ist eine werbeanzeige"}}
]}`)
	const ziel = "Spam/Werbung & Gewinnspiele"
	werbung := "Diese E-Mail ist\neine Werbeanzeige.\nJetzt zugreifen!" // erfunden

	t.Run("nur ohne Treffer im ersten Durchgang", func(t *testing.T) {
		e := newResort(t)
		a := gh("a@t")
		a.body = werbung
		e.lege(t, "INBOX", "a", a) // 1. Durchgang (Absender) gewinnt
		e.lege(t, "INBOX", "b", emlOpts{id: "b@t", from: "Gartenfreund <x@kxq.example>", subject: "Der alte Reiniger", body: werbung})
		e.lege(t, "INBOX", "c", emlOpts{id: "c@t", from: "Oma <oma@familie.example>", subject: "Grüße", body: "Liebe Grüße von Oma"})
		p := e.plan(t, inhalt)
		eq(t, p.BodyChecked, 2)
		eq(t, summary(p.Summary), `{"dev-github":1,"inhalt-werbung":1}`)
		for _, it := range p.Items {
			if it.Rel == "INBOX/b" {
				eq(t, *it.Rule+"|"+it.ToMailbox, "inhalt-werbung|"+ziel)
			}
		}
		eq(t, p.Unmatched, 1)
		eq(t, strings.Join(p.ContentRules, ","), "inhalt-werbung")
	})
	t.Run("nur der Anfang der Datei", func(t *testing.T) {
		e := newResort(t)
		e.lege(t, "INBOX", "d", emlOpts{id: "d@t", from: "X <x@kxq.example>", subject: "Hallo", body: strings.Repeat("Lorem ipsum dolor. ", 3000) + "\n" + werbung})
		p := e.plan(t, inhalt)
		eq(t, p.BodyChecked, 1)
		eq(t, len(p.Items), 0)
		eq(t, p.Unmatched, 1)
	})
	t.Run("ohne Inhaltsregeln kein Text", func(t *testing.T) {
		e := newResort(t)
		e.lege(t, "INBOX", "b", emlOpts{id: "b@t", from: "Gartenfreund <x@kxq.example>", subject: "Der alte Reiniger", body: werbung})
		ohne := e.plan(t, compile(t, testRegeln))
		eq(t, ohne.BodyChecked, 0)
		eq(t, len(ohne.Items), 0)
		e.apply(t, e.plan(t, inhalt), "r-inhalt")
		if !e.da(ziel + "/b") {
			t.Fatal(e.baum())
		}
		wieder := e.plan(t, inhalt)
		eq(t, len(wieder.Items), 0)
		eq(t, wieder.AlreadySorted, 1)
		eq(t, wieder.BodyChecked, 1)
	})
}

func TestPlanAbbruch(t *testing.T) {
	e := newResort(t)
	e.lege(t, "INBOX", "a", gh("a@t"))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := PlanAccount(ctx, PlanOptions{DataDir: e.dataDir, Account: "konto", Rules: compile(t, testRegeln)})
	if !errors.Is(err, ErrResortAborted) {
		t.Fatal(err)
	}
}

// An installation that gets its rule folder sorts as before, and its backup does not seem to be sorted by other rules: neither
// without own rules nor with them, a group switched off, and a file that was saved with Windows line endings.
func TestFingerprintRuleFolder(t *testing.T) {
	dir := t.TempDir()
	locate := func() rules.Source { return rules.Locate(dir, mailtools.Rules, mailtools.UI) }
	fp := func(account string) string {
		t.Helper()
		f, err := RulesFingerprint(locate(), account)
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	plain := fp("konto")
	if _, err := locate().SaveOwn("", rules.OwnRule{Account: "konto", Folder: "geld", Conditions: []rules.Condition{{Field: "from", Value: "bank@muster.example"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := locate().SetGroups(map[string]bool{"newsletter": false}); err != nil {
		t.Fatal(err)
	}
	own := filepath.Join(dir, rules.OwnFileName)
	b, err := os.ReadFile(own)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(own, []byte(strings.ReplaceAll(string(b), "\n", "\r\n")), 0o644); err != nil {
		t.Fatal(err)
	}
	before, other := fp("konto"), fp("anderes")
	if created, err := rules.Create(dir, mailtools.Rules, mailtools.UI); err != nil || !created {
		t.Fatal(created, err)
	}
	eq(t, fp("konto"), before)
	eq(t, fp("anderes"), other)
	if before == plain || before == other {
		t.Error("the own rule or the group does not count")
	}

	dir = t.TempDir()
	if _, err := rules.Create(dir, mailtools.Rules, mailtools.UI); err != nil {
		t.Fatal(err)
	}
	eq(t, fp("konto"), plain)
}
