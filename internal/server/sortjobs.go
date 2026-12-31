package server

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"mail-tools/internal/accounts"
	"mail-tools/internal/backup"
	"mail-tools/internal/jsonx"
	"mail-tools/internal/lang"
	"mail-tools/internal/search"
	"mail-tools/internal/sorter"
)

// --- API: Sortieren (Probelauf, Anwenden, Rueckgaengig) als Aufgabe im Hintergrund, wie in packages/ui/server.js.
// Immer nur eine Aufgabe gleichzeitig. Abbrechen wirkt sofort: ein Probelauf endet ohne Vorschau, Anwenden und
// Rueckgaengig nach der laufenden Verschiebung (das Ergebnis bis dahin steht im Protokoll und laesst sich
// rueckgaengig machen).

const planTTL = 60 * time.Minute

// job ist die laufende oder letzte Aufgabe (GET /api/sorter/job). Felder wie in Node.
type job struct {
	ID              string   `json:"id"`
	Kind            string   `json:"kind"`
	Status          string   `json:"status"`
	Results         []any    `json:"results"`
	Log             []string `json:"log"`
	StartedAt       string   `json:"startedAt"`
	Account         string   `json:"account,omitempty"`  // „all“, or one; empty with others, then Accounts has them
	Accounts        []string `json:"accounts,omitempty"` // a dry run of the page: the accounts chosen there
	Agent           string   `json:"agent,omitempty"`    // name of the agent that started it (mcptools.go)
	Since           *string  `json:"since,omitempty"`
	DryRunID        string   `json:"dryRunId,omitempty"`
	RunID           string   `json:"runId,omitempty"`
	CurrentAccount  *string  `json:"currentAccount,omitempty"`
	CancelRequested bool     `json:"cancelRequested,omitempty"`
	Cancelled       bool     `json:"cancelled,omitempty"`
	Error           string   `json:"error,omitempty"`
	FailedAccount   *string  `json:"failedAccount,omitempty"`
	FinishedAt      string   `json:"finishedAt,omitempty"`
	CreatedAt       string   `json:"createdAt,omitempty"`
	ExpiresAt       string   `json:"expiresAt,omitempty"`

	Again    *neuSortieren   `json:"again,omitempty"`    // folders sorted again instead of the inbox
	Setup    bool            `json:"setup,omitempty"`    // the assistant counts or moves (einrichtung.go): nothing for „Probelauf“
	Draft    bool            `json:"draft,omitempty"`    // the same for the draft of the rules (entwurf.go)
	Kurz     bool            `json:"kurz,omitempty"`     // a step of a sync (kurz.go): its dry run is no trial to show, the mails move at once
	Progress *fortschrittOut `json:"progress,omitempty"` // of the account it works on; nil until there is something to count
	Folders  []ordnerStand   `json:"folders,omitempty"`  // apply: where the mails of all accounts go, the largest first

	cancel context.CancelFunc
	done   chan struct{} // geschlossen, wenn die Aufgabe endet
	konten []LaufSort    // dry run: the accounts planned so far, for the run history
	ende   func(j *job)  // called under s.mu when the job has ended, before anyone can see that (nil: nothing to do)

	imBackup bool // it holds the backup, where the same mails move too, so the index waits (backupNehmen)
}

// dryRun ist eine Vorschau, die sich genau einmal anwenden laesst (nur im Speicher).
type dryRun struct {
	id        string
	expiresAt time.Time
	account   string
	since     string
	names     []string
	plans     map[string]*sorter.Plan
	konten    []LaufSort
	neu       *neuSortieren
	agent     string     // ID of the agent it belongs to: only that one gets to see it, and nobody can apply it
	setup     *setupPlan // the count of the assistant, applied only through it (einrichtung.go)

	entwurf *entwurfPlan // with the draft of the rules, applied only once that is taken over (entwurf.go)

	stand map[string]serverStand // by account, for the comparison (vergleich.go); without where nobody looks at one

	imBackup map[string]*neuImBackup // with neu: what would move in the backup, by account. An account sorted only there has an empty plan

	rules map[string]string // with neu: the fingerprint of the rules it was made with, by account (sorterGilt)
}

func newID() string {
	b := make([]byte, 16)
	rand.Read(b)
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

func isoNow() string { return sorter.Stamp() }

func (s *server) aufraeumen() {
	for id, d := range s.dryRuns {
		if time.Now().After(d.expiresAt) {
			delete(s.dryRuns, id)
		}
	}
}

// --- Fortschritt der Aufgabe (unter s.mu, die Oberflaeche liest den Stand jederzeit)

func (s *server) logf(j *job, format string, args ...any) {
	s.mu.Lock()
	j.Log = append(j.Log, lang.T(format, args...))
	s.mu.Unlock()
}

func (s *server) setCurrent(j *job, name string) {
	s.mu.Lock()
	if name == "" {
		j.CurrentAccount = nil
	} else {
		j.CurrentAccount = &name
	}
	s.mu.Unlock()
}

func (s *server) addResult(j *job, r any) {
	s.mu.Lock()
	j.Results = append(j.Results, r)
	s.mu.Unlock()
}

// abgebrochen: Schlusszeile im Protokoll, wenn die Aufgabe selbst keine geschrieben hat (Abbruch beim Anmelden).
var abgebrochen = map[string]string{
	"dryrun": "Abgebrochen, nichts verschoben.",
	"apply":  "Abgebrochen. Was bis dahin verschoben ist, steht unter „Postfächer“.",
	"undo":   "Abgebrochen. Ein neuer Versuch schiebt den Rest zurück.",
}

// startJob startet work im Hintergrund, wenn nichts anderes laeuft (sonst der Grund).
func (s *server) startJob(j *job, work func(ctx context.Context, j *job) error) (grund string) {
	s.mu.Lock()
	if grund := s.belegt(); grund != "" {
		s.mu.Unlock()
		return grund
	}
	ctx, cancel := context.WithCancel(context.Background())
	j.ID, j.Status, j.Results, j.Log, j.StartedAt, j.cancel, j.done = newID(), "running", []any{}, []string{}, isoNow(), cancel, make(chan struct{})
	s.job = j
	s.mu.Unlock()
	go func() {
		err := work(ctx, j)
		s.mu.Lock()
		defer s.mu.Unlock()
		defer close(j.done)
		switch {
		case err == nil && ctx.Err() == nil:
			j.Status = "done"
		case ctx.Err() != nil && (err == nil || errors.Is(err, context.Canceled)):
			j.Status, j.Cancelled = "cancelled", true
			if last := j.Log[len(j.Log)-1]; !strings.HasPrefix(last, lang.T("Abgebrochen")) {
				j.Log = append(j.Log, lang.Word(abgebrochen[j.Kind]))
			}
		default:
			j.Status, j.Error = "error", fehlertext(err)
			if j.CurrentAccount != nil {
				name := *j.CurrentAccount
				j.FailedAccount = &name
			}
		}
		j.FinishedAt = isoNow()
		j.CancelRequested = false
		if j.imBackup {
			s.indexNachholen(false) // mitziehen says whether an update is due
		}
		if j.ende != nil {
			j.ende(j)
		}
		cancel()
	}()
	return ""
}

// antwortStart: id der gestarteten Aufgabe oder 409 mit dem Grund.
func antwortStart(w http.ResponseWriter, j *job, grund string) {
	if grund != "" {
		sendJSON(w, http.StatusConflict, apiError{Error: grund})
		return
	}
	sendJSON(w, 200, map[string]string{"id": j.ID})
}

// pruefeKonten: Vorbedingungen fuer alle Konten vor dem Lauf (ohne Entschluesselung, also ohne Hello-Abfrage): each is sorted on the server, and its
// password is there.
func (s *server) pruefeKonten(names []string) error {
	return s.pruefe(names, true)
}

// pruefeLesen is the same for what only reads the mailbox: the count of the assistant, the draft of the rules there, and the dry run of an agent. The method
// does not matter then.
func (s *server) pruefeLesen(names []string) error {
	return s.pruefe(names, false)
}

func (s *server) pruefe(names []string, sorts bool) error {
	list, err := s.Accounts.List()
	if err != nil {
		return err
	}
	known := map[string]bool{}
	for _, k := range list {
		known[k.Name] = true
	}
	var unbekannt []string
	for _, n := range names {
		if !known[n] {
			unbekannt = append(unbekannt, n)
		}
	}
	if len(unbekannt) > 0 {
		return errors.New(lang.T("Unbekanntes Postfach: ") + strings.Join(unbekannt, ", "))
	}
	if sorts {
		if err := sorter.MayMove(s.Accounts, names...); err != nil {
			return err
		}
	}
	if envPassword() {
		return nil
	}
	fehlend, err := s.Vault.Missing(names)
	if err != nil {
		return err
	}
	if len(fehlend) > 0 {
		return lang.Errorf("Kein Passwort gespeichert für: %s. Unter „Postfächer“ setzen.", s.kontoNamen(fehlend))
	}
	return nil
}

// verbinden: Zugangsdaten holen (ggf. Windows Hello) und anmelden, only to read.
func (s *server) verbinden(ctx context.Context, j *job, name string) (*sorter.IMAP, sorter.Conf, error) {
	s.logf(j, "%s: hole das Passwort aus dem Tresor …", s.kontoName(name))
	return s.postfach(ctx, name)
}

// verbindenZumSortieren is the same to move mails.
func (s *server) verbindenZumSortieren(ctx context.Context, j *job, name string) (*sorter.IMAP, error) {
	s.logf(j, "%s: hole das Passwort aus dem Tresor …", s.kontoName(name))
	c, _, err := s.postfachZumSortieren(ctx, name)
	return c, err
}

type regelZahl struct {
	ID      string `json:"id"`
	N       int    `json:"n"`
	Content *bool  `json:"content,omitempty"`
}

// regelListe wie Object.entries(summary).sort((a, b) => b[1] - a[1]) (stabil, bei Gleichstand erste zuerst).
func regelListe(c sorter.Counts, content map[string]bool) []regelZahl {
	out := []regelZahl{}
	for _, id := range c.Keys() {
		r := regelZahl{ID: id, N: c.Get(id)}
		if content != nil {
			v := content[id]
			r.Content = &v
		}
		out = append(out, r)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].N > out[j].N })
	return out
}

type absenderZahl struct {
	From string `json:"from"`
	N    int    `json:"n"`
}

// summarizePlan wie in server.js: was die Oberflaeche von einem Probelauf zeigt.
func summarizePlan(name string, p *sorter.Plan) map[string]any {
	var senders sorter.Counts
	for _, m := range p.Unmatched {
		senders.Add(m.From, 1)
	}
	top := []absenderZahl{}
	for _, f := range senders.Keys() {
		top = append(top, absenderZahl{f, senders.Get(f)})
	}
	sort.SliceStable(top, func(i, j int) bool { return top[i].N > top[j].N })
	top = top[:min(25, len(top))]
	inhalt := map[string]bool{}
	for _, src := range p.Sources {
		for _, it := range src.Items {
			if it.ByContent {
				inhalt[it.RuleID] = true
			}
		}
	}
	gone := []string{}
	for _, path := range p.GoneFolders {
		gone = append(gone, ordnerText(path))
	}
	return map[string]any{
		"account": name, "applied": false, "moved": p.Moved, "limited": p.Limited,
		"bodyChecked": p.BodyChecked, "bodyLimited": p.BodyLimited,
		"rules": regelListe(p.Summary, inhalt), "createdFolders": p.ToCreate,
		"unmatchedCount": len(p.Unmatched), "unmatchedTop": top, "starred": len(p.Starred), "byHand": len(p.Kept), "stayRule": len(p.Stay),
		"groupOff": len(p.Off), "groupsOff": regelListe(p.OffByGroup(), nil), // id: the name of the group
		"folderGone": len(p.Gone), "foldersGone": gone, "spared": len(p.Spared), "waiting": len(p.Waiting), "later": len(p.Later), "suggested": len(p.Suggest),
		"noId": p.NoID, "folders": len(p.Sources), "offered": p.Offered, // of folders sorted again; offered: more mails that could move, unticked
	}
}

func applyResult(name string, r *sorter.Result, abgewaehlt int, imBackup *backupErgebnis) map[string]any {
	var runID any
	if r.RunID != "" {
		runID = r.RunID
	}
	out := map[string]any{
		"account": name, "applied": true, "runId": runID, "planned": r.Planned, "moved": r.Moved, "skipped": r.Skipped, "excluded": abgewaehlt,
		"skippedSources": r.SkippedSources, "rules": regelListe(r.Summary, nil), "createdFolders": r.CreatedFolders,
	}
	if imBackup != nil {
		out["backup"] = imBackup
	}
	return out
}

var reDatum = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)

func (s *server) sorterRun(w http.ResponseWriter, r *http.Request) {
	b := map[string]any{}
	if err := body(r, &b); err != nil {
		sendJSON(w, 400, apiError{Error: lang.T("Ungültige Anfrage: ") + err.Error()})
		return
	}
	s.mu.Lock()
	grund := s.belegt()
	s.mu.Unlock()
	if grund != "" {
		sendJSON(w, 409, apiError{Error: grund})
		return
	}
	account, since, limit := "all", "", 5000
	if v, ok := b["account"]; ok && v != nil {
		account = jsonx.String(v)
	}
	var auswahl []string // „accounts“: several, but not all
	if v, ok := b["accounts"].([]any); ok {
		for _, x := range v {
			auswahl = append(auswahl, jsonx.String(x))
		}
		if len(auswahl) == 0 {
			sendJSON(w, 400, apiError{Error: lang.T("Bitte mindestens ein Postfach wählen.")})
			return
		}
	}
	if jsonx.Truthy(b["apply"]) {
		sendJSON(w, 400, apiError{Error: lang.T("Verschieben nur über eine Vorschau (Probelauf), siehe /api/sorter/apply.")})
		return
	}
	if v, ok := b["since"]; ok && v != nil {
		since = jsonx.String(v)
	}
	if since != "" && !reDatum.MatchString(since) {
		sendJSON(w, 400, apiError{Error: lang.T("Datum im Format JJJJ-MM-TT angeben."), Field: "since"})
		return
	}
	if n, ok := b["limit"].(float64); ok && n >= 1 {
		limit = int(n)
	} else if str, ok := b["limit"].(string); ok {
		fmt.Sscanf(str, "%d", &limit)
		limit = max(limit, 1)
	}
	var neu *neuSortieren
	if v, ok := b["again"]; ok && v != nil {
		raw, err := json.Marshal(v)
		if err == nil {
			err = json.Unmarshal(raw, &neu)
		}
		if err != nil {
			sendJSON(w, 400, apiError{Error: lang.T("Ungültige Anfrage: ") + err.Error()})
			return
		}
	}
	names, err := sorter.AccountNames(s.Accounts, account)
	if err == nil && neu != nil && account == "all" {
		var konten []accounts.Account
		konten, err = s.nochmalKonten()
		names = []string{}
		for _, k := range konten {
			names = append(names, k.Name)
		}
	}
	if err == nil && auswahl != nil {
		alle := names
		names = auswahl
		if len(auswahl) == 1 {
			account = auswahl[0]
		} else if slices.ContainsFunc(alle, func(n string) bool { return !slices.Contains(auswahl, n) }) {
			account = "" // job.Accounts names them
		}
	}
	gewaehlt := names
	if err == nil && len(names) == 0 {
		if err = keinSortiertes(); neu != nil {
			err = lang.Error("Kein Postfach wird sortiert. Eine Methode dafür wählst du unter „Postfächer“.")
		}
	}
	switch {
	case err != nil:
	case neu == nil:
		err = s.pruefeKonten(names)
	default:
		if names, err = neu.konten(names); err == nil {
			err = s.pruefeNochmal(names)
		}
	}
	if err != nil {
		sendJSON(w, 400, apiError{Error: fehlertext(err)})
		return
	}
	j, grund := s.startDryRun(auftrag{account: account, gewaehlt: gewaehlt, since: since, limit: limit, names: names, neu: neu})
	antwortStart(w, j, grund)
}

// auftrag: what a dry run is to look at (names already checked by pruefeKonten).
type auftrag struct {
	account, since string
	limit          int
	names          []string
	gewaehlt       []string      // the accounts chosen on the page, also those without one of the folders
	neu            *neuSortieren // folders to sort again; nil: the inbox
	kurz           bool          // a step of the Kurzaktion

	wissen map[string]kontoWissen // by account, as of the beginning of the run (merkeWissen); without: as it is now

	agent, wer string        // for an agent: its ID and name
	scope      *search.Scope // what it may see
}

// startDryRun startet den Probelauf; grund: warum er nicht startet.
func (s *server) startDryRun(a auftrag) (*job, string) {
	account, since, limit, names := a.account, a.since, a.limit, a.names
	j := &job{Kind: "dryrun", Account: account, Accounts: a.gewaehlt, Since: &since, Agent: a.wer, Again: a.neu, Kurz: a.kurz}
	return j, s.startJob(j, func(ctx context.Context, j *job) error {
		plans, stand, imBackup := map[string]*sorter.Plan{}, map[string]serverStand{}, map[string]*neuImBackup{}
		var regeln map[string]string
		if a.neu != nil {
			regeln = s.regelStand(names) // before: rules that change meanwhile make it out of date
		}
		for _, name := range names {
			if ctx.Err() != nil {
				s.logf(j, "Abgebrochen, nichts verschoben.")
				return nil
			}
			s.setCurrent(j, name)
			s.fortschritt(j, phaseLesen, 0, 0)
			wer := s.kontoName(name)
			var konto accounts.Account
			if a.neu != nil {
				var err error
				if konto, err = s.Accounts.Get(name); err != nil {
					return err
				}
			}
			if konto.FilesBackup() { // nobody asks its server
				w := kontoWissen{judge: s.Search.Judge(name)}
				var err error
				if w.senders, err = s.bekannte(name); err != nil {
					return err
				}
				b, err := s.planImBackup(ctx, j, a.neu, since, konto, w, nil, nil)
				if ctx.Err() != nil {
					s.logf(j, "Abgebrochen, nichts verschoben.")
					return nil
				}
				if err != nil {
					return err
				}
				p := &sorter.Plan{Account: name, ToCreate: []string{}}
				plans[name], imBackup[name] = p, b
				out := summarizePlan(name, p)
				b.mitBackup(out, p, len(a.neu.Folders[name]))
				s.addResult(j, out)
				continue
			}
			src := s.Rules()
			rs, err := src.Load(name)
			if err != nil {
				return err
			}
			folders, err := src.Folders()
			if err != nil {
				return err
			}
			origins, err := sorter.ReadOrigins(s.StateDir, name)
			if err != nil {
				return err
			}
			c, conf, err := s.verbinden(ctx, j, name)
			if err != nil {
				return err
			}
			if a.scope != nil { // never out of spam or trash, even if the account sorts those
				conf.Sources = scopeQuellen(a.scope, name, conf.Sources)
			}
			s.logf(j, "%s: lese und prüfe …", wer)
			if a.neu == nil {
				c.OnRead = func(done, total int) {
					if done == total { // checking them follows, and nobody knows for how long: no bar that is full already
						done, total = 0, 0
					}
					s.fortschritt(j, phaseLesen, done, total)
				}
			}
			w, ok := a.wissen[name]
			if !ok {
				w.judge = s.Search.Judge(name)
				if w.senders, err = sorter.NewSenders(s.Search, s.Accounts, name, conf, folders); err != nil {
					c.Logout()
					return err
				}
			}
			newAside, err := src.SetsNewAside()
			if err != nil {
				c.Logout()
				return err
			}
			o := sorter.PlanOptions{Account: name, Conf: conf, Limit: limit, Since: since, Client: c, Rules: rs, Origins: origins, Judge: w.judge,
				Senders: w.senders, Unconfirmed: folders.Unconfirmed(), NewAside: newAside,
				OnProgress: func(p sorter.Progress) {
					if ctx.Err() != nil {
						return // nach dem Abbruch keine Fortschrittszeilen mehr
					}
					s.fortschritt(j, phaseText, p.Done, p.Total)
					// Inhaltsregeln: Textanfang ungematchter Mails wird nachgeladen (eine Logzeile, wird fortgeschrieben)
					// (nur die eigene Zeile, nicht z. B. „Abbruch angefordert.“)
					prefix := lang.T("%s: Text für Inhaltsregeln laden (%s) … ", wer, ordnerText(p.Source))
					zeile := lang.T("%s%d von %d", prefix, p.Done, p.Total)
					s.mu.Lock()
					if p.Done == 0 || len(j.Log) == 0 || !strings.HasPrefix(j.Log[len(j.Log)-1], prefix) {
						j.Log = append(j.Log, zeile)
					} else {
						j.Log[len(j.Log)-1] = zeile
					}
					s.mu.Unlock()
				}}
			if a.neu == nil {
				if o.Watch, err = sorter.ReadWatch(s.StateDir, name); err != nil {
					c.Logout()
					return err
				}
				o.Arriving = a.agent != "" // it may not see every folder, and what it left out nobody would notice
			}
			da := map[string]bool{} // what was read on the server, by its key in the backup
			if a.neu != nil {
				weg, err := a.neu.plan(ctx, &o)
				if err != nil {
					c.Logout()
					return err
				}
				for _, path := range weg {
					s.logf(j, "%s: Den Ordner „%s“ gibt es nicht mehr.", wer, ordnerText(path))
				}
				gelesen := 0
				o.OnRead = func(source string, mails []sorter.Mail) {
					gelesen++
					for _, m := range mails {
						if m.MessageID != nil {
							da[backup.NormalizeMessageID(*m.MessageID)] = true
						}
					}
					s.fortschritt(j, phaseLesen, gelesen, len(o.Folders))
					s.logf(j, "%s: Ordner %d von %d gelesen (%s, %s).", wer, gelesen, len(o.Folders), ordnerText(source), mailsText(len(mails)))
				}
			}
			p, err := sorter.PlanAccount(ctx, o)
			if err == nil && !a.kurz && a.agent == "" {
				stand[name] = leseStand(ctx, c, p, a.neu == nil)
			}
			if err == nil && a.neu != nil && s.Backup != nil {
				imBackup[name], err = s.planImBackup(ctx, j, a.neu, since, konto, w, c, da)
			}
			c.Logout()
			if ctx.Err() != nil {
				s.logf(j, "Abgebrochen, nichts verschoben.")
				return nil
			}
			if err != nil {
				return err
			}
			if err := s.ordnerNachPlan(name, p); err != nil {
				return err
			}
			if a.neu == nil && a.agent == "" { // an agent may ask about a part of the inbox only
				if err := o.Watch.Save(s.StateDir); err != nil {
					return err
				}
				if err := sorter.RecordSuggestions(s.StateDir, p, conf); err != nil {
					return err
				}
			}
			plans[name] = p
			s.mu.Lock()
			if a.neu != nil {
				j.konten = append(j.konten, LaufSort{Account: name, Again: true}) // who has no rule is a question of the inbox
			} else {
				j.konten = append(j.konten, laufSort(name, p))
			}
			s.mu.Unlock()
			out := summarizePlan(name, p)
			imBackup[name].mitBackup(out, p, 0)
			s.addResult(j, out)
		}
		s.setCurrent(j, "")
		s.mu.Lock()
		defer s.mu.Unlock()
		s.aufraeumen()
		now := time.Now()
		d := &dryRun{id: newID(), expiresAt: now.Add(planTTL), account: account, since: since, names: names, plans: plans, konten: j.konten, agent: a.agent, neu: a.neu, stand: stand, imBackup: imBackup, rules: regeln}
		s.nurLetzte(a.agent)
		s.dryRuns[d.id] = d
		j.DryRunID = d.id
		j.CreatedAt = now.UTC().Format("2006-01-02T15:04:05.000Z")
		j.ExpiresAt = d.expiresAt.UTC().Format("2006-01-02T15:04:05.000Z")
		return nil
	})
}

// nurLetzte makes room for another dry run of an agent: it keeps only the newest ones. Call under s.mu.
func (s *server) nurLetzte(agent string) {
	if agent == "" {
		return
	}
	var own []*dryRun
	for _, d := range s.dryRuns {
		if d.agent == agent {
			own = append(own, d)
		}
	}
	slices.SortFunc(own, func(a, b *dryRun) int { return a.expiresAt.Compare(b.expiresAt) })
	for _, d := range own[:max(0, len(own)-probelaeufeMax+1)] {
		delete(s.dryRuns, d.id)
	}
}

var errVorschauWeg = lang.Error("Der Vergleich ist abgelaufen oder schon angewendet. Bitte neu vergleichen.")

func (s *server) sorterApply(w http.ResponseWriter, r *http.Request) {
	var b struct {
		DryRunID string
		Exclude  map[string][]int // unticked mails: positions in the dry run, by account
		Include  map[string][]int // offers the owner has ticked, the same way; no other offer moves
	}
	if err := bodyBis(r, &b, 8<<20); err != nil { // thousands of them do not fit into the usual limit
		sendJSON(w, 400, apiError{Error: lang.T("Ungültige Anfrage: ") + err.Error()})
		return
	}
	j, status, err := s.startApply(anwenden{dryRunID: b.DryRunID, weg: b.Exclude, dazu: b.Include, eigenerLauf: true})
	if err != nil {
		sendJSON(w, status, apiError{Error: err.Error()})
		return
	}
	sendJSON(w, 200, map[string]string{"id": j.ID})
}

// anwenden: which dry run to apply, and for whom.
type anwenden struct {
	dryRunID    string
	weg         map[string][]int // unticked mails: positions in the dry run, by account (ohneAbgewaehlte)
	dazu        map[string][]int // offers that were ticked, the same way
	eigenerLauf bool             // a run of its own in the history; false for a step of the Kurzaktion, which records the whole run itself
	kurz        bool             // a step of the Kurzaktion

	setup      bool         // from the assistant, whose dry run nobody else applies: it holds the mails of all groups
	entwurf    bool         // from the page of the draft, the same
	agent, wer string       // the agent whose dry run it is: its ID and name (empty: one of the page)
	danach     func(j *job) // when the job has ended, under s.mu
}

// startApply wendet eine Vorschau an. Fehler mit HTTP-Status (400: Vorschau weg, Konto ohne Passwort; 409: belegt).
func (s *server) startApply(a anwenden) (*job, int, error) {
	s.mu.Lock()
	if grund := s.belegt(); grund != "" {
		s.mu.Unlock()
		return nil, 409, errors.New(grund)
	}
	s.aufraeumen()
	d := s.dryRuns[a.dryRunID]
	s.mu.Unlock()
	if d == nil || d.agent != a.agent || (d.setup != nil) != a.setup || (d.entwurf != nil) != a.entwurf {
		return nil, 400, errVorschauWeg
	}
	if d.entwurf != nil {
		if err := s.entwurfGilt(d.entwurf); err != nil {
			return nil, 409, err
		}
	}
	plans, imBackup, err := d.ohneAbgewaehlte(a.weg, a.dazu)
	if err != nil {
		return nil, 400, err
	}
	names := d.names
	if d.entwurf != nil { // a draft was tried on accounts as well in which nothing is moved
		names = slices.DeleteFunc(slices.Clone(names), func(n string) bool { return sorter.MayMove(s.Accounts, n) != nil })
		maps.DeleteFunc(plans, func(n string, _ *sorter.Plan) bool { return !slices.Contains(names, n) })
		if len(names) == 0 {
			return nil, 409, keinSortiertes()
		}
	}
	server := names
	if d.neu != nil { // only where mails move on the server
		server = slices.DeleteFunc(slices.Clone(server), func(n string) bool { return plans[n].Moved == 0 })
	}
	if d.neu == nil || len(server) > 0 {
		if err := s.pruefeKonten(server); err != nil {
			return nil, 400, errors.New(fehlertext(err))
		}
	}
	if len(imBackup) > 0 {
		s.mu.Lock()
		grund := s.indexBelegt()
		s.mu.Unlock()
		if grund != "" {
			return nil, 409, errors.New(grund)
		}
	}
	s.mu.Lock()
	da := s.dryRuns[d.id] == d
	delete(s.dryRuns, d.id) // eine Vorschau laesst sich genau einmal anwenden
	s.mu.Unlock()
	if !da { // somebody else was faster
		return nil, 400, errVorschauWeg
	}
	since := d.since
	j := &job{Kind: "apply", Account: d.account, Since: &since, DryRunID: d.id, Agent: a.wer, Setup: a.setup, Draft: a.entwurf, Kurz: a.kurz, Again: d.neu}
	ziele := s.zielNamen()
	j.Folders = ordnerStaende(plans, imBackup, ziele)
	j.ende = func(j *job) {
		if a.eigenerLauf {
			s.laufAnwenden(j, d.konten)
		}
		if a.danach != nil {
			a.danach(j)
		}
	}
	if grund := s.startJob(j, func(ctx context.Context, j *job) error {
		for _, name := range names {
			if ctx.Err() != nil {
				s.logf(j, "Abgebrochen. Weitere Postfächer wurden nicht bearbeitet.")
				return nil
			}
			plan := plans[name]
			alle := plan.Moved
			if b := imBackup[name]; b != nil {
				alle += len(b.Items)
			}
			abgewaehlt := d.plans[name].Moved + d.imBackup[name].moves() - (alle - len(a.dazu[name]))
			s.setCurrent(j, name)
			s.mitziehen(j, name, sorter.Layout{})      // what came before; an error shows again after the run
			danach := func(out map[string]any) error { // the mails that are only in the backup
				defer func() { s.addResult(j, out) }()
				b := imBackup[name]
				if b == nil {
					return nil
				}
				r, err := s.neuAnwenden(ctx, j, b, func(dest string, n, done int) { s.verschoben(j, ziele.name(dest), n, plan.Moved+done, alle) })
				if r != nil {
					out["inBackup"] = r
				}
				return err
			}
			if plan.Moved == 0 {
				if err := danach(applyResult(name, &sorter.Result{SkippedSources: []string{}, CreatedFolders: []string{}}, abgewaehlt, nil)); err != nil && ctx.Err() == nil {
					return err
				}
				continue
			}
			c, err := s.verbindenZumSortieren(ctx, j, name)
			if err != nil {
				return err
			}
			ohne := ""
			if abgewaehlt > 0 {
				ohne = lang.T(" (%d abgewählt)", abgewaehlt)
			}
			s.logf(j, "%s: verschiebe %s aus der Vorschau%s …", s.kontoName(name), mailsText(plan.Moved), ohne)
			s.fortschritt(j, phaseVerschieben, 0, alle)
			res, err := sorter.Apply(ctx, plan, &zaehlend{Client: c, moved: func(dest string, n, gesamt int) { s.verschoben(j, ziele.name(dest), n, gesamt, alle) }}, s.StateDir, sorter.NewRunID())
			c.Logout()
			var out map[string]any
			if res != nil && (err == nil || res.Moved > 0) {
				var folgt *backupErgebnis
				if res.Moved > 0 {
					folgt = s.folgeLauf(j, name, res.RunID, plan.Layout, false)
				}
				out = applyResult(name, res, abgewaehlt, folgt)
			}
			if res != nil {
				if merr := s.keinSpamVerschoben(name, res.RunID, ausSpam(plan)); err == nil {
					err = merr
				}
				s.ordnerAngelegt(name, plan.Delimiter, res.CreatedFolders)
				if ferr := s.Accounts.FoldersExist(name, res.CreatedFolders); err == nil {
					err = ferr
				}
			}
			if out != nil && err == nil && ctx.Err() == nil {
				err = danach(out)
			} else if out != nil {
				s.addResult(j, out)
			}
			if ctx.Err() != nil {
				s.logf(j, "Abgebrochen: %s hat %d von %d Mails verschoben (rückgängig machbar), weitere Postfächer wurden nicht bearbeitet.", s.kontoName(name), res.Moved, plan.Moved)
				return nil
			}
			if err != nil {
				return err
			}
		}
		s.setCurrent(j, "")
		return nil
	}); grund != "" {
		return nil, 409, errors.New(grund)
	}
	return j, 200, nil
}

func (s *server) sorterCancel(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.job == nil || s.job.Status != "running" {
		sendJSON(w, 409, apiError{Error: lang.T("Es läuft gerade nichts.")})
		return
	}
	s.job.CancelRequested = true
	s.job.Log = append(s.job.Log, lang.T("Abbruch angefordert."))
	s.job.cancel()
	sendJSON(w, 200, map[string]any{"ok": true})
}

func (s *server) sorterJob(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.job == nil {
		sendJSON(w, 200, map[string]string{"status": "idle"})
		return
	}
	sendJSON(w, 200, s.job)
}

func (s *server) sorterRuns(w http.ResponseWriter, r *http.Request) {
	runs, err := sorter.ListRuns(s.StateDir, 40)
	if err != nil {
		sendJSON(w, 500, apiError{Error: fehlertext(err)})
		return
	}
	sendJSON(w, 200, runs)
}

// sorterUndo undoes a run in one account ({ account, runId }), or what one moving did in several ({ runs: [those], backup: [what it did in the
// backup alone, the same way] }).
func (s *server) sorterUndo(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Account, RunID any
		Runs, Backup   []sorter.RunKey
	}
	bodyBis(r, &b, 1<<20) // a day can have hundreds
	if len(b.Runs)+len(b.Backup) == 0 {
		if !jsonx.Truthy(b.Account) || !jsonx.Truthy(b.RunID) {
			sendJSON(w, 400, apiError{Error: lang.T("Postfach und Lauf angeben.")})
			return
		}
		b.Runs = []sorter.RunKey{{Account: jsonx.String(b.Account), RunID: jsonx.String(b.RunID)}}
	}
	j, status, err := s.startUndo(zuruecknehmen{laeufe: b.Runs, imBackup: b.Backup})
	if err != nil {
		sendJSON(w, status, apiError{Error: err.Error()})
		return
	}
	sendJSON(w, 200, map[string]string{"id": j.ID})
}

// zuruecknehmen: which runs to undo, and for whom.
type zuruecknehmen struct {
	laeufe   []sorter.RunKey // in any order: of an account the newest goes back first
	imBackup []sorter.RunKey // what they moved in the backup alone, or other runs there (backup.ListResortRuns)

	wer    string                                     // name of the agent that asked for it
	konto  func(l sorter.RunKey, r sorter.UndoResult) // after each account in which mails went back, also if it broke off there
	danach func(j *job)                               // when the job has ended, under s.mu
}

// startUndo undoes runs, account by account, each with one connection and its newest run first: a mail that two of them moved is where the older one put it by
// then, and gets back to where it was at first. If an account fails, the others still go back; the job then ends with its error. Errors with their HTTP status.
func (s *server) startUndo(z zuruecknehmen) (*job, int, error) {
	s.mu.Lock()
	grund := s.belegt()
	s.mu.Unlock()
	if grund != "" {
		return nil, 409, errors.New(grund)
	}
	names := []string{}
	for _, l := range z.laeufe {
		if !slices.Contains(names, l.Account) {
			names = append(names, l.Account)
		}
	}
	if len(names) > 0 {
		if err := s.pruefeKonten(names); err != nil {
			return nil, 400, errors.New(fehlertext(err))
		}
	}
	for _, l := range z.imBackup {
		if s.Backup == nil {
			return nil, 400, lang.Error("Unbekanntes oder nicht zum Sichern freigegebenes Postfach.")
		}
		if err := s.wirdGesichert(l.Account); err != nil {
			return nil, 400, errors.New(fehlertext(err))
		}
	}
	erster := slices.Concat(z.laeufe, z.imBackup)[0]
	j := &job{Kind: "undo", Account: erster.Account, RunID: erster.RunID, Agent: z.wer, ende: z.danach}
	grund = s.startJob(j, func(ctx context.Context, j *job) error {
		gescheitert, fehler := []string{}, []error{}
		for _, name := range names {
			s.setCurrent(j, name)
			err := s.kontoZurueck(ctx, j, z, name)
			if err != nil && (ctx.Err() != nil || s.betweenLocked()) { // the owner stopped it, or did not open the vault: do not ask again for the next account
				return err
			}
			if err != nil {
				gescheitert, fehler = append(gescheitert, name), append(fehler, err)
			}
		}
		imBackup := slices.Clone(z.imBackup)
		slices.SortStableFunc(imBackup, func(a, b sorter.RunKey) int { return strings.Compare(b.RunID, a.RunID) })
		for _, l := range imBackup {
			if ctx.Err() != nil {
				return nil
			}
			if slices.Contains(gescheitert, l.Account) {
				continue
			}
			s.setCurrent(j, l.Account)
			if err := s.backupZurueck(ctx, j, l); err != nil {
				gescheitert, fehler = append(gescheitert, l.Account), append(fehler, err)
			}
		}
		if len(fehler) > 0 {
			s.setCurrent(j, gescheitert[0]) // the error stands with this one
			if len(fehler) == 1 {
				return fehler[0]
			}
			text := fehlertext(fehler[0])
			for i, err := range fehler[1:] {
				text = satz(text) + " " + s.kontoName(gescheitert[i+1]) + ": " + fehlertext(err)
			}
			return errors.New(text)
		}
		s.setCurrent(j, "")
		return nil
	})
	if grund != "" {
		return nil, 409, errors.New(grund)
	}
	return j, 200, nil
}

// kontoZurueck undoes the runs of one account.
func (s *server) kontoZurueck(ctx context.Context, j *job, z zuruecknehmen, name string) error {
	var runs []string
	for _, l := range z.laeufe {
		if l.Account == name && !slices.Contains(runs, l.RunID) {
			runs = append(runs, l.RunID)
		}
	}
	slices.Sort(runs) // they are times
	slices.Reverse(runs)
	c, err := s.verbindenZumSortieren(ctx, j, name)
	if err != nil {
		return err
	}
	defer c.Logout()
	s.mitziehen(j, name, sorter.Layout{}) // what came before; an error shows again below
	for _, run := range runs {
		s.logf(j, "%s: schiebe Mails zurück …", s.kontoName(name))
		res, err := sorter.UndoRun(ctx, c, s.StateDir, name, run, func(done, total int) { s.fortschritt(j, phaseZurueck, done, total) })
		var folgt *backupErgebnis
		if res.Restored > 0 { // also if it broke off
			folgt = s.folgeLauf(j, name, run, sorter.Layout{}, true)
		}
		if z.konto != nil && (err == nil || res.Restored > 0) {
			z.konto(sorter.RunKey{Account: name, RunID: run}, res)
		}
		if e := s.einrichtungZurueck(name); err == nil {
			err = e
		}
		if err != nil {
			return err
		}
		out := map[string]any{"account": name, "runId": run, "total": res.Total, "restored": res.Restored, "inbox": len(res.Inbox), "noId": res.NoID}
		if folgt != nil {
			out["backup"] = folgt
		}
		s.addResult(j, out)
	}
	return nil
}
