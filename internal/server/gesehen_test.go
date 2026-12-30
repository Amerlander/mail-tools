package server

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Looking at the sorted mails marks what the overview had counted, not the moment of the click: a run that moves mails in between, or is still
// moving some, loses none and shows none twice.
func TestGesehen(t *testing.T) {
	h := uebersichtServer(t)
	os.MkdirAll(h.s.StateDir, 0o755)
	log := filepath.Join(h.s.StateDir, "moves.jsonl")
	nr := 0
	moved := func(run string, n int) {
		t.Helper()
		f, err := os.OpenFile(log, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		for range n {
			nr++
			fmt.Fprintf(f, `{"runId":%q,"account":"a","source":"INBOX","dest":"INBOX.5 Lesen","rule":"r","messageId":"<x>","from":"v","subject":"%d"}`+"\n", run, nr)
		}
	}
	id := func(d time.Duration) string {
		return tagesbeginn(time.Now()).Add(d).UTC().Format("2006-01-02T15:04:05.000Z")
	}
	press := func(upTo int64, code int) {
		t.Helper()
		if w := do(h, "POST", "/api/gesehen", fmt.Sprintf(`{"upTo":%d}`, upTo), true); w.Code != code {
			t.Fatalf("press: %d %s", w.Code, w.Body)
		}
	}
	list := func(from int64) (n int, l []laufMails) {
		t.Helper()
		w := do(h, "GET", fmt.Sprintf("/api/sorter/runs/mails?seit=%d", from), "", true)
		if err := json.Unmarshal(w.Body.Bytes(), &l); err != nil || w.Code != 200 {
			t.Fatalf("list: %d %s", w.Code, w.Body)
		}
		for _, x := range l {
			n += len(x.Mails)
		}
		return n, l
	}
	check := func(want int) uebersicht {
		t.Helper()
		u := holeUebersicht(t, h)
		n := 0
		for _, f := range u.Sorted.Folders {
			n += f.N
		}
		if l, _ := list(u.Sorted.From); u.Sorted.Count != want || n != want || l != want {
			t.Fatalf("count %d, by folder %d, list %d, want %d", u.Sorted.Count, n, l, want)
		}
		return u
	}

	if u := check(0); u.Sorted.SeenAt != "" {
		t.Errorf("never pressed: %+v", u.Sorted)
	}
	moved(id(-10*time.Hour), 7) // yesterday
	run := id(time.Minute)
	moved(run, 4)
	page := check(4) // only today, and looking at it moves nothing
	check(4)

	moved(run, 3) // the run goes on after the page was loaded, then the click
	press(page.Sorted.UpTo, 200)
	u := check(3)
	if u.Sorted.SeenAt == "" {
		t.Errorf("after the click: %+v", u.Sorted)
	}
	if _, l := list(u.Sorted.From); len(l) != 1 || l[0].Total != 7 || l[0].RunID != run || l[0].Mails[0].Subject != "14" || l[0].Mails[2].Subject != "12" {
		t.Errorf("list: %+v", l)
	}
	moved(run, 2)
	check(5)
	moved(id(2*time.Minute), 1)
	now := check(6)
	if l := hol[laufListe](t, h, "GET", "/api/laeufe", "", 200).Days[tageImDiagramm-1].Count; l != 10 {
		t.Errorf("the chart knows nothing of the mark: %d", l)
	}

	press(now.Sorted.UpTo, 200)
	check(0)
	press(page.Sorted.UpTo, 200) // an old page takes nothing back
	check(0)
	press(now.Sorted.UpTo+1, 400)
	press(3, 400)
	if w := do(h, "POST", "/api/gesehen", `{}`, true); w.Code != 400 {
		t.Errorf("without a place: %d", w.Code)
	}
	for _, q := range []string{"x", "3", "-1", ""} {
		if w := do(h, "GET", "/api/sorter/runs/mails?seit="+q, "", true); w.Code != 400 {
			t.Errorf("seit=%s: %d", q, w.Code)
		}
	}

	moved(id(3*time.Minute), 5)
	check(5)
	os.WriteFile(filepath.Join(h.s.StateDir, "undone.jsonl"), []byte(fmt.Sprintf(`{"account":"a","runId":%q}`+"\n", id(3*time.Minute))), 0o644)
	check(0)

	// Days later the mark still holds
	if v, err := h.s.uebersicht(time.Now().AddDate(0, 0, 40)); err != nil || v.Sorted.Count != 0 {
		t.Errorf("forty days later: %+v %v", v, err)
	}
	moved(id(4*time.Minute), 2)
	if v, err := h.s.uebersicht(time.Now().AddDate(0, 0, 40)); err != nil || v.Sorted.Count != 2 {
		t.Errorf("forty days later: %+v %v", v, err)
	}

	// A mark nobody can read, or one that does not fit the log: the day counts, and the button works again
	for _, x := range []string{"{", `{"upTo":99999999,"at":"2026-01-01T00:00:00.000Z"}`} {
		os.WriteFile(h.s.GesehenFile, []byte(x), 0o644)
		u := check(12) // of today, without the undone run
		if u.Sorted.SeenAt != "" {
			t.Errorf("%s: %+v", x, u.Sorted)
		}
		press(u.Sorted.UpTo, 200)
		check(0)
	}
	if b, _ := os.ReadFile(h.s.GesehenFile); !strings.Contains(string(b), `"upTo"`) {
		t.Errorf("file: %s", b)
	}
}
