package server

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"mail-tools/internal/sorter"
)

// Hiding senders from „Braucht dich“ (hidden-senders.json).

// absenderServer: one account whose last run left 7 frequent senders, s0@x.example with the most mails.
func absenderServer(t *testing.T) *Server {
	t.Helper()
	h := uebersichtServer(t)
	name := konto(t, h, testPostfach(t).Port)
	l := LaufSort{Account: name, Unmatched: 100}
	for i := range 7 {
		l.Senders = append(l.Senders, LaufAbsender{Address: fmt.Sprintf("s%d@x.example", i), Name: fmt.Sprintf("Sender %d", i), N: 20 - i})
	}
	h.s.laufMerken(Lauf{ID: "a", At: isoNow(), Trigger: VonTray, Status: "done", Sort: []LaufSort{l}})
	return h
}

func setzeAbsender(t *testing.T, h *Server, was, body string, code int) string {
	t.Helper()
	w := do(h, "POST", "/api/absender/"+was, body, true)
	if w.Code != code {
		t.Fatalf("%s %s: %d %s", was, body, w.Code, w.Body)
	}
	return w.Body.String()
}

func gemeldet(u uebersicht) string {
	var out []string
	for _, a := range u.Senders {
		out = append(out, strings.TrimSuffix(a.Address, "@x.example"))
	}
	return strings.Join(out, " ")
}

func TestAbsenderAusblenden(t *testing.T) {
	h := absenderServer(t)
	if u := holeUebersicht(t, h); gemeldet(u) != "s0 s1 s2 s3 s4 s5 s6" || u.Hidden == nil || len(u.Hidden) != 0 {
		t.Fatalf("before: %s %+v", gemeldet(u), u.Hidden)
	}

	// Hidden whatever the case; twice is once
	setzeAbsender(t, h, "ausblenden", `{"address":" S0@X.example ","name":"Sender 0"}`, 200)
	setzeAbsender(t, h, "ausblenden", `{"address":"s0@x.example","name":"Sender 0"}`, 200)
	setzeAbsender(t, h, "ausblenden", `{"address":"s2@x.example"}`, 200)
	u := holeUebersicht(t, h)
	if gemeldet(u) != "s1 s3 s4 s5 s6" {
		t.Errorf("hidden: %s", gemeldet(u))
	}
	if len(u.Hidden) != 2 || u.Hidden[0].Address != "s2@x.example" || u.Hidden[1].Address != "s0@x.example" || u.Hidden[1].Name != "Sender 0" || u.Hidden[1].At == "" {
		t.Errorf("list of the hidden: %+v", u.Hidden)
	}
	if len(u.Runs) != 1 || u.Runs[0].Sort[0].Unmatched != 100 {
		t.Errorf("the run changed: %+v", u.Runs)
	}
	if l := h.s.laeufeListe(); len(l[0].Sort[0].Senders) != 7 {
		t.Errorf("the recorded senders changed: %+v", l[0].Sort[0].Senders)
	}

	// Taken back, it is there again at once, without a new run
	setzeAbsender(t, h, "melden", `{"address":"S0@x.example"}`, 200)
	if u = holeUebersicht(t, h); gemeldet(u) != "s0 s1 s3 s4 s5 s6" || len(u.Hidden) != 1 {
		t.Errorf("taken back: %s %+v", gemeldet(u), u.Hidden)
	}
	setzeAbsender(t, h, "melden", `{"address":"s2@x.example"}`, 200)
	if u = holeUebersicht(t, h); gemeldet(u) != "s0 s1 s2 s3 s4 s5 s6" || len(u.Hidden) != 0 {
		t.Errorf("all taken back: %s %+v", gemeldet(u), u.Hidden)
	}
	setzeAbsender(t, h, "ausblenden", `{"address":"s1@x.example"}`, 200) // the file with an empty list is fine
	setzeAbsender(t, h, "ausblenden", `{"address":" "}`, 400)
}

func TestAusgeblendetUnlesbar(t *testing.T) {
	h := absenderServer(t)
	for _, inhalt := range []string{`{"senders":[{"address":"s0@x.exa`, "", `[]`, `{}`} {
		if err := os.WriteFile(h.s.AusgeblendetFile, []byte(inhalt), 0o644); err != nil {
			t.Fatal(err)
		}
		if u := holeUebersicht(t, h); gemeldet(u) != "s0 s1 s2 s3 s4 s5 s6" || len(u.Hidden) != 0 {
			t.Errorf("%q: %s %+v", inhalt, gemeldet(u), u.Hidden)
		}
		for _, was := range []string{"ausblenden", "melden"} {
			if got := setzeAbsender(t, h, was, `{"address":"s1@x.example"}`, 500); !strings.Contains(got, "hidden-senders.json") {
				t.Errorf("%q: %s", inhalt, got)
			}
		}
		if b, _ := os.ReadFile(h.s.AusgeblendetFile); string(b) != inhalt {
			t.Errorf("%q was overwritten: %s", inhalt, b)
		}
	}
}

func TestLaufMerktSichMehrAbsender(t *testing.T) {
	p := &sorter.Plan{}
	for i := range absenderMax + 5 {
		for range absenderAb {
			p.Unmatched = append(p.Unmatched, sorter.Mail{From: fmt.Sprintf("s%d@x.example", i)})
		}
	}
	if l := laufSort("k", p); len(l.Senders) != 50 {
		t.Errorf("%d senders", len(l.Senders))
	}
}

// The same sender in two accounts is one, and one whose mails were set aside is asked about once: whether it is genuine comes first.
func TestAbsenderNurEinmal(t *testing.T) {
	h := uebersichtServer(t)
	a := konto(t, h, testPostfach(t).Port)
	konten, err := h.s.Accounts.List()
	if err != nil {
		t.Fatal(err)
	}
	b := konten[0]
	b.Name, b.Display = "zweites", "Zweites"
	konten = append(konten, b)
	laeufe := []Lauf{{Sort: []LaufSort{
		{Account: a, Senders: []LaufAbsender{{Address: "x@x.example", N: 6}, {Address: "y@x.example", N: 7}, {Address: "z@x.example", N: 5}}},
		{Account: "zweites", Senders: []LaufAbsender{{Address: "X@x.example", N: 5}}},
	}}}
	got := absenderOhneRegeln(konten, laeufe, func(_ string, s LaufAbsender) bool { return s.Address == "z@x.example" })
	if len(got) != 2 || got[0].Address != "x@x.example" || got[0].N != 11 || !slices.Equal(got[0].Accounts, []string{a, "zweites"}) || got[1].N != 7 {
		t.Errorf("one row for each sender: %+v", got)
	}

	h.s.laufMerken(Lauf{ID: "a", At: isoNow(), Trigger: VonTray, Status: "done", Sort: []LaufSort{{Account: a, Senders: laeufe[0].Sort[0].Senders}}})
	os.MkdirAll(h.s.StateDir, 0o755)
	var moves strings.Builder
	for i, m := range [][2]string{{"y@x.example", sorter.UnconfirmedRule}, {"neu@x.example", sorter.UnconfirmedRule}, {"falsch@x.example", sorter.FailedRule}, {"neuer@x.example", sorter.UnconfirmedRule}} {
		fmt.Fprintf(&moves, `{"runId":%q,"account":%q,"source":"INBOX","dest":"Unbestätigt","rule":%q,"messageId":"<%d>","from":%q,"subject":"s"}`+"\n", isoNow(), a, m[1], i, m[0])
	}
	if err := os.WriteFile(filepath.Join(h.s.StateDir, "moves.jsonl"), []byte(moves.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	u := holeUebersicht(t, h)
	var neu []string
	for _, x := range u.Aside.Senders {
		neu = append(neu, strings.TrimSuffix(x.Address, "@x.example"))
	}
	if gemeldet(u) != "x z" || strings.Join(neu, " ") != "falsch neuer neu y" {
		t.Errorf("without a rule: %s; new: %v", gemeldet(u), neu)
	}
}
