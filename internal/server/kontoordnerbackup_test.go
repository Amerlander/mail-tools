package server

import (
	"fmt"
	"slices"
	"testing"

	"mail-tools/internal/accounts"
	"mail-tools/internal/imapx/imaptest"
)

// The folders of a mailbox with „Backup sortieren“ after the setup. Its server separates the levels by a dot and puts all folders below the inbox, so none is
// called the same there as in the backup: a new mail is filed in the folder chosen last, one of the mailbox, a new one or one that only the backup has.
func TestOrdnerWahlImBackup(t *testing.T) {
	h, s := regelServer(t), imaptest.Start(t, imaptest.Options{Delim: '.'})
	const kunden, fastGleich = "INBOX.Kunden", "INBOX.7 Bestellungen und Belege"
	s.Create(t, kunden)
	s.Add(t, "INBOX", mailRaw(1, "REWE eBon <ebon@rewe.de>", "REWE eBon Montag"))
	name := konto(t, h, s.Port)
	setze(t, h, name, `{"method":"sort-backup"}`)
	kurzLauf(t, h, VonZeitplan)
	want := map[string]string{"Montag": belege}
	liegt(t, h, want)

	weg := "/api/konten/" + name + "/ordner"
	platz := func(k kontoOrdner) ordnerPlatz {
		t.Helper()
		i := slices.IndexFunc(k.Places, func(p ordnerPlatz) bool { return p.Target == belege })
		if i < 0 {
			t.Fatalf("no target %s: %+v", belege, k.Places)
		}
		return k.Places[i]
	}
	k := hol[kontoOrdner](t, h, "GET", weg, "", 200)
	key := platz(k).Key
	if p := platz(k); p.State != platzDa || p.Now != (wahlOrdner{"INBOX." + belege, belege}) || p.New != "" {
		t.Errorf("only the backup has it: %+v", p)
	}
	if f := []wahlOrdner{{"INBOX." + belege, belege}, {kunden, "Kunden"}}; !slices.Equal(k.Folders, f) {
		t.Errorf("to choose from: %+v", k.Folders)
	}

	uid := 1
	// waehle saves the choice, lets a new mail come in and says where the choice stands then. The mails of before stay where they are.
	waehle := func(day, choice, folder string) ordnerPlatz {
		t.Helper()
		hol[kontoOrdner](t, h, "PUT", weg, fmt.Sprintf(`{"places":[{"key":%q,%s}]}`, key, choice), 200)
		uid++
		s.Add(t, "INBOX", mailRaw(uid, "REWE eBon <ebon@rewe.de>", "REWE eBon "+day))
		kurzLauf(t, h, VonZeitplan)
		want[day] = folder
		liegt(t, h, want)
		k = hol[kontoOrdner](t, h, "GET", weg, "", 200)
		return platz(k)
	}
	gemerkt := func() accounts.Sorter {
		t.Helper()
		a, err := h.s.Accounts.Get(name)
		if err != nil {
			t.Fatal(err)
		}
		return a.Sorter
	}

	if p := waehle("Dienstag", `"path":"`+kunden+`"`, "Kunden"); p.State != platzDa || p.Now.Path != kunden {
		t.Errorf("one of the mailbox: %+v", p)
	}
	// Should the mailbox be sorted one day, the new one has to be made there first
	if p := waehle("Mittwoch", `"name":"Einkauf / 2026"`, "Einkauf/2026"); p.State != platzDa || p.Now.Path != "INBOX.Einkauf.2026" {
		t.Errorf("a new one: %+v", p)
	}
	if z := gemerkt(); !slices.Contains(z.NewFolders, "INBOX.Einkauf.2026") {
		t.Errorf("the server does not have it: %+v", z)
	}
	// Back to the one of the rules, which is still only in the backup: nothing is written down
	if p := waehle("Donnerstag", `"path":"INBOX.`+belege+`"`, belege); p.State != platzDa || p.Now.Name != belege {
		t.Errorf("back: %+v", p)
	}
	if z := gemerkt(); len(z.FolderPaths.Keys()) != 0 || len(z.NewFolders) != 0 {
		t.Errorf("back, but written down: %q %q", z.FolderPaths.Keys(), z.NewFolders)
	}
	// A run on the server would take this one for the folder of the rules. The backup has both, so the choice has to be written down.
	s.Create(t, fastGleich)
	if p := platz(hol[kontoOrdner](t, h, "GET", weg, "", 200)); p.Now.Path != "INBOX."+belege {
		t.Errorf("spelled nearly the same: %+v", p)
	}
	if p := waehle("Freitag", `"path":"`+fastGleich+`"`, "7 Bestellungen und Belege"); p.Now.Path != fastGleich {
		t.Errorf("spelled nearly the same, chosen: %+v", p)
	}
	if n := s.Count(t, "INBOX"); n != uid || s.Count(t, kunden) != 0 || len(s.Moving()) != 0 {
		t.Errorf("the mailbox: %d in the inbox, %q", n, s.Moving())
	}
}
