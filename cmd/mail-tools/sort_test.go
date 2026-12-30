package main

import (
	"bufio"
	"strings"
	"testing"

	"mail-tools/internal/sorter"
)

// A re-sort (sort --source --apply) shows targets and examples and moves only after "j".
func TestBestaetigen(t *testing.T) {
	p := &sorter.Plan{Moved: 2, NoID: 1, Sources: []sorter.Source{{Source: "5 Lesen", Items: []sorter.Item{
		{Dest: "INBOX", From: "Erika Muster <erika@muster.example>", Subject: "Treffen"},
		{Dest: "Spam/Werbung", From: "Ratgeber <info@werbung.example>", Subject: "Angebot"},
	}}}}
	for in, want := range map[string]bool{"j\r\n": true, "J\n": true, "n\n": false, "\n": false, "": false} {
		var out strings.Builder
		if got := bestaetigen(&out, bufio.NewReader(strings.NewReader(in)), p); got != want {
			t.Errorf("%q: %v", in, got)
		}
		for _, s := range []string{`Aus "5 Lesen": 2 Mails`, "1  -> INBOX", "Erika Muster <erika@muster.example> | Treffen", "1  -> Spam/Werbung", "zu machen): 1", "2 Mails verschieben? (j/n)"} {
			if !strings.Contains(out.String(), s) {
				t.Errorf("output lacks %q:\n%s", s, out.String())
			}
		}
	}
	var out strings.Builder
	if bestaetigen(&out, bufio.NewReader(strings.NewReader("j\n")), &sorter.Plan{}) || strings.Contains(out.String(), "verschieben?") {
		t.Error("asks although nothing would move")
	}
}
