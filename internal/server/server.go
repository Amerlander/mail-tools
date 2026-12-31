// Package server ist die HTTP-Seite der Browser-Oberflaeche, portiert aus packages/ui/server.js.
// Lauscht nur auf 127.0.0.1 und ::1 (listen.go) und verlangt ein Zugriffstoken (Cookie), das beim Start in der URL steht.
//
// Oberflaeche, Konten samt Verbindungstest, Tresor, Regeln anzeigen und pruefen (sorter.go), Sortieren
// (sortjobs.go), Suche (suche.go), Backup und Nachsortieren (backup.go).
package server

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"mail-tools/internal/accounts"
	"mail-tools/internal/agents"
	"mail-tools/internal/assistant"
	"mail-tools/internal/backup"
	"mail-tools/internal/discover"
	"mail-tools/internal/drafts"
	"mail-tools/internal/imapx"
	"mail-tools/internal/lang"
	"mail-tools/internal/ruledraft"
	"mail-tools/internal/rules"
	"mail-tools/internal/search"
	"mail-tools/internal/unsub"
	"mail-tools/internal/update"
	"mail-tools/internal/vault"
)

type Config struct {
	Port     int
	Token    string
	UI       fs.FS
	Accounts *accounts.Store
	Vault    *vault.Vault
	Rules    func() rules.Source // Regelordner und eigene Regeln, bei jeder Anfrage neu gesucht (rules.Locate)
	// CreateRules gives the data folder its rule folder, if it has none yet (rules.CreateFor; nil: never). first: a new installation,
	// there is no account yet. Not while the program offers to move: the folder it is in should stay without data then. What it says stands
	// on the page „Regeln“.
	CreateRules func(first bool) error
	StateDir    string        // Protokoll der Sortierlaeufe (sorter.StateDir)
	IMAP        imapx.Options // Zeitlimits (leer: wie imapflow), Plain nur in Tests
	Search      *search.Service
	Backup      *backup.Service
	Upkeep      *backup.Upkeep // second copy and file check (upkeep.go; nil: neither)
	// ZeitplanFile: schedule.json im Datenordner (leer: kein Zeitplan, z. B. in Tests)
	ZeitplanFile string
	// LaeufeFile: runs.jsonl in the data folder, the run history (laeufe.go; empty: none, in tests for example)
	LaeufeFile string
	// AusgeblendetFile: hidden-senders.json in the data folder, senders not to report (ausgeblendet.go; empty: none)
	AusgeblendetFile string
	// HinweisFile: rules-hint.json in the data folder, how many mails would lie elsewhere since the rules changed (hinweis.go; empty: nothing is said)
	HinweisFile string
	// UnbestaetigtFile: unconfirmed.json in the data folder, mails set aside that are dealt with (unbestaetigt.go; empty: none)
	UnbestaetigtFile string
	// GesehenFile: seen.json in the data folder, up to where the owner has seen what was sorted (gesehen.go; empty: none)
	GesehenFile string
	// NewsletterFile: newsletters.json in the data folder, what the owner decided about newsletters (newsletter.go; empty:
	// nothing can be decided). Unsub sends the requests to unsubscribe (nil: none are sent)
	NewsletterFile string
	Unsub          *unsub.Client
	// TransferFile: transferred.jsonl in the data folder, which mails were copied to another account (transfer.go; empty: none)
	TransferFile string
	// FollowFile: transfer-follow.json in the data folder, old accounts whose new mails go along (transferfollow.go; empty: only
	// until the program ends)
	FollowFile string
	// SetupFile: setup.json in the data folder, where the assistant for a new installation stands (einrichtung.go; empty: no assistant)
	SetupFile string
	// FehlendFile: folders-gone.json in the data folder, chosen folders that were not on the server any more (kontoordner.go; empty:
	// the overview does not name them)
	FehlendFile string
	// OrdnerFile: account-folders.json in the data folder, the folders of each account as its server listed them last (ordnerbaum.go; empty: the
	// tree knows only the inboxes)
	OrdnerFile string
	// KeinSpamFile: maybe-genuine.json in the data folder, mails in spam that look genuine (keinspam.go; empty: nobody looks for them)
	KeinSpamFile string
	// Discover finds the IMAP server for the address of a new account (discover.Finder.Find; nil: it has to be typed in)
	Discover func(ctx context.Context, address string) (discover.Server, error)
	// Agents: access for AI agents at /mcp (agenten.go, mcp.go; nil: none). MeldeAgenten shows a notification of its own,
	// apart from that for requests, which internal/agents sends (nil: none); a click on it opens the tab.
	Agents       *agents.Service
	MeldeAgenten func(tab, titel, text string)
	// DraftsFile: drafts.json in the data folder, which drafts were written (mcpentwurf.go; empty: none can be)
	DraftsFile string
	// EntwurfDir: rules-draft in the data folder, the draft of the rules (entwurf.go; empty: there can be none)
	EntwurfDir string
	// NeueRegelnFile: supplied-hidden.json in the data folder, newer supplied rules the page „Regeln“ is not to name (neueregeln.go; empty: none
	// can be hidden)
	NeueRegelnFile string
	// Assistenten: the AI programs that adapt the rules, for the user to choose from (assistent.go; nil: there is none), and their conversation:
	// assistant.json in the data folder
	Assistenten   []assistant.Program
	AssistentFile string
	// Autostart: Start mit der Anmeldung (nil: nicht verfuegbar)
	Autostart Autostart
	// OnKurzEnde: am Ende jeder Kurzaktion (z. B. Meldung am Tray-Symbol), kurz bevor sie als
	// beendet gilt; sie wartet darauf, also nicht blockieren
	OnKurzEnde func(KurzErgebnis)
	// NeueFassung: ist die Programmdatei seit dem Start ersetzt worden? Neustart startet die neue Fassung und beendet
	// diese; aufgerufen, sobald nach der Anforderung nichts mehr laeuft (neustart.go). Beide nil: kein Neustart.
	NeueFassung func() bool
	Neustart    func() error
	// Umzug: a program without data in the downloads folder or a temporary one offers to move (umzug.go; nil: no offer).
	// Home is the data folder, UmzugEnde ends this program once the moved one has been started.
	Umzug     Umzug
	UmzugEnde func()
	Home      string
	// Update looks for releases and installs them (update.go; nil: not here, as in the demo)
	Update *update.Updater
}

type server struct {
	Config
	allowedHosts map[string]bool

	mu          sync.Mutex
	kontoAktion bool               // Verbindungstest oder Passwort speichern laeuft
	korrektur   bool               // a single mail is being moved by hand (korrektur.go)
	zieht       bool               // the backup follows what was moved before (aufholen)
	job         *job               // Sortier-Aufgabe (laufend oder zuletzt)
	dryRuns     map[string]*dryRun // Vorschauen, die sich anwenden lassen

	index           indexZustand            // automatic index update (indexauto.go)
	answers         []*matchAnswer          // answers to the questions of the full match (abgleichantworten.go)
	answering       bool                    // they are being carried out
	backupStartet   bool                    // Sicherung wird gerade gestartet (Sperre reserviert)
	resortJob       *resortJob              // Nachsortieren (laufend oder zuletzt)
	resortPlans     map[string]*resortPlan  // Vorschauen von „Backup und Postfach vergleichen“
	restoreJob      *restoreJob             // restoring to the mail server (running or the last one, restore.go)
	restorePlans    map[string]*restorePlan // restores waiting for the confirmation
	restoreOverview *restoreOverview        // the last check of a whole account
	transferJob     *transferJob            // copying mails to another account (running or the last one, transfer.go)
	transferCheck   *transferCheck          // both accounts as they were compared last
	follow          followState             // old accounts whose new mails go along (transferfollow.go)
	betweenRun      chan struct{}           // open while mails that just came in are being sorted (between.go), nil otherwise
	betweenHolds    bool                    // that run is at the backup
	ordnerListen    map[string]ordnerListe  // folders of an account as the choice was opened with them (kontoordner.go)
	vorab           map[string]vorabKonto   // whom the owner knows, by account, before its first backup (vorab.go)

	regelnFehler error // why the rule folder could not be created (regelordner.go)

	methode       sync.Mutex // changing a method, with what follows from it (methode.go; before any other)
	methodeFehler error      // why the data folder of an earlier version could not be changed over

	kurz           kurzZustand         // „Jetzt synchronisieren“, die Kurzaktion (eigene Sperre, vor s.mu zu nehmen)
	zeitplan       zeitplanZustand     // schedule.json
	between        betweenState        // what comes in between two runs of the schedule (own lock, no other is taken under it)
	laeufe         laeufeZustand       // run history (own lock, may be taken under any other)
	ausgeblendet   ausgeblendetZustand // hidden-senders.json (own lock)
	hinweis        hinweisZustand      // rules-hint.json (own lock, may be taken before mu)
	unbestaetigt   unbestaetigtZustand // unconfirmed.json (own lock)
	gesehen        gesehenZustand      // seen.json (own lock)
	neu            neueRegelnZustand   // supplied-hidden.json (own lock)
	newsletter     newsletterZustand   // newsletters.json (own lock)
	setup          setupZustand        // setup.json (own lock, may be taken under any other)
	fehlend        fehlendZustand      // folders-gone.json (own lock)
	gemerkt        ordnerMerker        // account-folders.json (own lock)
	keinSpam       keinSpamZustand     // maybe-genuine.json (own lock)
	entwurf        entwurfZustand      // the draft of the rules (gelesen and vergiss under mu)
	neustart       string              // Neustart auf die neue Fassung: "", wartet, laeuft (neustart.go)
	neustartFehler string              // warum der letzte Neustart scheiterte
	bedientAm      atomic.Int64        // UnixNano der letzten Anfrage der Oberflaeche ausser Abfragen (neustart.go)
	agenten        agentenZustand      // calls of the agents (own lock)
	drafts         drafts.Box          // drafts.json (own lock)
	assistent      assistentZustand    // assistant.json and the run under way (own lock, may be taken before mu)
	seite          seiteZustand        // the page about the draft that is being built (own lock, may be taken before mu)
	mcp            http.Handler        // /mcp (nil: neither agents nor assistant)
}

// Server ist der Handler fuer alle Anfragen, dazu Kurzaktion und Zeitplan fuer Tray-Symbol und Hintergrund.
type Server struct {
	http.Handler
	s *server
}

// Status: was das Tray-Symbol anzeigt.
type Status struct {
	KurzLaeuft    bool
	Schritt       string // sichern, sortieren, verschieben
	Belegt        bool   // irgendeine Aufgabe laeuft (Sortieren, Backup, Nachsortieren, Kurzaktion)
	IntervalHours int
	Live          bool      // new mails come in at once or after a few minutes, the hours are those of the whole run
	NextRun       time.Time // Null: Zeitplan aus
	LastRun       *ZeitplanLauf
	NeueFassung   bool   // Programmdatei ersetzt, Neustart moeglich
	Neustart      string // "", wartet, laeuft
	Agenten       bool   // the access for agents is switched on
	Anfragen      int    // requests of agents that wait for an answer
}

// StartKurz startet „Jetzt synchronisieren“ (trigger: VonTray, VonZeitplan).
func (S *Server) StartKurz(trigger string) error {
	_, err := S.s.startKurz("", "", trigger)
	return err
}

// CancelKurz bricht die laufende Kurzaktion ab (false: es lief keine).
func (S *Server) CancelKurz() bool { return S.s.kurzAbbrechen() }

// RunZeitplan startet faellige Laeufe, bis ctx endet.
func (S *Server) RunZeitplan(ctx context.Context) { S.s.zeitplanLaufen(ctx) }

// RunFollow copies new mails of the old accounts that are followed, until ctx ends.
func (S *Server) RunFollow(ctx context.Context) { S.s.followLoop(ctx) }

// RunBetween saves and sorts mails soon after they come in, between two runs of the schedule, until ctx ends.
func (S *Server) RunBetween(ctx context.Context) { S.s.betweenLoop(ctx) }

func (S *Server) Status() Status {
	s := S.s
	st := Status{}
	z := s.zeitplanLesen()
	s.kurz.mu.Lock()
	if k := s.kurz.job; k != nil && k.Status == "running" {
		st.KurzLaeuft, st.Schritt = true, k.Step
	}
	s.kurz.mu.Unlock()
	s.mu.Lock()
	st.Belegt = st.KurzLaeuft || s.beschaeftigt() != ""
	s.mu.Unlock()
	f := s.fassungAusgabe()
	st.NeueFassung, st.Neustart = f.Neu, f.Neustart
	if s.Agents != nil {
		st.Agenten, st.Anfragen = s.Agents.Enabled(), s.Agents.Open()
	}
	st.IntervalHours, st.Live, st.NextRun, st.LastRun = z.IntervalHours, z.live(), s.naechsterLauf(z), z.LastRun
	return st
}

// New liefert den Handler fuer alle Anfragen.
func New(c Config) *Server {
	s := &server{Config: c, dryRuns: map[string]*dryRun{}, resortPlans: map[string]*resortPlan{}, restorePlans: map[string]*restorePlan{}, allowedHosts: map[string]bool{
		fmt.Sprintf("127.0.0.1:%d", c.Port): true,
		fmt.Sprintf("localhost:%d", c.Port): true,
	}}
	s.drafts.File = c.DraftsFile
	if c.EntwurfDir != "" {
		s.entwurf.box = &ruledraft.Box{Dir: c.EntwurfDir, Rules: c.Rules, Accounts: c.Accounts}
	}
	s.zeitplan.geaendert = make(chan struct{}, 1)
	s.follow.wake = make(chan struct{}, 1)
	s.between.init()
	s.regelnAnlegen()
	s.methodeFehler = s.umstellen()
	s.onceADay()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/uebersicht", s.uebersichtGet)
	mux.HandleFunc("POST /api/gesehen", s.gesehenPost)
	mux.HandleFunc("GET /api/ordner", s.ordner)
	mux.HandleFunc("POST /api/absender/ausblenden", s.absenderAusblenden)
	mux.HandleFunc("POST /api/absender/melden", s.absenderMelden)
	mux.HandleFunc("POST /api/absender/spam", s.absenderSpam)
	mux.HandleFunc("POST /api/unbestaetigt", s.unbestaetigtPost)
	mux.HandleFunc("GET /api/unbestaetigt/mails", s.unbestaetigtMails)
	mux.HandleFunc("POST /api/unbestaetigt/mail", s.unbestaetigtLaden)
	mux.HandleFunc("GET /api/unbestaetigt/mail/{key}/koerper", s.unbestaetigtKoerper)
	mux.HandleFunc("GET /api/unbestaetigt/mail/{key}/anhang/{nr}/{name...}", s.unbestaetigtAnhang)
	mux.HandleFunc("POST /api/unbestaetigt/fertig", s.unbestaetigtFertig)
	mux.HandleFunc("POST /api/keinspam", s.keinSpamPost)
	mux.HandleFunc("POST /api/vorschlaege", s.vorschlaegePost)
	mux.HandleFunc("POST /api/vorschlaege/lassen", s.vorschlaegeLassen)
	mux.HandleFunc("GET /api/newsletter", s.newsletterGet)
	mux.HandleFunc("POST /api/newsletter/abmelden", s.newsletterAbmelden)
	mux.HandleFunc("POST /api/newsletter/merken", s.newsletterMerken)
	mux.HandleFunc("GET /api/newsletter/seite", s.newsletterSeite)
	mux.HandleFunc("GET /api/konten", s.konten)
	mux.HandleFunc("POST /api/konten", s.kontoNeu)
	if c.Discover != nil {
		mux.HandleFunc("POST /api/konten/server", s.serverSuchen)
	}
	mux.HandleFunc("PATCH /api/konten/{name}", s.kontoAendern)
	mux.HandleFunc("DELETE /api/konten/{name}", s.kontoEntfernen)
	mux.HandleFunc("POST /api/konten/{name}/passwort", s.passwort)
	mux.HandleFunc("POST /api/konten/{name}/test", s.kontoTest)
	mux.HandleFunc("GET /api/konten/{name}/alte", s.alteMails)
	mux.HandleFunc("GET /api/konten/{name}/ordner", s.kontoOrdnerGet)
	mux.HandleFunc("PUT /api/konten/{name}/ordner", s.kontoOrdnerPut)
	mux.HandleFunc("GET /api/konten/{name}/standardordner", s.standardOrdnerGet)
	mux.HandleFunc("PUT /api/konten/{name}/standardordner", s.standardOrdnerPut)
	mux.HandleFunc("POST /api/vault/init", s.vaultInit)
	mux.HandleFunc("GET /api/tresor", s.tresorGet)
	mux.HandleFunc("POST /api/tresor/vorn", s.tresorNachVorn)
	mux.HandleFunc("GET /api/sorter/rules", s.sorterRules)
	mux.HandleFunc("GET /api/regeln/ordner", s.regelOrdner)
	mux.HandleFunc("GET /api/regeln/hinweis", s.regelHinweisGet)
	mux.HandleFunc("POST /api/regeln/hinweis/weg", s.regelHinweisWeg)
	mux.HandleFunc("POST /api/regeln/ordner/uebernehmen", s.regelOrdnerUebernehmen)
	mux.HandleFunc("POST /api/regeln/versionen/{id}/zurueckholen", s.regelVersionZurueck)
	mux.HandleFunc("POST /api/regeln/neue/ausblenden", s.neueRegelnAusblenden)
	mux.HandleFunc("GET /api/entwurf", s.entwurfGet)
	mux.HandleFunc("POST /api/entwurf", s.entwurfNeu)
	mux.HandleFunc("PUT /api/entwurf", s.entwurfEntscheiden)
	mux.HandleFunc("DELETE /api/entwurf", s.entwurfWeg)
	mux.HandleFunc("POST /api/entwurf/probelauf", s.entwurfProbelauf)
	mux.HandleFunc("GET /api/entwurf/mails", s.entwurfMails)
	mux.HandleFunc("POST /api/entwurf/aendern", s.entwurfAendern)
	mux.HandleFunc("POST /api/entwurf/frage", s.entwurfAntworten)
	mux.HandleFunc("POST /api/entwurf/uebernehmen", s.entwurfUebernehmen)
	mux.HandleFunc("POST /api/entwurf/verschieben", s.entwurfVerschieben)
	mux.HandleFunc("GET /api/regeln/versionen/{id}", s.regelVersionInhalt)
	mux.HandleFunc("GET /api/regeln/alle", s.regelnAlle)
	mux.HandleFunc("POST /api/regeln/namen", s.regelNamen)
	mux.HandleFunc("GET /api/regeln/text", s.regelAlsText)
	mux.HandleFunc("POST /api/regeln/aenderung/vorschau", s.regelAenderungVorschau)
	mux.HandleFunc("POST /api/regeln/aenderung", s.regelAendern)
	mux.HandleFunc("GET /api/regeln/zielordner", s.zielordner)
	mux.HandleFunc("POST /api/regeln/zielordner", s.zielordnerAendern)
	mux.HandleFunc("GET /api/regeln/eigene", s.regelnEigene)
	mux.HandleFunc("POST /api/regeln/eigene", s.regelSpeichern)
	mux.HandleFunc("PUT /api/regeln/eigene/{id}", s.regelSpeichern)
	mux.HandleFunc("DELETE /api/regeln/eigene/{id}", s.regelLoeschen)
	mux.HandleFunc("GET /api/regeln/orte", s.regelOrteGet)
	mux.HandleFunc("GET /api/regeln/ort", s.regelOrtGet)
	mux.HandleFunc("GET /api/regeln/gruppen", s.regelGruppen)
	mux.HandleFunc("PUT /api/regeln/gruppen", s.regelGruppenSetzen)
	mux.HandleFunc("POST /api/regeln/vorschau", s.regelVorschau)
	mux.HandleFunc("GET /api/regeln/sortiert", s.regelSortiert)
	mux.HandleFunc("GET /api/regeln/sortiert/mails", s.regelSortiertMails)
	mux.HandleFunc("POST /api/sorter/check", s.sorterCheck)
	mux.HandleFunc("GET /api/sorter/ordner", s.ordnerBaumGet)
	mux.HandleFunc("POST /api/sorter/run", s.sorterRun)
	mux.HandleFunc("POST /api/sorter/apply", s.sorterApply)
	mux.HandleFunc("GET /api/sorter/dryrun/{id}/mails", s.sorterVorschau)
	mux.HandleFunc("GET /api/sorter/dryrun/{id}/vergleich", s.sorterVergleich)
	mux.HandleFunc("GET /api/sorter/dryrun/{id}/gilt", s.sorterGilt)
	mux.HandleFunc("POST /api/sorter/cancel", s.sorterCancel)
	mux.HandleFunc("GET /api/sorter/job", s.sorterJob)
	mux.HandleFunc("GET /api/laeufe", s.laufListeGet)
	mux.HandleFunc("GET /api/sorter/runs", s.sorterRuns)
	mux.HandleFunc("GET /api/sorter/runs/mails", s.sorterRunMails)
	mux.HandleFunc("POST /api/sorter/undo", s.sorterUndo)
	mux.HandleFunc("POST /api/sorter/korrektur", s.korrekturPost)
	mux.HandleFunc("POST /api/sorter/korrektur/zurueck", s.korrekturZurueck)
	mux.HandleFunc("POST /api/transfer/check", s.transferCheckPost)
	mux.HandleFunc("GET /api/transfer/plan", s.transferPlan)
	mux.HandleFunc("POST /api/transfer/run", s.transferRun)
	mux.HandleFunc("GET /api/transfer/job", s.transferJobGet)
	mux.HandleFunc("POST /api/transfer/cancel", s.transferCancel)
	mux.HandleFunc("GET /api/transfer/follow", s.followGet)
	mux.HandleFunc("POST /api/transfer/follow", s.followPost)
	mux.HandleFunc("POST /api/transfer/follow/check", s.followCheck)
	mux.HandleFunc("POST /api/transfer/follow/stop", s.followStop)
	mux.HandleFunc("GET /api/suche/status", s.sucheStatus)
	mux.HandleFunc("POST /api/suche/index", s.sucheIndex)
	mux.HandleFunc("POST /api/suche/index/abbrechen", s.sucheAbbrechen)
	mux.HandleFunc("POST /api/suche/alte/abbrechen", s.sucheAlteAbbrechen)
	mux.HandleFunc("GET /api/suche/query", s.sucheQuery)
	mux.HandleFunc("GET /api/suche/stelle", s.mailStelle)
	mux.HandleFunc("POST /api/suche/holen", s.mailHolen)
	mux.HandleFunc("GET /api/suche/absender", s.mailsVon)
	mux.HandleFunc("GET /api/suche/mail/{id}", s.sucheMail)
	mux.HandleFunc("GET /api/suche/mail/{id}/koerper", s.sucheKoerper)
	mux.HandleFunc("GET /api/suche/mail/{id}/regeln", s.sucheRegeln)
	mux.HandleFunc("GET /api/suche/mail/{id}/eml", s.sucheEml)
	mux.HandleFunc("GET /api/suche/mail/{id}/anhang/{nr}/{name...}", s.sucheAnhang)
	mux.HandleFunc("POST /api/suche/mail/{id}/reveal", s.sucheReveal)
	mux.HandleFunc("GET /api/backup/job", s.backupJob)
	mux.HandleFunc("GET /api/backup/resort/job", s.resortJobGet)
	mux.HandleFunc("GET /api/backup/restore/job", s.restoreJobGet)
	if c.Backup != nil {
		mux.HandleFunc("GET /api/backup/status", s.backupStatus)
		mux.HandleFunc("POST /api/backup/run", s.backupRun)
		mux.HandleFunc("POST /api/backup/cancel", s.backupCancel)
		mux.HandleFunc("GET /api/backup/images", s.bilderGet)
		mux.HandleFunc("PUT /api/backup/images", s.bilderPut)
		mux.HandleFunc("GET /api/backup/resort/plan/{id}", s.resortVorschauGet)
		mux.HandleFunc("POST /api/backup/resort/apply", s.resortApply)
		mux.HandleFunc("POST /api/backup/resort/undo", s.resortUndo)
		mux.HandleFunc("POST /api/backup/resort/cancel", s.resortCancel)
		mux.HandleFunc("GET /api/backup/resort/runs", s.resortRuns)
		mux.HandleFunc("POST /api/backup/compare", s.abgleichen)
		mux.HandleFunc("POST /api/backup/match/answer", s.abgleichAntwort)
		mux.HandleFunc("GET /api/backup/match/answers", s.matchAnswers)
		mux.HandleFunc("GET /api/backup/restore/folders", s.restoreFolders)
		mux.HandleFunc("POST /api/backup/restore/plan", s.restorePlan)
		mux.HandleFunc("POST /api/backup/restore/check", s.restoreCheck)
		mux.HandleFunc("GET /api/backup/restore/overview", s.restoreOverviewGet)
		mux.HandleFunc("POST /api/backup/restore/overview", s.restoreCheckAccount)
		mux.HandleFunc("POST /api/backup/restore/overview/plan", s.restoreOverviewPlan)
		mux.HandleFunc("POST /api/backup/restore/run", s.restoreRun)
		mux.HandleFunc("POST /api/backup/restore/cancel", s.restoreCancel)
	}
	if c.Upkeep != nil {
		c.Upkeep.OnDeleted(func() { // expired mails: the search forgets them
			s.mu.Lock()
			defer s.mu.Unlock()
			s.indexNachholen(true)
		})
		mux.HandleFunc("GET /api/backup/files", s.upkeepGet)
		mux.HandleFunc("POST /api/backup/files/check", s.upkeepCheck)
		mux.HandleFunc("POST /api/backup/files/accept", s.upkeepAccept)
		mux.HandleFunc("POST /api/backup/files/repair", s.upkeepRepair)
		mux.HandleFunc("GET /api/backup/ages", s.backupAges)
		mux.HandleFunc("PUT /api/backup/copy", s.copyPut)
		mux.HandleFunc("GET /api/backup/copy/keep", s.copyKeepPlan)
		mux.HandleFunc("POST /api/backup/copy/run", s.copyRun)
		mux.HandleFunc("POST /api/backup/copy/check", s.copyCheck)
		mux.HandleFunc("POST /api/backup/copy/accept", s.copyAccept)
		mux.HandleFunc("GET /api/backup/expired", s.expiredMails)
		mux.HandleFunc("POST /api/backup/expired", s.expiredAnswer)
	}
	mux.HandleFunc("POST /api/kurz/run", s.kurzRun)
	mux.HandleFunc("POST /api/kurz/cancel", s.kurzCancel)
	mux.HandleFunc("GET /api/kurz/job", s.kurzJobGet)
	mux.HandleFunc("GET /api/zeitplan", s.zeitplanGet)
	mux.HandleFunc("PUT /api/zeitplan", s.zeitplanPut)
	mux.HandleFunc("PUT /api/autostart", s.autostartPut)
	if c.Home != "" {
		mux.HandleFunc("PUT /api/sprache", s.sprachePut)
	}
	mux.HandleFunc("GET /api/fassung", s.fassungGet)
	mux.HandleFunc("POST /api/neustart", s.neustartPost)
	mux.HandleFunc("GET /api/umzug", s.umzugGet)
	if c.Umzug != nil {
		mux.HandleFunc("POST /api/umzug", s.umzugPost)
		mux.HandleFunc("POST /api/umzug/pruefen", s.umzugPruefen)
		mux.HandleFunc("POST /api/umzug/bleiben", s.umzugBleiben)
	}
	mux.HandleFunc("GET /api/einrichtung", s.setupGet)
	if c.SetupFile != "" {
		mux.HandleFunc("PUT /api/einrichtung", s.setupPut)
		mux.HandleFunc("GET /api/einrichtung/schutz", s.setupSchutz)
		mux.HandleFunc("POST /api/einrichtung/server", s.setupServer)
		mux.HandleFunc("POST /api/einrichtung/verbinden", s.setupVerbinden)
		mux.HandleFunc("POST /api/einrichtung/blick", s.setupBlick)
		mux.HandleFunc("GET /api/einrichtung/zahlen", s.setupZahlenGet)
		mux.HandleFunc("GET /api/einrichtung/mails", s.setupMailsGet)
		mux.HandleFunc("POST /api/einrichtung/verschieben", s.setupVerschieben)
	}
	mux.HandleFunc("GET /api/update", s.updateGet)
	mux.HandleFunc("PUT /api/update", s.updatePut)
	mux.HandleFunc("POST /api/update/check", s.updateCheck)
	mux.HandleFunc("POST /api/update/install", s.updateInstall)
	if c.Agents != nil {
		s.agentenRouten(mux)
	}
	mux.HandleFunc("GET /api/assistent", s.assistentGet)
	if len(c.Assistenten) > 0 {
		mux.HandleFunc("GET /api/assistent/bereit", s.assistentBereit)
		mux.HandleFunc("POST /api/assistent", s.assistentNeu)
		mux.HandleFunc("POST /api/assistent/nachricht", s.assistentNachricht)
		mux.HandleFunc("POST /api/assistent/weiter", s.assistentFortsetzen)
		mux.HandleFunc("POST /api/assistent/abbrechen", s.assistentCancel)
		mux.HandleFunc("DELETE /api/assistent", s.assistentWeg)
		mux.HandleFunc("GET /api/entwurf/seite", s.entwurfSeiteStand)
		mux.HandleFunc("POST /api/entwurf/seite", s.entwurfSeiteNeu)
		mux.HandleFunc("POST /api/entwurf/seite/abbrechen", s.entwurfSeiteAbbrechen)
		mux.HandleFunc("GET /api/entwurf/seite/ansicht", s.entwurfSeiteZeigen)
	}
	if c.Agents != nil || len(c.Assistenten) > 0 {
		s.mcp = s.mcpHandler()
	}
	mux.HandleFunc("/api/", s.nichtPortiert)
	mux.Handle("/", http.FileServerFS(c.UI))
	return &Server{Handler: s.zugriff(mux), s: s}
}

// --- Zugriffsschutz: Host-Pruefung (gegen DNS-Rebinding) und Token-Cookie

var reTab = regexp.MustCompile(`^[a-z]{1,20}$`)

// CookieBefore is the name the cookie had at every port. Browsers do not keep cookies apart by port, so each Mail-Tools
// opened at localhost logged out the one before.
const CookieBefore = "mt"

// Cookie opens the interface at this port. Its value is the token itself, although a browser also sends it to other servers at
// localhost: a value of its own would open the interface just as well for whoever receives it.
func Cookie(port int, token string) *http.Cookie {
	return &http.Cookie{Name: fmt.Sprintf("mt-%d", port), Value: token, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode}
}

func safeEqual(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

// hasCookie: does the request bring the token in a cookie of this name? There may be several, for different paths.
func (s *server) hasCookie(r *http.Request, name string) bool {
	return slices.ContainsFunc(r.CookiesNamed(name), func(c *http.Cookie) bool { return safeEqual(c.Value, s.Token) })
}

func (s *server) zugriff(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.allowedHosts[r.Host] {
			text(w, http.StatusForbidden, lang.T("Host nicht erlaubt"))
			return
		}
		if s.mcp != nil && r.URL.Path == "/mcp" { // agents have tokens of their own, that of the interface does not count here
			s.mcp.ServeHTTP(w, r)
			return
		}
		if t := r.URL.Query()["token"]; len(t) == 1 && safeEqual(t[0], s.Token) {
			http.SetCookie(w, Cookie(s.Port, s.Token))
			ziel := "/"
			if tab := r.URL.Query().Get("tab"); reTab.MatchString(tab) { // Tray: „Zeitplan einstellen …“ (#zeitplan)
				ziel = "/#" + tab
			}
			if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
				// From another address, also from 127.0.0.1 (GET /localhost): the browser leaves out a strict cookie all along such
				// a chain of redirects, so a page of our own has to go on.
				text(w, http.StatusOK, `<!doctype html><title>Mail-Tools</title><meta http-equiv="refresh" content="0;url=`+ziel+`">`)
				return
			}
			http.Redirect(w, r, ziel, http.StatusFound)
			return
		}
		if !s.hasCookie(r, Cookie(s.Port, "").Name) {
			if !s.hasCookie(r, CookieBefore) {
				text(w, http.StatusUnauthorized, lang.T("Zugriff nur über die beim Start ausgegebene URL (mit Token)"))
				return
			}
			// A page opened before the update, which restarted with the same token: it goes on with the new cookie
			http.SetCookie(w, Cookie(s.Port, s.Token))
			http.SetCookie(w, &http.Cookie{Name: CookieBefore, Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteStrictMode})
		}
		if s.fremdeSeite(r) {
			sendJSON(w, http.StatusForbidden, apiError{Error: lang.T("Das geht nur auf der Seite von Mail-Tools selbst.")})
			return
		}
		// Nobody else may show it and guide a click, and no frame in it leaves Mail-Tools, whatever somebody clicks there
		w.Header().Set("Content-Security-Policy", "frame-ancestors 'self'; frame-src 'self'")
		if strings.HasPrefix(r.URL.Path, "/api/") && r.Header.Get(abfrageHeader) == "" {
			s.bedient()
		}
		if strings.HasPrefix(r.URL.Path, "/api/") && r.Method != http.MethodGet && r.Method != http.MethodHead {
			s.betweenWait()
			defer poke(s.between.wake) // it may have changed whom to look at
		}
		next.ServeHTTP(w, r)
	})
}

// --- Antworten und Fehlertexte

func text(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	io.WriteString(w, msg)
}

func sendJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.Encode(v)
}

type apiError struct {
	Error      string `json:"error"`
	Field      string `json:"field,omitempty"`
	TestFailed bool   `json:"testFailed,omitempty"`
}

// Umlaute statt ASCII-Umschreibung (Meldungen aus Tresor und Konten), Windows-Hello-Abbruch verstaendlich
var umlaute = []struct {
	re  *regexp.Regexp
	neu string
}{
	{regexp.MustCompile(`\bfuer\b`), "für"}, {regexp.MustCompile(`\bFuer\b`), "Für"}, {regexp.MustCompile(`\bueber\b`), "über"},
	{regexp.MustCompile(`\blaeuft\b`), "läuft"}, {regexp.MustCompile(`\bhoechstens\b`), "höchstens"},
	{regexp.MustCompile(`\bSchluessel\b`), "Schlüssel"}, {regexp.MustCompile(`\brueckgaengig\b`), "rückgängig"},
	{regexp.MustCompile(`\bPruefen\b`), "Prüfen"}, {regexp.MustCompile(`\bpruefen\b`), "prüfen"},
	{regexp.MustCompile(`\bloeschen\b`), "löschen"}, {regexp.MustCompile(`\bunvollstaendig\b`), "unvollständig"},
	{regexp.MustCompile(`\bstimmen nicht ueberein\b`), "stimmen nicht überein"},
	{regexp.MustCompile(`\bgueltiges\b`), "gültiges"}, {regexp.MustCompile(`\bUngueltiger\b`), "Ungültiger"}, // rule files
}

func fehlertext(err error) string {
	roh := err.Error()
	if errors.Is(err, vault.ErrHelloMissing) {
		return lang.T("Windows Hello ist auf diesem PC nicht eingerichtet. Lege in den Windows-Einstellungen unter „Konten › Anmeldeoptionen“ eine PIN an oder wähle einen anderen Schutz.")
	}
	if strings.Contains(roh, "Windows-Hello-Abfrage fehlgeschlagen") {
		return lang.T("Windows Hello abgebrochen, nichts geändert. Erneut klicken.")
	}
	for _, u := range umlaute {
		roh = u.re.ReplaceAllString(roh, u.neu)
	}
	return roh
}

func kontoFehler(w http.ResponseWriter, err error) {
	var e *accounts.Error
	if errors.As(err, &e) {
		sendJSON(w, http.StatusBadRequest, apiError{Error: fehlertext(err), Field: e.Field})
		return
	}
	sendJSON(w, http.StatusInternalServerError, apiError{Error: fehlertext(err)})
}

// body liest den JSON-Body (fehlt er, bleibt v unveraendert, wie express.json()).
func body(r *http.Request, v any) error { return bodyBis(r, v, 100<<10) }

// bodyBis: like body, for requests that may be larger.
func bodyBis(r *http.Request, v any, limit int64) error {
	b, err := io.ReadAll(io.LimitReader(r.Body, limit))
	if err != nil || len(strings.TrimSpace(string(b))) == 0 {
		return err
	}
	return json.Unmarshal(b, v)
}

// --- Gegenseitige Sperre: Sortier-Aufgabe und Kontenaktionen mit Tresorzugriff nie gleichzeitig (sonst
// koennten zwei Windows-Hello-Abfragen gleichzeitig erscheinen), ebenso Backup, Nachsortieren und Wiederherstellen. Aufruf unter s.mu.

func (s *server) belegt() string {
	if s.neustart == neustartLaeuft {
		return lang.Word(belegtNeustart)
	}
	return s.beschaeftigt()
}

// beschaeftigt: der Vorgang, der gerade laeuft (ohne den Neustart). Aufruf unter s.mu.
func (s *server) beschaeftigt() string {
	if s.backupRunning() {
		return lang.Word(belegtBackup)
	}
	if s.resortRunning() {
		if s.resortJob.Compare {
			return lang.Word(belegtAbgleich)
		}
		return lang.Word(belegtResort)
	}
	if s.restoreRunning() {
		if s.restoreJob.Kind == kindCheck {
			return lang.Word(belegtCheck)
		}
		return lang.Word(belegtRestore)
	}
	if s.transferRunning() {
		if s.transferJob.Kind == kindCheck {
			return lang.Word(belegtTransferCheck)
		}
		return lang.Word(belegtTransfer)
	}
	if s.follow.run != nil {
		return lang.Word(belegtFollow)
	}
	if s.job != nil && s.job.Status == "running" {
		return lang.T("Es läuft gerade ein Sortiervorgang. Bitte warten, bis er fertig ist.")
	}
	if s.korrektur {
		return lang.Word(belegtKorrektur)
	}
	if s.zieht {
		return lang.Word(belegtMitziehen)
	}
	if s.betweenRun != nil {
		return lang.Word(belegtBetween)
	}
	if s.kontoAktion {
		return lang.T("Gerade wird ein Postfach geprüft oder ein Passwort gespeichert. Einen Moment, dann erneut versuchen.")
	}
	return ""
}

func (s *server) exklusiv(w http.ResponseWriter, fn func()) {
	s.mu.Lock()
	if grund := s.belegt(); grund != "" {
		s.mu.Unlock()
		sendJSON(w, http.StatusConflict, apiError{Error: grund})
		return
	}
	s.kontoAktion = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.kontoAktion = false
		s.mu.Unlock()
	}()
	fn()
}

// --- API: Konten (zentrale Liste) und Tresor

type kontoOut struct {
	Name    string        `json:"name"`
	Label   string        `json:"label"`
	Display string        `json:"display"` // what the interface calls the account
	Imap    accounts.Imap `json:"imap"`

	Method     accounts.Method `json:"method"`
	MethodName string          `json:"methodName"` // as the interface calls it, „Pausiert“ too
	Paused     bool            `json:"paused"`
	Since      string          `json:"since"` // only mails from this day on are sorted
	// SavedFrom: this version backs the mailbox up although the one before did not (YYYY-MM-DD, methode.go)
	SavedFrom string `json:"savedFrom,omitempty"`

	Sorter  sorterOut `json:"sorter"` // sorted on the server: follows from the method, like backup
	Backup  backupOut `json:"backup"`
	Rules   bool      `json:"rules"` // its inbox is measured by the rules: sorted, or being set up (regelKonten)
	InVault bool      `json:"inVault"`

	Senders search.WhoChecks `json:"senders"` // who checks whether they are genuine
}

type enabled struct {
	Enabled bool `json:"enabled"`
}

type backupOut struct {
	enabled
	Match    accounts.MatchEvery `json:"match"`        // how often everything is matched
	Stay     bool                `json:"stay"`         // mails that vanished from the server stay in their folder
	Months   int                 `json:"serverMonths"` // what is older goes from the server; 0: everything stays (loeschfrist.go)
	MayClear bool                `json:"mayClear"`     // whether there can be such a period
}

type sorterOut struct {
	enabled
	Folder string `json:"folder,omitempty"` // the default folder by its name, if it is not the inbox (regelorte.go)
}

func (s *server) kontoAusgabe(k accounts.Account, info *vault.Info) kontoOut {
	in := false
	if info != nil {
		for _, a := range info.Accounts {
			in = in || a == k.Name
		}
	}
	sortiert := sorterOut{enabled: enabled{k.Sorter.Enabled}}
	if path := standardOrdner(k.Sorter.Sources); !istPosteingang(path) {
		sortiert.Folder = s.zielNamen().name(path)
	}
	geregelt, _ := s.regelKonten() // unreadable: every page says so already
	return kontoOut{Name: k.Name, Label: k.Label, Display: k.Display, Imap: k.Imap, Method: k.Method, MethodName: k.MethodText(), Paused: k.Paused, Since: k.Sorter.Since,
		SavedFrom: s.zeitplanLesen().SavedFrom[k.Name], Sorter: sortiert, Rules: slices.Contains(geregelt, k.Name), InVault: in, Senders: s.Search.WhoChecks(k.Name),
		Backup: backupOut{enabled{k.Backup.Enabled}, k.Backup.Match, k.Backup.Stay, k.Backup.ServerMonths, backup.MayClear(k)}}
}

func (s *server) konten(w http.ResponseWriter, r *http.Request) {
	info, err := s.Vault.List()
	if err != nil {
		sendJSON(w, 500, apiError{Error: fehlertext(err)})
		return
	}
	list, err := s.Accounts.List()
	if err != nil {
		sendJSON(w, 500, apiError{Error: fehlertext(err)})
		return
	}
	var out struct {
		Vault *struct {
			Mode string `json:"mode"`
		} `json:"vault"`
		Accounts []kontoOut `json:"accounts"`
	}
	if info != nil {
		out.Vault = &struct {
			Mode string `json:"mode"`
		}{info.Mode}
	}
	out.Accounts = []kontoOut{}
	for _, k := range list {
		out.Accounts = append(out.Accounts, s.kontoAusgabe(k, info))
	}
	sendJSON(w, 200, out)
}

// kontoName is what messages call an account (accounts.Account.Display).
func (s *server) kontoName(name string) string {
	if k, err := s.Accounts.Get(name); err == nil {
		return k.Display
	}
	return name
}

func (s *server) kontoNamen(names []string) string {
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = s.kontoName(n)
	}
	return strings.Join(out, ", ")
}

// envPassword: IMAP_PASSWORD gesetzt (dann braucht kein Konto ein Passwort im Tresor).
func envPassword() bool { return os.Getenv("IMAP_PASSWORD") != "" }

// testConnection wie testConnection in packages/core/src/imap-test.js (Zeitlimits des Verbindungstests).
func (s *server) testConnection(imap accounts.Imap, password string) imapx.TestResult {
	o := s.IMAP
	o.Timeouts = imapx.TestTimeouts
	if s.IMAP.Timeouts != (imapx.Timeouts{}) {
		o.Timeouts = s.IMAP.Timeouts
	}
	return imapx.TestConnection(context.Background(), imapx.Credentials{Host: imap.Host, Port: imap.Port, User: imap.User, Password: password}, o)
}

// serverSuchen finds the IMAP server for an address. Nothing found is an answer, not a failure: { ok: false, error }.
func (s *server) serverSuchen(w http.ResponseWriter, r *http.Request) {
	var b struct{ User string }
	if err := body(r, &b); err != nil {
		sendJSON(w, 400, apiError{Error: lang.T("Ungültige Anfrage: ") + err.Error()})
		return
	}
	f, err := s.Discover(r.Context(), b.User)
	if err != nil {
		sendJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	sendJSON(w, 200, map[string]any{"ok": true, "host": f.Host, "port": f.Port, "source": f.Source, "oauth": f.OAuth})
}

// Neues Konto. Passwort nur im Body, wird nie zurueckgegeben oder geloggt.
// test: vor dem Speichern verbinden; schlaegt der Test fehl, wird nur mit saveOnFail gespeichert.
func (s *server) kontoNeu(w http.ResponseWriter, r *http.Request) {
	var b struct {
		User, Host, Label, Password string
		Port                        any
		Test, SaveOnFail            bool
		Method                      *accounts.Method // without: only backed up
		Paused                      bool
	}
	if err := body(r, &b); err != nil {
		sendJSON(w, 400, apiError{Error: lang.T("Ungültige Anfrage: ") + err.Error()})
		return
	}
	if b.Port == nil {
		b.Port = 993.0
	}
	if !methodeAngaben(w, b.Method, nil, nil, &accounts.Patch{}) {
		return
	}
	in := accounts.NewInput{User: b.User, Host: b.Host, Port: b.Port, Label: b.Label, Paused: b.Paused}
	if b.Method != nil {
		in.Method = *b.Method
	}
	_, imap, err := s.Accounts.CheckNew(in)
	if err != nil {
		kontoFehler(w, err)
		return
	}
	if b.Test && b.Password == "" {
		sendJSON(w, 400, apiError{Error: lang.T("Zum Testen bitte das Passwort eingeben."), Field: "password"})
		return
	}
	s.exklusiv(w, func() {
		var ergebnis any
		if b.Test {
			r := s.testConnection(imap, b.Password)
			ergebnis = r
			if !r.OK && !b.SaveOnFail {
				sendJSON(w, 422, apiError{Error: r.Error, TestFailed: true})
				return
			}
		}
		k, err := s.Accounts.Add(in)
		if err == nil {
			err = s.schritteSchreiben()
		}
		if err != nil {
			kontoFehler(w, err)
			return
		}
		info, _ := s.Vault.List()
		var warnung any
		if b.Password != "" && info != nil {
			if err := s.Vault.Set(k.Name, b.Password); err != nil {
				warnung = lang.T("Postfach gespeichert, das Passwort aber nicht: ") + fehlertext(err) + lang.T(" Beim Postfach mit „Passwort setzen“ erneut versuchen.")
			}
		} else if b.Password != "" {
			warnung = lang.T("Postfach gespeichert. Das Passwort wurde nicht gespeichert, weil es noch keinen Tresor gibt: unter „Postfächer“ anlegen, dann das Passwort setzen.")
		}
		info, _ = s.Vault.List()
		sendJSON(w, 200, map[string]any{"account": s.kontoAusgabe(k, info), "test": ergebnis, "warnung": warnung})
	})
}

// kontoAendern: PATCH /api/konten/{name} with label, imap, method, paused, since, match, stay or serverMonths (loeschfrist.go); what is missing stays.
func (s *server) kontoAendern(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Label  *string
		Imap   map[string]any
		Method *accounts.Method
		Paused *bool
		Since  *string
		Match  *accounts.MatchEvery
		Stay   *bool

		ServerMonths  *int
		ConfirmDelete bool
	}
	if err := body(r, &b); err != nil {
		sendJSON(w, 400, apiError{Error: lang.T("Ungültige Anfrage: ") + err.Error()})
		return
	}
	var p accounts.Patch
	p.Label, p.Match, p.Stay, p.ServerMonths = b.Label, b.Match, b.Stay, b.ServerMonths
	if b.Match != nil && !b.Match.Valid() {
		sendJSON(w, 400, apiError{Error: lang.T("Abgeglichen wird jede Woche, jeden Monat oder nie, nicht: ") + string(*b.Match), Field: "match"})
		return
	}
	if b.Imap != nil {
		p.Imap = &accounts.ImapPatch{Host: b.Imap["host"], Port: b.Imap["port"], User: b.Imap["user"]}
	}
	if !methodeAngaben(w, b.Method, b.Paused, b.Since, &p) {
		return
	}
	name := r.PathValue("name")
	if err := s.fristErlaubt(name, p, b.ConfirmDelete); err != nil {
		kontoFehler(w, err)
		return
	}
	var k accounts.Account
	var err error
	if b.Method != nil || b.Paused != nil {
		if grund := s.wirdBewegt(); grund != "" {
			sendJSON(w, 409, apiError{Error: grund})
			return
		}
		k, err = s.methodeSetzen(name, p, true)
	} else {
		k, err = s.Accounts.Update(name, p)
	}
	if err == nil && p.ServerMonths != nil {
		err = s.fristNeu(k)
	}
	if err != nil {
		kontoFehler(w, err)
		return
	}
	info, _ := s.Vault.List()
	sendJSON(w, 200, map[string]any{"account": s.kontoAusgabe(k, info)})
}

// Entfernt nur den Eintrag und das Passwort im Tresor; Mails und Backups bleiben.
func (s *server) kontoEntfernen(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	grund := s.belegt()
	s.mu.Unlock()
	if grund != "" {
		sendJSON(w, 409, apiError{Error: grund})
		return
	}
	name := r.PathValue("name")
	if _, err := s.Accounts.Get(name); err != nil {
		kontoFehler(w, err)
		return
	}
	if missing, err := s.Vault.Missing([]string{name}); err == nil && len(missing) == 0 {
		if err := s.Vault.Remove(name); err != nil {
			kontoFehler(w, err)
			return
		}
	}
	if err := s.Accounts.Remove(name); err != nil {
		kontoFehler(w, err)
		return
	}
	s.mu.Lock()
	_, err := s.followDrop(func(e *following) bool { return e.From == name || e.To == name })
	s.mu.Unlock()
	if err != nil {
		kontoFehler(w, err)
		return
	}
	sendJSON(w, 200, map[string]any{"ok": true})
}

func (s *server) passwort(w http.ResponseWriter, r *http.Request) {
	var b struct{ Password string }
	body(r, &b)
	if b.Password == "" {
		sendJSON(w, 400, apiError{Error: lang.T("Bitte ein Passwort eingeben."), Field: "password"})
		return
	}
	name := r.PathValue("name")
	if _, err := s.Accounts.Get(name); err != nil {
		kontoFehler(w, err)
		return
	}
	if info, err := s.Vault.List(); err != nil || info == nil {
		sendJSON(w, 400, apiError{Error: lang.T("Es gibt noch keinen Tresor. Zuerst unter „Postfächer“ anlegen.")})
		return
	}
	s.exklusiv(w, func() {
		if err := s.Vault.Set(name, b.Password); err != nil {
			kontoFehler(w, err)
			return
		}
		s.betweenRenew(name)
		sendJSON(w, 200, map[string]any{"ok": true})
	})
}

// Verbindung testen mit dem Passwort aus dem Tresor (Windows Hello kann erscheinen). Liest keine Mails.
func (s *server) kontoTest(w http.ResponseWriter, r *http.Request) {
	k, err := s.Accounts.Get(r.PathValue("name"))
	if err != nil {
		kontoFehler(w, err)
		return
	}
	if missing, err := s.Vault.Missing([]string{k.Name}); err != nil || len(missing) > 0 {
		sendJSON(w, 400, apiError{Error: lang.T("Für %s ist kein Passwort gespeichert. Zuerst das Passwort setzen.", k.Display)})
		return
	}
	s.exklusiv(w, func() {
		password, _, err := s.Vault.Get(k.Name)
		if err != nil {
			kontoFehler(w, err)
			return
		}
		sendJSON(w, 200, s.testConnection(k.Imap, password))
	})
}

func (s *server) vaultInit(w http.ResponseWriter, r *http.Request) {
	var b struct{ Mode string }
	body(r, &b)
	msg, err := s.Vault.Init(b.Mode)
	if err != nil {
		sendJSON(w, 400, apiError{Error: fehlertext(err)})
		return
	}
	sendJSON(w, 200, map[string]any{"message": msg})
}

func (s *server) nichtPortiert(w http.ResponseWriter, r *http.Request) {
	sendJSON(w, http.StatusNotImplemented, apiError{Error: lang.T("Das gibt es in der Go-Fassung noch nicht: ") + r.Method + " " + r.URL.Path})
}
