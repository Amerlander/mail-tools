package server

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"mail-tools/internal/accounts"
	"mail-tools/internal/rules"
	"mail-tools/internal/rules/rulestest"
	"mail-tools/internal/search"
	"mail-tools/internal/vault"
)

const token = "abc123"

// testRules: the general rules with the folder names of rulestest, and the own rules in dir.
func testRules(dir string) func() rules.Source {
	return func() rules.Source {
		return rules.Source{FS: rulestest.FS, Own: filepath.Join(dir, rules.OwnFileName)}
	}
}

func newServer(t *testing.T) http.Handler {
	dir := t.TempDir()
	t.Setenv("MAIL_SORTER_MASTER", "geheim-123")
	return New(Config{
		Port: 4780, Token: token,
		UI: fstest.MapFS{"index.html": {Data: []byte("<h1>Mail-Tools</h1>")}},
		Accounts: &accounts.Store{File: filepath.Join(dir, "accounts.json")},
		Vault: &vault.Vault{File: filepath.Join(dir, "vault.json"), Prompt: func(string) (string, error) { return "geheim-123", nil }},
		Rules: testRules(dir),
		Search: search.New(search.Options{DataDir: func() (string, error) { return filepath.Join(dir, "MAIL"), nil }}),
	})
}

func do(h http.Handler, method, path, body string, cookie bool) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Host = "127.0.0.1:4780"
	if cookie {
		r.Header.Set("Cookie", "foo=1; mt-4780="+token)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestZugriff(t *testing.T) {
	h := newServer(t)
	r := httptest.NewRequest("GET", "/", nil)
	r.Host = "evil.example:4780"
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Errorf("fremder Host: %d", w.Code)
	}
	if w := do(h, "GET", "/", "", false); w.Code != 401 {
		t.Errorf("ohne Cookie: %d", w.Code)
	}
	w = do(h, "GET", "/?token="+token, "", false)
	if w.Code != 302 || w.Header().Get("Location") != "/" || !strings.Contains(w.Header().Get("Set-Cookie"), "mt-4780="+token+"; Path=/; HttpOnly; SameSite=Strict") {
		t.Errorf("Token: %d %v", w.Code, w.Header())
	}
	if w := do(h, "GET", "/?token=falsch", "", false); w.Code != 401 {
		t.Errorf("falsches Token: %d", w.Code)
	}
	w = do(h, "GET", "/", "", true)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Mail-Tools") {
		t.Errorf("Oberflaeche: %d %s", w.Code, w.Body)
	}
	if w := do(h, "GET", "/api/sorter/job", "", true); w.Code != 200 || !strings.Contains(w.Body.String(), "idle") {
		t.Errorf("Aufgabenstatus: %d", w.Code)
	}
	if w := do(h, "GET", "/api/backup/status", "", true); w.Code != 501 {
		t.Errorf("nicht portiert: %d", w.Code)
	}
	if w := do(h, "GET", "/api/suche/status", "", true); w.Code != 200 || !strings.Contains(w.Body.String(), `"exists":false`) || !strings.Contains(w.Body.String(), `"blockiert":null`) {
		t.Errorf("Suche ohne Index: %d %s", w.Code, w.Body)
	}
	if w := do(h, "GET", "/api/suche/query?q=x", "", true); w.Code != 409 {
		t.Errorf("Suche ohne Index: %d %s", w.Code, w.Body)
	}
}

func TestKontenUndTresor(t *testing.T) {
	h := newServer(t)
	// Verbindungstest gegen einen Port, auf dem niemand lauscht (scheitert sofort, ohne Netz)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	zu := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	check := func(w *httptest.ResponseRecorder, code int, want string) map[string]any {
		t.Helper()
		if w.Code != code || !strings.Contains(w.Body.String(), want) {
			t.Fatalf("%d %s (erwartet %d mit %q)", w.Code, w.Body, code, want)
		}
		var m map[string]any
		json.Unmarshal(w.Body.Bytes(), &m)
		return m
	}
	check(do(h, "GET", "/api/konten", "", true), 200, `{"vault":null,"accounts":[]}`)
	check(do(h, "POST", "/api/konten", `{"user":"a@b.de","host":"kein host"}`, true), 400, `"field":"host"`)
	check(do(h, "POST", "/api/konten", `{"user":"a@b.de","host":"x.de","test":true}`, true), 400, `"field":"password"`)
	check(do(h, "POST", "/api/konten", fmt.Sprintf(`{"user":"a@b.de","host":"127.0.0.1","port":%d,"test":true,"password":"pw"}`, zu), true), 422, "lehnt Verbindungen")
	check(do(h, "POST", "/api/konten", `{"user":"a@b.de","host":"x.de","password":"pw","port":"143"}`, true), 200, "noch keinen Tresor")
	check(do(h, "POST", "/api/vault/init", `{"mode":"master"}`, true), 200, "Modus master")
	check(do(h, "POST", "/api/vault/init", `{"mode":"master"}`, true), 400, "existiert schon")
	check(do(h, "POST", "/api/konten/a_b.de/passwort", `{"password":"pw"}`, true), 200, `"ok":true`)
	m := check(do(h, "GET", "/api/konten", "", true), 200, `"inVault":true`)
	if m["vault"].(map[string]any)["mode"] != "master" {
		t.Errorf("vault = %v", m["vault"])
	}
	check(do(h, "PATCH", "/api/konten/a_b.de", fmt.Sprintf(`{"method":"sort-server","imap":{"host":"127.0.0.1","port":%d}}`, zu), true), 200, `"sorter":{"enabled":true}`)
	check(do(h, "POST", "/api/konten/a_b.de/test", ``, true), 200, `{"ok":false,"error":"Server „127.0.0.1“ lehnt Verbindungen`)
	check(do(h, "DELETE", "/api/konten/a_b.de", ``, true), 200, `"ok":true`)
	check(do(h, "DELETE", "/api/konten/a_b.de", ``, true), 400, "gibt es nicht")
	check(do(h, "GET", "/api/konten", "", true), 200, `"accounts":[]`)
}

func TestSorterRegeln(t *testing.T) {
	h := newServer(t)
	// a set with rules for one account
	set := t.TempDir()
	if err := os.CopyFS(set, rulestest.FS); err != nil {
		t.Fatal(err)
	}
	const konto = "info_toepferei-holt.example"
	os.MkdirAll(filepath.Join(set, "accounts", konto), 0o755)
	if err := os.WriteFile(filepath.Join(set, "accounts", konto, "05-x.json"),
		[]byte(`{ "rules": [{ "id": "x", "folder": "lesen", "when": { "to": "shop@toepferei-holt.example" } }] }`), 0o644); err != nil {
		t.Fatal(err)
	}
	h.(*Server).s.Config.Rules = func() rules.Source { return rules.Source{FS: os.DirFS(set)} }
	w := do(h, "GET", "/api/sorter/rules?account="+konto, "", true)
	var list []map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil || w.Code != 200 || len(list) < 50 {
		t.Fatalf("Regeln: %d %s", w.Code, w.Body.String()[:min(300, w.Body.Len())])
	}
	if list[0]["file"] != konto+"/05-x.json" || list[0]["folderPath"] == "" {
		t.Errorf("erste Regel: %v", list[0])
	}
	// ohne Konto (keins hat sorter.enabled): nur die gemeinsamen Regeln
	w = do(h, "GET", "/api/sorter/rules", "", true)
	json.Unmarshal(w.Body.Bytes(), &list)
	if w.Code != 200 || strings.HasPrefix(list[0]["file"].(string), konto) {
		t.Errorf("ohne Konto: %d %v", w.Code, list[0])
	}

	cases := []struct{ body, want string }{
		{`{"account":"info_toepferei-holt.example","from":"REWE eBon <ebon@rewe.de>","subject":"Dein REWE eBon"}`,
			`{"content":false,"file":"common/50-bestellungen.json","folderPath":"7 Bestellungen & Belege","id":"bestellungen-rewe-kassenzettel"}`},
		{`{"from":"x <x@y.example>","body":"Diese E-Mail ist eine Werbeanzeige. Kapseln gegen Gelenkschmerzen"}`,
			`{"content":true,"file":"common/96-spam-inhalt.json","folderPath":"Spam / Gesundheits-Müll","id":"inhalt-advertorial-gesundheit"}`},
		// The mail has just arrived: a notice waits until it is read, then a rule matches
		{`{"from":"Notizen <security@notizen-muster.example>","subject":"Dein Passwort wurde geändert"}`,
			`{"bodyGiven":false,"id":null,"then":"gelesen-konto","thenPath":"6 Benachrichtigungen / Konten & Dienste","waits":"","waitsRead":true}`},
		{`{"from":"Notizen <security@notizen-muster.example>","subject":"Setze dein Passwort zurück"}`, `{"bodyGiven":false,"id":null}`}, // that rule asks for the text
		{`{"from":"Notizen <security@notizen-muster.example>","subject":"Setze dein Passwort zurück","body":"Klicke auf den Link, um dein Passwort zurückzusetzen."}`,
			`{"bodyGiven":true,"id":null,"then":"gelesen-link","thenPath":"6 Benachrichtigungen / Konten & Dienste","waits":"24 Stunden","waitsRead":true}`},
		{`{"from":"freund <a@b.de>","body":"  "}`, `{"bodyGiven":false,"id":null}`},
		{`{"from":"freund <a@b.de>","body":"Hallo"}`, `{"bodyGiven":true,"id":null}`},
	}
	for _, c := range cases {
		w := do(h, "POST", "/api/sorter/check", c.body, true)
		var got map[string]any
		json.Unmarshal(w.Body.Bytes(), &got)
		b, _ := json.Marshal(got)
		if w.Code != 200 || strings.ReplaceAll(string(b), "\\u0026", "&") != c.want {
			t.Errorf("%s: %d %s", c.body, w.Code, w.Body.String())
		}
	}
	// What the mail says about itself: the same invoice, once with nothing to hold against it
	const fake = `{"from":"Baumann Elektrotechnik <no-reply@strandhotel-muster.example>","subject":"Rechnung 2026-4471","body":"Guten Tag, anbei unsere Rechnung. Baumann Elektrotechnik","origin":%q}`
	for origin, want := range map[string]string{"unsigned": "inhalt-betrug-rechnung", "confirmed": "", "": ""} {
		w := do(h, "POST", "/api/sorter/check", fmt.Sprintf(fake, origin), true)
		var got struct{ ID string }
		json.Unmarshal(w.Body.Bytes(), &got)
		if w.Code != 200 || got.ID != want {
			t.Errorf("origin %q: %d %s", origin, w.Code, w.Body)
		}
	}
	if w := do(h, "POST", "/api/sorter/check", `{"account":"../x"}`, true); w.Code != 400 || !strings.Contains(w.Body.String(), "Postfachname") {
		t.Errorf("falsches Konto: %d %s", w.Code, w.Body.String())
	}
}
