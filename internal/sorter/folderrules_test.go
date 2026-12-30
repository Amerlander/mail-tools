package sorter

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"

	"mail-tools/internal/imapx/imaptest"
	"mail-tools/internal/jsonx"
	"mail-tools/internal/rules"
)

// ruleBox is an account on a test mail server, with rules for folders.
type ruleBox struct {
	t     *testing.T
	s     *imaptest.Server
	state string
	conf  Conf
	rules []*rules.Rule
	since string
	now   time.Time
	texts int // texts read by the last plan
	run   int
}

func newRuleBox(t *testing.T, src string, folders ...string) *ruleBox {
	b := &ruleBox{t: t, s: imaptest.Start(t, imaptest.Options{}), state: t.TempDir(), conf: Conf{Sources: []string{"INBOX"}}, now: time.Now()}
	for _, f := range folders {
		b.s.Create(t, f)
	}
	b.rules = compile(t, src)
	return b
}

func (b *ruleBox) add(folder, id, from, subject, text string, flags ...imap.Flag) {
	b.addAt(folder, id, from, subject, text, b.now, flags...)
}

func (b *ruleBox) addAt(folder, id, from, subject, text string, at time.Time, flags ...imap.Flag) {
	b.s.AddAt(b.t, folder, "Message-ID: <"+id+"@test.example>\r\nDate: Mon, 01 Jun 2026 10:00:00 +0000\r\nFrom: "+from+"\r\nTo: info@test.example\r\nSubject: "+subject+"\r\n\r\n"+text+"\r\n", at, flags...)
}

// plan is one dry run, as the server and the command line make it.
func (b *ruleBox) plan(change ...func(*PlanOptions)) *Plan {
	b.t.Helper()
	origins, err := ReadOrigins(b.state, "k")
	if err != nil {
		b.t.Fatal(err)
	}
	watch, err := ReadWatch(b.state, "k")
	if err != nil {
		b.t.Fatal(err)
	}
	o := PlanOptions{Account: "k", Conf: b.conf, Limit: 100, Since: b.since, Client: goConnect(b.t, b.s), Rules: b.rules, Origins: origins, Now: b.now, Watch: watch}
	for _, c := range change {
		c(&o)
	}
	p, err := PlanAccount(b.t.Context(), o)
	if err != nil {
		b.t.Fatal(err)
	}
	if o.Folders == nil {
		if err := watch.Save(b.state); err != nil {
			b.t.Fatal(err)
		}
	}
	b.texts = p.BodyChecked
	return p
}

func again(folders ...string) func(*PlanOptions) {
	return func(o *PlanOptions) { o.Folders, o.Watch = folders, nil }
}

// ways: what the plan does with each mail: „a INBOX > Kunden[customer] > Belege[bills]“.
func ways(p *Plan) string {
	var out []string
	for _, s := range p.Sources {
		for _, it := range s.Items {
			id, _, _ := strings.Cut(strings.TrimPrefix(*it.MessageID, "<"), "@")
			w := id + " " + s.Source
			for _, h := range append(slices.Clone(it.Via), Hop{it.Dest, it.RuleID}) {
				w += " > " + h.Folder + "[" + h.Rule + "]"
			}
			out = append(out, w)
		}
	}
	slices.Sort(out)
	return strings.Join(out, "\n")
}

func (b *ruleBox) apply(p *Plan) string {
	b.t.Helper()
	b.run++
	id := fmt.Sprintf("2026-12-%02dT10:00:00.000Z", b.run)
	if _, err := Apply(context.Background(), p, goConnect(b.t, b.s), b.state, id); err != nil {
		b.t.Fatal(err)
	}
	return id
}

func (b *ruleBox) want(p *Plan, want ...string) {
	b.t.Helper()
	if got := ways(p); got != strings.Join(want, "\n") {
		b.t.Errorf("got\n%s\nwant\n%s", got, strings.Join(want, "\n"))
	}
}

// drag is what the owner does in a mail program.
func (b *ruleBox) drag(from, to, id string) {
	b.t.Helper()
	if ok, err := goConnect(b.t, b.s).MoveBack(b.t.Context(), from, "<"+id+"@test.example>", to); err != nil || !ok {
		b.t.Fatalf("drag %s: %v %v", id, ok, err)
	}
}

// read marks a mail as read, as a mail program does.
func (b *ruleBox) read(folder, id string) {
	b.t.Helper()
	c := goConnect(b.t, b.s)
	found, err := c.FindIDs(b.t.Context(), folder, []string{"<" + id + "@test.example>"})
	if err != nil || len(found) != 1 {
		b.t.Fatalf("%s is not in %s: %v", id, folder, err)
	}
	for _, uids := range found {
		if _, err := c.MarkRead(b.t.Context(), folder, uids); err != nil {
			b.t.Fatal(err)
		}
	}
}

func jsonObject(pairs ...string) *jsonx.Object {
	o := jsonx.NewObject()
	for i := 0; i < len(pairs); i += 2 {
		o.Set(pairs[i], pairs[i+1])
	}
	return o
}

func (b *ruleBox) counts() map[string]int { return ordnerZahlen(b.t, b.s, goConnect(b.t, b.s)) }

const chainRules = `{ "rules": [
	{ "id": "bills", "folder": "rechnungen", "when": { "subject": "Rechnung" }, "sources": ["Kunden/Muster"] },
	{ "id": "text", "folder": "spamWerbung", "when": { "body": "Gewinn" }, "sources": ["kunden/muster"] },
	{ "id": "customer", "folder": "lesen", "when": { "from": "muster.example" } }
] }`

// The names of the folders in rulestest.Folders are of no matter here: the target „lesen“ is the folder Kunden/Muster of this account.
func chainBox(t *testing.T) *ruleBox {
	b := newRuleBox(t, chainRules, "Kunden", "Kunden/Muster", "Belege", "Werbung")
	b.conf.FolderPaths = jsonObject("lesen", "Kunden/Muster", "rechnungen", "Belege", "spamWerbung", "Werbung")
	return b
}

// Everything of a customer goes into a folder, and the rules of that folder sort it finer. The mail moves once, and undo brings it back where it was.
func TestChain(t *testing.T) {
	b := chainBox(t)
	b.add("INBOX", "bill", "a@muster.example", "Rechnung 1", "Hallo")
	b.add("INBOX", "ad", "a@muster.example", "Post", "Gewinn!")
	b.add("INBOX", "letter", "a@muster.example", "Brief", "Hallo")
	b.add("INBOX", "other", "a@other.example", "Rechnung 2", "Gewinn!") // the rules of the folder say nothing in the inbox
	before := b.counts()
	p := b.plan()
	b.want(p, "ad INBOX > Kunden/Muster[customer] > Werbung[text]", "bill INBOX > Kunden/Muster[customer] > Belege[bills]", "letter INBOX > Kunden/Muster[customer]")
	if p.Moved != 3 || p.Summary.Get("customer") != 1 || len(p.Unmatched) != 1 || len(p.ToCreate) != 0 {
		t.Errorf("moved %d, %v, unmatched %d, create %v", p.Moved, p.Summary, len(p.Unmatched), p.ToCreate)
	}
	id := b.apply(p)
	if got := b.counts(); got["INBOX"] != 1 || got["Belege"] != 1 || got["Werbung"] != 1 || got["Kunden/Muster"] != 1 {
		t.Errorf("after the run: %v", got)
	}
	b.want(b.plan())

	runs, err := MailsOf(b.state, []RunKey{{"k", id}})
	if err != nil || len(runs) != 1 || len(runs[0].Mails) != 3 {
		t.Fatalf("log: %+v %v", runs, err)
	}
	for _, m := range runs[0].Mails {
		if want := []Hop{{"Kunden/Muster", "customer"}}; m.Subject == "Rechnung 1" && !reflect.DeepEqual(m.Via, want) {
			t.Errorf("way in the log: %+v", m.Via)
		}
	}
	u, err := UndoRun(t.Context(), goConnect(t, b.s), b.state, "k", id, nil)
	if err != nil || u.Restored != 3 || !reflect.DeepEqual(b.counts(), before) {
		t.Errorf("undo: %+v %v, folders %v", u, err, b.counts())
	}
	if p := b.plan(); p.Moved != 3 {
		t.Errorf("after undo: %s", ways(p))
	}
}

// What the owner drags into the folder goes on from there by its rules alone. What lay there before stays, however new or old.
func TestDraggedIntoFolder(t *testing.T) {
	b := chainBox(t)
	b.add("Kunden/Muster", "before", "x@y.example", "Rechnung 0", "Hallo")
	b.want(b.plan())
	b.addAt("INBOX", "old", "x@y.example", "Rechnung 1", "Hallo", b.now.AddDate(-3, 0, 0))
	b.add("INBOX", "plain", "a@other.example", "Brief", "Hallo")
	b.add("INBOX", "star", "x@y.example", "Rechnung 2", "Hallo", imap.FlagFlagged)
	for _, id := range []string{"old", "plain", "star"} {
		b.drag("INBOX", "Kunden/Muster", id)
	}
	b.since = b.now.AddDate(0, 0, -2).Format("2006-01-02") // the schedule looks at the last days only, which is meant for the inbox
	p := b.plan()
	b.want(p, "old Kunden/Muster > Belege[bills]")
	if len(p.Unmatched) != 0 || !p.Sources[len(p.Sources)-1].Own {
		t.Errorf("unmatched %d, sources %+v", len(p.Unmatched), p.Sources)
	}

	// a rule that says something else begins anew
	b.rules = compile(t, strings.Replace(chainRules, "Rechnung", "Re", 1))
	b.want(b.plan())
	b.rules = compile(t, chainRules)
	b.want(b.plan())

	// unless the owner wants those that are there sorted, too
	if err := MarkRule(b.state, "k", "Kunden/Muster", b.rules[0], b.stateOf("Kunden/Muster"), true); err != nil {
		t.Fatal(err)
	}
	b.want(b.plan(), "before Kunden/Muster > Belege[bills]", "old Kunden/Muster > Belege[bills]")
}

func (b *ruleBox) stateOf(folder string) State {
	b.t.Helper()
	s, err := goConnect(b.t, b.s).State(b.t.Context(), folder)
	if err != nil {
		b.t.Fatal(err)
	}
	return s
}

// Rules that send mails to each other, and one that sends them where they are: each mail comes to rest, and the next run leaves it there. What the owner
// drags back is new.
func TestNoCircles(t *testing.T) {
	b := newRuleBox(t, `{ "rules": [
		{ "id": "a-b", "folder": "rechnungen", "when": {}, "sources": ["A"] },
		{ "id": "b-c", "folder": "geld", "when": { "subject": "Kreis" }, "sources": ["B"] },
		{ "id": "b-b", "folder": "rechnungen", "when": {}, "sources": ["B"] },
		{ "id": "c-a", "folder": "lesen", "when": {}, "sources": ["C"] },
		{ "id": "in", "folder": "lesen", "when": { "from": "muster.example" } }
	] }`, "A", "B", "C")
	b.conf.FolderPaths = jsonObject("lesen", "A", "rechnungen", "B", "geld", "C")
	b.plan() // from now on
	b.add("INBOX", "round", "a@muster.example", "Kreis", "Hallo")
	b.add("INBOX", "same", "a@muster.example", "Brief", "Hallo")
	p := b.plan()
	b.want(p, "round INBOX > A[in] > B[a-b] > C[b-c]", "same INBOX > A[in] > B[a-b]")
	b.apply(p)
	for range 3 {
		b.want(b.plan())
	}
	b.drag("C", "A", "round")
	p = b.plan()
	b.want(p, "round A > B[a-b] > C[b-c]")
	b.apply(p)
	b.want(b.plan())
	b.drag("C", "INBOX", "round")
	b.want(b.plan(), "round INBOX > A[in] > B[a-b] > C[b-c]")
}

// Rules that ask whether a mail was read or how old it is look again at what lies in their folder in every run, and only at what can still change.
func TestWaitingInFolders(t *testing.T) {
	b := newRuleBox(t, `{ "rules": [
		{ "id": "in", "folder": "lesen", "when": { "from": "muster.example" } },
		{ "id": "seen", "folder": "geld", "when": { "read": true, "subject": "Info" }, "sources": ["A"] },
		{ "id": "old", "folder": "rechnungen", "when": { "not": { "youngerThan": "30d" }, "body": "Frist" }, "sources": ["A"] }
	] }`, "A", "Archiv", "Alt")
	b.conf.FolderPaths = jsonObject("lesen", "A", "geld", "Archiv", "rechnungen", "Alt")
	b.plan()
	b.since = "2030-01-01" // no day is late enough: only what is remembered counts
	b.add("INBOX", "info", "a@muster.example", "Info", "Hallo")
	b.add("INBOX", "term", "a@muster.example", "Brief", "Die Frist")
	b.add("INBOX", "letter", "a@muster.example", "Brief", "Hallo")
	b.want(b.plan()) // too new for the date of this run
	b.since = ""
	p := b.plan()
	b.want(p, "info INBOX > A[in]", "letter INBOX > A[in]", "term INBOX > A[in]")
	b.apply(p)
	b.want(b.plan())
	if b.texts != 3 {
		t.Errorf("%d texts read", b.texts)
	}
	b.want(b.plan())
	if b.texts != 2 { // „letter“ is done with, whatever its age; it can only be told apart from „term“ by its text
		t.Errorf("%d texts read again", b.texts)
	}

	b.read("A", "info")
	b.want(b.plan(), "info A > Archiv[seen]")
	b.now = b.now.AddDate(0, 0, 31)
	p = b.plan()
	b.want(p, "info A > Archiv[seen]", "term A > Alt[old]")
	b.apply(p)
	b.want(b.plan())
	if b.plan(); b.texts != 0 {
		t.Errorf("a mail with which nothing can happen any more was read again: %d", b.texts)
	}
}

// „älter als 30 Tage“, for the default folder and for another one: the mail lies where it is and the dry run says how long, and the first run after that
// moves it. Until then other rules take it as ever, and what lies in its folder does not count among the mails that wait in the inbox.
func TestOlderThan(t *testing.T) {
	b := newRuleBox(t, `{ "rules": [
		{ "id": "tidy", "folder": "geld", "when": { "from": "muster.example", "not": { "youngerThan": "30d" } } },
		{ "id": "bill", "folder": "rechnungen", "when": { "subject": "Rechnung" } },
		{ "id": "clear", "folder": "geld", "when": { "not": { "youngerThan": "30d" } }, "sources": ["A"] }
	] }`, "A", "Archiv", "Belege")
	b.conf.FolderPaths = jsonObject("geld", "Archiv", "rechnungen", "Belege")
	b.plan()
	day := func(n int) time.Time { return b.now.AddDate(0, 0, -n) }
	const from = "a@muster.example"
	b.addAt("INBOX", "old", from, "Brief", "Hallo", day(31))
	b.addAt("INBOX", "new", from, "Brief", "Hallo", day(12))
	b.addAt("INBOX", "bill", from, "Rechnung", "Hallo", day(12))
	b.addAt("INBOX", "other", "b@test.example", "Brief", "Hallo", day(40))
	b.addAt("A", "old-a", "b@test.example", "Brief", "Hallo", day(31))
	b.addAt("A", "new-a", "b@test.example", "Brief", "Hallo", day(29))
	p := b.plan()
	b.want(p, "bill INBOX > Belege[bill]", "old INBOX > Archiv[tidy]", "old-a A > Archiv[clear]")
	stays := func(list []StayMail) string {
		var out []string
		for _, m := range list {
			out = append(out, fmt.Sprintf("%s in %s for %d days, then %s", strings.Trim(*m.MessageID, "<>"), m.Source, int(m.Until.Sub(b.now).Hours()/24+0.5), m.Folder))
		}
		return strings.Join(out, ", ")
	}
	if got := stays(p.Waiting); got != "new@test.example in INBOX for 18 days, then Archiv" {
		t.Errorf("waiting: %s", got)
	}
	if got := stays(p.Later); got != "new-a@test.example in A for 1 days, then Archiv" {
		t.Errorf("later: %s", got)
	}
	b.apply(p)
	b.now = day(-2)
	p = b.plan()
	b.want(p, "new-a A > Archiv[clear]")
	if len(p.Waiting) != 1 || len(p.Later) != 0 {
		t.Errorf("waiting %d, later %d", len(p.Waiting), len(p.Later))
	}
	b.apply(p)
	b.now = day(-17)
	b.want(b.plan(), "new INBOX > Archiv[tidy]")
}

// A mail that waits in the inbox stays in sight of a run that looks at the last days only.
func TestWaitingBeyondTheDays(t *testing.T) {
	b := newRuleBox(t, `{ "rules": [
		{ "id": "code", "folder": "posteingang", "when": { "subject": "Info", "read": false } },
		{ "id": "info", "folder": "geld", "when": { "subject": "Info" } }
	] }`, "Archiv")
	b.conf.FolderPaths = jsonObject("geld", "Archiv")
	b.add("INBOX", "info", "a@muster.example", "Info", "Hallo")
	b.add("INBOX", "letter", "a@muster.example", "Brief", "Hallo")
	b.plan()
	b.since = "2030-01-01"
	if p := b.plan(); len(p.Waiting) != 1 || len(p.Unmatched) != 0 {
		t.Errorf("waiting %d, unmatched %d", len(p.Waiting), len(p.Unmatched))
	}
	b.read("INBOX", "info")
	b.want(b.plan(), "info INBOX > Archiv[info]") // a dry run nobody carries out
	p := b.plan()
	b.want(p, "info INBOX > Archiv[info]")
	b.apply(p)
	b.want(b.plan())
}

// The server gives new UIDs: the count begins anew, and nothing moves for it.
func TestNewUIDs(t *testing.T) {
	b := chainBox(t)
	b.plan()
	b.add("Kunden/Muster", "one", "x@y.example", "Rechnung 1", "Hallo")
	b.want(b.plan(), "one Kunden/Muster > Belege[bills]")
	b.s.Delete(t, "Kunden/Muster")
	b.s.Create(t, "Kunden/Muster")
	b.add("Kunden/Muster", "one", "x@y.example", "Rechnung 1", "Hallo")
	b.add("Kunden/Muster", "two", "x@y.example", "Rechnung 2", "Hallo")
	b.want(b.plan())
	b.add("Kunden/Muster", "three", "x@y.example", "Rechnung 3", "Hallo")
	b.want(b.plan(), "three Kunden/Muster > Belege[bills]")
}

// Another default folder: only what the owner drags there is sorted, by the rules without a folder. The inbox is left alone, but a single rule may name it.
func TestAnotherDefaultFolder(t *testing.T) {
	const src = `{ "rules": [
		{ "id": "here", "folder": "geld", "when": { "subject": "Info" }, "sources": ["INBOX"] },
		{ "id": "customer", "folder": "lesen", "when": { "from": "muster.example" } },
		{ "id": "all", "folder": "rechnungen", "when": {}, "sources": ["Bitte einsortieren"] }
	] }`
	b := newRuleBox(t, src, "Bitte einsortieren", "Kunden", "Archiv", "Rest")
	b.conf.FolderPaths = jsonObject("geld", "Archiv", "lesen", "Kunden", "rechnungen", "Rest")
	b.add("Bitte einsortieren", "there", "a@muster.example", "Brief", "Hallo")
	if err := MarkDefault(b.state, "k", "Bitte einsortieren", b.stateOf("Bitte einsortieren"), false); err != nil {
		t.Fatal(err)
	}
	b.conf.Sources = []string{"Bitte einsortieren"}
	b.plan()
	b.add("INBOX", "letter", "a@muster.example", "Brief", "Hallo")
	b.add("INBOX", "info", "a@muster.example", "Info", "Hallo")
	b.add("INBOX", "dragged", "a@muster.example", "Brief", "Hallo")
	b.add("INBOX", "stranger", "a@other.example", "Brief", "Hallo")
	b.drag("INBOX", "Bitte einsortieren", "dragged")
	b.drag("INBOX", "Bitte einsortieren", "stranger")
	p := b.plan()
	b.want(p, "dragged Bitte einsortieren > Kunden[customer]", "info INBOX > Archiv[here]") // the rule for all mails does not empty the default folder
	if len(p.Unmatched) != 1 {
		t.Errorf("unmatched %d", len(p.Unmatched))
	}
	b.apply(p)
	b.want(b.plan())

	// with the mails that lie there already
	if err := MarkDefault(b.state, "k", "Bitte einsortieren", b.stateOf("Bitte einsortieren"), true); err != nil {
		t.Fatal(err)
	}
	b.want(b.plan(), "there Bitte einsortieren > Kunden[customer]")

	b.conf.Sources = []string{"Gibt es nicht"}
	_, err := PlanAccount(t.Context(), PlanOptions{Account: "k", Conf: b.conf, Limit: 1, Client: goConnect(t, b.s), Rules: b.rules})
	if err == nil || !strings.Contains(err.Error(), "Gibt es nicht") {
		t.Errorf("a default folder that is gone: %v", err)
	}
}

// Sorting folders again goes the whole way, too: what is at the end of a chain stays, and a mail begins where the rules met it first.
func TestResortChains(t *testing.T) {
	b := chainBox(t)
	b.plan()
	b.add("INBOX", "bill", "a@muster.example", "Rechnung 1", "Hallo")
	b.add("INBOX", "letter", "a@muster.example", "Brief", "Hallo")
	b.add("INBOX", "mine", "x@y.example", "Rechnung 2", "Hallo")
	b.drag("INBOX", "Kunden/Muster", "mine")
	b.apply(b.plan())
	if got := b.counts(); got["Belege"] != 2 || got["Kunden/Muster"] != 1 {
		t.Fatalf("after the run: %v", got)
	}
	b.want(b.plan(again("Belege", "Kunden/Muster")))

	// without the rule of the folder both go back into it: one because the chain ends there, the other because it came from there
	b.rules = compile(t, strings.Replace(chainRules, `"subject": "Rechnung"`, `"subject": "Quittung"`, 1))
	b.want(b.plan(again("Belege", "Kunden/Muster")), "bill Belege > Kunden/Muster[customer]", "mine Belege > Kunden/Muster["+BackRule+"]")
}

// A folder that does not exist yet is created only for a mail that comes to rest there, and what comes to lie in it is sorted from its first mail on.
func TestChainThroughNewFolder(t *testing.T) {
	b := newRuleBox(t, `{ "rules": [
		{ "id": "in", "folder": "lesen", "when": { "from": "muster.example" } },
		{ "id": "on", "folder": "geld", "when": { "read": true }, "sources": ["Neu"] }
	] }`, "Archiv")
	b.conf.FolderPaths, b.conf.NewFolders = jsonObject("lesen", "Neu", "geld", "Archiv"), []string{"Neu"}
	b.add("INBOX", "read", "a@muster.example", "Brief", "Hallo", imap.FlagSeen)
	p := b.plan()
	b.want(p, "read INBOX > Neu[in] > Archiv[on]")
	if len(p.ToCreate) != 0 {
		t.Errorf("created on the way: %v", p.ToCreate)
	}
	b.add("INBOX", "new", "a@muster.example", "Brief", "Hallo")
	p = b.plan()
	b.want(p, "new INBOX > Neu[in]", "read INBOX > Neu[in] > Archiv[on]")
	b.apply(p)
	b.read("Neu", "new")
	b.want(b.plan(), "new Neu > Archiv[on]")
}
