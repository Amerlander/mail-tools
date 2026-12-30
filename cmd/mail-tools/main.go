// mail-tools: Mail-Tools als eine Datei (Go, ohne Node).
//
// Startet die Browser-Oberflaeche auf localhost (Port 4780 oder MAIL_UI_PORT, ist er belegt, ein freier) und
// oeffnet den Browser (nicht mit MAIL_UI_NO_OPEN=1). Datenordner: --home bzw. MAIL_TOOLS_HOME, sonst der Ordner
// der Datei (auf dem Mac: macapp). Unter Windows und auf dem Mac mit Tray-Symbol; laeuft fuer den Datenordner schon eine Instanz, oeffnet ein zweiter
// Start nur deren Oberflaeche. Per Doppelklick gestartet ohne Konsolenfenster (Manifest, siehe konsole_windows.go),
// beendet ueber das Tray-Symbol. --hintergrund: ohne Browser beim Start (so startet der Autostart, ueber
// conhost --headless ohne Fenster).
//
// Befehle: check (welche Regel trifft auf eine Mail zu), sort (Posteingang nach Regeln sortieren, Standard
// Probelauf), undo (einen Lauf rueckgaengig machen), rules (einen Regelordner pruefen) und numbers (do the numbers of the mail servers do what the
// backup expects of them); jeweils mit --help.
//
// Oberflaeche mit Konten samt Verbindungstest, Tresor, Regeln, Sortieren, Suche, Backup und Zeitplan.
package main

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	mailtools "mail-tools"
	"mail-tools/internal/accounts"
	"mail-tools/internal/agents"
	"mail-tools/internal/assistant"
	"mail-tools/internal/backup"
	"mail-tools/internal/desktop"
	"mail-tools/internal/discover"
	"mail-tools/internal/filetext"
	"mail-tools/internal/home"
	"mail-tools/internal/lang"
	"mail-tools/internal/ruledraft"
	"mail-tools/internal/rules"
	"mail-tools/internal/search"
	"mail-tools/internal/sendercheck"
	"mail-tools/internal/server"
	"mail-tools/internal/sorter"
	"mail-tools/internal/unsub"
	"mail-tools/internal/update"
	"mail-tools/internal/vault"
)

const defaultPort = 4780

// ohneKonsole: unter Windows aus dem Explorer gestartet (Doppelklick), ohne Konsolenfenster; siehe konsole_windows.go.
var ohneKonsole = ohneKonsoleGestartet()

// passwortBefehl: interner Aufruf fuer die Passwortabfrage im eigenen Fenster (konsolenAbfrage).
const passwortBefehl = "passwort-fenster"

func main() {
	if filetext.IsChild(os.Args) {
		filetext.ChildMain(os.Args)
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "--version" { // an update asks the downloaded file (updater.go)
		fmt.Println(cmp.Or(version, strings.TrimSpace(lang.T("eigener Build ")+update.Build())))
		return
	}
	if len(os.Args) == 3 && os.Args[1] == passwortBefehl {
		if h, err := home.Resolve(); err == nil {
			lang.Load(h.Dir)
		}
		if err := passwortFenster(os.Args[2]); err != nil {
			os.Exit(1)
		}
		return
	}
	if ohneKonsole {
		stdNachNul()
	}
	if len(os.Args) > 1 && !strings.HasPrefix(os.Args[1], "-") {
		if ohneKonsole {
			befehlsKonsole()
		}
		var cmd func([]string, io.Writer) error
		switch os.Args[1] {
		case "check":
			cmd = check
		case "sort":
			cmd = sortCmd
		case "undo":
			cmd = undoCmd
		case "rules":
			cmd = rulesCmd
		case "numbers":
			cmd = numbersCmd
		case "match":
			cmd = matchCmd
		default:
			fmt.Fprintln(os.Stderr, "Befehle: check, sort, undo, rules, numbers, match (je mit --help). Ohne Befehl startet die Oberflaeche (--help zeigt die Angaben).")
			os.Exit(2)
		}
		if err := cmd(os.Args[2:], os.Stdout); err != nil {
			if !errors.Is(err, flag.ErrHelp) {
				fmt.Fprintln(os.Stderr, "Fehler:", err)
			}
			os.Exit(1)
		}
		return
	}
	if err := desktop.Main(func() error { return run(os.Args[1:]) }); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			os.Exit(0)
		}
		fmt.Fprintln(os.Stderr, "Fehler:", err)
		if ohneKonsole {
			fehlerFenster(lang.T("Mail-Tools konnte nicht starten: ") + err.Error())
		}
		os.Exit(1)
	}
}

func run(args []string) error {
	lang.Set(lang.System()) // until the data folder is known
	fl := flag.NewFlagSet("mail-tools", flag.ContinueOnError)
	hintergrund := fl.Bool("hintergrund", false, "im Hintergrund: Browser nicht oeffnen, Master-Passwort nicht abfragen (Autostart)")
	homeDir := fl.String("home", "", "Datenordner (statt MAIL_TOOLS_HOME bzw. Ordner der Datei)")
	if err := fl.Parse(args); err != nil {
		return err
	}
	if *homeDir != "" {
		os.Setenv("MAIL_TOOLS_HOME", *homeDir)
	}
	h, err := home.Resolve()
	if err != nil {
		return err
	}
	lang.Load(h.Dir)
	if moved, err := settle(h, *hintergrund); err != nil || moved {
		return err
	}
	fass := fassungBeimStart()
	oeffnen := !*hintergrund && os.Getenv("MAIL_UI_NO_OPEN") == ""
	datei := instanzDatei(h.Dir)
	preferred := defaultPort
	if p, err := strconv.Atoi(os.Getenv("MAIL_UI_PORT")); err == nil && p > 0 {
		preferred = p
	}
	var ln server.Listeners
	if os.Getenv(neustartEnv) != "" { // von der alten Fassung gestartet: auf ihr Ende und ihren Port warten
		os.Unsetenv(neustartEnv)
		ln = nachNeustart(datei, preferred)
	}
	if ln == nil {
		if inst, ok := laufendeInstanz(datei); ok {
			fmt.Println(lang.T("Mail-Tools läuft schon für"), h.Dir+":", inst.URL)
			if oeffnen {
				openBrowser(inst.URL)
			}
			return nil
		}
		if ln, err = server.ListenNear(preferred); err != nil {
			return err
		}
	}
	port := ln.Port()
	token := os.Getenv("MAIL_UI_TOKEN")
	if token == "" {
		b := make([]byte, 24)
		rand.Read(b)
		token = hex.EncodeToString(b)
	}
	url := server.PageURL(port, token)
	// gleich nach dem Lauschen: ein zweiter Start waehrend des Hochfahrens wartet auf die Antwort statt mitzustarten
	inst := instanz{URL: url, PID: os.Getpid()}
	if err := instanzSpeichern(datei, inst); err != nil {
		fmt.Fprintln(os.Stderr, "Instanz-Datei:", err)
	}
	umz := umzugFuer(h, url, port, token)
	defer func() {
		instanzEntfernen(datei, inst)
		if umz != nil {
			umz.aufraeumen()
		}
	}()

	dataDir := func() (home.DataDir, error) {
		return home.ResolveDataDir(os.Getenv, h.Dir)
	}
	store, v := accounts.Open(h.Dir), vault.Open(h.Dir)
	upkeep := backup.NewUpkeep(backup.UpkeepConfig{DataDir: dataDir, Accounts: store.List, CopyFile: filepath.Join(h.Dir, "copy.json")})
	suche := search.New(search.Options{DataDir: func() (string, error) {
		d, err := dataDir()
		return d.Path, err
	}, Hosts: store.Hosts, SenderChecks: sendercheck.Open(filepath.Join(h.Dir, sendercheck.FileName)), SenderNotes: search.OpenPlaces(filepath.Join(h.Dir, search.PlacesFile)),
		Cold: upkeep, NewFileReader: func() search.FileReader { return filetext.New(filetext.Options{}) }})
	defer suche.Close()
	if *hintergrund {
		// ohne Fenster gibt es keine Konsole fuer die Abfrage (sie wuerde unsichtbar ewig warten)
		v.Prompt = func(string) (string, error) {
			return "", lang.Error(backgroundPrompt)
		}
	} else if ohneKonsole {
		v.Prompt = konsolenAbfrage // eigenes Fenster nur fuer die Abfrage
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	tray := &desktop.Tray{Beenden: stop}
	tray.Adresse = func(tab string) string {
		if tab == "" {
			return url
		}
		return url + "&tab=" + tab
	}
	tray.Oeffnen = func(tab string) { openBrowser(tray.Adresse(tab)) }
	cfg := server.Config{
		Port:     port,
		Token:    token,
		UI:       mailtools.UI,
		Accounts: store,
		Vault:    v,
		Rules:    func() rules.Source { return rules.Locate(h.Dir, mailtools.Rules, mailtools.UI) },
		CreateRules: func(first bool) error {
			_, err := rules.CreateFor(first, h.Dir, mailtools.Rules, mailtools.UI)
			return err
		},
		StateDir:     sorter.StateDir(h),
		Search:       suche,
		Backup:       backup.New(backup.Config{DataDir: dataDir, Accounts: store.List, Vault: v, StateDir: sorter.StateDir(h), Upkeep: upkeep, ImagesFile: filepath.Join(h.Dir, backup.ImagesFileName)}),
		Upkeep:       upkeep,
		ZeitplanFile: filepath.Join(h.Dir, "schedule.json"),
		LaeufeFile:   filepath.Join(h.Dir, "runs.jsonl"),

		AusgeblendetFile: filepath.Join(h.Dir, "hidden-senders.json"),
		HinweisFile:      filepath.Join(h.Dir, "rules-hint.json"),
		UnbestaetigtFile: filepath.Join(h.Dir, "unconfirmed.json"),
		GesehenFile:      filepath.Join(h.Dir, "seen.json"),
		NewsletterFile:   filepath.Join(h.Dir, "newsletters.json"),
		TransferFile:     filepath.Join(h.Dir, "transferred.jsonl"),
		FollowFile:       filepath.Join(h.Dir, "transfer-follow.json"),
		SetupFile:        filepath.Join(h.Dir, "setup.json"),
		FehlendFile:      filepath.Join(h.Dir, "folders-gone.json"),
		OrdnerFile:       filepath.Join(h.Dir, "account-folders.json"),
		KeinSpamFile:     filepath.Join(h.Dir, "maybe-genuine.json"),
		NeueRegelnFile:   filepath.Join(h.Dir, "supplied-hidden.json"),
		Unsub:            &unsub.Client{},
		Discover:         new(discover.Finder).Find,
		Agents: agents.New(agents.Config{Dir: h.Dir, Origin: server.Origin(port), Notify: func(n agents.Notice) {
			if n.Open == 0 {
				tray.MeldeErledigt()
				return
			}
			tray.MeldeOffen("freigabe", n.Title, n.Text)
		}}),
		MeldeAgenten:  func(tab, titel, text string) { tray.MeldeZu(tab, titel, text) },
		DraftsFile:    filepath.Join(h.Dir, "drafts.json"),
		EntwurfDir:    filepath.Join(h.Dir, ruledraft.DirName),
		Assistenten:   []assistant.Program{&assistant.Claude{}, &assistant.Codex{}},
		AssistentFile: filepath.Join(h.Dir, "assistant.json"),
		OnKurzEnde: func(e server.KurzErgebnis) {
			if e.Trigger != server.VonOberflaeche { // die Oberflaeche zeigt ihr Ergebnis selbst
				tray.Melde("", e.Message, e.Problem) // ohne Ueberschrift: der Absender heisst schon Mail-Tools
			}
		},
	}
	auto, mitAutostart := desktop.NeuerAutostart(h.Dir, h.FromEnv)
	mitAutostart = mitAutostart && os.Getenv(umzugDemoEnv) == "" && os.Getenv(updateURLEnv) == "" // demos leave the registry alone
	if mitAutostart {
		cfg.Autostart = auto
		tray.MeldungsBild = filepath.Join(h.Dir, "state", "notification.png")
	}
	cfg.NeueFassung = fass.Neu
	cfg.Neustart = func() error { // nichts laeuft mehr: neue Fassung starten, diese beenden
		if err := fass.starten(port, token); err != nil {
			tray.Melde(lang.T("Neustart fehlgeschlagen"), err.Error(), true)
			return err
		}
		stop()
		return nil
	}
	cfg.Home, cfg.UmzugEnde = h.Dir, stop
	if umz != nil {
		if mitAutostart {
			umz.Moved = auto.Move
		}
		cfg.Umzug = umz
	}
	upd := newUpdater(fass, filepath.Join(h.Dir, "update.json"))
	cfg.Update = upd
	if umz != nil { // it would replace the very file that is about to be copied, and leave traces in the downloads folder
		upd.Hold = umz.Open
	}
	handler := server.New(cfg)
	upd.OnInstalled = func() { handler.Neustart() } // asked for: change over as soon as nothing runs
	// Keine Meldung beim Erkennen einer neuen Fassung (das waere nach jeder Landung eine): sie wechselt von selbst,
	// sobald nichts laeuft (RunSelbstNeustart); bis dahin zeigen Menue, Tooltip und Oberflaeche sie an.
	tray.Zustand = func() desktop.Zustand { return trayZustand(handler.Status(), auto, mitAutostart) }
	tray.Neustart = func() {
		belegt := handler.Status().Belegt
		handler.Neustart()
		if belegt {
			tray.Melde(lang.T("Neustart folgt"), lang.T("Mail-Tools startet neu, sobald der laufende Vorgang fertig ist."), false)
		}
	}
	tray.Kurz = func() {
		if err := handler.StartKurz(server.VonTray); err != nil {
			tray.Melde(lang.T("Nicht synchronisiert"), err.Error(), true)
		}
	}
	tray.Abbrechen = func() { handler.CancelKurz() }
	tray.Agenten = func(on bool) {
		if err := handler.SetAgents(on); err != nil {
			tray.Melde(lang.T("Zugang für Agenten"), err.Error(), true)
		}
	}
	tray.Autostart = func(on bool) {
		if !mitAutostart {
			return
		}
		if err := auto.Set(on); err != nil {
			tray.Melde(lang.Word(desktop.AutostartName), err.Error(), true)
		}
	}

	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second}
	srvEnde := make(chan struct{})
	go func() {
		defer close(srvEnde)
		<-ctx.Done()
		c, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		srv.Shutdown(c)
	}()
	handler.RebuildOldIndex()
	go handler.RunZeitplan(ctx)
	go handler.RunFollow(ctx)
	go handler.RunBetween(ctx)
	go handler.RunSelbstNeustart(ctx)
	update.Cleanup(fass.pfad)
	go upd.Run(ctx)
	go handler.RunUpkeep(ctx)
	trayEnde := make(chan struct{})
	go func() {
		defer close(trayEnde)
		if err := tray.Run(ctx); err != nil {
			fmt.Fprintln(os.Stderr, "Tray-Symbol:", err)
		}
	}()

	fmt.Println(lang.T("Mail-Tools läuft:"), url)
	fmt.Println(lang.T("Datenordner:"), h.Dir)
	if oeffnen {
		openBrowser(url)
	}
	err = server.Serve(srv, ln)
	stop()
	handler.EndAssistant()
	<-trayEnde // Symbol entfernen, bevor der Prozess endet
	<-srvEnde  // the last answers are out, above all the one to a move
	if !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

var schrittText = map[string]string{"sichern": "Sichere Mails …", "sortieren": "Lese den Server …", "verschieben": "Sortiere auf dem Server …", "match": "Gleiche alles ab …"}

// trayZustand: Texte fuer Menue und Tooltip des Tray-Symbols.
func trayZustand(st server.Status, auto *desktop.Autostart, mitAutostart bool) desktop.Zustand {
	z := desktop.Zustand{Laeuft: st.KurzLaeuft, Belegt: st.Belegt, Schritt: cmp.Or(lang.Word(schrittText[st.Schritt]), lang.T("Synchronisiere …")),
		NeueFassung: st.NeueFassung, Neustart: st.Neustart, Agenten: st.Agenten, Anfragen: st.Anfragen}
	if st.IntervalHours == 0 {
		z.Zeitplan = lang.T("Zeitplan: aus")
	} else {
		wann := lang.T("gleich")
		if time.Until(st.NextRun) > time.Minute {
			wann = zeitText(st.NextRun)
		}
		z.Zeitplan = lang.T("Zeitplan: alle %d Std., nächster Lauf %s", st.IntervalHours, wann)
		if st.Live {
			z.Zeitplan = lang.T("Neue Mails kommen von selbst, nächster ganzer Lauf %s", wann)
		}
	}
	if l := st.LastRun; l != nil {
		if t, err := time.Parse(time.RFC3339Nano, l.At); err == nil {
			wie := map[string]string{"done": lang.T("fertig"), "cancelled": lang.T("abgebrochen"), "error": lang.T("mit Fehler")}[l.Status]
			if l.Status == "done" && l.Problem {
				wie = lang.T("fertig, mit Fehlern")
			}
			z.Letzter = lang.T("Zuletzt: %s, %s", zeitText(t), wie)
		}
	}
	if mitAutostart {
		on, _, err := auto.Status()
		z.Autostart, z.AutostartMoeglich = on, err == nil
	}
	return z
}

// zeitText: „heute 14:00“, „morgen 08:00“, „gestern 20:15“ oder „21.10. 14:00“.
func zeitText(t time.Time) string {
	t = t.Local()
	now := time.Now()
	tag := func(x time.Time) time.Time { return time.Date(x.Year(), x.Month(), x.Day(), 0, 0, 0, 0, time.Local) }
	switch tag(t).Sub(tag(now)).Hours() / 24 {
	case 0:
		return lang.T("heute %s", t.Format("15:04"))
	case 1:
		return lang.T("morgen %s", t.Format("15:04"))
	case -1:
		return lang.T("gestern %s", t.Format("15:04"))
	}
	return t.Format(lang.T("02.01. 15:04"))
}

var openBrowser = func(url string) { // Variable: Tests fangen den Aufruf ab
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	cmd.Start()
}
