package sorter

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// MovedRun: how much one run moved in one account.
type MovedRun struct {
	Account string
	RunID   string
	Count   int
	Dests   map[string]int // the same mails by folder, as the server names it
	Undone  bool
}

const tailBlock = 256 << 10

// MovedSince: the runs from moves.jsonl that began at or after since, in the order of the log. Reads the log from its
// end, because it grows to many megabytes while only the last runs are asked for. Mails that went back to where they
// came from (BackRule, or an own rule for the inbox) or that the owner moved (ManualRule) do not count.
func MovedSince(stateDir string, since time.Time) ([]*MovedRun, error) {
	ab := since.UTC().Format("2006-01-02T15:04:05.000Z")
	lines, err := TailLines(filepath.Join(stateDir, movesFile), func(first []byte) bool {
		var e struct{ RunID string }
		return json.Unmarshal(first, &e) == nil && e.RunID != "" && e.RunID < ab
	})
	if err != nil {
		return nil, err
	}
	var out []*MovedRun
	byKey := map[string]*MovedRun{}
	for _, line := range lines {
		var e struct {
			RunKey
			MovedMail
		}
		if json.Unmarshal(line, &e) != nil || e.RunID < ab || !e.sorted() {
			continue
		}
		key := e.Account + "|" + e.RunID
		r := byKey[key]
		if r == nil {
			r = &MovedRun{Account: e.Account, RunID: e.RunID, Dests: map[string]int{}}
			byKey[key] = r
			out = append(out, r)
		}
		r.Count++
		r.Dests[e.Dest]++
	}
	undone, err := UndoneRuns(stateDir)
	if err != nil {
		return nil, err
	}
	for key, r := range byKey {
		r.Undone = undone[key]
	}
	return out, nil
}

// RunKey names a run in one account.
type RunKey struct{ Account, RunID string }

// MovedMail: one mail in the log of the moves. ByHand: the owner has put it elsewhere since, or this move is the owner's.
type MovedMail struct {
	Dest, Rule, From, Subject, MessageID string

	Suggested bool // the rule only suggested it, and the owner moved it (MoveSuggested)

	Via []Hop // the folders it passed on the way, each with the rule that chose it; Rule is that of Dest (folderrules.go)

	ByHand *ByHand `json:"-"`
}

// ByOwner: the owner moved it, no run did.
func (m MovedMail) ByOwner() bool { return m.Rule == ManualRule || m.Suggested }

// RunMails: the mails a run moved in one account, in the order of the log.
type RunMails struct {
	RunKey
	Mails  []MovedMail
	Undone bool
}

// MailsOf reads the mails of these runs from moves.jsonl, in the order asked for. A run the log does not know has none.
func MailsOf(stateDir string, keys []RunKey) ([]*RunMails, error) {
	raw, err := os.ReadFile(filepath.Join(stateDir, movesFile))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	undone, err := UndoneRuns(stateDir)
	if err != nil {
		return nil, err
	}
	out := make([]*RunMails, len(keys))
	byKey := map[RunKey]*RunMails{}
	ids := map[string]bool{}
	byHand := hands{}
	for i, k := range keys {
		out[i] = &RunMails{RunKey: k, Undone: undone[k.Account+"|"+k.RunID]}
		byKey[k] = out[i]
		ids[k.RunID] = true
	}
	for line := range bytes.Lines(raw) {
		// most lines belong to other runs: do not parse those, unless they may say where the owner put a mail. With many runs, as those of a month, looking for
		// each would take longer than parsing
		gefragt := len(ids) > 20 || len(byHand) > 0 || bytes.Contains(line, []byte(ManualRule))
		for id := range ids {
			if gefragt = gefragt || bytes.Contains(line, []byte(id)); gefragt {
				break
			}
		}
		if !gefragt {
			continue
		}
		var e logLine
		if json.Unmarshal(line, &e) != nil {
			continue
		}
		if !undone[e.Account+"|"+e.RunID] {
			byHand.see(&e)
		}
		if r := byKey[e.RunKey]; r != nil {
			r.Mails = append(r.Mails, e.MovedMail)
		}
	}
	byHand.mark(out)
	return out, nil
}

// UndoneRuns: the runs that were undone, as "account|runId".
func UndoneRuns(stateDir string) (map[string]bool, error) {
	list, err := readUndone(stateDir)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, u := range list {
		if !u.Partial {
			out[u.Account+"|"+u.RunID] = true
		}
	}
	return out, nil
}

// TailLines reads the lines of file from the end, block by block, until enough(first complete line read) holds.
func TailLines(file string, enough func(first []byte) bool) ([][]byte, error) {
	buf, _, err := tailFrom(file, enough)
	if err != nil {
		return nil, err
	}
	var out [][]byte
	for _, l := range bytes.Split(buf, []byte("\n")) {
		if len(l) > 0 {
			out = append(out, l)
		}
	}
	return out, nil
}

// tailFrom: like TailLines, the lines in one piece and where in the file they start.
func tailFrom(file string, enough func(first []byte) bool) ([]byte, int64, error) {
	f, err := os.Open(file)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()
	pos, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return nil, 0, err
	}
	var buf []byte
	for pos > 0 {
		n := min(int64(tailBlock), pos)
		pos -= n
		block := make([]byte, n, n+int64(len(buf)))
		if _, err := f.ReadAt(block, pos); err != nil && err != io.EOF {
			return nil, 0, err
		}
		buf = append(block, buf...)
		if pos == 0 {
			break
		}
		if cut, rest, ok := bytes.Cut(buf, []byte("\n")); ok { // the first line may be cut off
			if first, _, whole := bytes.Cut(rest, []byte("\n")); whole && enough(first) {
				return rest, pos + int64(len(cut)) + 1, nil
			}
		}
	}
	return buf, 0, nil
}
