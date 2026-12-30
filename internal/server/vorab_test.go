package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	mailtools "mail-tools"
	"mail-tools/internal/accounts"
	"mail-tools/internal/assistant"
	"mail-tools/internal/imapx/imaptest"
	"mail-tools/internal/ruledraft"
	"mail-tools/internal/rules"
)

// setupServer is a new installation with backup and search, and its one account is connected.
func setupServer(t *testing.T, s *imaptest.Server) (*Server, string) {
	t.Helper()
	alt, data := backupServer(t)
	dir := filepath.Dir(data)
	if _, err := rules.CreateFor(true, dir, mailtools.Rules, mailtools.UI); err != nil {
		t.Fatal(err)
	}
	c := alt.s.Config
	c.SetupFile, c.EntwurfDir = filepath.Join(dir, "setup.json"), filepath.Join(dir, ruledraft.DirName)
	c.Rules = func() rules.Source { return rules.Locate(dir, mailtools.Rules, mailtools.UI) }
	h := New(c)
	t.Cleanup(func() { warteIndex(t, h) })
	return h, hol[setupOut](t, h, "POST", "/api/einrichtung/verbinden", verbinde(s.Port, imaptest.Password, "master"), 200).Account.Name
}

// Lena, whom the owner has written to, and a shop whose bills are filed are known. The shop forged and a stranger are not, and the Bank is forged too, but
// no rule for spam says so.
const (
	vorabLena   = `"Lena Weber (Spotify)" <lena@friend.example>`
	vorabLaden  = "DHL Paketshop Holt <laden@werkstatt-holt.example>"
	vorabFremd  = "DHL Paketshop <info@fremd.example>"
	vorabBank   = "Bank am Markt <post@bank-am-markt.example>"
	vorabEcht   = "dkim=pass header.d="
	vorabSchutz = "lassen sie fast immer in Ruhe"
)

func vorabPostfach(t *testing.T, o imaptest.Options) *imaptest.Server {
	s := imaptest.Start(t, o)
	s.Add(t, "INBOX", geprueft(1, vorabLena, "Playlist", vorabEcht+"friend.example"))
	s.Add(t, "INBOX", geprueft(2, vorabLaden, "Dein Paket liegt bei uns", vorabEcht+"werkstatt-holt.example"))
	s.Add(t, "INBOX", geprueft(3, vorabLaden, "Gebühr offen", durchgefallen))
	s.Add(t, "INBOX", geprueft(4, vorabFremd, "Dein Paket wartet", vorabEcht+"fremd.example"))
	s.Add(t, "INBOX", geprueft(5, vorabBank, "Neue Nachricht", durchgefallen))
	s.Create(t, "Rechnungen")
	bill := mailRaw(6, "Werkstatt Holt <rechnung@werkstatt-holt.example>", "Rechnung")
	at := strings.Index(bill, "Date: ")
	s.Add(t, "Rechnungen", bill[:at]+"Date: "+time.Now().AddDate(-1, 0, 0).Format(time.RFC1123Z)+bill[at+strings.Index(bill[at:], "\r\n"):])
	return s
}

func vorabGesendet(t *testing.T, s *imaptest.Server) {
	s.Create(t, "Sent")
	s.Add(t, "Sent", strings.Replace(mailRaw(90, "Ich <"+imaptest.User+">", "Hallo"), "info@toepferei-holt.example", "Lena <lena@friend.example>", 1))
}

// spamDavon: the subjects of the count that the group for spam would take.
func spamDavon(t *testing.T, h *Server, id string) (out []string) {
	t.Helper()
	for _, m := range hol[setupMails](t, h, "GET", "/api/einrichtung/mails?group=spam&dryRunId="+id, "", 200).Mails {
		out = append(out, m.Subject)
	}
	slices.Sort(out)
	return out
}

// spamImLauf: the subjects a dry run with the group for spam on puts into the spam.
func spamImLauf(t *testing.T, h *Server, name string) (out []string) {
	t.Helper()
	hol[any](t, h, "PUT", "/api/regeln/gruppen", `{"groups":{"spam":true}}`, 200)
	start(t, h, "/api/sorter/run", `{"account":"`+name+`"}`)
	var k []struct{ Mails []vorschauMail }
	if err := json.Unmarshal(do(h, "GET", fmt.Sprintf("/api/sorter/dryrun/%s/mails", warte(t, h)["dryRunId"]), "", true).Body.Bytes(), &k); err != nil {
		t.Fatal(err)
	}
	for _, m := range k[0].Mails {
		if strings.HasPrefix(m.Folder, "Spam") {
			out = append(out, m.Subject)
		}
	}
	slices.Sort(out)
	return out
}

// The count of the assistant, by hand and in a draft, spares the same senders as a dry run after the first backup.
func TestEinrichtungKenntAbsender(t *testing.T) {
	s := vorabPostfach(t, imaptest.Options{})
	vorabGesendet(t, s)
	h, name := setupServer(t, s)
	want := []string{"Dein Paket wartet", "Gebühr offen"}

	id, z := zaehle(t, h)
	if got := spamDavon(t, h, id); !slices.Equal(got, want) || gruppe(z, "spam").N != 2 {
		t.Errorf("by hand: %q", got)
	}
	if text := gruppe(z, "spam").Text; !strings.Contains(text, vorabSchutz) {
		t.Errorf("by hand it says: %s", text)
	}

	hol[any](t, h, "POST", "/api/entwurf", "", 200)
	hol[any](t, h, "POST", "/api/entwurf/probelauf", "{}", 200)
	if j := warte(t, h); j["status"] != "done" {
		t.Fatalf("draft: %v", j)
	}
	p := hol[entwurfAus](t, h, "GET", "/api/entwurf", "", 200).Plan
	i := slices.IndexFunc(p.Groups, func(g *entwurfGruppe) bool { return g.Key == spamGruppe })
	if g := p.Groups[i]; g.N != 2 || g.Unsure || !strings.Contains(g.Text, vorabSchutz) {
		t.Errorf("draft: %+v", g)
	}
	for _, k := range hol[[]entwurfKontoMails](t, h, "GET", "/api/entwurf/mails?dryRunId="+p.DryRunID, "", 200) {
		for _, m := range k.Mails {
			if m.Folder != "" {
				t.Errorf("set aside before the first backup: %+v", m)
			}
		}
	}
	hol[any](t, h, "DELETE", "/api/entwurf", "", 200)

	start(t, h, "/api/backup/run", `{}`)
	warteAuf(t, h, "/api/backup/job")
	warteIndex(t, h)
	methode(t, h, name, accounts.SortServer)
	if got := spamImLauf(t, h, name); !slices.Equal(got, want) {
		t.Errorf("after the backup: %q", got)
	}
}

// For an account that is set up and backed up, the draft says of the group for spam, which is off, what a dry run with it on puts into the spam: no mail
// of somebody the owner knows, also if the owner has written to them only since the backup. The assistant hears the same number.
func TestEntwurfSpamGruppeKenntAbsender(t *testing.T) {
	s := vorabPostfach(t, imaptest.Options{})
	vorabGesendet(t, s)
	alt, data := backupServer(t)
	dir := filepath.Dir(data)
	if _, err := rules.CreateFor(true, dir, mailtools.Rules, mailtools.UI); err != nil {
		t.Fatal(err)
	}
	c := alt.s.Config
	c.EntwurfDir, c.AssistentFile = filepath.Join(dir, ruledraft.DirName), filepath.Join(dir, "assistant.json")
	c.Rules = func() rules.Source { return rules.Locate(dir, mailtools.Rules, mailtools.UI) }
	a := &assistentTest{entwurfTest: entwurfTest{T: t, dir: dir}, konfig: c}
	a.neu()
	name := konto(t, a.h, s.Port)
	sichere(t, a.h, `{}`)
	s.Add(t, "INBOX", geprueft(7, "DHL Paketshop <info@neu.example>", "Dein Paket ist da", vorabEcht+"neu.example"))
	s.Add(t, "Sent", strings.Replace(mailRaw(91, "Ich <"+imaptest.User+">", "Wo ist mein Paket?"), "info@toepferei-holt.example", "info@neu.example", 1))

	want := []string{"Dein Paket wartet", "Gebühr offen"}
	hol[any](t, a.h, "POST", "/api/entwurf", "", 200)
	p := a.probelauf()
	g := p.Groups[slices.IndexFunc(p.Groups, func(g *entwurfGruppe) bool { return g.Key == spamGruppe })]
	var got []string
	for _, m := range g.Mails {
		got = append(got, m.Subject)
	}
	if slices.Sort(got); g.On || g.N != len(want) || !slices.Equal(got, want) {
		t.Errorf("draft: %d %q", g.N, got)
	}
	if t0 := p.Accounts[0].Total; t0 != 6 {
		t.Errorf("%d mails in the inbox", t0)
	}
	hol[any](t, a.h, "DELETE", "/api/entwurf", "", 200)

	if g := a.mit(fmt.Sprintf("%q", name), false, func(w *werkzeuge, _ assistant.Job) {
		if text, ok := w.ruf("senders", map[string]any{}); !ok || !strings.Contains(text, ", 2 for the group „"+g.Name+"“") {
			t.Errorf("the assistant: %v %s", ok, text)
		}
	}); g.State != gesprFertig {
		t.Fatalf("%+v %+v", g, g.Problem)
	}

	// The comparison under „Postfächer“ with the group still off says the same, and of the others that the owner knows the sender
	start(t, a.h, "/api/sorter/run", `{"account":"`+name+`"}`)
	var k []vorschauKonto
	if err := json.Unmarshal(do(a.h, "GET", fmt.Sprintf("/api/sorter/dryrun/%s/mails", warte(t, a.h)["dryRunId"]), "", true).Body.Bytes(), &k); err != nil {
		t.Fatal(err)
	}
	var off, known []string
	for _, m := range k[0].Stay {
		if m.Group != "" {
			off = append(off, m.Subject)
		} else if m.Known {
			known = append(known, m.Subject)
		}
	}
	slices.Sort(off)
	slices.Sort(known)
	if !slices.Equal(off, want) || !slices.Equal(known, []string{"Dein Paket ist da", "Dein Paket liegt bei uns", "Playlist"}) {
		t.Errorf("comparison with the group off: kept back %q, known %q", off, known)
	}
	if got := spamImLauf(t, a.h, name); !slices.Equal(got, want) {
		t.Errorf("dry run with the group on: %q", got)
	}
}

// Without the sent mails the assistant goes on, and does not promise that people the owner knows are left alone.
func TestEinrichtungOhneGesendet(t *testing.T) {
	for _, c := range []struct {
		name   string
		folder bool
		log    string
	}{{"no such folder", false, ""}, {"cannot be read", true, "Wem du schon geschrieben hast"}} {
		t.Run(c.name, func(t *testing.T) {
			s := vorabPostfach(t, imaptest.Options{OnSelect: func(name string) error {
				if name == "Sent" {
					return errors.New("no access")
				}
				return nil
			}})
			if c.folder {
				vorabGesendet(t, s)
			}
			h, _ := setupServer(t, s)
			id, z := zaehle(t, h)
			if got := spamDavon(t, h, id); len(got) != 4 {
				t.Errorf("spam: %q", got)
			}
			if text := gruppe(z, "spam").Text; strings.Contains(text, vorabSchutz) || !strings.Contains(text, "weiß noch nicht, wen du kennst") {
				t.Errorf("it says: %s", text)
			}
			if log := fmt.Sprint(warte(t, h)["log"]); (c.log != "") != strings.Contains(log, "Wem du schon geschrieben hast") {
				t.Errorf("log: %s", log)
			}
			hol[any](t, h, "POST", "/api/entwurf", "", 200)
			hol[any](t, h, "POST", "/api/entwurf/probelauf", "{}", 200)
			if j := warte(t, h); j["status"] != "done" {
				t.Fatalf("draft: %v", j)
			}
			groups := hol[entwurfAus](t, h, "GET", "/api/entwurf", "", 200).Plan.Groups
			if g := groups[slices.IndexFunc(groups, func(g *entwurfGruppe) bool { return g.Key == spamGruppe })]; g.N != 4 || !g.Unsure || strings.Contains(g.Text, vorabSchutz) {
				t.Errorf("draft: %+v", g)
			}
		})
	}
}

// Whom the owner has written to from one account is known in the others, also in those set up before.
func TestEinrichtungKenntAbsenderAndererKonten(t *testing.T) {
	h, eins := leererServer(t, true, signiert), vorabPostfach(t, imaptest.Options{})
	hol[setupOut](t, h, "POST", "/api/einrichtung/verbinden", verbinde(eins.Port, imaptest.Password, "hello"), 200)
	zwei, body := zweitesPostfach(t, "zwei")
	vorabGesendet(t, zwei)
	hol[setupOut](t, h, "POST", "/api/einrichtung/verbinden", body, 200)
	id, _ := zaehle(t, h)
	if got := spamDavon(t, h, id); slices.Contains(got, "Playlist") {
		t.Errorf("spam: %q", got)
	}
}
