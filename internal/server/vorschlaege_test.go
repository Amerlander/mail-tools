package server

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/emersion/go-imap/v2"
)

// „Zum Durchgehen“: what a rule only suggests stays in the inbox after a run and stands on the overview. One click moves it, marked as read, and
// can be taken back; what is to stay in the inbox is not shown again. No run moves any of it by itself.
func TestVorschlaege(t *testing.T) {
	h, _ := backupServer(t)
	s := testPostfach(t)
	s.Add(t, "INBOX", mailRaw(10, "Verein <post@verein.example>", "Halle geschlossen"))
	s.Add(t, "INBOX", mailRaw(11, "Verein <post@verein.example>", "Protokoll"), imap.FlagSeen)
	name := konto(t, h, s.Port)
	start(t, h, "/api/backup/run", `{}`)
	warteAuf(t, h, "/api/backup/job")
	warteIndex(t, h)
	r := regelAnlegen(t, h, `{"folder":"lesen","suggest":true,"conditions":[{"field":"from","value":"verein.example"}]}`)
	if w := do(h, "GET", "/api/regeln/eigene", "", true); !strings.Contains(w.Body.String(), `"suggest":true`) {
		t.Fatalf("the rule: %s", w.Body)
	}

	if res := ersteAusgabe(probelauf(t, h)); res["moved"] != 3.0 || res["suggested"] != 2.0 {
		t.Fatalf("dry run: %v", res)
	}
	sortiere(t, h)
	offen := func(want ...string) {
		t.Helper()
		got := []string{}
		for _, x := range holeUebersicht(t, h).Suggest {
			if x.Account != name || x.Folder != "5 Lesen" || x.Rule != r.ID {
				t.Errorf("on the overview: %+v", x)
			}
			got = append(got, x.MessageID)
		}
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("to go through: %v, want %v", got, want)
		}
	}
	offen("<m10@test>", "<m11@test>")
	post := func(path string, code int, extra string, ids ...string) wegsortiert {
		t.Helper()
		mails := []string{}
		for _, id := range ids {
			mails = append(mails, fmt.Sprintf(`{"account":%q,"messageId":%q}`, name, id))
		}
		w := do(h, "POST", path, `{"mails":[`+strings.Join(mails, ",")+`]`+extra+`}`, true)
		var out wegsortiert
		if json.Unmarshal(w.Body.Bytes(), &out); w.Code != code {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
		return out
	}

	// Looking at it before: in the backup, and from the mail server
	if w := do(h, "GET", "/api/vorschlaege/mail?account="+name+"&messageId=%3Cm10@test%3E", "", true); w.Code != 200 || jsonOf(t, w.Body)["id"].(float64) == 0 {
		t.Errorf("in the backup: %d %s", w.Code, w.Body)
	}
	if w := do(h, "POST", "/api/unbestaetigt/mail", fmt.Sprintf(`{"account":%q,"messageId":"<m10@test>","suggested":true}`, name), true); w.Code != 200 || !strings.Contains(w.Body.String(), "Halle geschlossen") {
		t.Errorf("from the server: %d %s", w.Code, w.Body)
	}

	ungelesen := func(folder string) (n int) {
		for _, m := range s.Mails(t, folder) {
			if !slices.Contains(m.Flags, imap.FlagSeen) {
				n++
			}
		}
		return n
	}
	vorher := ungelesen("INBOX")
	out := post("/api/vorschlaege", 200, "", "<m10@test>", "<m11@test>")
	if out.Moved != 2 || len(out.Runs) != 1 || !slices.Equal(out.Folders, []string{"5 Lesen"}) || out.Backup == backupOhne {
		t.Fatalf("sorted away: %+v", out)
	}
	if n := s.Count(t, "5 Lesen"); n != 2 || ungelesen("5 Lesen") != 0 {
		t.Errorf("in the folder: %d, unread %d", n, ungelesen("5 Lesen"))
	}
	offen()
	if u := holeUebersicht(t, h); u.Sorted.Count != 3 { // what the owner did needs no news
		t.Errorf("sorted since the last look: %+v", u.Sorted)
	}

	if w := do(h, "POST", "/api/sorter/korrektur/zurueck", fmt.Sprintf(`{"account":%q,"runId":%q}`, name, out.Runs[0].RunID), true); w.Code != 200 || jsonOf(t, w.Body)["restored"] != 2.0 {
		t.Fatalf("undo: %d %s", w.Code, w.Body)
	}
	if n := ungelesen("INBOX"); n != vorher {
		t.Errorf("unread after the undo: %d, before %d", n, vorher)
	}
	offen("<m10@test>", "<m11@test>")

	post("/api/vorschlaege/lassen", 200, `,"keep":true`, "<m10@test>")
	probelauf(t, h)
	offen("<m11@test>")
	post("/api/vorschlaege/lassen", 200, `,"keep":false`, "<m10@test>")
	offen("<m10@test>", "<m11@test>")

	post("/api/vorschlaege", 400, "")
	if out := post("/api/vorschlaege", 200, "", "<m99@test>"); out.Moved != 0 || out.Gone != 1 {
		t.Errorf("a mail nobody suggested: %+v", out)
	}
}
