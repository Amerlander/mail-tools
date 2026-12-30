package server

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mail-tools/internal/imapx/imaptest"
)

// A period for the backup folder, through the API: older mails are only in the second copy, and the search still finds
// and opens them.
func TestColdMailsOverAPI(t *testing.T) {
	h, data := backupServer(t)
	u := h.s.Upkeep
	s := imaptest.Start(t, imaptest.Options{})
	raw := func(id int, subject string, days int) string {
		return fmt.Sprintf("Message-ID: <c%d@test>\r\nDate: %s\r\nFrom: Oma <oma@example.org>\r\nTo: info@toepferei-holt.example\r\nSubject: %s\r\n\r\nHallo\r\n",
			id, time.Now().AddDate(0, 0, -days).Format(time.RFC1123Z), subject)
	}
	s.Add(t, "INBOX", raw(1, "Kuchenrezept", 1))
	s.Add(t, "INBOX", raw(2, "Gartenplan", 200))
	s.Add(t, "INBOX", raw(3, "Reisebericht", 400))
	name := konto(t, h, s.Port)
	dir := filepath.Join(filepath.Dir(data), "Kopie")
	put := func(body string, want int, text string) {
		t.Helper()
		if w := do(h, "PUT", "/api/backup/copy", body, true); w.Code != want || !strings.Contains(w.Body.String(), text) {
			t.Fatalf("%s: %d %s", body, w.Code, w.Body)
		}
		u.Idle()
	}
	sichern := func() {
		t.Helper()
		start(t, h, "/api/backup/run", `{}`)
		if j := warteAuf(t, h, "/api/backup/job"); j["status"] != "done" {
			t.Fatalf("backup: %v", j)
		}
		warteIndex(t, h)
		u.Idle()
	}
	here := func() (n int) {
		filepath.WalkDir(filepath.Join(data, name), func(p string, _ os.DirEntry, _ error) error {
			if strings.HasSuffix(p, ".eml") {
				n++
			}
			return nil
		})
		return n
	}
	// mail opens the preview of the only hit
	mail := func(subject string) (int, map[string]any) {
		t.Helper()
		hits := jsonOf(t, do(h, "GET", "/api/suche/query?q="+subject, "", true).Body)["hits"].([]any)
		if len(hits) != 1 {
			t.Fatalf("%s: %d hits", subject, len(hits))
		}
		w := do(h, "GET", fmt.Sprintf("/api/suche/mail/%.0f", hits[0].(map[string]any)["id"]), "", true)
		return w.Code, jsonOf(t, w.Body)
	}
	index := func(modus string) map[string]any {
		t.Helper()
		start(t, h, "/api/suche/index", fmt.Sprintf(`{"modus":%q}`, modus))
		h.s.Search.Idle()
		return jsonOf(t, do(h, "GET", "/api/suche/status", "", true).Body)
	}

	put(`{"keepMonths":3}`, 400, "zuerst eine zweite Kopie")
	put(fmt.Sprintf(`{"dir":%q}`, dir), 200, `"keepMonths":0`)
	sichern()
	put(`{"keepMonths":500}`, 400, "Zeitraum")
	put(`{}`, 400, "Ordner angeben")
	if p := jsonOf(t, do(h, "GET", "/api/backup/copy/keep?months=3", "", true).Body); p["hot"] != 1.0 || p["leave"] != 2.0 || p["leaveBytes"] == 0.0 {
		t.Errorf("plan: %v", p)
	}
	if w := do(h, "GET", "/api/backup/copy/keep", "", true); w.Code != 400 {
		t.Errorf("plan without a period: %d %s", w.Code, w.Body)
	}
	put(`{"keepMonths":3}`, 200, `"keepMonths":3`)
	if p := jsonOf(t, do(h, "GET", "/api/backup/copy/keep?months=12", "", true).Body); p["hot"] != 2.0 || p["leave"] != 0.0 {
		t.Errorf("plan with some gone already: %v", p)
	}
	st, err := u.Status()
	if err != nil || here() != 1 || st.Copy.Cold != 2 || st.Copy.Mails != 3 {
		t.Fatalf("status: %d mails here, %+v %v", here(), st, err)
	}
	put(`{"dir":""}`, 400, "liegen nur noch in der zweiten Kopie")

	// The index keeps them when it is brought up to date, and also finds them when it is built anew
	for _, modus := range []string{"aktualisieren", "neu"} {
		if x := index(modus); x["total"] != 3.0 || x["lastErrors"] != 0.0 {
			t.Fatalf("index (%s): %v", modus, x)
		}
	}
	if code, m := mail("Gartenplan"); code != 200 || m["cold"] != true || !strings.Contains(m["text"].(string), "Hallo") {
		t.Errorf("preview: %d %v", code, m)
	}
	if code, m := mail("Kuchenrezept"); code != 200 || m["cold"] != false {
		t.Errorf("preview: %d %v", code, m)
	}
	if o := holeUebersicht(t, h); !o.Backup.Copy || problemTexte(o) != "" {
		t.Errorf("overview: %s", problemTexte(o))
	}
	sichern() // the server still has all three: nothing comes twice
	if here() != 1 || len(treffer(t, h, "Gartenplan")) != 1 {
		t.Errorf("after another backup: %d mails here", here())
	}

	// Out of reach: still found, and the preview says why it does not open. The next index update keeps them.
	if err := os.Rename(dir, dir+"-weg"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(5200 * time.Millisecond) // what the copy said a moment ago counts this long
	if x := index("aktualisieren"); x["total"] != 3.0 {
		t.Errorf("index without the copy: %v", x)
	}
	if code, m := mail("Gartenplan"); code != 409 || !strings.Contains(fmt.Sprint(m["error"]), "nur in der zweiten Kopie") {
		t.Errorf("preview without the copy: %d %v", code, m)
	}
	if o := holeUebersicht(t, h); problemTexte(o) != "" {
		t.Errorf("overview without the copy: %s", problemTexte(o)) // an unplugged drive is none as long as nothing is missing there
	}
	// Built anew without the copy: they are missing, that is said, and they come with the next update
	if x := index("neu"); x["total"] != 1.0 || x["lastErrors"] != 1.0 {
		t.Errorf("index anew without the copy: %v", x)
	}
	if err := os.Rename(dir+"-weg", dir); err != nil {
		t.Fatal(err)
	}
	time.Sleep(5200 * time.Millisecond)
	if x := index("aktualisieren"); x["total"] != 3.0 || x["lastErrors"] != 0.0 {
		t.Errorf("index with the copy again: %v", x)
	}

	// How often the copy is checked; a mail that is damaged there and nowhere else is said on the overview
	put(`{"checkEvery":"immer"}`, 400, "monatlich")
	put(`{"checkEvery":"quarter"}`, 200, `"every":"quarter"`)
	st, _ = u.Status()
	var eml string
	filepath.WalkDir(filepath.Join(dir, name), func(p string, _ os.DirEntry, _ error) error {
		if strings.HasSuffix(p, ".eml") && strings.Contains(p, "Gartenplan") {
			eml = p
		}
		return nil
	})
	intact, err := os.ReadFile(eml)
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(eml, []byte("Schrott"), 0o644)
	start(t, h, "/api/backup/copy/check", "")
	u.Idle()
	st, _ = u.Status()
	if f := st.Copy.Check.Findings; len(f) != 1 || !f[0].Only || !f[0].Server || st.Copy.Check.Every != "quarter" {
		t.Fatalf("damaged in the copy: %+v", st.Copy.Check)
	}
	if o := holeUebersicht(t, h); o.Backup.Copy || problemTexte(o) != "[archiv/backup] Eine Mail, die nur in der zweiten Kopie liegt, ist dort beschädigt oder fehlt. Eine unversehrte Fassung zum Holen gibt es nicht. Sie kann noch auf dem Mailserver liegen.\n" {
		t.Errorf("overview: %q", problemTexte(o))
	}
	os.WriteFile(eml, intact, 0o644)
	start(t, h, "/api/backup/copy/check", "")
	u.Idle()
	if o := holeUebersicht(t, h); !o.Backup.Copy || problemTexte(o) != "" {
		t.Errorf("overview afterwards: %q", problemTexte(o))
	}
	if w := do(h, "POST", "/api/backup/copy/accept", fmt.Sprintf(`{"account":%q,"path":"x"}`, name), true); w.Code != 400 {
		t.Errorf("accepted a mail that is not listed: %d %s", w.Code, w.Body)
	}

	put(`{"keepMonths":0}`, 200, `"keepMonths":0`)
	if x := index("aktualisieren"); here() != 3 || x["total"] != 3.0 || x["lastErrors"] != 0.0 {
		t.Errorf("back: %d mails here, %v", here(), x)
	}
	if f, _ := u.Status(); f.Copy.Cold != 0 || len(f.Check.Findings) != 0 {
		t.Errorf("status: %+v", f)
	}
}
