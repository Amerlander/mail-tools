package rules

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Which rules were there at a time, and when two say the same.
func TestEveryAt(t *testing.T) {
	h := newHome(t)
	conditions := func(at time.Time) map[string]string {
		t.Helper()
		rs, err := h.rules().EveryAt(at)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for _, r := range rs {
			out[r.ID] = r.Condition()
		}
		return out
	}
	const shop = "common/40-shop.json"
	h.edit(shop, `"rules": [`, `"rules": [{ "id": "twin", "folder": "geld", "when": { "from": "shop.example", "subject": "Rechnung" } }, `)
	h.git("commit", "-am", "soon after")
	h.edit(shop, `"when": { "from": "shop.example" }`, `"when": { "subject": "Rechnung", "from": "shop.example" }`)
	h.edit(CasesFile, `"Danke"`, `"Rechnung"`)
	h.edit(CasesFile, `"lesen"`, `"geld"`)
	t.Setenv("GIT_COMMITTER_DATE", time.Now().Add(48*time.Hour).Format(time.RFC3339))
	h.git("commit", "-am", "later")

	before, after := conditions(time.Now().AddDate(-1, 0, 0)), conditions(time.Now().Add(72*time.Hour))
	if before["twin"] == "" { // what came in the first hour counts as there from the beginning
		t.Errorf("the beginning: %q", before)
	}
	if before["shop"] == before["twin"] || before["shop"] == after["shop"] {
		t.Errorf("before the change: %q", before)
	}
	if after["shop"] == "" || after["shop"] != after["twin"] {
		t.Errorf("two that say the same: %q", after)
	}

	if err := os.RemoveAll(filepath.Join(h.dir, "rules", ".git")); err != nil {
		t.Fatal(err)
	}
	if rs, err := h.rules().EveryAt(time.Now()); rs != nil {
		t.Errorf("without versions: %d rules, %v", len(rs), err)
	}
}
