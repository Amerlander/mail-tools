package rules

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
)

// answersOf counts what is known by now: how many conditions said something about how many mails.
func answersOf(t *testing.T) (said int) {
	t.Helper()
	x := newCaseCheck()
	x.mu.Lock()
	defer x.mu.Unlock()
	for _, a := range x.conds {
		for _, k := range a.known {
			for ; k != 0; k &= k - 1 {
				said++
			}
		}
	}
	return said
}

// The answers that are kept never hide a change: a rule, a list, a kind of mail or a case that is another one is asked anew, and nothing else is.
func TestCaseAnswers(t *testing.T) {
	answersMu.Lock()
	answers = nil
	answersMu.Unlock()
	folders, err := os.ReadFile("../../rules/folders.json")
	if err != nil {
		t.Fatal(err)
	}
	set := func(rules, kind, cases string) fstest.MapFS {
		return fstest.MapFS{
			"folders.json":      {Data: folders},
			"kinds.json":        {Data: []byte(`{ "kinds": [{ "key": "art", "name": "eine Art", "when": { "subject": "` + kind + `" } }] }`)},
			"common/10-x.json":  {Data: []byte(rules)},
			CasesFile:           {Data: []byte(cases)},
			"accounts/k/1.json": {Data: []byte(`{ "rules": [] }`)},
		}
	}
	const (
		one   = `{ "lists": { "l": { "patterns": ["%s"] } }, "rules": [{ "id": "1", "folder": "lesen", "when": { "from": "@l" } }, { "id": "2", "folder": "geld", "when": { "kind": "art" } }] }`
		cases = `[{ "from": "x@eins.example", "subject": "Hallo", "expect": "lesen" }, { "from": "x@zwei.example", "subject": "Rechnung", "expect": "geld" }]`
	)
	for i, x := range []struct {
		what   string
		files  fstest.MapFS
		failed string // sender -> rule
		asked  int    // questions that were new
	}{
		{"at first", set(fmt.Sprintf(one, "eins"), "Rechnung", cases), "", 3},
		{"the same again", set(fmt.Sprintf(one, "eins"), "Rechnung", cases), "", 0},
		{"another list", set(fmt.Sprintf(one, "zwei"), "Rechnung", cases), "x@eins.example:- x@zwei.example:1", 3},
		{"another kind", set(fmt.Sprintf(one, "eins"), "Hallo", cases), "x@zwei.example:-", 1},
		{"as at first", set(fmt.Sprintf(one, "eins"), "Rechnung", cases), "", 0},
		{"only another folder expected", set(fmt.Sprintf(one, "eins"), "Rechnung", strings.Replace(cases, `"lesen"`, `"geld"`, 1)), "x@eins.example:1", 0},
		{"another subject", set(fmt.Sprintf(one, "eins"), "Rechnung", strings.Replace(cases, "Rechnung", "Mahnung", 1)), "x@zwei.example:-", 2},
		{"an expression", set(`{ "rules": [{ "id": "1", "folder": "lesen", "when": { "subject": "/Rech/i" } }] }`, "Rechnung", cases), "x@eins.example:- x@zwei.example:1", 2},
		{"a text that looks like it", set(`{ "rules": [{ "id": "1", "folder": "lesen", "when": { "subject": { "text": "/Rech/i" } } }] }`, "Rechnung", cases), "x@eins.example:- x@zwei.example:-", 2},
	} {
		before := answersOf(t)
		r := Inspect(x.files, nil, nil)
		if r.Problems != nil {
			t.Fatal(i, r.Problems)
		}
		var failed []string
		for _, f := range r.Failed {
			id := "-"
			if f.Rule != nil {
				id = f.Rule.ID
			}
			failed = append(failed, f.From+":"+id)
		}
		if got := strings.Join(failed, " "); got != x.failed {
			t.Errorf("%s: %q, want %q", x.what, got, x.failed)
		}
		if n := answersOf(t) - before; n != x.asked {
			t.Errorf("%s: %d asked, want %d", x.what, n, x.asked)
		}
	}
}

// Kept or not, the answer is that of Classify, for all the general rules and cases, also when several ask at once.
func TestCaseAnswersAreThoseOfClassify(t *testing.T) {
	list, err := Source{FS: os.DirFS("../../rules")}.LoadAll("")
	if err != nil {
		t.Fatal(err)
	}
	cases := []Case{
		{From: "x@spam.example", Subject: "Ihr Paket wartet", Origin: OriginForeign}, {From: "Bank <x@bank.example>", Subject: "Dein Code 123456", Age: "14m"},
		{From: "shop@shop.example", Subject: "Deine Bestellung", Headers: map[string]string{"list-id": "news.example"}}, {From: "a@b.example", Subject: "Rechnung", Read: true},
	}
	body := "Klicke [hier](https://evil.example/login), um dein Konto zu bestätigen."
	cases = append(cases, Case{From: "x@spam.example", Subject: "Konto gesperrt", Body: &body})
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			ask := newCaseCheck()
			for _, c := range cases {
				if got, want := ask.classify(list, c), Classify(list, c.Message(), "INBOX"); got != want {
					t.Errorf("%s: %v, want %v", c.Subject, got, want)
				}
			}
		})
	}
	wg.Wait()
}
