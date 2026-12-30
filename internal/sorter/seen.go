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

	"mail-tools/internal/lang"
)

// What was sorted since a place in moves.jsonl. The log only ever grows at its end, so a byte offset says exactly which
// mails came before it, also in the middle of a run; neither the time nor the run ID (the start of the run) can.

// ErrNoSuchPlace: the offset is not the start of a line in the log (another log, or a shorter one).
var ErrNoSuchPlace = lang.Error("Diese Stelle gibt es im Protokoll der Verschiebungen nicht.")

// NewMoves: what the log holds from the offset From up to End, without undone runs, without mails that went back to where
// they came from (BackRule, or an own rule for the inbox), without the suggestions the owner has just followed (Suggested) and without the
// owner's corrections (ManualRule), which only mark their mail (ByHand).
type NewMoves struct {
	From, End int64
	Runs      []*RunMails // in the order of the log
}

// MovesFrom reads the log from the offset from, the start of a line, up to its last complete line.
func MovesFrom(stateDir string, from int64) (*NewMoves, error) {
	raw, err := logFrom(stateDir, from)
	if err != nil {
		return nil, err
	}
	undone, err := UndoneRuns(stateDir) // after the log: a run undone meanwhile is left out
	if err != nil {
		return nil, err
	}
	out := &NewMoves{From: from, End: from + int64(len(raw))}
	byKey := map[RunKey]*RunMails{}
	byHand := hands{}
	for line := range bytes.Lines(raw) {
		var e logLine
		if json.Unmarshal(line, &e) != nil || e.RunID == "" || undone[e.Account+"|"+e.RunID] {
			continue
		}
		byHand.see(&e)
		if !e.sorted() || e.Suggested {
			continue
		}
		r := byKey[e.RunKey]
		if r == nil {
			r = &RunMails{RunKey: e.RunKey}
			byKey[e.RunKey] = r
			out.Runs = append(out.Runs, r)
		}
		r.Mails = append(r.Mails, e.MovedMail)
	}
	byHand.mark(out.Runs)
	return out, nil
}

// CheckPlace: nil if from is the start of a line in the log or its end, else ErrNoSuchPlace.
func CheckPlace(stateDir string, from int64) error {
	f, size, err := openLog(stateDir)
	if err != nil {
		return err
	}
	if f != nil {
		defer f.Close()
	}
	return checkPlace(f, size, from)
}

// PlaceOfDay: where the first run that began at or after day starts in the log; its end if there is none.
func PlaceOfDay(stateDir string, day time.Time) (int64, error) {
	ab := day.UTC().Format("2006-01-02T15:04:05.000Z")
	runID := func(line []byte) string {
		var e struct{ RunID string }
		json.Unmarshal(line, &e)
		return e.RunID
	}
	lines, start, err := tailFrom(filepath.Join(stateDir, movesFile), func(first []byte) bool {
		id := runID(first)
		return id != "" && id < ab
	})
	if err != nil {
		return 0, err
	}
	for line := range bytes.Lines(lines) {
		if line[len(line)-1] != '\n' || runID(line) >= ab {
			break
		}
		start += int64(len(line))
	}
	return start, nil
}

// openLog: nil without an error if there is no log yet.
func openLog(stateDir string) (*os.File, int64, error) {
	f, err := os.Open(filepath.Join(stateDir, movesFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, 0, err
	}
	return f, st.Size(), nil
}

func checkPlace(f *os.File, size, from int64) error {
	if from == 0 {
		return nil
	}
	if from < 0 || from > size {
		return ErrNoSuchPlace
	}
	b := make([]byte, 1)
	if _, err := f.ReadAt(b, from-1); err != nil {
		return err
	}
	if b[0] != '\n' {
		return ErrNoSuchPlace
	}
	return nil
}

// logFrom: the complete lines from the offset on; one that is still being written is left for the next time.
func logFrom(stateDir string, from int64) ([]byte, error) {
	f, size, err := openLog(stateDir)
	if err != nil {
		return nil, err
	}
	if f != nil {
		defer f.Close()
	}
	if err := checkPlace(f, size, from); err != nil || f == nil {
		return nil, err
	}
	raw, err := io.ReadAll(io.NewSectionReader(f, from, size-from))
	if err != nil {
		return nil, err
	}
	return raw[:bytes.LastIndexByte(raw, '\n')+1], nil
}
