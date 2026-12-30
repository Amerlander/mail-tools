package search

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"mail-tools/internal/rules"
	"mail-tools/internal/sendercheck"
	"mail-tools/internal/sendercheck/sendertest"
)

// senderWorld: an account at a provider whose notes nobody can read, an invented DNS and a file for the results
type senderWorld struct {
	*testing.T
	*sendertest.DNS
	j    *Judge
	file string
}

func newSenderWorld(t *testing.T) *senderWorld {
	dns, file := sendertest.New(), filepath.Join(t.TempDir(), sendercheck.FileName)
	return &senderWorld{t, dns, &Judge{account: "k", host: "imap.example.org", kept: sendercheck.Open(file), lookup: dns.Lookup}, file}
}

// received: the line of the own mail server, on top of what the sender wrote
func received(mail string, at time.Time) string {
	return "Received: from out.example by mx.provider.example; " + at.Format(time.RFC1123Z) + "\r\n" + mail
}

// letter from a@domain, as the sender wrote it
func letter(domain, subject, more string) string {
	return "From: <a@" + domain + ">\r\nSubject: " + subject + "\r\n" + more + "\r\nText\r\n"
}

func ago(days int) time.Time { return time.Now().AddDate(0, 0, -days) }

// checked: the origin once the mail was checked, as sorting does it
func (w *senderWorld) checked(mail string) Origin {
	w.Helper()
	c := w.j.Checks(time.Minute)
	m := &rules.Message{From: "<a@bank.example>", Headers: map[string]string{}}
	if strings.Contains(mail, "List-Id") {
		m.Headers["list-id"] = "<l.example>"
	}
	if c.Head([]byte(mail), m) {
		c.Mails(context.Background(), [][]byte{[]byte(mail)})
	}
	return w.j.Origin([]byte(mail), "a@bank.example")
}

// redate: the kept results get another day, as if they were checked then
func (w *senderWorld) redate(day time.Time) {
	b, err := os.ReadFile(w.file)
	if err != nil {
		w.Fatal(err)
	}
	b = []byte(strings.ReplaceAll(string(b), time.Now().Format(time.DateOnly), day.Format(time.DateOnly)))
	if err := os.WriteFile(w.file, b, 0o600); err != nil {
		w.Fatal(err)
	}
	w.j.kept = sendercheck.Open(w.file)
}

func TestJudge(t *testing.T) {
	const org = "bank.example"
	unchecked := Origin{State: OriginUnchecked, Domain: org}
	confirmed := Origin{State: OriginConfirmed, Domain: org}
	unsigned := Origin{State: OriginUnconfirmed, Domain: org, Why: WhyUnsigned}
	foreign := Origin{State: OriginUnconfirmed, Domain: org, Why: WhyForeign}
	broken := Origin{State: OriginUnconfirmed, Domain: org, Why: WhySignature}
	list := "List-Id: <l.example>\r\n"
	change := func(s string) string {
		return strings.Replace(s, "\r\nText", "\r\nText with a line of the provider", 1)
	}
	for _, c := range []struct {
		name string
		mail func(w *senderWorld) string
		want Origin
		rule string
	}{
		{"signed", func(w *senderWorld) string { return received(w.Sign(letter(org, "x", ""), org), ago(1)) }, confirmed, rules.OriginConfirmed},
		{"new, not signed", func(w *senderWorld) string { return received(letter(org, "x", ""), ago(1)) }, unsigned, rules.OriginUnsigned},
		{"old, not signed", func(w *senderWorld) string { return received(letter(org, "x", ""), ago(20)) }, unchecked, rules.OriginUnchecked},
		{"without a line of the server", func(w *senderWorld) string { return letter(org, "x", "") }, unchecked, rules.OriginUnchecked},
		{"delivered in the future", func(w *senderWorld) string { return received(letter(org, "x", ""), ago(-2)) }, unchecked, rules.OriginUnchecked},
		{"only a signature of somebody else", func(w *senderWorld) string { return received(w.Sign(letter(org, "x", ""), "mailer.example"), ago(1)) }, foreign, rules.OriginForeign},
		{"signature does not fit", func(w *senderWorld) string { return received(change(w.Sign(letter(org, "x", ""), org)), ago(1)) }, broken, rules.OriginUnsigned},
		{"signature broken by a mailing list", func(w *senderWorld) string { return received(change(w.Sign(letter(org, "x", list), org)), ago(1)) }, broken, rules.OriginForeign},
		{"key does not exist", func(w *senderWorld) string {
			w.Withdraw(org)
			return received(w.Sign(letter(org, "x", ""), org), ago(1))
		}, unsigned, rules.OriginUnsigned},
		{"DNS disturbed", func(w *senderWorld) string {
			w.Disturb(org, true)
			return received(w.Sign(letter(org, "x", ""), org), ago(1))
		}, unchecked, rules.OriginUnchecked},
		{"expired before it came", func(w *senderWorld) string { return received(w.SignUntil(letter(org, "x", ""), org, ago(3)), ago(1)) }, unsigned, rules.OriginUnsigned},
		{"expired after it came", func(w *senderWorld) string { return received(w.SignUntil(letter(org, "x", ""), org, ago(1)), ago(3)) }, unchecked, rules.OriginUnchecked},
	} {
		w := newSenderWorld(t)
		w.j.kept.PutTest("k", 10, 0)
		mail := c.mail(w)
		if got := w.checked(mail); got != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
		m := &rules.Message{From: "<a@" + org + ">", Headers: map[string]string{}}
		if strings.Contains(mail, "List-Id") {
			m.Headers["list-id"] = "<l.example>"
		}
		if got := w.j.RuleOrigin([]byte(mail), m); got != c.rule {
			t.Errorf("%s: for the rules %s, want %s", c.name, got, c.rule)
		}
	}
}

// Results stay as they were on the day of the check, however old the mail is by now; checked late, a mail can only be confirmed.
func TestJudgeLater(t *testing.T) {
	w := newSenderWorld(t)
	w.j.kept.PutTest("k", 10, 0)
	mail := received(letter("bank.example", "x", ""), ago(40))
	w.j.kept.Put([]byte(mail), sendercheck.Result{State: sendercheck.Unconfirmed, Reason: sendercheck.Unsigned})
	if got := w.j.Origin([]byte(mail), "a@bank.example").State; got != OriginUnchecked {
		t.Errorf("checked 40 days after it came: %s", got)
	}
	w.redate(ago(39))
	if got := w.j.Origin([]byte(mail), "a@bank.example").State; got != OriginUnconfirmed {
		t.Errorf("checked the day after it came: %s", got)
	}
}

// Before the mailbox has shown that it gets its mails unchanged, nothing counts as not confirmed.
func TestJudgeSelfTest(t *testing.T) {
	for _, c := range []struct {
		valid, broken int
		want          string
	}{{0, 0, OriginUnchecked}, {7, 0, OriginUnchecked}, {8, 0, OriginUnconfirmed}, {8, 2, OriginUnconfirmed}, {5, 3, OriginUnchecked}, {0, 12, OriginUnchecked}} {
		w := newSenderWorld(t)
		w.j.kept.PutTest("k", c.valid, c.broken)
		w.j.kept.PutTest("other", 20, 0)
		if got := w.checked(received(letter("bank.example", "x", ""), ago(1))).State; got != c.want {
			t.Errorf("%d valid, %d broken: %s, want %s", c.valid, c.broken, got, c.want)
		}
		if got := w.checked(received(w.Sign(letter("bank.example", "y", ""), "bank.example"), ago(1))).State; got != OriginConfirmed {
			t.Errorf("%d valid, %d broken: a valid signature is one all the same, got %s", c.valid, c.broken, got)
		}
	}
}

func TestSelfTest(t *testing.T) {
	w := newSenderWorld(t)
	var mails []string
	add := func(domain string, days int, change bool, more string) {
		m := received(w.Sign(letter(domain, fmt.Sprint(len(mails)), more), domain), ago(days))
		if change {
			m += "added\r\n"
		}
		mails = append(mails, m)
	}
	for i := range 9 {
		add(fmt.Sprintf("d%d.example", i), 2, false, "")
	}
	for range 5 {
		add("often.example", 3, true, "") // one sender counts once
	}
	add("list.example", 3, true, "List-Id: <l.example>\r\n") // and a mailing list not at all
	add("old.example", 60, true, "")
	mails = append(mails, received(letter("unsigned.example", "x", ""), ago(1)))
	var heads [][]byte
	for _, m := range mails {
		heads = append(heads, []byte(m[:strings.Index(m, "\r\n\r\n")+4]))
	}
	c, loaded := w.j.Checks(time.Minute), 0
	load := func(which []int) error {
		loaded += len(which)
		var l [][]byte
		for _, i := range which {
			l = append(l, []byte(mails[i]))
		}
		c.Mails(context.Background(), l)
		return nil
	}
	if err := c.Test(context.Background(), heads, load); err != nil {
		t.Fatal(err)
	}
	got, err := w.j.kept.Test("k")
	if err != nil || got.Valid != 9 || got.Broken != 1 || loaded != 11 {
		t.Errorf("%+v, %d loaded, %v", got, loaded, err)
	}
	if c.Test(context.Background(), heads, load); loaded != 11 {
		t.Errorf("a second test loads mails again: %d", loaded)
	}
	if c.testDue(testAge) {
		t.Error("due again on the same day")
	}
}

// What the provider notes goes first: a bad note is not made good by a signature, and mails with a note are not checked.
func TestJudgeNoteFirst(t *testing.T) {
	w := newSenderWorld(t)
	w.j.host = netcup
	w.j.kept.PutTest("k", 10, 0)
	signed := w.Sign(strings.ReplaceAll(from, "\n", "\r\n")+"\r\nText\r\n", "bank.example")
	noted := func(note string) string {
		return strings.ReplaceAll(netcupTop+"Authentication-Results: mx2f44; "+note+"\n", "\n", "\r\n") + signed
	}
	bad := noted("dkim=fail header.d=bank.example; spf=fail smtp.mailfrom=a@bank.example")
	w.j.kept.Put([]byte(bad), sendercheck.Result{State: sendercheck.Confirmed, Domain: "bank.example"})
	if got := w.checked(bad).State; got != OriginFailed {
		t.Errorf("a bad note: %s", got)
	}
	if got := w.checked(noted("dkim=none; spf=pass smtp.mailfrom=a@bank.example")).State; got != OriginUnconfirmed {
		t.Errorf("noted as unsigned: %s", got)
	}
	if asked := w.Asked(); len(asked) > 0 {
		t.Errorf("asked the DNS though there is a note: %v", asked)
	}
	forwarded := received("X-Forwarded: yes\r\n"+signed, ago(1))
	if got := w.checked(forwarded).State; got != OriginConfirmed {
		t.Errorf("forwarded, without a note that counts: %s", got)
	}
}

// The time of a run is limited, and so is what it asks.
func TestChecksLimit(t *testing.T) {
	w := newSenderWorld(t)
	mail := []byte(received(w.Sign(letter("bank.example", "x", ""), "bank.example"), ago(1)))
	hang := func(ctx context.Context, name string) ([]string, error) { <-ctx.Done(); return nil, ctx.Err() }
	c := (&Judge{account: "k", kept: w.j.kept, lookup: hang}).Checks(100 * time.Millisecond)
	t0 := time.Now()
	if c.Mails(context.Background(), [][]byte{mail}) || c.Mails(context.Background(), [][]byte{mail}) {
		t.Error("goes on after its time")
	}
	if d := time.Since(t0); d > 2*time.Second {
		t.Errorf("held up for %v", d)
	}
	if got := w.j.Origin(mail, "a@bank.example").State; got != OriginUnchecked {
		t.Errorf("not checked in time: %s", got)
	}
	if !w.j.Checks(time.Minute).Mails(context.Background(), [][]byte{mail}) || w.j.Origin(mail, "a@bank.example").State != OriginConfirmed {
		t.Error("the next run does it")
	}
	var none *Judge
	if none.Origin(mail, "a@bank.example").State != OriginUnchecked || none.Checks(time.Minute).Mails(context.Background(), nil) {
		t.Error("without a judge")
	}
}

// One click needs a signature of the sender's domain that covers both headers.
func TestJudgeUnsub(t *testing.T) {
	w := newSenderWorld(t)
	const click = "List-Unsubscribe: <https://bank.example/u>\r\nList-Unsubscribe-Post: List-Unsubscribe=One-Click\r\n"
	for _, c := range []struct {
		name, mail string
		want       int
	}{
		{"covered", received(w.Sign(letter("bank.example", "a", click), "bank.example"), ago(1)), unsubClick},
		{"added on the way", received(click+w.Sign(letter("bank.example", "b", ""), "bank.example"), ago(1)), unsubPage},
		{"signed by somebody else", received(w.Sign(letter("bank.example", "c", click), "mailer.example"), ago(1)), unsubPage},
	} {
		if kind, _ := unsubOf([]byte(c.mail), w.j, "a@bank.example"); kind != unsubPage {
			t.Errorf("%s, not checked yet: %d", c.name, kind)
		}
		w.checked(c.mail)
		if kind, _ := unsubOf([]byte(c.mail), w.j, "a@bank.example"); kind != c.want {
			t.Errorf("%s: %d, want %d", c.name, kind, c.want)
		}
	}
}

// The step after the index: new mails without a note are checked from the backup, and what was found survives a new index.
func TestIndexChecksSenders(t *testing.T) {
	dir, dns := t.TempDir(), sendertest.New()
	fx := &fixture{t: t, dataDir: dir, dbFile: filepath.Join(dir, "search-index.sqlite")}
	fx.s = New(Options{DataDir: func() (string, error) { return dir, nil }, IndexFile: func() string { return fx.dbFile }, Workers: 1,
		Hosts:        func() (map[string]string, error) { return map[string]string{kontoA: "imap.example.org"}, nil },
		SenderChecks: sendercheck.Open(filepath.Join(dir, sendercheck.FileName)), KeyLookup: dns.Lookup})
	t.Cleanup(fx.s.Close)
	const click = "List-Unsubscribe: <https://%s/u>\r\nList-Unsubscribe-Post: List-Unsubscribe=One-Click\r\n"
	add := func(folder, domain string, days int, sign bool) {
		m := "Message-ID: <" + domain + "@x>\r\nDate: " + ago(days).Format(time.RFC1123Z) + "\r\n" + letter(domain, domain, fmt.Sprintf(click, domain))
		if sign {
			m = dns.Sign(m, domain)
		}
		writeMail(t, dir, kontoA, folder, ago(days).Format("2006-01-02")+"_10-00-00 "+domain, received(m, ago(days)))
	}
	for i := range 8 {
		add("5 Lesen", fmt.Sprintf("d%d.example", i), 2, true)
	}
	add("INBOX", "unsigned.example", 1, false)
	add("INBOX", "disturbed.example", 1, true)
	add("INBOX", "ancient.example", 50, true)
	add("Spam", "spam.example", 1, true)
	dns.Disturb("disturbed.example", true)
	index := func(mode string) map[string]string {
		t.Helper()
		if _, err := fx.s.StartIndex(mode, nil); err != nil {
			t.Fatal(err)
		}
		fx.s.Idle()
		if j := fx.s.Job(); j.Status != "done" {
			b, _ := json.Marshal(j)
			t.Fatalf("%s", b)
		}
		db, err := sql.Open("sqlite", fx.dbFile)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		rows, err := db.Query(`SELECT subject, note, unsub FROM docs`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		out := map[string]string{}
		for rows.Next() {
			var subject string
			var note, unsub int
			if err := rows.Scan(&subject, &note, &unsub); err != nil {
				t.Fatal(err)
			}
			out[subject] = fmt.Sprint(note, unsub)
		}
		return out
	}
	good, open := fmt.Sprint(noteConfirmed, unsubClick), fmt.Sprint(noteNone, unsubPage)
	expect := func(what string, got map[string]string, want map[string]string) {
		t.Helper()
		for s, w := range want {
			if got[s] != w {
				t.Errorf("%s, %s: %s, want %s", what, s, got[s], w)
			}
		}
	}
	got := index("aktualisieren")
	// An old one is checked once, when it comes into the index
	expect("first", got, map[string]string{"d0.example": good, "d7.example": good, "unsigned.example": open, "disturbed.example": open, "spam.example": open})
	if test, _ := fx.s.o.SenderChecks.Test(kontoA); !test.Sound() {
		t.Errorf("self-test: %+v", test)
	}
	if asked := dns.Asked(); slices.Contains(asked, "spam.example") || slices.Contains(asked, "unsigned.example") || !slices.Contains(asked, "disturbed.example") {
		t.Errorf("asked: %v", asked)
	}

	dns.Disturb("disturbed.example", false)
	expect("second", index("aktualisieren"), map[string]string{"d0.example": good, "disturbed.example": good, "unsigned.example": open})
	if asked := dns.Asked(); !slices.Equal(asked, []string{"disturbed.example"}) {
		t.Errorf("asked again: %v", asked)
	}
	for i := range 8 {
		dns.Withdraw(fmt.Sprintf("d%d.example", i))
	}
	expect("a new index", index("neu"), map[string]string{"d0.example": good, "disturbed.example": good, "unsigned.example": open})
}
