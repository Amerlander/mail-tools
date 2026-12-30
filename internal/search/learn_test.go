package search

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"mail-tools/internal/sendercheck"
	"mail-tools/internal/sendercheck/sendertest"
)

// learnWorld: an account at a provider nobody knows, whose mailbox is made of the mails added
type learnWorld struct {
	*senderWorld
	mails []string // the newest last
	at    time.Time
}

func newLearnWorld(t *testing.T) *learnWorld {
	w := &learnWorld{senderWorld: newSenderWorld(t), at: ago(60)}
	w.j.places = OpenPlaces(filepath.Join(t.TempDir(), PlacesFile))
	return w
}

// deliver puts the lines of a provider on top of a mail. {date} is when it came, {from} the server it came from.
func deliver(top, mail, server string, at time.Time) string {
	r := strings.NewReplacer("\r\n", "\r\n", "\n", "\r\n", "{date}", at.Format(time.RFC1123Z), "{from}", server)
	return r.Replace(top) + mail
}

// The lines of some providers, {note} in the place of the note. The first is like Netcup, the second like Strato, the third like Gmail.
const (
	likeBelow = "Return-Path: <a@x.example>\nReceived: from {from} ({from} [198.51.100.7])\n\tby mx3.post.example (Postfix) with ESMTPS id A; {date}\n{note}"
	likeAbove = "{note}Received-SPF: pass\nReceived: from {from}\n\tby in.anstalt.example (X 1.0) with ESMTPS id x1; {date}\n"
	likeInner = "Received: by 2002:a05:6402:1d:b0:5e7:aaaa with SMTP id q1; {date}\nX-Received: by 2002:a17:907:1:: with SMTP id x\n" +
		"Received: from {from} ({from}. [198.51.100.7])\n\tby mx.gross.example with ESMTPS id z1; {date}\nReceived-SPF: pass (gross.example: 198.51.100.7)\n{note}"
	likeLMTP = "Received: from mail.haus.example ([127.0.0.1])\n\tby mail.haus.example with LMTP id 1; {date}\nAuthentication-Results: x\n{note}" +
		"Received: from {from} ({from} [198.51.100.7])\n\tby mail.haus.example (Postfix) with ESMTPS id B; {date}\n"
)

func note(id, result string) string { return "Authentication-Results: " + id + ";\n\t" + result + "\n" }

// add mails, one an hour, each from the next of so many domains. note gives the lines for {note}, by the number of the mail.
func (w *learnWorld) add(n, domains int, top string, signed bool, note func(i int, domain string) string) {
	for i := range n {
		w.at = w.at.Add(time.Hour)
		d := fmt.Sprintf("d%d.example", i%domains)
		mail := letter(d, fmt.Sprint(len(w.mails)), "")
		if signed {
			mail = w.Sign(mail, d)
		}
		w.mails = append(w.mails, deliver(strings.ReplaceAll(top, "{note}", note(i, d)), mail, "out."+d, w.at))
	}
}

func (w *learnWorld) learn() Learned {
	w.Helper()
	var heads [][]byte
	for _, m := range slices.Backward(w.mails) {
		heads = append(heads, []byte(m[:strings.Index(m, "\r\n\r\n")+4]))
	}
	c := w.j.Checks(time.Minute)
	if err := c.Learn(context.Background(), heads, func(which []int) error {
		var l [][]byte
		for _, i := range which {
			l = append(l, []byte(w.mails[len(w.mails)-1-i]))
		}
		c.Mails(context.Background(), l)
		return nil
	}); err != nil {
		w.Fatal(err)
	}
	l, err := w.j.places.Get("k")
	if err != nil {
		w.Fatal(err)
	}
	return l
}

func good(id string) func(int, string) string {
	return func(_ int, d string) string {
		return note(id, "dkim=pass header.d="+d+"; spf=pass smtp.mailfrom=a@"+d)
	}
}

func none(int, string) string { return "" }

func TestLearnPlaces(t *testing.T) {
	first := dayOf(ago(60).Add(time.Hour))
	for _, c := range []struct {
		name string
		top  string
		note func(int, string) string
		want Place
	}{
		{"short name of the server, below", likeBelow, good("mx3"), Place{Name: nameLabel, Server: "post.example", Below: true, First: first}},
		{"full name", likeBelow, good("MX3.post.example"), Place{Name: nameServer, Server: "post.example", Below: true, First: first}},
		{"name in the domain", likeBelow, good("post.example"), Place{Name: nameDomain, Server: "post.example", Below: true, First: first}},
		{"a name of its own, above", likeAbove, good("anstalt-mail.example"), Place{Name: "anstalt-mail.example", Server: "anstalt.example", First: first}},
		{"below an inner line", likeInner, good("mx.gross.example"), Place{Name: nameServer, Server: "gross.example", Inner: true, Below: true, First: first}},
		{"above, under an inner line", likeLMTP, good("mail.haus.example"), Place{Name: nameServer, Server: "haus.example", Inner: true, First: first}},
	} {
		w := newLearnWorld(t)
		w.add(30, 10, c.top, true, c.note)
		if l := w.learn(); l.State != NotesLearned || len(l.Places) != 1 || l.Places[0] != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, l, c.want)
		}
		// It counts for a mail that was not there while learning, and a forged one elsewhere does not
		mail := letter("bank.example", "x", "")
		for forged, want := range map[string]string{"": OriginConfirmed, note("mx.other.example", "dkim=pass header.d=bank.example"): OriginConfirmed} {
			raw := deliver(strings.ReplaceAll(c.top, "{note}", c.note(0, "bank.example")), strings.ReplaceAll(forged, "\n", "\r\n")+mail, "out.bank.example", time.Now())
			if got := w.j.Origin([]byte(raw), "a@bank.example").State; got != want {
				t.Errorf("%s: %s, want %s", c.name, got, want)
			}
		}
		unsigned := deliver(strings.ReplaceAll(c.top, "{note}", strings.ReplaceAll(c.note(0, "bank.example"), "dkim=pass", "dkim=none")),
			strings.ReplaceAll(c.note(0, "bank.example"), "\n", "\r\n")+mail, "out.bank.example", time.Now())
		if got := w.j.Origin([]byte(unsigned), "a@bank.example").State; got != OriginUnconfirmed {
			t.Errorf("%s, forged below the genuine one: %s", c.name, got)
		}
	}
}

func TestLearnNothing(t *testing.T) {
	// some: forged in the first so many of ten
	some := func(k int, f func(int, string) string) func(int, string) string {
		return func(i int, d string) string {
			if i%10 < k {
				return f(i, d)
			}
			return ""
		}
	}
	for _, c := range []struct {
		name  string
		build func(w *learnWorld)
		want  string
	}{
		{"no notes at all", func(w *learnWorld) { w.add(40, 10, likeBelow, true, none) }, NotesNone},
		{"forged in many mails", func(w *learnWorld) { w.add(100, 10, likeBelow, true, some(8, good("mx3"))) }, NotesNone},
		{"forged in all, and none is signed", func(w *learnWorld) { w.add(40, 10, likeBelow, false, good("mx3")) }, NotesNone},
		{"forged in all, signatures broken", func(w *learnWorld) {
			w.at = ago(5)
			w.add(40, 10, likeBelow, true, good("mx3"))
			for i := range w.mails {
				w.mails[i] += "changed\r\n"
			}
		}, NotesNone},
		{"with a name that does not fit the server", func(w *learnWorld) { w.add(40, 10, likeBelow, true, good("strato.com")) }, NotesNone},
		{"further down, where the sender writes", func(w *learnWorld) {
			w.add(40, 10, likeBelow, true, func(i int, d string) string { return "X-Mailer: x\n" + good("mx3")(i, d) })
		}, NotesNone},
		{"below a line of the sender's own", func(w *learnWorld) {
			w.add(40, 10, likeBelow, true, func(i int, d string) string {
				return "Received: from x.example by mx3.post.example; Tue, 1 Dec 2026 10:00:00 +0100\n" + good("mx3")(i, d)
			})
		}, NotesNone},
		{"that never confirm what is signed", func(w *learnWorld) {
			w.add(40, 10, likeBelow, true, func(_ int, d string) string { return note("mx3", "spf=pass smtp.mailfrom=a@"+d) })
		}, NotesNone},
		{"too few mails", func(w *learnWorld) { w.add(19, 10, likeBelow, true, good("mx3")) }, NotesFew},
		{"too few domains", func(w *learnWorld) { w.add(60, 7, likeBelow, true, good("mx3")) }, NotesFew},
		{"too few signed mails", func(w *learnWorld) {
			w.add(10, 5, likeBelow, true, good("mx3"))
			w.add(30, 10, likeBelow, false, func(_ int, d string) string { return note("mx3", "dkim=none") })
		}, NotesFew},
		{"empty", func(w *learnWorld) {}, NotesFew},
	} {
		w := newLearnWorld(t)
		c.build(w)
		if l := w.learn(); l.State != c.want || len(l.Places) > 0 {
			t.Errorf("%s: %+v, want %s", c.name, l, c.want)
		}
	}
}

// Without an answer of the DNS there is no result, and the next run tries again.
func TestLearnWithoutDNS(t *testing.T) {
	w := newLearnWorld(t)
	w.add(30, 10, likeBelow, true, good("mx3"))
	for i := range 10 {
		w.Disturb(fmt.Sprintf("d%d.example", i), true)
	}
	if l := w.learn(); l.State != "" || !w.j.Checks(time.Minute).learnDue(false) {
		t.Errorf("DNS disturbed: %+v", l)
	}
	for i := range 10 {
		w.Disturb(fmt.Sprintf("d%d.example", i), false)
	}
	if l := w.learn(); l.State != NotesLearned || w.j.Checks(time.Minute).learnDue(true) {
		t.Errorf("DNS back: %+v", l)
	}
}

// Mails that take a detour within the provider are no reason not to learn the place, and a note directly below their line does not count.
func TestLearnDetour(t *testing.T) {
	w := newLearnWorld(t)
	const detour = "Received: by mx3.post.example (Postfix, from userid 30) id 1; {date}\n{note}"
	w.add(30, 1, detour, true, none)
	w.add(30, 10, likeBelow, true, good("mx3"))
	if l := w.learn(); l.State != NotesLearned {
		t.Fatalf("%+v", l)
	}
	for name, top := range map[string]string{"by a script on the server": detour,
		"by a neighbour": strings.ReplaceAll(likeBelow, "from {from} ({from}", "from web1.post.example (web1.post.example")} {
		raw := deliver(strings.ReplaceAll(top, "{note}", good("mx3")(0, "bank.example")), letter("bank.example", "x", ""), "x", time.Now())
		if got := w.j.Origin([]byte(raw), "a@bank.example").State; got == OriginConfirmed {
			t.Errorf("%s: %s", name, got)
		}
	}
}

// The provider stops writing its note, later it writes it elsewhere.
func TestLearnStops(t *testing.T) {
	w := newLearnWorld(t)
	forged := func(at time.Time) string {
		raw := deliver(strings.ReplaceAll(likeBelow, "{note}", good("mx3")(0, "bank.example")), letter("bank.example", "x", ""), "out.bank.example", at)
		return w.j.Origin([]byte(raw), "a@bank.example").State
	}
	w.add(30, 10, likeBelow, true, good("mx3"))
	early := w.at
	if l := w.learn(); l.State != NotesLearned {
		t.Fatalf("%+v", l)
	}
	w.at = ago(40)
	w.add(1, 1, likeBelow, true, none)
	if l := w.learn(); l.open() == nil {
		t.Errorf("one mail without a note: %+v", l)
	}
	w.add(14, 10, likeBelow, true, none)
	l := w.learn()
	if l.State == NotesLearned || len(l.Places) != 1 || l.Places[0].Last != dayOf(ago(41).Add(time.Hour)) {
		t.Fatalf("stopped: %+v", l)
	}
	if got := forged(early); got != OriginConfirmed {
		t.Errorf("a mail from before: %s", got)
	}
	if got := forged(w.at); got == OriginConfirmed {
		t.Errorf("a forged note after the end counts")
	}

	w.at = ago(20)
	w.add(30, 10, "{note}"+strings.ReplaceAll(likeBelow, "{note}", ""), true, good("post.example"))
	l = w.learn()
	if l.State != NotesLearned || len(l.Places) != 2 || l.Places[1].Below || l.Places[1].Name != nameDomain || l.Places[1].Last != "" {
		t.Errorf("learned anew: %+v", l)
	}
	if got := forged(w.at); got == OriginConfirmed {
		t.Error("the old place counts again")
	}

	// From now on an inner line stands on top, so that no mail looks as before
	w.add(60, 10, "Received: by store.post.example with LMTP id 1; {date}\n"+likeBelow, true, good("post.example"))
	l = w.learn()
	if l.State != NotesLearned || len(l.Places) != 3 || l.Places[1].Last == "" || !l.Places[2].Inner {
		t.Errorf("other lines: %+v", l)
	}
}

// In the backup the place is followed back in time: over days when the note stood there too, not over a gap.
func TestPlaceHistory(t *testing.T) {
	p := Place{Name: nameLabel, Server: "post.example", Below: true, First: "2026-12-01"}
	var s []sighting
	at := func(day string) time.Time { x, _ := time.Parse(time.DateOnly, day); return x.Add(12 * time.Hour) }
	fill := func(from, to string, hit bool) {
		for x := at(from); !x.After(at(to)); x = x.AddDate(0, 0, 1) {
			s = append(s, sighting{at: x, org: fmt.Sprintf("d%d.example", len(s)%9), hit: hit})
		}
	}
	fill("2026-10-10", "2026-12-20", true)
	fill("2026-10-08", "2026-10-09", false) // for two days
	fill("2026-03-01", "2026-10-07", true)
	s = append(s, sighting{at: at("2026-06-01"), org: "one.example"}) // a single one
	fill("2026-02-01", "2026-02-28", false)
	fill("2026-01-20", "2026-01-31", true) // too few
	got := p.history(s, nil)
	a, b := p, p
	a.First, a.Last, b.First = "2026-03-01", "2026-10-07", "2026-10-10"
	if !slices.Equal(got, []Place{a, b}) {
		t.Errorf("%+v", got)
	}
}

func TestHopOf(t *testing.T) {
	for v, want := range map[string]hop{
		"from out.bank.example (out.bank.example [198.51.100.7]) by mx3.post.example (Postfix) with ESMTPS id A; x": hopOutside,
		"from [127.0.0.1] (dsl.example.org [198.51.100.7]) by mx3.post.example with ESMTPSA id A; x":                hopOutside,
		"from a (unknown [198.51.100.7]) by mx3.post.example (Postfix) with ESMTP id A; x":                          hopOutside, // a greeting that names nothing
		"from out.bank.example by smtpin.post.example (X 1) with ESMTPS id A; x":                                    hopOutside,
		"from web1.post.example (web1.post.example [198.51.100.8]) by mx3.post.example with ESMTPS id A; x":         hopNear,
		"from mx3.post.example (dsl.example.org [198.51.100.7]) by mx3.post.example with ESMTP id A; x":             hopNear,
		"by mx3.post.example (Postfix, from userid 30) id A; x":                                                     hopInner,
		"from localhost by mx3.post.example with SpamAssassin (version 3.4.6); x":                                   hopInner,
		"from filter (unknown [10.0.0.5]) by mx3.post.example with ESMTP id A; x":                                   hopInner,
		"from mx3.post.example by mx3.post.example with LMTP id A; x":                                               hopInner,
	} {
		if got := hopOf(v); got != want {
			t.Errorf("%s: %d, want %d", v, got, want)
		}
	}
}

func TestPlaceStore(t *testing.T) {
	file := filepath.Join(t.TempDir(), "x", PlacesFile)
	s := OpenPlaces(file)
	if l, err := s.Get("anna@bank.example"); err != nil || l.State != "" {
		t.Errorf("without a file: %+v, %v", l, err)
	}
	want := Learned{NotesLearned, "2026-12-27", []Place{{Name: nameLabel, Server: "post.example", First: "2026-01-01"}}}
	if err := s.Put("anna@bank.example", want); err != nil {
		t.Fatal(err)
	}
	if err := OpenPlaces(file).Put("other", Learned{State: NotesFew}); err != nil { // another process
		t.Fatal(err)
	}
	if l, _ := s.Get("other"); l.State != NotesFew {
		t.Errorf("what another process wrote: %+v", l)
	}
	if l, _ := s.Get("anna@bank.example"); fmt.Sprint(l) != fmt.Sprint(want) {
		t.Errorf("%+v", l)
	}
	if b, _ := os.ReadFile(file); strings.Contains(string(b), "anna") {
		t.Errorf("an address in the file: %s", b)
	}
	os.WriteFile(file, []byte("{damaged"), 0o600)
	if l, err := s.Get("other"); err != nil || l.State != "" {
		t.Errorf("damaged: %+v, %v", l, err)
	}
}

// The step after the index learns from the backup, enters what the notes say about old mails too, and does so once.
func TestIndexLearnsNotes(t *testing.T) {
	dir, dns := t.TempDir(), sendertest.New()
	places := OpenPlaces(filepath.Join(dir, PlacesFile))
	fx := &fixture{t: t, dataDir: dir, dbFile: filepath.Join(dir, "search-index.sqlite")}
	fx.s = New(Options{DataDir: func() (string, error) { return dir, nil }, IndexFile: func() string { return fx.dbFile }, Workers: 1,
		Hosts:        func() (map[string]string, error) { return map[string]string{kontoA: "imap.example.org"}, nil },
		SenderChecks: sendercheck.Open(filepath.Join(dir, sendercheck.FileName)), KeyLookup: dns.Lookup, SenderNotes: places})
	t.Cleanup(fx.s.Close)
	add := func(folder, name, domain string, days int, note string) {
		at := ago(days)
		m := dns.Sign("Message-ID: <"+name+"@x>\r\nDate: "+at.Format(time.RFC1123Z)+"\r\n"+letter(domain, name, ""), domain)
		writeMail(t, dir, kontoA, folder, at.Format("2006-01-02")+"_10-00-00 "+name, deliver(strings.ReplaceAll(likeBelow, "{note}", note), m, "out."+domain, at))
	}
	for i := range 24 {
		d := fmt.Sprintf("d%d.example", i%8)
		add("INBOX", fmt.Sprintf("m%d", i), d, 10*i+1, good("mx3")(0, d))
	}
	index := func() map[string]int {
		t.Helper()
		if _, err := fx.s.StartIndex("aktualisieren", nil); err != nil {
			t.Fatal(err)
		}
		fx.s.Idle()
		if j := fx.s.Job(); j.Status != "done" {
			b, _ := json.Marshal(j)
			t.Fatalf("%s", b)
		}
		db, err := openRead(fx.dbFile)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		rows, err := db.QueryContext(context.Background(), `SELECT subject, note FROM docs`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		out := map[string]int{}
		for rows.Next() {
			var s string
			var n int
			if err := rows.Scan(&s, &n); err != nil {
				t.Fatal(err)
			}
			out[s] = n
		}
		return out
	}
	for d := range 2 { // the keys of these mails are gone, only the note can tell
		dns.Withdraw(fmt.Sprintf("d%d.example", d))
	}
	if got := index(); got["m23"] == noteConfirmed { // only 6 domains can be compared
		t.Errorf("too few to compare: %v", got)
	}
	if l, _ := places.Get(kontoA); l.State != NotesFew {
		t.Errorf("%+v", l)
	}
	for i := range 3 {
		d := fmt.Sprintf("new%d.example", i)
		add("INBOX", "n"+fmt.Sprint(i), d, 1, good("mx3")(0, d))
	}
	if got := index(); got["m23"] != noteConfirmed || got["m0"] != noteConfirmed || got["n0"] != noteConfirmed {
		t.Errorf("learned: %v", got)
	}
	// Older mails come into the backup: the first day moves back, but not over the gap that shows in the spam
	for i := range 40 {
		d := fmt.Sprintf("d%d.example", i%8)
		add("Archiv", fmt.Sprintf("o%d", i), d, 300+i, good("mx3")(0, d))
	}
	add("Spam", "s0", "d1.example", 320, "")
	add("Spam", "s1", "d1.example", 321, "")
	got := index()
	if got["o0"] != noteConfirmed || got["o19"] != noteConfirmed || got["o20"] != noteNone || got["o21"] != noteNone || got["o39"] != noteNone {
		t.Errorf("older mails: %v", got)
	}
	l, _ := places.Get(kontoA)
	if len(l.Places) != 1 || l.Places[0].First != dayOf(ago(319)) {
		t.Errorf("first day: %+v, want %s", l, dayOf(ago(319)))
	}
	before, _ := os.Stat(places.file)
	index()
	if after, _ := os.Stat(places.file); !after.ModTime().Equal(before.ModTime()) {
		t.Error("looked through again without a reason")
	}
}

// The fixed rules for Netcup, Strato and Gmail against what is learned without them, on the real backup: MAIL_TOOLS_REAL_DATA=1
// MAIL_TOOLS_HOME=<data folder> go test -v -run TestLearnReal ./internal/search. It only reads there, and it asks the real DNS.
func TestLearnReal(t *testing.T) {
	home := os.Getenv("MAIL_TOOLS_HOME")
	if os.Getenv("MAIL_TOOLS_REAL_DATA") == "" || home == "" {
		t.Skip("only with MAIL_TOOLS_REAL_DATA=1 and MAIL_TOOLS_HOME")
	}
	data, dir := filepath.Join(home, "MAIL"), t.TempDir()
	copyFile(t, filepath.Join(data, "search-index.sqlite"), filepath.Join(dir, "index.sqlite"))
	b, err := os.ReadFile(filepath.Join(home, "accounts.json"))
	if err != nil {
		t.Fatal(err)
	}
	var accounts map[string]struct {
		Imap struct{ Host string }
	}
	if err := json.Unmarshal(b, &accounts); err != nil {
		t.Fatal(err)
	}
	db, err := openWrite(filepath.Join(dir, "index.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	w, err := newWriter(context.Background(), db)
	if err != nil {
		t.Fatal(err)
	}
	defer w.close()
	x := &indexRun{ctx: context.Background(), IndexOptions: IndexOptions{DataDir: data, // without Hosts: every provider is unknown
		SenderChecks: sendercheck.Open(filepath.Join(dir, sendercheck.FileName)), SenderNotes: OpenPlaces(filepath.Join(dir, PlacesFile))}}
	list, err := x.docAccounts(db)
	if err != nil {
		t.Fatal(err)
	}
	for nr, a := range list {
		j := x.judge(a)
		if err := x.look(db, j.Checks(time.Minute)); err != nil {
			t.Fatal(err)
		}
		if err := x.applyPlaces(db, w, j); err != nil {
			t.Fatal(err)
		}
		l, _ := x.SenderNotes.Get(a)
		places, _ := json.Marshal(l.Places)
		docs, err := x.noteDocs(db, a)
		if err != nil {
			t.Fatal(err)
		}
		fixed := &Judge{account: a, host: accounts[a].Imap.Host}
		var mu sync.Mutex
		compared, differ := 0, map[string]int{}
		parallel(x.ctx, stepReaders, len(docs), func(i int) {
			head, err := os.ReadFile(filepath.Join(data, a, filepath.FromSlash(docs[i].eml)))
			if err != nil {
				return
			}
			h := headerLines(head)
			at, ok := delivered(h)
			if !ok || len(l.at(at)) == 0 {
				return
			}
			f, g := fixed.noted(h, docs[i].address), j.noted(h, docs[i].address)
			mu.Lock()
			defer mu.Unlock()
			if compared++; f != g {
				differ[f.State+" -> "+g.State+", "+dayOf(at)]++
			}
		})
		t.Logf("account %d at %s: %s %s\n%d of %d mails compared, different: %v", nr+1, accounts[a].Imap.Host, l.State, places, compared, len(docs), differ)
	}
}

func copyFile(t *testing.T, from, to string) {
	t.Helper()
	b, err := os.ReadFile(from)
	if err == nil {
		err = os.WriteFile(to, b, 0o600)
	}
	if err != nil {
		t.Fatal(err)
	}
}
