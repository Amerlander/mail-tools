package sorter

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"mail-tools/internal/jsonx"
	"mail-tools/internal/lang"
	"mail-tools/internal/rules"
	"mail-tools/internal/search"
)

// „Falscher Ordner“: the owner moves one sorted mail to another folder or back to the inbox. The log gets a run of its own
// with this one mail, so it is undone like a run. The mail is found by its Message-ID, in the folder the log saw it last.

const (
	// ManualRule is the rule ID in the log for a mail the owner moved. It stays there: no run moves it again.
	ManualRule = "von-hand"

	inbox = "INBOX"
)

var (
	ErrNoMessageID = lang.Error("Diese Mail hat keine Message-ID. Mail-Tools findet sie deshalb nicht wieder und kann sie nicht verschieben. Das geht nur im Mailprogramm.")
	ErrNotInLog    = lang.Error("Diese Mail steht nicht im Protokoll dieses Laufs.")
	ErrMoveUndone  = lang.Error("Das Verschieben dieser Mail ist schon rückgängig gemacht.")
	ErrNoTarget    = lang.Error("Diesen Zielordner gibt es nicht.")
	ErrAlreadyIn   = lang.Error("Die Mail liegt schon in diesem Ordner.")
)

// GoneError: the mail is not in the folder the log saw it last.
type GoneError struct{ Folder string }

func (e *GoneError) Error() string {
	return lang.T("Die Mail liegt nicht mehr in %q.", e.Folder)
}

// sorted: did a rule sort the mail into its folder? Not if it went back to where it came from, because no rule matches any
// more or an own rule wants it in the inbox, or if the owner moved it.
func (m MovedMail) sorted() bool {
	return m.Rule != BackRule && m.Rule != ManualRule && !sameFolder(m.Dest, inbox)
}

func sameFolder(a, b string) bool {
	return a == b || strings.EqualFold(a, inbox) && strings.EqualFold(b, inbox)
}

// hasFolder: is the folder in the list, as one that can hold mails?
func hasFolder(list []FolderInfo, path string) bool {
	return slices.ContainsFunc(list, func(f FolderInfo) bool { return !f.NoMails && sameFolder(f.Path, path) })
}

// ByHand: where the owner put a mail, and the run in the log that did it.
type ByHand struct{ RunID, Dest string }

// logLine is a line of moves.jsonl.
type logLine struct {
	RunKey
	Source string
	MovedMail
	Onward bool // a rule of the folder Source sent it on
}

// mailKey names a mail in the log.
type mailKey struct{ account, messageID string }

// hands follows the log line by line and knows which mails lie where the owner put them.
type hands map[mailKey]*ByHand

// see: the next line of the log, not one of an undone run.
func (h hands) see(l *logLine) {
	k := mailKey{l.Account, l.MessageID}
	switch {
	case l.MessageID == "":
	case l.Rule == ManualRule:
		h[k] = &ByHand{l.RunID, l.Dest}
	default:
		delete(h, k) // sorted again after that
	}
}

func (h hands) mark(runs []*RunMails) {
	for _, r := range runs {
		for i := range r.Mails {
			r.Mails[i].ByHand = h[mailKey{r.Account, r.Mails[i].MessageID}]
		}
	}
}

// readMoves calls fn for every move of an account that counts, in the order of the log, without undone runs. A line cut
// off by a crash is left out.
func readMoves(stateDir, account string, fn func(*logLine)) error {
	undone, err := UndoneRuns(stateDir)
	if err != nil {
		return err
	}
	return readAllMoves(stateDir, account, func(l *logLine) {
		if !undone[account+"|"+l.RunID] {
			fn(l)
		}
	})
}

// MovesOf: the moves of one mail that count, in the order of the log. A run that moved several copies of it is there once.
// Of a chain (folderrules.go) each folder on the way is a move of its own.
func MovesOf(stateDir, account, messageID string) (out []SortedMail, err error) {
	id := search.NormalizeMessageID(messageID)
	if id == nil {
		return nil, nil
	}
	undone, err := UndoneRuns(stateDir)
	if err != nil {
		return nil, err
	}
	plain := !strings.ContainsAny(*id, "\"\\<>&") && printable(*id) // written in the log as it is
	err = readLines(stateDir, account, func(line []byte) bool { return !plain || bytes.Contains(bytes.ToLower(line), []byte(*id)) }, func(l *logLine) {
		x := search.NormalizeMessageID(l.MessageID)
		if x == nil || *x != *id || undone[account+"|"+l.RunID] {
			return
		}
		if n := len(out); n > 0 && out[n-1].RunID == l.RunID && out[n-1].Rule == l.Rule {
			return
		}
		for _, h := range l.Via {
			m := SortedMail{l.RunKey, l.MovedMail, true}
			m.Dest, m.Rule = h.Folder, h.Rule
			out = append(out, m)
		}
		out = append(out, SortedMail{l.RunKey, l.MovedMail, false})
	})
	return out, err
}

func printable(s string) bool {
	return !strings.ContainsFunc(s, func(r rune) bool { return r < ' ' || r > '~' })
}

// readAllMoves is readMoves with the undone runs.
func readAllMoves(stateDir, account string, fn func(*logLine)) error {
	return readLines(stateDir, account, func([]byte) bool { return true }, fn)
}

// readLines is readAllMoves for the lines worth parsing.
func readLines(stateDir, account string, worth func(line []byte) bool, fn func(*logLine)) error {
	raw, err := os.ReadFile(filepath.Join(stateDir, movesFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for line := range bytes.Lines(raw) {
		if !bytes.Contains(line, []byte(account)) || !worth(line) {
			continue // another account, or another mail
		}
		var l logLine
		if json.Unmarshal(line, &l) == nil && l.Account == account {
			fn(&l)
		}
	}
	return nil
}

// LoggedFolders: every folder of the account the log of the moves names, by its path on the server, also those of undone runs and
// those that are gone since.
func LoggedFolders(stateDir, account string) ([]string, error) {
	seen := map[string]bool{"": true}
	var out []string
	err := readAllMoves(stateDir, account, func(l *logLine) {
		for _, f := range []string{l.Source, l.Dest} {
			if !seen[f] {
				seen[f] = true
				out = append(out, f)
			}
		}
	})
	return out, err
}

// Correction is what Correct did: a run in the log. Layout: of the paths, for the backup (FindCorrection does not know it).
type Correction struct {
	RunID, From, Dest string
	Layout            Layout
}

// Correct moves the mail that the run moved to folder, a key of targets or rules.InboxKey. A target folder missing on the
// server is created. It never moves a mail the log does not know, and none that is no longer where the log says (GoneError).
func Correct(ctx context.Context, c Client, stateDir string, run RunKey, conf Conf, messageID, folder string, targets rules.Folders) (*Correction, error) {
	if messageID == "" {
		return nil, ErrNoMessageID
	}
	target, ok := targets.Get(folder)
	if !ok && folder != rules.InboxKey {
		return nil, ErrNoTarget
	}
	var moved, last *logLine
	if err := readMoves(stateDir, run.Account, func(l *logLine) {
		if l.MessageID != messageID {
			return
		}
		if l.RunID == run.RunID {
			moved = l
		}
		last = l
	}); err != nil {
		return nil, err
	}
	if moved == nil {
		undone, err := UndoneRuns(stateDir)
		if err != nil {
			return nil, err
		}
		if undone[run.Account+"|"+run.RunID] {
			return nil, ErrMoveUndone
		}
		return nil, ErrNotInLog
	}

	folders, err := c.ListFolders(ctx)
	if err != nil {
		return nil, err
	}
	dest, create, delimiter := inbox, false, ""
	if folder != rules.InboxKey {
		if dest, create, delimiter, err = resolveOne(folders, target, conf); err != nil {
			return nil, err
		}
	}
	from := last.Dest
	if sameFolder(from, dest) {
		return nil, ErrAlreadyIn
	}
	if !hasFolder(folders, from) {
		return nil, &GoneError{from}
	}
	if create {
		if err := c.CreateFolder(ctx, dest, delimiter); err != nil {
			return nil, err
		}
	}
	found, err := c.MoveBack(ctx, from, messageID, dest)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, &GoneError{from}
	}
	k := &Correction{NewRunID(), from, dest, LayoutOf(folders)}
	line := jsonx.NewObject().Set("runId", k.RunID).Set("account", run.Account).Set("source", from).Set("dest", dest).
		Set("rule", ManualRule).Set("messageId", messageID).Set("from", moved.From).Set("subject", moved.Subject)
	if err := appendLines(stateDir, movesFile, []*jsonx.Object{line}); err != nil {
		return nil, lang.Errorf("Die Mail ist verschoben, das Protokoll ließ sich aber nicht schreiben: %w", err)
	}
	return k, nil
}

// FindCorrection: what the owner moved, if that is not undone; nil for any other run.
func FindCorrection(stateDir string, run RunKey) (k *Correction, err error) {
	err = readMoves(stateDir, run.Account, func(l *logLine) {
		if l.RunID == run.RunID && l.ByOwner() {
			k = &Correction{RunID: l.RunID, From: l.Source, Dest: l.Dest}
		}
	})
	return k, err
}
