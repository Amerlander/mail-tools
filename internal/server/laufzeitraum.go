package server

import (
	"cmp"
	"net/http"
	"slices"
	"strings"
	"time"

	"mail-tools/internal/lang"
	"mail-tools/internal/sorter"
)

// --- The rows of the list of runs (laufliste.go). A run somebody started has a row of its own, however old it is. All others are put together: the last
// tageEinzeln days are one row each, what is older is one row a month. A schedule for every hour and the mails sorted as they come in would else make dozens
// of rows a day. „Ansehen“ of such a row asks for its days (?zeitraum=<from>..<to>) and lists each run, with undo.

const (
	tageEinzeln = 7 // today included
	ymd         = "2006-01-02"
)

// laufZeitraum: what a row says beyond a laufEintrag if it stands for several runs. In a day the accounts and what moved in the backup are still those of each
// run, the newest first, so that undo can take them back; in a month they are added up, for there each run is taken back by itself.
type laufZeitraum struct {
	From   string           `json:"from"` // its days, both included (JJJJ-MM-TT)
	To     string           `json:"to"`
	Month  bool             `json:"month,omitempty"`
	First  string           `json:"first"` // when the first run began; At of the row is the last one
	Runs   int              `json:"runs"`
	Undone int              `json:"undone,omitempty"` // runs taken back, in one account at least
	Open   bool             `json:"open,omitempty"`   // some of what moved was not taken back
	Filed  int              `json:"filed,omitempty"`  // new mails the rules filed in the backup (LaufSicherung)
	Errors []zeitraumFehler `json:"errors,omitempty"` // of a day: each once, the latest first
}

type zeitraumFehler struct {
	LaufFehler
	N  int    `json:"n"`
	At string `json:"at"` // the last time
}

func (z *laufZeitraum) filed() int {
	if z == nil {
		return 0
	}
	return z.Filed
}

// vonSelbst: nobody started this run, or nobody knows who did (the command line, or older than the history). One under way stands alone until it is through.
func (l *laufEintrag) vonSelbst() bool {
	return l.Status != "running" && (l.Trigger == "" || l.Trigger == VonZeitplan || l.Trigger == vonZwischendurch)
}

// zeitraumVon: the day of this time, or its month without the days that have a row of their own. The days are both included.
func zeitraumVon(t, now time.Time) (from, to time.Time, month bool) {
	tag, ab := tagesbeginn(t), tagesbeginn(now).AddDate(0, 0, 1-tageEinzeln)
	if !tag.Before(ab) {
		return tag, tag, false
	}
	from = time.Date(tag.Year(), tag.Month(), 1, 0, 0, 0, 0, time.Local)
	to = from.AddDate(0, 1, -1)
	if !to.Before(ab) {
		to = ab.AddDate(0, 0, -1)
	}
	return from, to, true
}

// nachZeitraum puts the runs nobody started together (alle: newest first). Such a row stands where its newest run did; a run alone in its time stays as it is.
func nachZeitraum(alle []laufEintrag, now time.Time) []laufEintrag {
	type gruppe struct {
		laufZeitraum
		platz int
		runs  []laufEintrag
	}
	out, gruppen := []laufEintrag{}, map[string]*gruppe{}
	for _, l := range alle {
		if !l.vonSelbst() {
			out = append(out, l)
			continue
		}
		from, to, month := zeitraumVon(parseZeit(l.At), now)
		key := from.Format(ymd) + ".." + to.Format(ymd)
		g := gruppen[key]
		if g == nil {
			g = &gruppe{laufZeitraum: laufZeitraum{From: from.Format(ymd), To: to.Format(ymd), Month: month}, platz: len(out)}
			gruppen[key] = g
			out = append(out, l)
		}
		g.runs = append(g.runs, l)
	}
	for _, g := range gruppen {
		if len(g.runs) > 1 {
			out[g.platz] = zeitraumZeile(g.laufZeitraum, g.runs)
		}
	}
	return out
}

// zeitraumZeile: one row for these runs, the newest first.
func zeitraumZeile(z laufZeitraum, runs []laufEintrag) laufEintrag {
	letzter := runs[0]
	z.Runs, z.First = len(runs), runs[len(runs)-1].At
	e := laufEintrag{At: letzter.At, Status: letzter.Status, Accounts: []laufKonto{}, Deleted: summeGeloescht(runs), Period: &z}
	ordner, jeKonto, imBackup := map[string]int{}, map[string]*laufKonto{}, []kontoImBackup{}
	var konten []string
	for _, l := range runs {
		e.Moved += l.Moved
		for _, f := range l.Folders {
			ordner[f.Folder] += f.N
		}
		zurueck := false
		for _, k := range l.Accounts {
			s := jeKonto[k.Account]
			if s == nil {
				s = &laufKonto{Account: k.Account}
				jeKonto[k.Account] = s
				konten = append(konten, k.Account)
			}
			s.Moved += k.Moved
			s.BackupOpen += k.BackupOpen
			if k.RunID == "" || k.Moved == 0 {
				continue
			}
			zurueck = zurueck || k.Undone != nil
			z.Open = z.Open || k.Undone == nil
			if !z.Month {
				e.Accounts = append(e.Accounts, k)
			}
		}
		for _, k := range l.InBackup {
			zurueck = zurueck || k.Undone != nil
			z.Open = z.Open || k.Undone == nil && k.Moved > 0
			imBackup = append(imBackup, k)
		}
		if zurueck {
			z.Undone++
		}
		if !z.Month {
			z.fehlerVon(l)
			if len(e.Backup) == 0 {
				e.Backup = l.Backup
			}
		}
		for _, b := range l.Backup {
			z.Filed += b.Filed
		}
	}
	for _, name := range konten {
		if z.Month || jeKonto[name].Moved == 0 { // in a day those that moved something are there with each run
			e.Accounts = append(e.Accounts, *jeKonto[name])
		}
	}
	slices.SortStableFunc(e.Accounts, func(a, b laufKonto) int {
		return cmp.Or(cmp.Compare(jeKonto[b.Account].Moved, jeKonto[a.Account].Moved), strings.Compare(a.Account, b.Account))
	})
	e.Folders, e.InBackup = nachGroesse(ordner), imBackup
	switch {
	case z.Month:
		e.Status, e.InBackup = "done", summeImBackup(imBackup)
	case len(letzter.Errors) > 0:
		e.Status = "error"
	}
	return e
}

func (z *laufZeitraum) fehlerVon(l laufEintrag) {
	for _, f := range l.Errors {
		if i := slices.IndexFunc(z.Errors, func(x zeitraumFehler) bool { return x.LaufFehler == f }); i >= 0 {
			z.Errors[i].N++
		} else {
			z.Errors = append(z.Errors, zeitraumFehler{f, 1, l.At})
		}
	}
}

// summeImBackup adds up what several runs moved in the backup, by account, matching with the mailbox apart from the rules.
func summeImBackup(runs []kontoImBackup) []kontoImBackup {
	type wer struct {
		account string
		compare bool
	}
	var reihe []wer
	n, ordner := map[wer]int{}, map[wer]map[string]int{}
	for _, k := range runs {
		w := wer{k.Account, k.Compare}
		if ordner[w] == nil {
			ordner[w] = map[string]int{}
			reihe = append(reihe, w)
		}
		n[w] += k.Moved
		for _, f := range k.Folders {
			ordner[w][f.Folder] += f.N
		}
	}
	var out []kontoImBackup
	for _, w := range reihe {
		out = append(out, kontoImBackup{LaufImBackup: LaufImBackup{Account: w.account, Moved: n[w]}, Folders: nachGroesse(ordner[w]), Compare: w.compare})
	}
	return out
}

// sorterMailsZeitraum: what the runs nobody started moved on these days (<from>..<to>, both included), the newest run first. A run that moved mails in the
// backup alone is an entry without mails, with what it did there (InBackup).
func (s *server) sorterMailsZeitraum(w http.ResponseWriter, zeitraum string) {
	a, b, _ := strings.Cut(zeitraum, "..")
	from, err := time.ParseInLocation(ymd, a, time.Local)
	to, err2 := time.ParseInLocation(ymd, b, time.Local)
	if err != nil || err2 != nil || to.Before(from) {
		sendJSON(w, 400, apiError{Error: lang.T("Den Zeitraum gibt es nicht. Bitte über „Frühere Läufe“ öffnen.")})
		return
	}
	alle, err := s.laufEintraege()
	if err != nil {
		sendJSON(w, 500, apiError{Error: fehlertext(err)})
		return
	}
	var keys []sorter.RunKey
	imBackup := []laufMails{}
	for _, l := range alle {
		if t := parseZeit(l.At); !l.vonSelbst() || t.Before(from) || !t.Before(to.AddDate(0, 0, 1)) {
			continue
		}
		for _, k := range l.Accounts {
			if k.RunID != "" && k.Moved > 0 {
				keys = append(keys, sorter.RunKey{Account: k.Account, RunID: k.RunID})
			}
		}
		for _, k := range l.InBackup {
			imBackup = append(imBackup, laufMails{Account: k.Account, RunID: k.RunID, Undone: k.Undone != nil, Mails: []laufMail{}, InBackup: &k})
		}
	}
	runs, err := sorter.MailsOf(s.StateDir, keys)
	if err != nil {
		sendJSON(w, 500, apiError{Error: fehlertext(err)})
		return
	}
	ziele, out := s.zielNamen(), []laufMails{}
	for _, l := range runs {
		out = append(out, ziele.lauf(l))
	}
	sendJSON(w, 200, append(out, imBackup...))
}

// handSeit: since when a job of the page or of an agent moves mails, "" without one. The history has it only once it is through, and until then what it has
// moved must not count as moved by itself.
func (s *server) handSeit() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case s.job != nil && s.job.Status == "running" && s.job.Kind == "apply":
		return s.job.StartedAt
	case s.resortRunning() && s.resortJob.Kind == "apply":
		return s.resortJob.StartedAt
	case s.Backup != nil && s.Backup.IsRunning():
		if j := s.Backup.Job(); j != nil {
			return j.StartedAt
		}
	}
	return ""
}
