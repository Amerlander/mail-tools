package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/emersion/go-imap/v2"

	"mail-tools/internal/imapx/imaptest"
	"mail-tools/internal/rules"
	"mail-tools/internal/search"
)

func regelAnlegen(t *testing.T, h http.Handler, body string) rules.RuleView {
	t.Helper()
	w := do(h, "POST", "/api/regeln/eigene", body, true)
	var v rules.RuleView
	if json.Unmarshal(w.Body.Bytes(), &v); w.Code != 200 || v.ID == "" {
		t.Fatalf("save: %d %s", w.Code, w.Body)
	}
	return v
}

func vorschau(t *testing.T, h http.Handler, body string) regelVorschau {
	t.Helper()
	w := do(h, "POST", "/api/regeln/vorschau", body, true)
	var v regelVorschau
	if json.Unmarshal(w.Body.Bytes(), &v); w.Code != 200 {
		t.Fatalf("preview: %d %s", w.Code, w.Body)
	}
	return v
}

// probelauf: rule -> mails of a dry run
func probelauf(t *testing.T, h http.Handler) map[string]any {
	t.Helper()
	if w := do(h, "POST", "/api/sorter/run", `{}`, true); w.Code != 200 {
		t.Fatalf("run: %d %s", w.Code, w.Body)
	}
	return warte(t, h)
}

func ersteAusgabe(j map[string]any) map[string]any {
	l, _ := j["results"].([]any)
	if len(l) == 0 {
		return nil
	}
	return l[0].(map[string]any)
}

// A rule made from a mail that stayed sorts the next one alike in the dry run, when re-sorting the backup and in the
// check, and takes a sender from the rules of the repository. (The same for the command line: cmd/mail-tools.)
func TestEigeneRegelUeberall(t *testing.T) {
	h, _ := backupServer(t)
	s := testPostfach(t)
	name := konto(t, h, s.Port)
	const oma, bon = `{"folder":"konten","conditions":[{"field":"from","value":"oma@example.org"}]}`, `{"folder":"lesen","account":%q,"conditions":[{"field":"from","value":"ebon@rewe.de"},{"field":"subject","value":"eBon"}]}`

	if w := do(h, "POST", "/api/regeln/vorschau", oma, true); w.Code != 409 || !strings.Contains(w.Body.String(), "Suchindex") {
		t.Errorf("preview without an index: %d %s", w.Code, w.Body)
	}
	start(t, h, "/api/backup/run", `{}`)
	warteAuf(t, h, "/api/backup/job")
	warteIndex(t, h)
	if res := ersteAusgabe(probelauf(t, h)); res["moved"] != 3.0 || res["unmatchedCount"] != 1.0 {
		t.Fatalf("before: %v", res)
	}

	// The preview: how many mails, and which rule sorts them now
	if v := vorschau(t, h, oma); v.Total != 1 || v.Checked != 1 || len(v.Other) != 0 || len(v.Examples) != 1 || v.Examples[0].Subject != "Wie geht es dir?" || v.Examples[0].Rule != "" {
		t.Errorf("preview: %+v", v)
	}
	if v := vorschau(t, h, fmt.Sprintf(bon, name)); v.Total != 1 || len(v.Other) != 1 || v.Other[0].Rule != "bestellungen-rewe-kassenzettel" || v.Other[0].N != 1 || v.Other[0].FolderPath != "7 Bestellungen & Belege" {
		t.Errorf("preview of a sender with a rule: %+v", v)
	}
	if v := vorschau(t, h, `{"conditions":[{"field":"from","value":"nobody@"}]}`); v.Total != 0 || v.Other == nil {
		t.Errorf("preview without hits or folder: %+v", v)
	}

	a := regelAnlegen(t, h, oma)
	b := regelAnlegen(t, h, fmt.Sprintf(bon, name))
	if a.ID != "eigene:oma-example-org" || a.FolderPath != "6 Benachrichtigungen / Konten & Dienste" || !a.Own || b.Account != name || len(b.Conditions) != 2 {
		t.Errorf("saved: %+v %+v", a, b)
	}

	res := ersteAusgabe(probelauf(t, h))
	if res["moved"] != 4.0 || res["unmatchedCount"] != 0.0 {
		t.Errorf("dry run: %v", res)
	}
	im := func(res map[string]any) string {
		t.Helper()
		var out []string
		for _, r := range res["rules"].([]any) {
			out = append(out, r.(map[string]any)["id"].(string))
		}
		return strings.Join(out, " ")
	}
	if got := im(res); !strings.Contains(got, a.ID) || !strings.Contains(got, b.ID) || strings.Contains(got, "kassenzettel") {
		t.Errorf("dry run: %s", got)
	}
	res = ersteAusgabe(backupNeu(t, h, name))
	if got := im(res); res["moved"] != 4.0 || !strings.Contains(got, a.ID) || !strings.Contains(got, b.ID) || strings.Contains(got, "kassenzettel") {
		t.Errorf("re-sorting: %v", res)
	}
	check := func(from, subject string) any {
		return jsonOf(t, do(h, "POST", "/api/sorter/check", fmt.Sprintf(`{"account":%q,"from":%q,"subject":%q}`, name, from, subject), true).Body)["id"]
	}
	if got := check("Oma <oma@example.org>", "Noch eine Mail"); got != a.ID {
		t.Errorf("check: %v", got)
	}
	if got := check("REWE eBon <ebon@rewe.de>", "Dein REWE eBon"); got != b.ID {
		t.Errorf("check: %v", got)
	}

	// Changing a rule: it is not compared with itself, and one before it has the say
	aendern := fmt.Sprintf(`{"id":%q,`, a.ID)
	if v := vorschau(t, h, aendern+oma[1:]); v.Total != 1 || len(v.Other) != 0 || v.Earlier != 0 {
		t.Errorf("preview of the saved rule: %+v", v)
	}
	if v := vorschau(t, h, aendern+`"conditions":[{"field":"from","value":"rewe"}]}`); v.Total != 1 || len(v.Other) != 0 || v.Earlier != 1 {
		t.Errorf("preview behind another own rule: %+v", v)
	}
	if v := vorschau(t, h, `{"conditions":[{"field":"from","value":"oma"}]}`); len(v.Other) != 1 || !v.Other[0].Own {
		t.Errorf("preview before an own rule: %+v", v)
	}
	if w := do(h, "PUT", "/api/regeln/eigene/"+a.ID, strings.Replace(oma, "konten", "geld", 1), true); w.Code != 200 {
		t.Errorf("change: %d %s", w.Code, w.Body)
	}
	var list []rules.RuleView
	json.Unmarshal(do(h, "GET", "/api/regeln/eigene", "", true).Body.Bytes(), &list)
	if len(list) != 2 || list[0].ID != b.ID || list[1].ID != a.ID || list[1].Folder != "geld" {
		t.Errorf("list: %+v", list)
	}
	if w := do(h, "DELETE", "/api/regeln/eigene/"+a.ID, "", true); w.Code != 200 {
		t.Errorf("delete: %d %s", w.Code, w.Body)
	}
	if w := do(h, "DELETE", "/api/regeln/eigene/"+a.ID, "", true); w.Code != 404 {
		t.Errorf("delete twice: %d %s", w.Code, w.Body)
	}
	if got := check("Oma <oma@example.org>", "Noch eine Mail"); got != nil {
		t.Errorf("check after deleting: %v", got)
	}

	// What cannot be saved says where
	for body, want := range map[string]string{
		`{"conditions":[{"field":"from","value":"abc"}]}`:                                        `"field":"folder"`,
		`{"folder":"geld","conditions":[]}`:                                                      `"field":"conditions"`,
		`{"folder":"geld","conditions":[{"field":"from","value":" "}]}`:                          `"field":"conditions.0"`,
		`{"folder":"geld","account":"gibtsnicht","conditions":[{"field":"from","value":"abc"}]}`: `"field":"account"`,
		fmt.Sprintf(strings.Replace(bon, "lesen", "geld", 1), name):                              "gibt es schon eine eigene Regel nach „5 Lesen“",
		`{"folder":"geld","conditions":[{"field":"from","value":"abc"}`:                          "Ungültige Anfrage",
	} {
		if w := do(h, "POST", "/api/regeln/eigene", body, true); w.Code != 400 || !strings.Contains(w.Body.String(), want) {
			t.Errorf("%s: %d %s", body, w.Code, w.Body)
		}
	}
}

// An own rule for „Posteingang“, as „Falscher Ordner“ offers it: the next mail stays, in the dry run and in the real run,
// although a rule of the repository matches; it is listed with the rule, and its sender does not need the owner.
func TestEigeneRegelPosteingang(t *testing.T) {
	h := uebersichtServer(t)
	s := testPostfach(t)
	name := konto(t, h, s.Port)
	const bon = "REWE eBon <ebon@rewe.de>"
	if run := sortiere(t, h); s.Count(t, "INBOX") != 1 {
		t.Fatalf("inbox: %d", s.Count(t, "INBOX"))
	} else {
		korrigiere(t, h, name, run, "<m1@test>", rules.InboxKey, 200)
	}
	r := regelAnlegen(t, h, `{"folder":"posteingang","conditions":[{"field":"from","value":"ebon@rewe.de"}]}`)
	if r.FolderPath != "Posteingang" || r.Folder != rules.InboxKey {
		t.Errorf("saved: %+v", r)
	}
	if got := jsonOf(t, do(h, "POST", "/api/sorter/check", fmt.Sprintf(`{"account":%q,"from":%q}`, name, bon), true).Body); got["id"] != r.ID || got["folderPath"] != "Posteingang" {
		t.Errorf("check: %v", got)
	}
	for i := range absenderAb {
		s.Add(t, "INBOX", mailRaw(50+i, bon, fmt.Sprintf("Dein REWE eBon %d", i)))
	}
	s.Add(t, "INBOX", mailRaw(70, "Epic Games <help@epicgames.com>", "Dein Beleg von Epic Games"))

	j := probelauf(t, h)
	if res := ersteAusgabe(j); res["moved"] != 1.0 || res["stayRule"] != float64(absenderAb) || res["byHand"] != 1.0 || res["unmatchedCount"] != 1.0 {
		t.Errorf("dry run: %v", res)
	}
	var konten []vorschauKonto
	json.Unmarshal(do(h, "GET", "/api/sorter/dryrun/"+j["dryRunId"].(string)+"/mails", "", true).Body.Bytes(), &konten)
	n := 0
	for _, m := range konten[0].Stay {
		if m.Rule == r.ID && m.From == bon {
			n++
		}
	}
	if n != absenderAb || len(konten[0].Stay) != absenderAb+2 {
		t.Errorf("stay: %+v", konten[0].Stay)
	}

	im := s.Count(t, "INBOX")
	h.StartKurz(VonTray)
	if j := warteAuf(t, h, "/api/kurz/job"); j["status"] != "done" || s.Count(t, "INBOX") != im-1 {
		t.Errorf("real run: %v, inbox %d of %d", j, s.Count(t, "INBOX"), im)
	}
	if u := holeUebersicht(t, h); len(u.Senders) != 0 {
		t.Errorf("reported: %+v", u.Senders)
	}
}

// A broken eigene-regeln.json stops everything that sorts, with a message, and the overview says it.
func TestEigeneRegelnKaputt(t *testing.T) {
	h := uebersichtServer(t)
	s := testPostfach(t)
	name := konto(t, h, s.Port)
	os.WriteFile(h.s.Rules().Own, []byte(`{ "rules": [`), 0o644)
	const want = "Eigene Regeln fehlerhaft, ohne sie wird nichts sortiert."

	if j := probelauf(t, h); j["status"] != "error" || !strings.Contains(fmt.Sprint(j["error"]), want) || !strings.Contains(fmt.Sprint(j["error"]), rules.OwnFileName) || j["dryRunId"] != nil {
		t.Errorf("dry run: %v", j)
	}
	if j := backupNeu(t, h, name); j["status"] != "error" || !strings.Contains(fmt.Sprint(j["error"]), want) {
		t.Errorf("re-sorting: %v", j)
	}
	for _, r := range [][3]string{{"POST", "/api/sorter/check", `{"from":"oma"}`}, {"GET", "/api/sorter/rules", ""}, {"GET", "/api/regeln/eigene", ""},
		{"POST", "/api/regeln/eigene", `{"folder":"geld","conditions":[{"field":"from","value":"oma"}]}`}} {
		if w := do(h, r[0], r[1], r[2], true); w.Code < 400 || !strings.Contains(w.Body.String(), want) {
			t.Errorf("%s: %d %s", r[1], w.Code, w.Body)
		}
	}
	h.StartKurz(VonTray)
	warteAuf(t, h, "/api/kurz/job")
	if s.Count(t, "INBOX") != 4 {
		t.Error("sorted without the own rules")
	}
	if got := problemTexte(holeUebersicht(t, h)); !strings.Contains(got, "[sortieren/regeln] "+want) {
		t.Errorf("overview: %s", got)
	}
}

// „Als Spam markieren“: the sender leaves „Braucht dich“ at once, the next run moves its mails from the inbox to spam
// (not those with a star, not those of its domain), and deleting the rule ends that.
func TestAbsenderSpam(t *testing.T) {
	h := uebersichtServer(t)
	s := testPostfach(t)
	const turnverein = "Turnverein <post@turnverein.example>"
	for i := range absenderAb {
		s.Add(t, "INBOX", mailRaw(20+i, turnverein, fmt.Sprintf("Termin %d", i)))
	}
	s.Add(t, "INBOX", mailRaw(40, turnverein, "Mit Stern"), "\\Flagged")
	s.Add(t, "INBOX", mailRaw(41, "Vorstand <vorstand@turnverein.example>", "Beitrag"))
	konto(t, h, s.Port)
	lauf := func() {
		t.Helper()
		h.StartKurz(VonTray)
		if j := warteAuf(t, h, "/api/kurz/job"); j["status"] != "done" {
			t.Fatalf("run: %v", j)
		}
	}
	lauf()
	u := holeUebersicht(t, h)
	if len(u.Senders) != 1 {
		t.Fatalf("senders: %+v", u.Senders)
	}
	im := s.Count(t, "INBOX")

	w := do(h, "POST", "/api/absender/spam", fmt.Sprintf(`{"address":%q}`, u.Senders[0].Address), true)
	var r rules.RuleView
	if json.Unmarshal(w.Body.Bytes(), &r); w.Code != 200 || r.Folder != "spamWerbung" || r.Account != "" || !r.Own || len(r.Conditions) != 1 {
		t.Fatalf("mark: %d %s", w.Code, w.Body)
	}
	if own, err := h.s.Rules().AllOwn(); err != nil || len(own) != 1 || own[0].ID != r.ID {
		t.Errorf("own rules: %+v %v", own, err)
	}
	if u = holeUebersicht(t, h); len(u.Senders) != 0 || len(u.Hidden) != 0 {
		t.Errorf("after marking: %+v %+v", u.Senders, u.Hidden)
	}
	if s.Count(t, "INBOX") != im {
		t.Error("marking moved mails")
	}
	lauf()
	if got := s.Count(t, "INBOX"); got != im-absenderAb {
		t.Errorf("inbox after the run: %d, before %d", got, im)
	}
	l := holeUebersicht(t, h).Runs[0].Sort[0]
	for id, x := range laufMailsVon(t, h, l.Account, l.RunID) {
		if x.Folder != "Spam / Werbung & Gewinnspiele" {
			t.Errorf("%s moved to: %+v", id, x)
		}
	}

	if w := do(h, "DELETE", "/api/regeln/eigene/"+r.ID, "", true); w.Code != 200 {
		t.Fatalf("delete: %d %s", w.Code, w.Body)
	}
	im = s.Count(t, "INBOX")
	s.Add(t, "INBOX", mailRaw(60, turnverein, "Nach dem Löschen"))
	lauf()
	if got := s.Count(t, "INBOX"); got != im+1 {
		t.Errorf("after deleting the rule: %d, want %d", got, im+1)
	}
	if w := do(h, "POST", "/api/absender/spam", `{"address":" "}`, true); w.Code != 400 {
		t.Errorf("without an address: %d %s", w.Code, w.Body)
	}
}

// A rule by kind of mail and origin: the preview reads what the index does not know, and the run sorts the genuine invoice only.
func TestEigeneRegelMerkmale(t *testing.T) {
	h, _ := backupServer(t)
	s := testPostfach(t)
	s.Create(t, "Sent")
	s.Add(t, "Sent", strings.Replace(mailRaw(90, "Ich <"+imaptest.User+">", "Hallo"), "info@toepferei-holt.example", "Falk <post@falk.example>", 1))
	const echt = "dkim=pass header.d=%s"
	s.Add(t, "INBOX", geprueft(10, "Falk <post@falk.example>", "Rechnung 1", fmt.Sprintf(echt, "falk.example")))
	s.Add(t, "INBOX", geprueft(11, "Laden <a@laden.example>", "Rechnung 2", fmt.Sprintf(echt, "laden.example")))
	s.Add(t, "INBOX", geprueft(12, "Falsch <a@falsch.example>", "Rechnung 3", unsigniert))
	s.Add(t, "INBOX", geprueft(13, "Falsch <a@falsch.example>", "Rechnung 4", durchgefallen))
	s.Add(t, "INBOX", mailRaw(14, "Ungeprueft <a@ungeprueft.example>", "Rechnung 5"))
	s.Add(t, "INBOX", "List-Unsubscribe: <https://laden.example/weg>\r\n"+mailRaw(15, "Laden <a@laden.example>", "Neues aus dem Laden"))
	name := konto(t, h, s.Port)
	start(t, h, "/api/backup/run", `{}`)
	warteAuf(t, h, "/api/backup/job")
	warteIndex(t, h)

	sieh := func(conditions string) string {
		t.Helper()
		v := vorschau(t, h, `{"conditions":[`+conditions+`]}`)
		known := "-"
		if v.Known != nil {
			known = fmt.Sprint(*v.Known)
		}
		return fmt.Sprintf("%d known %s newest %d", v.Total, known, v.Newest)
	}
	const art, bestaetigt, nicht = `{"field":"kind","value":"invoice"}`, `{"field":"origin","value":"confirmed"}`, `{"field":"origin","value":"unconfirmed"}`
	for conditions, want := range map[string]string{
		art:                                     "5 known 1 newest 0",
		art + "," + bestaetigt:                  "2 known 1 newest 0",
		art + "," + nicht:                       "2 known 0 newest 0", // „not checked“ is none of them
		`{"field":"kind","value":"newsletter"}`: "1 known 0 newest 0",
		`{"field":"kind","value":"newsletter","not":true},{"field":"from","value":"laden"}`: "1 known 0 newest 0",
		`{"field":"subject","value":"Rechnung"}`:                                            "5 known - newest 0",
	} {
		if got := sieh(conditions); got != want {
			t.Errorf("%s: %s, want %s", conditions, got, want)
		}
	}

	regelAnlegen(t, h, `{"folder":"rechnungen","conditions":[`+bestaetigt+`,`+art+`]}`)
	m := laufMailsVon(t, h, name, sortiere(t, h))
	for id, want := range map[string]bool{"<m10@test>": true, "<m11@test>": true, "<m12@test>": false, "<m13@test>": false, "<m14@test>": false} {
		if got := m[id].Folder == "7 Bestellungen & Belege / Rechnungen" && strings.HasPrefix(m[id].Rule, "eigene:"); got != want {
			t.Errorf("%s: %+v", id, m[id])
		}
	}
}

// A rule for mails that were read: the preview counts those of the backup as the rule wants them. In the dry run the unread ones wait, also
// where another rule would sort them at once, and the comparison says so. That changes and ends with the rule.
func TestEigeneRegelGelesen(t *testing.T) {
	h, _ := backupServer(t)
	s := testPostfach(t)
	const verein, bon = "Verein <post@verein.example>", "REWE eBon <ebon@rewe.de>"
	s.Add(t, "INBOX", mailRaw(10, verein, "Einladung"), imap.FlagSeen)
	s.Add(t, "INBOX", mailRaw(11, verein, "Protokoll"))
	name := konto(t, h, s.Port)
	start(t, h, "/api/backup/run", `{}`)
	warteAuf(t, h, "/api/backup/job")
	warteIndex(t, h)

	von := func(from, state string) string {
		return fmt.Sprintf(`"conditions":[{"field":"from","value":%q},{"field":"read","value":%q}]`, from, state)
	}
	for _, c := range []struct {
		from, state        string
		total, other, held int
	}{
		{"verein.example", "read", 2, 0, 2}, {"verein.example", "unread", 2, 0, 0},
		{"ebon@rewe.de", "read", 1, 1, 1}, {"ebon@rewe.de", "unread", 1, 1, 0},
	} {
		if v := vorschau(t, h, `{`+von(c.from, c.state)+`}`); v.Total != c.total || len(v.Other) != c.other || v.Held != c.held {
			t.Errorf("%s %s: %+v", c.from, c.state, v)
		}
	}

	r := regelAnlegen(t, h, `{"folder":"lesen",`+von("verein.example", "unread")+`}`)
	w := do(h, "PUT", "/api/regeln/eigene/"+r.ID, `{"folder":"lesen",`+von("verein.example", "read")+`}`, true)
	if got := fmt.Sprint(jsonOf(t, w.Body)["conditions"]); got != "[map[field:from value:verein.example] map[field:read value:read]]" {
		t.Errorf("changed: %s", got)
	}
	quittung := regelAnlegen(t, h, `{"folder":"lesen",`+von("ebon@rewe.de", "read")+`}`)
	wege := func() string {
		k := vorschauVon(t, h, probelauf(t, h))
		var out []string
		for _, m := range k.Mails {
			if m.From == verein || m.From == bon {
				out = append(out, m.Subject+" → "+m.Folder)
			}
		}
		for _, m := range k.Stay {
			if m.From == verein || m.From == bon {
				out = append(out, fmt.Sprintf("%s waits %v → %s", m.Subject, m.Read, m.Then))
			}
		}
		slices.Sort(out)
		return strings.Join(out, ", ")
	}
	if got := wege(); got != "Dein REWE eBon vom 12.10. waits true → 5 Lesen, Einladung → 5 Lesen, Protokoll waits true → 5 Lesen" {
		t.Errorf("dry run: %s", got)
	}
	if rs, _ := jsonOf(t, do(h, "GET", "/api/regeln/alle", "", true).Body)["rules"].([]any); len(rs) == 0 || strings.Count(fmt.Sprint(rs), "id:eigene:") != 2 {
		t.Errorf("more rules than were made: %v", rs)
	}

	// In the backup they are sorted, so the comparison names them as waiting
	backupAnwenden(t, h, backupNeu(t, h, name))
	if v := hol[vergleich](t, h, "GET", fmt.Sprintf("/api/sorter/dryrun/%v/vergleich", probelauf(t, h)["dryRunId"]), "", 200); v.Differs != (bleibtAnders{Waiting: 2}) {
		t.Errorf("comparison: %+v", v.Differs)
	}

	do(h, "PUT", "/api/regeln/eigene/"+quittung.ID, `{"folder":"rechnungen",`+von("ebon@rewe.de", "read")+`}`, true)
	if got := wege(); !strings.HasPrefix(got, "Dein REWE eBon vom 12.10. waits true → 7 Bestellungen & Belege / Rechnungen, ") {
		t.Errorf("changed: %s", got)
	}
	do(h, "DELETE", "/api/regeln/eigene/"+quittung.ID, "", true)
	if got := wege(); !strings.HasPrefix(got, "Dein REWE eBon vom 12.10. → 7 Bestellungen & Belege, ") {
		t.Errorf("deleted: %s", got)
	}

	// An own rule in front that calls the sender spam goes before; one behind has no say, read or not
	quittung = regelAnlegen(t, h, `{"folder":"lesen",`+von("ebon@rewe.de", "read")+`}`)
	regelAnlegen(t, h, `{"folder":"spamWerbung","conditions":[{"field":"from","value":"<ebon@rewe.de>"}]}`)
	if v := vorschau(t, h, `{"id":"`+quittung.ID+`",`+von("ebon@rewe.de", "read")+`}`); v.Held != 0 || v.Earlier != 1 {
		t.Errorf("behind the spam: %+v", v)
	}
	if got := wege(); !strings.HasPrefix(got, "Dein REWE eBon vom 12.10. → Spam") {
		t.Errorf("behind the spam: %s", got)
	}
}

// A rule by the date finds mails in the whole backup, not only among the newest, and the run on the server decides the same.
func TestEigeneRegelDatum(t *testing.T) {
	alt := regelKoepfe
	regelKoepfe = 2
	defer func() { regelKoepfe = alt }()
	h, _ := backupServer(t)
	s := testPostfach(t)
	add := func(id int, date string, received ...string) {
		raw := strings.Replace(mailRaw(id, "Laden <a@laden.example>", "Angebot"), "Mon, 01 Jun 2026 10:00:00 +0200", date, 1)
		for i := len(received) - 1; i >= 0; i-- {
			raw = "Received: from a.example by b.example; " + received[i] + "\r\n" + raw
		}
		s.Add(t, "INBOX", raw)
	}
	const heute = "Mon, 01 Jun 2026 10:00:05 +0200"
	add(20, "Sat, 25 Jan 2003 10:00:00 +0200", heute)
	add(21, "Tue, 05 Jan 2027 10:00:00 +0200", heute)
	add(22, "Mon, 01 Jun 2026 10:00:00 +0200", heute)
	add(23, "Fri, 01 May 2026 10:00:00 +0200", heute, "Fri, 01 May 2026 10:00:03 +0200") // held up on its way
	add(24, "Fri, 01 May 2026 10:00:00 +0200")                                           // nobody knows
	name := konto(t, h, s.Port)
	start(t, h, "/api/backup/run", `{}`)
	warteAuf(t, h, "/api/backup/job")
	warteIndex(t, h)
	for _, value := range []string{"ahead", "back"} {
		if v := vorschau(t, h, `{"conditions":[{"field":"dated","value":"`+value+`"}]}`); v.Total != 1 || v.Newest != 0 {
			t.Errorf("%s: %+v", value, v)
		}
		regelAnlegen(t, h, `{"folder":"lesen","conditions":[{"field":"dated","value":"`+value+`"}]}`)
	}
	m := laufMailsVon(t, h, name, sortiere(t, h))
	for id, want := range map[string]string{"<m20@test>": "eigene:back", "<m21@test>": "eigene:ahead", "<m22@test>": "", "<m23@test>": "", "<m24@test>": ""} {
		if m[id].Rule != want {
			t.Errorf("%s: %+v", id, m[id])
		}
	}
}

// More mails than are looked at: the newest decide, and the answer says so.
func TestVorschauGrenzen(t *testing.T) {
	alt := regelKoepfe
	regelKoepfe = 2
	defer func() { regelKoepfe = alt }()
	h, data := backupServer(t)
	s := testPostfach(t)
	for i := range 4 {
		s.Add(t, "INBOX", geprueft(20+i, "Laden <a@laden.example>", fmt.Sprintf("Rechnung %d", i), "dkim=pass header.d=laden.example"))
	}
	name := konto(t, h, s.Port)
	start(t, h, "/api/backup/run", `{}`)
	warteAuf(t, h, "/api/backup/job")
	warteIndex(t, h)
	const beide = `{"conditions":[{"field":"kind","value":"invoice"},{"field":"origin","value":"confirmed"}]}`
	if v := vorschau(t, h, beide); v.Total != 2 || v.Newest != 2 {
		t.Errorf("the newest two: %+v", v)
	}
	if v := vorschau(t, h, `{"conditions":[{"field":"kind","value":"invoice"}]}`); v.Total != 4 || v.Newest != 0 {
		t.Errorf("the index alone can tell: %+v", v)
	}

	h.s.Search = search.New(search.Options{DataDir: func() (string, error) { return data, nil }, Hosts: func() (map[string]string, error) { return map[string]string{name: "imap.example"}, nil }})
	defer h.s.Search.Close()
	if v := vorschau(t, h, beide); v.Total != 0 {
		t.Errorf("a provider whose notes nobody can read, nothing checked: %+v", v)
	}
}

// A frequent sender leaves „Braucht dich“ as soon as there is an own rule for it, before the next run.
func TestUebersichtEigeneRegel(t *testing.T) {
	h := uebersichtServer(t)
	s := testPostfach(t)
	for i := 0; i < absenderAb; i++ {
		s.Add(t, "INBOX", mailRaw(20+i, "Turnverein <post@turnverein.example>", fmt.Sprintf("Termin %d", i)))
	}
	name := konto(t, h, s.Port)
	h.StartKurz(VonTray)
	warteAuf(t, h, "/api/kurz/job")
	if u := holeUebersicht(t, h); len(u.Senders) != 1 {
		t.Fatalf("senders: %+v", u.Senders)
	}
	// Only some of the mails: the sender still has no rule
	r := regelAnlegen(t, h, `{"folder":"konten","conditions":[{"field":"from","value":"turnverein"},{"field":"subject","value":"Termin 1"}]}`)
	if u := holeUebersicht(t, h); len(u.Senders) != 1 {
		t.Errorf("a rule for some mails: %+v", u.Senders)
	}
	// Its newsletters would still come
	do(h, "PUT", "/api/regeln/eigene/"+r.ID, `{"folder":"konten","conditions":[{"field":"from","value":"turnverein"},{"field":"kind","value":"newsletter","not":true}]}`, true)
	if u := holeUebersicht(t, h); len(u.Senders) != 1 {
		t.Errorf("a rule for all but one kind: %+v", u.Senders)
	}
	do(h, "PUT", "/api/regeln/eigene/"+r.ID, fmt.Sprintf(`{"folder":"konten","account":%q,"conditions":[{"field":"from","value":"turnverein"}]}`, name), true)
	if u := holeUebersicht(t, h); len(u.Senders) != 0 {
		t.Errorf("with a rule: %+v", u.Senders)
	}
}
