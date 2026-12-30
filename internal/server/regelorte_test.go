package server

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"

	"mail-tools/internal/imapx/imaptest"
	"mail-tools/internal/rules"
)

type ortZahl struct {
	Mails int
	Open  []string
}

func (o regelOrte) ort(name string) *regelOrt {
	if i := slices.IndexFunc(o.Folders, func(f regelOrt) bool { return f.Name == name }); i >= 0 {
		return &o.Folders[i]
	}
	return nil
}

// wege: a dry run of all accounts and its mails, each as „subject: way > folder“.
func wege(t *testing.T, h *Server) (id string, mails []string, stay int) {
	t.Helper()
	j := probelauf(t, h)
	if j["status"] != "done" {
		t.Fatalf("dry run: %v", j)
	}
	id = j["dryRunId"].(string)
	for _, k := range hol[[]vorschauKonto](t, h, "GET", "/api/sorter/dryrun/"+id+"/mails", "", 200) {
		for _, m := range k.Mails {
			mails = append(mails, m.Subject+": "+strings.Join(append(m.Way, m.Folder), " > "))
		}
		stay += len(k.Stay)
	}
	slices.Sort(mails)
	return id, mails, stay
}

func gleich(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s:\n%s\nwant:\n%s", what, strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func wendeAn(t *testing.T, h *Server, id string) map[string]any {
	t.Helper()
	start(t, h, "/api/sorter/apply", fmt.Sprintf(`{"dryRunId":%q}`, id))
	j := warte(t, h)
	if j["status"] != "done" {
		t.Fatalf("apply: %v", j)
	}
	return ersteAusgabe(j)
}

// A rule for a folder is meant for what comes in after it was saved, and with the tick for the mails there as well; the dry run shows the way of a chain.
func TestRegelFuerOrdner(t *testing.T) {
	h, _ := backupServer(t)
	s := imaptest.Start(t, imaptest.Options{})
	s.Create(t, "Zur Buchhaltung")
	s.CreateMarked(t, "Müll", imap.MailboxAttrTrash)
	s.Add(t, "Zur Buchhaltung", mailRaw(1, "Druckerei <post@druckerei.example>", "Alte Rechnung"))
	s.Add(t, "INBOX", mailRaw(2, "Muster GmbH <buero@muster.example>", "Angebot"))
	name := konto(t, h, s.Port)
	orte := func() regelOrte { t.Helper(); return hol[regelOrte](t, h, "GET", "/api/regeln/orte", "", 200) }
	if o := orte(); len(o.Accounts) != 1 || o.Accounts[0].Known || !o.Accounts[0].Inbox || len(o.Folders) == 0 {
		t.Errorf("before any look: %+v", o)
	}
	hol[kontoOrdner](t, h, "GET", "/api/konten/"+name+"/ordner", "", 200)
	if o := orte(); !o.Accounts[0].Known || o.ort("Zur Buchhaltung") == nil || o.ort("INBOX") != nil || o.ort("Müll") != nil {
		t.Errorf("after it: %+v", o)
	}
	if z := hol[ortZahl](t, h, "GET", "/api/regeln/ort?in=Zur+Buchhaltung&account="+name, "", 200); z.Mails != 1 || len(z.Open) != 0 {
		t.Errorf("mails there: %+v", z)
	}

	all := regelAnlegen(t, h, `{"folder":"lesen","in":"Zur Buchhaltung","conditions":[]}`)
	if all.In != "Zur Buchhaltung" {
		t.Errorf("%+v", all)
	}
	s.Add(t, "Zur Buchhaltung", mailRaw(3, "Druckerei <post@druckerei.example>", "Neue Rechnung"))
	lesen := rulesName(t, h, "lesen")
	_, mails, _ := wege(t, h)
	gleich(t, "only the new one", mails, "Neue Rechnung: Zur Buchhaltung > "+lesen)

	// changed with the tick: also the one that was there
	if w := do(h, "PUT", "/api/regeln/eigene/"+all.ID, `{"folder":"lesen","in":"Zur Buchhaltung","conditions":[],"all":true}`, true); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	_, mails, _ = wege(t, h)
	gleich(t, "with those there", mails, "Alte Rechnung: Zur Buchhaltung > "+lesen, "Neue Rechnung: Zur Buchhaltung > "+lesen)

	// a chain: from the inbox through the folder to its end, in one go, and back again
	regelAnlegen(t, h, `{"folder":"konten","conditions":[{"field":"from","value":"muster.example"}]}`)
	konten := rulesName(t, h, "konten")
	regelAnlegen(t, h, fmt.Sprintf(`{"folder":"lesen","in":%q,"conditions":[{"field":"subject","value":"Angebot"}]}`, strings.ReplaceAll(konten, " / ", "/")))
	id, mails, _ := wege(t, h)
	gleich(t, "the chain", mails, "Alte Rechnung: Zur Buchhaltung > "+lesen, "Angebot: INBOX > "+konten+" > "+lesen, "Neue Rechnung: Zur Buchhaltung > "+lesen)
	res := wendeAn(t, h, id)
	if res["moved"] != 3.0 || s.Count(t, "INBOX") != 0 || s.Count(t, "Zur Buchhaltung") != 0 {
		t.Errorf("moved: %v", res)
	}
	run := hol[[]laufMails](t, h, "GET", fmt.Sprintf("/api/sorter/runs/mails?run=%s|%s", name, res["runId"]), "", 200)
	if i := slices.IndexFunc(run[0].Mails, func(m laufMail) bool { return m.Subject == "Angebot" }); i < 0 || !slices.Equal(run[0].Mails[i].Via, []string{konten}) {
		t.Errorf("the run: %+v", run)
	}
	start(t, h, "/api/sorter/undo", fmt.Sprintf(`{"account":%q,"runId":%q}`, name, res["runId"]))
	if warte(t, h); s.Count(t, "INBOX") != 1 || s.Count(t, "Zur Buchhaltung") != 2 {
		t.Errorf("undone: %d and %d", s.Count(t, "INBOX"), s.Count(t, "Zur Buchhaltung"))
	}
}

// „älter als 30 Tage“ for a folder: the preview counts by the date, the dry run says what waits there and how long, and the run moves the old one.
func TestRegelNachAlter(t *testing.T) {
	h, _ := backupServer(t)
	s := imaptest.Start(t, imaptest.Options{})
	s.Create(t, "Kunde")
	const from = "Muster GmbH <buero@muster.example>"
	add := func(folder string, id, days int, subject string) {
		at := time.Now().AddDate(0, 0, -days)
		s.AddAt(t, folder, strings.Replace(mailRaw(id, from, subject), "Mon, 01 Jun 2026 10:00:00 +0200", at.Format(time.RFC1123Z), 1), at)
	}
	add("Kunde", 1, 45, "Alt")
	add("Kunde", 2, 12, "Jung")
	add("INBOX", 3, 45, "Rechnung")
	add("INBOX", 4, 45, "Brief")
	add("INBOX", 5, 3, "Neuer Brief")
	konto(t, h, s.Port)
	start(t, h, "/api/backup/run", `{}`)
	warteAuf(t, h, "/api/backup/job")
	warteIndex(t, h)

	bill := regelAnlegen(t, h, `{"folder":"rechnungen","conditions":[{"field":"from","value":"muster.example"},{"field":"subject","value":"Rechnung"}]}`)
	v := vorschau(t, h, `{"conditions":[{"field":"from","value":"muster.example"},{"field":"older","value":"30"}]}`)
	if v.Total != 3 || v.Young != 2 || len(v.Other) != 0 || len(v.Sooner) != 1 || v.Sooner[0].Rule != bill.ID || v.Sooner[0].N != 1 {
		t.Errorf("preview: %+v", v)
	}
	if v := vorschau(t, h, `{"in":"Kunde","conditions":[{"field":"older","value":"30"}]}`); v.Total != 1 || v.Young != 1 || len(v.Sooner) != 0 {
		t.Errorf("preview for the folder: %+v", v)
	}
	if w := do(h, "POST", "/api/regeln/eigene", `{"folder":"lesen","conditions":[{"field":"older","value":"viel"}]}`, true); w.Code != 400 || !strings.Contains(w.Body.String(), "conditions.0") {
		t.Errorf("no number: %d %s", w.Code, w.Body)
	}

	regelAnlegen(t, h, `{"folder":"lesen","in":"Kunde","conditions":[{"field":"older","value":"30"}],"all":true}`)
	regelAnlegen(t, h, `{"folder":"lesen","conditions":[{"field":"from","value":"muster.example"},{"field":"older","value":"30"}]}`)
	lesen := rulesName(t, h, "lesen")
	id, mails, _ := wege(t, h)
	gleich(t, "the old ones", mails, "Alt: Kunde > "+lesen, "Brief: "+lesen, "Rechnung: "+lesen) // the newer own rule goes first: that invoice is old already
	var stay []string
	for _, k := range hol[[]vorschauKonto](t, h, "GET", "/api/sorter/dryrun/"+id+"/mails", "", 200) {
		for _, m := range k.Stay {
			until, _ := time.Parse(time.RFC3339, m.Until)
			stay = append(stay, fmt.Sprintf("%s in %q for %.0f days, then %s", m.Subject, m.In, time.Until(until).Hours()/24, m.Then))
		}
	}
	slices.Sort(stay)
	gleich(t, "what waits", stay, `Jung in "Kunde" for 18 days, then `+lesen, `Neuer Brief in "" for 27 days, then `+lesen)
	if res := wendeAn(t, h, id); res["moved"] != 3.0 || s.Count(t, "Kunde") != 1 || s.Count(t, "INBOX") != 1 {
		t.Errorf("moved: %v", res)
	}
}

func rulesName(t *testing.T, h *Server, key string) string {
	t.Helper()
	f, err := h.s.Rules().Folders()
	if err != nil {
		t.Fatal(err)
	}
	x, _ := f.Get(key)
	return x.Name()
}

// What the dialog cannot save, and what it says about it.
func TestRegelFuerOrdnerAbgelehnt(t *testing.T) {
	h, _ := backupServer(t)
	s := imaptest.Start(t, imaptest.Options{})
	s.Create(t, "Eingang")
	s.CreateMarked(t, "Müll", imap.MailboxAttrTrash)
	name := konto(t, h, s.Port)
	hol[kontoOrdner](t, h, "GET", "/api/konten/"+name+"/ordner", "", 200)
	hol[map[string]string](t, h, "PUT", "/api/konten/"+name+"/standardordner", `{"path":"Eingang"}`, 200)
	for body, want := range map[string]string{
		`{"folder":"lesen","in":"Müll","conditions":[]}`:                                        `"field":"in"`,
		`{"folder":"lesen","in":"Eingang","conditions":[]}`:                                     `Standardordner von`,
		`{"folder":"lesen","in":"","conditions":[]}`:                                            `mindestens eine Bedingung`,
		`{"folder":"posteingang","in":"Eingang","conditions":[{"field":"from","value":"oma"}]}`: `"field":"folder"`,
	} {
		if w := do(h, "POST", "/api/regeln/eigene", body, true); w.Code != 400 || !strings.Contains(w.Body.String(), want) {
			t.Errorf("%s: %d %s", body, w.Code, w.Body)
		}
	}
	// the inbox is a folder like any other now: a rule may name it, for all mails, too
	if o := hol[regelOrte](t, h, "GET", "/api/regeln/orte", "", 200); o.ort("INBOX") == nil || o.ort("Eingang") != nil || o.Accounts[0].Label != "Eingang" {
		t.Errorf("%+v", o)
	}
	s.Create(t, "Ablage")
	regelAnlegen(t, h, `{"folder":"lesen","in":"Ablage","conditions":[]}`)
	if w := do(h, "PUT", "/api/konten/"+name+"/standardordner", `{"path":"Ablage"}`, true); w.Code != 400 || !strings.Contains(w.Body.String(), "Regel für alle Mails") {
		t.Errorf("a folder that a rule empties: %d %s", w.Code, w.Body)
	}
	if w := do(h, "PUT", "/api/konten/"+name+"/standardordner", `{"path":"Müll"}`, true); w.Code != 400 {
		t.Errorf("the trash: %d %s", w.Code, w.Body)
	}
}

// Another default folder takes the place of the inbox. The mails that lie there already stay, unless the owner wants them sorted.
func TestStandardordner(t *testing.T) {
	h, _ := backupServer(t)
	s := testPostfach(t)
	s.Create(t, "Bitte einsortieren")
	s.Add(t, "Bitte einsortieren", mailRaw(11, "REWE eBon <ebon@rewe.de>", "Liegt schon da"))
	name := konto(t, h, s.Port)
	id, mails, _ := wege(t, h)
	if len(mails) != 3 {
		t.Fatalf("the inbox: %q", mails)
	}
	weg := "/api/konten/" + name + "/standardordner"
	w := hol[standardWahl](t, h, "GET", weg, "", 200)
	i := slices.IndexFunc(w.Folders, func(f standardPlan) bool { return f.Path == "Bitte einsortieren" })
	if w.Now != "INBOX" || w.Gone || i < 0 || w.Folders[i].Mails != 1 || w.Folders[0].Path != "INBOX" || w.Folders[0].Mails != 4 {
		t.Fatalf("%+v", w)
	}
	hol[map[string]string](t, h, "PUT", weg, `{"path":"Bitte einsortieren"}`, 200)
	if w := do(h, "GET", "/api/sorter/dryrun/"+id+"/mails", "", true); w.Code != 404 {
		t.Errorf("the dry run of before: %d", w.Code)
	}
	if _, mails, stay := wege(t, h); len(mails) != 0 || stay != 0 {
		t.Errorf("nothing new there: %q, %d stay", mails, stay)
	}
	s.Add(t, "Bitte einsortieren", mailRaw(12, "REWE eBon <ebon@rewe.de>", "Hineingezogen"))
	if _, mails, _ := wege(t, h); len(mails) != 1 || !strings.HasPrefix(mails[0], "Hineingezogen: ") {
		t.Errorf("dragged: %q", mails)
	}
	hol[map[string]string](t, h, "PUT", weg, `{"path":"INBOX","all":true}`, 200)
	if _, mails, _ := wege(t, h); len(mails) != 3 {
		t.Errorf("the inbox again: %q", mails)
	}
	hol[map[string]string](t, h, "PUT", weg, `{"path":"Bitte einsortieren","all":true}`, 200)
	if _, mails, _ := wege(t, h); len(mails) != 2 {
		t.Errorf("with those that lie there: %q", mails)
	}
}

// Without a server that answers, the rule is saved all the same, and the next run says from which mail on it applies.
func TestRegelFuerOrdnerOhneServer(t *testing.T) {
	h, _ := backupServer(t)
	s := imaptest.Start(t, imaptest.Options{})
	s.Create(t, "Ablage")
	s.Add(t, "Ablage", mailRaw(1, "Oma <oma@example.org>", "Alt"))
	name := konto(t, h, s.Port)
	do(h, "PATCH", "/api/konten/"+name, `{"imap":{"host":"127.0.0.1","port":1}}`, true)
	regelAnlegen(t, h, `{"folder":"lesen","in":"Ablage","conditions":[]}`)
	if z := hol[ortZahl](t, h, "GET", "/api/regeln/ort?in=Ablage", "", 200); !slices.Equal(z.Open, []string{name}) {
		t.Errorf("%+v", z)
	}
	do(h, "PATCH", "/api/konten/"+name, fmt.Sprintf(`{"imap":{"host":"127.0.0.1","port":%d}}`, s.Port), true)
	if _, mails, _ := wege(t, h); len(mails) != 0 {
		t.Errorf("first run: %q", mails)
	}
	s.Add(t, "Ablage", mailRaw(2, "Oma <oma@example.org>", "Neu"))
	_, mails, _ := wege(t, h)
	gleich(t, "second run", mails, "Neu: Ablage > "+rulesName(t, h, "lesen"))
}

// The preview of a rule for a folder looks only at the mails in it, and compares it with the rules there.
func TestVorschauFuerOrdner(t *testing.T) {
	h, _ := backupServer(t)
	s := testPostfach(t)
	s.Create(t, "Ablage")
	s.Add(t, "Ablage", mailRaw(21, "Oma <oma@example.org>", "In der Ablage"))
	s.Add(t, "Ablage", mailRaw(22, "REWE eBon <ebon@rewe.de>", "Bon in der Ablage"))
	name := konto(t, h, s.Port)
	start(t, h, "/api/backup/run", `{}`)
	warteAuf(t, h, "/api/backup/job")
	warteIndex(t, h)
	if v := vorschau(t, h, `{"in":"Ablage","conditions":[]}`); v.Total != 2 || len(v.Other) != 0 {
		t.Errorf("all mails there: %+v", v)
	}
	oma := regelAnlegen(t, h, `{"folder":"lesen","in":"Ablage","conditions":[{"field":"from","value":"oma@"}]}`)
	if v := vorschau(t, h, `{"in":"ablage","conditions":[]}`); v.Total != 2 || len(v.Other) != 1 || v.Other[0].Rule != oma.ID {
		t.Errorf("beside another rule: %+v", v)
	}
	if v := vorschau(t, h, `{"conditions":[{"field":"from","value":"oma@"}]}`); v.Total != 2 || len(v.Other) != 0 {
		t.Errorf("for the default folder: %+v", v)
	}
	// An open mail there names the rule of the folder, and none of the default folder
	bon := regelAnlegen(t, h, `{"folder":"geld","conditions":[{"field":"from","value":"rewe"}]}`)
	for id, want := range map[int]string{21: oma.ID, 22: ""} {
		nr, err := h.s.Search.MailID(name, fmt.Sprintf("<m%d@test>", id))
		if err != nil {
			t.Fatal(err)
		}
		r := hol[mailRegeln](t, h, "GET", fmt.Sprintf("/api/suche/mail/%d/regeln", nr), "", 200)
		if got := r.Fits; want == "" && got != nil || want != "" && (got == nil || got.Rule != want || !strings.Contains(got.Text, "Ablage")) {
			t.Errorf("open mail %d: %+v, beside %s", id, got, bon.ID)
		}
	}
	if v := hol[struct{ NoEffect string }](t, h, "POST", "/api/regeln/aenderung/vorschau", fmt.Sprintf(`{"at":%q,"id":%q,"do":"off"}`, rules.OwnFileName, oma.ID), 200); !strings.Contains(v.NoEffect, "Ablage") {
		t.Errorf("switched off: %+v", v)
	}
}
