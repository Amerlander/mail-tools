package server

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"mail-tools/internal/assistant"
	"mail-tools/internal/backup"
	"mail-tools/internal/home"
	"mail-tools/internal/imapx"
	"mail-tools/internal/imapx/imaptest"
	"mail-tools/internal/search"
)

// Mails from people stay in the inbox on purpose, so nobody is asked for a rule for them (bekannteLeute).

// gesendet: a mail the owner has written.
func gesendet(id int, to string) string {
	return fmt.Sprintf("Message-ID: <sent%d@test>\r\nDate: Mon, 01 Jun 2026 11:00:00 +0200\r\nFrom: info@toepferei-holt.example\r\nTo: %s\r\nSubject: Re: Hallo\r\n\r\nHallo\r\n", id, to)
}

func sichere(t *testing.T, h *Server, body string) {
	t.Helper()
	start(t, h, "/api/backup/run", body)
	if j := warteAuf(t, h, "/api/backup/job"); j["status"] != "done" {
		t.Fatalf("backup: %v", j)
	}
	warteIndex(t, h)
}

func TestLeuteBrauchenKeineRegel(t *testing.T) {
	h, dir := backupServer(t)
	h.s.LaeufeFile = filepath.Join(dir, "runs.jsonl")
	h.s.AusgeblendetFile = filepath.Join(dir, "hidden-senders.json")
	s := imaptest.Start(t, imaptest.Options{})
	s.Create(t, "Gesendet")
	s.Add(t, "INBOX", mailRaw(1, "Oma <oma@x.example>", "Sonntag?"))
	s.Add(t, "INBOX", mailRaw(2, "Hof <kurse@x.example>", "Drehkurs"))
	name := konto(t, h, s.Port)
	h.s.laufMerken(Lauf{ID: "a", At: isoNow(), Trigger: VonTray, Status: "done", Sort: []LaufSort{{Account: name, Unmatched: 12,
		Senders: []LaufAbsender{{Address: "oma@x.example", Name: "Oma", N: 7}, {Address: "kurse@x.example", Name: "Hof", N: 5}}}}})
	soll := func(when, want string) {
		t.Helper()
		if got := gemeldet(holeUebersicht(t, h)); got != want {
			t.Errorf("%s: %q, want %q", when, got, want)
		}
	}

	soll("before the first backup nobody can tell people from others", "")
	sichere(t, h, `{}`)
	soll("nothing sent yet", "oma kurse")
	s.Add(t, "Gesendet", gesendet(1, "Hof <info@x.example>, Oma <OMA@x.example>")) // the other address at the same domain says nothing of the courses
	sichere(t, h, `{}`)
	soll("written to, without a new run", "kurse")
	if l := h.s.laeufeListe(); len(l[len(l)-1].Sort[0].Senders) != 2 {
		t.Errorf("the recorded senders changed: %+v", l)
	}
	setzeAbsender(t, h, "ausblenden", `{"address":"kurse@x.example"}`, 200)
	soll("„Nicht mehr melden“ stays", "")
	setzeAbsender(t, h, "melden", `{"address":"kurse@x.example"}`, 200)

	// A second account, paused at first
	zwei := imaptest.Start(t, imaptest.Options{User: "zwei@beispiel.de"})
	w := do(h, "POST", "/api/konten", fmt.Sprintf(`{"user":"zwei@beispiel.de","host":"127.0.0.1","port":%d,"method":"sort-server","paused":true}`, zwei.Port), true)
	if w.Code != 200 {
		t.Fatal(w.Body)
	}
	konten, err := h.s.Accounts.List()
	if err != nil || len(konten) != 2 || konten[1].Backup.Enabled {
		t.Fatalf("accounts: %+v %v", konten, err)
	}
	h.s.laufMerken(Lauf{ID: "b", At: isoNow(), Trigger: VonTray, Status: "done", Sort: []LaufSort{{Account: konten[1].Name,
		Senders: []LaufAbsender{{Address: "oma@x.example", N: 9}, {Address: "verein@x.example", N: 8}}}}})
	soll("a paused account is not reported", "kurse")
	hol[any](t, h, "PATCH", "/api/konten/"+konten[1].Name, `{"paused":false}`, 200)
	soll("nor one that has no backup yet", "kurse")
}

// The agent's tool leaves people out, too, and says how many.
func TestAgentLeuteOhneRegel(t *testing.T) {
	f := agentServer(t)
	f.an(true)
	_, token := f.agent("Codex", `,"noPasskey":true`)
	cs := f.sitzung(token)
	konto := func() map[string]any {
		t.Helper()
		return f.ok(cs, "senders_without_rule", nil)["accounts"].([]any)[0].(map[string]any)
	}
	if k := konto(); !strings.Contains(fmt.Sprint(k["senders"]), "oma@example.org") || k["people_left_out"] != nil {
		t.Errorf("nobody written to: %v", k)
	}
	f.infoIMAP.Create(t, "Gesendet")
	f.infoIMAP.Add(t, "Gesendet", gesendet(1, "Oma <oma@example.org>"))
	sichere(t, f.h, `{}`)
	if k := konto(); len(k["senders"].([]any)) != 0 || k["people_left_out"] != 1.0 || k["mails_without_rule"] != 1.0 {
		t.Errorf("written to: %v", k)
	}
}

// The assistant does not see them in its list either, unless it looks for them.
func TestAssistentLeute(t *testing.T) {
	a := mitAssistent(t, nil)
	data := filepath.Join(a.dir, "MAIL")
	a.konfig.Backup = backup.New(backup.Config{DataDir: func() (home.DataDir, error) { return home.DataDir{Path: data, Source: "Test"}, nil },
		Accounts: a.konfig.Accounts.List, Vault: a.konfig.Vault, IMAP: imapx.Options{Plain: true}, StateDir: a.konfig.StateDir})
	a.konfig.Search = search.New(search.Options{DataDir: func() (string, error) { return data, nil }, Hosts: a.konfig.Accounts.Hosts})
	t.Cleanup(a.konfig.Search.Close)
	a.neu()
	start(t, a.h, "/api/vault/init", `{"mode":"hello"}`) // the backup wants the password from the vault
	start(t, a.h, "/api/konten/"+kontoInfo+"/passwort", fmt.Sprintf(`{"password":%q}`, imaptest.Password))
	a.info.Create(t, "Gesendet")
	a.info.Add(t, "Gesendet", gesendet(1, "Hof <kurse@hof.example>"))
	sichere(t, a.h, `{"accounts":["info"]}`)
	g := a.mit(`"info"`, false, func(w *werkzeuge, _ assistant.Job) {
		if text, ok := w.ruf("senders", map[string]any{}); !ok || strings.Contains(text, "hof.example") || !strings.Contains(text, "(3 mails of 1 people the user has written to are left out") {
			t.Errorf("senders: %v %s", ok, text)
		}
		if text, ok := w.ruf("senders", map[string]any{"contains": "hof"}); !ok || !strings.Contains(text, "3 · Töpferhof <kurse@hof.example>") {
			t.Errorf("looked for: %v %s", ok, text)
		}
	})
	if g.State != gesprFertig {
		t.Fatalf("%+v %+v", g, g.Problem)
	}
}
