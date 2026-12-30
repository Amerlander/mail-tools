package server

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"mail-tools/internal/backup"
	"mail-tools/internal/home"
	"mail-tools/internal/imapx"
)

// The switch over the API, and a backup from the interface: it is off at first, and once on, no image of spam is loaded, neither from the spam
// folder nor from the inbox, where the rules know it or its sender is forged.
func TestBilderImBackup(t *testing.T) {
	h, data := backupServer(t)
	s := testPostfach(t)
	konto(t, h, s.Port)
	var mu sync.Mutex
	var asked []string
	fetch := func(_ context.Context, url string) ([]byte, error) {
		mu.Lock()
		defer mu.Unlock()
		asked = append(asked, url)
		return []byte("PNG"), nil
	}
	file := filepath.Join(filepath.Dir(data), backup.ImagesFileName)
	h.s.Backup = backup.New(backup.Config{DataDir: func() (home.DataDir, error) { return home.DataDir{Path: data, Source: "Test"}, nil }, Accounts: h.s.Accounts.List,
		Vault: h.s.Vault, IMAP: imapx.Options{Plain: true}, StateDir: h.s.StateDir, Upkeep: h.s.Upkeep, ImagesFile: file, Images: fetch})

	html := func(raw, subject string) string {
		return strings.Replace(raw, "\r\n\r\nHallo", "\r\nMIME-Version: 1.0\r\nContent-Type: text/html\r\n\r\nHallo"+
			` <img src="https://bilder.example/`+strings.ReplaceAll(subject[:5], " ", "_")+`">`, 1)
	}
	mail := func(n int, folder, from, subject string) { s.Add(t, folder, html(mailRaw(n, from, subject), subject)) }
	run := func(want string) {
		t.Helper()
		if w := do(h, "POST", "/api/backup/run", `{"mode":"voll"}`, true); w.Code != 200 {
			t.Fatalf("run: %d %s", w.Code, w.Body)
		}
		if j := warteAuf(t, h, "/api/backup/job"); j["status"] != "done" || j["accounts"].([]any)[0].(map[string]any)["status"] != "ok" {
			t.Fatalf("backup: %v", j)
		}
		warteIndex(t, h)
		mu.Lock()
		defer mu.Unlock()
		slices.Sort(asked)
		if got := strings.Join(asked, " "); got != want {
			t.Errorf("asked for %q, not %q", got, want)
		}
		asked = nil
	}
	is := func(want bool) {
		t.Helper()
		if j := jsonOf(t, do(h, "GET", "/api/backup/images", "", true).Body); j["load"] != want {
			t.Errorf("load: %v", j)
		}
	}
	s.Create(t, "Spam")
	is(false)
	mail(21, "INBOX", "Anna <anna@example.org>", "Brief von Anna")
	run("")

	if w := do(h, "PUT", "/api/backup/images", `{}`, true); w.Code != 400 {
		t.Errorf("without a value: %d %s", w.Code, w.Body)
	}
	is(false)
	if w := do(h, "PUT", "/api/backup/images", `{"load":true}`, true); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	is(true)
	if b, err := os.ReadFile(file); err != nil || !strings.Contains(string(b), `"load": true`) {
		t.Errorf("%s: %s %v", file, b, err)
	}
	mail(22, "INBOX", "Bernd <bernd@example.org>", "Fotos vom Fest")
	mail(23, "INBOX", "Gelenke <a@gelenke.example>", "*** SPAM *** Endlich ohne Schmerzen")
	mail(24, "Spam", "Casino <a@casino.example>", "Bonus")
	s.Add(t, "INBOX", html(geprueft(26, "Bank <info@bank.example>", "Konto gesperrt", durchgefallen), "Konto gesperrt")) // forged, and no rule knows it
	s.Add(t, "INBOX", html(geprueft(27, "Museum <kasse@museum.example>", "Karten", unsigniert), "Karten"))
	run("https://bilder.example/Fotos https://bilder.example/Karte")

	if w := do(h, "PUT", "/api/backup/images", `{"load":false}`, true); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	mail(25, "INBOX", "Bernd <bernd@example.org>", "Mehr Fotos")
	run("")
}
