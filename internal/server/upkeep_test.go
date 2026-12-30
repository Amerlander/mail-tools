package server

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mail-tools/internal/backup"
)

func TestCopyFindingTexts(t *testing.T) {
	here, server, lost := backup.Finding{}, backup.Finding{Only: true, Server: true}, backup.Finding{Only: true}
	for _, c := range []struct {
		list []backup.Finding
		want string
	}{
		{nil, ""},
		{[]backup.Finding{lost}, "Eine Mail, die nur … zum Holen gibt es nicht."},
		{[]backup.Finding{server}, "Eine Mail, die nur … Sie kann noch auf dem Mailserver liegen."},
		{[]backup.Finding{server, server}, "2 Mails, die nur … Sie können noch auf dem Mailserver liegen."},
		{[]backup.Finding{server, lost, here}, "2 Mails, die nur … Eine davon kann noch auf dem Mailserver liegen.|Eine Mail ist in der zweiten Kopie … ersetzen."},
		{[]backup.Finding{server, server, lost, here, here}, "3 Mails, die nur … 2 davon können noch auf dem Mailserver liegen.|2 Mails sind in der zweiten Kopie … ersetzen."},
	} {
		got := copyFindingTexts(backup.CopyCheckStatus{Findings: c.list})
		var want []string
		if c.want != "" {
			want = strings.Split(c.want, "|")
		}
		if len(got) != len(want) {
			t.Fatalf("%+v: %q", c.list, got)
		}
		for i := range want {
			from, to, _ := strings.Cut(want[i], " … ")
			if !strings.HasPrefix(got[i], from) || !strings.HasSuffix(got[i], to) {
				t.Errorf("%q, want %q", got[i], want[i])
			}
		}
	}
}

// Second copy and file check through the API: from the backup to the overview.
func TestUpkeepOverAPI(t *testing.T) {
	h, data := backupServer(t)
	u := h.s.Upkeep
	s := testPostfach(t)
	name := konto(t, h, s.Port)
	dir := filepath.Join(filepath.Dir(data), "Kopie")
	files := func() backup.UpkeepStatus {
		t.Helper()
		u.Idle()
		st, err := u.Status()
		if err != nil {
			t.Fatal(err)
		}
		return *st
	}
	sichern := func() {
		t.Helper()
		start(t, h, "/api/backup/run", `{}`)
		if j := warteAuf(t, h, "/api/backup/job"); j["status"] != "done" {
			t.Fatalf("backup: %v", j)
		}
		warteIndex(t, h) // copy and check are released at the same moment
	}

	if w := do(h, "PUT", "/api/backup/copy", fmt.Sprintf(`{"dir":%q}`, filepath.Join(data, "x")), true); w.Code != 400 {
		t.Errorf("folder inside the backup: %d %s", w.Code, w.Body)
	}
	if w := do(h, "PUT", "/api/backup/copy", fmt.Sprintf(`{"dir":%q}`, dir), true); w.Code != 200 {
		t.Fatalf("copy: %d %s", w.Code, w.Body)
	}
	sichern()
	if st := files(); st.Copy.Mails != 4 || st.Copy.Behind() || st.Check.Mails != 4 || len(st.Check.Findings) != 0 {
		t.Fatalf("after the backup: %+v", st)
	}
	if o := holeUebersicht(t, h); !o.Backup.Copy || problemTexte(o) != "" {
		t.Errorf("overview: %+v %s", o.Backup, problemTexte(o))
	}

	// Copy out of reach: the backup itself succeeds, the overview says the copy is behind
	os.Rename(dir, dir+"-weg")
	s.Add(t, "INBOX", mailRaw(5, "Oma <oma@example.org>", "Noch eine"))
	sichern()
	files()
	o := holeUebersicht(t, h)
	if got := problemTexte(o); o.Backup.Copy || o.Backup.Today != 1 || !strings.Contains(got, "[archiv/backup] Die zweite Kopie ist im Rückstand, 1 Mail fehlt dort: Der Ordner") || strings.Count(got, "\n") != 1 {
		t.Errorf("overview: %s", got)
	}
	os.Rename(dir+"-weg", dir)
	start(t, h, "/api/backup/copy/run", "")
	if st := files(); st.Copy.Mails != 5 || problemTexte(holeUebersicht(t, h)) != "" {
		t.Errorf("caught up: %+v", st.Copy)
	}

	// Stopped by the owner: the backup goes on, the overview says what the copy lacks
	start(t, h, "/api/backup/copy/run", "") // nothing to do
	if w := do(h, "PUT", "/api/backup/copy", `{"stopped":true}`, true); w.Code != 200 || !strings.Contains(w.Body.String(), `"stopped":true`) {
		t.Fatalf("stop: %d %s", w.Code, w.Body)
	}
	files()
	if o := holeUebersicht(t, h); !o.Backup.Copy || problemTexte(o) != "" {
		t.Errorf("stopped, and nothing missing: %+v %s", o.Backup, problemTexte(o))
	}
	s.Add(t, "INBOX", mailRaw(6, "Oma <oma@example.org>", "Und noch eine"))
	sichern()
	files()
	if got := problemTexte(holeUebersicht(t, h)); got != "[archiv/backup] Die zweite Kopie ist angehalten, 1 Mail fehlt dort.\n" {
		t.Errorf("overview: %q", got)
	}
	if w := do(h, "POST", "/api/backup/copy/check", "", true); w.Code != 409 {
		t.Errorf("check of a stopped copy: %d %s", w.Code, w.Body)
	}
	if w := do(h, "PUT", "/api/backup/copy", `{"stopped":false}`, true); w.Code != 200 {
		t.Fatalf("go on: %d %s", w.Code, w.Body)
	}
	if st := files(); st.Copy.Mails != 6 || problemTexte(holeUebersicht(t, h)) != "" {
		t.Errorf("gone on: %+v", st.Copy)
	}
	var ages backup.Ages
	if w := do(h, "GET", "/api/backup/ages", "", true); w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &ages) != nil || ages.Mails != 6 || ages.Here != 6 || ages.Bytes == 0 {
		t.Errorf("ages: %d %s", w.Code, w.Body)
	}

	// Damaged on purpose
	var eml string
	filepath.WalkDir(filepath.Join(data, name), func(p string, _ os.DirEntry, _ error) error {
		if strings.HasSuffix(p, ".eml") {
			eml = p
		}
		return nil
	})
	os.WriteFile(eml, []byte("Schrott"), 0o644)
	start(t, h, "/api/backup/files/check", "")
	st := files()
	if len(st.Check.Findings) != 1 || st.Check.Findings[0].Kind != backup.KindDamaged || st.Check.Findings[0].Copy == "" {
		t.Fatalf("findings: %+v", st.Check.Findings)
	}
	if got := problemTexte(holeUebersicht(t, h)); got != "[archiv/backup] Eine gesicherte Mail ist beschädigt.\n" {
		t.Errorf("overview: %q", got)
	}

	// Back from the second copy: whole again, off the list and off the overview, and the search knows a mail that was gone
	want, _ := os.ReadFile(filepath.Join(st.Check.Findings[0].Copy, filepath.Base(eml)))
	repair := func(f backup.Finding) string { return fmt.Sprintf(`{"account":%q,"path":%q}`, f.Account, f.Path) }
	start(t, h, "/api/backup/files/repair", repair(st.Check.Findings[0]))
	if got, _ := os.ReadFile(eml); len(want) == 0 || string(got) != string(want) {
		t.Errorf("repaired: %q, want %q", got, want)
	}
	if n, _ := u.Status(); len(n.Check.Findings) != 0 || problemTexte(holeUebersicht(t, h)) != "" {
		t.Errorf("after the repair: %+v %s", n.Check.Findings, problemTexte(holeUebersicht(t, h)))
	}
	if w := do(h, "POST", "/api/backup/files/repair", repair(st.Check.Findings[0]), true); w.Code != 400 {
		t.Errorf("repaired twice: %d %s", w.Code, w.Body)
	}
	files()
	warteIndex(t, h)
	os.RemoveAll(filepath.Dir(eml))
	start(t, h, "/api/backup/files/check", "")
	f := files().Check.Findings[0]
	h.s.mu.Lock()
	h.s.backupStartet = true
	h.s.mu.Unlock()
	if w := do(h, "POST", "/api/backup/files/repair", repair(f), true); w.Code != 409 || len(files().Check.Findings) != 1 {
		t.Errorf("repaired during a backup: %d %s", w.Code, w.Body)
	}
	h.s.mu.Lock()
	h.s.backupStartet = false
	h.s.mu.Unlock()
	start(t, h, "/api/backup/files/repair", repair(f))
	warteIndex(t, h)
	if got, _ := os.ReadFile(eml); string(got) != string(want) || len(files().Check.Findings) != 0 || u.Paused() {
		t.Errorf("missing mail: %q", got)
	}
	os.WriteFile(eml, []byte("Schrott"), 0o644)
	start(t, h, "/api/backup/files/check", "")
	files()

	// Re-sorting while they are at work: they make way and go on
	start(t, h, "/api/backup/files/check", "")
	j := backupNeu(t, h, name)
	start(t, h, "/api/backup/files/check", "")
	if res := backupAnwenden(t, h, j); res["failed"] != nil || res["moved"] == 0.0 {
		t.Fatalf("re-sorting: %v", res)
	}
	if st = files(); u.Paused() || st.Copy.Pending != 0 || st.Copy.Error != "" || len(st.Check.Findings) != 1 {
		t.Errorf("after re-sorting: %+v", st)
	}

	f = st.Check.Findings[0]
	if w := do(h, "POST", "/api/backup/files/accept", `{"account":"../x","path":"y"}`, true); w.Code != 400 {
		t.Errorf("accept outside the backup: %d", w.Code)
	}
	start(t, h, "/api/backup/files/accept", fmt.Sprintf(`{"account":%q,"path":%q}`, f.Account, f.Path))
	if st = files(); len(st.Check.Findings) != 0 || problemTexte(holeUebersicht(t, h)) != "" {
		t.Errorf("accepted: %+v", st.Check)
	}
}
