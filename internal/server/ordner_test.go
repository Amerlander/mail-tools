package server

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	mailtools "mail-tools"
	"mail-tools/internal/rules"
	"mail-tools/internal/rules/rulestest"
)

// Every folder has an icon and a colour the interface knows, and one colour per top folder: in the general rules and in the
// set of the tests, and an unknown one is found. A set kept elsewhere is checked by cmd/rules, with the same function.
func TestOrdnerBilder(t *testing.T) {
	for name, set := range map[string]fs.FS{"general": mailtools.Rules, "rulestest": rulestest.FS} {
		if _, problems := rules.Check(set, mailtools.Rules, mailtools.UI); problems != nil {
			t.Errorf("%s: %v", name, problems)
		}
	}
	for _, c := range []struct{ old, new, want string }{
		{`"icon": "buch"`, `"icon": "einhorn"`, `Symbol "einhorn"`},
		{`"color": "tuerkis"`, `"color": "neon"`, `Farbe "neon"`},
		{`"icon": "server", "color": "blau"`, `"icon": "server", "color": "rot"`, `"server" ist rot`},
	} {
		set := fstest.MapFS{rules.FoldersFile: {Data: []byte(strings.Replace(string(rulestest.FoldersFile), c.old, c.new, 1))}}
		if _, problems := rules.Check(set, mailtools.Rules, mailtools.UI); problems == nil || !strings.Contains(problems[0].Error(), c.want) {
			t.Errorf("%s: %v", c.new, problems)
		}
	}
}

func TestOrdnerRoute(t *testing.T) {
	h := newServer(t)
	w := do(h, "POST", "/api/konten", `{"user":"info@beispiel.de","host":"127.0.0.1","port":993,"method":"sort-server"}`, true)
	if w.Code != 200 {
		t.Fatal(w.Body)
	}
	name := jsonOf(t, w.Body)["account"].(map[string]any)["name"].(string)
	hole := func() (o ordnerAusgabe) {
		w := do(h, "GET", "/api/ordner", "", true)
		if err := json.Unmarshal(w.Body.Bytes(), &o); err != nil || w.Code != 200 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		return o
	}
	if o := hole(); len(o.Folders) != len(rulestest.Folders) || !reflect.DeepEqual(o.Folders[1], ordnerBild{[]string{"lesen"}, "5 Lesen", "buch", "tuerkis"}) || len(o.Paths) != 0 {
		t.Errorf("%+v", o)
	} else if len(o.Kinds) != 5 || o.Kinds[2] != (mailArt{"invoice", "eine Rechnung"}) {
		t.Errorf("kinds of mail: %+v", o.Kinds)
	}
	// Several keys for one folder: listed once
	s := h.(*Server).s
	vorher := s.Config.Rules
	s.Config.Rules = func() rules.Source { return rules.Source{FS: mailtools.Rules} }
	if o := hole(); len(o.Folders) != 7 || !reflect.DeepEqual(o.Folders[4], ordnerBild{[]string{"dev", "server", "konten"}, "Benachrichtigungen", "glocke", "blau"}) {
		t.Errorf("general rules: %+v", o.Folders)
	}
	s.Config.Rules = vorher
	file := h.(*Server).s.Accounts.File
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	neu := strings.Replace(string(b), `"folderPaths": {}`, `"folderPaths": {"geld": "INBOX.Rechnungen", "gibtsnicht": "X"}`, 1)
	if neu == string(b) {
		t.Fatalf("no folderPaths in %s", b)
	}
	if err := os.WriteFile(file, []byte(neu), 0o644); err != nil {
		t.Fatal(err)
	}
	if o := hole(); len(o.Paths[name]) != 1 || o.Paths[name]["INBOX.Rechnungen"] != "geld" {
		t.Errorf("paths of the account: %+v", o.Paths)
	}
}

// The chart: 30 days up to today, days without a run stay at 0, undone runs do not count, and a run belongs to the local
// day it began on.
func TestUebersichtTage(t *testing.T) {
	h := uebersichtServer(t)
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.Local)
	id := func(tage, stunde int) string {
		return time.Date(2026, 12, 26-tage, stunde, 5, 0, 0, time.Local).UTC().Format("2006-01-02T15:04:05.000Z")
	}
	var moves strings.Builder
	lauf := func(id string, n int) {
		for i := range n {
			fmt.Fprintf(&moves, `{"runId":%q,"account":"a","source":"INBOX","dest":"INBOX.5 Lesen","rule":"r","messageId":"<x>","from":"von%d","subject":"s"}`+"\n", id, i)
		}
	}
	lauf(id(30, 23), 9) // too old by a day
	lauf(id(29, 0), 3)  // shortly after local midnight
	lauf(id(5, 8), 100)
	lauf(id(5, 23), 20)
	lauf(id(3, 8), 50) // undone
	lauf(id(1, 8), 2243)
	lauf(id(0, 8), 4)
	lauf(id(0, 11), 5)
	os.MkdirAll(h.s.StateDir, 0o755)
	if err := os.WriteFile(filepath.Join(h.s.StateDir, "moves.jsonl"), []byte(moves.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h.s.StateDir, "undone.jsonl"), []byte(fmt.Sprintf(`{"account":"a","runId":%q}`+"\n", id(3, 8))), 0o644); err != nil {
		t.Fatal(err)
	}
	u, err := h.s.uebersicht(now)
	if err != nil {
		t.Fatal(err)
	}
	d, err := h.s.sortierteTage(now)
	if err != nil {
		t.Fatal(err)
	}
	if len(d) != 30 || d[0].Date != "2026-11-27" || d[29].Date != "2026-12-26" {
		t.Fatalf("days: %+v", d)
	}
	want := map[string]int{"2026-11-27": 3, "2026-12-21": 120, "2026-12-25": 2243, "2026-12-26": 9}
	for _, x := range d {
		if x.Count != want[x.Date] {
			t.Errorf("%s: %d, want %d", x.Date, x.Count, want[x.Date])
		}
		folders := 0
		for _, f := range x.Folders {
			folders += f.N
		}
		if x.Folders == nil || folders != x.Count {
			t.Errorf("%s: %d mails, but by folder %+v", x.Date, x.Count, x.Folders)
		}
	}
	if u.Sorted.Count != 9 || len(u.Sorted.Folders) != 1 {
		t.Errorf("today: %+v", u.Sorted)
	}
}
