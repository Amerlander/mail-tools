package rules

import (
	"encoding/json"
	"io/fs"
	"slices"
	"strings"
	"testing"
	"time"

	"mail-tools/internal/jsonx"
)

func TestYoungerThan(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		when string
		age  time.Duration
		want bool
	}{
		{`{ "youngerThan": "15m" }`, 0, true},
		{`{ "youngerThan": "15m" }`, 15*time.Minute - time.Second, true},
		{`{ "youngerThan": "15m" }`, 15 * time.Minute, false},
		{`{ "youngerThan": "15m" }`, -time.Minute, true}, // the clock of the server is ahead
		{`{ "youngerThan": "24h" }`, 24*time.Hour - time.Second, true},
		{`{ "youngerThan": "24h" }`, 24 * time.Hour, false},
		{`{ "youngerThan": "7d" }`, 6 * 24 * time.Hour, true},
		{`{ "not": { "youngerThan": "7d" } }`, 8 * 24 * time.Hour, true},
	} {
		// The date the sender wrote says something else, and does not matter
		m := &Message{Now: now, Arrived: now.Add(-c.age), Date: now.Add(c.age - 48*time.Hour)}
		if got := when(t, c.when).Matches(m); got != c.want {
			t.Errorf("%s after %s: %v", c.when, c.age, got)
		}
	}
	if when(t, `{ "youngerThan": "7d" }`).Matches(&Message{Date: time.Now()}) {
		t.Error("young though nobody knows when it arrived")
	}
	if !when(t, `{ "youngerThan": "15m" }`).Matches(&Message{Arrived: time.Now()}) {
		t.Error("without Now it is the clock that counts")
	}
}

func TestAgeText(t *testing.T) {
	for s, want := range map[string]string{"1m": "1 Minute", "15m": "15 Minuten", "60m": "1 Stunde", "90m": "90 Minuten", "24h": "24 Stunden", "1d": "24 Stunden", "48h": "2 Tage", "7d": "7 Tage"} {
		if d, ok := parseAge(s); !ok || AgeText(d) != want {
			t.Errorf("%s: %s", s, AgeText(d))
		}
	}
	for _, s := range []string{"", "15", "0m", "-5m", "1.5h", "15 m", "15M", "3w", "99999d"} {
		if _, ok := parseAge(s); ok {
			t.Errorf("%q is an age", s)
		}
	}
}

// A rule of the supplied files may keep mails in the inbox only for a time, so it has to end for every mail.
func TestInboxForATime(t *testing.T) {
	for _, c := range []struct {
		when string
		ok   bool
	}{
		{`{ "from": "x" }`, false},
		{`{ "from": "x", "youngerThan": "15m" }`, true},
		{`{ "all": [{ "from": "x" }, { "youngerThan": "15m" }] }`, true},
		{`{ "any": [{ "youngerThan": "15m" }, { "from": "x", "youngerThan": "24h" }] }`, true},
		{`{ "any": [{ "youngerThan": "15m" }, { "from": "x" }] }`, false},
		{`{ "not": { "youngerThan": "15m" } }`, false},
		{`{ "atLeast": { "min": 2, "of": [{ "youngerThan": "15m" }, { "from": "x" }, { "youngerThan": "24h" }] } }`, true},
		{`{ "atLeast": { "min": 1, "of": [{ "youngerThan": "15m" }, { "from": "x" }] } }`, false},
		{`{ "from": "x", "read": false }`, true},
		{`{ "any": [{ "read": false }, { "youngerThan": "15m" }] }`, true},
		{`{ "any": [{ "read": false }, { "from": "x" }] }`, false},
		{`{ "from": "x", "read": true }`, false},
	} {
		rs, err := CompileFile(parse(t, `{ "rules": [{ "id": "a", "folder": "posteingang", "when": `+c.when+` }] }`), "common/09-test.json", testFolders)
		if c.ok != (err == nil) || !c.ok && !strings.Contains(err.Error(), "auf Zeit") {
			t.Errorf("%s: %v", c.when, err)
		}
		if c.ok && !rs[0].Waits() {
			t.Errorf("%s: does not wait", c.when)
		}
	}
	if _, err := CompileFile(parse(t, `{ "rules": [{ "id": "a", "folder": "dev", "when": { "youngerThan": "15 min" } }] }`), "common/09-test.json", testFolders); err == nil || !strings.Contains(err.Error(), `"15m"`) {
		t.Errorf("a wrong age: %v", err)
	}
}

// Until is the moment the rule lets go of just this mail, so of several limits the one that counts for it.
func TestUntil(t *testing.T) {
	arrived := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	r := &Rule{Folder: InboxKey, When: when(t, `{ "any": [{ "subject": "code", "youngerThan": "15m" }, { "subject": "link", "youngerThan": "24h" }] }`)}
	for subject, want := range map[string]time.Duration{"code": 15 * time.Minute, "link": 24 * time.Hour, "code and link": 24 * time.Hour} {
		m := &Message{Subject: subject, Arrived: arrived, Now: arrived.Add(time.Minute)}
		if got := r.Until(m).Sub(arrived); got != want {
			t.Errorf("%s: %s", subject, got)
		}
	}
}

// "read" holds once the owner has read the mail. Where nobody can tell, as in the backup, every mail counts as read.
func TestRead(t *testing.T) {
	for _, c := range []struct {
		when         string
		unread, want bool
	}{
		{`{ "read": true }`, true, false},
		{`{ "read": true }`, false, true},
		{`{ "read": false }`, true, true},
		{`{ "read": false }`, false, false},
		{`{ "not": { "read": true } }`, true, true},
	} {
		if got := when(t, c.when).Matches(&Message{Unread: c.unread}); got != c.want {
			t.Errorf("%s, unread %v: %v", c.when, c.unread, got)
		}
	}
	if _, err := CompileFile(parse(t, `{ "rules": [{ "id": "a", "folder": "dev", "when": { "read": "yes" } }] }`), "common/09-test.json", testFolders); err == nil {
		t.Error("a text is no answer to whether it was read")
	}
}

// What several files need stands once, in lists.json: no list has the same patterns as one elsewhere, none of a file hides a shared one, and a shared one is
// there for more than one file.
func TestSharedListsEverywhere(t *testing.T) {
	files := must(readFolder(repoRules)).clean()
	shared := must(files.sharedOf())
	if shared.Len() == 0 {
		t.Fatal("no shared lists")
	}
	for _, x := range must(Shadows(repoRules)) {
		t.Error(x)
	}
	where, users := map[string]string{}, map[string]int{}
	for _, n := range sortedNames(files) {
		if n != ListsFile && !suppliedRules(n) {
			continue
		}
		o := asObject(must(files.parsed(n)))
		in := scope{listsOf(o), shared}
		if n == ListsFile {
			in.own = nil
		}
		for _, name := range listsOf(o).Keys() {
			patterns := inOrder(in.patterns(name))
			if at := where[patterns]; at != "" {
				t.Errorf("the list %q in %s has the patterns of %s", name, n, at)
			}
			where[patterns] = n + ": " + name
		}
		if n != ListsFile {
			_, used, _ := in.named(get(o, "rules"))
			for name := range used {
				users[name]++
			}
		}
	}
	for _, name := range shared.Keys() {
		if users[name] < 2 {
			t.Errorf("the shared list %q is used in %d files", name, users[name])
		}
	}
}

// What 30-dev.json and 40-konten-dienste.json leave in the inbox is no newsletter either: 95-newsletter-header.json has the senders of every rule there with
// the list "abo". Every other rule there is named here, so a new one is not forgotten.
func TestAccountServicesEverywhere(t *testing.T) {
	files := must(readFolder(repoRules))
	read := func(name string) *jsonx.Object {
		return mustParse(string(files["common/"+name+".json"])).(*jsonx.Object)
	}
	var senders []any
	for _, r := range slices.Concat(get(read("30-dev"), "rules").([]any), get(read("40-konten-dienste"), "rules").([]any)) {
		conditions, ok := get(get(r.(*jsonx.Object), "when").(*jsonx.Object), "all").([]any)
		if !ok || !strings.Contains(string(must(jsonx.Stringify(r))), `"@abo"`) {
			if id := get(r.(*jsonx.Object), "id"); id != "dev-github-notifications" && id != "dev-repo-thread" && id != "konten-kleinanzeigen" {
				t.Errorf("%v has no exception for one's own subscription", id)
			}
			continue
		}
		switch from := get(conditions[0].(*jsonx.Object), "from").(type) {
		case string:
			senders = append(senders, from)
		case []any:
			senders = append(senders, from...)
		}
	}
	here := get(get(get(read("95-newsletter-header"), "lists").(*jsonx.Object), "konten-dienste").(*jsonx.Object), "patterns").([]any)
	if len(here) == 0 || !slices.Equal(senders, here) {
		t.Errorf("the senders of 30 and 40 are not the list \"konten-dienste\" in 95:\n%v\n%v", senders, here)
	}
}

// Whoever of all the senders in the cases writes with a code or a link: no rule files it while it is fresh, and none ever puts it among the
// newsletters. A rule added by a sender alone fails here until the sender is in the list "absender" of 09-anmelden-fristen.json. Senders whose other
// mails are advertising (60-werbung.json) fail until they are in the list for them: their codes go to "konten", their discounts to "lesen" at once.
func TestNobodyFilesFreshCodes(t *testing.T) {
	var cases []Case
	if err := json.Unmarshal(must(fs.ReadFile(repoRules, "fixtures.json")), &cases); err != nil {
		t.Fatal(err)
	}
	rs, err := Source{FS: repoRules}.Load("")
	if err != nil {
		t.Fatal(err)
	}
	// Nobody signs in there: addresses for notifications and advertising only
	nothing := when(t, `{ "from": ["notifications@github.com", "Proxmox VE", "letsencrypt.org", "dmarcreport@microsoft.com", "<pinguindruck@trustedshops.com>", "<mailout@blackmagic-design.com>", "<roadshow@blackmagic-design.com>", "newsletter.updf.com", "stripe.com>"] }`)
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	seen := map[string]bool{}
	for _, c := range cases {
		if seen[c.From] || nothing.Matches(&Message{From: c.From}) {
			continue
		}
		seen[c.From] = true
		classify := func(subject string, age time.Duration) *Rule {
			return ClassifyFirstPass(rs, &Message{From: c.From, Subject: subject, Headers: map[string]string{}, Now: now, Arrived: now.Add(-age)}, "INBOX")
		}
		news := classify("Neu im Sortiment", time.Minute)
		advertises := news != nil && (news.ID == "werbung-shops" || news.ID == "werbung-dienste")
		if advertises {
			if r := classify("Dein Code für 20 % Rabatt", time.Minute); r == nil || r.Folder != "lesen" {
				t.Errorf("%s: a discount does not go to the newsletters at once", c.From)
			}
		}
		for _, subject := range []string{"Your verification code", "Ihr Bestätigungscode", "Dein Code lautet 123456", "Dein temporärer Code", "123456 is your sign-in code", "Confirm your email address",
			"Your secure link to log in", "Your login request", "Bitte bestätigen Sie Ihre E-Mail-Adresse", "Passwort zurücksetzen", "Please verify your device", "Activate your account",
			"[00000] Muster-Account: Bestätigung der E-Mail-Adresse", "Muster Passwort Unterstützung", "Bitte bestätigen Sie jetzt Ihre E-Mail-Adresse", "Verifiziere dein Konto", "Bestätige deine Registrierung",
			"Please activate your Muster account", "Confirm your Muster email address", "Aktivierung Ihres Benutzerkontos", "Aktivierung Ihrer E-Mail-Adresse", "Bestätigungslink zu Ihrem Konto",
			"Registrierungsbestätigung", "Rücksetzungsanfrage für Muster", "So setzt du dein Muster-Passwort zurück", "Verifizierungen erforderlich",
			"Bitte aktiviere deine Muster-Anmeldung!", "Muster-Konto Aktivierung", "Muster Sicherheitstoken", "Bitte vergeben Sie jetzt ein neues Kennwort", "Kennwort zurücksetzen"} {
			if r := classify(subject, time.Minute); r != nil && !r.Waits() && !strings.HasPrefix(r.Folder, "spam") {
				t.Errorf("%s | %s: %s files it at once", c.From, subject, r.ID)
			}
			r := classify(subject, 48*time.Hour)
			if r != nil && r.Folder == "lesen" {
				t.Errorf("%s | %s: %s puts it among the newsletters", c.From, subject, r.ID)
			}
			if advertises && (r == nil || r.Folder != "konten") {
				t.Errorf("%s | %s: does not go to the notifications after its time", c.From, subject)
			}
		}
	}
}
