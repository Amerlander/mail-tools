package server

import (
	"cmp"
	"net/http"
	"slices"
	"strconv"
	"time"

	"mail-tools/internal/backup"
	"mail-tools/internal/sorter"
)

// --- API: the runs on the page „Postfächer“, each once with all its accounts. The run history (laeufe.go) says who started a run, what was backed
// up and what failed; the log of the moves (moves.jsonl) says which mails went where and what was undone, and the one of the backup
// (<account>_sortlog.jsonl) the same for mails sorted there. A run the history does not know (from the command line, older than its last
// laeufeMax, or a mail the owner moved) stands there for its account alone. The rows of the list are made of them in laufzeitraum.go.

const (
	laufListeStandard = 20
	tageImDiagramm    = 30 // days in the chart, today included
)

// Who started a run, beside the triggers of the history (kurz.go)
const (
	vonHandVerschoben = "verschoben"    // no run of the rules: the owner moved a mail („Falscher Ordner“, „Unbestätigt“)
	vonZwischendurch  = "zwischendurch" // mails that had just come in (between.go)
)

type laufListe struct {
	Runs  []laufEintrag   `json:"runs"`  // the rows, newest first
	Total int             `json:"total"` // all there are, for „Ältere zeigen“
	Days  []sortierterTag `json:"days"`  // the last tageImDiagramm days, oldest first, without undone runs
	New   seitBesuch      `json:"new"`   // the one period that is not a row, because its runs are in the rows already
}

// seitBesuch: what was sorted since the owner last looked, as on the overview (uebersicht.Sorted).
type seitBesuch struct {
	Count  int    `json:"count"`
	SeenAt string `json:"seenAt,omitempty"` // empty: never, then since the start of the day
	From   int64  `json:"from"`
	UpTo   int64  `json:"upTo"`
	// The same for the mails filed in the backup, which Count has too
	FiledFrom string `json:"filedFrom"`
	FiledUpTo string `json:"filedUpTo"`
}

type laufEintrag struct {
	At       string          `json:"at"`
	Trigger  string          `json:"trigger,omitempty"` // empty: not known
	Agent    string          `json:"agent,omitempty"`
	Status   string          `json:"status"` // done, cancelled, error, running
	Moved    int             `json:"moved"`
	Folders  []ordnerZahl    `json:"folders"` // where they went, the largest first
	Accounts []laufKonto     `json:"accounts"`
	Backup   []LaufSicherung `json:"backup,omitempty"`
	InBackup []kontoImBackup `json:"inBackup,omitempty"` // sorted in the backup, not on the server
	Deleted  []LaufGeloescht `json:"deleted,omitempty"`  // on the server, by the deletion period
	Pending  int             `json:"pending,omitempty"`  // could have been sorted on the server
	Errors   []LaufFehler    `json:"errors,omitempty"`

	Period *laufZeitraum `json:"period,omitempty"` // the row stands for several runs (laufzeitraum.go)
}

// kontoImBackup: an account whose backup was sorted in the run.
type kontoImBackup struct {
	LaufImBackup
	Folders []ordnerZahl      `json:"folders"`
	Undone  *backup.RunUndone `json:"undone,omitempty"`
	Compare bool              `json:"compare,omitempty"` // „Backup und Postfach vergleichen“, not the rules
}

// laufKonto: an account sorted in the run.
type laufKonto struct {
	Account string         `json:"account"`
	RunID   string         `json:"runId,omitempty"` // if mails were moved
	Moved   int            `json:"moved"`
	NoID    int            `json:"noId,omitempty"` // of these without a Message-ID: undo cannot find them again
	Undone  *sorter.Undone `json:"undone,omitempty"`
	Locked  string         `json:"locked,omitempty"` // the method of the account by now, if it lets nothing move on the server: then the run cannot be undone
	// BackupOpen: mails the backup has not followed yet, there or back (backup.StillOpen)
	BackupOpen int `json:"backupOpen,omitempty"`
}

// laufListeGet: the newest ?anzahl=<n> rows; ?nur=verschoben leaves out those that moved nothing.
func (s *server) laufListeGet(w http.ResponseWriter, r *http.Request) {
	n, _ := strconv.Atoi(r.URL.Query().Get("anzahl"))
	if n <= 0 {
		n = laufListeStandard
	}
	alle, err := s.laufEintraege()
	if err != nil {
		sendJSON(w, 500, apiError{Error: fehlertext(err)})
		return
	}
	now := time.Now()
	alle = nachZeitraum(alle, now)
	if r.URL.Query().Get("nur") == "verschoben" {
		alle = slices.DeleteFunc(alle, func(l laufEintrag) bool {
			return l.Moved == 0 && len(l.InBackup) == 0 && len(l.Deleted) == 0 && l.Period.filed() == 0 && !slices.ContainsFunc(l.Backup, func(k LaufSicherung) bool { return k.Filed > 0 })
		})
	}
	out := laufListe{Runs: alle[:min(n, len(alle))], Total: len(alle)}
	if out.Days, err = s.sortierteTage(now); err != nil {
		sendJSON(w, 500, apiError{Error: fehlertext(err)})
		return
	}
	neu, g, err := s.neuSortiert(now)
	if err != nil {
		sendJSON(w, 500, apiError{Error: fehlertext(err)})
		return
	}
	gefiled, from, upTo, err := s.neuGefiled(g, now)
	if err != nil {
		sendJSON(w, 500, apiError{Error: fehlertext(err)})
		return
	}
	out.New = seitBesuch{From: neu.From, UpTo: neu.End, FiledFrom: from, FiledUpTo: upTo}
	if g != nil {
		out.New.SeenAt = g.At
	}
	for _, r := range neu.Runs {
		out.New.Count += len(r.Mails)
	}
	for _, k := range gefiled {
		out.New.Count += len(k.mails)
	}
	sendJSON(w, 200, out)
}

// laufEintraege: every run once, newest first.
func (s *server) laufEintraege() ([]laufEintrag, error) {
	hand := s.handSeit() // before the history is read: a job that ends meanwhile stands in there
	status := func(runID string) string {
		if hand != "" && runID >= hand {
			return "running"
		}
		return "done"
	}
	bewegt, err := sorter.ListRuns(s.StateDir, 1<<30)
	if err != nil {
		return nil, err
	}
	log := map[sorter.RunKey]*sorter.Run{}
	for _, r := range bewegt {
		log[sorter.RunKey{Account: r.Account, RunID: r.RunID}] = r
	}
	ziele, out := s.zielNamen(), []laufEintrag{}
	imBackup, logBackup, err := s.laeufeImBackup(ziele)
	if err != nil {
		return nil, err
	}
	for _, l := range s.laeufeListe() {
		e := laufEintrag{At: l.At, Trigger: l.Trigger, Agent: l.Agent, Status: l.Status, Backup: l.Backup, Deleted: l.Deleted, Pending: l.Pending, Errors: l.Errors, Accounts: []laufKonto{}}
		var seine []*sorter.Run
		for _, x := range l.Sort {
			k := laufKonto{Account: x.Account, RunID: x.RunID, Moved: x.Moved}
			schluessel := sorter.RunKey{Account: x.Account, RunID: x.RunID}
			if r := log[schluessel]; r != nil {
				k.Moved, k.NoID, k.Undone = r.Count, r.NoID, r.Undone
				seine = append(seine, r)
				delete(log, schluessel)
			}
			e.Accounts, e.Moved = append(e.Accounts, k), e.Moved+k.Moved
		}
		e.Folders = ziele.zahlen(seine)
		for _, x := range l.Resort {
			r := sorter.RunKey{Account: x.Account, RunID: x.RunID}
			if b, ok := logBackup[r]; ok {
				e.InBackup = append(e.InBackup, b)
				delete(logBackup, r)
			}
		}
		out = append(out, e)
	}
	// A sync stands in the history only once it is through: until then its accounts are one row here already
	if k := s.kurzUnterwegs(); k != nil && !slices.ContainsFunc(s.laeufeListe(), func(l Lauf) bool { return l.ID == k.ID }) {
		e := laufEintrag{At: k.StartedAt, Trigger: k.Trigger, Status: "running", Accounts: []laufKonto{}}
		var seine []*sorter.Run
		for _, r := range bewegt {
			schluessel := sorter.RunKey{Account: r.Account, RunID: r.RunID}
			if log[schluessel] == nil || r.ByOwner == r.Count || parseZeit(r.RunID).Before(parseZeit(k.StartedAt)) {
				continue
			}
			e.Accounts = append(e.Accounts, laufKonto{Account: r.Account, RunID: r.RunID, Moved: r.Count, NoID: r.NoID, Undone: r.Undone})
			e.Moved += r.Count
			seine = append(seine, r)
			delete(log, schluessel)
		}
		e.Folders = ziele.zahlen(seine)
		for _, r := range imBackup {
			if b, ok := logBackup[r]; ok && !parseZeit(r.RunID).Before(parseZeit(k.StartedAt)) {
				e.InBackup = append(e.InBackup, b)
				delete(logBackup, r)
			}
		}
		out = append(out, e)
	}
	for _, r := range imBackup {
		if b, ok := logBackup[r]; ok {
			out = append(out, laufEintrag{At: r.RunID, Status: status(r.RunID), Folders: []ordnerZahl{}, Accounts: []laufKonto{}, InBackup: []kontoImBackup{b}})
		}
	}
	for _, r := range bewegt {
		if log[sorter.RunKey{Account: r.Account, RunID: r.RunID}] == nil {
			continue // it stands in the history
		}
		e := laufEintrag{At: r.RunID, Status: status(r.RunID), Moved: r.Count, Folders: ziele.zahlen([]*sorter.Run{r}),
			Accounts: []laufKonto{{Account: r.Account, RunID: r.RunID, Moved: r.Count, NoID: r.NoID, Undone: r.Undone}}}
		if r.ByOwner == r.Count {
			e.Trigger = vonHandVerschoben
		} else if r.Between {
			e.Trigger = vonZwischendurch
		}
		out = append(out, e)
	}
	s.nochOffenImBackup(out)
	if err := s.festNachMethode(out); err != nil {
		return nil, err
	}
	slices.SortStableFunc(out, func(a, b laufEintrag) int { return parseZeit(b.At).Compare(parseZeit(a.At)) })
	return out, nil
}

// festNachMethode: which runs cannot be undone because the method of the account is another one by now.
func (s *server) festNachMethode(l []laufEintrag) error {
	konten, err := s.Accounts.List()
	if err != nil {
		return err
	}
	fest := map[string]string{}
	for _, k := range konten {
		if !k.Sorter.Enabled {
			fest[k.Name] = k.MethodText()
		}
	}
	for _, e := range l {
		for i := range e.Accounts {
			if k := &e.Accounts[i]; k.RunID != "" && k.Undone == nil {
				k.Locked = fest[k.Account]
			}
		}
	}
	return nil
}

func (s *server) nochOffenImBackup(l []laufEintrag) {
	if s.Backup == nil {
		return
	}
	dataDir, err := s.dataDir()
	if err != nil {
		return
	}
	offen := map[string]map[string]int{}
	for _, e := range l {
		for i := range e.Accounts {
			k := &e.Accounts[i]
			if _, ok := offen[k.Account]; !ok {
				offen[k.Account] = backup.StillOpen(dataDir, k.Account)
			}
			k.BackupOpen = offen[k.Account][k.RunID]
		}
	}
}

// laeufeImBackup: the runs that sorted the backup, newest first, and what they did. Those of an account that is not backed up any more are
// left out, nobody can undo them.
func (s *server) laeufeImBackup(z zielNamen) (keys []sorter.RunKey, byKey map[sorter.RunKey]kontoImBackup, err error) {
	byKey = map[sorter.RunKey]kontoImBackup{}
	if s.Backup == nil {
		return nil, byKey, nil
	}
	runs, err := s.resortLaeufe(0)
	if err != nil {
		return nil, nil, err
	}
	for _, r := range runs {
		n := map[string]int{}
		for _, dest := range r.Dests.Keys() {
			n[z.wort(dest)] += r.Dests.Get(dest)
		}
		k := sorter.RunKey{Account: r.Account, RunID: r.RunID}
		keys = append(keys, k)
		byKey[k] = kontoImBackup{LaufImBackup{r.Account, r.RunID, r.Count}, nachGroesse(n), r.Undone, r.Compare}
	}
	return keys, byKey, nil
}

// zahlen: the mails of these runs by target folder, one name for all accounts, the largest first.
func (z zielNamen) zahlen(runs []*sorter.Run) []ordnerZahl {
	n := map[string]int{}
	for _, r := range runs {
		for _, dest := range r.Dests.Keys() {
			n[z.wort(dest)] += r.Dests.Get(dest)
		}
	}
	return nachGroesse(n)
}

func nachGroesse(n map[string]int) []ordnerZahl {
	out := []ordnerZahl{}
	for f, c := range n {
		out = append(out, ordnerZahl{f, c})
	}
	slices.SortFunc(out, func(a, b ordnerZahl) int { return cmp.Or(cmp.Compare(b.N, a.N), cmp.Compare(a.Folder, b.Folder)) })
	return out
}

// sortierteTage: what was sorted on each of the last days: moved on the server, from the log of the moves, and filed in the backup, from its logs. A run
// counts for the day it began on.
func (s *server) sortierteTage(now time.Time) ([]sortierterTag, error) {
	heute := tagesbeginn(now)
	tage, platz := []sortierterTag{}, map[string]int{}
	for i := range tageImDiagramm {
		d := heute.AddDate(0, 0, i+1-tageImDiagramm).Format(ymd)
		platz[d] = i
		tage = append(tage, sortierterTag{Date: d})
	}
	ziele, n := s.zielNamen(), make([]map[string]int, tageImDiagramm)
	for i := range n {
		n[i] = map[string]int{}
	}
	runs, err := sorter.MovedSince(s.StateDir, heute.AddDate(0, 0, 1-tageImDiagramm))
	if err != nil {
		return nil, err
	}
	for _, r := range runs {
		if r.Undone {
			continue
		}
		if i, ok := platz[parseZeit(r.RunID).Local().Format(ymd)]; ok {
			tage[i].Count += r.Count
			for dest, c := range r.Dests {
				n[i][ziele.wort(dest)] += c
			}
		}
	}
	gefiled, err := s.gefiledSeit(heute.AddDate(0, 0, 1-tageImDiagramm).UTC().Format(zeitImProtokoll))
	if err != nil {
		return nil, err
	}
	for _, k := range gefiled {
		for _, m := range k.mails {
			if i, ok := platz[parseZeit(m.At).Local().Format(ymd)]; ok {
				tage[i].Count++
				n[i][ziele.wort(m.Folder())]++
			}
		}
	}
	for i := range tage {
		tage[i].Folders = nachGroesse(n[i])
	}
	return tage, nil
}
