package sorter

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// What the logs of the moves have to say to somebody who does on their own what happened on the server: the backup, whose folders are those of
// the mailbox (internal/backup/follow.go). It keeps a place in both logs and asks for the steps after it. That way it learns of every run,
// also of one from the command line.

// Step: a mail a run moved from Source to Dest, by the folders on the server. Undo: the run was undone, and the mail went back to Source, or
// into the inbox (Inbox), because Source is gone.
type Step struct {
	RunID     string `json:"runId"`
	MessageID string `json:"messageId"`
	Source    string `json:"source"`
	Dest      string `json:"dest"`
	Rule      string `json:"rule,omitempty"`
	Undo      bool   `json:"undo,omitempty"`
	Inbox     bool   `json:"inbox,omitempty"`
}

// Place is the start of a line in a log. Sum tells that log from another one: it stands for what is right before the place.
type Place struct {
	At  int64  `json:"at"`
	Sum string `json:"sum,omitempty"`
}

// Places: up to where both logs were read.
type Places struct {
	Moves  Place `json:"moves"`
	Undone Place `json:"undone"`
}

const placeBytes = 512 // so much before a place goes into its Sum

// Steps: what happened in an account after a place, in the order it did.
type Steps struct {
	List []Step
	To   Places // where to go on the next time

	undone undoneMails
}

// Undone: the mail went back since, so nobody has to follow this move any more.
func (s *Steps) Undone(runID, messageID string) bool { return s.undone.has(runID, messageID) }

// StepsSince reads both logs from these places on. If one is unknown (from is nil, or the log is another one by now), nothing before the end
// of that log is told: from the start it would be every move ever made. Moves that were undone since are left out, and mails without a
// Message-ID, which nobody could find again.
func StepsSince(stateDir, account string, from *Places) (*Steps, error) {
	if from == nil {
		from = &Places{Place{At: -1}, Place{At: -1}}
	}
	out := &Steps{}
	moves, to, err := linesSince(filepath.Join(stateDir, movesFile), from.Moves)
	if err != nil {
		return nil, err
	}
	out.To.Moves = to
	news, to, err := linesSince(filepath.Join(stateDir, undoneFile), from.Undone) // after the moves, so that a run undone meanwhile is known
	if err != nil {
		return nil, err
	}
	out.To.Undone = to
	all, err := readUndone(stateDir)
	if err != nil {
		return nil, err
	}
	out.undone = undoneMails{runs: map[string]bool{}, mails: map[[2]string]bool{}}
	for _, u := range all {
		if u.Account == account {
			out.undone.add(u)
		}
	}
	undos, err := undoSteps(stateDir, account, news)
	if err != nil {
		return nil, err
	}
	for line := range bytes.Lines(moves) {
		var l logLine
		if json.Unmarshal(line, &l) != nil || l.Account != account || l.RunID == "" || l.MessageID == "" || out.Undone(l.RunID, l.MessageID) {
			continue
		}
		for len(undos) > 0 && undos[0].at < l.RunID { // undone before this run began
			out.List, undos = append(out.List, undos[0].steps...), undos[1:]
		}
		out.List = append(out.List, Step{RunID: l.RunID, MessageID: l.MessageID, Source: l.Source, Dest: l.Dest, Rule: l.Rule})
	}
	for _, u := range undos {
		out.List = append(out.List, u.steps...)
	}
	return out, nil
}

// Changed: do the logs have more than up to these places, or are they others?
func (p Places) Changed(stateDir string) bool {
	size := func(name string) int64 {
		st, err := os.Stat(filepath.Join(stateDir, name))
		if err != nil {
			return 0
		}
		return st.Size()
	}
	return size(movesFile) != p.Moves.At || size(undoneFile) != p.Undone.At
}

type undoneMails struct {
	runs  map[string]bool // undone as a whole
	mails map[[2]string]bool
}

func (m undoneMails) add(u undoneLine) {
	if !u.Partial {
		m.runs[u.RunID] = true
	}
	for _, id := range u.Mails {
		m.mails[[2]string{u.RunID, id}] = true
	}
}

func (m undoneMails) has(runID, messageID string) bool {
	return m.runs[runID] || m.mails[[2]string{runID, messageID}]
}

type undoing struct {
	at    string
	steps []Step
}

// undoSteps: the mails these lines of undone.jsonl took back, with the folders the log of the moves names for them.
func undoSteps(stateDir, account string, lines []byte) ([]undoing, error) {
	var undos []undoneLine
	first := ""
	for line := range bytes.Lines(lines) {
		var u undoneLine
		if json.Unmarshal(line, &u) != nil || u.Account != account || u.RunID == "" {
			continue
		}
		undos = append(undos, u)
		if first == "" || u.RunID < first {
			first = u.RunID
		}
	}
	if len(undos) == 0 {
		return nil, nil
	}
	moved, err := TailLines(filepath.Join(stateDir, movesFile), func(line []byte) bool {
		var l logLine
		return json.Unmarshal(line, &l) == nil && l.RunID != "" && l.RunID < first
	})
	if err != nil {
		return nil, err
	}
	want := map[string]bool{}
	for _, u := range undos {
		want[u.RunID] = true
	}
	by := map[[2]string]*logLine{}
	ids := map[string][]string{}
	for _, line := range moved {
		var l logLine
		if json.Unmarshal(line, &l) != nil || l.Account != account || !want[l.RunID] || l.MessageID == "" {
			continue
		}
		if k := [2]string{l.RunID, l.MessageID}; by[k] == nil { // copies of a mail share their Message-ID, and the backup has one
			by[k] = &l
			ids[l.RunID] = append(ids[l.RunID], l.MessageID)
		}
	}
	out := make([]undoing, len(undos))
	for i, u := range undos {
		out[i].at = u.At
		toInbox := map[string]bool{}
		for _, id := range u.ToInbox {
			toInbox[id] = true
		}
		if u.Mails == nil && u.Restored >= u.Total { // by an earlier version, which did not say which
			u.Mails = ids[u.RunID]
		}
		for _, id := range u.Mails {
			if l := by[[2]string{u.RunID, id}]; l != nil {
				out[i].steps = append(out[i].steps, Step{RunID: u.RunID, MessageID: id, Source: l.Source, Dest: l.Dest, Rule: l.Rule,
					Undo: true, Inbox: toInbox[id]})
			}
		}
	}
	return out, nil
}

// linesSince: the complete lines after the place, and the place behind them. Without its log, or in another one, that is the end.
func linesSince(file string, from Place) (lines []byte, to Place, err error) {
	raw, err := os.ReadFile(file)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, to, err
	}
	raw = raw[:bytes.LastIndexByte(raw, '\n')+1] // one that is still being written is left for the next time
	to = placeAt(raw, int64(len(raw)))
	if from.At < 0 || from.At > to.At || placeAt(raw, from.At) != from {
		return nil, to, nil
	}
	return raw[from.At:], to, nil
}

func placeAt(raw []byte, at int64) Place {
	if at == 0 {
		return Place{}
	}
	sum := sha256.Sum256(raw[max(0, at-placeBytes):at])
	return Place{at, hex.EncodeToString(sum[:8])}
}

// undoneLine is a line of undone.jsonl. Partial: the undo broke off, so the run is not undone, and another attempt brings back the rest.
// Mails and ToInbox (of them) are the Message-IDs of those that went back; versions before had only their numbers.
type undoneLine struct {
	RunKey
	At       string
	Total    float64
	Restored float64
	Mails    []string
	ToInbox  []string
	Partial  bool
}

// readUndone: every line of undone.jsonl. One cut off by a crash is left out.
func readUndone(stateDir string) ([]undoneLine, error) {
	raw, err := os.ReadFile(filepath.Join(stateDir, undoneFile))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	var out []undoneLine
	for line := range bytes.Lines(raw) {
		var u undoneLine
		if json.Unmarshal(line, &u) == nil {
			out = append(out, u)
		}
	}
	return out, nil
}
