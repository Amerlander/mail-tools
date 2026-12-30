package rules

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Changes by hand go into the files of the draft and nowhere else, all of them or none.
func TestDraftEdit(t *testing.T) {
	t.Parallel()
	h := newHome(t)
	d := h.draft()
	d.kurse()
	d.change(CasesFile, "[", `[{ "from": "kurse@hof.example", "subject": "Drehkurs", "expect": "kurse" },`)
	before := h.rules().Sum()

	if _, err := d.try().EditFolder(d.dir, FolderEdit{Do: ChangeFolder, Key: "kurse", Name: "Werkstatt", Icon: "buch", Color: "blau"}); err != nil {
		t.Fatal(err)
	}
	if x := d.try(); x.FolderName("kurse") != "Werkstatt" || x.Problems != nil {
		t.Errorf("renamed: %s %v", x.FolderName("kurse"), x.Problems)
	}
	var wrong *InputError
	if _, err := d.try().EditFolder(d.dir, FolderEdit{Do: ChangeFolder, Key: "kurse", Name: " / ", Icon: "buch", Color: "blau"}); !errors.As(err, &wrong) || wrong.Field != "name" {
		t.Errorf("no name: %v", err)
	}

	// The case of the rule goes with it, the folder stays
	if _, err := d.try().EditRule(d.dir, RuleEdit{Do: DeleteRule, At: shop, ID: "kurse"}); err != nil {
		t.Fatal(err)
	}
	if x := d.try(); x.Problems != nil || len(x.Failed) != 0 || listed(x.Changes) != "Ordner Werkstatt neu" {
		t.Errorf("rule taken out: %v %v %s", x.Problems, x.Failed, listed(x.Changes))
	}
	d.change(shop, `"shop.example" } }`, `"shop.example" } }`+strings.TrimSuffix(kurseRule, "]"))
	if p, err := d.try().EditFolder(d.dir, FolderEdit{Do: DeleteFolder, Key: "kurse"}); err != nil || len(p.Affected) != 1 {
		t.Fatalf("%v %v", p.Affected, err)
	}
	if x := d.try(); x.Problems != nil || len(x.Changes) != 0 {
		t.Errorf("folder taken out: %v %s", x.Problems, listed(x.Changes))
	}
	if h.rules().Sum() != before {
		t.Error("the rules that apply were touched")
	}

	os.WriteFile(filepath.Join(d.dir, FoldersFile), []byte("{"), 0o644)
	if _, err := d.try().EditRule(d.dir, RuleEdit{Do: DeleteRule, At: shop, ID: "shop"}); err == nil {
		t.Error("changed a draft that does not load")
	}
}
