package server

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"mail-tools/internal/accounts"
	"mail-tools/internal/imapx/imaptest"
)

func (k kontoOrdner) platz(t *testing.T, key string) ordnerPlatz {
	t.Helper()
	i := slices.IndexFunc(k.Places, func(p ordnerPlatz) bool { return p.Key == key })
	if i < 0 {
		t.Fatalf("no target %s: %+v", key, k.Places)
	}
	return k.Places[i]
}

// A target folder that is deleted but still listed: the settings call it new, it can be chosen as such, and the assistant moves the mails.
func TestGeloeschterZielordner(t *testing.T) {
	const deleted = "Bestellungen und Belege"
	h, s := leererServer(t, false, nil), imaptest.Start(t, imaptest.Options{Deleted: deleted})
	s.Create(t, deleted+"/Alt")
	s.Add(t, "INBOX", setupMail(1, neu, "REWE eBon <ebon@rewe.de>", "Dein REWE eBon vom 12.10."))
	s.Add(t, "INBOX", setupMail(2, neu, "Proxmox VE <root@pve.example>", "vzdump backup status (pve.example): backup successful"))
	name := hol[setupOut](t, h, "POST", "/api/einrichtung/verbinden", verbinde(s.Port, imaptest.Password, "master"), 200).Account.Name
	methodeWaehlen(t, h, accounts.SortServer)
	hol[map[string]string](t, h, "POST", "/api/einrichtung/blick", "", 200)
	id := warte(t, h)["dryRunId"].(string)
	z := hol[setupZahlen](t, h, "GET", "/api/einrichtung/zahlen?dryRunId="+id, "", 200)
	if slices.Contains(z.Folders, deleted) || !slices.Contains(z.Folders, deleted+" / Alt") {
		t.Errorf("folders of the first look: %q", z.Folders)
	}
	weg := "/api/konten/" + name + "/ordner"
	for _, k := range []kontoOrdner{hol[kontoOrdner](t, h, "GET", weg+"?dryRunId="+id, "", 200),
		hol[kontoOrdner](t, h, "PUT", weg, `{"places":[{"key":"bestellungen","name":"`+deleted+`"}]}`, 200)} {
		if p := k.platz(t, "bestellungen"); p.State != platzNeu || p.Now.Path != deleted || p.New != deleted {
			t.Errorf("%+v", p)
		}
	}
	m := hol[setupMails](t, h, "GET", "/api/einrichtung/mails?dryRunId="+id, "", 200)
	hol[map[string]string](t, h, "POST", "/api/einrichtung/verschieben", fmt.Sprintf(`{"dryRunId":%q,"groups":["%s"]}`, id, strings.Join(m.Groups, `","`)), 200)
	if j := warte(t, h); j["status"] != "done" || s.Count(t, deleted) != 1 || s.Count(t, "INBOX") != 0 {
		t.Errorf("move: %v, %d left", j, s.Count(t, "INBOX"))
	}
	if p := hol[kontoOrdner](t, h, "GET", weg, "", 200).platz(t, "bestellungen"); p.State != platzDa || p.New != "" {
		t.Errorf("afterwards: %+v", p)
	}
}

// A new account with a folder „Rechnungen“ of its own: it is suggested, another choice needs no new count, the mails go there, and
// undo leaves what was in it. When the folder is renamed, only its mails stay, the overview says so, and a new choice ends that.
func TestEigeneOrdner(t *testing.T) {
	h, s := leererServer(t, false, nil), vollesPostfach(t)
	s.Create(t, "Rechnungen")
	s.Add(t, "Rechnungen", setupMail(20, alt, "Steuerbüro Lang <post@lang.example>", "Rechnung 17"))
	s.Add(t, "INBOX", setupMail(21, neu, "Pinguin Druck <service@pinguindruck.de>", "Ihre Rechnung zum Auftrag 4711"))
	st := hol[setupOut](t, h, "POST", "/api/einrichtung/verbinden", verbinde(s.Port, imaptest.Password, "master"), 200)
	name := st.Account.Name
	methodeWaehlen(t, h, accounts.SortServer)
	weg := "/api/konten/" + name + "/ordner"
	if w := do(h, "PUT", weg, `{"places":[]}`, true); w.Code != 410 {
		t.Errorf("saved without having read the folders: %d", w.Code)
	}
	hol[map[string]string](t, h, "POST", "/api/einrichtung/blick", "", 200)
	id := warte(t, h)["dryRunId"].(string)
	bestellungen := func() []setupOrdner {
		t.Helper()
		return gruppe(hol[setupZahlen](t, h, "GET", "/api/einrichtung/zahlen?dryRunId="+id, "", 200), "bestellungen").Places
	}
	if p := bestellungen(); !slices.Equal(p, []setupOrdner{{Name: "Bestellungen und Belege", New: true, N: 2}, {Name: "Rechnungen", N: 1}}) {
		t.Fatalf("suggested: %+v", p)
	}
	k := hol[kontoOrdner](t, h, "GET", weg+"?dryRunId="+id, "", 200)
	if p := k.platz(t, "rechnungen"); p.State != platzDa || p.Now.Path != "Rechnungen" || p.New != "Bestellungen und Belege / Rechnungen" || !slices.Equal(p.Groups, []string{"bestellungen"}) {
		t.Errorf("%+v", p)
	}
	if p := k.platz(t, "spamPhishing"); p.State != platzNeu || p.Now.Name != "Spam-Verdacht" {
		t.Errorf("%+v", p)
	}
	if f := []wahlOrdner{{"Benachrichtigungen", "Benachrichtigungen"}, {"Familie", "Familie"}, {"Rechnungen", "Rechnungen"}}; !slices.Equal(k.Folders, f) {
		t.Errorf("to choose from: %+v", k.Folders)
	}

	// Two targets, one folder: shown once. Then a new one with a name of the owner's.
	hol[kontoOrdner](t, h, "PUT", weg, `{"places":[{"key":"bestellungen","path":"Rechnungen"}]}`, 200)
	if p := bestellungen(); !slices.Equal(p, []setupOrdner{{Name: "Rechnungen", N: 3}}) {
		t.Errorf("both into one: %+v", p)
	}
	for body, field := range map[string]string{
		`{"places":[{"key":"bestellungen","name":"Gesendet"}]}`:                                   "bestellungen",
		`{"places":[{"key":"bestellungen","path":"Spam"}]}`:                                       "bestellungen",
		`{"places":[{"key":"lesen","name":"Post"},{"key":"bestellungen","path":"gibt's nicht"}]}`: "bestellungen",
		`{"places":[{"key":"x","name":"Post"}]}`:                                                  "",
	} {
		if e := hol[apiError](t, h, "PUT", weg, body, 400); e.Field != field || e.Error == "" {
			t.Errorf("%s: %+v", body, e)
		}
	}
	k = hol[kontoOrdner](t, h, "PUT", weg, `{"places":[{"key":"bestellungen","name":"Post / Einkauf"}]}`, 200)
	if p := k.platz(t, "bestellungen"); p.State != platzNeu || p.Now.Name != "Post / Einkauf" || k.platz(t, "lesen").Now.Name != "Lesen" {
		t.Errorf("%+v", p)
	}
	if p := bestellungen(); !slices.Equal(p, []setupOrdner{{Name: "Post / Einkauf", New: true, N: 2}, {Name: "Rechnungen", N: 1}}) {
		t.Errorf("a new one: %+v", p)
	}

	verschiebe := func() {
		t.Helper()
		m := hol[setupMails](t, h, "GET", "/api/einrichtung/mails?dryRunId="+id, "", 200)
		hol[map[string]string](t, h, "POST", "/api/einrichtung/verschieben", fmt.Sprintf(`{"dryRunId":%q,"groups":["%s"]}`, id, strings.Join(m.Groups, `","`)), 200)
		if j := warte(t, h); j["status"] != "done" {
			t.Fatalf("move: %v", j)
		}
	}
	verschiebe()
	if n := []int{s.Count(t, "Rechnungen"), s.Count(t, "Post/Einkauf")}; !slices.Equal(n, []int{2, 2}) {
		t.Fatalf("on the server: %v", n)
	}
	a, _ := h.s.Accounts.Get(name)
	if slices.Contains(a.Sorter.NewFolders, "Post/Einkauf") || a.Sorter.FolderPaths.Str("bestellungen") != "Post/Einkauf" {
		t.Errorf("created, but still counts as new: %+v", a.Sorter)
	}
	if o := hol[ordnerAusgabe](t, h, "GET", "/api/ordner", "", 200); o.Own[name]["rechnungen"] != "Rechnungen" || o.Paths[name]["Post/Einkauf"] != "bestellungen" {
		t.Errorf("/api/ordner: %+v %+v", o.Own, o.Paths)
	}
	st = hol[setupOut](t, h, "GET", "/api/einrichtung", "", 200)
	hol[map[string]string](t, h, "POST", "/api/sorter/undo", fmt.Sprintf(`{"runs":[{"account":%q,"runId":%q}]}`, name, st.Runs[0].RunID), 200)
	warte(t, h)
	if m := s.Mails(t, "Rechnungen"); len(m) != 1 || s.Count(t, "INBOX") != 9 {
		t.Errorf("undo: %d in the folder, %d in the inbox", len(m), s.Count(t, "INBOX"))
	}

	// Renamed in the mail program
	methode(t, h, name, accounts.SortServer) // everything was put back
	probe := func() map[string]any {
		t.Helper()
		start(t, h, "/api/sorter/run", `{}`)
		j := warte(t, h)
		if j["status"] != "done" {
			t.Fatalf("dry run: %v", j)
		}
		return j["results"].([]any)[0].(map[string]any)
	}
	fehlt := func() string {
		t.Helper()
		for _, p := range hol[uebersicht](t, h, "GET", "/api/uebersicht", "", 200).Problems {
			if strings.Contains(p.Text, "nicht mehr da") {
				return p.Text + " " + p.Area
			}
		}
		return ""
	}
	if r := probe(); r["folderGone"] != 0.0 || fehlt() != "" {
		t.Errorf("nothing is gone yet: %v, %s", r, fehlt())
	}
	s.Rename(t, "Rechnungen", "Belege 2026")
	if r := probe(); r["folderGone"] != 1.0 || r["moved"].(float64) < 2 || !slices.Equal(r["foldersGone"].([]any), []any{"Rechnungen"}) {
		t.Errorf("renamed: %v", r)
	}
	if p := fehlt(); !strings.Contains(p, "„Rechnungen“") || !strings.HasSuffix(p, " postfaecher?ordnerwahl="+name) {
		t.Errorf("overview: %q", p)
	}
	k = hol[kontoOrdner](t, h, "GET", weg, "", 200)
	if p := k.platz(t, "rechnungen"); p.State != platzWeg || p.Now.Name != "Rechnungen" {
		t.Errorf("%+v", p)
	}
	hol[kontoOrdner](t, h, "PUT", weg, `{"places":[{"key":"rechnungen","path":"Belege 2026"}]}`, 200)
	if p := fehlt(); p != "" {
		t.Errorf("chosen anew: %q", p)
	}
	if r := probe(); r["folderGone"] != 0.0 {
		t.Errorf("chosen anew: %v", r)
	}
	// Back to what the rules say: nothing is written down
	hol[kontoOrdner](t, h, "PUT", weg, `{"places":[{"key":"bestellungen","name":"Bestellungen und Belege"}]}`, 200)
	if a, _ = h.s.Accounts.Get(name); a.Sorter.FolderPaths.Str("bestellungen") != "" || len(a.Sorter.NewFolders) > 1 {
		t.Errorf("%v %q", a.Sorter.FolderPaths.Keys(), a.Sorter.NewFolders)
	}
}
