package server

import (
	"cmp"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"time"

	"mail-tools/internal/backup"
	"mail-tools/internal/lang"
	"mail-tools/internal/sorter"
)

// --- Up to where the owner has seen what was sorted, in seen.json in the data folder. The mark is a place in
// moves.jsonl, namely the end of what the page had read when it showed the mails, and never the time of the click: what a
// run moved in between counts the next time. Only „Ansehen“ on the overview moves it, once the list of these mails is there.
//
// What the rules filed in the backup („Backup sortieren“) counts too. Each account has a log of its own for that, so there the mark is the time of the last
// mail the page had read, not a place.

// Gesehen is the content of seen.json.
type Gesehen struct {
	UpTo  int64  `json:"upTo"`            // offset in moves.jsonl
	Filed string `json:"filed,omitempty"` // time of the last mail filed in the backup; empty: from before they were counted, then At
	At    string `json:"at"`              // when the owner looked, only to show it
}

type gesehenZustand struct{ mu sync.Mutex }

// gesehenLesen: nil until the owner has looked for the first time, and also if the file cannot be read or the mark does
// not fit the log (another one was put in its place). Then the count starts with the current day again.
func (s *server) gesehenLesen() (*Gesehen, error) {
	if s.GesehenFile == "" {
		return nil, nil
	}
	s.gesehen.mu.Lock()
	defer s.gesehen.mu.Unlock()
	return s.gesehenLaden()
}

// gesehenLaden: call under s.gesehen.mu.
func (s *server) gesehenLaden() (*Gesehen, error) {
	b, err := os.ReadFile(s.GesehenFile)
	if err != nil {
		return nil, nil
	}
	var g Gesehen
	if json.Unmarshal(b, &g) != nil || g.At == "" {
		return nil, nil
	}
	err = sorter.CheckPlace(s.StateDir, g.UpTo)
	if errors.Is(err, sorter.ErrNoSuchPlace) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &g, nil
}

// neuSortiert: what was sorted since the mark, without one since the first run of the current day.
func (s *server) neuSortiert(now time.Time) (*sorter.NewMoves, *Gesehen, error) {
	g, err := s.gesehenLesen()
	if err != nil {
		return nil, nil, err
	}
	var from int64
	if g != nil {
		from = g.UpTo
	} else if from, err = sorter.PlaceOfDay(s.StateDir, tagesbeginn(now)); err != nil {
		return nil, nil, err
	}
	m, err := sorter.MovesFrom(s.StateDir, from)
	return m, g, err
}

// kontoGefiled: what the rules filed in the backup of one account, in the order of the log.
type kontoGefiled struct {
	account string
	mails   []backup.Filed
}

// gefiledSeit: what was filed in the backups after that moment, by account.
func (s *server) gefiledSeit(after string) (out []kontoGefiled, err error) {
	if s.Backup == nil {
		return nil, nil
	}
	dataDir, err := s.dataDir()
	if err != nil {
		return nil, err
	}
	list, err := s.Backup.BackupAccounts()
	if err != nil {
		return nil, err
	}
	for _, k := range list {
		mails, err := backup.FiledSince(dataDir, k.Name, after)
		if err != nil {
			return nil, err
		}
		if len(mails) > 0 {
			out = append(out, kontoGefiled{k.Name, mails})
		}
	}
	return out, nil
}

// neuGefiled: the same since the mark, without one since the beginning of the day. from and upTo: for the page, as sorted.from and sorted.upTo.
func (s *server) neuGefiled(g *Gesehen, now time.Time) (l []kontoGefiled, from, upTo string, err error) {
	if g != nil {
		from = cmp.Or(g.Filed, g.At)
	} else {
		from = tagesbeginn(now).UTC().Format(zeitImProtokoll)
	}
	l, err = s.gefiledSeit(from)
	upTo = from
	for _, k := range l {
		upTo = max(upTo, k.mails[len(k.mails)-1].At)
	}
	return l, from, upTo, err
}

const zeitImProtokoll = "2006-01-02T15:04:05.000Z"

// gesehenPost: the list behind „Ansehen“ is shown, with the place the page had shown (sorted.upTo and sorted.filedUpTo of the overview).
func (s *server) gesehenPost(w http.ResponseWriter, r *http.Request) {
	var b struct {
		UpTo  *int64
		Filed string
	}
	if err := body(r, &b); err != nil || b.UpTo == nil || b.Filed != "" && parseZeit(b.Filed).IsZero() {
		sendJSON(w, 400, apiError{Error: lang.T("Es fehlt, bis wohin die Seite die Mails gezeigt hat.")})
		return
	}
	err := s.gesehenSetzen(*b.UpTo, b.Filed)
	if errors.Is(err, sorter.ErrNoSuchPlace) {
		sendJSON(w, 400, apiError{Error: lang.T("Die Seite zeigt einen Stand, den es nicht mehr gibt. Seite neu laden.")})
		return
	}
	if err != nil {
		sendJSON(w, 500, apiError{Error: fehlertext(err)})
		return
	}
	sendJSON(w, 200, map[string]any{"ok": true})
}

func (s *server) gesehenSetzen(upTo int64, filed string) error {
	if s.GesehenFile == "" {
		return lang.Error("Kein Datenordner, um sich zu merken, was du gesehen hast.")
	}
	if err := sorter.CheckPlace(s.StateDir, upTo); err != nil {
		return err
	}
	s.gesehen.mu.Lock()
	defer s.gesehen.mu.Unlock()
	alt, err := s.gesehenLaden()
	if err != nil {
		return err
	}
	if alt != nil {
		upTo, filed = max(upTo, alt.UpTo), max(filed, alt.Filed) // a page left open for long does not take the mark back
	}
	out, err := json.MarshalIndent(Gesehen{UpTo: upTo, Filed: filed, At: isoNow()}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.GesehenFile), 0o755); err != nil {
		return err
	}
	tmp := s.GesehenFile + ".tmp"
	if err := os.WriteFile(tmp, append(out, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.GesehenFile)
}

// sorterMailsSeit: the mails behind the number on the overview (?seit=<sorted.from>), by run and without undone runs. A run
// of which only a part came after the place says how many mails it moved in all. filed (&backup=<sorted.filedFrom>): with those filed in the backup.
func (s *server) sorterMailsSeit(w http.ResponseWriter, seit, filed string) {
	from, err := strconv.ParseInt(seit, 10, 64)
	if err != nil {
		sendJSON(w, 400, apiError{Error: lang.T("Die Stelle im Protokoll ist keine Zahl.")})
		return
	}
	m, err := sorter.MovesFrom(s.StateDir, from)
	if errors.Is(err, sorter.ErrNoSuchPlace) {
		sendJSON(w, 400, apiError{Error: fehlertext(err)})
		return
	}
	out := []laufMails{}
	if err == nil && len(m.Runs) > 0 {
		var ganz []*sorter.MovedRun
		oldest := slices.MinFunc(m.Runs, func(a, b *sorter.RunMails) int { return parseZeit(a.RunID).Compare(parseZeit(b.RunID)) })
		ganz, err = sorter.MovedSince(s.StateDir, parseZeit(oldest.RunID))
		total := map[sorter.RunKey]int{}
		for _, r := range ganz {
			total[sorter.RunKey{Account: r.Account, RunID: r.RunID}] = r.Count
		}
		ziele := s.zielNamen()
		for _, l := range slices.Backward(m.Runs) { // newest first
			o := ziele.lauf(l)
			o.Total = max(total[l.RunKey], len(o.Mails))
			out = append(out, o)
		}
	}
	if err == nil && filed != "" {
		var l []laufMails
		l, err = s.gefiledMails(filed)
		out = append(out, l...)
	}
	if err != nil {
		sendJSON(w, 500, apiError{Error: fehlertext(err)})
		return
	}
	sendJSON(w, 200, out)
}

const gefiledMax = 1000 // mails of an account in the list; the first run files a whole mailbox, and each one is a file to open

// gefiledMails: the mails filed in the backups after that moment, one entry per account, the newest first.
func (s *server) gefiledMails(after string) ([]laufMails, error) {
	konten, err := s.gefiledSeit(after)
	if err != nil || len(konten) == 0 {
		return nil, err
	}
	dataDir, err := s.dataDir()
	if err != nil {
		return nil, err
	}
	ziele, out := s.zielNamen(), []laufMails{}
	for _, k := range konten {
		neueste := k.mails[max(0, len(k.mails)-gefiledMax):]
		heads, err := backup.FiledHeads(dataDir, k.account, neueste)
		if err != nil {
			return nil, err
		}
		o := laufMails{Account: k.account, Filed: true, Total: len(k.mails), Mails: []laufMail{}}
		for i, m := range slices.Backward(neueste) {
			o.Mails = append(o.Mails, laufMail{Folder: ziele.name(m.Folder()), Rule: m.Rule, From: heads[i].From, Subject: heads[i].Subject, MessageID: heads[i].MessageID})
		}
		out = append(out, o)
	}
	return out, nil
}
