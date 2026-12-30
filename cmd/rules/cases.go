package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"

	mailtools "mail-tools"
	"mail-tools/internal/rules"
	"mail-tools/internal/search"
)

// compareCases tries the cases of another set of rules, mostly the general one, with the rules in dir, and names every mail that the other set
// keeps out of the spam and this one puts there. So two sets that go their own ways do not drift apart unnoticed.
//
// Left out is what may differ on purpose: any other folder, advertising that the other set files as reading matter ("lesen"), and every
// mail that stands in the cases of dir as well, because what that set does with it is decided there. all: the first two, too.
func compareCases(dir, other string, all bool, out io.Writer) error {
	theirs, err := readCases(other)
	if err != nil {
		return err
	}
	ours, err := readCases(dir)
	if err != nil {
		return err
	}
	set := rules.Source{FS: os.DirFS(dir), Path: dir, General: mailtools.Rules}
	account, err := set.OnlyAccount()
	if err != nil {
		return err
	}
	list, err := set.Load(account)
	if err != nil {
		return err
	}
	decided := map[string]bool{}
	for _, c := range ours {
		decided[mailOf(c)] = true
	}
	found := 0
	for _, c := range theirs {
		r := rules.Classify(list, c.Message(), "INBOX")
		want, got := rules.InboxKey, rules.InboxKey
		if c.Expect != nil {
			want = *c.Expect
		}
		if r != nil {
			got = r.Folder
		}
		spam := r != nil && search.ToSpam(r) && !search.ToSpam(&rules.Rule{Folder: want}) && want != "lesen"
		if got == want || !all && !spam || decided[mailOf(c)] {
			continue
		}
		found++
		id := "-"
		if r != nil {
			id = r.ID
		}
		fmt.Fprintf(out, "%s -> %s (%s): %s | %s\n", want, got, id, c.From, c.Subject)
	}
	what := "landen im Spam, dort nicht"
	if all {
		what = "landen woanders als dort"
	}
	fmt.Fprintf(out, "%d von %d Testfällen aus %s %s\n", found, len(theirs), other, what)
	if found > 0 && !all {
		return fmt.Errorf("je Fall die Regel in %s eingrenzen oder, wenn es so gewollt ist, den Fall dort in %s aufnehmen", dir, rules.CasesFile)
	}
	return nil
}

func readCases(dir string) (list []rules.Case, err error) {
	file := filepath.Join(dir, rules.CasesFile)
	raw, err := os.ReadFile(file)
	if err != nil {
		return nil, fmt.Errorf("Testfälle nicht lesbar: %w", err)
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	return list, nil
}

// mailOf: the mail of a case as text, without the folder it belongs into. To whom it goes does not matter: each set has a user of its own.
func mailOf(c rules.Case) string {
	c.Account, c.To, c.Expect = "", "", nil
	if reflect.DeepEqual(c.Headers, map[string]string{}) {
		c.Headers = nil
	}
	b, _ := json.Marshal(c) // plain data
	return string(b)
}
