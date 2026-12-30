package server

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"

	"mail-tools/internal/backup"
	"mail-tools/internal/lang"
	"mail-tools/internal/sorter"
)

// --- Run history: every run that sorted or backed up, whoever started it, in runs.jsonl in the data folder (one line
// each, newest last, the last laeufeMax are kept). It feeds the overview (uebersicht.go). The log of the moved mails
// (moves.jsonl) stays what undo works with; a run here points to it by account and run ID. schedule.json keeps the last
// sync for schedule and tray.

const (
	laeufeMax       = 500
	laeufeUeberhang = 100 // rewrite the file only once it holds this many more

	absenderAb  = 5  // a sender without a rule is „frequent“ from this many mails in the inbox
	absenderMax = 50 // per account and run
)

// Lauf is one run.
type Lauf struct {
	ID         string          `json:"id"`
	At         string          `json:"at"`
	FinishedAt string          `json:"finishedAt"`
	Trigger    string          `json:"trigger"`         // VonOberflaeche, VonTray, VonZeitplan, VonAgent
	Agent      string          `json:"agent,omitempty"` // its name, with VonAgent
	Only       string          `json:"only,omitempty"`  // a sync of this account alone
	Status     string          `json:"status"`          // done, cancelled, error
	Sort       []LaufSort      `json:"sort,omitempty"`
	Backup     []LaufSicherung `json:"backup,omitempty"`
	Resort     []LaufImBackup  `json:"resort,omitempty"`
	Deleted    []LaufGeloescht `json:"deleted,omitempty"` // on the server, by the deletion period (loeschfrist.go)
	Pending    int             `json:"pending,omitempty"` // of an earlier version: counted on the server and left there, because sorting it was a switch and off
	Errors     []LaufFehler    `json:"errors,omitempty"`
}

// LaufSort: one account sorted in the run.
type LaufSort struct {
	Account   string         `json:"account"`
	RunID     string         `json:"runId,omitempty"` // in moves.jsonl, if mails were moved
	Moved     int            `json:"moved"`
	Again     bool           `json:"again,omitempty"` // folders were sorted again (neusortieren.go), so nothing is said of the inbox
	Unmatched int            `json:"unmatched"`       // mails without a rule
	Senders   []LaufAbsender `json:"senders,omitempty"`
	Undone    bool           `json:"undone,omitempty"` // only in answers, never in the file
}

// LaufAbsender: a frequent sender without a rule, also one the owner writes to: who that is may be known only after the run (bekannteLeute).
type LaufAbsender struct {
	Address string `json:"address"`
	Name    string `json:"name,omitempty"`
	N       int    `json:"n"`
}

// LaufSicherung: one account backed up in the run.
type LaufSicherung struct {
	Account  string `json:"account"`
	Status   string `json:"status"`             // ok, fehler, abgebrochen
	Filed    int    `json:"filed,omitempty"`    // new mails the rules filed in the backup
	Saved    int    `json:"saved,omitempty"`    // new mails
	Followed int    `json:"followed,omitempty"` // moved in the backup, because they lie elsewhere in the mailbox
}

// LaufImBackup: one account whose backup was sorted („Neu sortieren …“, beside Sort for what is only there) or compared with the mailbox, if mails moved
// there. Every sync once sorted the backup as well, so old runs have both, too. RunID is that of backup.ListResortRuns.
type LaufImBackup struct {
	Account string `json:"account"`
	RunID   string `json:"runId"`
	Moved   int    `json:"moved"`
}

// Steps of LaufFehler
const (
	schrittSortieren     = "sort"
	schrittSichern       = "backup"
	schrittNachsortieren = "resort"
	schrittAbgleichen    = "match" // also the step of the sync that is under way
)

// LaufFehler: what went wrong. Account is empty if the step did not even start.
type LaufFehler struct {
	Step    string `json:"step"`
	Account string `json:"account,omitempty"`
	Text    string `json:"text"`
}

type laeufeZustand struct {
	mu      sync.Mutex
	geladen bool
	liste   []Lauf // oldest first, as in the file
	zeilen  int    // lines in the file
}

// laeufeLaden reads the file once. A line that cannot be read (cut off by a crash) is skipped. Call under s.laeufe.mu.
func (s *server) laeufeLaden() {
	if s.laeufe.geladen {
		return
	}
	s.laeufe.geladen = true
	b, err := os.ReadFile(s.LaeufeFile)
	if err != nil {
		return
	}
	for _, line := range bytes.Split(b, []byte("\n")) {
		if len(line) == 0 {
			continue
		}
		s.laeufe.zeilen++
		var l Lauf
		if json.Unmarshal(line, &l) == nil && l.At != "" {
			s.laeufe.liste = append(s.laeufe.liste, l)
		}
	}
	if n := len(s.laeufe.liste); n > laeufeMax {
		s.laeufe.liste = s.laeufe.liste[n-laeufeMax:]
	}
}

// laufMerken adds a run. If the file cannot be written, the run is still known until the program ends.
func (s *server) laufMerken(l Lauf) {
	if s.LaeufeFile == "" {
		return
	}
	if l.FinishedAt == "" {
		l.FinishedAt = isoNow()
	}
	s.laeufe.mu.Lock()
	defer s.laeufe.mu.Unlock()
	s.laeufeLaden()
	z := &s.laeufe
	z.liste = append(z.liste, l)
	if n := len(z.liste); n > laeufeMax {
		z.liste = z.liste[n-laeufeMax:]
	}
	os.MkdirAll(filepath.Dir(s.LaeufeFile), 0o755)
	if z.zeilen >= laeufeMax+laeufeUeberhang {
		var b bytes.Buffer
		for _, x := range z.liste {
			b.Write(laufZeile(x))
		}
		tmp := s.LaeufeFile + ".tmp"
		if os.WriteFile(tmp, b.Bytes(), 0o644) == nil && os.Rename(tmp, s.LaeufeFile) == nil {
			z.zeilen = len(z.liste)
		}
		return
	}
	f, err := os.OpenFile(s.LaeufeFile, os.O_APPEND|os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	zeile := laufZeile(l)
	if fi, err := f.Stat(); err == nil && fi.Size() > 0 { // a line cut off by a crash must not swallow this one
		letztes := make([]byte, 1)
		if _, err := f.ReadAt(letztes, fi.Size()-1); err == nil && letztes[0] != '\n' {
			zeile = append([]byte("\n"), zeile...)
		}
	}
	if _, err := f.Write(zeile); err == nil {
		z.zeilen++
	}
}

func laufZeile(l Lauf) []byte {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.Encode(l) // ends with a newline
	return b.Bytes()
}

// laeufeListe: the runs, newest first.
func (s *server) laeufeListe() []Lauf {
	if s.LaeufeFile == "" {
		return nil
	}
	s.laeufe.mu.Lock()
	defer s.laeufe.mu.Unlock()
	s.laeufeLaden()
	n := len(s.laeufe.liste)
	out := make([]Lauf, n)
	for i, l := range s.laeufe.liste {
		out[n-1-i] = l
	}
	return out
}

// --- What the runs record

// absenderAdresse splits „Name <address>“ as sorter.Mail.From has it.
func absenderAdresse(from string) (name, address string) {
	from = strings.TrimSpace(from)
	if i := strings.LastIndex(from, "<"); i >= 0 && strings.HasSuffix(from, ">") {
		return strings.TrimSpace(from[:i]), strings.ToLower(strings.TrimSpace(from[i+1 : len(from)-1]))
	}
	return "", strings.ToLower(from)
}

// laufSort: an account after its dry run, nothing moved yet.
func laufSort(name string, p *sorter.Plan) LaufSort {
	l := LaufSort{Account: name, Unmatched: len(p.Unmatched)}
	n := map[string]*LaufAbsender{}
	var reihe []*LaufAbsender
	for _, m := range p.Unmatched {
		wer, adresse := absenderAdresse(m.From)
		if adresse == "" {
			continue
		}
		a := n[adresse]
		if a == nil {
			a = &LaufAbsender{Address: adresse}
			n[adresse] = a
			reihe = append(reihe, a)
		}
		if a.Name == "" {
			a.Name = wer
		}
		a.N++
	}
	sort.SliceStable(reihe, func(i, j int) bool { return reihe[i].N > reihe[j].N })
	for _, a := range reihe {
		if a.N < absenderAb || len(l.Senders) == absenderMax {
			break
		}
		l.Senders = append(l.Senders, *a)
	}
	return l
}

// mitErgebnis enters what an apply job moved into the accounts of its dry run. Call under s.mu.
func mitErgebnis(vorher []LaufSort, results []any) []LaufSort {
	out := append([]LaufSort(nil), vorher...)
	for _, r := range results {
		m, _ := r.(map[string]any)
		for i := range out {
			if out[i].Account == m["account"] {
				out[i].Moved, _ = m["moved"].(int)
				if out[i].Moved > 0 {
					out[i].RunID, _ = m["runId"].(string)
				}
			}
		}
	}
	return out
}

// laufSicherungen: accounts and errors of an ended backup.
func laufSicherungen(j *backup.Job) (list []LaufSicherung, fehler []LaufFehler) {
	for _, a := range j.Accounts {
		list = append(list, LaufSicherung{Account: a.Name, Status: a.Status, Filed: a.Filed, Saved: a.New, Followed: a.Followed})
		if a.Status == "fehler" {
			text := lang.T("Fehler")
			if a.Error != nil {
				text = *a.Error
			}
			fehler = append(fehler, LaufFehler{schrittSichern, a.Name, text})
		}
	}
	if j.Status == "error" {
		fehler = append(fehler, LaufFehler{Step: schrittSichern, Text: j.Error})
	}
	return list, fehler
}

// laufAbgleiche: what the full match of an ended backup moved in the backup, and where it failed.
func laufAbgleiche(j *backup.Job) (moved []LaufImBackup, fehler []LaufFehler) {
	for _, a := range j.Accounts {
		m := a.Match
		if m == nil {
			continue
		}
		if m.RunID != "" {
			moved = append(moved, LaufImBackup{a.Name, m.RunID, m.Moved + m.Aside})
		}
		if m.Error != "" && a.Status == "ok" {
			fehler = append(fehler, LaufFehler{schrittAbgleichen, a.Name, m.Error})
		}
	}
	return moved, fehler
}

// laufAnwenden records an apply job started by hand or by an agent, when it ends. Called under s.mu.
func (s *server) laufAnwenden(j *job, vorher []LaufSort) {
	l := Lauf{ID: j.ID, At: j.StartedAt, FinishedAt: j.FinishedAt, Trigger: VonOberflaeche, Status: j.Status, Sort: mitErgebnis(vorher, j.Results)}
	if j.Agent != "" {
		l.Trigger, l.Agent = VonAgent, j.Agent
	}
	for _, r := range j.Results {
		m, _ := r.(map[string]any)
		name, _ := m["account"].(string)
		if b, ok := m["inBackup"].(*backupLauf); ok && b.Moved > 0 {
			l.Resort = append(l.Resort, LaufImBackup{name, b.RunID, b.Moved})
		}
	}
	if j.Status == "error" {
		f := LaufFehler{Step: schrittSortieren, Text: j.Error}
		if j.FailedAccount != nil {
			f.Account = *j.FailedAccount
			if !slices.ContainsFunc(vorher, func(k LaufSort) bool { return k.Account == f.Account }) { // only its backup is sorted
				f.Step = schrittNachsortieren
			}
		}
		l.Errors = append(l.Errors, f)
	}
	s.laufMerken(l)
}

// laufResort records what a comparison moved in the backup, unless there was nothing to do. Called under s.mu.
func (s *server) laufResort(j *resortJob) {
	l := Lauf{ID: j.ID, At: j.StartedAt, FinishedAt: j.FinishedAt, Trigger: VonOberflaeche, Status: j.Status}
	for _, r := range j.Results {
		if a, ok := r.(applyAusgabe); ok && a.Moved > 0 {
			l.Resort = append(l.Resort, LaufImBackup{a.Account, a.RunID, a.Moved})
		}
	}
	if len(l.Resort) > 0 {
		s.laufMerken(l)
	}
}

// laufBackup records an ended backup started by hand or by an agent.
func (s *server) laufBackup(j *backup.Job) {
	l := Lauf{ID: j.ID, At: j.StartedAt, Trigger: VonOberflaeche, Status: j.Status}
	if j.Agent != "" {
		l.Trigger, l.Agent = VonAgent, j.Agent
	}
	if j.FinishedAt != nil {
		l.FinishedAt = *j.FinishedAt
	}
	l.Backup, l.Errors = laufSicherungen(j)
	moved, fehler := laufAbgleiche(j)
	deleted, nicht := laufGeloescht(j)
	l.Resort, l.Deleted, l.Errors = moved, deleted, append(append(l.Errors, fehler...), nicht...)
	s.laufMerken(l)
}
