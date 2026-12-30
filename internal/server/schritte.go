package server

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"mail-tools/internal/accounts"
	"mail-tools/internal/backup"
	"mail-tools/internal/search"
	"mail-tools/internal/sorter"
)

// --- „Nächste Schritte“ on the overview, after the assistant (einrichtung.go) and until the owner closes the list: what the assistant
// moved, and what is still open. A step is done by what is set up, never by a click on it, and it is open again when that changes,
// for example when a further account has no backup yet. Only a new installation has the list.
//
// While it is there, an account that was never backed up is an open step and no problem.

type naechsteSchritte struct {
	Results []schrittErgebnis `json:"results"` // the accounts whose mails the assistant moved, in the order they came
	Backup  struct {
		Done     bool     `json:"done"`
		Accounts []string `json:"accounts"`       // those never backed up
		Dir      string   `json:"dir"`            // where the backup goes
		Free     int64    `json:"free,omitempty"` // bytes free there
	} `json:"backup"`
	Schedule struct {
		Done      bool           `json:"done"`
		Autostart autostartStand `json:"autostart"`
		Master    bool           `json:"master"` // the vault cannot be opened in the background
	} `json:"schedule"`
	Second struct {
		Done bool `json:"done"`
	} `json:"second"`
	Look *blickSchritt `json:"look,omitempty"` // nil where there is neither an assistant nor an agent, or no mailbox is sorted
}

// blickSchritt: „Posteingang ansehen lassen“, by the assistant (assistent.go). It is done once that has looked, or if an agent of the
// user's own is connected, which can do the same.
type blickSchritt struct {
	Done   bool   `json:"done"`
	Looked string `json:"looked,omitempty"` // when the assistant last did
	Agent  string `json:"agent,omitempty"`  // the agent that is connected
	Last   string `json:"last,omitempty"`   // its last call
	restImPosteingang
}

// agentSchritt: connecting an agent, under „Einstellungen › Programm“ (GET /api/agenten?schritt=1).
type agentSchritt struct {
	Done bool   `json:"done"`           // the access is on, and an agent has used it
	Name string `json:"name,omitempty"` // of that agent, or of one that has not called yet
	Last string `json:"last,omitempty"` // its last call
	restImPosteingang
}

// restImPosteingang: what is left in the inboxes, as the backup knows it.
type restImPosteingang struct {
	Ready bool   `json:"ready"`           // there is a backup; an agent also tries out its rules on it, not on the mailbox
	Inbox int    `json:"inbox,omitempty"` // mails in the inboxes as of the last backup
	At    string `json:"at,omitempty"`    // when that was, of several accounts the oldest
}

type schrittErgebnis struct {
	Account string   `json:"account"`
	Runs    []string `json:"runs"`
	Moved   int      `json:"moved"`
	Undone  bool     `json:"undone"` // everything is back where it was
}

// schritte: the list for the overview, nil without one. The backup is filled in by schritteBackup. neu: an account without a backup is
// no problem yet.
func (s *server) schritte(konten []accounts.Account, z Zeitplan, vaultMode string) (n *naechsteSchritte, neu bool, err error) {
	if s.SetupFile == "" || len(konten) == 0 {
		return nil, false, nil
	}
	st := s.setupLesen()
	if !st.neueInstallation() || st.Closed {
		return nil, false, nil
	}
	da := func(name string) bool {
		return slices.ContainsFunc(konten, func(k accounts.Account) bool { return k.Name == name })
	}
	offen := !st.Done && da(st.Account) // the assistant is at an account right now
	if offen && len(st.Earlier) == 0 {
		return nil, true, nil // the first one: going on is the only step
	}
	n = &naechsteSchritte{Results: []schrittErgebnis{}}
	undone, err := sorter.UndoneRuns(s.StateDir)
	if err != nil {
		return nil, false, err
	}
	for _, k := range st.konten() {
		if len(k.Runs) == 0 || !k.Done || !da(k.Account) {
			continue
		}
		e := schrittErgebnis{Account: k.Account, Runs: []string{}, Undone: true}
		for _, r := range k.Runs {
			if !undone[k.Account+"|"+r.RunID] {
				e.Undone = false
				e.Moved += r.Moved
				e.Runs = append(e.Runs, r.RunID)
			}
		}
		n.Results = append(n.Results, e)
	}
	n.Backup.Accounts = []string{}
	n.Schedule.Master = vaultMode == "master"
	n.Schedule.Autostart = s.autostartStand()
	// Without the start with Windows it ends with the next restart. With a master password that start is no use: nobody is asked for it then.
	n.Schedule.Done = z.IntervalHours > 0 && (n.Schedule.Autostart.Enabled || !n.Schedule.Autostart.Supported || n.Schedule.Master)
	n.Second.Done = len(konten) > 1 && !offen
	return n, true, nil
}

// blickSchritt: st is the state of the backup. With an error the agents could not be read, and the step is there without them.
func (s *server) blickSchritt(st *backup.Status) (*blickSchritt, error) {
	b := &blickSchritt{restImPosteingang: s.restImPosteingang(st)}
	if at := s.setupLesen().Looked; at != nil {
		b.Done, b.Looked = true, at.UTC().Format(time.RFC3339)
	}
	a, err := s.agentSchritt(st)
	if a != nil && a.Done {
		b.Done, b.Agent, b.Last = true, a.Name, a.Last
	}
	if !b.Done && !s.assistentMoeglich() {
		return nil, err
	}
	if konten, e := s.regelKonten(); !b.Done && e == nil && len(konten) == 0 { // it looks for rules, and nothing goes by them
		return nil, err
	}
	return b, err
}

// blickMerken: the assistant has looked at the inbox. Only a new installation has the step, and only there is a setup.json.
func (s *server) blickMerken() {
	if s.SetupFile == "" || !s.setupLesen().neueInstallation() {
		return
	}
	now := time.Now().UTC()
	if err := s.setupAendern(func(z *setupState) { z.Looked = &now }); err != nil {
		fmt.Fprintln(os.Stderr, "setup.json:", err)
	}
}

// agentSchritt: how far the agent is; st is the state of the backup. Nil without agents.
func (s *server) agentSchritt(st *backup.Status) (*agentSchritt, error) {
	if s.Agents == nil {
		return nil, nil
	}
	ag, err := s.Agents.State()
	if err != nil {
		return nil, err
	}
	a := &agentSchritt{restImPosteingang: s.restImPosteingang(st)}
	for _, x := range ag.Agents {
		used := ag.Enabled && x.LastCall != "" && !x.Blocked
		if a.Name == "" || used && (!a.Done || x.LastCall > a.Last) {
			a.Done, a.Name, a.Last = used, x.Name, x.LastCall
		}
	}
	return a, nil
}

func (s *server) restImPosteingang(st *backup.Status) (a restImPosteingang) {
	for _, k := range st.Accounts {
		if at, _ := k.LastSuccessAt.(string); at != "" && (a.At == "" || at < a.At) {
			a.Ready, a.At = true, at
		}
	}
	if !a.Ready || s.Search == nil {
		return a
	}
	names := []string{}
	for _, k := range st.Accounts {
		names = append(names, k.Name)
	}
	groups, _ := s.Search.ScopedFolders(search.NewScope(names)) // no index yet: no number
	for _, g := range groups {
		if strings.EqualFold(g.Folder, "INBOX") {
			a.Inbox += g.N
		}
	}
	return a
}

// schritteBackup: which accounts have no backup yet, and where it goes.
func (n *naechsteSchritte) schritteBackup(st *backup.Status) {
	for _, a := range st.Accounts {
		if at, _ := a.LastSuccessAt.(string); at == "" {
			n.Backup.Accounts = append(n.Backup.Accounts, a.Name)
		}
	}
	n.Backup.Done = len(st.Accounts) > 0 && len(n.Backup.Accounts) == 0
	n.Backup.Dir = st.DataDir
	if !n.Backup.Done {
		n.Backup.Free = backup.FreeSpace(st.DataDir)
	}
}
