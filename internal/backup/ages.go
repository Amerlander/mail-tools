package backup

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"time"
)

// How old the mails of the backup are and what space they take, so that the owner sees before choosing a period what it would free. Counted from the records of
// the files (filestate.go), by the date the periods go by (mailTime): no folder is walked, and the copy is not asked.

// AgeSum counts mails with the size of all their files. Here: those in the backup folder, the others are only in the second copy (cold.go).
type AgeSum struct {
	Mails     int   `json:"mails"`
	Bytes     int64 `json:"bytes"`
	Here      int   `json:"here"`
	HereBytes int64 `json:"hereBytes"`
}

func (s *AgeSum) add(o AgeSum) {
	s.Mails += o.Mails
	s.Bytes += o.Bytes
	s.Here += o.Here
	s.HereBytes += o.HereBytes
}

// AgeYear: the mails of one year.
type AgeYear struct {
	Year int `json:"year"`
	AgeSum
}

// AgeLimit: the mails that are older than so many months.
type AgeLimit struct {
	Months int `json:"months"`
	AgeSum
}

// Ages of all mails, all accounts together.
type Ages struct {
	AgeSum
	Years []AgeYear  `json:"years"` // oldest first, only those with mails
	Older []AgeLimit `json:"older"`
}

// ageLimits: every period the page „Backup“ offers for this computer or the last place.
var ageLimits = []int{1, 3, 6, 12, 24, 36, 60, 120}

// agesWhileMoving: while mails leave or come back the records change all the time, and reading them takes a moment with tens of thousands of mails.
const agesWhileMoving = 20 * time.Second

type accountAges struct {
	key   string
	at    time.Time
	all   AgeSum
	years map[int]AgeSum
	older map[int]AgeSum
}

func (m MailState) size() (n int64) {
	for _, f := range m.Files {
		n += f.Size
	}
	return n
}

// agesOf reads the records of an account only if they, the day or the period have changed.
func (u *Upkeep) agesOf(dataDir, account string) (*accountAges, error) {
	limits, now, keep := ageLimits, u.c.Now(), u.copySettings().KeepMonths
	if keep > 0 && !slices.Contains(limits, keep) { // set through the API
		limits = append(slices.Clone(limits), keep)
	}
	u.mu.Lock()
	busy := u.run != nil
	u.mu.Unlock()
	u.agesMu.Lock()
	defer u.agesMu.Unlock()
	settings := fmt.Sprintf("%s %s %d ", dataDir, ymd(now), keep)
	key := settings + stampOf(dataDir, account)
	if a := u.ages[account]; a != nil && (a.key == key || busy && len(a.key) > len(settings) && a.key[:len(settings)] == settings && time.Since(a.at) < agesWhileMoving) {
		return a, nil
	}
	states, err := LoadStates(StatesFileFor(dataDir, account))
	if err != nil {
		return nil, err
	}
	a := &accountAges{key: key, at: time.Now(), years: map[int]AgeSum{}, older: map[int]AgeSum{}}
	for _, m := range states.All() {
		one := AgeSum{Mails: 1, Bytes: m.size()}
		if !m.cold {
			one.Here, one.HereBytes = 1, one.Bytes
		}
		a.all.add(one)
		y := mailTime(m, now).Year()
		of := a.years[y]
		of.add(one)
		a.years[y] = of
		for _, n := range limits {
			if !keepsHot(m, n, now) {
				of := a.older[n]
				of.add(one)
				a.older[n] = of
			}
		}
	}
	if u.ages == nil {
		u.ages = map[string]*accountAges{}
	}
	u.ages[account] = a
	return a, nil
}

// Ages of what is in the backup, here or only in the second copy.
func (u *Upkeep) Ages() (Ages, error) {
	out := Ages{Years: []AgeYear{}, Older: []AgeLimit{}}
	dd, err := u.c.DataDir()
	if err != nil {
		return out, err
	}
	names, err := backupAccountNames(dd.Path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return out, err
	}
	years, older := map[int]AgeSum{}, map[int]AgeSum{}
	for _, n := range names {
		a, err := u.agesOf(dd.Path, n)
		if err != nil {
			return out, err
		}
		out.AgeSum.add(a.all)
		for y, s := range a.years {
			of := years[y]
			of.add(s)
			years[y] = of
		}
		for l, s := range a.older {
			of := older[l]
			of.add(s)
			older[l] = of
		}
	}
	for y, s := range years {
		out.Years = append(out.Years, AgeYear{y, s})
	}
	for l, s := range older {
		out.Older = append(out.Older, AgeLimit{l, s})
	}
	slices.SortFunc(out.Years, func(a, b AgeYear) int { return a.Year - b.Year })
	slices.SortFunc(out.Older, func(a, b AgeLimit) int { return a.Months - b.Months })
	return out, nil
}
