package server

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mail-tools/internal/backup"
	"mail-tools/internal/home"
	"mail-tools/internal/vault"
)

// Windows Hello lies unanswered behind the browser: every page still loads, and says who is waited for.
func TestPagesWhileVaultAsks(t *testing.T) {
	asked, answer := make(chan struct{}, 10), make(chan struct{})
	h, data := backupServer(t)
	v := &vault.Vault{File: filepath.Join(t.TempDir(), "hello.json"), HelloSign: signiert} // instead of its own with a master password
	if _, err := v.Init("hello"); err != nil {
		t.Fatal(err)
	}
	h.s.Vault = v
	name := hol[struct{ Account kontoOut }](t, h, "POST", "/api/konten", `{"label":"A","user":"a@beispiel.de","host":"127.0.0.1","port":1,"password":"geheim"}`, 200).Account.Name
	locked := &vault.Vault{File: v.File, Front: func() bool { return true }, HelloSign: func(c string, create bool, k string) (string, error) {
		asked <- struct{}{}
		<-answer
		return signiert(c, create, k)
	}}
	h.s.Vault = locked // as after a new start
	h.s.Backup = backup.New(backup.Config{DataDir: func() (home.DataDir, error) { return home.DataDir{Path: data, Source: "Test"}, nil },
		Accounts: h.s.Accounts.List, Vault: locked, StateDir: h.s.StateDir, Upkeep: h.s.Upkeep})

	if q := hol[tresorFrage](t, h, "GET", "/api/tresor", "", 200); q != (tresorFrage{}) {
		t.Errorf("nobody has asked for a password yet: %+v", q)
	}
	test := make(chan *httptest.ResponseRecorder, 1)
	go func() { test <- do(h, "POST", "/api/konten/"+name+"/test", "", true) }()
	select {
	case <-asked:
	case w := <-test:
		t.Fatalf("the test of the account did not ask for the vault: %d %s", w.Code, w.Body)
	}

	for _, path := range strings.Fields(`uebersicht konten ordner zeitplan newsletter anfragen agenten assistent einrichtung entwurf laeufe fassung update kurz/job
		sorter/job sorter/rules sorter/runs regeln/alle regeln/eigene regeln/gruppen regeln/hinweis regeln/ordner regeln/orte regeln/zielordner
		backup/job backup/status backup/resort/job backup/resort/runs backup/restore/job backup/restore/overview backup/match/answers backup/images
		suche/status suche/query?q=x transfer/job transfer/follow tresor`) {
		w := make(chan *httptest.ResponseRecorder, 1)
		go func() { w <- do(h, "GET", "/api/"+path, "", true) }()
		select {
		case r := <-w:
			if r.Code == http.StatusNotFound {
				t.Errorf("%s: %d %s", path, r.Code, r.Body)
			}
		case <-time.After(2 * time.Minute): // long, for a busy computer; it would wait for good
			t.Fatalf("%s waits for Windows Hello", path)
		}
	}
	if q := hol[tresorFrage](t, h, "GET", "/api/tresor", "", 200); q.Asks != "hello" || !q.Front {
		t.Errorf("the page is told %+v", q)
	}
	if r := hol[struct{ OK bool }](t, h, "POST", "/api/tresor/vorn", "", 200); !r.OK {
		t.Error("the window stays behind")
	}
	close(answer)
	if w := <-test; w.Code != 200 {
		t.Errorf("test of the account: %d %s", w.Code, w.Body)
	}
	if q := hol[tresorFrage](t, h, "GET", "/api/tresor", "", 200); q.Asks != "" {
		t.Errorf("still asked after the answer: %+v", q)
	}
}
