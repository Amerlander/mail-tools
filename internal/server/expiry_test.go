package server

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mail-tools/internal/imapx/imaptest"
)

// The period of the last place, through the API: the overview asks, only a confirmation deletes, and then the search forgets the mail. What is on the server stays.
func TestExpiredMailsOverAPI(t *testing.T) {
	h, data := backupServer(t)
	u := h.s.Upkeep
	s := imaptest.Start(t, imaptest.Options{})
	raw := func(id int, subject string, days int) string {
		return fmt.Sprintf("Message-ID: <x%d@test>\r\nDate: %s\r\nFrom: Oma <oma@example.org>\r\nTo: info@toepferei-holt.example\r\nSubject: %s\r\n\r\nHallo\r\n",
			id, time.Now().AddDate(0, 0, -days).Format(time.RFC1123Z), subject)
	}
	s.Add(t, "INBOX", raw(1, "Gartenplan", 900))
	s.Add(t, "INBOX", raw(2, "Reisebericht", 900))
	s.Add(t, "INBOX", raw(3, "Kuchenrezept", 1))
	name := konto(t, h, s.Port)
	post := func(body string, want int, text string) {
		t.Helper()
		if w := do(h, "POST", "/api/backup/expired", body, true); w.Code != want || !strings.Contains(w.Body.String(), text) {
			t.Fatalf("%s: %d %s", body, w.Code, w.Body)
		}
	}
	here := func(subject string) (n int) {
		filepath.WalkDir(filepath.Join(data, name), func(p string, _ os.DirEntry, _ error) error {
			if strings.HasSuffix(p, ".eml") && strings.Contains(p, subject) {
				n++
			}
			return nil
		})
		return n
	}
	backup := func() {
		t.Helper()
		start(t, h, "/api/backup/run", `{}`)
		if j := warteAuf(t, h, "/api/backup/job"); j["status"] != "done" {
			t.Fatalf("backup: %v", j)
		}
		warteIndex(t, h)
		u.Idle()
	}

	backup()
	if w := do(h, "PUT", "/api/backup/copy", `{"lastMonths":7}`, true); w.Code != 400 {
		t.Errorf("7 months: %d %s", w.Code, w.Body)
	}
	if w := do(h, "PUT", "/api/backup/copy", `{"lastMonths":24}`, true); w.Code != 200 || !strings.Contains(w.Body.String(), `"lastMonths":24`) {
		t.Fatalf("2 years: %d %s", w.Code, w.Body)
	}
	u.Idle()
	if q := holeUebersicht(t, h).Expiry.Question; q != nil {
		t.Fatalf("both are on the server: %+v", q)
	}

	// One leaves the server, and the next whole pass sees that
	loesche(t, s, 1)
	setze(t, h, name, `{"match":"week"}`)
	ago(t, h, name, 8)
	kurzLauf(t, h, VonTray)
	warteIndex(t, h)
	u.Idle()
	q := holeUebersicht(t, h).Expiry.Question
	if q == nil || q.N != 1 || q.Months != 24 || len(q.Accounts) != 1 || q.Accounts[0].Account != name {
		t.Fatalf("question: %+v, match %+v, mailboxes that stay %+v", q, matchOf(t, h), holeUebersicht(t, h).Expiry.Unknown)
	}
	list := do(h, "GET", "/api/backup/expired?id="+q.ID+"&account="+name, "", true)
	if x := jsonOf(t, list.Body)["mails"].([]any); len(x) != 1 || x[0].(map[string]any)["subject"] != "Gartenplan" {
		t.Errorf("list: %v", x)
	} else { // each can be looked at before
		q := url.Values{"account": {name}, "path": {x[0].(map[string]any)["path"].(string)}}
		id := jsonOf(t, do(h, "GET", "/api/suche/stelle?"+q.Encode(), "", true).Body)["id"]
		if w := do(h, "GET", fmt.Sprint("/api/suche/mail/", id), "", true); w.Code != 200 || !strings.Contains(w.Body.String(), "Gartenplan") {
			t.Errorf("by its folder in the backup: %v, %d %s", id, w.Code, w.Body)
		}
	}

	post(fmt.Sprintf(`{"id":%q,"answer":"delete","accounts":[%q]}`, q.ID, name), 400, "ausdrücklich")
	post(fmt.Sprintf(`{"id":%q,"answer":"delete","accounts":[],"confirm":true}`, q.ID), 400, "Postfach")
	post(fmt.Sprintf(`{"id":"other","answer":"delete","accounts":[%q],"confirm":true}`, name), 409, "nicht mehr aktuell")
	if here("Gartenplan") != 1 || len(treffer(t, h, "Gartenplan")) != 1 {
		t.Fatal("gone without a confirmation")
	}
	post(fmt.Sprintf(`{"id":%q,"answer":"delete","accounts":[%q],"confirm":true}`, q.ID, name), 200, `"deleting":{`)
	u.Idle()
	if here("Gartenplan") != 0 || here("Reisebericht") != 1 || here("Kuchenrezept") != 1 {
		t.Errorf("here: %d %d %d", here("Gartenplan"), here("Reisebericht"), here("Kuchenrezept"))
	}
	if e := holeUebersicht(t, h).Expiry; e.Question != nil || e.Deleting != nil || e.Last == nil || e.Last.N != 1 {
		t.Errorf("afterwards: %+v", e)
	}
	warteBis(t, "the search to forget it", func() (any, bool) {
		n := len(treffer(t, h, "Gartenplan"))
		return n, n == 0
	})
}
