package server

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"mail-tools/internal/assistant"
	"mail-tools/internal/assistant/standin"
	"mail-tools/internal/rules"
	"mail-tools/internal/sorter"
)

func (e entwurfTest) aendere(body string) entwurfAus {
	e.Helper()
	return hol[entwurfAus](e.T, e.h, "POST", "/api/entwurf/aendern", body, 200)
}

func zeileVon(p *entwurfPlanAus, name string) *entwurfZeile {
	i := slices.IndexFunc(p.Targets, func(z *entwurfZeile) bool { return z.Name == name })
	if i < 0 {
		return nil
	}
	return p.Targets[i]
}

// The overview: every folder with its numbers and rules, a question about a folder with nearly the same name, and changes by hand, which the numbers and
// what is shown as different follow.
func TestEntwurfUebersicht(t *testing.T) {
	e := mitEntwurf(t)
	e.info.Create(t, "Kurse 2025")
	hol[entwurfAus](t, e.h, "POST", "/api/entwurf", "", 200)
	e.kurse()
	e.schreibe("common/05-kurse.json", `"kurse@hof.example" }`, `"kurse@hof.example" }, "note": "Kurse und Termine"`)

	p := e.probelauf()
	z := zeileVon(p, "Kurse")
	if z == nil || !z.New || z.Key != "kurse" || z.Keep || len(z.Rules) != 1 || z.Rules[0].What != "neu" || z.Rules[0].N != 2 || z.Rules[0].Note != "Kurse und Termine" ||
		fmt.Sprint(z.Accounts) != "[{info Kurse new 1 0 0} {privat Kurse new 1 0 0}]" {
		t.Fatalf("folder: %+v", z)
	}
	if z := zeileVon(p, "Bestellungen und Belege"); z == nil || z.New || len(z.Rules) != 0 || z.More == 0 || z.Accounts[0].Same != 1 {
		t.Errorf("as today: %+v", z)
	}
	if p.Since != nil || len(p.Groups) != 1 || p.Groups[0].Key != "spam" || p.Groups[0].On || p.Groups[0].N != 0 {
		t.Errorf("since %+v, groups %+v", p.Since, p.Groups[0])
	}
	mails := hol[[]entwurfKontoMails](t, e.h, "GET", "/api/entwurf/mails?dryRunId="+p.DryRunID, "", 200)
	if mails[0].Mails[0].Key != "kurse" {
		t.Errorf("mail: %+v", mails[0].Mails[0])
	}

	// Only „Info“ has a folder like that
	x := e.stand()
	if len(x.Questions) != 1 || !strings.Contains(x.Questions[0].Title, "„Kurse 2025“ und „Kurse“") || len(x.Questions[0].Options) != 3 {
		t.Fatalf("questions: %+v", x.Questions)
	}
	if w := do(e.h, "POST", "/api/entwurf/frage", fmt.Sprintf(`{"id":%q,"take":"nix"}`, x.Questions[0].ID), true); w.Code != 400 {
		t.Errorf("no such answer: %d", w.Code)
	}
	x = hol[entwurfAus](t, e.h, "POST", "/api/entwurf/frage", fmt.Sprintf(`{"id":%q,"take":"own"}`, x.Questions[0].ID), 200)
	if len(x.Questions) != 0 || !x.Plan.Stale || len(x.Folders) != 1 {
		t.Fatalf("answered: %+v", x)
	}
	p = e.probelauf()
	if z := zeileVon(p, "Kurse"); fmt.Sprint(z.Accounts) != "[{info Kurse 2025 there 1 0 0} {privat Kurse new 1 0 0}]" {
		t.Errorf("each its own: %+v", z.Accounts)
	}
	if p.Since == nil || p.Since.Cause != "hand" || fmt.Sprint(p.Since.Changes) != "[{folder Kurse info Kurse Kurse 2025 0 0}]" {
		t.Errorf("since: %+v", p.Since)
	}

	e.aendere(`{"do":"rename","key":"kurse","name":"Werkstatt"}`)
	if w := do(e.h, "POST", "/api/entwurf/aendern", `{"do":"rename","key":"kurse","name":"Lesen"}`, true); w.Code != 400 {
		t.Errorf("a name that is taken: %d", w.Code)
	}
	e.aendere(`{"do":"group","key":"bestellungen","on":false}`)
	p = e.probelauf()
	if got := fmt.Sprint(p.Since.Changes); got != "[{renamed Werkstatt  Kurse Werkstatt 0 0} {count Bestellungen und Belege    0 2} {group Bestellungen und Rechnungen   off 0 0} {inbox     4 2}]" {
		t.Errorf("since: %s", got)
	}
	i := slices.IndexFunc(p.Groups, func(g *entwurfGruppe) bool { return g.Key == "bestellungen" })
	if i < 0 || p.Groups[i].On || !p.Groups[i].Was || p.Groups[i].N != 2 || len(p.Groups[i].Mails) != 2 {
		t.Errorf("groups: %+v", p.Groups)
	}
	e.aendere(`{"do":"group","key":"bestellungen","on":true}`)

	x = e.aendere(`{"do":"rule","at":"common/05-kurse.json","id":"kurse"}`)
	if len(x.Problems) != 0 {
		t.Fatalf("without the rule: %v", x.Problems)
	}
	x = e.aendere(`{"do":"folder","key":"kurse"}`)
	if len(x.Problems) != 0 || len(x.Folders) != 0 {
		t.Fatalf("without the folder: %+v", x)
	}
	p = e.probelauf()
	if zeileVon(p, "Werkstatt") != nil || !slices.Contains(p.Since.Changes, entwurfSeitWas{What: "gone", Name: "Werkstatt", Was: 2}) {
		t.Errorf("taken out: %+v", p.Since)
	}
	if w := do(e.h, "POST", "/api/entwurf/aendern", `{"do":"folder","key":"spamWerbung"}`, true); w.Code != 400 {
		t.Errorf("a folder the program needs: %d", w.Code)
	}
}

// A new target with the name of a folder that is there: asked only if others write the mails in it.
func TestEntwurfFrageInhalt(t *testing.T) {
	for _, fremd := range []bool{true, false} {
		e := mitEntwurf(t)
		e.info.Create(t, "Kurse")
		from := "Töpferhof <post@hof.example>"
		if fremd {
			from = "Uni <uni@campus.example>"
		}
		e.info.Add(t, "Kurse", setupMail(70, neu, from, "Vorlesung"))
		hol[entwurfAus](t, e.h, "POST", "/api/entwurf", "", 200)
		e.kurse()
		if e.probelauf(); (len(e.stand().Questions) == 1) != fremd {
			t.Fatalf("others: %v, %+v", fremd, e.stand().Questions)
		}
		if !fremd {
			continue
		}
		q := e.stand().Questions[0]
		if !strings.Contains(q.Text, "Uni") || q.Options[1].Choose != kontoInfo {
			t.Errorf("%+v", q)
		}
		x := hol[entwurfAus](t, e.h, "POST", "/api/entwurf/frage", fmt.Sprintf(`{"id":%q,"take":"same"}`, q.ID), 200)
		if len(x.Questions) != 0 || x.Plan.Stale || len(x.Folders) != 0 {
			t.Errorf("answered: %+v", x)
		}
	}
}

// Where the spam folder is the provider's own, the suspicions have another name than elsewhere.
func TestEntwurfFrageSpam(t *testing.T) {
	folders := rules.Folders{{Key: rules.SpamKey, Path: []string{"Spam"}, NotJunk: []string{"Spam-Verdacht"}}}
	konten := []frageKonto{{name: "a", titel: "A", path: "Spam-Verdacht", state: platzNeu}, {name: "b", titel: "B", path: "Spam", state: platzNeu}}
	q := spamFrage(folders.Places()[0], konten, zielNamen(folders))
	if len(q) != 1 || q[0].Options[0].ordner["b"] != "Spam-Verdacht" {
		t.Errorf("%+v", q)
	}
	if q := spamFrage(folders.Places()[0], konten[:1], zielNamen(folders)); q != nil {
		t.Errorf("one account: %+v", q)
	}
}

func TestNamensFrage(t *testing.T) {
	p := rules.Folders{{Key: "r", Path: []string{"Rechnungen"}}}.Places()[0]
	takes := func(k ...frageKonto) string {
		var out []string
		for _, q := range namensFrage(p, k) {
			for _, o := range q.Options {
				out = append(out, fmt.Sprint(o.Take, o.ordner))
			}
		}
		return strings.Join(out, " ")
	}
	da, neu := frageKonto{name: "a", state: platzDa}, frageKonto{name: "b", state: platzNeu}
	like := frageKonto{name: "c", state: platzNeu, aehnlich: "Invoices"}
	for got, want := range map[string]string{
		takes(da, neu):   "",
		takes(like):      "ownmap[c:Invoices] targetmap[c:Rechnungen]",
		takes(da, like):  "targetmap[a:Rechnungen c:Rechnungen] ownmap[c:Invoices]",
		takes(neu, like): "targetmap[b:Rechnungen c:Rechnungen] othermap[b:Invoices c:Invoices] ownmap[c:Invoices]",
	} {
		if got != want {
			t.Errorf("%s, not %s", got, want)
		}
	}
	if s := sorter.Similar([]sorter.FolderInfo{{Path: "Töpferhof", Delimiter: "/"}}, rules.Folders{{Key: "t", Path: []string{"Töpferhof Lindenau"}}}.Places()[0]); s != "Töpferhof" {
		t.Errorf("similar: %q", s)
	}
}

// What was changed by hand the assistant hears with the next message, once. While it works nothing can be changed.
func TestAssistentVonHand(t *testing.T) {
	var prompts []string
	var a *assistentTest
	a = mitAssistent(t, programm(func(ctx context.Context, job assistant.Job, on func(assistant.Event)) error {
		prompts = append(prompts, job.Prompt)
		if w := do(a.h, "POST", "/api/entwurf/aendern", `{"do":"group","key":"spam","on":true}`, true); w.Code != 409 {
			t.Errorf("changed under its hands: %d", w.Code)
		}
		on(assistant.Event{Text: "Fertig."})
		return nil
	}))
	hol[assistentAus](t, a.h, "POST", "/api/assistent", `{"action":"folders","accounts":["info","privat"]}`, 200)
	a.ende()
	a.entwurfTest.h = a.h
	a.aendere(`{"do":"group","key":"spam","on":true}`)
	for range 2 {
		hol[assistentAus](t, a.h, "POST", "/api/assistent/nachricht", `{"text":"Weiter so"}`, 200)
		a.ende()
	}
	const note = "switched the group „Spam und Betrug“ on"
	if len(prompts) != 3 || !strings.Contains(prompts[0], "Ordner vorschlagen") || strings.Contains(prompts[0], note) || !strings.Contains(prompts[1], note) || strings.Contains(prompts[2], note) {
		t.Errorf("%q", prompts)
	}
}

// The whole way over two accounts: „Ordner vorschlagen“, a question answered, a sentence, a change by hand, taken over, moved and brought back.
func TestAssistentUebersicht(t *testing.T) {
	a := mitAssistent(t, &standin.Program{})
	a.entwurfTest.h = a.h
	a.info.Create(t, "Töpferhof 2025")
	hol[assistentAus](t, a.h, "POST", "/api/assistent", `{"action":"folders","accounts":["info","privat"]}`, 200)
	if g := a.ende(); g.State != gesprFertig || g.Problem != nil {
		t.Fatalf("proposal: %+v %+v", g, g.Problem)
	}
	x := a.entwurfTest.stand()
	if z := zeileVon(x.Plan, "Töpferhof"); z == nil || !z.New || z.Rules[0].Note == "" || fmt.Sprint(z.Accounts) != "[{info Töpferhof new 3 0 0} {privat Töpferhof new 1 0 0}]" {
		t.Fatalf("folder: %+v", z)
	}

	// one name for all accounts: the target itself takes it
	if len(x.Questions) != 1 {
		t.Fatalf("questions: %+v", x.Questions)
	}
	x = hol[entwurfAus](t, a.h, "POST", "/api/entwurf/frage", fmt.Sprintf(`{"id":%q,"take":"other"}`, x.Questions[0].ID), 200)
	if len(x.Questions) != 0 || len(x.Folders) != 0 || len(x.Problems) != 0 {
		t.Errorf("answered: %+v", x)
	}
	p := a.probelauf()
	if z := zeileVon(p, "Töpferhof 2025"); z == nil || fmt.Sprint(z.Accounts) != "[{info Töpferhof 2025 there 3 0 0} {privat Töpferhof 2025 new 1 0 0}]" {
		t.Fatalf("merged: %+v", p.Targets)
	}
	if got := fmt.Sprint(p.Since.Changes); got != "[{renamed Töpferhof 2025  Töpferhof Töpferhof 2025 0 0}]" || len(a.entwurfTest.stand().Questions) != 0 {
		t.Errorf("since: %s", got)
	}

	const wish = "Mails mit „Glasuren“ im Betreff sollen im Posteingang bleiben."
	hol[assistentAus](t, a.h, "POST", "/api/assistent/nachricht", fmt.Sprintf(`{"text":%q}`, wish), 200)
	if g := a.ende(); g.State != gesprFertig || g.Problem != nil {
		t.Fatalf("sentence: %+v %+v", g, g.Problem)
	}
	p = a.entwurfTest.stand().Plan
	if p.Since == nil || p.Since.Cause == "hand" || p.Since.Text != wish || fmt.Sprint(p.Since.Changes) != "[{count Töpferhof 2025    3 4} {inbox     3 2}]" {
		t.Errorf("since the sentence: %+v", p.Since)
	}

	key := p.Targets[slices.IndexFunc(p.Targets, func(z *entwurfZeile) bool { return z.Name == "Töpferhof 2025" })].Key
	a.aendere(fmt.Sprintf(`{"do":"rename","key":%q,"name":"Kurse"}`, key))
	p = a.probelauf()
	x = hol[struct{ Stand entwurfAus }](t, a.h, "POST", "/api/entwurf/uebernehmen", fmt.Sprintf(`{"token":%q}`, a.entwurfTest.stand().Token), 200).Stand
	if zeileVon(x.Plan, "Kurse") == nil || !x.Plan.Taken || a.info.Count(t, "INBOX") != 5 {
		t.Fatalf("taken over: %+v", x.Plan)
	}
	hol[map[string]string](t, a.h, "POST", "/api/entwurf/verschieben", fmt.Sprintf(`{"dryRunId":%q}`, p.DryRunID), 200)
	j := warte(t, a.h)
	if j["status"] != "done" || a.info.Count(t, "Kurse") != 2 {
		t.Fatalf("moved: %v", j)
	}
	run := j["results"].([]any)[0].(map[string]any)["runId"]
	hol[map[string]string](t, a.h, "POST", "/api/sorter/undo", fmt.Sprintf(`{"account":"info","runId":%q}`, run), 200)
	if warte(t, a.h); a.info.Count(t, "INBOX") != 5 {
		t.Error("undo")
	}
}
