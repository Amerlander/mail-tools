package rules

import (
	"os"
	"strings"
	"testing"
	"testing/fstest"
)

// Beginning with the supplied rules again takes back what became of them and keeps everything the user added.
func TestDraftSupplied(t *testing.T) {
	t.Parallel()
	h := newHome(t)
	d := h.draft()
	d.kurse() // a folder of the user's, and a rule of theirs in a supplied file
	d.change(shop, `"from": "shop.example"`, `"from": "laden.example"`)
	d.change(CasesFile, `[`, `[ { "from": "kurse@hof.example", "subject": "Kurs", "expect": "kurse" },`)
	d.change(CasesFile, `a@shop.example`, `a@laden.example`)
	os.WriteFile(d.dir+"/common/85-hof.json", []byte(`{ "$schema": "../rules.schema.json", "rules": [{ "id": "hof", "folder": "kurse", "when": { "from": "post@hof.example" } }] }`), 0o644)
	if _, err := d.take(); err != nil {
		t.Fatal(err)
	}
	h.write(OwnFileName, `{ "rules": [{ "id": "eigene:oma", "folder": "lesen", "when": { "from": "oma@example.org" } }] }`)

	// A newer Mail-Tools, with one rule more
	set := h.set.(fstest.MapFS)
	set["common/41-neu.json"] = &fstest.MapFile{Data: []byte("{\n  \"$schema\": \"../rules.schema.json\",\n  \"rules\": [{ \"id\": \"neu\", \"folder\": \"lesen\", \"when\": { \"from\": \"neu.example\" } }]\n}\n")}

	src := h.rules()
	if !src.BeganSupplied() {
		t.Fatal("the folder began with the supplied rules")
	}
	from, err := src.ForDraftSupplied()
	if err != nil {
		t.Fatal(err)
	}
	if s := string(from.Files[shop]); !strings.Contains(s, `"shop.example"`) || strings.Contains(s, "laden.example") || !strings.Contains(s, `"kurse"`) {
		t.Errorf("the supplied file: %s", s)
	}
	if s := string(from.Files[FoldersFile]); !strings.Contains(s, `"Kurse"`) {
		t.Errorf("the user's folder is gone: %s", s)
	}
	if from.Files["common/85-hof.json"] == nil || from.Files["common/41-neu.json"] == nil || !strings.Contains(string(from.Files[OwnFileName]), "eigene:oma") {
		t.Errorf("files: %v", from.Files)
	}
	if s := string(from.Files[CasesFile]); !strings.Contains(s, "kurse@hof.example") || !strings.Contains(s, "a@shop.example") {
		t.Errorf("cases: %s", s)
	}
	if from.Files[GuideFile] == nil || from.Base == "" {
		t.Error("not a whole draft")
	}
}

// Without changes it is the draft everybody begins with.
func TestDraftSuppliedUnchanged(t *testing.T) {
	t.Parallel()
	h := newHome(t)
	from, err := h.rules().ForDraftSupplied()
	if err != nil {
		t.Fatal(err)
	}
	usual, _ := h.rules().ForDraft()
	for n, b := range usual.Files {
		if string(b) != string(from.Files[n]) {
			t.Errorf("%s differs:\n%s\n%s", n, b, from.Files[n])
		}
	}
}
