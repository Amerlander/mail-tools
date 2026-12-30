package server

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"mail-tools/internal/imapx/imaptest"
)

// A sender the owner has written to, with a brand in the name: the dry run leaves the mail and says why, the check of a rule says it
// too. Not so for a stranger or after a failed check, and an own rule applies to somebody known as well.
func TestSpamregelnKennenBekannte(t *testing.T) {
	h, _ := backupServer(t)
	s := testPostfach(t)
	s.Create(t, "Sent")
	s.Add(t, "Sent", strings.Replace(mailRaw(90, "Ich <"+imaptest.User+">", "Hallo"), "info@toepferei-holt.example", "Lena <lena@friend.example>", 1))
	const lena, echt = "Lena Weber (Spotify) <lena@friend.example>", "dkim=pass header.d=friend.example"
	const header = `"Lena Weber (Spotify)" <lena@friend.example>` // without the quotes the brackets would be a comment
	s.Add(t, "INBOX", geprueft(10, header, "Playlist", echt))
	s.Add(t, "INBOX", geprueft(11, header, "Playlist", durchgefallen))
	s.Add(t, "INBOX", geprueft(12, "Spotify Lena <lena@fremd.example>", "Playlist", "dkim=pass header.d=fremd.example"))

	name := konto(t, h, s.Port)
	type stay struct{ rule, known any }
	plan := func() (moved map[string]string, stays map[string]stay, spared any) {
		t.Helper()
		j := probelauf(t, h)
		var k []struct{ Mails, Stay []map[string]any }
		if err := json.Unmarshal(do(h, "GET", fmt.Sprintf("/api/sorter/dryrun/%s/mails", j["dryRunId"]), "", true).Body.Bytes(), &k); err != nil {
			t.Fatal(err)
		}
		moved, stays = map[string]string{}, map[string]stay{}
		for _, m := range k[0].Mails {
			rule, _, _ := strings.Cut(m["rule"].(string), ":")
			moved[m["from"].(string)+"|"+rule] = m["folder"].(string)
		}
		for _, m := range k[0].Stay {
			stays[m["from"].(string)] = stay{m["rule"], m["known"]}
		}
		return moved, stays, ersteAusgabe(j)["spared"]
	}
	const brand = "phishing-marke-fremde-domain"
	if moved, _, spared := plan(); moved[lena+"|"+brand] == "" || spared != 0.0 {
		t.Fatalf("without a backup nobody is known: %v %v", moved, spared)
	}
	start(t, h, "/api/backup/run", `{}`)
	warteAuf(t, h, "/api/backup/job")
	warteIndex(t, h)

	moved, stays, spared := plan()
	if spared != 1.0 || stays[lena] != (stay{brand, true}) {
		t.Errorf("known: %v %v", spared, stays)
	}
	if moved[lena+"|"+brand] == "" || moved["Spotify Lena <lena@fremd.example>|"+brand] == "" {
		t.Errorf("failed check, stranger: %v", moved)
	}

	check := func(from, origin string) string {
		return strings.TrimSpace(do(h, "POST", "/api/sorter/check", fmt.Sprintf(`{"account":%q,"from":%q,"origin":%q}`, name, from, origin), true).Body.String())
	}
	if got := check(lena, "confirmed"); got != `{"bodyGiven":false,"id":null,"spared":"`+brand+`"}` {
		t.Errorf("check: %s", got)
	}
	if got := check(lena, "failed"); !strings.Contains(got, `"id":"`+brand+`"`) {
		t.Errorf("check, failed: %s", got)
	}

	// Re-sorting the backup leaves the mail as well
	if r := ersteAusgabe(backupNeu(t, h, name)); r["spared"] != 1.0 {
		t.Errorf("re-sorting: %v", r)
	}

	// The owner's own word counts
	if w := do(h, "POST", "/api/regeln/eigene", `{"folder":"spamWerbung","conditions":[{"field":"from","value":"<lena@friend.example>"}]}`, true); w.Code != 200 {
		t.Fatalf("own rule: %d %s", w.Code, w.Body)
	}
	if moved, stays, _ := plan(); moved[lena+"|eigene"] == "" || stays[lena] != (stay{}) {
		t.Errorf("own rule: %v %v", moved, stays)
	}
}
