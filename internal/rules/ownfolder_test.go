package rules

import (
	"errors"
	"testing"
)

// A rule and the folder it needs come with one version and go with one, unless another rule needs the folder by then.
func TestOwnWithFolder(t *testing.T) {
	t.Parallel()
	h := newSupplied(t)
	folders, versions := h.read(FoldersFile), len(h.history().Versions)
	o := own("", "buero@muster.example")
	o.New = &FolderEdit{Name: "Kunden/Muster", Icon: "ordner", Color: "blau", Group: "bestellungen"}

	plan := must(h.rules().PlanOwn("", o))
	if f := plan.Folder; f == nil || f.Key != "kundenMuster" || f.Name != "Kunden / Muster" || f.Do != NewFolder || h.read(FoldersFile) != folders {
		t.Fatalf("planned: %+v", plan)
	}
	if r := must(must(h.rules().WithFolder(plan)).OwnVersion(plan.After)); r.FolderName() != "Kunden / Muster" {
		t.Errorf("the rule before it is saved: %s", r.FolderName())
	}

	rule, done, err := h.rules().CreateOwn(o)
	if err != nil || rule.Folder != "kundenMuster" || h.goes("buero@muster.example") != "kundenMuster" {
		t.Fatalf("%v %+v", err, rule)
	}
	if n := len(h.history().Versions); n != versions+1 {
		t.Errorf("%d versions instead of one", n-versions)
	}
	if got := h.changes(0); got != "rule neu eigene:buero-muster-example, folder neu Kunden / Muster, group geändert Bestellungen und Rechnungen" {
		t.Errorf("history: %s", got)
	}
	if err := h.rules().ApplyOwn(plan); !errors.Is(err, ErrFolderThere) {
		t.Errorf("the same folder again: %v", err)
	}
	made := func(except string) (there, used bool) {
		t.Helper()
		return must(h.rules().MadeFolders())(*done.Folder, except)
	}
	if there, used := made(rule.ID); !there || used {
		t.Errorf("after saving: %v %v", there, used)
	}

	// The second rule of the chain only applies in it, and needs it all the same
	chain := must(h.rules().SaveOwn("", OwnRule{Folder: "rechnungen", In: "Kunden/Muster", Conditions: []Condition{{Field: "subject", Value: "Rechnung"}}}))
	if _, used := made(rule.ID); !used {
		t.Error("the rule in the folder does not count")
	}
	if err := h.rules().ApplyOwn(done.Back()); !errors.Is(err, ErrFolderUsed) || h.goes("buero@muster.example") != "kundenMuster" {
		t.Errorf("taken back under the second rule: %v", err)
	}
	if err := h.rules().DeleteOwn(chain.ID); err != nil {
		t.Fatal(err)
	}
	if err := h.rules().DropFolder("kundenMuster"); !errors.Is(err, ErrFolderUsed) {
		t.Errorf("the folder without its rule: %v", err)
	}
	if err := h.rules().ApplyOwn(done.Back()); err != nil || h.read(FoldersFile) != folders || len(must(h.rules().AllOwn())) != 0 {
		t.Errorf("taken back: %v", err)
	}
	if there, _ := made(""); there {
		t.Error("the folder is still there")
	}
}

// A change of a rule can bring its folder as well. What the user made of the folder since is theirs.
func TestOwnChangeWithFolder(t *testing.T) {
	t.Parallel()
	h := newSupplied(t)
	folders := h.read(FoldersFile)
	rule := must(h.rules().SaveOwn("", own("lesen", "buero@muster.example")))
	o := own("", "buero@muster.example")
	o.New = &FolderEdit{Name: "Muster", Icon: "ordner", Color: "blau", Group: "bestellungen"}
	plan := must(h.rules().PlanOwn(rule.ID, o))
	if err := h.rules().ApplyOwn(plan); err != nil || h.goes("buero@muster.example") != "muster" {
		t.Fatalf("%v %s", err, h.goes("buero@muster.example"))
	}
	if err := h.rules().ApplyOwn(plan.Back()); err != nil || h.goes("buero@muster.example") != "lesen" || h.read(FoldersFile) != folders {
		t.Errorf("taken back: %v", err)
	}
	if err := h.rules().ApplyOwn(plan); err != nil {
		t.Fatal(err)
	}
	must(h.rules().ApplyFolder(FolderEdit{Do: ChangeFolder, Key: "muster", Name: "Muster GmbH", Icon: "projekt", Color: "blau"}, ""))
	if there, _ := must(h.rules().MadeFolders())(*plan.Folder, rule.ID); there {
		t.Error("renamed by the user, and still what the agent made")
	}

	// Nothing is saved if either of the two cannot be
	version := h.titles()
	for name, x := range map[string]OwnRule{
		"no group":     {New: &FolderEdit{Name: "Neu", Icon: "ordner", Color: "blau"}, Conditions: []Condition{{Field: "subject", Value: "Neu"}}},
		"there":        {New: &FolderEdit{Name: "muster gmbh", Icon: "ordner", Color: "blau", Group: "geld"}, Conditions: []Condition{{Field: "subject", Value: "Neu"}}},
		"no condition": {New: &FolderEdit{Name: "Neu", Icon: "ordner", Color: "blau", Group: "geld"}},
	} {
		if _, _, err := h.rules().CreateOwn(x); err == nil || h.titles() != version {
			t.Errorf("%s: %v", name, err)
		}
	}
}
