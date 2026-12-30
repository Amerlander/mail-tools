package server

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	mailtools "mail-tools"
	"mail-tools/internal/imapx/imaptest"
	"mail-tools/internal/rules"
)

// An open mail says which rule moved it, and which rules for spam match it and do not count: because the owner knows the sender, or because
// their group is switched off.
func TestMailRegeln(t *testing.T) {
	h, data := backupServer(t)
	h.s.Config.Rules = func() rules.Source { return rules.Locate(filepath.Dir(data), mailtools.Rules, mailtools.UI) }
	gruppen(t, h, `{"groups":{"spam":true}}`)
	s := testPostfach(t)
	s.Create(t, "Sent")
	s.Add(t, "Sent", strings.Replace(mailRaw(90, "Ich <"+imaptest.User+">", "Hallo"), "info@toepferei-holt.example", "Lena <lena@friend.example>", 1))
	s.Add(t, "INBOX", geprueft(10, `"Lena Weber (Spotify)" <lena@friend.example>`, "Playlist Lena", "dkim=pass header.d=friend.example"))
	s.Add(t, "INBOX", geprueft(12, "Spotify Fremd <x@fremd.example>", "Playlist Fremd", "dkim=pass header.d=fremd.example"))
	s.Add(t, "INBOX", geprueft(13, "Otto <otto@verein.example>", "Treffen", "dkim=pass header.d=verein.example"))
	name := konto(t, h, s.Port)
	start(t, h, "/api/backup/run", `{}`)
	warteAuf(t, h, "/api/backup/job")
	warteIndex(t, h)

	const brand = "phishing-marke-fremde-domain"
	regeln := func(id int) mailRegeln {
		t.Helper()
		nr, err := h.s.Search.MailID(name, fmt.Sprintf("<m%d@test>", id))
		if err != nil || nr == 0 {
			t.Fatalf("mail %d: %d %v", id, nr, err)
		}
		w := do(h, "GET", fmt.Sprintf("/api/suche/mail/%d/regeln", nr), "", true)
		var r mailRegeln
		if err := json.Unmarshal(w.Body.Bytes(), &r); err != nil || w.Code != 200 {
			t.Fatalf("mail %d: %d %s", id, w.Code, w.Body)
		}
		return r
	}

	if r := regeln(10); r.Fits != nil || len(r.Moves) != 0 || len(r.Passed) != 1 || r.Passed[0].Rule != brand || !r.Passed[0].Known || r.Passed[0].Group != "" || r.Passed[0].Text == "" {
		t.Errorf("known: %+v", r)
	}
	const says = "Im Namen steht eine bekannte Marke, die Adresse gehört aber nicht zu ihr"
	if r := regeln(10); r.Passed[0].Text != says || r.Passed[0].Note != "" {
		t.Errorf("the rule says what stands out: %+v", r)
	}
	if r := regeln(12); r.Fits == nil || r.Fits.Rule != brand || r.Fits.Text != says || len(r.Passed) != 0 {
		t.Errorf("stranger, before the run: %+v", r)
	}
	if r := regeln(13); r.Own || r.Fits != nil || len(r.Moves)+len(r.Passed) != 0 {
		t.Errorf("no rule: %+v", r)
	}
	if r := regeln(90); !r.Own {
		t.Errorf("sent: %+v", r)
	}

	// The log says what a run did
	j := probelauf(t, h)
	start(t, h, "/api/sorter/apply", fmt.Sprintf(`{"dryRunId":%q}`, j["dryRunId"]))
	warteAuf(t, h, "/api/sorter/job")
	warteIndex(t, h) // the backup follows
	if r := regeln(12); r.Fits != nil || len(r.Moves) != 1 || r.Moves[0].Rule != brand || r.Moves[0].Text != says || r.Moves[0].Folder == "" || r.Moves[0].RunID == "" {
		t.Errorf("stranger, after the run: %+v", r)
	}

	// Undone, it counts as not sorted
	start(t, h, "/api/sorter/undo", fmt.Sprintf(`{"account":%q,"runId":%q}`, name, regeln(12).Moves[0].RunID))
	warteAuf(t, h, "/api/sorter/job")
	warteIndex(t, h)
	if r := regeln(12); r.Fits == nil || len(r.Moves) != 0 {
		t.Errorf("stranger, undone: %+v", r)
	}

	// With the group off the reason is the group, but not for somebody the owner knows
	gruppen(t, h, `{"groups":{"spam":false}}`)
	if r := regeln(12); len(r.Passed) != 1 || r.Passed[0].Known || r.Passed[0].Group == "" {
		t.Errorf("stranger, off: %+v", r)
	}
	if r := regeln(10); len(r.Passed) != 1 || !r.Passed[0].Known {
		t.Errorf("known, off: %+v", r)
	}
}
