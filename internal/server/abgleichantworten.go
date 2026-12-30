package server

import (
	"errors"
	"net/http"
	"slices"
	"time"

	"mail-tools/internal/accounts"
	"mail-tools/internal/backup"
)

// --- What becomes of the answers to the questions of the full match (abgleich.go). Each of them matches its mailbox. The owner may answer one after the other
// without waiting: while something else is under way an answer waits here, and it goes on by itself as soon as that is done.
//
// GET /api/backup/match/answers lists them, in the order they came. The list is only in memory. „move“ and „gone“ are also written down with the backup, so that
// after a restart the next run does them.

const (
	answerWaiting = "waiting"
	answerRunning = "running"
	answerDone    = "done"

	answerShown = 10 * time.Minute // so long the interface can ask what came of it
)

var answerPace = 300 * time.Millisecond // between two looks whether it can go on

// matchAnswer is one mailbox whose question was answered.
type matchAnswer struct {
	Account string `json:"account"`
	Answer  string `json:"answer"` // move, gone, look
	N       int    `json:"n"`      // the mails the question was about
	State   string `json:"state"`

	// Once it is done
	Match     *backup.MatchResult `json:"match,omitempty"`
	Clear     *backup.Cleared     `json:"clear,omitempty"` // what the deletion period did after it
	Error     string              `json:"error,omitempty"`
	Cancelled bool                `json:"cancelled,omitempty"`

	at   time.Time // answered, later: done
	opts backup.RunOptions
	job  *backup.Job // while it is running
}

func (s *server) matchAnswers(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.answersTidy()
	out := make([]matchAnswer, 0, len(s.answers))
	for _, a := range s.answers {
		out = append(out, *a)
	}
	sendJSON(w, 200, out)
}

// answersTidy ends the answer whose match has just finished and forgets what was done a while ago. Call under s.mu.
func (s *server) answersTidy() {
	for _, a := range s.answers {
		if a.job == nil {
			continue
		}
		select {
		case <-a.job.Done():
			a.end(nil)
		default:
		}
	}
	s.answers = slices.DeleteFunc(s.answers, func(a *matchAnswer) bool { return a.State == answerDone && time.Since(a.at) > answerShown })
}

// answersOpen: does an answer still wait, or is one being carried out? Call under s.mu.
func (s *server) answersOpen() bool {
	return slices.ContainsFunc(s.answers, func(a *matchAnswer) bool { return a.State != answerDone })
}

// answered: the accounts whose question is not to be asked while its answer is carried out.
func (s *server) answered() map[string]bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.answersTidy()
	out := map[string]bool{}
	for _, a := range s.answers {
		if a.State != answerDone {
			out[a.Account] = true
		}
	}
	return out
}

// answerNow matches the mailbox at once, or puts the answer behind those that wait (nil). An account whose answer is on its way already is not matched twice.
func (s *server) answerNow(k accounts.Account, answer string, n int) (*backup.Job, error) {
	a := &matchAnswer{Account: k.Name, Answer: answer, N: n, State: answerWaiting, at: time.Now(), opts: backup.RunOptions{Accounts: []string{k.Name}, Mode: "voll"}}
	s.mu.Lock()
	s.answersTidy()
	if slices.ContainsFunc(s.answers, func(x *matchAnswer) bool { return x.Account == k.Name && x.State != answerDone }) {
		s.mu.Unlock()
		return nil, nil
	}
	s.answers = append(slices.DeleteFunc(s.answers, func(x *matchAnswer) bool { return x.Account == k.Name }), a)
	under := s.answering
	s.answering = true
	s.mu.Unlock()

	if under {
		return nil, nil // whoever carries out the others comes to this one, too
	}
	var j *backup.Job
	var err error
	if !s.kurzLaeuft() {
		if j, err = s.answerStart(a); err != nil {
			s.mu.Lock()
			s.answers = slices.DeleteFunc(s.answers, func(x *matchAnswer) bool { return x == a })
			s.mu.Unlock()
		}
	}
	go s.answersCarryOut(j) // also for those that came in meanwhile
	return j, err
}

// answerStart starts the match of an answer; nil: something else is under way.
func (s *server) answerStart(a *matchAnswer) (*backup.Job, error) {
	j, err := s.startBackup(a.opts)
	var se *backup.StatusError
	if errors.As(err, &se) && se.Status == 409 {
		return nil, nil
	}
	if err == nil {
		s.mu.Lock()
		a.State, a.job = answerRunning, j
		s.mu.Unlock()
	}
	return j, err
}

// answersCarryOut does what waits, one after the other; there is only one at a time (answering). j: the match that is under way already, or nil.
func (s *server) answersCarryOut(j *backup.Job) {
	for {
		if j != nil {
			<-j.Done()
			j = nil
		}
		s.mu.Lock()
		s.answersTidy()
		i := slices.IndexFunc(s.answers, func(x *matchAnswer) bool { return x.State == answerWaiting })
		if i < 0 {
			s.answering = false
			s.mu.Unlock()
			return
		}
		a := s.answers[i]
		busy := s.belegtOderIndex() != ""
		s.mu.Unlock()
		if !busy && !s.kurzLaeuft() {
			if s.answerOvertaken(a) { // a run of the schedule came first and has matched it
				s.answerEnd(a, nil)
				continue
			}
			var err error
			if j, err = s.answerStart(a); err != nil {
				s.answerEnd(a, err)
				continue
			}
		}
		if j == nil {
			time.Sleep(answerPace)
		}
	}
}

// answerOvertaken: was everything in this mailbox matched since the answer?
func (s *server) answerOvertaken(a *matchAnswer) bool {
	dir, err := s.dataDir()
	if err != nil {
		return false
	}
	k, err := s.Accounts.Get(a.Account)
	if err != nil {
		return false
	}
	m, err := backup.ReadMatch(dir, k)
	return err == nil && m.Preview == nil && m.Missing == nil && parseZeit(m.MatchedAt).After(a.at)
}

func (s *server) answerEnd(a *matchAnswer, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a.end(err)
}

// end writes down what came of it. Call under s.mu, and once its job is done.
func (a *matchAnswer) end(err error) {
	j := a.job
	a.State, a.at, a.job = answerDone, time.Now(), nil
	switch {
	case err != nil:
		a.Error = fehlertext(err)
	case j != nil:
		a.Cancelled = j.Status == "cancelled"
		if len(j.Accounts) > 0 {
			x := j.Accounts[0]
			if a.Match, a.Clear = x.Match, x.Clear; x.Error != nil {
				a.Error = *x.Error
			}
		}
	}
}
