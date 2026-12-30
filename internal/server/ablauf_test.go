package server

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"

	"mail-tools/internal/accounts"
	"mail-tools/internal/imapx/imaptest"
	"mail-tools/internal/rules"
)

// A sync: which steps run, in which order, and what it leaves alone.

var reMessageID = regexp.MustCompile(`(?im)^message-id:\s*(<[^>]+>)`)

// postfachStand: the Message-IDs in these folders of the server, by folder.
func postfachStand(t *testing.T, s *imaptest.Server, folders ...string) string {
	t.Helper()
	out := ""
	for _, f := range folders {
		ids := []string{}
		for _, m := range s.Mails(t, f) {
			ids = append(ids, reMessageID.FindStringSubmatch(string(m.Raw))[1])
		}
		slices.Sort(ids)
		out += f + ": " + strings.Join(ids, " ") + "\n"
	}
	return out
}

func lies(t *testing.T, file string) string {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func unbestaetigtOrdner(t *testing.T, h *Server) rules.Folder {
	t.Helper()
	f, err := h.s.Rules().Folders()
	if err != nil {
		t.Fatal(err)
	}
	return f.Unconfirmed()
}

// zeitplanDatei gives the server a schedule.json with this content (empty: none).
func zeitplanDatei(t *testing.T, h *Server, inhalt string) {
	t.Helper()
	if h.s.ZeitplanFile = filepath.Join(t.TempDir(), "schedule.json"); inhalt != "" {
		if err := os.WriteFile(h.s.ZeitplanFile, []byte(inhalt), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func kurzLauf(t *testing.T, h *Server, trigger string) map[string]any {
	t.Helper()
	if err := h.StartKurz(trigger); err != nil {
		t.Fatal(err)
	}
	return warteAuf(t, h, "/api/kurz/job")
}

// A run moves the same mails on the server as when it sorted first and backed up afterwards: also a mail whose sender the owner only gets to know through this very backup, and new senders that are set aside.
func TestAblaufVerschiebtDasselbe(t *testing.T) {
	fuellen := func() *imaptest.Server {
		s := testPostfach(t)
		s.Create(t, "Sent")
		s.Create(t, "Kunden")
		s.Add(t, "Sent", strings.Replace(mailRaw(90, "Ich <"+imaptest.User+">", "Hallo"), "info@toepferei-holt.example", "Lena <lena@friend.example>", 1))
		s.AddAt(t, "Kunden", mailRaw(91, "Kunde <kunde@kunden.example>", "Auftrag"), time.Now().AddDate(0, -6, 0))
		const echt = "dkim=pass header.d=friend.example"
		s.Add(t, "INBOX", geprueft(10, `"Lena Weber (Spotify)" <lena@friend.example>`, "Playlist", echt))
		s.Add(t, "INBOX", geprueft(11, "Spotify Lena <lena@fremd.example>", "Playlist", "dkim=pass header.d=fremd.example"))
		s.Add(t, "INBOX", geprueft(12, "Bank <bank@bank.example>", "Ihr Konto", durchgefallen))
		s.Add(t, "INBOX", mailRaw(13, "REWE eBon <ebon@rewe.de>", "Dein REWE eBon vom 13.10."), imap.FlagFlagged)
		return s
	}
	h1, _ := backupServer(t)
	s1 := fuellen()
	konto(t, h1, s1.Port)
	h2, _ := backupServer(t)
	s2 := fuellen()
	name := konto(t, h2, s2.Port)
	zeitplanDatei(t, h2, `{"intervalHours":6,"changedAt":"2026-01-01T00:00:00.000Z"}`)

	ordner := []string{"INBOX"}
	runde := func() {
		t.Helper()
		// before: the server first, the backup afterwards
		start(t, h1, "/api/sorter/apply", fmt.Sprintf(`{"dryRunId":%q}`, probelauf(t, h1)["dryRunId"]))
		warte(t, h1)
		start(t, h1, "/api/backup/run", `{}`)
		warteAuf(t, h1, "/api/backup/job")
		warteIndex(t, h1)
		// now
		if k := kurzLauf(t, h2, VonZeitplan); k["status"] != "done" || k["problem"] != nil || k["steps"].(map[string]any)["server"] != true {
			t.Fatalf("run: %v", k)
		}
		warteIndex(t, h2)
		runs, err := json.Marshal(jsonOf(t, do(h1, "GET", "/api/laeufe", "", true).Body)["runs"])
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range regexp.MustCompile(`"dest":"([^"]+)"`).FindAllStringSubmatch(lies(t, filepath.Join(h1.s.StateDir, "moves.jsonl")), -1) {
			if !slices.Contains(ordner, m[1]) {
				ordner = append(ordner, m[1])
			}
		}
		if alt, neu := postfachStand(t, s1, ordner...), postfachStand(t, s2, ordner...); alt != neu {
			t.Errorf("before:\n%s\nnow:\n%s\n%s", alt, neu, runs)
		}
	}
	runde()
	if len(ordner) < 4 {
		t.Fatalf("too little moved to compare: %v", ordner)
	}
	// Now the owner's acquaintances are known on both sides
	for i, s := range []*imaptest.Server{s1, s2} {
		if i == 0 && s.Count(t, "INBOX") == 0 {
			t.Fatal("nothing left in the inbox")
		}
		s.Add(t, "INBOX", geprueft(20, `"Lena Weber (Spotify)" <lena@friend.example>`, "Noch eine", "dkim=pass header.d=friend.example"))
		s.Add(t, "INBOX", geprueft(21, "Wer <wer@neu.example>", "Kennen wir uns?", durchgefallen))
		s.Add(t, "INBOX", geprueft(22, "Kunde <kunde@kunden.example>", "Auftrag 2", "dkim=pass header.d=kunden.example"))
		s.Add(t, "INBOX", mailRaw(23, "REWE eBon <ebon@rewe.de>", "Dein REWE eBon vom 14.10."))
	}
	runde()

	// What was set aside is there in the backup as well, and stays when the backup is sorted again
	aside := unbestaetigtOrdner(t, h2)
	if !slices.Contains(ordner, strings.Join(aside.Path, "/")) {
		t.Fatalf("nothing set aside: %v", ordner)
	}
	for _, m := range vorschauVon(t, h2, backupNeu(t, h2, name)).Mails { // the receipt with a star stayed on the server, and Lena is known by now
		if m.Subject != "Dein REWE eBon vom 13.10." && !strings.Contains(m.From, "lena@") {
			t.Errorf("moves in the backup: %+v", m)
		}
	}
}

// With „Nur sichern“ nothing changes on the server, and nobody counts what could be sorted. The backup looks like the mailbox all along.
func TestAblaufOhneServer(t *testing.T) {
	var ende KurzErgebnis
	h, _ := kurzServer(t, func(e KurzErgebnis) { ende = e })
	s := testPostfach(t)
	name := konto(t, h, s.Port)
	os.Remove(h.s.ZeitplanFile) // a new installation
	h.s.LaeufeFile = filepath.Join(t.TempDir(), "runs.jsonl")
	methode(t, h, name, accounts.BackupOnly)
	inBackup := func(want int) {
		t.Helper()
		data, err := h.s.dataDir()
		if err != nil {
			t.Fatal(err)
		}
		if d, err := os.ReadDir(filepath.Join(data, name, "INBOX")); err != nil || len(d) != want {
			t.Errorf("inbox of the backup: %d mails, want %d, %v", len(d), want, err)
		}
	}

	z := hol[zeitplanAusgabe](t, h, "GET", "/api/zeitplan", "", 200)
	if z.Steps != (Schritte{Backup: true}) || z.Does != "backup" {
		t.Fatalf("new: %+v", z)
	}
	k := kurzLauf(t, h, VonZeitplan)
	if k["status"] != "done" || k["moved"] != 0.0 || s.Count(t, "INBOX") != 4 || ende.Message != "Synchronisiert: 1 von 1 Postfach gesichert." {
		t.Errorf("run: %v, inbox %d, told: %+v", k, s.Count(t, "INBOX"), ende)
	}
	inBackup(4)
	h.s.mu.Lock()
	if n := len(h.s.dryRuns); n != 0 {
		t.Errorf("%d dry runs left", n)
	}
	h.s.mu.Unlock()

	// Switching the schedule on does not switch the server on
	z = hol[zeitplanAusgabe](t, h, "PUT", "/api/zeitplan", `{"intervalHours":6}`, 200)
	if z.Steps != (Schritte{Backup: true}) {
		t.Errorf("switched on: %+v", z.Steps)
	}
	s.Add(t, "INBOX", mailRaw(5, "REWE eBon <ebon@rewe.de>", "Dein REWE eBon vom 13.10."))
	if k = kurzLauf(t, h, VonZeitplan); k["status"] != "done" || k["moved"] != 0.0 || s.Count(t, "INBOX") != 5 {
		t.Errorf("not sorted: %v, inbox %d", k, s.Count(t, "INBOX"))
	}
	inBackup(5)

	// Once it is „Postfach sortieren“, a run sorts there
	methode(t, h, name, accounts.SortServer)
	if z = hol[zeitplanAusgabe](t, h, "GET", "/api/zeitplan", "", 200); z.Steps != (Schritte{true, true}) || z.Does != "sort-server" {
		t.Errorf("sorted: %+v", z)
	}
	if k = kurzLauf(t, h, VonZeitplan); k["moved"] != 4.0 || s.Count(t, "INBOX") != 1 {
		t.Errorf("sorted: %v", k)
	}
}

// An account whose backup fails is left alone on the server, the other one goes on. A paused one is not touched at all.
func TestAblaufSicherungScheitert(t *testing.T) {
	h, _ := kurzServer(t, nil)
	gut, schlecht := testPostfach(t), testPostfach(t)
	konto(t, h, gut.Port)
	w := do(h, "POST", "/api/konten", fmt.Sprintf(`{"user":"zwei@example.org","host":"127.0.0.1","port":%d,"method":"sort-server","label":"Zwei"}`, schlecht.Port), true)
	if w.Code != 200 {
		t.Fatal(w.Body)
	}
	zwei := jsonOf(t, w.Body)["account"].(map[string]any)["name"].(string)
	hol[any](t, h, "POST", "/api/konten/"+zwei+"/passwort", `{"password":"falsch"}`, 200)

	k := kurzLauf(t, h, VonZeitplan)
	msg := k["message"].(string)
	if k["status"] != "done" || k["problem"] != true || k["moved"] != 3.0 || gut.Count(t, "INBOX") != 1 || schlecht.Count(t, "INBOX") != 4 ||
		!strings.Contains(msg, "1 von 2 Postfächern gesichert; 1 mit Fehler (Details unter „Backup“), auf dem Server dort nichts geändert;") {
		t.Errorf("one fails: %v", k)
	}

	hol[any](t, h, "POST", "/api/konten/"+zwei+"/passwort", fmt.Sprintf(`{"password":%q}`, imaptest.Password), 200)
	hol[any](t, h, "PATCH", "/api/konten/"+zwei, fmt.Sprintf(`{"paused":true,"imap":{"user":%q,"host":"127.0.0.1","port":%d}}`, imaptest.User, schlecht.Port), 200)
	if k = kurzLauf(t, h, VonZeitplan); k["problem"] != nil || k["moved"] != 0.0 || !strings.Contains(k["message"].(string), "1 von 1 Postfach gesichert") || schlecht.Count(t, "INBOX") != 4 {
		t.Errorf("paused: %v", k)
	}
	hol[any](t, h, "PATCH", "/api/konten/"+zwei, `{"paused":false}`, 200)
	if k = kurzLauf(t, h, VonZeitplan); k["problem"] != nil || k["moved"] != 3.0 || schlecht.Count(t, "INBOX") != 1 {
		t.Errorf("goes on as before: %v", k)
	}
}

// A folder one account has and the other does not is new in that one.
func TestVergleichNeueOrdner(t *testing.T) {
	var b bilanz
	b.add("INBOX", "a", 3, true)
	b.add("Lesen", "a", 2, true)
	b.add("INBOX", "b", 4, true)
	b.add("Lesen", "b", 0, false)
	b.add("Reisen", "b", 0, false)
	b.move("INBOX", "Lesen")
	b.move("INBOX", "Lesen")
	b.move("INBOX", "Reisen")
	if v := b.vergleich(); v.Moves != 3 || v.Created != 2 || !reflect.DeepEqual(v.Folders, []ordnerBilanz{
		{Folder: "INBOX", Now: 7, After: 4}, {Folder: "Lesen", Now: 2, After: 4, NewIn: []string{"b"}}, {Folder: "Reisen", After: 1, New: true}}) {
		t.Errorf("%+v", v)
	}
}

// Before mails move the page compares the folders now and afterwards, in the backup and on the server, there also with what stays different
// from the backup. Both runs are in the list, and both go back.
func TestVergleich(t *testing.T) {
	h := uebersichtServer(t)
	s := testPostfach(t)
	s.Add(t, "INBOX", mailRaw(5, "REWE eBon <ebon@rewe.de>", "Dein REWE eBon vom 13.10."), imap.FlagFlagged)
	s.AddAt(t, "INBOX", strings.Replace(mailRaw(6, "REWE eBon <ebon@rewe.de>", "Dein alter REWE eBon"), "2026", "2020", 1), time.Now().AddDate(-6, 0, 0))
	name := konto(t, h, s.Port)
	start(t, h, "/api/backup/run", `{}`)
	warteAuf(t, h, "/api/backup/job")

	inbox := func(v vergleich, now, after int) bool { // first in the list, because mails leave it
		return len(v.Folders) > 0 && reflect.DeepEqual(v.Folders[0], ordnerBilanz{Folder: "INBOX", Now: now, After: after})
	}
	j := backupNeu(t, h, name)
	id := j["dryRunId"].(string)
	v := hol[vergleich](t, h, "GET", "/api/sorter/dryrun/"+id+"/vergleich", "", 200)
	if v.Moves != 5 || v.Created != 2 || len(v.Folders) != 3 || !inbox(v, 6, 1) || len(vorschauVon(t, h, j).Mails) != 5 {
		t.Fatalf("backup: %+v", v)
	}
	for _, f := range v.Folders[1:] {
		if !f.New || f.Now != 0 || f.After == 0 {
			t.Errorf("new folder: %+v", f)
		}
	}
	backupAnwenden(t, h, j)
	hol[any](t, h, "GET", "/api/sorter/dryrun/"+id+"/vergleich", "", 404)

	start(t, h, "/api/sorter/run", `{"since":"2024-01-01"}`)
	id = warte(t, h)["dryRunId"].(string)
	w := hol[vergleich](t, h, "GET", "/api/sorter/dryrun/"+id+"/vergleich", "", 200)
	if w.Moves != 3 || w.Created != 2 || !inbox(w, 6, 3) || w.Differs != (bleibtAnders{Star: 1, Old: 1}) {
		t.Errorf("server: %+v", w)
	}
	start(t, h, "/api/sorter/apply", fmt.Sprintf(`{"dryRunId":%q}`, id))
	warte(t, h)
	hol[any](t, h, "GET", "/api/sorter/dryrun/"+id+"/vergleich", "", 404)

	// In the list both stand as what they are
	l := hol[laufListe](t, h, "GET", "/api/laeufe?nur=verschoben", "", 200)
	if len(l.Runs) != 2 || l.Runs[0].Moved != 3 || len(l.Runs[0].InBackup) != 0 || l.Runs[1].Moved != 0 || len(l.Runs[1].InBackup) != 1 {
		t.Fatalf("runs: %+v", l.Runs)
	}
	b := l.Runs[1].InBackup[0]
	if b.Account != name || b.Moved != 5 || b.Undone != nil || len(b.Folders) != 2 || l.Runs[1].Trigger != VonOberflaeche {
		t.Errorf("in the backup: %+v", b)
	}
	start(t, h, "/api/backup/resort/undo", fmt.Sprintf(`{"account":%q,"runId":%q}`, name, b.RunID))
	warteAuf(t, h, "/api/backup/resort/job")
	if l = hol[laufListe](t, h, "GET", "/api/laeufe?nur=verschoben", "", 200); len(l.Runs) != 2 || l.Runs[1].InBackup[0].Undone == nil {
		t.Errorf("undone: %+v", l.Runs)
	}
}
