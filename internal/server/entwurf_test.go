package server

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	mailtools "mail-tools"
	"mail-tools/internal/accounts"
	"mail-tools/internal/imapx/imaptest"
	"mail-tools/internal/rules"
)

type entwurfTest struct {
	*testing.T
	h    *Server
	dir  string
	info *imaptest.Server
}

const (
	kontoInfo   = "info"
	kontoPrivat = "privat"
)

// mitEntwurf: two accounts, each with a mail of a pottery no rule knows, one order that is sorted today, and one mail that stays.
func mitEntwurf(t *testing.T) entwurfTest { return mitRegelnVon(t, mailtools.Rules) }

// mitRegelnVon: the same, for an installation that began with these supplied rules.
func mitRegelnVon(t *testing.T, supplied fs.FS) entwurfTest {
	t.Helper()
	h := leererServer(t, true, signiert)
	t.Setenv("IMAP_PASSWORD", imaptest.Password)
	dir := filepath.Dir(h.s.Accounts.File)
	if _, err := rules.Create(dir, supplied, mailtools.UI); err != nil {
		t.Fatal(err)
	}
	e := entwurfTest{T: t, h: h, dir: dir}
	hosts := []string{"127.0.0.1", "localhost"} // the same address twice is one account
	for i, name := range []string{kontoInfo, kontoPrivat} {
		s := imaptest.Start(t, imaptest.Options{})
		s.Add(t, "INBOX", setupMail(10*i+1, alt, "Töpferhof <kurse@hof.example>", "Drehkurs im Mai"))
		s.Add(t, "INBOX", setupMail(10*i+2, neu, "REWE eBon <ebon@rewe.de>", "Dein REWE eBon vom 13.10."))
		s.Add(t, "INBOX", setupMail(10*i+3, neu, "Oma <oma@example.org>", "Sonntag?"))
		if _, err := h.s.Accounts.Add(accounts.NewInput{Name: name, User: imaptest.User, Host: hosts[i], Port: float64(s.Port), Method: accounts.SortServer}); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			e.info = s
		}
	}
	return e
}

func (e entwurfTest) stand() entwurfAus {
	e.Helper()
	return hol[entwurfAus](e.T, e.h, "GET", "/api/entwurf", "", 200)
}

func (e entwurfTest) schreibe(name, old, new string) {
	e.Helper()
	file := filepath.Join(e.stand().Dir, filepath.FromSlash(name))
	b, err := os.ReadFile(file)
	if old != "" && (err != nil || !strings.Contains(string(b), old)) {
		e.Fatalf("%s has no %q", name, old)
	}
	if old != "" {
		new = strings.Replace(string(b), old, new, 1)
	}
	if err := os.WriteFile(file, []byte(new), 0o644); err != nil {
		e.Fatal(err)
	}
}

// kurse: a folder and a rule for the pottery.
func (e entwurfTest) kurse() {
	e.Helper()
	e.schreibe(rules.FoldersFile, `"folders": [`, `"folders": [{ "key": "kurse", "path": ["Kurse"], "icon": "buch", "color": "tuerkis" },`)
	e.schreibe(rules.FoldersFile, `"folders": ["lesen"]`, `"folders": ["lesen", "kurse"]`)
	e.schreibe("common/05-kurse.json", "", `{ "rules": [{ "id": "kurse", "folder": "kurse", "when": { "from": "kurse@hof.example" } }] }`)
}

func (e entwurfTest) probelauf() *entwurfPlanAus {
	e.Helper()
	hol[map[string]string](e.T, e.h, "POST", "/api/entwurf/probelauf", "", 200)
	if j := warte(e.T, e.h); j["status"] != "done" || j["draft"] != true {
		e.Fatalf("dry run: %v", j)
	}
	p := e.stand().Plan
	if p == nil {
		e.Fatal("no numbers")
	}
	return p
}

// zahlenVon: account, total, new, other, stay, same.
func zahlenVon(p *entwurfPlanAus) string {
	var out []string
	for _, k := range p.Accounts {
		out = append(out, fmt.Sprintf("{%s %d %d %d %d %d}", k.Account, k.Total, k.New, k.Other, k.Stay, k.Same))
	}
	return "[" + strings.Join(out, " ") + "]"
}

func TestEntwurf(t *testing.T) {
	e := mitEntwurf(t)
	if x := e.stand(); x.Open || !x.Possible {
		t.Fatalf("at first: %+v", x)
	}
	hol[entwurfAus](t, e.h, "POST", "/api/entwurf", "", 200)
	if w := do(e.h, "POST", "/api/entwurf", "", true); w.Code != 409 {
		t.Errorf("a second one: %d", w.Code)
	}
	e.kurse()
	x := e.stand()
	if !x.Open || len(x.Problems) != 0 || len(x.Changes) != 3 || x.Changes[0] != (entwurfAenderung{What: "Ordner", Name: "Kurse", How: "neu"}) {
		t.Fatalf("draft: %+v", x)
	}

	p := e.probelauf()
	if zahlenVon(p) != "[{info 3 1 0 0 1} {privat 3 1 0 0 1}]" || p.Stale || p.Taken {
		t.Fatalf("numbers: %+v", p)
	}
	mails := hol[[]entwurfKontoMails](t, e.h, "GET", "/api/entwurf/mails?dryRunId="+p.DryRunID, "", 200)
	if len(mails) != 2 || len(mails[0].Mails) != 1 || mails[0].Mails[0].Folder != "Kurse" || !mails[0].Mails[0].NewFolder || mails[0].Mails[0].Was != "" || mails[0].Mails[0].Rule != "kurse" {
		t.Fatalf("mails: %+v", mails)
	}
	// not to be applied before it is taken over, neither here nor as an ordinary dry run
	id := fmt.Sprintf(`{"dryRunId":%q}`, p.DryRunID)
	if w := do(e.h, "POST", "/api/entwurf/verschieben", id, true); w.Code != 409 {
		t.Errorf("moved before it applies: %d %s", w.Code, w.Body)
	}
	if w := do(e.h, "POST", "/api/sorter/apply", id, true); w.Code != 400 {
		t.Errorf("applied elsewhere: %d", w.Code)
	}
	if w := do(e.h, "GET", "/api/sorter/dryrun/"+p.DryRunID+"/mails", "", true); w.Code != 404 {
		t.Errorf("preview elsewhere: %d", w.Code)
	}

	// Another folder for one account: the numbers do not fit any more until the next try
	hol[kontoOrdner](t, e.h, "GET", "/api/konten/info/ordner?entwurf", "", 200)
	hol[kontoOrdner](t, e.h, "PUT", "/api/konten/info/ordner?entwurf", `{"places":[{"key":"kurse","name":"Werkstatt"}]}`, 200)
	x = e.stand()
	if !x.Plan.Stale || len(x.Folders) != 1 || x.Folders[0] != (entwurfOrdner{kontoInfo, "Kurse", "Werkstatt", "Kurse", true}) {
		t.Fatalf("folder chosen: %+v", x)
	}
	if k, _ := e.h.s.Accounts.Get(kontoInfo); k.Sorter.FolderPaths.Len() != 0 {
		t.Error("the account has the folder already")
	}
	// A mail that came since is in the next try, one that is gone is not
	e.info.Add(t, "INBOX", setupMail(50, neu, "Töpferhof <kurse@hof.example>", "Glasurkurs"))
	if p = e.probelauf(); zahlenVon(p) != "[{info 4 2 0 0 1} {privat 3 1 0 0 1}]" {
		t.Fatalf("second try: %+v", p)
	}

	out := hol[struct {
		Title string
		Stand entwurfAus
	}](t, e.h, "POST", "/api/entwurf/uebernehmen", fmt.Sprintf(`{"token":%q}`, e.stand().Token), 200)
	if !strings.HasPrefix(out.Title, "Entwurf: Ordner „Kurse“ neu") || out.Stand.Open || out.Stand.Plan == nil || !out.Stand.Plan.Taken || out.Stand.Plan.Stale {
		t.Fatalf("taken over: %+v", out)
	}
	if o := e.h.ordner(t); len(o.Versions) != 2 || o.Versions[0].Title != out.Title || len(o.Edits) != 0 {
		t.Errorf("versions: %+v", o)
	}
	if _, err := os.Stat(filepath.Join(e.dir, "rules-draft")); err == nil {
		t.Error("the folder of the draft is left")
	}

	// Now the same plan moves the mails, and undo brings them back
	hol[map[string]string](t, e.h, "POST", "/api/entwurf/verschieben", fmt.Sprintf(`{"dryRunId":%q}`, out.Stand.Plan.DryRunID), 200)
	j := warte(t, e.h)
	if j["status"] != "done" || e.info.Count(t, "Werkstatt") != 2 || e.info.Count(t, "INBOX") != 2 {
		t.Fatalf("moved: %v", j)
	}
	run := j["results"].([]any)[0].(map[string]any)["runId"]
	hol[map[string]string](t, e.h, "POST", "/api/sorter/undo", fmt.Sprintf(`{"account":"info","runId":%q}`, run), 200)
	if warte(t, e.h); e.info.Count(t, "INBOX") != 4 {
		t.Error("undo")
	}
}

// Rules changed after the take-over: the plan does not move anything any more.
func TestEntwurfPlanVeraltet(t *testing.T) {
	e := mitEntwurf(t)
	hol[entwurfAus](t, e.h, "POST", "/api/entwurf", "", 200)
	e.kurse()
	p := e.probelauf()
	hol[map[string]any](t, e.h, "POST", "/api/entwurf/uebernehmen", fmt.Sprintf(`{"token":%q}`, e.stand().Token), 200)
	if _, err := e.h.s.Rules().SaveOwn("", rules.OwnRule{Folder: "lesen", Conditions: []rules.Condition{{Field: "from", Value: "kurse@hof.example"}}}); err != nil {
		t.Fatal(err)
	}
	if x := e.stand(); x.Plan == nil || !x.Plan.Stale {
		t.Errorf("%+v", x.Plan)
	}
	if w := do(e.h, "POST", "/api/entwurf/verschieben", fmt.Sprintf(`{"dryRunId":%q}`, p.DryRunID), true); w.Code != 409 || e.info.Count(t, "INBOX") != 3 {
		t.Errorf("moved by rules that are gone: %d %s", w.Code, w.Body)
	}
}

// Files edited by hand get a dry run: mails that go elsewhere, and those that would not be sorted any more. Thrown away, the edits are still there.
func TestEntwurfAusDateien(t *testing.T) {
	e := mitEntwurf(t)
	src := e.h.s.Rules()
	rs, err := src.Load("")
	if err != nil {
		t.Fatal(err)
	}
	r := rules.Classify(rs, &rules.Message{From: "REWE eBon <ebon@rewe.de>", Subject: "Dein REWE eBon vom 13.10."}, "INBOX")
	file := filepath.Join(src.Path, filepath.FromSlash(r.File))
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	edited := strings.Replace(string(raw), fmt.Sprintf(`"id": %q, "folder": %q`, r.ID, r.Folder), fmt.Sprintf(`"id": %q, "folder": "lesen"`, r.ID), 1)
	if edited == string(raw) {
		edited = strings.Replace(string(raw), fmt.Sprintf("\"id\": %q,\n      \"folder\": %q", r.ID, r.Folder), fmt.Sprintf("\"id\": %q,\n      \"folder\": \"lesen\"", r.ID), 1)
	}
	os.WriteFile(file, []byte(edited), 0o644)
	x := hol[entwurfAus](t, e.h, "POST", "/api/entwurf", "", 200)
	if !x.Edited || len(x.Changes) != 1 || x.Changes[0] != (entwurfAenderung{What: "Regel", Name: r.ID, Rule: true, Text: r.Label(), How: "geändert"}) {
		t.Fatalf("draft: %+v", x)
	}
	p := e.probelauf()
	if zahlenVon(p) != "[{info 3 0 1 0 0} {privat 3 0 1 0 0}]" {
		t.Fatalf("numbers: %+v", p)
	}
	m := hol[[]entwurfKontoMails](t, e.h, "GET", "/api/entwurf/mails?dryRunId="+p.DryRunID, "", 200)[0].Mails[0]
	if m.Was != "Bestellungen und Belege" || m.Folder != "Lesen" {
		t.Errorf("elsewhere: %+v", m)
	}
	e.schreibe(rules.ChoiceFileName, "", `{ "groups": { "newsletter": false } }`) // now nothing takes them
	if p = e.probelauf(); zahlenVon(p) != "[{info 3 0 0 1 0} {privat 3 0 0 1 0}]" {
		t.Errorf("not sorted any more: %+v", p)
	}
	hol[entwurfAus](t, e.h, "DELETE", "/api/entwurf", "", 200)
	if x := e.stand(); x.Open || x.Plan != nil {
		t.Errorf("thrown away: %+v", x)
	}
	if o := e.h.ordner(t); len(o.Edits) != 1 || !slices.Equal([]string{o.Edits[0].File}, []string{r.File}) {
		t.Errorf("the edits by hand: %+v", o.Edits)
	}
}
