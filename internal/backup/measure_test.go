package backup

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"mail-tools/internal/jsonx"
	"mail-tools/internal/rules"
)

func measureSet() rules.Source {
	return rules.Source{FS: fstest.MapFS{
		"folders.json": {Data: []byte(`{ "folders": [
  { "key": "spamWerbung", "path": ["Spam"], "notJunk": ["Verdacht"], "icon": "gesperrt", "color": "grau" },
  { "key": "spamPhishing", "path": ["Spam", "Betrug"], "icon": "gesperrt", "color": "grau" }] }`)},
		"common/10-x.json": {Data: []byte(`{ "rules": [{ "id": "alt", "folder": "spamWerbung", "when": { "subject": "alt@x" } }] }`)},
	}}
}

// Mails that are only in the second copy are measured too, or their number is named.
func TestMeasureReadsTheSecondCopy(t *testing.T) {
	e, _, _ := newCold(t)
	if st := e.keep(3); st.Copy.Cold != 1 {
		t.Fatalf("not away: %+v", st.Copy)
	}
	o := MeasureOptions{DataDir: e.data, Rules: measureSet(), Folders: Rules{Source: measureSet()}, Cold: e.Upkeep, Examples: 1}
	m, err := Measure(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	if m.Mails != (MeasureCounts{2}) || m.Cold != 1 || m.Away != 0 || m.Unreadable != 0 || m.Rules[0].Hits.Sum() != 1 || m.None.Sum() != 1 {
		t.Errorf("with the copy: %+v", m)
	}
	if x := m.Rules[0].Examples[MeasureGenuine]; len(x) != 1 || !strings.HasPrefix(x[0].File, e.dir) {
		t.Errorf("the example lies elsewhere: %+v", x)
	}

	if err := os.Rename(e.dir, e.dir+"-weg"); err != nil {
		t.Fatal(err)
	}
	e.fresh()
	o.Cold = e.Upkeep
	if m, err = Measure(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	if m.Mails.Sum() != 1 || m.Cold != 0 || m.Away != 1 || m.AwayWhy == nil {
		t.Errorf("without the copy: %+v", m)
	}
}

// What counts is where a mail would go, not the name of the key: folders.json, the folders the owner chose and groups that are off have a say.
func TestMeasureAgainst(t *testing.T) {
	const account = "mira_toepferei-holt.example"
	data := t.TempDir()
	for i, subject := range []string{"alt eins", "alt zwei", "neu", "nichts"} {
		dir := filepath.Join(data, account, "INBOX", fmt.Sprintf("2026-05-0%d_10-00-00_x", i+1))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		mail := "From: Ada Lind <ada@werkstatt-lind.example>\r\nSubject: " + subject + "\r\n\r\nHallo\r\n"
		if err := os.WriteFile(filepath.Join(dir, "mail.eml"), []byte(mail), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	set := func(path, group, file, rule string) rules.Source {
		return rules.Source{FS: fstest.MapFS{
			"folders.json": {Data: []byte(`{ "folders": [
  { "key": "spamWerbung", "path": ["Spam"], "icon": "gesperrt", "color": "grau" },
  { "key": "lesen", "path": ["` + path + `"], "icon": "buch", "color": "tuerkis" },
  { "key": "server", "path": ["Lesen"], "icon": "buch", "color": "tuerkis" }],
  "groups": [{ "key": "alle", "name": "Alle", "text": "Alles", "folders": ["spamWerbung", "lesen", "server"]` + group + ` }] }`)},
			"common/" + file: {Data: []byte(`{ "rules": [` + rule + `] }`)},
		}}
	}
	const file, rule = "10-x.json", `{ "id": "alt", "folder": "lesen", "when": { "subject": "alt" } }`
	old := set("Lesen", "", file, rule)
	chosen := map[string]*jsonx.Object{account: jsonx.NewObject().Set("lesen", "Zeitung")}

	for name, x := range map[string]struct {
		now              rules.Source
		chosen           map[string]*jsonx.Object
		same, sameFolder int
		changes          string // from > to: number
	}{
		"the same":                  {now: old, same: 4},
		"in another file":           {now: set("Lesen", "", "20-y.json", rule), same: 4},
		"another rule":              {now: set("Lesen", "", file, strings.Replace(rule, `"alt"`, `"anders"`, 1)), same: 2, sameFolder: 2},
		"another key, same folder":  {now: set("Lesen", "", file, `{ "id": "srv", "folder": "server", "when": { "subject": "alt" } }`), same: 2, sameFolder: 2},
		"that key, a chosen folder": {now: set("Lesen", "", file, `{ "id": "srv", "folder": "server", "when": { "subject": "alt" } }`), chosen: chosen, same: 2, changes: "alt/lesen > srv/server: 2"},
		"another path":              {now: set("Zeitung", "", file, rule), same: 2, changes: "alt/lesen > alt/lesen: 2"},
		"that path, chosen before":  {now: set("Zeitung", "", file, rule), chosen: chosen, same: 4},
		"the group is off":          {now: set("Lesen", `, "on": false`, file, rule), same: 2, changes: "alt/lesen > alt/lesen (off): 2"},
		"the most first": {now: set("Lesen", "", file, `{ "id": "neu", "folder": "lesen", "when": { "subject": "neu" } }`), same: 1,
			changes: "alt/lesen > none: 2, none > neu/lesen: 1"},
	} {
		m, err := Measure(context.Background(), MeasureOptions{DataDir: data, Rules: x.now, Against: &old, Folders: Rules{Source: old, FolderPaths: x.chosen}, Examples: 1})
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		side := func(r *rules.Rule) string {
			switch {
			case r == nil:
				return "none"
			case r.Off:
				return r.ID + "/" + r.Folder + " (off)"
			}
			return r.ID + "/" + r.Folder
		}
		var changes []string
		for _, c := range m.Changes {
			changes = append(changes, fmt.Sprintf("%s > %s: %d", side(c.Old), side(c.New), c.Hits[MeasureGenuine]))
			if len(c.Examples[MeasureGenuine]) != 1 {
				t.Errorf("%s: examples %+v", name, c.Examples)
			}
		}
		if got := strings.Join(changes, ", "); got != x.changes || m.Same != (MeasureCounts{x.same}) || m.SameFolder != (MeasureCounts{x.sameFolder}) {
			t.Errorf("%s: same %v, same folder %v, changes %q", name, m.Same, m.SameFolder, got)
		}
	}
}

func TestMeasurePlaces(t *testing.T) {
	r := Rules{Source: measureSet(), FolderPaths: map[string]*jsonx.Object{"a": jsonx.NewObject().Set("spamWerbung", "INBOX/Müll")}}
	p, err := r.measurePlaces("a")
	if err != nil {
		t.Fatal(err)
	}
	for folder, want := range map[string]MeasureGroup{
		"INBOX": MeasureGenuine, "Lesen/Spamfrei": MeasureSpam, "Betrug": MeasureGenuine, "Müll": MeasureSpam, "Verdacht/x": MeasureSpam, "Verdachtsfrei": MeasureGenuine,
		"Spam": MeasureSpam, "spam/betrug/2025": MeasurePhishing, "INBOX.Spam.Betrug": MeasurePhishing, "[Google Mail]/Spam": MeasureSpam, "Junk E-Mail": MeasureSpam,
		"Papierkorb/Spam/Betrug": MeasureTrash, "INBOX.Trash": MeasureTrash, "Deleted Messages": MeasureTrash,
	} {
		if got := p.group(folder); got != want {
			t.Errorf("%s: %d, want %d", folder, got, want)
		}
	}
}
