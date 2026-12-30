package sorter

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
)

// SortedMail: a mail that lies, by the log, where a rule put it.
type SortedMail struct {
	RunKey
	MovedMail
	Passed bool // the rule put it into a folder whose rules sent it on; Dest is where it lies now
}

// SortedMails: the mails the rules have sorted, in the order of the log, and the run the log begins with (its ID is its
// time; empty without a log). Each mail counts once, for the rule that sorted it last: undone runs are left out, a mail
// sorted again belongs to the later rule, and one that went back to where it came from (BackRule, or an own rule for the inbox)
// to none. What the owner moved since stays with its rule and says so (ByHand). A mail that went through a chain (folderrules.go) counts for
// each of its rules, all but the last say so (Passed).
func SortedMails(stateDir string) (mails []SortedMail, since string, err error) {
	raw, err := os.ReadFile(filepath.Join(stateDir, movesFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, "", nil
	}
	if err != nil {
		return nil, "", err
	}
	undone, err := UndoneRuns(stateDir) // after the log: a run undone meanwhile is left out
	if err != nil {
		return nil, "", err
	}
	byHand := hands{}
	at := map[mailKey][]int{} // where in mails; several copies of a mail in one run all count
	var gone []bool
	for line := range bytes.Lines(raw) {
		var e logLine
		if json.Unmarshal(line, &e) != nil || e.RunID == "" {
			continue
		}
		if since == "" {
			since = e.RunID
		}
		if undone[e.Account+"|"+e.RunID] {
			continue
		}
		byHand.see(&e)
		if e.Rule == ManualRule {
			continue
		}
		k := mailKey{e.Account, e.MessageID}
		if k.messageID != "" {
			if before := at[k]; len(before) > 0 && mails[before[len(before)-1]].RunID != e.RunID {
				if last := mails[before[len(before)-1]]; e.Onward && sameFolder(last.Dest, e.Source) {
					for _, i := range before {
						mails[i].Passed, mails[i].Dest = true, e.Dest
					}
				} else {
					for _, i := range before {
						gone[i] = true
					}
					delete(at, k)
				}
			}
		}
		if !e.sorted() {
			continue
		}
		add := func(m SortedMail) {
			if k.messageID != "" {
				at[k] = append(at[k], len(mails))
			}
			mails, gone = append(mails, m), append(gone, false)
		}
		for _, h := range e.Via {
			m := SortedMail{e.RunKey, e.MovedMail, true}
			m.Rule = h.Rule
			add(m)
		}
		add(SortedMail{e.RunKey, e.MovedMail, false})
	}
	i := -1
	mails = slices.DeleteFunc(mails, func(SortedMail) bool { i++; return gone[i] })
	for i := range mails {
		if mails[i].Passed {
			continue // that rule did its part, whatever the owner did at the end of the chain
		}
		mails[i].ByHand = byHand[mailKey{mails[i].Account, mails[i].MessageID}]
	}
	return mails, since, nil
}
