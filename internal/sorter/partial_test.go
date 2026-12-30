package sorter

import (
	"slices"
	"testing"
	"time"

	"mail-tools/internal/rules"
)

// only: a look between two runs, at what came in since these states.
func (b *ruleBox) only(since map[string]State) func(*PlanOptions) {
	return func(o *PlanOptions) {
		o.New = map[string]uint32{}
		for path, s := range since {
			o.New[path] = s.Next
		}
	}
}

func (b *ruleBox) states(folders ...string) map[string]State {
	out := map[string]State{}
	for _, f := range folders {
		out[f] = b.stateOf(f)
	}
	return out
}

// Only the new mails of these folders move, by the same rules as ever, and what the runs remember of all others stays as it was.
func TestLookBetweenRuns(t *testing.T) {
	b := newRuleBox(t, `{ "rules": [
		{ "id": "bills", "folder": "rechnungen", "when": { "subject": "Rechnung" }, "sources": ["Kunden"] },
		{ "id": "seen", "folder": "geld", "when": { "read": true }, "sources": ["Kunden"] },
		{ "id": "customer", "folder": "lesen", "when": { "from": "muster.example" } },
		{ "id": "news", "folder": "geld", "when": { "from": "news.example", "read": true } }
	] }`, "Kunden", "Belege", "Archiv")
	b.conf.FolderPaths = jsonObject("lesen", "Kunden", "rechnungen", "Belege", "geld", "Archiv")
	b.plan()
	b.add("INBOX", "waits", "a@news.example", "Neues", "Hallo")
	b.add("Kunden", "lies", "x@y.example", "Brief", "Hallo")
	b.want(b.plan())
	remembered := func() (open, done []uint32) {
		w, err := ReadWatch(b.state, "k")
		if err != nil {
			t.Fatal(err)
		}
		return w.folders["INBOX"].Open, w.folders["Kunden"].Done
	}
	open, _ := remembered()
	if len(open) != 1 {
		t.Fatalf("waiting: %v", open)
	}

	since := b.states("INBOX", "Kunden")
	b.want(b.plan(b.only(since))) // nothing new, though "n:*" names the last mail then
	b.read("INBOX", "waits")
	b.read("Kunden", "lies")
	b.add("INBOX", "waits2", "a@news.example", "Neues", "Hallo")
	b.add("INBOX", "drag", "x@y.example", "Rechnung 1", "Hallo")
	b.add("INBOX", "bill", "a@muster.example", "Rechnung 2", "Hallo")
	b.drag("INBOX", "Kunden", "drag")
	b.want(b.plan(b.only(map[string]State{"Kunden": since["Kunden"]})), "drag Kunden > Belege[bills]")
	p := b.plan(b.only(since))
	b.want(p, "bill INBOX > Kunden[customer] > Belege[bills]", "drag Kunden > Belege[bills]")
	if !p.Partial {
		t.Error("the plan does not say that it is partial")
	}
	if open, _ := remembered(); len(open) != 2 {
		t.Errorf("both mails wait, remembered: %v", open)
	}
	b.apply(p)
	b.want(b.plan(b.only(since)))
	b.want(b.plan(), "lies Kunden > Archiv[seen]", "waits INBOX > Archiv[news]") // the next run looks at everything
}

// Mails that somebody just took back stay for now, and those before the folder became the default one stay for good.
func TestLookLeavesMails(t *testing.T) {
	b := chainBox(t)
	b.plan()
	since := b.states("INBOX")
	b.add("INBOX", "a", "a@muster.example", "Brief", "Hallo")
	b.add("INBOX", "b", "a@muster.example", "Brief", "Hallo")
	before := time.Now()
	p := b.plan(b.only(since))
	b.want(p, "a INBOX > Kunden/Muster[customer]", "b INBOX > Kunden/Muster[customer]")
	id := b.apply(p)
	b.add("INBOX", "c", "a@muster.example", "Brief", "Hallo")
	if _, err := UndoRun(t.Context(), goConnect(t, b.s), b.state, "k", id, nil); err != nil {
		t.Fatal(err)
	}
	leave, err := UndoneSince(b.state, before)
	if err != nil || len(leave) != 2 || !leave["<a@test.example>"] {
		t.Fatalf("undone: %v %v", leave, err)
	}
	b.want(b.plan(b.only(since), func(o *PlanOptions) { o.Leave = leave }), "c INBOX > Kunden/Muster[customer]")
	if leave, err := UndoneSince(b.state, time.Now().Add(2*time.Second)); err != nil || len(leave) > 0 {
		t.Errorf("later: %v %v", leave, err)
	}
	if err := MarkDefault(b.state, "k", "INBOX", b.stateOf("INBOX"), false); err != nil {
		t.Fatal(err)
	}
	b.want(b.plan(b.only(since)))
}

func TestLookKeepsSuggestions(t *testing.T) {
	b := newRuleBox(t, `{ "rules": [ { "id": "club", "folder": "lesen", "suggest": true, "when": { "from": "club.example" } } ] }`, "Verein")
	b.conf.FolderPaths = jsonObject("lesen", "Verein")
	record := func(p *Plan) (ids []string) {
		t.Helper()
		if err := RecordSuggestions(b.state, p, b.conf); err != nil {
			t.Fatal(err)
		}
		all, err := Suggestions(b.state, b.now)
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range all["k"] {
			ids = append(ids, x.MessageID)
		}
		slices.Sort(ids)
		return ids
	}
	b.add("INBOX", "a", "x@club.example", "Fest", "Hallo")
	record(b.plan())
	since := b.states("INBOX")
	b.add("INBOX", "b", "x@club.example", "Fest", "Hallo")
	want := []string{"<a@test.example>", "<b@test.example>"}
	for range 2 {
		if got := record(b.plan(b.only(since))); !slices.Equal(got, want) {
			t.Errorf("suggested: %v", got)
		}
	}
	if err := KeepSuggested(b.state, "k", want[1:], true); err != nil {
		t.Fatal(err)
	}
	if got := record(b.plan(b.only(since))); !slices.Equal(got, want[:1]) {
		t.Errorf("one is to stay in the inbox: %v", got)
	}
}

func TestWatchedFolders(t *testing.T) {
	b := chainBox(t)
	list, err := goConnect(t, b.s).ListFolders(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	got, err := WatchedFolders(list, b.rules, b.conf, rules.Folders{}.Unconfirmed())
	if err != nil || !slices.Equal(got, []string{"INBOX", "Kunden/Muster"}) {
		t.Errorf("%v %v", got, err)
	}
}
