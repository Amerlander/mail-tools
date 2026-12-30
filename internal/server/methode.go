package server

import (
	"cmp"
	"errors"
	"net/http"
	"os"
	"slices"
	"time"

	"mail-tools/internal/accounts"
	"mail-tools/internal/backup"
	"mail-tools/internal/lang"
	"mail-tools/internal/sorter"
)

// --- One method per mailbox (accounts.Method, docs/plan/mailbox-methods-plan.md): what a run does there follows from it alone. A run saves the mails of every
// account that is not paused and sorts those with „Postfach sortieren“. The steps in schedule.json that decided on this before are still written, to match,
// for an earlier version on the same data folder.
//
// Only the owner sets a method: under „Postfächer“, or when the assistant for a new installation asks for it (einrichtung.go).

// ChangeOver takes over a data folder of an earlier version: every account gets the method that does what a run did there until now. The server does it by
// itself; the command line, which goes without one, calls it before it sorts. Of the config it needs what New has too: Accounts, StateDir, Backup,
// ZeitplanFile and SetupFile.
func ChangeOver(c Config) error {
	return (&server{Config: c}).umstellen()
}

// umstellen: nobody's server is sorted afterwards that was not before. Done once per account; what an earlier version changed since is taken in at every start.
func (s *server) umstellen() error {
	if s.Accounts == nil {
		return nil
	}
	list, err := s.Accounts.List()
	if err != nil || len(list) == 0 {
		return err
	}
	z := s.zeitplanLesen()
	steps := z.schritte()
	nichtVerschoben, err := s.setupErste()
	if err != nil {
		return err
	}
	gesichert := map[string]string{}
	neu, err := s.Accounts.ChangeOver(z.Since, func(k accounts.Account) (accounts.Method, bool) {
		sorts, saves := k.Sorter.Enabled, k.Backup.Enabled
		if !sorts && !saves {
			return accounts.BackupOnly, true
		}
		if !saves || !steps.Backup {
			gesichert[k.Name] = time.Now().Format("2006-01-02")
		}
		switch {
		case sorts && steps.Server && !nichtVerschoben[k.Name]: // the assistant for a new installation promises to move nothing without a click
			return accounts.SortServer, false
		case !sorts && s.backupNachRegeln(k.Name):
			return accounts.SortBackup, false
		}
		return accounts.BackupOnly, false
	})
	if err != nil {
		return err
	}
	if z.Steps != nil && !z.Steps.Server { // written by this version with a mailbox to sort it would be ticked: an earlier version has unticked it since
		wartet, err := s.setupWartet()
		if err != nil {
			return err
		}
		nur := accounts.BackupOnly
		for _, k := range list {
			if k, err = s.Accounts.Get(k.Name); err != nil {
				return err
			}
			if k.Method == accounts.SortServer && !wartet[k.Name] {
				if _, err := s.Accounts.Update(k.Name, accounts.Patch{Method: &nur}); err != nil {
					return err
				}
			}
		}
	}
	var gewaehlt []string
	for _, k := range neu {
		if !nichtVerschoben[k.Name] {
			gewaehlt = append(gewaehlt, k.Name)
		}
	}
	if err := s.setupGewaehlt(gewaehlt...); err != nil {
		return err
	}
	if s.ZeitplanFile == "" {
		return nil
	}
	if z.Since != "" || len(neu) > 0 {
		if _, err := s.zeitplanSchreiben(func(z *Zeitplan) {
			z.Since = ""
			if len(gesichert) > 0 {
				z.SavedFrom = gesichert
			}
		}); err != nil {
			return err
		}
	}
	return s.schritteSchreiben()
}

// backupNachRegeln: the owner had the backup of this account sorted by the rules („Backup nachsortieren“), and not all of that was taken back. If that
// cannot be read, it counts as sorted: then the folders stay as they are.
func (s *server) backupNachRegeln(account string) bool {
	if s.Backup == nil {
		return false
	}
	dir, err := s.dataDir()
	if err != nil {
		return true
	}
	runs, err := backup.ListResortRuns(dir, []string{account}, 0)
	return err != nil || slices.ContainsFunc(runs, func(r *backup.ResortRun) bool { return r.Undone == nil && !r.Compare })
}

// schritteSchreiben: the steps for an earlier version, where they were for all accounts. Call after every change of a method.
func (s *server) schritteSchreiben() error {
	if s.ZeitplanFile == "" {
		return nil
	}
	z := s.zeitplanLesen()
	names, err := s.sortiertVon()
	if err != nil {
		return err
	}
	soll := Schritte{Backup: true, Server: len(names) > 0}
	if z.Steps != nil && *z.Steps == soll {
		return nil
	}
	_, err = s.zeitplanSchreiben(func(z *Zeitplan) { z.Steps = &soll })
	return err
}

// sortiertVon: the accounts a run sorts on the server, whoever starts it.
func (s *server) sortiertVon() ([]string, error) {
	names, err := sorter.AccountNames(s.Accounts, "all")
	if err != nil || len(names) == 0 {
		return names, err
	}
	wartet, err := s.setupWartet()
	return slices.DeleteFunc(names, func(n string) bool { return wartet[n] }), err
}

func keinSortiertes() error {
	return lang.Error("Kein Postfach steht auf „Postfach sortieren“. Umstellen kannst du das unter „Postfächer“.")
}

// schritteJetzt: what a run started by hand does now.
func (s *server) schritteJetzt() Schritte {
	if s.Accounts == nil { // in tests
		return Schritte{Backup: true}
	}
	names, _ := s.sortiertVon() // unreadable: every page says so already
	return Schritte{Backup: true, Server: len(names) > 0}
}

// laufTut: what a run does in the mailboxes, for the sentences about it: the method all of them have, or „mixed“. One no run sorts yet (setupWartet) counts
// as only backed up, and a paused one not at all.
func (s *server) laufTut() string {
	if s.Accounts == nil { // in tests
		return string(accounts.BackupOnly)
	}
	list, _ := s.Accounts.List() // unreadable: every page says so already
	wartet, _ := s.setupWartet()
	tut := ""
	for _, k := range list {
		m := string(k.Method)
		if wartet[k.Name] {
			m = string(accounts.BackupOnly)
		}
		switch {
		case k.Paused || m == tut:
		case tut == "":
			tut = m
		default:
			return "mixed"
		}
	}
	return cmp.Or(tut, string(accounts.BackupOnly))
}

// wirdBewegt says why the method cannot be changed right now, empty if it can: something is moving or deleting on a server by the one that counts.
func (s *server) wirdBewegt() string {
	if k := s.kurzUnterwegs(); k != nil && k.Step != "sichern" {
		return lang.T("Gerade wird synchronisiert. Bitte warten, bis es fertig ist.")
	}
	if s.Backup != nil && s.Backup.Deletes() {
		return lang.Word(belegtBackup)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.job != nil && s.job.Status == "running" || s.korrektur || s.betweenRun != nil {
		return s.belegt()
	}
	return ""
}

// methodeSetzen changes the method of an account, and what follows from it. chosen: by the owner under „Postfächer“, so the assistant need not ask any more.
func (s *server) methodeSetzen(name string, p accounts.Patch, chosen bool) (accounts.Account, error) {
	s.methode.Lock()
	defer s.methode.Unlock()
	was, err := s.Accounts.Get(name)
	if err != nil {
		return was, err
	}
	k, err := s.Accounts.Update(name, p)
	if err == nil && was.Method == accounts.SortBackup && k.Method != accounts.SortBackup { // its folders are not those of the mailbox: one match is offered
		err = s.abgleichAnbieten(k)
	}
	if err == nil && chosen {
		err = s.setupGewaehlt(name)
	}
	if err == nil {
		err = s.schritteSchreiben()
	}
	return k, err
}

// abgleichAnbieten: the overview offers to match the mailbox with its backup, as soon as the next run has worked out what that would move.
func (s *server) abgleichAnbieten(k accounts.Account) error {
	if s.Backup == nil {
		return nil
	}
	dir, err := s.dataDir()
	if err != nil {
		return err
	}
	root, err := backup.AccountRoot(dir, k.Name)
	if err != nil {
		return err
	}
	if _, err := os.Stat(root); errors.Is(err, os.ErrNotExist) { // nothing is backed up yet
		return nil
	}
	return backup.OfferMatch(dir, k)
}

// setupGewaehlt: the owner has chosen the method of these accounts.
func (s *server) setupGewaehlt(names ...string) error {
	if s.SetupFile == "" {
		return nil
	}
	setup := s.setupLesen()
	if !slices.ContainsFunc(append(setup.konten(), setup.Waiting...), func(k setupKonto) bool { return !k.Chosen && slices.Contains(names, k.Account) }) {
		return nil
	}
	return s.setupAendern(func(z *setupState) {
		z.jedes(func(k *setupKonto) { k.Chosen = k.Chosen || slices.Contains(names, k.Account) })
	})
}

// jedes calls fn for every account that went through the assistant or waits for its turn.
func (z *setupState) jedes(fn func(k *setupKonto)) {
	fn(&z.setupKonto)
	for i := range z.Waiting {
		fn(&z.Waiting[i])
	}
	for i := range z.Earlier {
		fn(&z.Earlier[i])
	}
}

// einrichtungZurueck: everything the assistant moved in this account is back in the inbox. The next run would move it again, so the account is only backed up
// from now on, unless the owner has set its method under „Postfächer“. While the assistant is at it no run sorts it anyway (setupWartet).
func (s *server) einrichtungZurueck(account string) error {
	if s.SetupFile == "" {
		return nil
	}
	setup := s.setupLesen()
	konten := append(setup.konten(), setup.Waiting...)
	i := slices.IndexFunc(konten, func(k setupKonto) bool { return k.Account == account })
	if i < 0 || konten[i].Chosen || !konten[i].Done || len(konten[i].Runs) == 0 {
		return nil
	}
	undone, err := sorter.UndoneRuns(s.StateDir)
	if err != nil || slices.ContainsFunc(konten[i].Runs, func(r setupRun) bool { return !undone[account+"|"+r.RunID] }) {
		return err
	}
	m := accounts.BackupOnly
	_, err = s.methodeSetzen(account, accounts.Patch{Method: &m}, false)
	return err
}

// regelKonten: the accounts whose inbox is measured by the rules: those sorted by them, on the server or in the backup, and those the assistant for a new
// installation is setting up, whatever their method: it may suggest rules there too. Only those sorted on the server may be moved in (pruefeKonten).
func (s *server) regelKonten() ([]string, error) {
	list, err := s.Accounts.List()
	if err != nil {
		return nil, err
	}
	names, offen := []string{}, s.einzurichten()
	for _, k := range list {
		if k.Sorts() || !k.Paused && slices.Contains(offen, k.Name) {
			names = append(names, k.Name)
		}
	}
	slices.Sort(names)
	return names, nil
}

// einzurichten: the accounts the assistant for a new installation is not done with.
func (s *server) einzurichten() (out []string) {
	if s.SetupFile == "" {
		return nil
	}
	for _, k := range s.setupLesen().offene(func(string) bool { return true }) {
		out = append(out, k.Account)
	}
	return out
}

// pruefeRegelKonten is pruefeKonten for regelKonten: to try rules on their inboxes.
func (s *server) pruefeRegelKonten(names []string) error {
	if err := s.pruefeLesen(names); err != nil {
		return err
	}
	da, err := s.regelKonten()
	if err != nil {
		return err
	}
	return sorter.MayMove(s.Accounts, slices.DeleteFunc(slices.Clone(names), func(n string) bool { return slices.Contains(da, n) })...)
}

// methodeAngaben reads method, paused and since from a request into the patch; false: answered with an error already.
func methodeAngaben(w http.ResponseWriter, method *accounts.Method, paused *bool, since *string, p *accounts.Patch) bool {
	if method != nil && !method.Valid() {
		sendJSON(w, 400, apiError{Error: lang.T("Diese Methode gibt es nicht: ") + string(*method), Field: "method"})
		return false
	}
	if since != nil {
		if *since != "" && !reDatum.MatchString(*since) {
			sendJSON(w, 400, apiError{Error: lang.T("Datum im Format JJJJ-MM-TT angeben."), Field: "since"})
			return false
		}
		p.Sorter = &accounts.SorterPatch{Since: since}
	}
	p.Method, p.Paused = method, paused
	return true
}
