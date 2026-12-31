package server

import (
	"cmp"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"mail-tools/internal/accounts"
	"mail-tools/internal/backup"
	"mail-tools/internal/lang"
	"mail-tools/internal/rules"
	"mail-tools/internal/sorter"
)

// --- API: the overview, the start page. One answer to „what needs the owner, does everything run, what was sorted“.
// Reads only (files in the data folder, the vault without decrypting it, the search index), never the mail server.

const (
	ueberfaelligAb   = 48 * time.Hour // with a schedule: a backup older than this (and than two intervals) is a problem
	laeufeUebersicht = 20
)

type uebersicht struct {
	Vault    bool `json:"vault"`    // there is a vault
	Accounts int  `json:"accounts"` // all accounts
	Backup   struct {
		Accounts int    `json:"accounts"`
		Today    int    `json:"today"`            // backed up today
		Oldest   string `json:"oldest,omitempty"` // last backup of the account that is furthest behind
		Copy     bool   `json:"copy"`             // there is a second copy and it is up to date
	} `json:"backup"`
	Next     *naechsteSchritte `json:"next,omitempty"` // „Nächste Schritte“ (schritte.go), nil without them
	Problems []problem         `json:"problems"`
	Matches  []abgleichFrage   `json:"matches"` // what the full match has to ask (abgleich.go)
	// Mails that are too old for the last place of the backup (expiry.go), nil without a backup
	Expiry *backup.ExpiryStatus `json:"expiry,omitempty"`
	States []kontoStand         `json:"states"` // every account, for the sidebar
	Sorted struct {
		Count  int    `json:"count"`            // since the owner last looked at them (gesehen.go), without undone runs
		SeenAt string `json:"seenAt,omitempty"` // when that was; empty: never, then since the start of the day
		From   int64  `json:"from"`             // the mails counted: from this place in the log
		UpTo   int64  `json:"upTo"`             // up to this one, which „Ansehen“ sends back
		// The same for the mails filed in the backup, by time (gesehen.go). Filed: how many of Count
		Filed     int          `json:"filed"`
		FiledFrom string       `json:"filedFrom"`
		FiledUpTo string       `json:"filedUpTo"`
		Folders   []ordnerZahl `json:"folders"` // all of them, the largest first
	} `json:"sorted"`
	Senders []absenderOhneRegel      `json:"senders"` // all of them, without the people the owner writes to, the hidden ones and those in Aside
	Hidden  []AusgeblendeterAbsender `json:"hidden"`  // all of them, newest first (ausgeblendet.go)
	Aside   *unbestaetigt            `json:"unconfirmed"`
	Genuine *vielleichtEcht          `json:"maybeGenuine"` // keinspam.go
	Suggest []vorschlag              `json:"suggested"`    // mails to go through (vorschlaege.go)
	Hint    regelHinweis             `json:"hint"`         // mails that would lie elsewhere since the rules changed (hinweis.go)
	Runs    []Lauf                   `json:"runs"`         // newest first, without their senders
	Plan    struct {
		IntervalHours int      `json:"intervalHours"`
		Between       string   `json:"between"` // how soon new mails come in, whatever the hours say (Zeitplan)
		NextRunAt     string   `json:"nextRunAt,omitempty"`
		Steps         Schritte `json:"steps"` // what a run does
		Does          string   `json:"does"`  // the same as one method or „mixed“ (laufTut)
	} `json:"schedule"`
}

// problem: something that does not run. Area is where the interface can fix or explain it. Account: the one it is about, „Postfächer“ shows it there.
type problem struct {
	Text    string `json:"text"`
	Area    string `json:"area"`
	Account string `json:"account,omitempty"`
}

type ordnerZahl struct {
	Folder string `json:"folder"`
	N      int    `json:"n"`
}

// kontoStand: how an account is doing, in a few words. Text is empty while nothing is wrong.
type kontoStand struct {
	Account string `json:"account"`
	Text    string `json:"text,omitempty"`
	Area    string `json:"area,omitempty"`   // where to fix it
	Backup  string `json:"backup,omitempty"` // last successful backup
	New     bool   `json:"new,omitempty"`    // never backed up, which is still an open step and no problem (schritte.go)
	Off     bool   `json:"off,omitempty"`    // paused

	CameIn *cameIn `json:"cameIn,omitempty"` // the last new mails between two runs (between.go)
}

type sortierterTag struct {
	Date    string       `json:"date"` // local day, YYYY-MM-DD
	Count   int          `json:"count"`
	Folders []ordnerZahl `json:"folders"` // where they went, the largest first
}

// absenderOhneRegel is one sender, however many accounts the mails are in: a rule for the address counts for all of them.
type absenderOhneRegel struct {
	Accounts []string `json:"accounts"`
	LaufAbsender
}

// Areas of the interface (packages/ui/public/navigation.js)
const (
	bereichKonten = "postfaecher"
	bereichBackup = "archiv/backup"
	bereichSuche  = "archiv/suche"
	bereichLaeufe = "postfaecher?laeufe"
	bereichRegeln = "sortieren/regeln"

	bereichUebertragen = "postfaecher?uebertragen"
	bereichAgenten     = "einstellungen/programm?agenten"
)

// bereichKonto is the row of one account on the page „Postfächer“, bereichOrdner the choice of its folders there.
func bereichKonto(name string) string  { return bereichKonten + "?konto=" + url.QueryEscape(name) }
func bereichOrdner(name string) string { return bereichKonten + "?ordnerwahl=" + url.QueryEscape(name) }

// zielNamen names a target folder alike for all accounts („Spam / Phishing & Betrug“), whatever separates the levels on
// the server.
type zielNamen rules.Folders

// zielNamen: without rules the folders keep the names of the server. What is wrong with the rules is said elsewhere.
func (s *server) zielNamen() zielNamen {
	if s.Config.Rules == nil {
		return nil
	}
	f, _ := s.Rules().Folders()
	return zielNamen(f)
}

// name of a target folder; the inbox stays „INBOX“, by which the interface knows it (wort says it in words).
func (z zielNamen) name(dest string) string {
	if strings.EqualFold(dest, "INBOX") {
		return "INBOX"
	}
	d := strings.TrimPrefix(strings.TrimPrefix(dest, "INBOX/"), "INBOX.")
	for _, f := range z {
		if d == strings.Join(f.Path, "/") || d == strings.Join(f.Path, ".") {
			return f.Name()
		}
	}
	return ordnerText(dest)
}

func tagesbeginn(t time.Time) time.Time {
	t = t.Local()
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.Local)
}

func (s *server) uebersichtGet(w http.ResponseWriter, r *http.Request) {
	u, err := s.uebersicht(time.Now())
	if err != nil {
		sendJSON(w, 500, apiError{Error: fehlertext(err)})
		return
	}
	sendJSON(w, 200, u)
}

func (s *server) uebersicht(now time.Time) (*uebersicht, error) {
	u := &uebersicht{Problems: []problem{}, Matches: []abgleichFrage{}, States: []kontoStand{}, Senders: []absenderOhneRegel{}, Runs: []Lauf{}}
	u.Sorted.Folders = []ordnerZahl{}
	info, err := s.Vault.List()
	if err != nil {
		return nil, err
	}
	konten, err := s.Accounts.List()
	if err != nil {
		return nil, err
	}
	u.Vault, u.Accounts = info != nil, len(konten)
	z := s.zeitplanLesen()
	u.Plan.IntervalHours, u.Plan.Between, u.Plan.Steps, u.Plan.Does = z.IntervalHours, z.between(), s.schritteJetzt(), s.laufTut()
	if next := s.naechsterLauf(z); !next.IsZero() {
		u.Plan.NextRunAt = next.UTC().Format("2006-01-02T15:04:05.000Z")
	}

	laeufe := s.laeufeListe()
	if err := s.uebersichtSortiert(u, now); err != nil {
		return nil, err
	}
	mode := ""
	if info != nil {
		mode = info.Mode
	}
	neu := false
	if u.Next, neu, err = s.schritte(konten, z, mode); err != nil {
		return nil, err
	}
	if err := s.uebersichtProbleme(u, konten, laeufe, z, neu, now); err != nil {
		return nil, err
	}
	if u.Aside, err = s.uebersichtUnbestaetigt(now); errors.Is(err, errUnbestaetigtUnlesbar) {
		u.Aside, u.Problems = &unbestaetigt{Senders: []unbestaetigtAbsender{}}, append(u.Problems, problem{Text: err.Error(), Area: bereichLaeufe})
	} else if err != nil {
		return nil, err
	}
	if u.Genuine, err = s.uebersichtKeinSpam(now); errors.Is(err, errKeinSpamUnlesbar) {
		u.Problems = append(u.Problems, problem{Text: err.Error(), Area: bereichLaeufe})
	} else if err != nil {
		return nil, err
	}
	if u.Suggest, err = s.uebersichtVorschlaege(now); errors.Is(err, sorter.ErrSuggestions) {
		u.Suggest, u.Problems = []vorschlag{}, append(u.Problems, problem{Text: err.Error(), Area: bereichLaeufe})
	} else if err != nil {
		return nil, err
	}
	u.Hidden = s.ausgeblendetListe()
	u.Hint = s.regelHinweisJetzt()
	own, err := s.Rules().AllOwn()
	if err == nil {
		_, err = s.Rules().Switches() // the choice of the rule groups stops every run too if it cannot be read
	}
	if err != nil {
		u.Problems = append(u.Problems, problem{Text: satz(fehlertext(err)), Area: bereichRegeln})
	}
	leute, err := s.bekannteLeute(konten)
	if err != nil {
		return nil, err
	}
	u.Senders = absenderOhneRegeln(konten, laeufe, func(account string, a LaufAbsender) bool {
		return leute(account, a.Address) || hatEigeneRegel(rules.Enabled(own), account, a) || slices.ContainsFunc(u.Hidden, func(h AusgeblendeterAbsender) bool { return strings.EqualFold(h.Address, a.Address) }) ||
			slices.ContainsFunc(u.Aside.Senders, func(x unbestaetigtAbsender) bool { return strings.EqualFold(x.Address, a.Address) }) // one question at a time: whether the sender is genuine comes first
	})

	undone, err := sorter.UndoneRuns(s.StateDir)
	if err != nil {
		return nil, err
	}
	for _, l := range laeufe[:min(len(laeufe), laeufeUebersicht)] {
		l.Sort = slices.Clone(l.Sort) // the stored run stays as it is
		for i, k := range l.Sort {
			l.Sort[i].Undone = k.RunID != "" && undone[k.Account+"|"+k.RunID]
			l.Sort[i].Senders = nil // up to absenderMax for each run and account, and nobody reads them here
		}
		u.Runs = append(u.Runs, l)
	}
	return u, nil
}

// uebersichtSortiert: what was moved since the owner last looked, from the log of the moves (so runs of the command line count too).
func (s *server) uebersichtSortiert(u *uebersicht, now time.Time) error {
	neu, g, err := s.neuSortiert(now)
	if err != nil {
		return err
	}
	u.Sorted.From, u.Sorted.UpTo = neu.From, neu.End
	if g != nil {
		u.Sorted.SeenAt = g.At
	}
	n, ziele := map[string]int{}, s.zielNamen()
	for _, r := range neu.Runs {
		u.Sorted.Count += len(r.Mails)
		for _, m := range r.Mails {
			n[ziele.wort(m.Dest)]++
		}
	}
	gefiled, from, upTo, err := s.neuGefiled(g, now)
	if err != nil {
		return err
	}
	u.Sorted.FiledFrom, u.Sorted.FiledUpTo = from, upTo
	for _, k := range gefiled {
		u.Sorted.Filed += len(k.mails)
		for _, m := range k.mails {
			n[ziele.wort(m.Folder())]++
		}
	}
	u.Sorted.Count += u.Sorted.Filed
	u.Sorted.Folders = nachGroesse(n)
	return nil
}

// uebersichtProbleme: the state of the backup and everything that does not run. neu: that an account has no backup yet is a step (schritte.go).
func (s *server) uebersichtProbleme(u *uebersicht, konten []accounts.Account, laeufe []Lauf, z Zeitplan, neu bool, now time.Time) error {
	bei := func(account, area, format string, args ...any) {
		u.Problems = append(u.Problems, problem{Text: lang.T(format, args...), Area: area, Account: account})
	}
	add := func(area, format string, args ...any) { bei("", area, format, args...) }
	anzeige := map[string]string{}
	if s.methodeFehler != nil {
		add(bereichKonten, "Die Postfächer ließen sich nicht auf die neuen Methoden umstellen, deshalb wird keines sortiert: %s", satz(fehlertext(s.methodeFehler)))
	}
	var gebraucht []string // accounts that are not paused
	for _, k := range konten {
		anzeige[k.Name] = k.Display
		if !k.Paused {
			gebraucht = append(gebraucht, k.Name)
		}
		u.States = append(u.States, kontoStand{Account: k.Name, Off: k.Paused, CameIn: s.betweenLast(k.Name)})
	}
	name := func(k string) string { return cmp.Or(anzeige[k], k) }
	// stand: what the sidebar says at the account; the first thing wrong stays
	stand := func(k, area, format string, args ...any) {
		for i := range u.States {
			if x := &u.States[i]; x.Account == k && x.Text == "" {
				x.Text, x.Area = lang.T(format, args...), area
			}
		}
	}
	if !u.Vault || len(konten) == 0 {
		return nil // nothing set up yet, the interface says so
	}

	ohne := []string{}
	if !envPassword() {
		var err error
		if ohne, err = s.Vault.Missing(gebraucht); err != nil {
			return err
		}
	}
	for _, k := range ohne {
		bei(k, bereichKonto(k), "%s: Es ist kein Passwort gespeichert.", name(k))
		stand(k, bereichKonto(k), "Passwort fehlt")
	}

	for _, k := range konten {
		if !k.Sorter.Enabled {
			continue
		}
		if weg := s.ordnerFehlen(k); len(weg) > 0 {
			ziele, wo := s.zielNamen(), bereichOrdner(k.Name)
			for i := range weg {
				weg[i] = lang.T("„") + ziele.name(weg[i]) + lang.T("“")
			}
			if len(weg) == 1 {
				bei(k.Name, wo, "%s: Der Ordner %s ist nicht mehr da. Mails dafür bleiben liegen, bis du einen anderen wählst.", k.Display, weg[0])
			} else {
				bei(k.Name, wo, "%s: Die Ordner %s sind nicht mehr da. Mails dafür bleiben liegen, bis du andere wählst.", k.Display, strings.Join(weg, ", "))
			}
			stand(k.Name, wo, "Ordner fehlt")
		}
	}

	s.followProblems(now, func(k, text string) {
		bei(k, bereichUebertragen, "%s", text)
		stand(k, bereichUebertragen, "Neue Mails kommen nicht mit")
	})

	// Sorting: the last run that sorted, or wanted to. What failed at an account that is not sorted any more is done with.
	sortiert := map[string]bool{}
	for _, k := range konten {
		sortiert[k.Name] = k.Sorter.Enabled
	}
	seither := map[string]bool{} // synced alone after that run
	for i, l := range laeufe {
		f := slices.DeleteFunc(fehlerVon(l, schrittSortieren), func(x LaufFehler) bool {
			an, da := sortiert[x.Account]
			return da && !an || seither[x.Account] || x.Account == "" && !u.Plan.Steps.Server && i > 0 // a run that did not even begin, as long as it is the last one
		})
		if len(l.Sort) == 0 && len(f) == 0 {
			continue
		}
		for _, x := range f {
			wo, area := "", bereichKonten
			if x.Account != "" {
				wo, area = lang.T(" bei %s", name(x.Account)), bereichKonto(x.Account)
				stand(x.Account, area, "Sortieren gescheitert")
			}
			bei(x.Account, area, "Sortieren %s%s gescheitert: %s", zeitWort(parseZeit(l.At), now), wo, satz(x.Text))
		}
		if l.Only == "" {
			break
		}
		seither[l.Only] = true // it says nothing of the others
	}
	// Sorting the backup: only what the last run says, the list of runs knows more
	if len(laeufe) > 0 {
		for _, x := range fehlerVon(laeufe[0], schrittNachsortieren) {
			wo := ""
			if x.Account != "" {
				wo = lang.T(" von %s", name(x.Account))
			}
			bei(x.Account, bereichLaeufe, "Backup%s %s nicht sortiert: %s", wo, zeitWort(parseZeit(laeufe[0].At), now), satz(x.Text))
		}
		for _, x := range fehlerVon(laeufe[0], schrittSpam) {
			bei(x.Account, bereichLaeufe, "Spam von %s %s nicht durchgesehen: %s", name(x.Account), zeitWort(parseZeit(laeufe[0].At), now), satz(x.Text))
		}
	}
	if len(laeufe) == 0 && z.LastRun != nil && z.LastRun.Problem { // from before there was a run history
		add(bereichLaeufe, "%s", z.LastRun.Message)
	}

	if s.Backup != nil {
		st, err := s.Backup.GetStatus()
		if err != nil {
			return err
		}
		u.Backup.Accounts = len(st.Accounts)
		if u.Next != nil {
			u.Next.schritteBackup(st)
			if u.Next.Look, err = s.blickSchritt(st); err != nil {
				add(bereichAgenten, "%s", satz(fehlertext(err))) // agents.json or passkeys.json cannot be read
			}
		}
		if len(st.Accounts) == 0 {
			add(bereichKonten, "Kein Postfach wird gesichert.")
		}
		grenze := max(ueberfaelligAb, 2*time.Duration(z.IntervalHours)*time.Hour)
		schlecht := false
		for _, a := range st.Accounts {
			last := time.Time{}
			if str, ok := a.LastSuccessAt.(string); ok {
				last = parseZeit(str)
			}
			if !last.IsZero() {
				if !last.Before(tagesbeginn(now)) {
					u.Backup.Today++
				}
				iso := last.UTC().Format("2006-01-02T15:04:05.000Z")
				if u.Backup.Oldest == "" || iso < u.Backup.Oldest {
					u.Backup.Oldest = iso
				}
				if i := slices.IndexFunc(u.States, func(x kontoStand) bool { return x.Account == a.Name }); i >= 0 {
					u.States[i].Backup = iso
				}
			}
			vorher, hier := len(u.Problems), bereichKonto(a.Name)
			switch {
			case slices.Contains(ohne, a.Name): // said already
			case a.Anzeige == "fehler":
				text, _ := a.Error.(string)
				bei(a.Name, hier, "%s: Die letzte Sicherung ist gescheitert: %s", name(a.Name), satz(cmp.Or(text, lang.T("Grund unbekannt"))))
				stand(a.Name, hier, "Sicherung gescheitert")
			case a.Anzeige == "nie" && neu:
				if i := slices.IndexFunc(u.States, func(x kontoStand) bool { return x.Account == a.Name }); i >= 0 {
					u.States[i].New = true
				}
			case a.Anzeige == "nie":
				bei(a.Name, hier, "%s: Noch nie gesichert.", name(a.Name))
				stand(a.Name, hier, "noch nie gesichert")
			case a.Anzeige == "unsicher":
				bei(a.Name, hier, "%s: Der Stand der Sicherung ist unklar.", name(a.Name))
				stand(a.Name, hier, "Stand unklar")
			case a.Anzeige == "veraltet" || z.IntervalHours > 0 && now.Sub(last) > grenze:
				tage := int(now.Sub(last).Hours() / 24)
				bei(a.Name, hier, "%s: Seit %d Tagen nicht gesichert.", name(a.Name), tage)
				stand(a.Name, hier, "seit %d Tagen nicht gesichert", tage)
			}
			if schlecht = schlecht || len(u.Problems) > vorher; len(u.Problems) == vorher && a.Match != nil && a.Match.Error != "" {
				bei(a.Name, hier, "%s: Der Abgleich mit dem Postfach %s ist gescheitert: %s", name(a.Name), zeitWort(parseZeit(a.Match.TriedAt), now), satz(a.Match.Error))
				stand(a.Name, hier, "Abgleich gescheitert")
			}
		}
		answered := s.answered()
		u.Matches = slices.DeleteFunc(abgleichFragen(st), func(f abgleichFrage) bool { return answered[f.Account] })
		if !schlecht && len(ohne) == 0 { // the last backup did not even start, no account knows about it
			for _, l := range laeufe {
				f := fehlerVon(l, schrittSichern)
				if len(l.Backup) == 0 && len(f) == 0 {
					continue
				}
				for _, x := range f {
					if x.Account == "" {
						add(bereichKonten, "Sicherung %s gescheitert: %s", zeitWort(parseZeit(l.At), now), satz(x.Text))
					}
				}
				break
			}
		}
	}

	if err := s.uebersichtDateien(u, add); err != nil {
		return err
	}

	if s.Search != nil {
		s.mu.Lock()
		aussteht := s.indexAussteht() || s.sucheGrund() != "" // the update is running or comes after the current run
		s.mu.Unlock()
		if !aussteht {
			if st, err := s.Search.Status(); err == nil && st.Exists && (st.Veraltet != nil || !st.SchemaOk) {
				add(bereichSuche, "Die Suche kennt noch nicht alle gesicherten Mails.")
			}
		}
	}
	return nil
}

func fehlerVon(l Lauf, step string) []LaufFehler {
	var out []LaufFehler
	for _, f := range l.Errors {
		if f.Step == step {
			out = append(out, f)
		}
	}
	return out
}

// seitWort is zeitWort after „seit“: „heute um 14:00“ or „21.10. um 14:00“.
func seitWort(t, now time.Time) string {
	return strings.TrimPrefix(strings.TrimPrefix(zeitWort(t, now), "am "), "on ")
}

// zeitWort: „heute um 14:00“, „gestern um 08:00“ or „am 21.10. um 14:00“.
func zeitWort(t, now time.Time) string {
	t = t.Local()
	switch tagesbeginn(t) {
	case tagesbeginn(now):
		return lang.T("heute um %s", t.Format("15:04"))
	case tagesbeginn(tagesbeginn(now).Add(-time.Hour)):
		return lang.T("gestern um %s", t.Format("15:04"))
	}
	return t.Format(lang.T("am 02.01. um 15:04"))
}

// hatEigeneRegel: an own rule made since the last run sorts every mail of this sender. „Kein Rundbrief“ holds for this message without
// a subject, but not for every mail.
func hatEigeneRegel(own []*rules.Rule, account string, a LaufAbsender) bool {
	m := &rules.Message{From: a.Name + " <" + a.Address + ">", Headers: map[string]string{}}
	return slices.ContainsFunc(own, func(r *rules.Rule) bool {
		return (r.Account == "" || r.Account == account) && r.When.Matches(m) && !r.Uses(rules.FieldKind)
	})
}

// bekannteLeute says of a sender without a rule that nobody is to be asked for one: the owner has written to that address, and mails from people stay
// in the inbox on purpose. As of now, not of the run, so whoever the owner has written to by the latest backup is out without another run. As long as an account waits
// for its first backup, this holds for all its senders: people cannot be told from the others yet, and asking for rules for them right after the setup
// would be wrong. An account that is not backed up at all is told everything there is.
func (s *server) bekannteLeute(konten []accounts.Account) (func(account, address string) bool, error) {
	if s.Search == nil {
		return func(string, string) bool { return false }, nil
	}
	contacts, err := s.Search.Contacts(nil)
	if err != nil {
		return nil, err
	}
	wartet := map[string]bool{}
	for _, k := range konten {
		wartet[k.Name] = s.Backup != nil && k.Backup.Enabled && !contacts.Covers(k.Name)
	}
	return func(account, address string) bool { return wartet[account] || contacts.WroteTo(address) }, nil
}

// absenderOhneRegeln: frequent senders without a rule, as of the last run of each account, except those left out (weg). The one with the
// most mails comes first.
func absenderOhneRegeln(konten []accounts.Account, laeufe []Lauf, weg func(account string, a LaufAbsender) bool) []absenderOhneRegel {
	out := []absenderOhneRegel{}
	for _, k := range konten {
		if !k.Sorter.Enabled {
			continue
		}
	suche:
		for _, l := range laeufe {
			for _, x := range l.Sort {
				if x.Account == k.Name && !x.Again {
					for _, a := range x.Senders {
						if weg(k.Name, a) {
							continue
						}
						if i := slices.IndexFunc(out, func(o absenderOhneRegel) bool { return strings.EqualFold(o.Address, a.Address) }); i >= 0 {
							out[i].Accounts, out[i].N = append(out[i].Accounts, k.Name), out[i].N+a.N
							continue
						}
						out = append(out, absenderOhneRegel{[]string{k.Name}, a})
					}
					break suche
				}
			}
		}
	}
	slices.SortStableFunc(out, func(a, b absenderOhneRegel) int { return cmp.Compare(b.N, a.N) })
	return out
}
