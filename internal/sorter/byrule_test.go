package sorter

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSortedMailsOfChains(t *testing.T) {
	dir := t.TempDir()
	log := `{"runId":"1","account":"a","source":"INBOX","dest":"Rechnungen","rule":"bills","messageId":"<one>","via":[{"folder":"Muster","rule":"muster"}]}
{"runId":"1","account":"a","source":"INBOX","dest":"Muster","rule":"muster","messageId":"<two>"}
{"runId":"1","account":"a","source":"INBOX","dest":"Lesen","rule":"news","messageId":"<dragged>"}
{"runId":"2","account":"a","source":"Muster","dest":"Rechnungen","rule":"bills","messageId":"<two>","onward":true}
{"runId":"2","account":"a","source":"Muster","dest":"Rechnungen","rule":"bills","messageId":"<dragged>","onward":true}
`
	if err := os.WriteFile(filepath.Join(dir, movesFile), []byte(log), 0o644); err != nil {
		t.Fatal(err)
	}
	mails, _, err := SortedMails(dir)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, m := range mails {
		got = append(got, fmt.Sprint(m.RunID, " ", m.Rule, " ", m.MessageID, " ", m.Dest, " ", m.Passed))
	}
	want := []string{"1 muster <one> Rechnungen true", "1 bills <one> Rechnungen false", "1 muster <two> Rechnungen true", "2 bills <two> Rechnungen false",
		"2 bills <dragged> Rechnungen false"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	// Asked for one mail, each folder on the way is a move
	for id, want := range map[string]string{"<one>": "1 muster Muster, 1 bills Rechnungen, ", "<two>": "1 muster Muster, 2 bills Rechnungen, "} {
		moves, err := MovesOf(dir, "a", id)
		got := ""
		for _, m := range moves {
			got += m.RunID + " " + m.Rule + " " + m.Dest + ", "
		}
		if err != nil || got != want {
			t.Errorf("moves of %s: %q instead of %q, %v", id, got, want, err)
		}
	}
}

func TestSortedMails(t *testing.T) {
	dir := t.TempDir()
	if mails, since, err := SortedMails(dir); err != nil || len(mails) != 0 || since != "" {
		t.Fatalf("without a log: %v %q %v", mails, since, err)
	}
	var b strings.Builder
	line := func(run, account, dest, rule, id string) {
		fmt.Fprintf(&b, `{"runId":%q,"account":%q,"source":"INBOX","dest":%q,"rule":%q,"messageId":%s,"from":"a","subject":"s"}`+"\n", run, account, dest, rule, id)
	}
	line("1", "a", "Spam", "undone", `"<undone>"`)
	line("2", "a", "Lesen", "news", `"<stays>"`)
	line("2", "a", "Lesen", "news", `"<again>"`)
	line("2", "a", "Lesen", "news", `"<back>"`)
	line("2", "a", "Lesen", "news", `"<inbox>"`)
	line("2", "a", "Lesen", "news", `"<hand>"`)
	line("2", "a", "Lesen", "news", `"<twice>"`)
	line("2", "a", "Lesen", "news", `"<twice>"`) // two copies in one run
	line("2", "a", "Lesen", "news", `null`)
	line("2", "b", "Lesen", "news", `"<again>"`) // the same mail in another account
	line("3", "a", "Lesen", "news", `null`)
	line("3", "a", "Geld", "money", `"<again>"`)
	line("3", "a", "INBOX", BackRule, `"<back>"`)
	line("3", "a", "INBOX", "eigene:x", `"<inbox>"`)
	line("4", "a", "Geld", ManualRule, `"<hand>"`)
	line("5", "a", "Geld", "money", `"<stays>"`) // sorted again, but that run was undone
	b.WriteString(`{"runId":"6","acc`)
	if err := os.WriteFile(filepath.Join(dir, movesFile), []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, undoneFile), []byte(`{"account":"a","runId":"1"}`+"\n"+`{"account":"a","runId":"5"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mails, since, err := SortedMails(dir)
	if err != nil || since != "1" {
		t.Fatalf("%q %v", since, err)
	}
	var got []string
	for _, m := range mails {
		s := m.RunID + m.Account + " " + m.Rule + " " + m.MessageID
		if m.ByHand != nil {
			s += " -> " + m.ByHand.Dest
		}
		got = append(got, s)
	}
	want := []string{"2a news <stays>", "2a news <hand> -> Geld", "2a news <twice>", "2a news <twice>", "2a news ", "2b news <again>", "3a news ", "3a money <again>"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	// The same log, asked for one mail
	for id, want := range map[string]string{"<stays>": "2 news Lesen, ", "HAND": "2 news Lesen, 4 von-hand Geld, ", "<twice>": "2 news Lesen, ", "<undone>": "", "<other>": "", "": ""} {
		moves, err := MovesOf(dir, "a", id)
		got := ""
		for _, m := range moves {
			got += m.RunID + " " + m.Rule + " " + m.Dest + ", "
		}
		if err != nil || got != want {
			t.Errorf("moves of %s: %q instead of %q, %v", id, got, want, err)
		}
	}
}
