package sorter

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"

	"mail-tools/internal/rules"
	"mail-tools/internal/search"
)

var unconfirmed = rules.Folder{Key: rules.UnconfirmedKey, Path: []string{"Unbestätigt"}}

// The general rules on a mail server: a code waits 15 minutes in the inbox, a link 24 hours, by the arrival there and not by the date the
// sender wrote. The first run after that sorts them like any other mail.
func TestCodesAndLinksWait(t *testing.T) {
	s, state := resortServer(t)
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	add := func(id, from, subject string, age time.Duration, date string) {
		s.AddAt(t, "INBOX", "Message-ID: <"+id+"@test.example>\r\nDate: "+date+"\r\nFrom: "+from+"\r\nTo: info@toepferei-holt.example\r\nSubject: "+subject+"\r\n\r\nHallo\r\n", now.Add(-age))
	}
	const long, soon = "Fri, 01 May 2026 10:00:00 +0000", "Mon, 01 Jun 2026 12:00:00 +0000" // both wrong
	const paypal, epic = "PayPal <service@paypal.de>", "Epic Games <help@acct.epicgames.com>"
	add("code-young", paypal, "Ihr Verifizierungscode", 15*time.Minute-time.Second, long)
	add("code-old", paypal, "Ihr Verifizierungscode", 15*time.Minute, soon)
	add("link-young", epic, "Epic Games - Email Verification", 24*time.Hour-time.Second, long)
	add("link-old", epic, "Epic Games - Email Verification", 24*time.Hour, soon)
	const canva = "Canva <no-reply@account.canva.com>" // advertises, too
	add("shop-young", canva, "Dein Anmelde-Code lautet 123456", 15*time.Minute-time.Second, long)
	add("shop-old", canva, "Dein Anmelde-Code lautet 123456", 15*time.Minute, soon)
	add("shop-discount", canva, "Dein Code für 20 % Rabatt", 0, soon)
	add("notice", epic, "Neue Anmeldung bei deinem Konto", 0, soon)
	add("nobody", "DKB <info@dkb.de>", "Ihr Sicherheitscode", 0, soon) // the rule for the sender leaves it alone
	plan := func(at time.Time, rs []*rules.Rule) *Plan {
		t.Helper()
		// Nobody is known, and no sender confirmed: without the waiting all of these would be set aside or go
		p, err := PlanAccount(t.Context(), PlanOptions{Account: beispielKonto, Limit: 100, Client: goConnect(t, s), Rules: rs, Now: at,
			Senders: search.Knowing(), Unconfirmed: unconfirmed, NewAside: true})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	where := func(p *Plan) (moves, waits []string) {
		for _, line := range planned(p) {
			id, _, _ := strings.Cut(line, "@")
			moves = append(moves, id[1:])
		}
		for _, m := range p.Waiting {
			id, _, _ := strings.Cut(*m.MessageID, "@")
			waits = append(waits, fmt.Sprintf("%s %s until %s: %q %q %q", id[1:], m.RuleID, m.Until.UTC().Format("02 15:04:05"), m.Then, m.Folder, m.Group))
		}
		slices.Sort(moves)
		slices.Sort(waits)
		return
	}
	rs := repoRules(t)
	money, orders := pathOf(t, rs, "geld-paypal-service"), pathOf(t, rs, "bestellungen-epic")
	notices, news := pathOf(t, rs, "konten-werbung-anmeldung"), pathOf(t, rs, "werbung-dienste")
	p := plan(now, rs)
	moves, waits := where(p)
	if got := strings.Join(moves, " "); got != "code-old link-old notice shop-discount shop-old" {
		t.Errorf("moved: %s", got)
	}
	if want := []string{
		`code-young anmelden-code until 01 12:00:01: "geld-paypal-service" "` + money + `" ""`,
		`link-young anmelden-link until 01 12:00:01: "bestellungen-epic" "` + orders + `" ""`,
		`nobody anmelden-code until 01 12:15:00: "gelesen-code" "` + notices + `" ""`, // and once it is read
		`shop-young anmelden-code-werbung until 01 12:00:01: "konten-werbung-anmeldung" "` + notices + `" ""`,
	}; !slices.Equal(waits, want) {
		t.Errorf("waiting:\n%s\nwant\n%s", strings.Join(waits, "\n"), strings.Join(want, "\n"))
	}
	if len(p.Unmatched) != 0 || p.BodyChecked != 0 || len(p.Stay) != 0 {
		t.Errorf("waiting mails had another turn: %d unmatched, %d read, %d stay", len(p.Unmatched), p.BodyChecked, len(p.Stay))
	}
	for _, src := range p.Sources {
		for _, it := range src.Items {
			if want := map[string]string{"code-old": money, "link-old": orders, "notice": orders, "shop-old": notices, "shop-discount": news}[strings.TrimPrefix(strings.Split(*it.MessageID, "@")[0], "<")]; it.Dest != want {
				t.Errorf("%s goes to %s", *it.MessageID, it.Dest)
			}
		}
	}

	// The run leaves them, the next one takes them
	if r, err := Apply(t.Context(), p, goConnect(t, s), state, NewRunID()); err != nil || r.Moved != 5 || s.Count(t, "INBOX") != 4 {
		t.Fatalf("apply: %+v %v, INBOX %d", r, err, s.Count(t, "INBOX"))
	}
	moves, waits = where(plan(now.Add(time.Second), rs))
	if strings.Join(moves, " ") != "code-young link-young shop-young" || len(waits) != 1 {
		t.Errorf("a second later: %q, waiting %q", moves, waits)
	}

	// With the group of the later rule switched off, the mail waits and stays after that
	if _, waits = where(plan(now, switchOff(rs, "Geld", "geld"))); len(waits) != 4 || !strings.HasSuffix(waits[0], `"geld-paypal-service" "" "Geld"`) {
		t.Errorf("group off: %q", waits)
	}
}

// While a rule keeps the mail, no rule after it has a turn, the content rules neither; what a content rule keeps waits, too.
func TestNothingElseTakesWaitingMails(t *testing.T) {
	rs := compile(t, `{ "rules": [
		{ "id": "code", "folder": "posteingang", "when": { "subject": "code", "youngerThan": "15m", "not": { "origin": "failed" } } },
		{ "id": "text-code", "folder": "posteingang", "when": { "body": "code", "youngerThan": "15m" } },
		{ "id": "bank", "folder": "geld", "when": { "from": "bank@" } },
		{ "id": "text", "folder": "spamWerbung", "when": { "body": "gewinn" } }
	] }`)
	now := time.Now()
	young, old := now.Add(-time.Minute), now.Add(-time.Hour)
	const good, bad = "dkim=pass header.d=shop.example", "dkim=none; spf=fail smtp.mailfrom=a@shop.example"
	c := &headClient{fakeClient: &fakeClient{boxes: map[string]*box{"INBOX": {uidValidity: "7", msgs: []fakeMail{
		{uid: 1, from: "bank@shop.example", subject: "code", arrived: young},
		{uid: 2, from: "bank@shop.example", subject: "code", arrived: young},
		{uid: 3, from: "a@shop.example", subject: "code", body: "gewinn", arrived: young},
		{uid: 4, from: "a@shop.example", subject: "code", body: "gewinn", arrived: old},
		{uid: 5, from: "a@shop.example", subject: "x", body: "code gewinn", arrived: young},
		{uid: 6, from: "a@shop.example", subject: "x", body: "code gewinn", arrived: old},
		{uid: 7, from: "bank@shop.example", subject: "code"}, // a server that does not say when
	}}}}, results: map[uint32]string{1: good, 2: bad, 3: good, 4: good, 5: good, 6: good, 7: good}}
	p, err := PlanAccount(t.Context(), PlanOptions{Account: "k", Limit: 100, Client: c, Rules: rs, Now: now, Judge: judgeAt("mx2f44.netcup.net", nil, nil)})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, it := range p.Sources[0].Items {
		got = append(got, fmt.Sprint(it.UID, " ", it.RuleID))
	}
	for _, m := range p.Waiting {
		got = append(got, fmt.Sprint(m.UID, " waits ", m.RuleID, " ", m.Then))
	}
	slices.Sort(got)
	// 2: the check of the sender failed, so nobody waits for its code
	if want := "1 waits code bank, 2 bank, 3 waits code , 4 text, 5 waits text-code text, 6 text, 7 bank"; strings.Join(got, ", ") != want {
		t.Errorf("got  %s\nwant %s", strings.Join(got, ", "), want)
	}
}

// Sorting a folder again brings no code back to the inbox for the rest of its minutes. In the inbox itself they wait as usual.
func TestResortDoesNotWait(t *testing.T) {
	s, _ := resortServer(t)
	rs := repoRules(t)
	money := pathOf(t, rs, "geld-paypal-service")
	s.Create(t, money)
	raw := func(id string) string {
		return "Message-ID: <" + id + "@test.example>\r\nFrom: PayPal <service@paypal.de>\r\nSubject: Ihr Verifizierungscode\r\n\r\nHallo\r\n"
	}
	s.Add(t, money, raw("filed"))
	s.Add(t, "INBOX", raw("new"))
	p, err := PlanAccount(t.Context(), PlanOptions{Account: beispielKonto, Limit: 100, Client: goConnect(t, s), Rules: rs, Folders: []string{money, "INBOX"},
		Origins: map[string]Origin{"<filed@test.example>": {First: "INBOX", Last: money}}})
	if err != nil {
		t.Fatal(err)
	}
	if len(planned(p)) != 0 || len(p.Waiting) != 1 || *p.Waiting[0].MessageID != "<new@test.example>" {
		t.Errorf("moves %q, waiting %+v", planned(p), p.Waiting)
	}
}

// Notices that are done with once they were seen: the first run after the owner has read one files it. Before that the plan says so.
func TestReadNoticesGo(t *testing.T) {
	s, state := resortServer(t)
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	const link, ended = "Hier kannst du dein Passwort zuruecksetzen.", "Wir haben die Kuendigung erhalten, der Vertrag ist beendet."
	texts := map[string]string{"link-new": link, "link-read": link, "link-read-old": link, "link-days": link + " Der Link ist 7 Tage gueltig: noch 7 Tage.",
		"contract-new": ended, "contract-read": ended, "contract-open": ended + " Offener Betrag: Bitte zahlen Sie 12,34 EUR."}
	add := func(id, from, subject string, age time.Duration, flags ...imap.Flag) {
		text := texts[id]
		if text == "" {
			text = "Hallo"
		}
		s.AddAt(t, "INBOX", "Message-ID: <"+id+"@test.example>\r\nFrom: "+from+"\r\nTo: info@toepferei-holt.example\r\nSubject: "+subject+"\r\n\r\n"+text+"\r\n", now.Add(-age), flags...)
	}
	const firm, bank = "Notizen Muster <security@notizen-muster.example>", "PayPal <service@paypal.de>"
	add("password-new", firm, "Dein Passwort wurde geändert", time.Hour)
	add("password-read", bank, "Ihr Passwort wurde geändert", time.Minute, imap.FlagSeen)
	add("password-star", bank, "Ihr Passwort wurde geändert", time.Minute, imap.FlagSeen, imap.FlagFlagged)
	add("contract-read", firm, "Bestätigung Ihrer Kündigung", time.Hour, imap.FlagSeen)
	add("contract-new", firm, "Bestätigung Ihrer Kündigung", time.Hour) // its rule asks for the text, and the plan names it all the same
	add("contract-open", firm, "Bestätigung Ihrer Kündigung", time.Hour)
	add("contract-none", firm, "Bestätigung Ihrer Kündigung", time.Hour) // the text says nothing of it
	add("link-days", firm, "Setze dein Passwort zurück", time.Hour)
	add("link-new", firm, "Setze dein Passwort zurück", time.Hour)
	add("link-read", firm, "Setze dein Passwort zurück", time.Hour, imap.FlagSeen)
	add("link-read-old", firm, "Setze dein Passwort zurück", 25*time.Hour, imap.FlagSeen)
	add("letter-read", "Karla Muster <karla@muster.example>", "Ihr Termin", time.Hour, imap.FlagSeen)
	add("locked-read", firm, "Dein Konto wurde gesperrt", time.Hour, imap.FlagSeen)
	rs := repoRules(t)
	money, notices := pathOf(t, rs, "gelesen-kuendigung"), pathOf(t, rs, "gelesen-konto")
	plan := func(o PlanOptions) *Plan {
		t.Helper()
		o.Account, o.Limit, o.Client, o.Rules, o.Now = beispielKonto, 100, goConnect(t, s), rs, now
		p, err := PlanAccount(t.Context(), o)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	p := plan(PlanOptions{})
	var got []string
	for _, it := range p.Sources[0].Items {
		got = append(got, fmt.Sprintf("%s -> %s", *it.MessageID, it.Dest))
	}
	for _, m := range p.Waiting {
		until := ""
		if !m.Until.IsZero() {
			until = m.Until.UTC().Format("02 15:04")
		}
		got = append(got, fmt.Sprintf("%s waits %q read %v, %s", *m.MessageID, until, m.Read, m.Folder))
	}
	for _, m := range p.Unmatched {
		got = append(got, *m.MessageID+" stays")
	}
	slices.Sort(got)
	want := []string{
		"<contract-new@test.example> waits \"\" read true, " + money,
		"<contract-none@test.example> stays",
		"<contract-open@test.example> stays",
		"<contract-read@test.example> -> " + money,
		"<letter-read@test.example> stays",
		"<link-days@test.example> stays",
		"<link-new@test.example> waits \"02 11:00\" read true, " + notices,
		"<link-read-old@test.example> -> " + notices,
		"<link-read@test.example> waits \"02 11:00\" read false, " + notices,
		"<locked-read@test.example> stays",
		"<password-new@test.example> waits \"\" read true, " + notices,
		"<password-read@test.example> -> " + notices,
	}
	if !slices.Equal(got, want) {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	// Marked as unread again in its folder, such a mail stays there when that folder is sorted again
	if _, err := Apply(t.Context(), p, goConnect(t, s), state, NewRunID()); err != nil {
		t.Fatal(err)
	}
	s.Add(t, notices, "Message-ID: <filed@test.example>\r\nFrom: "+firm+"\r\nSubject: Dein Passwort wurde geändert\r\n\r\nHallo\r\n")
	p = plan(PlanOptions{Folders: []string{notices}, Origins: map[string]Origin{"<filed@test.example>": {First: "INBOX", Last: notices}}})
	if p.Moved != 0 || len(p.Waiting) != 0 {
		t.Errorf("sorted again: %q, waiting %+v", planned(p), p.Waiting)
	}
}

// A rule may keep a mail until it is read; then the next one has its turn. With an age beside it in "any", it waits for both.
func TestRuleWaitsUntilRead(t *testing.T) {
	rs := compile(t, `{ "rules": [
		{ "id": "unread", "folder": "posteingang", "when": { "subject": "notice", "read": false } },
		{ "id": "either", "folder": "posteingang", "when": { "any": [{ "subject": "both", "read": false }, { "subject": "both", "youngerThan": "15m" }] } },
		{ "id": "bank", "folder": "geld", "when": { "from": "bank@" } }
	] }`)
	now := time.Now()
	c := &fakeClient{boxes: map[string]*box{"INBOX": {uidValidity: "7", msgs: []fakeMail{
		{uid: 1, from: "bank@shop.example", subject: "notice", arrived: now.Add(-time.Hour)},
		{uid: 2, from: "bank@shop.example", subject: "notice", arrived: now.Add(-time.Hour), read: true},
		{uid: 3, from: "bank@shop.example", subject: "both", arrived: now.Add(-time.Minute)},
		{uid: 4, from: "bank@shop.example", subject: "both", arrived: now.Add(-time.Minute), read: true},
		{uid: 5, from: "bank@shop.example", subject: "both", arrived: now.Add(-time.Hour), read: true},
		{uid: 6, from: "bank@shop.example", subject: "both", arrived: now.Add(-time.Hour)},
	}}}}
	p, err := PlanAccount(t.Context(), PlanOptions{Account: "k", Limit: 100, Client: c, Rules: rs, Now: now})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, it := range p.Sources[0].Items {
		got = append(got, fmt.Sprint(it.UID, " ", it.RuleID))
	}
	for _, m := range p.Waiting {
		got = append(got, fmt.Sprint(m.UID, " ", m.RuleID, " read ", m.Read, " time ", !m.Until.IsZero(), " ", m.Then))
	}
	slices.Sort(got)
	if want := "1 unread read true time false bank, 2 bank, 3 either read true time true bank, 4 either read false time true bank, 5 bank, 6 either read true time false bank"; strings.Join(got, ", ") != want {
		t.Errorf("got  %s\nwant %s", strings.Join(got, ", "), want)
	}
}
