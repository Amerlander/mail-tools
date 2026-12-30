package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/emersion/go-imap/v2"

	mailtools "mail-tools"
	"mail-tools/internal/accounts"
	"mail-tools/internal/discover"
	"mail-tools/internal/imapx"
	"mail-tools/internal/imapx/imaptest"
	"mail-tools/internal/ruledraft"
	"mail-tools/internal/rules"
	"mail-tools/internal/sorter"
	"mail-tools/internal/vault"
)

// The assistant for a new installation, against the test server with the general rules.

// leererServer: nothing is set up. hello: is Windows Hello there; sign: what it answers.
func leererServer(t *testing.T, hello bool, sign func(challenge string, create bool, keyName string) (string, error)) *Server {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("MAIL_SORTER_MASTER", "")
	return New(Config{
		Port: 4780, Token: token,
		UI:       fstest.MapFS{"index.html": {Data: []byte("x")}},
		Accounts: &accounts.Store{File: filepath.Join(dir, "accounts.json")},
		Vault: &vault.Vault{File: filepath.Join(dir, "vault.json"),
			HelloCheck: func() (bool, error) { return hello, nil }, HelloSign: sign,
			DPAPI:  func(_ bool, in string) (string, error) { return in, nil },
			Prompt: func(string) (string, error) { return "geheim-123", nil }},
		Rules:          func() rules.Source { return rules.Locate(dir, mailtools.Rules, mailtools.UI) },
		StateDir:       filepath.Join(dir, "state"),
		ZeitplanFile:   filepath.Join(dir, "schedule.json"),
		LaeufeFile:     filepath.Join(dir, "runs.jsonl"),
		SetupFile:      filepath.Join(dir, "setup.json"),
		FehlendFile:    filepath.Join(dir, "folders-gone.json"),
		EntwurfDir:     filepath.Join(dir, ruledraft.DirName),
		NeueRegelnFile: filepath.Join(dir, "supplied-hidden.json"),
		IMAP:           imapx.Options{Plain: true},
		Discover: func(_ context.Context, a string) (discover.Server, error) {
			if strings.HasSuffix(a, "@outlook.com") {
				return discover.Server{Host: "outlook.office365.com", Port: 993, OAuth: true}, nil
			}
			return discover.Server{}, discover.ErrNotFound
		},
	})
}

func signiert(challenge string, _ bool, keyName string) (string, error) {
	return "AAAA", nil
}

func hol[T any](t *testing.T, h *Server, method, path, body string, status int) (out T) {
	t.Helper()
	w := do(h, method, path, body, true)
	if w.Code != status {
		t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body)
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return out
}

func verbinde(port int, password, mode string) string {
	return fmt.Sprintf(`{"user":%q,"host":"127.0.0.1","port":%d,"password":%q,"mode":%q}`, imaptest.User, port, password, mode)
}

func setupMail(id int, day, from, subject string) string {
	return fmt.Sprintf("Message-ID: <s%d@test>\r\nDate: %s 10:00:00 +0200\r\nFrom: %s\r\nTo: info@toepferei-holt.example\r\nSubject: %s\r\n\r\nHallo\r\n", id, day, from, subject)
}

const (
	alt = "Mon, 01 Jun 2020" // before the date new accounts are sorted from otherwise
	neu = "Mon, 01 Jun 2026"
)

// vollesPostfach: 3 orders (one with a star), 2 notifications, 1 spam, 2 without a rule; the folder „Spam“ is the provider's own.
func vollesPostfach(t *testing.T) *imaptest.Server {
	s := imaptest.Start(t, imaptest.Options{Junk: "Spam"})
	s.Create(t, "Spam")
	s.Create(t, "Familie")
	s.Create(t, "Benachrichtigungen")
	s.Add(t, "INBOX", setupMail(1, alt, "REWE eBon <ebon@rewe.de>", "Dein REWE eBon vom 12.10."))
	s.Add(t, "INBOX", setupMail(2, neu, "REWE eBon <ebon@rewe.de>", "Dein REWE eBon vom 13.10."))
	s.Add(t, "INBOX", setupMail(3, neu, "REWE eBon <ebon@rewe.de>", "Dein REWE eBon vom 14.10."), imap.FlagFlagged)
	s.Add(t, "INBOX", setupMail(4, alt, "Proxmox VE <root@pve.example>", "vzdump backup status (pve.example): backup successful"))
	s.Add(t, "INBOX", setupMail(5, neu, "Karla Sommer <notifications@github.com>", "Re: [werkstatt/kursplan] Druckansicht (PR #41)"))
	s.Add(t, "INBOX", setupMail(6, neu, "Casino Royal <bonus@casino-royal.example>", "Nur heute: 200 Freispiele"))
	s.Add(t, "INBOX", setupMail(7, alt, "Oma <oma@example.org>", "Wie geht es dir?"))
	s.Add(t, "INBOX", setupMail(8, neu, "Oma <oma@example.org>", "Sonntag?"))
	return s
}

func gruppe(z setupZahlen, key string) setupGruppe {
	i := slices.IndexFunc(z.Groups, func(g setupGruppe) bool { return g.Key == key })
	return z.Groups[i]
}

func TestEinrichtungBisZumVerschieben(t *testing.T) {
	h, s := leererServer(t, true, signiert), vollesPostfach(t)
	st := hol[setupOut](t, h, "GET", "/api/einrichtung", "", 200)
	if !st.Open || st.Started || st.Step != stepConnect {
		t.Fatalf("at first: %+v", st)
	}
	st = hol[setupOut](t, h, "POST", "/api/einrichtung/verbinden", verbinde(s.Port, imaptest.Password, "hello"), 200)
	if st.Step != stepLook || st.Account == nil || !st.Account.InVault || st.Account.Method != accounts.BackupOnly || st.Vault != "hello" {
		t.Fatalf("connected: %+v", st)
	}
	if k, _ := h.s.Accounts.Get(st.Account.Name); k.Sorter.Since != "" {
		t.Errorf("since = %q, want the whole inbox", k.Sorter.Since)
	}
	if w := do(h, "POST", "/api/einrichtung/verbinden", verbinde(s.Port, imaptest.Password, "hello"), true); w.Code != 409 {
		t.Errorf("a second account: %d %s", w.Code, w.Body)
	}

	zaehle := func() (string, setupZahlen) {
		t.Helper()
		hol[map[string]string](t, h, "POST", "/api/einrichtung/blick", "", 200)
		j := warte(t, h)
		if j["status"] != "done" || j["setup"] != true {
			t.Fatalf("count: %v", j)
		}
		id := j["dryRunId"].(string)
		return id, hol[setupZahlen](t, h, "GET", "/api/einrichtung/zahlen?dryRunId="+id, "", 200)
	}
	id, z := zaehle()
	if z.Total != 8 || z.Stay != 3 || z.Starred != 1 || gruppe(z, "bestellungen").N != 2 || gruppe(z, "benachrichtigungen").N != 2 || gruppe(z, "spam").N != 1 {
		t.Fatalf("numbers: %+v", z)
	}
	if g := gruppe(z, "spam"); g.On || !slices.Equal(g.Places, []setupOrdner{{Name: "Spam-Verdacht", New: true, N: 1}}) {
		t.Errorf("spam goes to the provider's own folder: %+v", g)
	}
	if g := gruppe(z, "benachrichtigungen"); !slices.Equal(g.Places, []setupOrdner{{Name: "Benachrichtigungen", N: 2}}) {
		t.Errorf("a folder of that name exists: %+v", g)
	}
	if z.Senders[0] != (absenderOut{"REWE eBon", "ebon@rewe.de", 3}) || !slices.Contains(z.Folders, "Familie") {
		t.Errorf("senders %+v, folders %v", z.Senders, z.Folders)
	}
	// The switch for new senders stands beside the groups, without a number, and is none of them
	gruppen(t, h, `{"groups":{"neueAbsender":true}}`)
	before := hol[setupMails](t, h, "GET", "/api/einrichtung/mails?dryRunId="+id, "", 200).Groups
	gruppen(t, h, `{"groups":{"neueAbsender":false}}`)
	if n := hol[setupZahlen](t, h, "GET", "/api/einrichtung/zahlen?dryRunId="+id, "", 200); n.NewSenders.Key != rules.NewSendersKey || n.NewSenders.On || len(n.Groups) != 5 {
		t.Errorf("new senders: %+v", n)
	}
	if after := hol[setupMails](t, h, "GET", "/api/einrichtung/mails?dryRunId="+id, "", 200).Groups; !slices.Equal(after, before) {
		t.Errorf("the switch changes the preview: %v, before %v", after, before)
	}
	// Reading leaves every mail unread
	c, err := sorter.Connect(t.Context(), s.Credentials(), imapx.Options{Plain: true})
	if err != nil {
		t.Fatal(err)
	}
	mails, err := c.ReadMessages(t.Context(), "INBOX", "")
	if err != nil || len(mails) != 8 || slices.ContainsFunc(mails, func(m sorter.Mail) bool { return slices.Contains(m.Flags, `\Seen`) }) {
		t.Errorf("read mails after the count: %+v %v", mails, err)
	}
	c.Logout()

	// Not for the ordinary pages, which would move the mails of all groups
	if w := do(h, "GET", "/api/sorter/dryrun/"+id+"/mails", "", true); w.Code != 404 {
		t.Errorf("preview elsewhere: %d", w.Code)
	}
	if w := do(h, "POST", "/api/sorter/apply", fmt.Sprintf(`{"dryRunId":%q}`, id), true); w.Code != 400 {
		t.Errorf("applied elsewhere: %d", w.Code)
	}

	// Without notifications, with spam: the same count, other mails
	if m := hol[setupMails](t, h, "GET", "/api/einrichtung/mails?group=spam&dryRunId="+id, "", 200); len(m.Mails) != 1 || m.Mails[0].Folder != "Spam-Verdacht" {
		t.Errorf("mails of a group that is off: %+v", m)
	}
	gruppen(t, h, `{"groups":{"benachrichtigungen":false,"spam":true}}`)
	m := hol[setupMails](t, h, "GET", "/api/einrichtung/mails?dryRunId="+id, "", 200)
	if len(m.Mails) != 3 || len(m.Stay) != 5 {
		t.Fatalf("preview: %d %d", len(m.Mails), len(m.Stay))
	}
	if w := do(h, "POST", "/api/einrichtung/verschieben", fmt.Sprintf(`{"dryRunId":%q,"groups":["newsletter"]}`, id), true); w.Code != 409 {
		t.Errorf("other groups than in the preview: %d %s", w.Code, w.Body)
	}
	altID := m.Mails[slices.IndexFunc(m.Mails, func(m vorschauMail) bool { return m.Subject == "Dein REWE eBon vom 12.10." })].ID
	groups, _ := json.Marshal(m.Groups)
	move := fmt.Sprintf(`{"dryRunId":%q,"groups":%s,"exclude":[%d]}`, id, groups, altID)
	if w := do(h, "POST", "/api/einrichtung/verschieben", move, true); w.Code != 400 {
		t.Errorf("moved before the owner has said what is to happen: %d", w.Code)
	}
	methodeWaehlen(t, h, accounts.SortServer)
	hol[map[string]string](t, h, "POST", "/api/einrichtung/verschieben", move, 200)
	if j := warte(t, h); j["status"] != "done" || j["progress"].(map[string]any)["done"] != 2.0 || len(j["folders"].([]any)) != 2 { // the unticked mail counts for no folder
		t.Fatalf("move: %v", j)
	}
	if n := []int{s.Count(t, "INBOX"), s.Count(t, "Bestellungen und Belege"), s.Count(t, "Spam-Verdacht"), s.Count(t, "Spam"), s.Count(t, "Benachrichtigungen")}; !slices.Equal(n, []int{6, 1, 1, 0, 0}) {
		t.Fatalf("on the server: %v", n)
	}
	st = hol[setupOut](t, h, "GET", "/api/einrichtung", "", 200)
	if st.Step != stepMoved || len(st.Runs) != 1 || st.Runs[0].Moved != 2 || !st.Open {
		t.Fatalf("moved: %+v", st)
	}

	// Undo, and once more
	hol[map[string]string](t, h, "POST", "/api/sorter/undo", fmt.Sprintf(`{"runs":[{"account":%q,"runId":%q}]}`, st.Account.Name, st.Runs[0].RunID), 200)
	warte(t, h)
	st = hol[setupOut](t, h, "GET", "/api/einrichtung", "", 200)
	if s.Count(t, "INBOX") != 8 || !st.Undone || len(st.Runs) != 0 || st.Step == stepMoved || st.DryRunID != "" {
		t.Fatalf("undone: %+v, inbox %d", st, s.Count(t, "INBOX"))
	}
	if _, z = zaehle(); gruppe(z, "bestellungen").N != 2 || gruppe(z, "benachrichtigungen").On || !gruppe(z, "spam").On {
		t.Errorf("counted again, the ticks are kept: %+v", z)
	}
	if st = hol[setupOut](t, h, "PUT", "/api/einrichtung", `{"done":true}`, 200); st.Open {
		t.Errorf("done: %+v", st)
	}
}

// Leaving and coming back: where the user was, also after the count has run out.
func TestEinrichtungFortsetzen(t *testing.T) {
	h, s := leererServer(t, false, nil), vollesPostfach(t)
	if st := hol[setupOut](t, h, "PUT", "/api/einrichtung", `{"left":true}`, 200); !st.Open || !st.Left || st.Step != stepConnect {
		t.Errorf("left before connecting: %+v", st)
	}
	hol[setupOut](t, h, "POST", "/api/einrichtung/verbinden", verbinde(s.Port, imaptest.Password, "master"), 200)
	hol[map[string]string](t, h, "POST", "/api/einrichtung/blick", "", 200)
	id := warte(t, h)["dryRunId"].(string)
	if st := hol[setupOut](t, h, "PUT", "/api/einrichtung", `{"step":"preview","left":true}`, 200); st.Step != stepPreview || st.DryRunID != id {
		t.Errorf("left at the preview: %+v", st)
	}
	h.s.mu.Lock()
	h.s.dryRuns[id].expiresAt = time.Now().Add(-time.Second)
	h.s.mu.Unlock()
	if st := hol[setupOut](t, h, "GET", "/api/einrichtung", "", 200); st.Step != stepPreview || st.DryRunID != "" {
		t.Errorf("run out: %+v", st)
	}
	for _, p := range []string{"zahlen", "mails"} {
		if w := do(h, "GET", "/api/einrichtung/"+p+"?dryRunId="+id, "", true); w.Code != 410 {
			t.Errorf("%s run out: %d", p, w.Code)
		}
	}
}

// Whatever goes wrong while connecting leaves no account and no password behind, and the answer says what to do.
func TestEinrichtungScheitert(t *testing.T) {
	cancel := func(string, bool, string) (string, error) { return "", fmt.Errorf("x: %w", vault.ErrHelloCanceled) }
	missing := func(string, bool, string) (string, error) { return "", fmt.Errorf("x: %w", vault.ErrHelloMissing) }
	broken := func(string, bool, string) (string, error) { return "", errors.New("Tresor kaputt") }
	s := vollesPostfach(t)
	refuse := func(text string) int { return imaptest.Start(t, imaptest.Options{Refuse: text}).Port }
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	closed := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	for _, c := range []struct {
		name, body, reason, field, text string
		sign                            func(string, bool, string) (string, error)
	}{
		{"Outlook", `{"user":"a@outlook.com","host":"outlook.office365.com","port":993,"password":"x"}`, "blocked", "user", "nicht beherrscht", signiert},
		{"wrong password", verbinde(s.Port, "falsch", "hello"), "auth", "password", "Adresse oder Passwort", signiert},
		{"app password", verbinde(refuse("Application-specific password required: https://support.example/"), "x", "hello"), "app-password", "password", "App-Passwort", signiert},
		{"IMAP off", verbinde(refuse("Your account is not enabled for IMAP use."), "x", "hello"), "imap-off", "password", "ausgeschaltet", signiert},
		{"no server", verbinde(closed, "x", "hello"), "server", "host", "lehnt Verbindungen", signiert},
		{"Hello canceled", verbinde(s.Port, imaptest.Password, "hello"), "hello-canceled", "", "abgebrochen", cancel},
		{"Hello missing", verbinde(s.Port, imaptest.Password, "hello"), "hello-missing", "", "nicht eingerichtet", missing},
		{"vault", verbinde(s.Port, imaptest.Password, "hello"), "vault", "", "Tresor kaputt", broken},
	} {
		h := leererServer(t, true, c.sign)
		f := hol[setupFehler](t, h, "POST", "/api/einrichtung/verbinden", c.body, 422)
		if f.Reason != c.reason || f.Field != c.field || !strings.Contains(f.Error, c.text) || len(f.Steps) == 0 && c.reason != "server" && c.reason != "vault" {
			t.Errorf("%s: %+v", c.name, f)
		}
		if list, _ := h.s.Accounts.List(); len(list) != 0 {
			t.Errorf("%s: an account is left: %+v", c.name, list)
		}
		if _, err := os.Stat(h.s.Vault.File); err == nil {
			t.Errorf("%s: a vault is left", c.name)
		}
		if st := hol[setupOut](t, h, "GET", "/api/einrichtung", "", 200); !st.Open || st.Step != stepConnect {
			t.Errorf("%s: %+v", c.name, st)
		}
	}
}

func TestEinrichtungSchutz(t *testing.T) {
	type schutz struct {
		Mode   string
		Exists bool
		Modes  []string
	}
	if runtime.GOOS == "windows" {
		if x := hol[schutz](t, leererServer(t, true, nil), "GET", "/api/einrichtung/schutz", "", 200); !slices.Equal(x.Modes, []string{"hello", "dpapi", "master"}) {
			t.Errorf("%+v", x)
		}
	}
	h := leererServer(t, false, nil)
	if x := hol[schutz](t, h, "GET", "/api/einrichtung/schutz", "", 200); x.Mode != "dpapi" || !slices.Equal(x.Modes, []string{"dpapi", "master"}) {
		t.Errorf("without Hello: %+v", x)
	}
	r := hol[map[string]any](t, h, "POST", "/api/einrichtung/server", `{"user":"a@outlook.com"}`, 200)
	if p, _ := r["provider"].(map[string]any); p["blocked"] != true {
		t.Errorf("Outlook: %v", r)
	}
}

// With accounts of its own an installation never sees the assistant.
func TestEinrichtungNurNeu(t *testing.T) {
	h := leererServer(t, false, nil)
	if _, err := h.s.Accounts.Add(accounts.NewInput{User: "a@beispiel.de", Host: "imap.beispiel.de", Method: accounts.SortServer}); err != nil {
		t.Fatal(err)
	}
	if st := hol[setupOut](t, h, "GET", "/api/einrichtung", "", 200); st.Open || st.Account != nil || st.More {
		t.Errorf("%+v", st)
	}
	if w := do(h, "POST", "/api/einrichtung/verbinden", `{"user":"b@beispiel.de","host":"127.0.0.1","port":1,"password":"x","another":true}`, true); w.Code != 409 {
		t.Errorf("a further account: %d", w.Code)
	}
	if u := holeUebersicht(t, h); u.Next != nil {
		t.Errorf("next steps: %+v", u.Next)
	}
}
