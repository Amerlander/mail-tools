package sorter

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMovedSince(t *testing.T) {
	dir := t.TempDir()
	if got, err := MovedSince(dir, time.Now()); err != nil || len(got) != 0 {
		t.Fatalf("without a log: %v %v", got, err)
	}
	var b strings.Builder
	line := func(run, account, dest, rule string) {
		fmt.Fprintf(&b, `{"runId":%q,"account":%q,"source":"INBOX","dest":%q,"rule":%q,"messageId":"<x>","from":"a","subject":"%s"}`+"\n",
			run, account, dest, rule, strings.Repeat("x", 200))
	}
	for i := 0; i < 5000; i++ { // more than two blocks of old runs
		line("2026-05-01T10:00:00.000Z", "a", "Spam", "r")
	}
	line("2026-05-02T10:00:00.000Z", "a", "Spam", "r")
	line("2026-05-02T10:00:00.000Z", "a", "5 Lesen", "r")
	line("2026-05-02T10:00:00.000Z", "a", "Spam", "r")
	line("2026-05-02T10:00:01.000Z", "b", "Spam", "r")
	line("2026-05-02T10:00:01.000Z", "b", "INBOX", BackRule)
	if err := os.WriteFile(filepath.Join(dir, movesFile), []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, undoneFile), []byte(`{"account":"b","runId":"2026-05-02T10:00:01.000Z","at":"x","total":1,"restored":1}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := MovedSince(dir, time.Date(2026, 5, 2, 0, 0, 0, 0, time.UTC))
	if err != nil || len(got) != 2 {
		t.Fatalf("%v %v", got, err)
	}
	if a := got[0]; a.Account != "a" || a.Count != 3 || a.Dests["Spam"] != 2 || a.Dests["5 Lesen"] != 1 || a.Undone {
		t.Errorf("a: %+v", a)
	}
	if b := got[1]; b.Account != "b" || b.Count != 1 || !b.Undone {
		t.Errorf("b: %+v", b)
	}
	if got, _ := MovedSince(dir, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)); len(got) != 3 || got[0].Count != 5000 {
		t.Errorf("whole log: %d runs", len(got))
	}
}
