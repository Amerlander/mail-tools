package sorter

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMovesFrom(t *testing.T) {
	dir := t.TempDir()
	day := time.Date(2026, 5, 2, 0, 0, 0, 0, time.UTC)
	if m, err := MovesFrom(dir, 0); err != nil || m.End != 0 || len(m.Runs) != 0 {
		t.Fatalf("without a log: %+v %v", m, err)
	}
	if from, err := PlaceOfDay(dir, day); err != nil || from != 0 {
		t.Fatalf("without a log: %d %v", from, err)
	}
	if err := CheckPlace(dir, 5); !errors.Is(err, ErrNoSuchPlace) {
		t.Errorf("without a log: %v", err)
	}
	log := filepath.Join(dir, movesFile)
	add := func(s string) {
		t.Helper()
		f, err := os.OpenFile(log, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if _, err := f.WriteString(s); err != nil {
			t.Fatal(err)
		}
	}
	line := func(run, account, rule, subject string) string {
		return fmt.Sprintf(`{"runId":%q,"account":%q,"source":"INBOX","dest":"Spam","rule":%q,"messageId":"<x>","from":"ä","subject":%q}`+"\n", run, account, rule, subject)
	}
	subjects := func(m *NewMoves) string {
		var out []string
		for _, r := range m.Runs {
			for _, x := range r.Mails {
				out = append(out, r.Account+x.Subject)
			}
		}
		return strings.Join(out, " ")
	}
	from := func(at int64) *NewMoves {
		t.Helper()
		m, err := MovesFrom(dir, at)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}

	add(strings.Repeat(line("2026-05-01T10:00:00.000Z", "a", "r", strings.Repeat("ü", 100)), 3000)) // more than two blocks
	if at, _ := PlaceOfDay(dir, day); at != from(0).End {
		t.Errorf("no run that day: %d, log ends at %d", at, from(0).End)
	}
	const run = "2026-05-02T10:00:00.000Z"
	add(line(run, "a", "r", "1") + line(run, "a", "r", "2"))
	at, err := PlaceOfDay(dir, day)
	if err != nil {
		t.Fatal(err)
	}
	seen := from(at)
	if got := subjects(seen); got != "a1 a2" {
		t.Fatalf("that day: %s", got)
	}

	// The same run goes on, in the middle of a line at first: nothing is lost and nothing comes twice
	next := line(run, "a", "r", "3")
	add(next[:40])
	half := from(seen.End)
	if len(half.Runs) != 0 || half.End != seen.End {
		t.Errorf("half a line: %+v", half)
	}
	add(next[40:] + line(run, "a", BackRule, "back") + line("2026-05-02T09:00:00.000Z", "b", "r", "4"))
	if got := subjects(from(half.End)); got != "a3 b4" {
		t.Errorf("after it: %s", got)
	}

	// An undone run does not count, on neither side of the place
	if err := os.WriteFile(filepath.Join(dir, undoneFile), []byte(`{"account":"a","runId":"`+run+`"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := subjects(from(seen.End)); got != "b4" {
		t.Errorf("undone: %s", got)
	}

	end := from(at).End
	for _, x := range []int64{0, at, seen.End, end} {
		if err := CheckPlace(dir, x); err != nil {
			t.Errorf("%d: %v", x, err)
		}
	}
	for _, x := range []int64{-1, 1, at + 3, end + 1} {
		if _, err := MovesFrom(dir, x); !errors.Is(err, ErrNoSuchPlace) || !errors.Is(CheckPlace(dir, x), ErrNoSuchPlace) {
			t.Errorf("%d: %v", x, err)
		}
	}
}
