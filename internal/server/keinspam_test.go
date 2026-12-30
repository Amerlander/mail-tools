package server

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"mail-tools/internal/imapx/imaptest"
	"mail-tools/internal/sorter"
)

const bestaetigt = "dkim=pass header.d=bekannt.example"

// spamPostfach: a mailbox whose provider keeps genuine mails among the spam. The owner has written to Anna.
func spamPostfach(t *testing.T, h *Server) (*imaptest.Server, string) {
	t.Helper()
	dir := t.TempDir()
	h.s.KeinSpamFile, h.s.OrdnerFile = filepath.Join(dir, "maybe-genuine.json"), filepath.Join(dir, "account-folders.json")
	s := testPostfach(t)
	for _, f := range []string{"Sent", "Spam", "Papierkorb"} {
		s.Create(t, f)
	}
	s.Add(t, "Sent", strings.Replace(mailRaw(90, "Ich <"+imaptest.User+">", "Hallo"), "info@toepferei-holt.example", "Anna <anna@bekannt.example>", 1))
	name := konto(t, h, s.Port)
	start(t, h, "/api/backup/run", `{}`)
	warteAuf(t, h, "/api/backup/job")
	warteIndex(t, h)
	s.Add(t, "Spam", geprueft(30, "Anna <anna@bekannt.example>", "Treffen", bestaetigt))
	s.Add(t, "Spam", geprueft(31, "Anna <anna@bekannt.example>", "Rechnung", durchgefallen)) // forged
	s.Add(t, "Spam", geprueft(32, "NAS <root@nas.lan>", "Festplatte voll", unsigniert))
	s.Add(t, "Spam", geprueft(33, "Gewinn <win@gewinn.example>", "Hallo", "dkim=pass header.d=gewinn.example"))
	s.Add(t, "Spam", geprueft(34, "Ich <"+imaptest.User+">", "Dein Konto", unsigniert)) // forges the owner
	return s, name
}

// Every sync looks through new spam and says what may be genuine, and only that. The owner's word moves the mails, or ends the
// question for this sender.
func TestVielleichtKeinSpam(t *testing.T) {
	h, _ := backupServer(t)
	s, name := spamPostfach(t, h)
	zeitplanDatei(t, h, "")
	lauf := func() string {
		t.Helper()
		k := kurzLauf(t, h, VonZeitplan)
		if k["status"] != "done" || k["problem"] != nil {
			t.Fatalf("run: %v", k)
		}
		warteIndex(t, h)
		return fmt.Sprint(k["message"])
	}
	offen := func() string {
		t.Helper()
		out := []string{}
		for _, a := range holeUebersicht(t, h).Genuine.Senders {
			out = append(out, fmt.Sprintf("%s %d %v", a.Address, a.N, a.Network))
		}
		slices.Sort(out)
		return strings.Join(out, ", ")
	}
	spam := s.Count(t, "Spam")
	if m := lauf(); !strings.Contains(m, "2 Mails im Spam vielleicht echt") || s.Count(t, "Spam") != spam {
		t.Fatalf("first look: %q, %d in spam", m, s.Count(t, "Spam"))
	}
	if got := offen(); got != "anna@bekannt.example 1 false, root@nas.lan 1 true" {
		t.Fatalf("found: %s", got)
	}
	if m := lauf(); strings.Contains(m, "vielleicht echt") {
		t.Errorf("told a second time: %q", m)
	}
	s.Add(t, "Spam", geprueft(35, "Anna <anna@bekannt.example>", "Noch eins", bestaetigt))
	lauf()
	if got := offen(); got != "anna@bekannt.example 2 false, root@nas.lan 1 true" {
		t.Errorf("with a new one: %s", got)
	}

	// To look at: from the server while it is not backed up
	mails := hol[[]unbestaetigtMail](t, h, "GET", "/api/unbestaetigt/mails?spam=1&account="+name+"&address=anna@bekannt.example", "", 200)
	if len(mails) != 2 || mails[0].Subject != "Noch eins" {
		t.Fatalf("mails: %+v", mails)
	}
	if m := hol[map[string]any](t, h, "POST", "/api/unbestaetigt/mail", fmt.Sprintf(`{"spam":true,"account":%q,"messageId":%q}`, name, mails[0].MessageID), 200); !strings.Contains(fmt.Sprint(m["headers"]), "subject:Noch eins") {
		t.Errorf("mail: %v", m)
	}

	sag := func(address string, genuine bool, code int) map[string]any {
		t.Helper()
		return hol[map[string]any](t, h, "POST", "/api/keinspam", fmt.Sprintf(`{"account":%q,"address":%q,"genuine":%v}`, name, address, genuine), code)
	}
	inbox := s.Count(t, "INBOX")
	r := sag("anna@bekannt.example", true, 200)
	if r["moved"] != 2.0 || r["rule"] != true || s.Count(t, "INBOX") != inbox+2 {
		t.Fatalf("genuine: %v", r)
	}
	if got := offen(); got != "root@nas.lan 1 true" {
		t.Errorf("after the answer: %s", got)
	}
	sag("anna@bekannt.example", true, 409)
	if j := probelauf(t, h); s.Count(t, "INBOX") != inbox+2 || strings.Contains(fmt.Sprint(ersteAusgabe(j)["rules"]), "zurueck") {
		t.Errorf("they do not stay in the inbox: %v", j)
	}

	// Undone, they are open again
	run := r["runs"].([]any)[0].(map[string]any)["runId"]
	start(t, h, "/api/sorter/undo", fmt.Sprintf(`{"account":%q,"runId":%q}`, name, run))
	warte(t, h)
	if got := offen(); got != "anna@bekannt.example 2 false, root@nas.lan 1 true" || s.Count(t, "Spam") != spam+1 {
		t.Errorf("undone: %s", got)
	}

	// „Ist Spam“: they stay, also what this sender writes later
	sag("root@nas.lan", false, 200)
	s.Add(t, "Spam", geprueft(36, "NAS <root@nas.lan>", "Lüfter steht", unsigniert))
	if m := lauf(); strings.Contains(m, "vielleicht echt") {
		t.Errorf("asked about spam again: %q", m)
	}
	if got := offen(); got != "anna@bekannt.example 2 false" {
		t.Errorf("after „Ist Spam“: %s", got)
	}

	// The manual check answers the question as well
	start(t, h, "/api/sorter/run", fmt.Sprintf(`{"again":{"folders":{%q:["Spam"]}}}`, name))
	j := warte(t, h)
	if r := ersteAusgabe(j); r["moved"] != 2.0 || r["offered"] != 5.0 {
		t.Fatalf("spam by hand: %v", r)
	}
	start(t, h, "/api/sorter/apply", fmt.Sprintf(`{"dryRunId":%q}`, j["dryRunId"]))
	if r := ersteAusgabe(warte(t, h)); r["moved"] != 2.0 || offen() != "" {
		t.Errorf("moved by hand: %v, open: %s", r, offen())
	}
}

// The tree puts the folders of all accounts together, as their servers listed them last, and asks nobody.
func TestOrdnerBaum(t *testing.T) {
	h, _ := backupServer(t)
	baum := func() string {
		t.Helper()
		var out []string
		for _, f := range hol[ordnerBaum](t, h, "GET", "/api/sorter/ordner", "", 200).Folders {
			line := f.Label + " " + f.Purpose
			for _, a := range f.Accounts {
				line += " " + strings.Join(a.Paths, "+")
				if a.Sorted {
					line += " sorted"
				}
			}
			out = append(out, line)
		}
		slices.Sort(out)
		return strings.Join(out, "\n")
	}
	s, _ := spamPostfach(t, h)
	if got := baum(); got != "Posteingang posteingang INBOX" {
		t.Errorf("before the first look: %s", got)
	}
	sortiere(t, h)
	want := []string{"7 Bestellungen & Belege  7 Bestellungen & Belege sorted", "Papierkorb papierkorb Papierkorb", "Posteingang posteingang INBOX", "Spam spam Spam"}
	got := strings.Split(baum(), "\n")
	for _, w := range want {
		if !slices.Contains(got, w) {
			t.Errorf("without %q: %q", w, got)
		}
	}
	if slices.ContainsFunc(got, func(l string) bool { return strings.Contains(l, "Sent") }) {
		t.Errorf("the owner's own mails: %q", got)
	}

	// A second account whose server names its folders otherwise
	w := do(h, "POST", "/api/konten", fmt.Sprintf(`{"user":"zwei@verein.example","host":"127.0.0.1","port":%d,"method":"sort-server"}`, s.Port), true)
	if w.Code != 200 {
		t.Fatalf("account: %d %s", w.Code, w.Body)
	}
	h.s.ordnerMerken(jsonOf(t, w.Body)["account"].(map[string]any)["name"].(string), []sorter.FolderInfo{{Path: "INBOX", Delimiter: "/"}, {Path: "[Mail]", Delimiter: "/", NoMails: true},
		{Path: "[Mail]/Junk-E-Mail", Delimiter: "/", SpecialUse: `\Junk`}, {Path: "[Mail]/Trash", Delimiter: "/", SpecialUse: `\Trash`},
		{Path: "[Mail]/Trash/Alt", Delimiter: "/"}, {Path: "[Mail]/Sent", Delimiter: "/", SpecialUse: `\Sent`}, {Path: "Verein", Delimiter: "/"}})
	got = strings.Split(baum(), "\n")
	for _, w := range []string{"Posteingang posteingang INBOX INBOX", "Spam spam Spam [Mail]/Junk-E-Mail", "Papierkorb papierkorb Papierkorb [Mail]/Trash", "Papierkorb/Alt papierkorb [Mail]/Trash/Alt", "Verein  Verein"} {
		if !slices.Contains(got, w) {
			t.Errorf("two accounts, without %q: %q", w, got)
		}
	}
}
