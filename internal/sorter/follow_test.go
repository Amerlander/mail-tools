package sorter

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

const (
	run1 = "2026-12-01T08:00:00.000Z"
	run2 = "2026-12-02T08:00:00.000Z"
	run3 = "2026-12-03T08:00:00.000Z"
)

// followLogs writes both logs by hand.
type followLogs struct {
	*testing.T
	dir string
}

func (l followLogs) add(file, line string) {
	l.Helper()
	f, err := os.OpenFile(filepath.Join(l.dir, file), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		l.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(line); err != nil {
		l.Fatal(err)
	}
}

func (l followLogs) moved(run, account, id, source, dest string) {
	l.Helper()
	l.add(movesFile, fmt.Sprintf(`{"runId":%q,"account":%q,"source":%q,"dest":%q,"rule":"r","messageId":%q}`+"\n", run, account, source, dest, id))
}

func (l followLogs) undone(run, at, rest string) {
	l.Helper()
	l.add(undoneFile, fmt.Sprintf(`{"account":"a","runId":%q,"at":%q,%s}`+"\n", run, at, rest))
}

// since: the steps from a place on in short, and the next place.
func (l followLogs) since(from *Places) ([]string, *Places) {
	l.Helper()
	s, err := StepsSince(l.dir, "a", from)
	if err != nil {
		l.Fatal(err)
	}
	var out []string
	for _, x := range s.List {
		what := x.Source + ">" + x.Dest
		if x.Undo {
			what = x.Dest + ">" + x.Source
		}
		if x.Inbox {
			what = x.Dest + ">INBOX"
		}
		out = append(out, x.MessageID+" "+what)
	}
	return out, &s.To
}

func (l followLogs) want(what string, got []string, want ...string) {
	l.Helper()
	if !slices.Equal(got, want) {
		l.Errorf("%s: %q, want %q", what, got, want)
	}
}

func TestStepsSince(t *testing.T) {
	l := followLogs{t, t.TempDir()}
	got, start := l.since(nil)
	l.want("no logs yet", got)
	if start.Changed(l.dir) {
		t.Error("changed without logs")
	}

	l.moved(run1, "a", "<1>", "INBOX", "Lesen")
	l.moved(run1, "b", "<1>", "INBOX", "Lesen") // another account
	l.moved(run1, "a", "", "INBOX", "Lesen")    // nobody could find it
	l.moved(run1, "a", "<2>", "Weg", "Lesen")
	if !start.Changed(l.dir) {
		t.Error("not changed")
	}
	got, first := l.since(start)
	l.want("the first run", got, "<1> INBOX>Lesen", "<2> Weg>Lesen")
	got, _ = l.since(nil)
	l.want("from an unknown place", got)

	// Undone after one run and before the next, and in that order
	l.undone(run1, "2026-12-01T09:00:00.000Z", `"total":2,"restored":2,"inbox":1,"mails":["<2>","<1>"],"toInbox":["<2>"]`)
	l.moved(run2, "a", "<1>", "INBOX", "Belege")
	got, second := l.since(first)
	l.want("undone and moved again", got, "<2> Lesen>INBOX", "<1> Lesen>INBOX", "<1> INBOX>Belege")
	if got, _ := l.since(second); len(got) != 0 || second.Changed(l.dir) {
		t.Errorf("nothing new: %q", got)
	}
	// Whoever knows neither the move nor that it was undone is not told of the way there. That back finds nothing to do.
	got, _ = l.since(start)
	l.want("undone before it was followed", got, "<2> Lesen>INBOX", "<1> Lesen>INBOX", "<1> INBOX>Belege")

	// A line that is still being written is left for the next time
	l.moved(run3, "a", "<3>", "INBOX", "Lesen")
	l.add(movesFile, `{"runId":"`+run3+`","account":"a","source":"INBOX",`)
	got, third := l.since(second)
	l.want("half a line", got, "<3> INBOX>Lesen")
	l.add(movesFile, `"dest":"Lesen","rule":"r","messageId":"<4>"}`+"\n")
	got, _ = l.since(third)
	l.want("the other half", got, "<4> INBOX>Lesen")
}

// An undo that broke off names what it took back, and the next attempt the rest.
func TestStepsOfABrokenUndo(t *testing.T) {
	l := followLogs{t, t.TempDir()}
	_, start := l.since(nil)
	for _, id := range []string{"<1>", "<2>", "<3>"} {
		l.moved(run1, "a", id, "INBOX", "Lesen")
	}
	_, moved := l.since(start)
	l.undone(run1, "2026-12-01T09:00:00.000Z", `"total":3,"restored":1,"mails":["<1>"],"partial":true`)
	got, part := l.since(moved)
	l.want("broken off", got, "<1> Lesen>INBOX")
	got, _ = l.since(start)
	l.want("not followed before", got, "<2> INBOX>Lesen", "<3> INBOX>Lesen", "<1> Lesen>INBOX")
	l.undone(run1, "2026-12-01T10:00:00.000Z", `"total":3,"restored":1,"mails":["<2>"]`)
	got, _ = l.since(part)
	l.want("the rest", got, "<2> Lesen>INBOX")
}

// Lines of earlier versions do not say which mails went back: all, if the numbers say so, else nobody knows.
func TestStepsOfAnOldUndo(t *testing.T) {
	l := followLogs{t, t.TempDir()}
	l.moved(run1, "a", "<1>", "INBOX", "Lesen")
	l.moved(run2, "a", "<2>", "INBOX", "Lesen")
	l.moved(run2, "a", "<3>", "INBOX", "Lesen")
	_, start := l.since(nil)
	l.undone(run1, "2026-12-01T09:00:00.000Z", `"total":1,"restored":1`)
	l.undone(run2, "2026-12-02T09:00:00.000Z", `"total":2,"restored":1`)
	got, _ := l.since(start)
	l.want("undone", got, "<1> Lesen>INBOX")
}

// Another log in the same place, or a shorter one, starts at its end, as if nothing were known.
func TestStepsOfAnotherLog(t *testing.T) {
	l := followLogs{t, t.TempDir()}
	l.moved(run1, "a", "<1>", "INBOX", "Lesen")
	_, at := l.since(nil)
	for _, id := range []string{"<7>", "<8>"} { // the first is as long as what was there
		os.Remove(filepath.Join(l.dir, movesFile))
		l.moved(run2, "a", id, "INBOX", "Lesen")
		l.moved(run2, "a", id, "INBOX", "Belege")
		got, to := l.since(at)
		l.want("another log", got)
		l.moved(run3, "a", id, "Belege", "Lesen")
		got, _ = l.since(to)
		l.want("from its end on", got, id+" Belege>Lesen")
	}
	os.Remove(filepath.Join(l.dir, movesFile))
	if got, to := l.since(at); len(got) != 0 || to.Moves.At != 0 {
		t.Errorf("no log any more: %q %+v", got, to)
	}
}
