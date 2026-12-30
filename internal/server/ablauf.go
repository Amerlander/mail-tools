package server

import (
	"cmp"
	"slices"
	"strings"

	"mail-tools/internal/accounts"
	"mail-tools/internal/backup"
	"mail-tools/internal/lang"
	"mail-tools/internal/sorter"
)

// --- One run of „Jetzt synchronisieren“ (kurz.go), step by step, each waiting for the end of the one before: save the mails, then sort the mailboxes with „Postfach
// sortieren“ (methode.go), where the backup follows (mitziehen.go), then look through new spam there for genuine mails (keinspam.go), and last match the
// mailboxes with the backup as a whole that are due for it (abgleich.go). What was saved lies in
// the backup before anything changes in the mailbox, so an account whose backup fails is left alone there in this run; the others go on.

type ablauf struct {
	s     *server
	k     *kurzJob
	names []string // the accounts to sort
	lauf  Lauf     // for the run history

	status  string
	problem bool
	teile   []string // what was done, for the message
	warum   string   // why it stopped early

	gescheitert []string               // accounts whose backup failed
	wissen      map[string]kontoWissen // as it was when the run began (merkeWissen)
}

func (s *server) kurzAblauf(k *kurzJob, names []string) {
	a := &ablauf{s: s, k: k, names: names, status: "done", lauf: Lauf{ID: k.ID, At: k.StartedAt, Trigger: k.Trigger, Only: k.Account}}
	a.laufen()
	a.lauf.Status = a.status
	s.kurzEnde(k, KurzErgebnis{Trigger: k.Trigger, Status: a.status, Message: a.meldung(), Problem: a.problem}, a.lauf)
}

func (a *ablauf) laufen() {
	if a.sichernUndSortieren(); a.status == "done" && a.s.Backup != nil {
		a.abgleichen()
	}
}

func (a *ablauf) sichernUndSortieren() {
	s := a.s
	err := a.merkeWissen()
	if s.Backup != nil {
		if !a.weiter("sichern") || !a.sichern() {
			return
		}
	}
	if err != nil {
		a.fehler(schrittSortieren, "", fehlertext(err))
		return
	}
	if len(a.names) == 0 || !a.weiter("sortieren") { // from here on no method changes (wirdBewegt)
		return
	}
	a.names = slices.DeleteFunc(a.names, func(n string) bool { return slices.Contains(a.gescheitert, n) || sorter.MayMove(s.Accounts, n) != nil })
	if len(a.names) == 0 {
		return
	}
	if a.server(); a.status == "done" && s.KeinSpamFile != "" {
		a.spamDurchsehen()
	}
}

// merkeWissen: the mails this run saves must not change what it moves on the server. Whoever is known, and who checks the senders there, is
// the one it was before, as when the server was sorted first.
func (a *ablauf) merkeWissen() error {
	a.wissen = map[string]kontoWissen{}
	for _, n := range a.names {
		senders, err := a.s.bekannte(n)
		if err != nil {
			return err
		}
		a.wissen[n] = kontoWissen{senders, a.s.Search.Judge(n).AsOfNow()}
	}
	return nil
}

// weiter: false if the run was cancelled before this step.
func (a *ablauf) weiter(step string) bool {
	if a.s.kurzSchritt(a.k, step, "") {
		return true
	}
	a.status = "cancelled"
	return false
}

// begonnen notes the job of the step. A cancel that came while it started still reaches it.
func (a *ablauf) begonnen(step, jobID string) {
	if !a.s.kurzSchritt(a.k, step, jobID) {
		a.s.schrittAbbrechen(step)
	}
}

func (a *ablauf) teil(format string, args ...any) {
	a.teile = append(a.teile, lang.T(format, args...))
}

// merke notes an error that does not stop the run.
func (a *ablauf) merke(step, account, text string) {
	account = cmp.Or(account, a.k.Account)
	a.lauf.Errors, a.problem = append(a.lauf.Errors, LaufFehler{step, account, text}), true
}

// fehler stops it.
func (a *ablauf) fehler(step, account, text string) {
	a.merke(step, account, text)
	a.status, a.warum = "error", satz(text)
	if account != "" {
		a.warum = a.s.kontoName(account) + ": " + a.warum
	}
}

func (a *ablauf) meldung() string {
	getan := strings.Join(a.teile, "; ")
	switch a.status {
	case "cancelled":
		if getan == "" {
			return lang.T("Synchronisieren abgebrochen, nichts geändert.")
		}
		return lang.T("Synchronisieren abgebrochen: ") + getan + "."
	case "error":
		if getan != "" {
			getan = lang.T(" Vorher: ") + getan + "."
		}
		return lang.T("Nicht fertig synchronisiert. ") + a.warum + getan
	}
	if getan == "" {
		return lang.T("Synchronisiert, es gab nichts zu tun.")
	}
	return lang.T("Synchronisiert: ") + getan + "."
}

// backupKonten: the accounts this run backs up.
func (a *ablauf) backupKonten() ([]string, error) {
	names, err := a.s.kurzBackupKonten()
	return slices.DeleteFunc(names, func(n string) bool { return a.k.Account != "" && n != a.k.Account }), err
}

// sichern is step 1. false: the run ends here.
func (a *ablauf) sichern() bool {
	s := a.s
	alle, err := s.Backup.BackupAccounts()
	var ziel []string
	if err == nil {
		alle = slices.DeleteFunc(alle, func(k accounts.Account) bool { return a.k.Account != "" && k.Name != a.k.Account })
		ziel, err = a.backupKonten()
	}
	nicht := func(text string) bool { // nothing was saved: the server stays as it is wherever a backup was wanted
		for _, k := range alle {
			a.gescheitert = append(a.gescheitert, k.Name)
		}
		a.merke(schrittSichern, "", text)
		a.teil("nichts gesichert: %s", strings.TrimSuffix(text, "."))
		return true
	}
	if err != nil {
		return nicht(fehlertext(err))
	}
	if len(alle) == 0 {
		a.teil("kein Postfach zum Sichern")
		return true
	}
	if len(ziel) == 0 {
		return nicht(lang.T("Für kein Postfach ist ein Passwort gespeichert."))
	}
	j, err := s.startSicherung(backup.RunOptions{Accounts: ziel, Mode: "inkrementell"}, false)
	if err != nil {
		return nicht(fehlertext(err))
	}
	a.begonnen("sichern", j.ID)
	<-j.Done()
	liste, fehler := laufSicherungen(j)
	a.lauf.Backup, a.lauf.Errors = liste, append(a.lauf.Errors, fehler...)
	ok := 0
	for _, x := range liste {
		if x.Status == "ok" {
			ok++
		} else {
			a.gescheitert = append(a.gescheitert, x.Account)
		}
	}
	if a.k.Account != "" && ok == 1 {
		a.teil("%s gesichert", s.kontoName(a.k.Account))
	} else if a.k.Account != "" {
		a.teil("%s nicht gesichert", s.kontoName(a.k.Account))
	} else if len(liste) == 1 {
		a.teil("%d von %d Postfach gesichert", ok, len(liste))
	} else {
		a.teil("%d von %d Postfächern gesichert", ok, len(liste))
	}
	filed := 0
	for _, x := range j.Accounts { // the job has ended
		filed += x.Filed
	}
	if filed == 1 {
		a.teil("1 neue Mail im Backup einsortiert")
	} else if filed > 1 {
		a.teil("%d neue Mails im Backup einsortiert", filed)
	}
	if j.Status == "cancelled" {
		a.status = "cancelled"
		return false
	}
	if n := len(liste) - ok; n > 0 {
		a.problem = true
		unberuehrt := ""
		if slices.ContainsFunc(a.names, func(x string) bool { return slices.Contains(a.gescheitert, x) }) {
			unberuehrt = lang.T(", auf dem Server dort nichts geändert")
		}
		a.teil("%d mit Fehler (Details unter „Backup“)%s", n, unberuehrt)
	}
	return true
}

func gezaehlt(results []any) (n int) {
	for _, r := range results {
		if m, ok := r.(map[string]any); ok {
			k, _ := m["moved"].(int)
			n += k
		}
	}
	return n
}

// server sorts: a dry run, and the moving of what it found.
func (a *ablauf) server() {
	s := a.s
	dry, grund := s.startDryRun(auftrag{account: "all", since: a.k.Since, limit: 5000, names: a.names, kurz: true, wissen: a.wissen})
	if grund != "" {
		a.fehler(schrittSortieren, "", grund)
		return
	}
	a.begonnen("sortieren", dry.ID)
	<-dry.done
	s.mu.Lock()
	status, text, id, failed, n := dry.Status, dry.Error, dry.DryRunID, dry.FailedAccount, gezaehlt(dry.Results)
	a.lauf.Sort = append(a.lauf.Sort, dry.konten...)
	s.mu.Unlock()
	konto := func(p *string) string {
		if p == nil {
			return ""
		}
		return *p
	}
	switch {
	case status == "cancelled":
		a.status = "cancelled"
		return
	case status != "done" || id == "":
		a.fehler(schrittSortieren, konto(failed), text)
		return
	case n == 0:
		a.teil("auf dem Server nichts zu verschieben")
		return
	}
	if !a.weiter("verschieben") {
		return
	}
	ap, _, err := s.startApply(anwenden{dryRunID: id, kurz: true})
	if err != nil {
		a.fehler(schrittSortieren, "", err.Error())
		return
	}
	a.begonnen("verschieben", ap.ID)
	<-ap.done
	s.mu.Lock()
	status, text, failed, n = ap.Status, ap.Error, ap.FailedAccount, gezaehlt(ap.Results)
	a.lauf.Sort = mitErgebnis(a.lauf.Sort, ap.Results)
	s.mu.Unlock()
	s.kurz.mu.Lock()
	a.k.Moved = n
	s.kurz.mu.Unlock()
	if n > 0 {
		a.teil("%s auf dem Server verschoben (rückgängig unter „Postfächer“)", mailsText(n))
	} else {
		a.teil("auf dem Server nichts verschoben")
	}
	switch status {
	case "done":
	case "cancelled":
		a.status = "cancelled"
	default:
		a.fehler(schrittSortieren, konto(failed), text)
	}
}

// ablaufKonten: the accounts a run sorts on the server, of all or only this one. Each needs its password, or the run does not begin.
func (s *server) ablaufKonten(account string) ([]string, error) {
	names, err := s.sortiertVon()
	if err != nil {
		return nil, err
	}
	names = slices.DeleteFunc(names, func(n string) bool { return account != "" && n != account })
	return names, s.pruefeKonten(names)
}
