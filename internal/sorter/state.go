package sorter

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"mail-tools/internal/home"
	"mail-tools/internal/jsonx"
)

// Protokoll der Laeufe, im Format von Node: moves.jsonl (je verschobene Mail eine Zeile mit runId) und
// undone.jsonl (je rueckgaengig gemachtem Lauf eine Zeile, and one for each attempt that broke off, with "partial": undoneLine).
const (
	movesFile  = "moves.jsonl"
	undoneFile = "undone.jsonl"
)

// StateDir ist der Ordner des Protokolls: MAIL_SORTER_STATE_DIR (nur fuer Tests), sonst
// <Datenordner>/state/sorter.
func StateDir(h home.Home) string {
	if d := os.Getenv("MAIL_SORTER_STATE_DIR"); d != "" {
		return d
	}
	return filepath.Join(h.Dir, "state", "sorter")
}

// appendLines haengt Zeilen an eine Protokolldatei an (JSON wie JSON.stringify).
func appendLines(dir, name string, lines []*jsonx.Object) error {
	if len(lines) == 0 {
		return nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	var b bytes.Buffer
	for _, l := range lines {
		out, err := jsonx.Marshal(l, "")
		if err != nil {
			return err
		}
		b.Write(out)
		b.WriteByte('\n')
	}
	f, err := os.OpenFile(filepath.Join(dir, name), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.Write(b.Bytes()); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func readJSONL(file string) ([]*jsonx.Object, error) {
	raw, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []*jsonx.Object
	for _, line := range strings.Split(string(raw), "\n") {
		if line == "" {
			continue
		}
		v, err := jsonx.Parse([]byte(line))
		if err != nil {
			return nil, err
		}
		if o, ok := v.(*jsonx.Object); ok {
			out = append(out, o)
		}
	}
	return out, nil
}

// Run ist ein frueherer Lauf.
type Run struct {
	Account string  `json:"account"`
	RunID   string  `json:"runId"`
	Count   int     `json:"count"`
	NoID    int     `json:"noId,omitempty"` // of these without a Message-ID: undo cannot find them again
	Rules   Counts  `json:"rules"`
	Dests   Counts  `json:"-"` // mails by target folder
	ByOwner int     `json:"-"` // of these the owner moved, not a run (MovedMail.ByOwner)
	Between bool    `json:"-"` // not a whole run, only what came in between two of them (PlanOptions.New)
	Undone  *Undone `json:"undone,omitempty"`
}

// Undone: wann und wie viele Mails zurueckgeschoben wurden. Total leaves out the mails without a Message-ID (Run.NoID).
// Inbox: of Restored those in the inbox, because the folder they came from is gone.
type Undone struct {
	At       string  `json:"at"`
	Total    float64 `json:"total"`
	Restored float64 `json:"restored"`
	Inbox    float64 `json:"inbox,omitempty"`
}

// ListRuns: fruehere Laeufe aus moves.jsonl mit Konto, Lauf-ID, Anzahl Mails, Regeln und ggf. undone.
// Neueste zuerst, hoechstens limit.
func ListRuns(stateDir string, limit int) ([]*Run, error) {
	moves, err := readJSONL(filepath.Join(stateDir, movesFile))
	if err != nil {
		return nil, err
	}
	undone, err := readJSONL(filepath.Join(stateDir, undoneFile))
	if err != nil {
		return nil, err
	}
	var runs []*Run
	byKey := map[string]*Run{}
	for _, e := range moves {
		key := jsonx.String(get(e, "account")) + "|" + jsonx.String(get(e, "runId"))
		r := byKey[key]
		if r == nil {
			r = &Run{Account: e.Str("account"), RunID: e.Str("runId")}
			byKey[key] = r
			runs = append(runs, r)
		}
		r.Count++
		if !jsonx.Truthy(get(e, "messageId")) {
			r.NoID++
		}
		if e.Str("rule") == ManualRule || get(e, "suggested") == true {
			r.ByOwner++
		}
		if get(e, "between") == true {
			r.Between = true
		}
		r.Rules.Add(jsonx.String(get(e, "rule")), 1)
		r.Dests.Add(jsonx.String(get(e, "dest")), 1)
	}
	for _, u := range undone {
		if get(u, "partial") == true {
			continue
		}
		if r := byKey[jsonx.String(get(u, "account"))+"|"+jsonx.String(get(u, "runId"))]; r != nil {
			total, _ := get(u, "total").(float64)
			restored, _ := get(u, "restored").(float64)
			toInbox, _ := get(u, "inbox").(float64)
			r.Undone = &Undone{u.Str("at"), total, restored, toInbox}
		}
	}
	sort.SliceStable(runs, func(i, j int) bool { return runs[i].RunID > runs[j].RunID })
	if len(runs) > limit {
		runs = runs[:limit]
	}
	if runs == nil {
		runs = []*Run{}
	}
	return runs, nil
}

func get(o *jsonx.Object, k string) any {
	v, _ := o.Get(k)
	return v
}
