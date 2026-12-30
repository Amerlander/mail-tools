package server

import (
	"testing"

	mailtools "mail-tools"
	"mail-tools/internal/rules"
)

// The two sides of a conflict differ where one of them only suggests: the page would otherwise say that they read the same.
func TestRegelSeiteSuggests(t *testing.T) {
	list, err := rules.Locate(t.TempDir(), mailtools.Rules, mailtools.UI).LoadAll("")
	if err != nil || len(list) == 0 {
		t.Fatal(len(list), err)
	}
	r := *list[0]
	for _, suggest := range []bool{true, false} {
		r.Suggest = suggest
		if s := regelSeite(&r); s.Suggest != suggest {
			t.Errorf("suggest %v: the side says %v", suggest, s.Suggest)
		}
	}
}
