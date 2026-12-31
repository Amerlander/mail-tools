package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"sync"
	"time"

	"mail-tools/internal/accounts"
	"mail-tools/internal/backup"
	"mail-tools/internal/lang"
	"mail-tools/internal/provider"
	"mail-tools/internal/rules"
	"mail-tools/internal/sorter"
	"mail-tools/internal/vault"
)

// --- API: the assistant up to the first move (einrichtung.js): connect, first look, suggestions, preview, move, undo.
//
// Only a new installation has it: as long as there is no account, and then until the accounts it entered are dealt with. It connects one or several and asks
// for the method of each (methode.go), then the user chooses the way: the assistant (assistent.go) suggests folders and rules for all of them at once, which
// are checked, taken over and applied on the page of the draft (entwurf.go), or the user picks by hand what is sorted. By hand the accounts take turns, with
// the choices made for the one before (ordnerWieVorher; the ticks count for all accounts anyway); one that is only backed up has nothing to go through.
// Further accounts can go through it afterwards. Where it stands is setup.json in the data folder, so that it goes on after leaving the page and after a
// restart. What is open after it is in schritte.go.
//
// The method applies at once, but as long as the assistant is at an account, no run sorts it, on the server or in the backup (setupWartet).
//
// All steps by hand speak of the same mails, because there is one dry run behind them (setupPlan): over the whole inbox, without the
// limits of the other dry runs, and with every rule group switched on. Which groups are ticked (rule-groups.json, as under
// „Regeln“) only decides which of its mails are shown and moved. So ticking needs no new count, and if the dry
// run has run out, the assistant counts again and the ticks are still there.

// Steps of the assistant, in setup.json and for the page
const (
	stepConnect = "connect"
	stepLook    = "look"
	stepSuggest = "suggest"
	stepPreview = "preview"
	stepMoved   = "moved"
)

// The way the user chose once the accounts were connected. A setup.json from before there was a choice has none: it goes on by hand.
const (
	wayChoose = "choose" // not yet
	wayAI     = "ai"
	waySelf   = "self"
)

// setupState is the content of setup.json.
type setupState struct {
	setupKonto              // the account the assistant is at, or was last
	Waiting    []setupKonto `json:"waiting,omitempty"` // connected with it, their turn comes after it
	Earlier    []setupKonto `json:"earlier,omitempty"` // the ones before, all done
	Way        string       `json:"way,omitempty"`
	Taken      bool         `json:"taken,omitempty"`  // the suggestion of the AI applies, but nothing was moved by it yet
	Closed     bool         `json:"closed,omitempty"` // the list of next steps on the overview (schritte.go)
	// Chosen last, and so beforehand where the assistant asks the next time. For the first account it is „Postfach sortieren“, what this assistant is for, and
	// it moves nothing before a click.
	Method accounts.Method `json:"method,omitempty"`
	Looked *time.Time      `json:"looked,omitempty"` // when the assistant last looked at the inbox after the setup, a step of that list
}

// setupKonto is one account on its way through the assistant.
type setupKonto struct {
	Account string     `json:"account,omitempty"` // the one the assistant entered
	Step    string     `json:"step,omitempty"`    // stepLook to stepPreview: how far the user got
	Runs    []setupRun `json:"runs,omitempty"`    // what it moved; several if moving was broken off and went on
	Left    bool       `json:"left,omitempty"`    // „Später weiter“: does not open by itself any more
	Done    bool       `json:"done,omitempty"`
	Asked   bool       `json:"asked,omitempty"`  // the assistant has asked for its method
	Chosen  bool       `json:"chosen,omitempty"` // the owner has set its method elsewhere, under „Postfächer“ (methode.go)
	Named   bool       `json:"named,omitempty"`  // it has got the folder names of the account before
	Mails   *int       `json:"mails,omitempty"`  // in the inbox when it was connected; nil: the server did not say
}

// neueInstallation: the assistant was here, so this installation began with it. Others have neither assistant nor next steps.
func (z setupState) neueInstallation() bool { return z.Account != "" || z.Left }

// konten: all that went through the assistant, in the order they came.
func (z setupState) konten() []setupKonto {
	if z.Account == "" {
		return nil
	}
	return append(slices.Clone(z.Earlier), z.setupKonto)
}

// offene: the accounts that are not dealt with yet, the current one first. da: does this account still exist?
func (z setupState) offene(da func(name string) bool) (out []setupKonto) {
	for _, k := range append([]setupKonto{z.setupKonto}, z.Waiting...) {
		if k.Account != "" && !k.Done && da(k.Account) {
			out = append(out, k)
		}
	}
	return out
}

// ordne gives the next account its turn once the current one is dealt with or gone. It says whether something changed.
func (z *setupState) ordne(da func(name string) bool) bool {
	if len(z.Waiting) == 0 {
		return false
	}
	offen := z.offene(da)
	if len(offen) == 1+len(z.Waiting) {
		return false
	}
	for _, k := range append([]setupKonto{z.setupKonto}, z.Waiting...) {
		if k.Done {
			z.Earlier = append(z.Earlier, k)
		}
	}
	z.Waiting = nil
	switch {
	case len(offen) > 0:
		offen[0].Left = z.Left && !z.Done
		z.setupKonto, z.Waiting = offen[0], offen[1:]
	case len(z.Earlier) > 0: // all are dealt with: the last one is the current one
		n := len(z.Earlier) - 1
		z.setupKonto, z.Earlier = z.Earlier[n], z.Earlier[:n]
	}
	return true
}

// alleFertig: every account is dealt with, the current one and those that wait.
func (z *setupState) alleFertig() {
	z.Done = true
	for i := range z.Waiting {
		z.Waiting[i].Done = true
	}
	z.ordne(func(string) bool { return true })
}

// fertigWo: the accounts to set up for which this holds are done.
func (z *setupState) fertigWo(fn func(k *setupKonto) bool) {
	z.jedes(func(k *setupKonto) { k.Done = k.Done || k.Account != "" && fn(k) })
}

// gefragt: the owner has said what is to happen with this account.
func (k setupKonto) gefragt() bool { return k.Asked || k.Chosen }

// vorbild: the account whose folder names the current one gets, the last one before it that still exists. One that is only backed up never got any, unless some of
// its mails were moved.
func (z setupState) vorbild(list []accounts.Account) (accounts.Account, bool) {
	for _, e := range slices.Backward(z.Earlier) {
		i := slices.IndexFunc(list, func(k accounts.Account) bool { return k.Name == e.Account })
		if i >= 0 && (list[i].Method != accounts.BackupOnly || len(e.Runs) > 0) {
			return list[i], true
		}
	}
	return accounts.Account{}, false
}

type setupRun struct {
	RunID   string `json:"runId"`
	Moved   int    `json:"moved"`
	Planned int    `json:"planned"` // more than Moved: broken off, the rest is still in the inbox
}

type setupZustand struct{ mu sync.Mutex }

// setupLaden: call under s.setup.mu. A file that cannot be read counts as none: the assistant begins again then.
func (s *server) setupLaden() (z setupState) {
	if b, err := os.ReadFile(s.SetupFile); err != nil || json.Unmarshal(b, &z) != nil {
		return setupState{}
	}
	return z
}

func (s *server) setupLesen() setupState {
	s.setup.mu.Lock()
	defer s.setup.mu.Unlock()
	return s.setupLaden()
}

func (s *server) setupAendern(fn func(z *setupState)) error {
	if err := s.setupSchreiben(fn); err != nil || s.Accounts == nil {
		return err
	}
	return s.schritteSchreiben() // what a run sorts depends on it (setupWartet)
}

func (s *server) setupSchreiben(fn func(z *setupState)) error {
	s.setup.mu.Lock()
	defer s.setup.mu.Unlock()
	z := s.setupLaden()
	fn(&z)
	b, err := json.MarshalIndent(z, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.SetupFile), 0o755); err != nil {
		return err
	}
	tmp := s.SetupFile + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.SetupFile)
}

// setupOut: where the assistant stands.
type setupOut struct {
	Open     bool       `json:"open"` // there is something to set up
	Started  bool       `json:"started"`
	Left     bool       `json:"left"`
	Step     string     `json:"step"`
	Account  *kontoOut  `json:"account"`
	Vault    string     `json:"vault"`           // mode of the vault, empty without one
	Runs     []setupRun `json:"runs"`            // moved and not undone
	Undone   bool       `json:"undone"`          // everything it moved is back in the inbox
	DryRunID string     `json:"dryRunId"`        // the count, if it still can be applied
	JobID    string     `json:"jobId,omitempty"` // it counts, moves or undoes right now
	More     bool       `json:"more"`            // nothing to set up now, but a further account can go through the assistant
	Like     string     `json:"like,omitempty"`  // a further account: the one it takes the folder names from
	Closed   bool       `json:"closed"`          // the overview does not show the next steps any more

	Way      string           `json:"way"`          // wayChoose, wayAI or waySelf
	AI       string           `json:"ai,omitempty"` // with wayAI, where it is: aiTalk, aiDraft or aiMove
	Accounts []setupKontoName `json:"accounts"`     // those to set up, the current one first
	Suggest  accounts.Method  `json:"suggest"`      // chosen beforehand for the next account (setupState.Method)
}

type setupKontoName struct {
	Name    string          `json:"name"`
	Display string          `json:"display"`
	Mails   *int            `json:"mails,omitempty"` // setupKonto.Mails
	Method  accounts.Method `json:"method"`
	Asked   bool            `json:"asked"` // the owner has chosen that method; until then the page asks, before anything else
}

// Where the way with the AI is
const (
	aiTalk  = "talk"  // it works, asks or was stopped: page „Assistent“
	aiDraft = "draft" // its suggestion is there: page „Regel-Entwurf“
	aiMove  = "move"  // the suggestion applies, and the mails can be moved: the same page
)

// setupStand puts together the file, the accounts and what the log says of its runs.
func (s *server) setupStand() (out setupOut, err error) {
	out = setupOut{Step: stepConnect, Runs: []setupRun{}, Way: waySelf, Accounts: []setupKontoName{}}
	if s.SetupFile == "" {
		return out, nil
	}
	list, err := s.Accounts.List()
	if err != nil {
		return out, err
	}
	info, err := s.Vault.List()
	if err != nil {
		return out, err
	}
	if info != nil {
		out.Vault = info.Mode
	}
	da := func(name string) bool {
		return slices.ContainsFunc(list, func(k accounts.Account) bool { return k.Name == name })
	}
	z := s.setupLesen()
	if z.ordne(da) {
		if err := s.setupAendern(func(z *setupState) { z.ordne(da) }); err != nil {
			return out, err
		}
	}
	out.Closed, out.Suggest = z.Closed, cmp.Or(z.Method, accounts.SortServer)
	for _, k := range z.offene(da) {
		x := list[slices.IndexFunc(list, func(x accounts.Account) bool { return x.Name == k.Account })]
		out.Accounts = append(out.Accounts, setupKontoName{k.Account, x.Display, k.Mails, x.Method, k.gefragt()})
	}
	if out.Way = cmp.Or(z.Way, waySelf); z.Way == wayAI {
		switch out.AI = s.setupKI(z); {
		case out.AI != "":
		case z.Taken: // its rules apply, and the dry run that would have moved the mails has run out: the count by hand shows them again
			out.Way = waySelf
		default: // the suggestion was thrown away
			out.Way = wayChoose
		}
	}
	defer func() { out.More = len(list) > 0 && !out.Open && z.neueInstallation() }()
	i := slices.IndexFunc(list, func(k accounts.Account) bool { return z.Account != "" && k.Name == z.Account })
	if i < 0 {
		out.Open, out.Started, out.Left = len(list) == 0, z.Left, z.Left // an account entered elsewhere: nothing left to do here
		return out, nil
	}
	k := s.kontoAusgabe(list[i], info)
	out.Open, out.Started, out.Left, out.Account = !z.Done, true, z.Left, &k
	if v, ok := z.vorbild(list); ok {
		out.Like = v.Display
	}
	out.Step = stepLook
	if slices.Contains([]string{stepSuggest, stepPreview}, z.Step) {
		out.Step = z.Step
	}
	if len(z.Runs) > 0 {
		undone, err := sorter.UndoneRuns(s.StateDir)
		if err != nil {
			return out, err
		}
		for _, r := range z.Runs {
			if !undone[z.Account+"|"+r.RunID] {
				out.Runs = append(out.Runs, r)
			}
		}
		out.Undone = len(out.Runs) == 0
		if !out.Undone {
			out.Step = stepMoved
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if d := s.setupDryRun(""); d != nil && d.account == z.Account { // not the one left over from the account before
		out.DryRunID = d.id
	}
	if s.job != nil && s.job.Status == "running" && s.job.Account == z.Account {
		out.JobID = s.job.ID
	}
	return out, nil
}

// setupKI: where the way with the AI is, empty if nothing of it is left. Only for wayAI.
func (s *server) setupKI(z setupState) string {
	if s.entwurf.box == nil {
		return ""
	}
	a := &s.assistent
	a.mu.Lock()
	state := ""
	if g := s.gespraechLesen(); g != nil && g.Setup {
		state = g.State
	}
	a.mu.Unlock()
	if d, _ := s.entwurf.box.Open(); d != nil {
		if state == "" || state == gesprFertig {
			return aiDraft
		}
		return aiTalk
	}
	if state == gesprLaeuft {
		return aiTalk
	}
	s.mu.Lock()
	run := s.entwurfDryRun()
	s.mu.Unlock()
	if z.Taken && run != nil && s.entwurfGilt(run.entwurf) == nil {
		return aiMove
	}
	return ""
}

// setupMitKI: the accounts that are being set up with the AI, in the order they were connected; none if nothing is.
func (s *server) setupMitKI() (out []string) {
	if s.SetupFile == "" {
		return nil
	}
	if z := s.setupLesen(); z.Way == wayAI {
		for _, k := range z.offene(func(string) bool { return true }) {
			out = append(out, k.Account)
		}
	}
	return out
}

// setupErste: the accounts in the assistant whose mails were not moved yet.
func (s *server) setupErste() (map[string]bool, error) {
	out := map[string]bool{}
	if s.SetupFile == "" {
		return out, nil
	}
	offen := s.setupLesen().offene(func(string) bool { return true })
	if len(offen) == 0 {
		return out, nil
	}
	undone, err := sorter.UndoneRuns(s.StateDir)
	if err != nil {
		return nil, err
	}
	for _, k := range offen {
		out[k.Account] = !slices.ContainsFunc(k.Runs, func(r setupRun) bool { return !undone[k.Account+"|"+r.RunID] })
	}
	return out, nil
}

// setupWartet: the accounts no run sorts yet, whatever their method, on the server or in the backup: the assistant is still at them, and it promises that
// nothing moves without a click. Not those where it has moved mails already, nor those whose method the owner has set under „Postfächer“ meanwhile.
func (s *server) setupWartet() (map[string]bool, error) {
	out, err := s.setupErste()
	if err != nil || len(out) == 0 {
		return out, err
	}
	for _, k := range s.setupLesen().offene(func(string) bool { return true }) {
		if k.Chosen {
			delete(out, k.Account)
		}
	}
	return out, nil
}

// setupUebernommen: the draft applies now. run: its dry run, if that can move the mails. If there is not one to move in the accounts of the assistant,
// they are done.
func (s *server) setupUebernommen(run *dryRun) error {
	if s.SetupFile == "" {
		return nil
	}
	s.mu.Lock()
	for id, d := range s.dryRuns { // a count by hand from before still sorts by the old rules
		if d.setup != nil {
			delete(s.dryRuns, id)
		}
	}
	s.mu.Unlock()
	alle := func(string) bool { return true }
	offen := s.setupLesen().offene(alle)
	if len(offen) == 0 {
		return nil
	}
	server := slices.DeleteFunc(offen, func(k setupKonto) bool { return sorter.MayMove(s.Accounts, k.Account) != nil })
	nichts := len(server) == 0 || run != nil && !slices.ContainsFunc(server, func(k setupKonto) bool { p := run.plans[k.Account]; return p == nil || p.Moved > 0 })
	return s.setupAendern(func(z *setupState) {
		z.Taken = z.Way == wayAI
		if nichts {
			z.alleFertig()
		}
	})
}

// setupNachEntwurf: mails were moved by the draft of the rules that was taken over (entwurfVerschieben). An account of the assistant is done with that,
// unless some of its mails were left behind: it goes on by hand then. Where nothing is moved on the server, the rules were all there was to do.
func (s *server) setupNachEntwurf(j *job) error {
	return s.setupAendern(func(z *setupState) {
		z.fertigWo(func(k *setupKonto) bool { return sorter.MayMove(s.Accounts, k.Account) != nil })
		konten := []*setupKonto{&z.setupKonto}
		for i := range z.Waiting {
			konten = append(konten, &z.Waiting[i])
		}
		for _, x := range j.Results {
			m, _ := x.(map[string]any)
			n := func(key string) int { v, _ := m[key].(int); return v }
			id, _ := m["runId"].(string)
			for _, k := range konten {
				if k.Account == "" || k.Done || k.Account != m["account"] {
					continue
				}
				moved, planned := n("moved"), n("planned")-n("skipped")
				if id != "" && moved > 0 {
					k.Runs = append(k.Runs, setupRun{id, moved, planned})
				}
				k.Done = moved >= planned && (moved > 0 || n("planned") == 0 && n("excluded") == 0) // the last one: there was nothing to sort
			}
		}
	})
}

// setupDryRun: the count of the assistant that can still be applied, with this ID if there is one. Call under s.mu.
func (s *server) setupDryRun(id string) *dryRun {
	s.aufraeumen()
	for _, d := range s.dryRuns {
		if d.setup != nil && (id == "" || d.id == id) {
			return d
		}
	}
	return nil
}

func (s *server) setupAntwort(w http.ResponseWriter) {
	out, err := s.setupStand()
	if err != nil {
		sendJSON(w, 500, apiError{Error: fehlertext(err)})
		return
	}
	sendJSON(w, 200, out)
}

func (s *server) setupGet(w http.ResponseWriter, r *http.Request) { s.setupAntwort(w) }

// setupPut: the page says which way was chosen, how far the user got, that they leave, that they are done with the current account (all: with every one), or that the next
// steps are to go. again names an account whose move was undone: it goes through the assistant once more, from the suggestions on. The way with the AI
// is not chosen here but by its first run (assistentNeu). method is the answer to the question what is to happen with an account (the current one without
// account; all: with every one to set up that is sorted on the server).
func (s *server) setupPut(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Way, Step          string
		Left, Done, Closed *bool
		All                bool
		Again              string
		Method             *accounts.Method
		Account            string
	}
	if err := body(r, &b); err != nil {
		sendJSON(w, 400, apiError{Error: lang.T("Ungültige Anfrage: ") + err.Error()})
		return
	}
	if b.Step != "" && !slices.Contains([]string{stepLook, stepSuggest, stepPreview}, b.Step) {
		sendJSON(w, 400, apiError{Error: lang.T("Unbekannter Schritt: ") + b.Step})
		return
	}
	if b.Way != "" && b.Way != wayChoose && b.Way != waySelf {
		sendJSON(w, 400, apiError{Error: lang.T("Unbekannter Weg „%s“. Möglich sind „%s“ und „%s“.", b.Way, wayChoose, waySelf)})
		return
	}
	if b.Again != "" {
		if status, err := s.setupNochmal(b.Again); err != nil {
			sendJSON(w, status, apiError{Error: fehlertext(err)})
			return
		}
	}
	var gefragt []string
	if b.Method != nil {
		var status int
		var err error
		if gefragt, status, err = s.setupMethode(*b.Method, b.Account, b.All); err != nil {
			sendJSON(w, status, apiError{Error: fehlertext(err), Field: "method"})
			return
		}
	}
	if err := s.setupAendern(func(z *setupState) {
		if b.Method != nil {
			z.Method = *b.Method
			z.jedes(func(k *setupKonto) { k.Asked = k.Asked || slices.Contains(gefragt, k.Account) })
		}
		if b.Closed != nil {
			z.Closed = *b.Closed
		}
		if b.Way != "" {
			z.Way, z.Taken = b.Way, false
		}
		if b.Way == waySelf { // there is nothing to go through where nothing is sorted
			z.fertigWo(func(k *setupKonto) bool {
				x, err := s.Accounts.Get(k.Account)
				return k.gefragt() && err == nil && x.Method == accounts.BackupOnly
			})
		}
		if b.Step != "" {
			z.Step = b.Step
		}
		if b.Left != nil {
			z.Left = *b.Left
		}
		if b.Done != nil {
			z.Done = *b.Done
			if z.Done && b.All {
				z.alleFertig()
			}
		}
	}); err != nil {
		sendJSON(w, 500, apiError{Error: fehlertext(err)})
		return
	}
	s.setupAntwort(w)
}

// setupMethode sets the method of an account that is being set up (empty: the current one; all: every one that is sorted on the server). names: whose.
func (s *server) setupMethode(m accounts.Method, account string, all bool) (names []string, status int, err error) {
	if !m.Valid() {
		return nil, 400, errors.New(lang.T("Diese Methode gibt es nicht: ") + string(m))
	}
	offen := s.setupLesen().offene(func(string) bool { return true })
	for i, k := range offen {
		if all && sorter.MayMove(s.Accounts, k.Account) == nil || !all && (account == k.Account || account == "" && i == 0) {
			names = append(names, k.Account)
		}
	}
	if len(names) == 0 {
		return nil, 409, lang.Error("Hier ist nichts mehr einzurichten. Seite neu laden.")
	}
	if grund := s.wirdBewegt(); grund != "" {
		return nil, 409, errors.New(grund)
	}
	for _, name := range names {
		if _, err := s.methodeSetzen(name, accounts.Patch{Method: &m}, false); err != nil {
			return nil, 500, err
		}
	}
	return names, 200, nil
}

// setupNochmal makes the account the current one of the assistant again.
func (s *server) setupNochmal(name string) (status int, err error) {
	undone, err := sorter.UndoneRuns(s.StateDir)
	if err != nil {
		return 500, err
	}
	status = 409
	err2 := s.setupAendern(func(z *setupState) {
		i := slices.IndexFunc(z.Earlier, func(k setupKonto) bool { return k.Account == name })
		k := &z.setupKonto
		if i >= 0 {
			k = &z.Earlier[i]
		}
		switch {
		case i < 0 && z.Account != name:
			err = lang.Error("Dieses Postfach ist nicht über die Einrichtung dazugekommen.")
			return
		case i >= 0 && !z.Done:
			err = lang.Error("Gerade wird ein anderes Postfach eingerichtet. Bitte das zuerst abschließen.")
			return
		case slices.ContainsFunc(k.Runs, func(r setupRun) bool { return !undone[name+"|"+r.RunID] }):
			err = lang.Error("Die Mails dieses Postfachs sind schon sortiert. Zuerst das rückgängig machen.")
			return
		}
		*k = setupKonto{Account: name, Step: stepSuggest, Named: true} // its folders are chosen already
		if i >= 0 {
			z.setupKonto, z.Earlier[i] = z.Earlier[i], z.setupKonto
		}
		z.Way = waySelf
	})
	if err2 != nil {
		return 500, err2
	}
	return status, err
}

// setupSchutz: how the password would be protected (vault.BestMode), and what else there is. It takes a second, because Windows is
// asked whether Hello is set up, so it is a request of its own; the page makes it as soon as it opens.
func (s *server) setupSchutz(w http.ResponseWriter, r *http.Request) {
	info, err := s.Vault.List()
	if err != nil {
		sendJSON(w, 500, apiError{Error: fehlertext(err)})
		return
	}
	if info != nil {
		sendJSON(w, 200, map[string]any{"mode": info.Mode, "exists": true, "modes": []string{info.Mode}})
		return
	}
	mode := s.Vault.BestMode()
	modes := []string{mode}
	if runtime.GOOS == "windows" && mode != "dpapi" {
		modes = append(modes, "dpapi")
	}
	if mode == "touchid" {
		modes = append(modes, "keychain")
	}
	if mode != "master" {
		modes = append(modes, "master")
	}
	sendJSON(w, 200, map[string]any{"mode": mode, "exists": false, "modes": modes, "windows": runtime.GOOS == "windows"})
}

// setupServer finds the mail server for the address and says what its provider wants, before a password is typed.
func (s *server) setupServer(w http.ResponseWriter, r *http.Request) {
	var b struct{ User string }
	if err := body(r, &b); err != nil {
		sendJSON(w, 400, apiError{Error: lang.T("Ungültige Anfrage: ") + err.Error()})
		return
	}
	if s.Discover == nil {
		sendJSON(w, 200, map[string]any{"ok": false, "error": lang.T("Der Mailserver lässt sich hier nicht suchen.")})
		return
	}
	f, err := s.Discover(r.Context(), b.User)
	if err != nil {
		sendJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	sendJSON(w, 200, map[string]any{"ok": true, "host": f.Host, "port": f.Port, "source": f.Source, "oauth": f.OAuth, "provider": provider.For(f.Host)})
}

// Why connecting failed, for the page: reasons of package provider, and these
const (
	warumBlocked       = "blocked" // the provider wants a sign-in Mail-Tools does not have
	warumServer        = "server"  // no answer, or not from a mail server
	warumHelloCanceled = "hello-canceled"
	warumHelloMissing  = "hello-missing"
	warumTresor        = "vault"
)

type setupFehler struct {
	apiError
	Reason string   `json:"reason"`
	Steps  []string `json:"steps,omitempty"` // what to do
	Link   string   `json:"link,omitempty"`
}

// setupVerbinden enters the first account, or a further one, or nothing at all: it signs in first, then creates the vault if there is
// none, saves the password, and only then the account. Whatever fails, no account is left without its password and no password without
// its account.
func (s *server) setupVerbinden(w http.ResponseWriter, r *http.Request) {
	var b struct {
		User, Host, Password, Mode string
		Port                       any
		Another                    bool // a further account, before the way is chosen or after the others are done
	}
	if err := body(r, &b); err != nil {
		sendJSON(w, 400, apiError{Error: lang.T("Ungültige Anfrage: ") + err.Error()})
		return
	}
	stand, err := s.setupStand()
	if err != nil {
		sendJSON(w, 500, apiError{Error: fehlertext(err)})
		return
	}
	dazu := stand.Open && stand.Account != nil && stand.Way == wayChoose
	if b.Another && !stand.More && !dazu || !b.Another && (!stand.Open || stand.Account != nil) {
		sendJSON(w, 409, apiError{Error: lang.T("Es gibt schon ein Postfach. Weitere kommen unter „Postfächer“ dazu.")})
		return
	}
	in := accounts.NewInput{User: b.User, Host: b.Host, Port: b.Port} // only backed up, until the owner has said what is to happen with it (setupMethode)
	name, imap, err := s.Accounts.CheckNew(in)
	if err != nil {
		kontoFehler(w, err)
		return
	}
	if p := provider.For(imap.Host); p != nil && p.Blocked {
		sendJSON(w, 422, setupFehler{apiError{Error: p.Need, Field: "user"}, warumBlocked, p.Steps, p.Link})
		return
	}
	password := provider.CleanPassword(imap.Host, b.Password)
	if password == "" {
		sendJSON(w, 400, apiError{Error: lang.T("Bitte das Passwort eingeben."), Field: "password"})
		return
	}
	s.exklusiv(w, func() {
		t := s.testConnection(imap, password)
		if !t.OK {
			if t.Refused == "" {
				sendJSON(w, 422, setupFehler{apiError{Error: t.Error, Field: "host", TestFailed: true}, warumServer, nil, ""})
				return
			}
			text, steps, link := provider.Refusal(imap.Host, t.Refused)
			sendJSON(w, 422, setupFehler{apiError{Error: text, Field: "password", TestFailed: true}, t.Refused, steps, link})
			return
		}
		info, err := s.Vault.List()
		if err == nil && info == nil {
			_, err = s.Vault.Init(b.Mode)
		}
		if err == nil {
			err = s.Vault.Set(name, password)
		}
		if err != nil {
			sendJSON(w, 422, tresorFehler(err))
			return
		}
		k, err := s.Accounts.Add(in)
		if err != nil {
			s.Vault.Remove(name)
			kontoFehler(w, err)
			return
		}
		if err := s.setupAendern(func(z *setupState) {
			neu := setupKonto{Account: k.Name, Step: stepLook}
			if t.Inbox >= 0 {
				neu.Mails = &t.Inbox
			}
			gleich := func(x setupKonto) bool { return x.Account == k.Name } // removed and entered again
			if dazu {
				z.Waiting, z.Earlier = append(slices.DeleteFunc(z.Waiting, gleich), neu), slices.DeleteFunc(z.Earlier, gleich)
				return
			}
			before := slices.DeleteFunc(z.konten(), gleich)
			if !b.Another {
				before, z.Closed = nil, false
			}
			z.setupKonto, z.Earlier, z.Waiting, z.Way, z.Taken = neu, before, nil, wayChoose, false
		}); err != nil {
			s.Vault.Remove(name)
			s.Accounts.Remove(k.Name)
			sendJSON(w, 500, apiError{Error: fehlertext(err)})
			return
		}
		s.setupAntwort(w)
	})
}

func tresorFehler(err error) setupFehler {
	switch {
	case errors.Is(err, vault.ErrHelloMissing):
		return setupFehler{apiError{Error: lang.T("Die Anmeldung beim Postfach klappt, aber Windows Hello ist auf diesem PC nicht eingerichtet. Gespeichert ist noch nichts.")}, warumHelloMissing, []string{
			lang.T("Entweder das Passwort mit deinem Windows-Konto schützen, dann ist nichts weiter nötig."),
			lang.T("Oder in den Windows-Einstellungen unter „Konten › Anmeldeoptionen“ eine PIN anlegen und noch einmal „Verbinden“.")}, ""}
	case errors.Is(err, vault.ErrHelloCanceled):
		return setupFehler{apiError{Error: lang.T("Die Anmeldung beim Postfach klappt, aber Windows Hello wurde abgebrochen. Gespeichert ist noch nichts.")}, warumHelloCanceled, []string{
			lang.T("Noch einmal „Verbinden“ und bei Windows die PIN, das Gesicht oder den Finger zeigen. Beim ersten Mal fragt Windows mehrmals hintereinander."),
			lang.T("Oder oben beim Passwort einen anderen Schutz wählen.")}, ""}
	}
	return setupFehler{apiError{Error: lang.T("Die Anmeldung beim Postfach klappt, aber das Passwort ließ sich nicht verschlüsselt ablegen: ") + fehlertext(err)}, warumTresor, nil, ""}
}

// --- The count: one dry run for first look, suggestions, preview and move

// setupPlan is what the assistant knows of its dry run beside the plan itself.
type setupPlan struct {
	groupOf  map[string]string   // rule -> key of its group, empty: an own rule
	folderOf map[string]string   // rule -> key of its target folder
	places   map[string]platz    // key of a target folder -> where it is on this account
	list     []sorter.FolderInfo // the folders of the mailbox
	folders  []string            // the same without the inbox, as the interface names them
	senders  []absenderOut       // who writes most, of all mails in the inbox
	total    int                 // mails in the inbox
	unsure   bool                // vorabBekannte
}

type platz struct {
	dest string
	neu  bool // created with the first mail
	weg  bool // chosen, but not there any more: its mails stay
}

type absenderOut struct {
	Name    string `json:"name"`
	Address string `json:"address"`
	N       int    `json:"n"`
}

const setupAbsender = 5 // so many senders the first look shows

// setupBlick starts the count. It only reads and leaves every mail unread; how long it takes depends on the size of the inbox, so it
// says how far it is (job.Progress) and can be cancelled.
func (s *server) setupBlick(w http.ResponseWriter, r *http.Request) {
	stand, err := s.setupStand()
	if err != nil {
		sendJSON(w, 500, apiError{Error: fehlertext(err)})
		return
	}
	name := s.setupLesen().Account
	if stand.Account == nil {
		sendJSON(w, 409, apiError{Error: lang.T("Es gibt noch kein Postfach. Zuerst eins verbinden.")})
		return
	}
	if err := s.pruefeLesen([]string{name}); err != nil {
		sendJSON(w, 400, apiError{Error: fehlertext(err)})
		return
	}
	if stand.Undone { // a new beginning: what was moved and undone says nothing any more
		if err := s.setupAendern(func(z *setupState) { z.Runs = nil }); err != nil {
			sendJSON(w, 500, apiError{Error: fehlertext(err)})
			return
		}
	}
	since := ""
	j := &job{Kind: "dryrun", Account: name, Since: &since, Setup: true}
	antwortStart(w, j, s.startJob(j, func(ctx context.Context, j *job) error {
		src := s.Rules()
		groups, err := src.Groups()
		if err != nil {
			return err
		}
		folders, err := src.Folders()
		if err != nil {
			return err
		}
		rs, err := src.Load(name)
		if err != nil {
			return err
		}
		x := &setupPlan{groupOf: map[string]string{}, folderOf: map[string]string{}, folders: []string{}}
		for _, r := range rs {
			r.Off = false
			x.folderOf[r.ID] = r.Folder
			if i := slices.IndexFunc(groups, func(g rules.Group) bool { return g.Name == r.Group }); i >= 0 {
				x.groupOf[r.ID] = groups[i].Key
			}
		}
		origins, err := sorter.ReadOrigins(s.StateDir, name)
		if err != nil {
			return err
		}
		c, conf, err := s.verbinden(ctx, j, name)
		if err != nil {
			return err
		}
		defer c.Logout()
		c.OnRead = func(done, total int) { s.fortschritt(j, phaseLesen, done, total) }
		list, err := c.ListFolders(ctx)
		if err != nil {
			return err
		}
		if err := s.ordnerWieVorher(name, list, folders); err != nil {
			return err
		}
		if conf, err = s.ordnerVorschlagen(name, list, folders); err != nil {
			return err
		}
		if x.places, err = plaetze(list, folders, conf); err != nil {
			return err
		}
		ziele := zielNamen(folders)
		x.list = list
		for _, f := range list {
			if f.Path != "INBOX" && !f.NoMails {
				x.folders = append(x.folders, ziele.name(f.Path))
			}
		}
		var offen []string // the others too: whom the owner wrote to from there is known here as well
		for _, k := range s.setupLesen().offene(func(n string) bool { return s.pruefeLesen([]string{n}) == nil }) {
			offen = append(offen, k.Account)
		}
		if err := s.vorabLesen(ctx, j, offen); err != nil {
			return err
		}
		senders, early, unsure, err := s.vorabBekannte(name, conf, folders)
		if err != nil {
			return err
		}
		x.unsure = unsure
		s.logf(j, "%s: lese und prüfe …", s.kontoName(name))
		s.fortschritt(j, phaseLesen, 0, 0)
		var inbox []sorter.Mail
		p, err := sorter.PlanAccount(ctx, sorter.PlanOptions{Account: name, Conf: conf, Limit: math.MaxInt, MaxBodyChecks: math.MaxInt, Client: c, Rules: rs,
			Origins: origins, Judge: s.Search.Judge(name), Senders: senders, SentRead: early, OnRead: func(_ string, m []sorter.Mail) {
				inbox = m
				s.fortschritt(j, phaseAbsender, 0, 0) // for the mails where a rule asks for it
			}, OnProgress: func(p sorter.Progress) { s.fortschritt(j, phaseText, p.Done, p.Total) }})
		if err != nil {
			return err
		}
		if err := s.ordnerNachPlan(name, p); err != nil {
			return err
		}
		x.zaehle(p)
		s.fortschritt(j, phaseAbsender, 0, 0)
		// Last, so that a server that breaks off here costs nothing of the count. What stays open the next run finds out.
		if err := sorter.LookAtSenders(ctx, c, s.Search.Judge(name), "INBOX", inbox); err != nil && ctx.Err() == nil {
			s.logf(j, "%s: Wer die Absender prüft, ließ sich nicht feststellen: %s", s.kontoName(name), fehlertext(err))
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		for id, d := range s.dryRuns {
			if d.setup != nil {
				delete(s.dryRuns, id)
			}
		}
		now := time.Now()
		d := &dryRun{id: newID(), expiresAt: now.Add(planTTL), account: name, names: []string{name}, plans: map[string]*sorter.Plan{name: p},
			konten: []LaufSort{laufSort(name, p)}, setup: x}
		s.dryRuns[d.id] = d
		j.DryRunID, j.CreatedAt, j.ExpiresAt = d.id, isoNow(), d.expiresAt.UTC().Format("2006-01-02T15:04:05.000Z")
		return nil
	}))
}

// zaehle counts all mails of the inbox and who writes most.
func (x *setupPlan) zaehle(p *sorter.Plan) {
	n := map[string]*absenderOut{}
	var reihe []*absenderOut
	add := func(from string) {
		x.total++
		wer, adresse := absenderAdresse(from)
		if adresse == "" {
			return
		}
		a := n[adresse]
		if a == nil {
			a = &absenderOut{Address: adresse}
			n[adresse] = a
			reihe = append(reihe, a)
		}
		if a.Name == "" {
			a.Name = wer
		}
		a.N++
	}
	for _, src := range p.Sources {
		for _, it := range src.Items {
			add(it.From)
		}
	}
	for _, list := range [][]sorter.Mail{p.Unmatched, p.Starred, p.Kept} {
		for _, m := range list {
			add(m.From)
		}
	}
	for _, list := range [][]sorter.StayMail{p.Stay, p.Waiting, p.Suggest, p.Gone, p.Spared} {
		for _, m := range list {
			add(m.From)
		}
	}
	sort.SliceStable(reihe, func(i, j int) bool { return reihe[i].N > reihe[j].N })
	x.senders = []absenderOut{}
	for _, a := range reihe[:min(len(reihe), setupAbsender)] {
		x.senders = append(x.senders, *a)
	}
}

type setupOrdner struct {
	Name string `json:"name"`
	New  bool   `json:"new"`
	Gone bool   `json:"gone,omitempty"` // chosen, but not there any more
	N    int    `json:"n"`
}

type setupGruppe struct {
	regelGruppe
	N      int           `json:"n"`
	Places []setupOrdner `json:"places"` // the folders of the group on this account, each once
}

type setupZahlen struct {
	DryRunID  string        `json:"dryRunId"`
	ExpiresAt string        `json:"expiresAt"`
	Total     int           `json:"total"`
	Groups    []setupGruppe `json:"groups"`
	Own       int           `json:"own"`     // an own rule would move them, whatever is ticked
	Stay      int           `json:"stay"`    // in the inbox even with every group on
	Starred   int           `json:"starred"` // of these: because of their star
	Gone      int           `json:"gone"`    // of these: because the folder chosen for them is not there any more
	Senders   []absenderOut `json:"senders"`
	Folders   []string      `json:"folders"`

	NewSenders regelGruppe `json:"newSenders"` // the switch for new senders nothing confirms: without a backup it moves nothing yet, so it has no number
}

const setupAbgelaufen = "Die Zählung ist abgelaufen. Mail-Tools zählt neu."

// setupPlanFuer: the dry run with this ID; false: answered with 410, the page counts again.
func (s *server) setupPlanFuer(w http.ResponseWriter, id string) (*dryRun, bool) {
	s.mu.Lock()
	d := s.setupDryRun(id)
	s.mu.Unlock()
	if d == nil {
		sendJSON(w, 410, apiError{Error: lang.Word(setupAbgelaufen)})
	}
	return d, d != nil
}

// setupZahlenGet: what the count found, for the first look and the suggestions.
func (s *server) setupZahlenGet(w http.ResponseWriter, r *http.Request) {
	d, ok := s.setupPlanFuer(w, r.URL.Query().Get("dryRunId"))
	if !ok {
		return
	}
	src := s.Rules()
	groups, err := src.Switches()
	var folders rules.Folders
	if err == nil {
		folders, err = src.Folders()
	}
	if err != nil {
		regelFehler(w, err)
		return
	}
	p, ziele := d.plans[d.account], zielNamen(folders)
	out := setupZahlen{DryRunID: d.id, ExpiresAt: d.expiresAt.UTC().Format(time.RFC3339), Total: d.setup.total, Groups: []setupGruppe{},
		Starred: len(p.Starred), Gone: len(p.Gone), Senders: d.setup.senders, Folders: d.setup.folders}
	jeGruppe, jeOrdner := map[string]int{}, map[string]int{}
	for _, q := range p.Sources {
		for _, it := range q.Items {
			g := d.setup.groupOf[it.RuleID]
			jeGruppe[g]++
			jeOrdner[g+"|"+it.Dest]++
		}
	}
	for i, g := range gruppenAusgabe(groups, folders) {
		if g.Key == rules.NewSendersKey {
			out.NewSenders = g
			continue
		}
		if g.Key == spamGruppe && d.setup.unsure {
			g.Text = spamText()
		}
		x := setupGruppe{regelGruppe: g, N: jeGruppe[g.Key], Places: []setupOrdner{}}
		seen := map[string]bool{}
		for _, key := range groups[i].Folders {
			if at := d.setup.places[key]; at.dest != "" && !seen[at.dest] {
				seen[at.dest] = true
				x.Places = append(x.Places, setupOrdner{ziele.name(at.dest), at.neu, at.weg, jeOrdner[g.Key+"|"+at.dest]})
			}
		}
		out.Groups = append(out.Groups, x)
	}
	out.Own = jeGruppe[""]
	out.Stay = out.Total - p.Moved
	sendJSON(w, 200, out)
}

// angehakt: the keys of the groups that are on, in the order of the rules.
func (s *server) angehakt() ([]string, error) {
	groups, err := s.Rules().Groups()
	out := []string{}
	for _, g := range groups {
		if g.On {
			out = append(out, g.Key)
		}
	}
	return out, err
}

type setupMails struct {
	Groups []string       `json:"groups"` // ticked; the page sends them back when it moves
	Mails  []vorschauMail `json:"mails"`
	Stay   []bleibtMail   `json:"stay"`
}

// setupMailsGet: the mails behind the numbers, those of one group (?group=) or, as the preview, of all that are ticked.
func (s *server) setupMailsGet(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	d, ok := s.setupPlanFuer(w, q.Get("dryRunId"))
	if !ok {
		return
	}
	on, err := s.angehakt()
	if err != nil {
		regelFehler(w, err)
		return
	}
	all := s.zielNamen().vorschau(d.account, d.plans[d.account])
	out := setupMails{Groups: on, Mails: []vorschauMail{}, Stay: []bleibtMail{}}
	one := q.Get("group")
	for _, m := range all.Mails {
		g := d.setup.groupOf[m.Rule]
		switch {
		case one != "" && g == one, one == "" && (g == "" || slices.Contains(on, g)):
			out.Mails = append(out.Mails, m)
		case one == "":
			out.Stay = append(out.Stay, bleibtMail{From: m.From, Subject: m.Subject, Date: m.Date, Rule: m.Rule, Group: g, MessageID: m.MessageID})
		}
	}
	if one == "" {
		for _, m := range all.Stay {
			if m.In != "" {
				continue // this list is about the inbox
			}
			if g := d.setup.groupOf[m.thenRule]; g != "" && !slices.Contains(on, g) { // it waits, and nothing sorts it after that
				m.Then, m.Group = "", g
			}
			out.Stay = append(out.Stay, m)
		}
		slices.SortStableFunc(out.Stay, func(a, b bleibtMail) int { return compareDesc(a.Date, b.Date) })
	}
	sendJSON(w, 200, out)
}

func compareDesc(a, b string) int {
	switch {
	case a > b:
		return -1
	case a < b:
		return 1
	}
	return 0
}

// setupVerschieben moves exactly the mails of the preview: those of the ticked groups without the ones unticked there.
func (s *server) setupVerschieben(w http.ResponseWriter, r *http.Request) {
	var b struct {
		DryRunID string
		Groups   []string // as the preview had them
		Exclude  []int
	}
	if err := bodyBis(r, &b, 8<<20); err != nil {
		sendJSON(w, 400, apiError{Error: lang.T("Ungültige Anfrage: ") + err.Error()})
		return
	}
	d, ok := s.setupPlanFuer(w, b.DryRunID)
	if !ok {
		return
	}
	on, err := s.angehakt()
	if err != nil {
		regelFehler(w, err)
		return
	}
	if !slices.Equal(on, b.Groups) { // switched in another window
		sendJSON(w, 409, apiError{Error: lang.T("Die Auswahl der Gruppen hat sich inzwischen geändert. Bitte die Vorschau noch einmal ansehen.")})
		return
	}
	weg := slices.Clone(b.Exclude)
	n := 0
	for _, q := range d.plans[d.account].Sources {
		for _, it := range q.Items {
			if g := d.setup.groupOf[it.RuleID]; g != "" && !slices.Contains(on, g) {
				weg = append(weg, n)
			}
			n++
		}
	}
	j, status, err := s.startApply(anwenden{dryRunID: d.id, weg: map[string][]int{d.account: weg}, eigenerLauf: true, setup: true, danach: func(j *job) {
		for _, x := range j.Results {
			m, _ := x.(map[string]any)
			id, _ := m["runId"].(string)
			moved, _ := m["moved"].(int)
			planned, _ := m["planned"].(int)
			skipped, _ := m["skipped"].(int)
			if id != "" && moved > 0 {
				s.setupAendern(func(z *setupState) { z.Runs = append(z.Runs, setupRun{id, moved, planned - skipped}) })
			}
		}
	}})
	if err != nil {
		sendJSON(w, status, apiError{Error: err.Error()})
		return
	}
	sendJSON(w, 200, map[string]string{"id": j.ID})
}

// --- How far a job is, in numbers

// fortschrittOut: job.Progress.
type fortschrittOut struct {
	Phase string `json:"phase"`
	Done  int    `json:"done"`
	Total int    `json:"total"`
}

const (
	phaseLesen       = "read"    // sender, subject and header of each mail
	phaseText        = "text"    // the beginning of the text, for mails no other rule matches
	phaseBekannte    = "known"   // whom the owner has dealt with (vorabLesen)
	phaseAbsender    = "senders" // whether they are genuine, and who checks that here (sorter.LookAtSenders)
	phaseVerschieben = "move"
	phaseZurueck     = "undo"
	phaseBackup      = "backup"  // the mails in the backup, by the rules (planImBackup)
	phasePostfach    = "mailbox" // which of these are on the server as well: done and total are folders
)

func (s *server) fortschritt(j *job, phase string, done, total int) {
	s.mu.Lock()
	j.Progress = &fortschrittOut{phase, done, total}
	s.mu.Unlock()
}

// ordnerStand: job.Folders, how far one target folder is.
type ordnerStand struct {
	Folder string `json:"folder"` // its name (zielNamen)
	N      int    `json:"n"`
	Moved  int    `json:"moved"`
}

// ordnerStaende: where these plans move their mails, the largest first.
func ordnerStaende(plans map[string]*sorter.Plan, imBackup map[string]*backup.ResortPlan, ziele zielNamen) []ordnerStand {
	n := map[string]int{}
	for _, p := range imBackup {
		for _, it := range p.Items {
			n[it.ToMailbox]++
		}
	}
	for _, p := range plans {
		for _, src := range p.Sources {
			for _, it := range src.Items {
				n[it.Dest]++
			}
		}
	}
	je := map[string]int{} // several paths may be one folder of the rules
	for dest, k := range n {
		je[ziele.name(dest)] += k
	}
	out := []ordnerStand{}
	for name, k := range je {
		out = append(out, ordnerStand{Folder: name, N: k})
	}
	slices.SortFunc(out, func(a, b ordnerStand) int {
		return cmp.Or(cmp.Compare(b.N, a.N), cmp.Compare(a.Folder, b.Folder))
	})
	return out
}

// verschoben: n more mails are in a folder, so many of total in this account.
func (s *server) verschoben(j *job, folder string, n, done, total int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	j.Progress = &fortschrittOut{phaseVerschieben, done, total}
	if i := slices.IndexFunc(j.Folders, func(o ordnerStand) bool { return o.Folder == folder }); i >= 0 {
		j.Folders[i].Moved += n
	}
}

// zaehlend counts the mails that Apply moves with a client.
type zaehlend struct {
	sorter.Client
	n     int
	moved func(dest string, n, all int) // n just now, all of them so far
}

func (z *zaehlend) Move(ctx context.Context, mailbox string, uids []uint32, dest string) error {
	err := z.Client.Move(ctx, mailbox, uids, dest)
	if err == nil {
		z.n += len(uids)
		z.moved(dest, len(uids), z.n)
	}
	return err
}
