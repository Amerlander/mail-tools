package backup

import "testing"

func TestFolderCounts(t *testing.T) {
	e := newResort(t)
	if c, err := FolderCounts(e.dataDir, "konto", nil); err != nil || len(c) != 0 {
		t.Errorf("without an index: %v %v", c, err)
	}
	index := open(t, IndexFileFor(e.dataDir, "konto"), e.root)
	for id, box := range map[string]string{"a": "INBOX", "b": "INBOX", "c": "Lesen/Kurse"} {
		if err := index.Add(id+"@t", e.lege(t, box, id, gh(id+"@t"))); err != nil {
			t.Fatal(err)
		}
	}
	c, err := FolderCounts(e.dataDir, "konto", nil)
	if err != nil {
		t.Fatal(err)
	}
	if in, _ := CountIn(c, "INBOX"); in.N != 2 {
		t.Errorf("inbox: %v", c)
	}
	if n, ok := CountIn(c, "Lesen/Kurse"); !ok || n != (FolderCount{"Lesen/Kurse", 1}) {
		t.Errorf("below: %v", c)
	}
	weg, err := Elsewhere(e.dataDir, "konto", "INBOX", []string{"<a@t>", "<c@t>", "<fehlt@t>"})
	if err != nil || len(weg) != 1 || !weg["<c@t>"] {
		t.Errorf("elsewhere: %v %v", weg, err)
	}
}
