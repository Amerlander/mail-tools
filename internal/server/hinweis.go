package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"mail-tools/internal/accounts"
	"mail-tools/internal/backup"
)

// --- After a change of the rules: how many mails that are sorted already would lie elsewhere by now. A quiet line says so on the page „Regeln“ and on the
// overview, with „Ansehen“, which leads to „Neu sortieren …“, and a way to put it away until the rules change again.
//
// The number is worked out from the backup in the background, without asking a server. It counts the mails that lie where a rule put them, on the server or in
// the backup, not those the owner filed or was asked about (backup.PlanOptions.Moved). A change is noticed by the fingerprint of the rules, so it does not matter
// who made it: the owner, an agent, the assistant or an update.
//
// rules-hint.json in the data folder: by account, for which rules there is nothing to say any more, and what was counted last.

type hinweisKonto struct {
	Settled string `json:"settled"`         // fingerprint of the rules for which nothing is to be said: they were there first, move nothing, or the owner has put it away
	Rules   string `json:"rules,omitempty"` // the rules Moves was counted with
	Place   int64  `json:"place,omitempty"` // how long the log of the moves in the backup was then: after more of them it is counted anew
	Moves   int    `json:"moves,omitempty"`
}

type hinweisZustand struct {
	mu     sync.Mutex
	zaehlt bool
	bis    time.Time // counting failed, so not again before that
}

const hinweisPause = 10 * time.Minute

// regelHinweis is what the interface shows.
type regelHinweis struct {
	Moves    int      `json:"moves"`             // 0: nothing to say
	Accounts []string `json:"accounts"`          // where they lie
	Pending  bool     `json:"pending,omitempty"` // it is being counted
}

// hinweisLaden: an unreadable file is none. Then the rules as they are now count as those that were there first. Call under s.hinweis.mu.
func (s *server) hinweisLaden() map[string]hinweisKonto {
	out := map[string]hinweisKonto{}
	if b, err := os.ReadFile(s.HinweisFile); err == nil && json.Unmarshal(b, &out) != nil {
		return map[string]hinweisKonto{}
	}
	return out
}

// hinweisSchreiben: call under s.hinweis.mu.
func (s *server) hinweisSchreiben(z map[string]hinweisKonto) error {
	b, err := json.MarshalIndent(z, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.HinweisFile), 0o755); err != nil {
		return err
	}
	tmp := s.HinweisFile + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.HinweisFile)
}

// regelHinweisJetzt says what is known, and begins to count what is not. Whatever cannot be read says so elsewhere: here it is nothing to say.
func (s *server) regelHinweisJetzt() regelHinweis {
	out := regelHinweis{Accounts: []string{}}
	if s.HinweisFile == "" || s.Backup == nil || s.Config.Rules == nil {
		return out
	}
	konten, err := s.nochmalKonten()
	if err != nil {
		return out
	}
	rs, err := s.resortRules()
	if err != nil {
		return out
	}
	s.hinweis.mu.Lock()
	defer s.hinweis.mu.Unlock()
	z, neu := s.hinweisLaden(), false
	var offen []accounts.Account
	for _, k := range konten {
		fp, err := rs.Fingerprint(k.Name)
		if err != nil {
			continue
		}
		x, da := z[k.Name]
		switch {
		case !da:
			z[k.Name], neu = hinweisKonto{Settled: fp}, true
		case fp == x.Settled:
		case fp == x.Rules && x.Place == logPlace(rs.DataDir, k.Name):
			out.Moves += x.Moves
			out.Accounts = append(out.Accounts, k.Name)
		default:
			offen = append(offen, k)
		}
	}
	if neu {
		s.hinweisSchreiben(z) // if it cannot be written, the next time tries again
	}
	if len(offen) == 0 {
		return out
	}
	out.Pending = s.hinweis.zaehlt
	if !s.hinweis.zaehlt && time.Now().After(s.hinweis.bis) {
		s.mu.Lock()
		frei := s.belegt() == "" // mails are not to move meanwhile
		s.mu.Unlock()
		out.Pending = true
		if frei {
			s.hinweis.zaehlt = true
			go s.hinweisZaehlen(offen)
		}
	}
	return out
}

func logPlace(dataDir, account string) int64 {
	fi, err := os.Stat(backup.SortlogFileFor(dataDir, account))
	if err != nil {
		return 0
	}
	return fi.Size()
}

// hinweisZaehlen counts for these accounts, one after the other.
func (s *server) hinweisZaehlen(konten []accounts.Account) {
	fertig := true
	for _, k := range konten {
		if err := s.hinweisKontoZaehlen(k); err != nil {
			fertig = false
		}
	}
	s.hinweis.mu.Lock()
	defer s.hinweis.mu.Unlock()
	if s.hinweis.zaehlt = false; !fertig {
		s.hinweis.bis = time.Now().Add(hinweisPause)
	}
}

func (s *server) hinweisKontoZaehlen(k accounts.Account) error {
	rs, err := s.resortRules()
	if err != nil {
		return err
	}
	place := logPlace(rs.DataDir, k.Name) // before: what moves while this counts makes it count anew
	senders, err := s.bekannte(k.Name)
	if err != nil {
		return err
	}
	p, err := rs.Plan(context.Background(), backup.PlanOptions{DataDir: rs.DataDir, StateDir: s.StateDir, Account: k.Name, Standard: backup.StandardFolder(k),
		Judge: s.Search.Judge(k.Name), Senders: senders, Sorted: k.Sorter.Enabled, Moved: true, Concurrency: 2})
	if err != nil {
		return err
	}
	if p.Fingerprint == nil {
		return fmt.Errorf("%s: no fingerprint", k.Name)
	}
	s.hinweis.mu.Lock()
	defer s.hinweis.mu.Unlock()
	z := s.hinweisLaden()
	x := z[k.Name]
	x.Rules, x.Place, x.Moves = *p.Fingerprint, place, p.Moves()
	if x.Moves == 0 {
		x.Settled = x.Rules
	}
	z[k.Name] = x
	return s.hinweisSchreiben(z)
}

func (s *server) regelHinweisGet(w http.ResponseWriter, r *http.Request) {
	sendJSON(w, 200, s.regelHinweisJetzt())
}

// regelHinweisWeg: POST /api/regeln/hinweis/weg, the owner has put the line away. It comes back once the rules change again.
func (s *server) regelHinweisWeg(w http.ResponseWriter, r *http.Request) {
	jetzt := s.regelHinweisJetzt()
	if jetzt.Moves > 0 {
		s.hinweis.mu.Lock()
		z := s.hinweisLaden()
		for _, name := range jetzt.Accounts {
			x := z[name]
			x.Settled = x.Rules
			z[name] = x
		}
		err := s.hinweisSchreiben(z)
		s.hinweis.mu.Unlock()
		if err != nil {
			sendJSON(w, 500, apiError{Error: fehlertext(err)})
			return
		}
	}
	sendJSON(w, 200, map[string]bool{"ok": true})
}
