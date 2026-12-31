// demo: Mail-Tools fuer Vorfuehrungen, ohne echte Konten und ohne echte Daten.
//
// Startet je Demo-Konto einen IMAP-Testserver im Speicher (internal/imapx/imaptest) mit ein paar Beispielmails,
// legt einen frischen Datenordner unter %TEMP% an (oder --dir) mit accounts.json und einem Tresor im Modus
// master (Passwort fest, keine Abfrage, kein Windows Hello) und startet die Oberflaeche wie cmd/mail-tools im
// selben Prozess, ohne Browser, Tray-Symbol und Autostart. Backup, Suchindex, Protokolle und Zeitplan liegen im
// Datenordner; Umgebungsvariablen, die anderswohin zeigen koennten, setzt der Befehl fuer sich zurueck.
//
// Auf stdout steht genau eine Zeile „Demo läuft: <URL mit Token>“, alles andere auf stderr. Strg+C beendet; der
// Datenordner bleibt zum Nachsehen liegen.
package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"io/fs"
	"mime"
	"net/http"
	netmail "net/mail"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/emersion/go-imap/v2"

	mailtools "mail-tools"
	"mail-tools/internal/accounts"
	"mail-tools/internal/agents"
	"mail-tools/internal/backup"
	"mail-tools/internal/discover"
	"mail-tools/internal/filetext"
	"mail-tools/internal/filetext/filetest"
	"mail-tools/internal/home"
	"mail-tools/internal/imapx/imaptest"
	"mail-tools/internal/lang"
	"mail-tools/internal/ruledraft"
	"mail-tools/internal/rules"
	"mail-tools/internal/search"
	"mail-tools/internal/sendercheck"
	"mail-tools/internal/sendercheck/sendertest"
	"mail-tools/internal/server"
	"mail-tools/internal/sorter"
	"mail-tools/internal/unsub/unsubtest"
	"mail-tools/internal/vault"
)

const (
	defaultPort = 4792
	master      = "demo-master" // Master-Passwort des Demo-Tresors
	marke       = ".mail-tools-demo"
)

// Folders the demo names itself, in English with --lang en (english.go).
var (
	deletedFolder  = "Bestellungen und Belege"     // --geloescht: a target of the rules
	invoicesFolder = "Rechnungen"                  // below it
	houseFolder    = "Haus"                        // of the second account, with demoOld
	houseFolders   = []string{"Garten", "Heizung"} // below it, for the tree of folders
	draftsFolder   = "Entwürfe"                    // of the first
	trashFolder    = "Papierkorb"                  // of the first, with demoSpam
)

func main() {
	if filetext.IsChild(os.Args) {
		filetext.ChildMain(os.Args)
		return
	}
	if err := run(os.Args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			os.Exit(0)
		}
		fmt.Fprintln(os.Stderr, "Fehler:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	fl := flag.NewFlagSet("demo", flag.ContinueOnError)
	dirFlag := fl.String("dir", "", "Datenordner (Standard: neuer Ordner mt-demo-* unter %TEMP%); leer, neu oder von einer frueheren Demo")
	port := fl.Int("port", defaultPort, "Port der Oberflaeche (ist er belegt, ein freier)")
	viele := fl.Int("mails", 0, "so viele weitere Mails im Posteingang des ersten Kontos, um lange Listen zu pruefen; mit --leer so viele Mails insgesamt")
	alte := fl.Int("alte", 0, "so viele weitere alte, unterschriebene Mails im zweiten Konto, dazu ein langsames DNS: um der Pruefung alter Mails zuzusehen")
	agent := fl.Bool("agent", false, "dazu gleich sichern, den Zugang fuer Agenten einschalten und einen Agenten anlegen; der Befehl fuer Claude Code steht auf stderr")
	claude := fl.Bool("claude", false, "auf der Seite „Assistent“ arbeitet das installierte Claude Code mit deiner Anmeldung statt eines Stellvertreters; es verbraucht etwas vom Kontingent")
	fallen := fl.Bool("fallen", false, "die Seite, die der Stellvertreter zu einem Regel-Entwurf baut, enthaelt auch ein Skript, ein Bild von aussen, ein Formular und einen Link: Nichts davon darf etwas tun")
	codex := fl.Bool("codex", false, "wie --claude, aber mit Codex; mit beiden laesst sich auf der Seite waehlen")
	ohneClaude := fl.Bool("ohne-claude", false, "die Seiten antworten wie auf einem Computer, auf dem weder Claude Code noch Codex installiert ist")
	voll := fl.Int("voll", 0, "so viele weitere Mails von vielen hundert Absendern im ersten Konto, fast alle ohne Regel: ein ueber Jahre volles Postfach fuer den Assistenten")
	benutzt := fl.Bool("benutzt", false, "dazu gleich eigene Regeln anlegen und zweimal sortieren und sichern: danach liegen Mails neuer Absender unter „Unbestätigt“")
	gewachsen := fl.Bool("gewachsen", false, "wie --benutzt, dazu eigene Regeln, die sich über Jahre angesammelt haben: eine doppelte, eine ohne Treffer und eine, deren Mails oft von Hand verschoben wurden; fuer „Regeln optimieren“")
	ordnerRegeln := fl.Bool("ordner-regeln", false, "dazu Regeln für einen Ordner: Post eines Kunden geht nach „"+customerFolder+"“, von dort die Rechnungen weiter; „"+booksFolder+"“ und „"+inFolder+"“ sind Ordner, in die man Mails selbst zieht")
	neueRegeln := fl.Bool("neue-regeln", false, "die Regeln stammen von Ende Dezember 2026, und der Nutzer hat eine geaendert, eine ausgeschaltet, zwei geloescht und eine eigene: fuer „Mail-Tools bringt neue Regeln mit“ unter „Regeln“")
	umzug := fl.Bool("umzug", false, "stattdessen das frisch heruntergeladene Programm ohne Daten, das einen festen Ordner vorschlaegt")
	leer := fl.Bool("leer", false, "eine neue Installation ohne Konten, fuer den Einrichtungsassistenten; die Adressen dafuer stehen auf stderr")
	kiRegeln := fl.Bool("ki-regeln", false, "wie --leer, aber schon mit KI eingerichtet: Der Stellvertreter hat Regeln und Ordner angelegt, und die Mails sind sortiert")
	hello := fl.String("hello", helloDa, "mit --leer, das vorgetaeuschte Windows Hello: da, fehlt oder abbruch (beim ersten Mal); wartet, auch ohne --leer: die erste Abfrage liegt hinter dem Browser, bis man sie nach vorn holt")
	updates := fl.Bool("update", false, "das Programm selbst in Version 1.0.0, dazu ein nachgestelltes GitHub mit neueren Versionen")
	download := fl.String("download", "", "ein vorhandenes Mail-Tools 1.0.0 mit den Demo-Konten und dazu ein Download, aus Downloads gestartet: neuer, gleich, aelter")
	laeuft := fl.Bool("laeuft", false, "mit --download: das vorhandene Mail-Tools laeuft gerade")
	fl.BoolVar(&demoNoted, "vermerke", false, "der unbekannte Anbieter des zweiten Kontos vermerkt, ob ein Absender echt ist; Mail-Tools lernt die Stelle nach dem ersten Sichern")
	geloescht := fl.String("geloescht", "", "im ersten Konto ist „"+deletedFolder+"“ geloescht, der Server nennt den Ordner aber noch: neu (er laesst sich neu anlegen) oder verweigert")
	doppelt := fl.Bool("doppelt", false, "dazu ein drittes Konto, dessen Server die Ebenen mit „.“ trennt, mit einem Backup einer frueheren Version, in dem zwei Ordner doppelt sind")
	fl.BoolVar(&demoWithDated, "datum", false, "dazu im ersten Konto Mails, deren Datum nicht zur Zustellung passt: eine aus der Zukunft, eine weit zurueckdatierte und eine echte, die unterwegs hing")
	late := fl.Bool("nachzuegler", false, "nach dem ersten Sichern kommt im ersten Konto noch eine Mail eines neuen Absenders an, die also nicht im Backup ist")
	abgleich := fl.Bool("abgleich", false, "dazu gleich sichern, danach im ersten Konto Mails wie im Mailprogramm verschieben, alte dort loeschen und das zweite nur im Backup nach den Regeln sortieren; fuer die Frage nach alten Unterschieden auf der Übersicht")
	backupSort := fl.Bool("backup-sortieren", false, "wie --benutzt, aber das zweite Konto mit der Methode „Backup sortieren“; danach verschiebt, löscht und markiert dort jemand Mails wie im Mailprogramm, neue kommen an, und im ersten Konto gibt es ein paar alte Mails nur noch im Backup")
	methoden := fl.Bool("methoden", false, "wie --backup-sortieren, dazu ein drittes Konto, das nur gesichert wird: für jede der drei Methoden ein Postfach")
	altbestand := fl.Bool("altbestand", false, "wie --methoden, dazu in jedem Konto Mails aus zwoelf Jahren, einige mit Stern: fuer „Wie lange Mails bleiben“ und „Alter und Speicherplatz“ auf der Seite „Backup“")
	langsam := fl.Duration("langsame-kopie", 0, "so lange braucht jede Mail in die zweite Kopie, etwa 400ms, wie auf einem langsamen Laufwerk im Netz: um dem Kopieren zuzusehen und es anzuhalten; am besten mit --altbestand")
	sprache := fl.String("lang", string(lang.German), "Sprache der Oberflaeche und der Beispielmails: de oder en; die der Oberflaeche laesst sich unter „Einstellungen › Programm“ wie im Programm umstellen")
	if err := fl.Parse(args); err != nil {
		return err
	}
	if !lang.Valid(lang.Language(*sprache)) {
		return fmt.Errorf("--lang %s: de oder en", *sprache)
	}
	if *download != "" && downloads[*download] == "" {
		return fmt.Errorf("--download %s: neuer, gleich oder aelter", *download)
	}
	if *kiRegeln {
		if err := goesNotWith("--ki-regeln", "es beginnt mit einer neuen Installation und richtet sie mit dem Stellvertreter ein", demoOption{"--claude", *claude},
			demoOption{"--codex", *codex}, demoOption{"--ohne-claude", *ohneClaude}, demoOption{"--benutzt", *benutzt}, demoOption{"--gewachsen", *gewachsen},
			demoOption{"--update", *updates}, demoOption{"--umzug", *umzug}, demoOption{"--download", *download != ""}); err != nil {
			return err
		}
		*leer = true
	}
	if *backupSort && *abgleich {
		return errors.New("--backup-sortieren geht nicht zusammen mit --abgleich: Beide legen fest, wie das zweite Konto sortiert ist")
	}
	*methoden = *methoden || *altbestand
	if *methoden {
		if err := goesNotWith("--methoden", "beide legen ein drittes Konto an, oder legen fest, wie das zweite sortiert ist", demoOption{"--doppelt", *doppelt}, demoOption{"--abgleich", *abgleich}); err != nil {
			return err
		}
		*backupSort = true
	}
	*benutzt = *benutzt || *gewachsen || *backupSort
	if lang.Language(*sprache) == lang.English && !*leer { // that one has mails of its own, in German
		speakEnglish()
	}
	if *ordnerRegeln {
		if err := goesNotWith("--ordner-regeln", "es braucht die gewöhnliche Demo mit ihren Konten", demoOption{"--leer", *leer}, demoOption{"--update", *updates},
			demoOption{"--umzug", *umzug}, demoOption{"--download", *download != ""}); err != nil {
			return err
		}
		folderPrepare()
	}
	if *benutzt { // these have no demo accounts, or start the program itself
		if err := goesNotWith("--benutzt", "es richtet die gewöhnliche Demo mit ihren Konten ein", demoOption{"--leer", *leer}, demoOption{"--update", *updates},
			demoOption{"--umzug", *umzug}, demoOption{"--download", *download != ""}); err != nil {
			return err
		}
	}
	if *hello == helloWartet {
		if err := goesNotWith("--hello wartet", "dort öffnet schon die Vorbereitung den Tresor, und niemand bestätigt es", demoOption{"--benutzt", *benutzt}, demoOption{"--abgleich", *abgleich},
			demoOption{"--agent", *agent}, demoOption{"--ki-regeln", *kiRegeln}, demoOption{"--update", *updates}, demoOption{"--umzug", *umzug}, demoOption{"--download", *download != ""}); err != nil {
			return err
		}
	}
	switch *geloescht {
	case "":
	case "verweigert":
		demoKonten[0].server.OnCreate = func(name string) error {
			if name != deletedFolder {
				return nil
			}
			return &imap.Error{Type: imap.StatusResponseTypeNo, Code: imap.ResponseCodeNoPerm, Text: "Permission denied"}
		}
		fallthrough
	case "neu":
		demoKonten[0].server.Deleted = deletedFolder
		for i := range demoNewsletter { // its mails are in the folder below, which is why the server still lists it
			if demoNewsletter[i].folder == deletedFolder {
				demoNewsletter[i].folder += "/" + invoicesFolder
			}
		}
	default:
		return fmt.Errorf("--geloescht %s: neu oder verweigert", *geloescht)
	}
	demoKonten[0].ordner["INBOX"] = append(append(demoKonten[0].ordner["INBOX"], vieleMails(*viele)...), vieleAbsender(*voll)...)
	lookup := demoDNS.Lookup
	if *alte > 0 {
		demoOld = append(demoOld, alteMails(*alte)...)
		lookup = func(ctx context.Context, name string) ([]string, error) {
			time.Sleep(400 * time.Millisecond)
			return demoDNS.Lookup(ctx, name)
		}
	}
	dir, err := datenordner(*dirFlag)
	if err != nil {
		return err
	}
	tok := make([]byte, 8)
	rand.Read(tok)
	token := hex.EncodeToString(tok)
	if *umzug {
		return umzugStarten(dir, *port, token, lang.Language(*sprache))
	}
	user := dir
	if *download != "" { // the data folder is one in the user's folder, as after a move
		os.Remove(filepath.Join(dir, "MAIL")) // empty, from datenordner
		dir = filepath.Join(user, "Mail-Tools")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}

	// Alles, was die Pakete aus der Umgebung lesen, auf den Datenordner (die Anzeige „Quelle“ stimmt dann auch)
	for k, v := range map[string]string{
		"MAIL_TOOLS_HOME":    dir,
		"MAIL_BACKUP_DIR":    filepath.Join(dir, "MAIL"),
		"MAIL_UI_NO_OPEN":    "1",
		"MAIL_UI_PORT":       strconv.Itoa(*port),
		"MAIL_UI_TOKEN":      token,
		"MAIL_SORTER_MASTER": master,
	} {
		os.Setenv(k, v)
	}
	for _, k := range []string{"IMAP_PASSWORD", "MAIL_CORE_VAULT", "MAIL_TOOLS_ACCOUNTS", "MAIL_SORTER_STATE_DIR",
		"MAIL_SEARCH_INDEX"} {
		os.Unsetenv(k)
	}
	h, err := home.Resolve()
	if err != nil {
		return err
	}

	if err := lang.Choose(h.Dir, lang.Language(*sprache)); err != nil {
		return err
	}
	if *gewachsen {
		if err := grownPrepare(h.Dir); err != nil {
			return err
		}
	}
	t := &ohneTest{}
	defer t.aufraeumen()
	store, v := accounts.Open(h.Dir), vault.Open(h.Dir)
	v.Prompt = func(string) (string, error) { return master, nil }
	absender := unsubtest.Start(func(r unsubtest.Request) {
		fmt.Fprintf(os.Stderr, "Abmeldung angekommen: %s %s mit „%s“\n", r.Method, r.Path, r.Body)
	})
	defer absender.Close()
	newsletterFile := filepath.Join(h.Dir, "newsletters.json")
	places := search.OpenPlaces(filepath.Join(h.Dir, search.PlacesFile))
	var auskunft func(context.Context, string) (discover.Server, error)
	if *leer {
		if err := demoHello(v, *hello); err != nil {
			return err
		}
		if *viele == 0 {
			*viele = defaultNumber
		}
		if auskunft, err = leereAuskunft(t, *viele, store, places); err != nil {
			return err
		}
	} else {
		if *hello == helloWartet {
			if err := demoHello(v, helloDa); err != nil {
				return err
			}
		}
		if err := kontenAnlegen(t, store, v, absender.URL, *doppelt, *methoden); err != nil {
			return err
		}
		if *hello == helloWartet { // locked again, as after a new start of the program
			v = vault.Open(h.Dir)
			if err := demoHello(v, *hello); err != nil {
				return err
			}
		}
		if *altbestand {
			oldStock(t)
		}
		if err := newsletterEntschieden(newsletterFile); err != nil {
			return err
		}
		auskunft = demoDiscover(t, places)
	}
	absenderURL, err := absenderSeite(absender)
	if err != nil {
		return err
	}

	// as cmd/mail-tools does it, only earlier: the log below names its folders
	create := func(first bool) error {
		created, err := rules.CreateFor(first, h.Dir, mailtools.Rules, mailtools.UI)
		if err != nil || !created || first {
			return err
		}
		// This installation is from before the folders had English names, but one in English is to look like a new one
		return rules.Locate(h.Dir, mailtools.Rules, mailtools.UI).NameFolders(lang.Current())
	}
	if *neueRegeln {
		if *leer || *updates || *download != "" {
			return errors.New("--neue-regeln geht nicht zusammen mit --leer, --update und --download: es richtet die gewöhnliche Demo mit älteren Regeln ein")
		}
		if err := oldRuleFolder(h.Dir); err != nil {
			return err
		}
	}
	if !*updates && *download == "" { // there the program itself is started
		if err := create(*leer); err != nil {
			return err
		}
	}
	if !*leer {
		folders, err := rules.Locate(h.Dir, mailtools.Rules, mailtools.UI).Folders()
		if err != nil {
			return err
		}
		if err := verlaufAnlegen(filepath.Join(h.Dir, "runs.jsonl"), sorter.StateDir(h), folders); err != nil {
			return err
		}
		if *gewachsen {
			if err := grownHistory(sorter.StateDir(h), folders); err != nil {
				return err
			}
		}
	}

	ln, err := server.ListenNear(*port)
	if err != nil {
		return err
	}
	p := ln.Port()
	url := server.PageURL(p, token)

	if *updates || *download != "" {
		ln.Close()
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		if *updates {
			return updateStarten(ctx, h.Dir, p, url)
		}
		return downloadStarten(ctx, user, h.Dir, *download, *laeuft, p, token)
	}

	// wie run in cmd/mail-tools, aber ohne Tray-Symbol, Autostart (Registry) und Instanz-Datei
	dataDir := func() (home.DataDir, error) {
		return home.ResolveDataDir(os.Getenv, h.Dir)
	}
	upkeep := backup.NewUpkeep(backup.UpkeepConfig{DataDir: dataDir, Accounts: store.List, CopyFile: filepath.Join(h.Dir, "copy.json"), SlowCopy: *langsam})
	suche := search.New(search.Options{DataDir: func() (string, error) {
		d, err := dataDir()
		return d.Path, err
	}, Hosts: demoHosts, SenderChecks: sendercheck.Open(filepath.Join(h.Dir, sendercheck.FileName)), KeyLookup: lookup,
		SenderNotes: places, Cold: upkeep, NewFileReader: func() search.FileReader { return filetext.New(filetext.Options{}) }})
	defer suche.Close()
	// Notifications go to stderr, where Windows would show them. The passkey has a name of its own, so that it is told apart
	// from the real one in the password manager.
	agenten := agents.New(agents.Config{Dir: h.Dir, Origin: server.Origin(p), KeyName: "Mail-Tools Demo", Notify: func(n agents.Notice) {
		if n.Open == 0 {
			fmt.Fprintln(os.Stderr, "Benachrichtigung zurückgenommen: keine Anfrage mehr offen")
			return
		}
		fmt.Fprintf(os.Stderr, "Benachrichtigung, bleibt stehen: %s | %s | Klick öffnet %s&tab=freigabe\n", n.Title, strings.ReplaceAll(n.Text, "\n", " "), url)
	}})
	var autostart server.Autostart
	if *leer {
		autostart = &demoAutostart{} // off at every start; for „Nächste Schritte“
	}
	handler := server.New(server.Config{
		Autostart:    autostart,
		Home:         h.Dir,
		Port:         p,
		Token:        token,
		UI:           mailtools.UI,
		Accounts:     store,
		Vault:        v,
		Rules:        func() rules.Source { return rules.Locate(h.Dir, mailtools.Rules, mailtools.UI) },
		CreateRules:  create,
		StateDir:     sorter.StateDir(h),
		Search:       suche,
		Backup:       backup.New(backup.Config{DataDir: dataDir, Accounts: store.List, Vault: v, StateDir: sorter.StateDir(h), Upkeep: upkeep, ImagesFile: filepath.Join(h.Dir, backup.ImagesFileName), Images: demoImage}),
		Upkeep:       upkeep,
		ZeitplanFile: filepath.Join(h.Dir, "schedule.json"),
		LaeufeFile:   filepath.Join(h.Dir, "runs.jsonl"),

		AusgeblendetFile: filepath.Join(h.Dir, "hidden-senders.json"),
		HinweisFile:      filepath.Join(h.Dir, "rules-hint.json"),
		UnbestaetigtFile: filepath.Join(h.Dir, "unconfirmed.json"),
		GesehenFile:      filepath.Join(h.Dir, "seen.json"),
		NewsletterFile:   newsletterFile,
		TransferFile:     filepath.Join(h.Dir, "transferred.jsonl"),
		FollowFile:       filepath.Join(h.Dir, "transfer-follow.json"),
		SetupFile:        filepath.Join(h.Dir, "setup.json"),
		FehlendFile:      filepath.Join(h.Dir, "folders-gone.json"),
		OrdnerFile:       filepath.Join(h.Dir, "account-folders.json"),
		KeinSpamFile:     filepath.Join(h.Dir, "maybe-genuine.json"),
		NeueRegelnFile:   filepath.Join(h.Dir, "supplied-hidden.json"),
		Unsub:            absender.Client(),
		Discover:         auskunft,
		Agents:           agenten,
		DraftsFile:       filepath.Join(h.Dir, "drafts.json"),
		EntwurfDir:       filepath.Join(h.Dir, ruledraft.DirName),
		Assistenten:      demoAssistenten(*claude, *codex, *ohneClaude, *fallen, *kiRegeln),
		AssistentFile:    filepath.Join(h.Dir, "assistant.json"),
		MeldeAgenten: func(tab, titel, text string) {
			fmt.Fprintf(os.Stderr, "Benachrichtigung: %s | %s | Klick öffnet %s&tab=%s\n", titel, strings.ReplaceAll(text, "\n", " "), url, tab)
		},
	})

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	defer handler.EndAssistant()
	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		c, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		srv.Shutdown(c)
	}()
	go handler.RunZeitplan(ctx)
	go handler.RunFollow(ctx)
	go handler.RunBetween(ctx)
	go handler.RunUpkeep(ctx)
	ende := make(chan error, 1)
	go func() { ende <- server.Serve(srv, ln) }()
	if *kiRegeln {
		if err := setUpWithAI(p, token); err != nil {
			return err
		}
	}
	if *backupSort {
		if err := backupSortPrepare(t, p, token); err != nil {
			return err
		}
	}
	if *benutzt {
		if err := benutzen(p, token); err != nil {
			return err
		}
	}
	if *backupSort {
		if err := backupSortAfterwards(t); err != nil {
			return err
		}
	}
	if *altbestand {
		if err := oldStockGone(t, p, token, filepath.Join(h.Dir, "MAIL")); err != nil {
			return err
		}
	}
	if *gewachsen {
		if err := grownCorrect(t, p, token); err != nil {
			return err
		}
	}
	if *ordnerRegeln {
		if err := folderRules(t, p, token); err != nil {
			return err
		}
	}
	if *agent {
		if err := agentAnlegen(p, token); err != nil {
			return err
		}
	}
	if *abgleich && !*leer {
		if err := tidyUp(t, p, token, filepath.Join(h.Dir, "MAIL")); err != nil {
			return err
		}
	}

	fmt.Fprintln(os.Stderr, "Datenordner:", h.Dir, "(bleibt nach dem Beenden liegen)")
	if *leer {
		leerHinweis()
		fmt.Println("Demo läuft:", url)
		return demoEnde(<-ende)
	}
	if *late {
		go addLate(ctx, t, suche)
	}
	fmt.Fprintln(os.Stderr, "Konten: info@beispiel.de, privat@beispiel.de (Passwort", imaptest.Password+"); Tresor-Master-Passwort:", master)
	fmt.Fprintln(os.Stderr, "Zum Hinzufügen:", newAccount, "(Passwort", imaptest.Password+"), der Server findet sich von selbst. Wer dort die Absender prüft, steht nach dem zweiten Lauf fest, wenn mehr Mails da sind")
	fmt.Fprintln(os.Stderr, "Ordner für die zweite Kopie, zum Beispiel:", filepath.Join(h.Dir, "Zweite Kopie"))
	if !*benutzt {
		fmt.Fprintln(os.Stderr, "Neue Absender ohne Bestätigung legt der zweite Lauf beiseite: der erste lernt, wen man kennt")
	}
	fmt.Fprintln(os.Stderr, "Abmeldungen vom Newsletter kommen hier an:", absenderURL)
	fmt.Fprintln(os.Stderr, "Beenden mit Strg+C.")
	fmt.Println("Demo läuft:", url)
	return demoEnde(<-ende)
}

func demoEnde(err error) error {
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// datenordner: neu unter %TEMP% oder --dir. Ein vorhandener Ordner muss leer sein oder von einer frueheren Demo
// stammen (Marke), damit --dir nie einen echten Datenordner ueberschreibt.
func datenordner(dir string) (string, error) {
	if dir == "" {
		d, err := os.MkdirTemp("", "mt-demo-")
		if err != nil {
			return "", err
		}
		dir = d
	} else {
		abs, err := filepath.Abs(dir)
		if err != nil {
			return "", err
		}
		dir = abs
		eintraege, err := os.ReadDir(dir)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		if len(eintraege) > 0 {
			if _, err := os.Stat(filepath.Join(dir, marke)); err != nil {
				return "", fmt.Errorf("%s ist nicht leer und stammt nicht von einer Demo (keine Datei %s)", dir, marke)
			}
		}
	}
	if err := os.MkdirAll(filepath.Join(dir, "MAIL"), 0o755); err != nil {
		return "", err
	}
	return dir, os.WriteFile(filepath.Join(dir, marke), []byte("Datenordner von go run ./cmd/demo\n"), 0o644)
}

// ohneTest: imaptest.T ohne Test. Fatal beendet das Programm, Cleanup laeuft beim Beenden.
type ohneTest struct{ cleanups []func() }

func (*ohneTest) Helper() {}

func (*ohneTest) Fatal(args ...any) {
	fmt.Fprintln(os.Stderr, append([]any{"Fehler im IMAP-Testserver:"}, args...)...)
	os.Exit(1)
}

func (o *ohneTest) Cleanup(f func()) { o.cleanups = append(o.cleanups, f) }

func (o *ohneTest) aufraeumen() {
	for i := len(o.cleanups) - 1; i >= 0; i-- {
		o.cleanups[i]()
	}
}

// --- Demo-Konten

type mail struct {
	tage          int // vor so vielen Tagen
	from, subject string
	text          string
	stern         bool
}

type demoKonto struct {
	user, label string
	ordner      map[string][]mail // Ordner (Pfade mit /) und ihre Mails; INBOX gibt es immer
	server      imaptest.Options  // what is special about the server (--geloescht)
}

var demoKonten = []demoKonto{
	{user: "info@beispiel.de", label: "Info", ordner: map[string][]mail{
		"INBOX": {
			{1, "REWE eBon <ebon@rewe.de>", "Dein REWE eBon vom 12.10.", "Danke für deinen Einkauf. Dein Bon liegt bei.", false},
			{2, "Epic Games <help@epicgames.com>", "Dein Beleg von Epic Games", "Vielen Dank für deinen Kauf.", false},
			{2, "Proxmox VE <root@pve.beispiel.de>", "vzdump backup status (pve.beispiel.de): backup successful", "Die Sicherung ist fertig.", false},
			{3, "Karla Sommer <notifications@github.com>", "Re: [werkstatt/kursplan] Druckansicht (PR #41)", "Sieht gut aus.", false},
			{3, "Bosch Hausgeräte <info@bosch-home.com>", "Jetzt -20 % im Shop", "Nur diese Woche: 20 % auf alles.", false},
			// Not advertising, though the rule for the sender says so: for „Falscher Ordner“
			{1, "Bosch Hausgeräte <info@bosch-home.com>", "Ihr Ersatzteil ist unterwegs", "Der Türgriff kommt am Donnerstag.", false},
			{2, "Bosch Hausgeräte <info@bosch-home.com>", "Ihr Ersatzteil: Liefertermin geändert", "Der Türgriff kommt erst am Freitag.", false},
			{4, "Karla Sommer über LinkedIn <invitations@linkedin.com>", "Karla hat Ihre Einladung angenommen", "Sie sind jetzt vernetzt.", true},
			{5, "Anna Berger <anna.berger@example.org>", "Anfrage: Workshop im November", "Hallo, hätten Sie im November Zeit für einen Workshop?\n\nViele Grüße\nAnna Berger", false},
			// Spam and fraud stay in the inbox until the rule group is switched on („Regeln“)
			{1, "PayPal Service <service@konto-pruefung.example>", "Ihr Konto wurde eingeschränkt", "Bitte bestätigen Sie Ihre Daten.", false},
			{2, "Casino Royal <bonus@casino-royal.example>", "Nur heute: 200 Freispiele", "Jetzt einlösen.", false},
			// A frequent sender without a rule: the overview shows it under „Braucht dich“
			{2, "Töpferhof Lindenau <kurse@toepferhof-lindenau.example>", "Brenntermin am Freitag", "Der Ofen ist am Freitag voll belegt.", false},
			{6, "Töpferhof Lindenau <kurse@toepferhof-lindenau.example>", "Neue Glasuren sind da", "Drei neue Farben stehen im Regal.", false},
			{9, "Töpferhof Lindenau <kurse@toepferhof-lindenau.example>", "Kurs am Samstag: noch zwei Plätze", "Wer möchte noch mitmachen?", false},
			{13, "Töpferhof Lindenau <kurse@toepferhof-lindenau.example>", "Ihre Schalen sind gebrannt", "Abholung ab Dienstag.", false},
			{17, "Töpferhof Lindenau <kurse@toepferhof-lindenau.example>", "Werkstatt am Montag geschlossen", "Ab Dienstag sind wir wieder da.", false},
			{22, "Töpferhof Lindenau <kurse@toepferhof-lindenau.example>", "Tonbestellung im Herbst", "Bitte bis Monatsende melden.", false},
			{28, "Töpferhof Lindenau <kurse@toepferhof-lindenau.example>", "Termine der offenen Werkstatt", "Jeden zweiten Donnerstag ab 18 Uhr.", false},
		},
		"Archiv": {
			{40, "Steuerbüro Hansen <kanzlei@example.org>", "Unterlagen für die Steuererklärung", "Bitte schicken Sie uns die Belege bis Ende des Monats.", false},
			{60, "Anna Berger <anna.berger@example.org>", "Angebot Workshop Frühjahr", "Anbei unser Angebot.", false},
		},
		// Older than a year: a backup that deletes after 12 months takes them off the server, to be restored from the backup
		"Rechnungen": {
			{420, "Werkstattbedarf Kühn <rechnung@werkstatt-kuehn.example>", "Rechnung 2207: Drehscheibe", "Vielen Dank für Ihren Einkauf. Die Rechnung zur Drehscheibe.", false},
			{510, "Stadtwerke Lindenau <service@stadtwerke-lindenau.example>", "Ihre Jahresabrechnung Strom", "Ihre Jahresabrechnung: 742 Euro, Guthaben 38 Euro.", false},
			{640, "Werkstattbedarf Kühn <rechnung@werkstatt-kuehn.example>", "Rechnung 1984: Brennofen", "Die Rechnung zum Brennofen, Garantie 5 Jahre.", false},
			{800, "Druckerei Sommer <buero@druckerei-sommer.example>", "Rechnung Flyer Kursprogramm", "500 Flyer, wie besprochen.", false},
		},
		"Gesendet": {
			{5, "Info <info@beispiel.de>", "Re: Anfrage: Workshop im November", "Gern, der 14.11. würde passen.", false},
		},
	}},
	{user: "privat@beispiel.de", label: "Privat", ordner: map[string][]mail{
		"INBOX": {
			{1, "Lisa <lisa@example.org>", "Fotos vom Wochenende", "Hier sind die Fotos vom Ausflug!", false},
			{2, "Scribe Team <hello@scribehow.com>", "Documentation that writes itself is here.", "Try our new feature.", false},
			{3, "Google Search Console Team <sc-noreply@google.com>", "Traffic der Google-Suche für beispiel.de überwachen", "Ihre Website in der Google-Suche.", false},
			{4, "Mail Delivery System <MAILER-DAEMON@mail.beispiel.de>", "Undelivered Mail Returned to Sender", "This is the mail system. Your message could not be delivered.", false},
			// The frequent sender of the other account writes here, too, and there is a folder by nearly the same name: the draft asks about it
			{4, "Töpferhof Lindenau <kurse@toepferhof-lindenau.example>", "Brenntermin verschoben auf Samstag", "Der Ofen ist erst am Samstag frei.", false},
			{11, "Töpferhof Lindenau <kurse@toepferhof-lindenau.example>", "Dein Platz im Kurs am Mittwoch", "Wir freuen uns auf dich.", false},
			{20, "Töpferhof Lindenau <kurse@toepferhof-lindenau.example>", "Glasur nachbestellt", "Das Blau ist nächste Woche wieder da.", false},
		},
		"Töpferhof": {
			{130, "Töpferhof Lindenau <kurse@toepferhof-lindenau.example>", "Anmeldung zum Drehkurs", "Du bist dabei, wir beginnen um 18 Uhr.", false},
			{160, "Töpferhof Lindenau <kurse@toepferhof-lindenau.example>", "Kursprogramm im Sommer", "Drehen, Glasieren, Brennen.", false},
		},
		"Familie": {
			{20, "Oma <oma@example.org>", "Wie geht es dir?", "Kommst du am Sonntag zum Kaffee?", false},
		},
		"Reisen": {
			{90, "Bahn Reiseservice <buchung@example.org>", "Ihre Reiseverbindung nach Hamburg", "Hin- und Rückfahrt, 2 Personen.", false},
		},
		"Gesendet": { // without a sent mail nobody is known, and nothing is set aside
			{12, "Privat <privat@beispiel.de>", "Re: Wie geht es dir?", "Gut, ich bringe Kuchen mit!", false},
		},
	}},
}

// demoDNS has the keys for demoChecked. Mail-Tools asks nobody else in the demo.
var demoDNS = sendertest.New()

// demoChecked: mails to the second account, whose provider notes nothing about senders, so that Mail-Tools checks the signatures
// itself. All senders are new. signer: whose signature a mail carries; disturbed: the DNS does not tell the key. The first
// run learns whom the owner knows, the second one sets the two aside that are new and not signed by their own domain.
var demoChecked = []struct {
	signer    string
	disturbed bool
	mail
}{
	{"stadtbuecherei-lindenau.example", false, mail{1, "Stadtbücherei Lindenau <ausleihe@stadtbuecherei-lindenau.example>", "Ihre Vormerkung liegt bereit", "Sie können das Buch bis Samstag abholen.", false}},
	{"turnverein-lindenau.example", false, mail{1, "Turnverein Lindenau <halle@turnverein-lindenau.example>", "Halle am Donnerstag geschlossen", "Das Training fällt aus.", false}},
	{"zahnarzt-weber.example", false, mail{2, "Praxis Weber <termin@zahnarzt-weber.example>", "Ihr Termin am Montag um 9 Uhr", "Bitte bringen Sie Ihre Karte mit.", false}},
	{"fahrrad-kruse.example", false, mail{2, "Fahrrad Kruse <werkstatt@fahrrad-kruse.example>", "Ihr Rad ist fertig", "Neue Bremsen und eine neue Kette.", false}},
	{"gartenfreunde-sued.example", false, mail{3, "Gartenfreunde Süd <vorstand@gartenfreunde-sued.example>", "Arbeitseinsatz am Samstag", "Treffpunkt ist um 10 Uhr am Tor.", false}},
	{"musikschule-lindenau.example", false, mail{4, "Musikschule Lindenau <buero@musikschule-lindenau.example>", "Vorspiel im Januar", "Die Probe ist am Abend davor.", false}},
	{"kino-am-markt.example", false, mail{5, "Kino am Markt <karten@kino-am-markt.example>", "Ihre Karten für Freitag", "Reihe 7, Plätze 4 und 5.", false}},
	{"schreinerei-holm.example", false, mail{6, "Schreinerei Holm <post@schreinerei-holm.example>", "Ihr Regal: Maße bestätigt", "Wir liefern in drei Wochen.", false}},
	{"kita-regenbogen.example", true, mail{0, "Kita Regenbogen <leitung@kita-regenbogen.example>", "Elternabend am Mittwoch", "Beginn ist um 19 Uhr.", false}},
	{"", false, mail{0, "Paketdienst Nord <info@paketdienst-nord.example>", "Ihr Paket wartet: 2,99 Euro offen", "Bitte zahlen Sie die Gebühr heute noch.", false}},
	{"versand-7.example", false, mail{1, "Umfrage Zentrum <team@umfrage-zentrum.example>", "Ihre Meinung ist 50 Euro wert", "Nur fünf Fragen.", false}},
	{"", false, mail{45, "Chor Lindenau <chor@chor-lindenau.example>", "Noten für das Sommerkonzert", "Die Noten liegen im Probenraum.", false}},
}

// demoNoted (--vermerke): the provider of the second account does note what it finds, in a way Mail-Tools has to learn first
var demoNoted bool

// demoOlder: earlier mails of the senders of demoChecked, so that there are enough to tell whether the provider notes anything
var demoOlder = []mail{
	{40, "", "Öffnungszeiten im Herbst", "Ab Montag gelten die neuen Zeiten.", false},
	{120, "", "Danke für Ihren Besuch", "Bis zum nächsten Mal.", false},
}

// demoOld: old mails to the second account, in its folder „Haus“. Their senders are checked in the background after the first backup.
// The word „Solarthermie“ stands only in the PDF; the search finds it once the sender is confirmed and the index was updated again.
var demoOld = []pdfMail{
	{name: "Angebot Solarthermie.pdf", mail: mail{70, "Heizungsbau Petersen <buero@heizungsbau-petersen.example>", "Ihr Angebot vom Herbst", "Guten Tag,\n\nanbei unser Angebot für Ihr Dach.\n\nHeizungsbau Petersen", false},
		pdf: filetest.PDF("Heizungsbau Petersen\n\nAngebot: Solarthermie mit 12 m² Kollektoren\nGesamtpreis: 9.400 Euro")},
}

// alteMails: n old mails, each from a domain of its own (--alte), newer than the one in demoOld, so that this one comes last
func alteMails(n int) []pdfMail {
	out := make([]pdfMail, n)
	for i := range out {
		out[i].mail = mail{20 + i*49/n, fmt.Sprintf("Verein %d <post@verein-%d.example>", i+1, i+1), fmt.Sprintf("Rundbrief von Verein %d", i+1), "Neues aus dem Verein.", false}
	}
	return out
}

// rohGeprueft: a mail as the provider of the second account delivers it, with its note only if demoNoted
func rohGeprueft(n int, account, signer string, m pdfMail) string {
	return zugestellt(demoHostSilent, demoNoted, n, account, signer, m)
}

// vieleMails: n mails of a few senders, most of them with a rule (--mails)
func vieleMails(n int) []mail {
	arten := []mail{
		{from: "REWE eBon <ebon@rewe.de>", subject: "Dein REWE eBon Nr. %d"},
		{from: "Epic Games <help@epicgames.com>", subject: "Dein Beleg %d von Epic Games"},
		{from: "Proxmox VE <root@pve.beispiel.de>", subject: "vzdump backup status, Meldung %d: backup successful"},
		{from: "Bosch Hausgeräte <info@bosch-home.com>", subject: "Jetzt -20 %% im Shop, Ausgabe %d"},
		{from: "Karla Sommer über LinkedIn <invitations@linkedin.com>", subject: "Einladung %d wurde angenommen"},
		{from: "Anna Berger <anna.berger@example.org>", subject: "Rückfrage %d zum Workshop"},
	}
	out := make([]mail, n)
	for i := range out {
		m := arten[i%len(arten)]
		m.tage, m.subject, m.text = 1+i%60, fmt.Sprintf(m.subject, i+1), "Beispieltext."
		out[i] = m
	}
	return out
}

// demoHosts: the test servers run on 127.0.0.1; for the confirmation notes in the sample mails (pdfMail.confirmed)
// the search takes the first account for one at Netcup, and the second for one at a provider that notes nothing (demoChecked).
func demoHosts() (map[string]string, error) {
	return map[string]string{accounts.DeriveName(demoKonten[0].user): demoHost, accounts.DeriveName(demoKonten[1].user): demoHostSilent}, nil
}

const (
	demoHost       = "mx1.netcup.net"
	demoHostSilent = "mail.anbieter.example"

	demoOldFrom  = 1_000_000 // number of the first mail in demoOld, so that the others keep theirs with --alte
	demoSpamFrom = 2_000_000 // of the first one in demoSpam
)

// pdfMail: a mail to the first account with a PDF attachment (or, in Gesendet, from it)
type pdfMail struct {
	folder, to string // to: default the account
	confirmed  bool   // with the mail provider's note that the sender's domain is genuine
	name       string
	pdf        []byte
	more       []demoFile
	mail
}

// demoFile: a further attachment, one the browser shows or one it downloads
type demoFile struct {
	name string
	data []byte
}

// demoPlan: a picture to open, the boiler room from above: walls, tank, heat pump and the pipe between them
func demoPlan() []byte {
	img := image.NewRGBA(image.Rect(0, 0, 640, 420))
	for _, p := range []struct {
		r image.Rectangle
		c color.RGBA
	}{
		{img.Bounds(), color.RGBA{245, 243, 238, 255}}, {image.Rect(40, 40, 600, 380), color.RGBA{70, 80, 90, 255}}, {image.Rect(52, 52, 588, 368), color.RGBA{255, 255, 255, 255}},
		{image.Rect(240, 190, 400, 202), color.RGBA{190, 90, 60, 255}}, {image.Rect(90, 100, 250, 300), color.RGBA{160, 190, 200, 255}}, {image.Rect(390, 130, 530, 270), color.RGBA{60, 130, 120, 255}},
	} {
		draw.Draw(img, p.r, image.NewUniform(p.c), image.Point{}, draw.Src)
	}
	var b bytes.Buffer
	png.Encode(&b, img) // into memory, it cannot fail
	return b.Bytes()
}

// The word „Wärmepumpe“ stands in none of these mails, only in the PDFs: the search finds it in the first three. „Stellfläche“ stands in
// a Word file, „Badezimmer“ in a table, „Ölleitung“ in a scan and „Typenschild“ in a photo. Of the ZIP of a stranger only the name counts.
var demoPDFs = []pdfMail{
	{folder: "INBOX", confirmed: true, name: "Angebot 4711.pdf", mail: mail{1, "Haustechnik Lorenz <buero@lorenz-haustechnik.example>", "Ihr Angebot 4711", "Guten Tag,\n\nanbei wie besprochen unser Angebot.\n\nMit freundlichen Grüßen\nHaustechnik Lorenz", false},
		pdf: filetest.PDF("Haustechnik Lorenz\n\nAngebot 4711\n\nLuft-Wasser-Wärmepumpe LW 12, Montage und Inbetriebnahme\nGesamtpreis: 18.900 Euro", "Seite 2\n\nDie Förderung für die Wärmepumpe beantragen Sie bitte vor dem Auftrag."),
		more: []demoFile{{"Heizkeller.png", demoPlan()}, {"Positionen.csv", []byte("Position;Euro\r\nLW 12;14200\r\nMontage;4700\r\n")},
			{"Montageplan_Außengerät.docx", filetest.Word("Montageplan\nStellfläche: 1,20 m x 0,80 m, Beton, 40 cm Abstand zur Wand\nMontage am 14. und 15. Oktober")}}},
	{folder: "Gesendet", to: "Anna Berger <anna.berger@example.org>", name: "Fragen.pdf", mail: mail{4, "Info <info@beispiel.de>", "Fragen zum Haus", "Hallo Anna, meine Fragen im Anhang.", false},
		pdf: filetest.PDF("Fragen zum Haus\n\n1. Passt eine Wärmepumpe zu den alten Heizkörpern?\n2. Wohin mit dem Öltank?")},
	{folder: "INBOX", name: "Antworten.pdf", mail: mail{3, "Anna Berger <anna.berger@example.org>", "Re: Fragen zum Haus", "Antworten im Anhang. Viele Grüße, Anna", false},
		pdf: filetest.PDF("Antworten\n\nZu 1: Ja, die Wärmepumpe reicht, wenn zwei Heizkörper größer werden."),
		more: []demoFile{
			{"Heizkörperliste_2026.xlsx", filetest.Excel("Heizkörper", "Raum\tLeistung in Watt\nKüche\t900\nBadezimmer\t650\nWerkstatt\t1800")},
			{"IMG_2041.jpg", filetest.JPEG(filetest.Page("Typenschild Heizkessel\nBaujahr 1994\nNennleistung 22 kW"))}}},
	{folder: "INBOX", name: "Bonus.pdf", mail: mail{2, "Energie-Bonus <kontakt@energie-bonus.example>", "Ihre Unterlagen liegen bereit", "Bitte öffnen Sie den Anhang.", false},
		pdf:  filetest.PDF("Bonus für Ihre Wärmepumpe: jetzt Konto bestätigen!"),
		more: []demoFile{{"Kontoformular.zip", filetest.Zip("Formular.txt", "Geheimzahl hier eintragen")}}},
	{folder: "Spam", confirmed: true, name: "Gewinn.pdf", mail: mail{2, "Gewinnspiel <info@gewinn.example>", "Sie haben gewonnen", "Details im Anhang.", false},
		pdf: filetest.PDF("Sie haben eine Wärmepumpe gewonnen!")},
	{folder: "INBOX", confirmed: true, name: "Datenblatt.pdf", mail: mail{1, "Haustechnik Lorenz <buero@lorenz-haustechnik.example>", "Datenblatt", "Das Datenblatt im Anhang.", false},
		pdf: []byte("%PDF-1.4\nbeschädigte Datei")},
	{folder: "INBOX", confirmed: true, name: "Lageplan.pdf", mail: mail{1, "Haustechnik Lorenz <buero@lorenz-haustechnik.example>", "Lageplan", "Der Lageplan als Scan.", false},
		pdf: filetest.ScannedPDF("Lageplan Hof und Garten\nDie alte Ölleitung liegt 60 cm tief\nneben der Garage")},
}

// demoBankHTML: a forged mail that looks genuine until one opens it, with a remote image the preview leaves out
const demoBankHTML = `<div style="max-width:520px;margin:0 auto;font-family:Arial,sans-serif">
<div style="background:#1f4e79;color:#fff;padding:16px 20px;font-size:20px;font-weight:bold">Bank Lindenau</div>
<div style="border:1px solid #d5dbe1;padding:20px">
<p>Sehr geehrter Kunde,</p>
<p>in Ihrem Postfach liegt eine neue Nachricht. Bitte melden Sie sich innerhalb von 24 Stunden an, sonst wird Ihr Zugang gesperrt.</p>
<p><a href="https://bank-lindenau.anmeldung-24.example/" style="display:inline-block;background:#c0392b;color:#fff;padding:10px 18px;text-decoration:none">Jetzt anmelden</a></p>
<p>Ihre Bank Lindenau</p>
<img src="https://anmeldung-24.example/z.png" width="1" height="1" alt="">
</div></div>`

// demoNeu: new senders whose origin the mail provider does not confirm, with its results. A run sets them aside
// from the second time on: the first backup tells whom the owner knows. The last one stays, the owner has written to Anna.
var demoNeu = []struct {
	results string
	mail
}{
	{"dkim=none; spf=pass smtp.mailfrom=kasse@museum-lindenau.example", mail{0, "Museum Lindenau <kasse@museum-lindenau.example>", "Ihre Anfrage zur Ausstellung", "Guten Tag,\n\ngern zeigen wir Ihre Schalen im Frühjahr. Wann passt Ihnen ein Gespräch?\n\nMuseum Lindenau", false}},
	{"dkim=none; spf=pass smtp.mailfrom=team@dachprofi-direkt.example", mail{0, "Dachprofi Direkt <team@dachprofi-direkt.example>", "Ihr Dach, unser Preis", "Nur noch wenige Plätze in Ihrer Region.", false}},
	{"dkim=none; spf=pass smtp.mailfrom=team@dachprofi-direkt.example", mail{1, "Dachprofi Direkt <team@dachprofi-direkt.example>", "Haben Sie es gesehen?", "Wir haben Ihnen gestern geschrieben.", false}},
	{"dkim=pass header.d=versand-7.example; spf=pass smtp.mailfrom=x@versand-7.example", mail{1, "Hörgeräte Studie <studie@hoeren-heute.example>", "Testpersonen in Ihrer Nähe", "Machen Sie mit.", false}},
	{"dkim=none; spf=fail (sender IP is 192.0.2.99) smtp.mailfrom=service@bank-lindenau.example", mail{0, "Bank Lindenau <service@bank-lindenau.example>", "Neue Nachricht in Ihrem Postfach", demoBankHTML, false}},
	{"dkim=none; spf=pass smtp.mailfrom=anna.berger@example.org", mail{0, "Anna Berger <anna.berger@example.org>", "Glasur für den Brennofen", "Hallo, welche Glasur nehmt ihr gerade?\n\nAnna", false}},
}

// signedMail: with the results of the mail provider
type signedMail struct {
	results, header string // header: further lines
	mail
}

// demoSigns: mails that only several signs together tell apart (rules/common/96-spam-inhalt.json, group „Spam und Betrug“): a fake invoice
// and a genuine one that differs from it only in its confirmed sender, an unsigned one of somebody known, a newsletter about invoices,
// a warning in a foreign name, advertising with a link to a domain with Cyrillic letters and a Greek mail with a Greek one. The two fakes and
// the advertising go to the spam.
var demoSigns = []signedMail{
	{"dkim=none; spf=pass smtp.mailfrom=no-reply@strandhotel-duene.example", "", mail{0, "Baumann Elektrotechnik <no-reply@strandhotel-duene.example>", "Rechnung 2026-4471", "Sehr geehrte Damen und Herren,\n\nanbei erhalten Sie unsere Rechnung mit der Bitte um Ausgleich.\n\nBaumann Elektrotechnik GmbH", false}},
	{"dkim=pass header.d=belegversand.example; spf=pass smtp.mailfrom=no-reply@belegversand.example", "", mail{0, "Steuerkanzlei Falk <no-reply@belegversand.example>", "Rechnung 2026-0193", "Sehr geehrte Damen und Herren,\n\nanbei erhalten Sie unsere Rechnung mit der Bitte um Ausgleich.\n\nSteuerkanzlei Falk", false}},
	{"dkim=none; spf=pass smtp.mailfrom=buero@druckerei-sommer.example", "", mail{0, "Druckerei Sommer <buero@druckerei-sommer.example>", "Rechnung Einladungskarten", "Hallo, die Karten sind fertig, die Rechnung hängt an.\n\nDruckerei Sommer", false}},
	{"dkim=none; spf=pass smtp.mailfrom=no-reply@post-verteiler.example", "\r\nList-Unsubscribe: <mailto:ab@post-verteiler.example>", mail{0, "Handwerk heute <no-reply@post-verteiler.example>", "Rechnung schreiben leicht gemacht", "Fünf Tipps für Selbstständige.", false}},
	{"dkim=none; spf=pass smtp.mailfrom=support@grosshandel-west.example", "", mail{0, "Cloud-Speicher <support@grosshandel-west.example>", "Ihre 50 GB sind zu 99 % voll und werden bald gesperrt", "Bestätigen Sie Ihre Zahlungsdaten, sonst werden Ihre Fotos gelöscht.", false}},
	{"dkim=none; spf=pass smtp.mailfrom=kontakt@baum-laden.example", "", mail{0, "Schuhhaus Aktuell <kontakt@baum-laden.example>", "Wärme genau dort, wo Sie sie brauchen", "Komfort das ganze Jahr über, nur heute zum halben Preis.\n\nhttps://пример.baum-laden.example/angebot", false}},
	{"dkim=none; spf=pass smtp.mailfrom=info@keramik-athen.example", "", mail{0, "Keramik Athen <info@keramik-athen.example>", "Workshop", "Αγαπητή Mira,\n\nτο πρόγραμμα του εργαστηρίου είναι εδώ:\nhttps://κεραμική.example/programm\n\nΜε εκτίμηση\nΕλένη", false}},
}

// demoKnown: mails the spam rules match by a name or a few words. After the first backup two of them stay, because the owner knows the senders:
// the parcel shop at the domain of a firm whose invoices are filed, and Anna. The same parcel shop with a failed check and a stranger with the
// same name still go to the spam.
var demoKnown = []signedMail{
	{"dkim=pass header.d=werkstatt-kuehn.example; spf=pass smtp.mailfrom=laden@werkstatt-kuehn.example", "", mail{0, "DHL Paketshop Kühn <laden@werkstatt-kuehn.example>", "Dein Paket liegt bei uns", "Hallo, dein Paket ist da. Wir haben bis 18 Uhr offen.\n\nWerkstattbedarf Kühn mit DHL Paketshop", false}},
	{"dkim=none; spf=pass smtp.mailfrom=anna.berger@example.org", "", mail{0, "Anna Berger <anna.berger@example.org>", "Das Haus meines Onkels", "Hallo Mira,\n\ndurch die Erbschaft gehört das Haus jetzt mir. Behandle das bitte noch streng vertraulich.\n\nAnna", false}},
	{"dkim=none; spf=fail (sender IP is 192.0.2.99) smtp.mailfrom=laden@werkstatt-kuehn.example", "", mail{0, "DHL Paketshop Kühn <laden@werkstatt-kuehn.example>", "Zollgebühr offen", "Bitte zahlen Sie 2,99 Euro.", false}},
	{"dkim=pass header.d=zustell-west.example; spf=pass smtp.mailfrom=info@zustell-west.example", "", mail{0, "DHL Paketshop <info@zustell-west.example>", "Ihr Paket wartet", "Bitte bestätigen Sie Ihre Adresse.", false}},
}

// demoSpam: what the provider has put into spam, and what lies in the trash. Genuine are Anna, the workshop supplier and the storage at home,
// which nobody can confirm. A fake invoice, mails that forge Anna, the owner or their domain and one that is not confirmed stay where they are;
// in the trash also what was read.
var demoSpam = []struct {
	folder, results string
	seen            bool
	mail
}{
	{"Spam", "dkim=pass header.d=example.org; spf=pass smtp.mailfrom=anna.berger@example.org", false, mail{1, "Anna Berger <anna.berger@example.org>", "Schlüssel für die Werkstatt", "Hallo Mira,\n\nich lege dir den Schlüssel am Freitag in den Briefkasten.\n\nAnna", false}},
	{"Spam", "dkim=pass header.d=werkstatt-kuehn.example; spf=pass smtp.mailfrom=rechnung@werkstatt-kuehn.example", false, mail{2, "Werkstattbedarf Kühn <rechnung@werkstatt-kuehn.example>", "Ihre Bestellung liegt zur Abholung bereit", "Guten Tag,\n\nder Ton ist da. Wir haben bis 18 Uhr offen.\n\nWerkstattbedarf Kühn", false}},
	{"Spam", "dkim=pass header.d=werkstatt-kuehn.example; spf=pass smtp.mailfrom=rechnung@werkstatt-kuehn.example", false, mail{4, "Werkstattbedarf Kühn <rechnung@werkstatt-kuehn.example>", "Lieferverzug beim weißen Ton", "Guten Tag,\n\nder weiße Ton kommt erst nächste Woche.\n\nWerkstattbedarf Kühn", false}},
	{"Spam", "dkim=none; spf=none smtp.mailfrom=nas@speicher.fritz.box", false, mail{1, "Speicher zu Hause <nas@speicher.fritz.box>", "Festplatte 2 meldet Fehler", "Die Festplatte in Schacht 2 meldet Lesefehler. Bitte tauschen.", false}},
	{"Spam", "dkim=none; spf=pass smtp.mailfrom=forderung@inkasso-nord.example", false, mail{1, "Inkasso Nord <forderung@inkasso-nord.example>", "Letzte Mahnung: Rechnung 88213", "Bitte überweisen Sie 249,90 Euro noch heute auf das Konto im Anhang.", false}},
	{"Spam", "dkim=none; spf=fail (sender IP is 192.0.2.99) smtp.mailfrom=chef@beispiel.de", false, mail{2, "Geschäftsführung <chef@beispiel.de>", "Dringend: Überweisung heute noch", "Bitte überweise heute 4.800 Euro an unseren neuen Lieferanten. Ich bin in einer Besprechung.", false}},
	{"Spam", "dkim=none; spf=fail (sender IP is 192.0.2.99) smtp.mailfrom=info@beispiel.de", false, mail{3, "Info <info@beispiel.de>", "Ich habe Zugriff auf dein Gerät", "Zahle in Bitcoin, sonst veröffentliche ich alles.", false}},
	{"Spam", "dkim=none; spf=fail (sender IP is 192.0.2.99) smtp.mailfrom=anna.berger@example.org", false, mail{3, "Anna Berger <anna.berger@example.org>", "Neue Bankverbindung", "Hallo, bitte überweise ab jetzt auf mein neues Konto.\n\nAnna", false}},
	{"Spam", "dkim=none; spf=pass smtp.mailfrom=service@stadtwerke-lindenau.example", false, mail{5, "Stadtwerke Lindenau <service@stadtwerke-lindenau.example>", "Bitte Zählerstand ablesen", "Bitte melden Sie uns Ihren Zählerstand bis Monatsende.", false}},
	{"Papierkorb", "dkim=pass header.d=example.org; spf=pass smtp.mailfrom=anna.berger@example.org", false, mail{2, "Anna Berger <anna.berger@example.org>", "Workshop: neuer Beginn 17 Uhr", "Hallo Mira,\n\nwir fangen eine Stunde früher an. Passt das?\n\nAnna", false}},
	{"Papierkorb", "dkim=pass header.d=werkstatt-kuehn.example; spf=pass smtp.mailfrom=rechnung@werkstatt-kuehn.example", true, mail{6, "Werkstattbedarf Kühn <rechnung@werkstatt-kuehn.example>", "Katalog Herbst", "Unser neuer Katalog ist da.", false}},
	{"Papierkorb", "dkim=pass header.d=reisewelt.example; spf=pass smtp.mailfrom=angebote@reisewelt.example", false, mail{4, "Reisewelt <angebote@reisewelt.example>", "Last Minute ans Meer", "Nur noch wenige Plätze.", false}},
}

// rohNeu: with the lines of the mail provider on top
func rohNeu(n int, account, results string, m mail) string {
	a, _ := netmail.ParseAddress(m.from)
	datum := time.Now().AddDate(0, 0, -m.tage).Format(time.RFC1123Z)
	return fmt.Sprintf("Return-Path: <%s>\r\nReceived: from out.example (out.example [192.0.2.99]) by %s (Postfix) with ESMTPS id D%d; %s\r\n"+
		"Authentication-Results: mx1; %s\r\n", a.Address, demoHost, n, datum, results) + roh(n, account, m)
}

// demoSignIn: codes and links to sign in, by how long ago they arrived. The first one is over five minutes after the start, the second is; the
// first link waits for the rest of its day, the second does not any more. The next four are the same with account services, and the four after
// them with senders that also advertise. Of these there are also a discount, which goes to the newsletters at once, and a security notice, which stays for good. The last mail only
// tells of a sign-in, so nothing waits.
var demoSignIn = []struct {
	arrived time.Duration
	mail
}{
	{10 * time.Minute, mail{0, "PayPal <service@paypal.de>", "Verifizierungscode zum Zurücksetzen des PayPal-Passworts", "Ihr Code lautet 482 913. Er gilt 15 Minuten.", false}},
	{40 * time.Minute, mail{0, "Trading 212 <no-reply@info.trading212.com>", "Your verification code", "Your code is 730 164.", false}},
	{3 * time.Hour, mail{0, "netcup <mail@netcup.de>", "Anforderung Passwort CCP", "Über diesen Link vergeben Sie ein neues Passwort: https://www.netcup.de/passwort", false}},
	{26 * time.Hour, mail{1, "Epic Games <help@acct.epicgames.com>", "Epic Games - Email Verification", "Confirm your address: https://www.epicgames.com/verify", false}},
	{2 * time.Minute, mail{0, "ChatGPT <noreply@tm.openai.com>", "Dein ChatGPT-Code lautet 615 204", "Gib diesen Code ein, um dich anzumelden.", false}},
	{50 * time.Minute, mail{0, "Google <no-reply@accounts.google.com>", "G-482913 ist dein Google-Bestätigungscode", "Gib den Code niemandem weiter.", false}},
	{5 * time.Hour, mail{0, "GitHub <noreply@github.com>", "[GitHub] Please verify your device", "Verify your device: https://github.com/sessions/verified-device", false}},
	{27 * time.Hour, mail{1, "Buhl <noreply@buhl.de>", "Bitte bestätigen Sie Ihre E-Mail-Adresse", "Über diesen Link bestätigen Sie Ihre Adresse: https://www.buhl.de/bestaetigen", false}},
	{3 * time.Minute, mail{0, "Kickstarter <no-reply@kickstarter.com>", "358 204 is your Kickstarter sign-in code", "Enter this code to sign in.", false}},
	{45 * time.Minute, mail{0, "Canva <no-reply@account.canva.com>", "Dein Anmelde-Code lautet 640 117", "Gib den Code ein, um dich anzumelden.", false}},
	{6 * time.Hour, mail{0, "IKEA <no.reply@ikea.com>", "Bitte bestätige deine E-Mail-Adresse", "Über diesen Link bestätigst du deine Adresse: https://www.ikea.com/bestaetigen", false}},
	{28 * time.Hour, mail{1, "Decathlon <noreply@services.decathlon.de>", "Aktiviere dein Decathlon-Konto", "Über diesen Link aktivierst du dein Konto: https://www.decathlon.de/aktivieren", false}},
	{4 * time.Minute, mail{0, "Duolingo <hello@duolingo.com>", "Dein Code für 40 % Rabatt auf Super Duolingo", "Löse den Code bis Sonntag ein.", false}},
	{30 * time.Hour, mail{1, "Disney+ <disneyplus@mail.disneyplus.com>", "Neues Login bei Disney+", "Ein neues Gerät hat sich bei deinem Konto angemeldet.", false}},
	{time.Minute, mail{0, "PayPal <service@paypal.de>", "Neue Anmeldung bei Ihrem PayPal-Konto", "Sie haben sich gerade angemeldet.", false}},
}

// demoDated: with --datum, mails whose date does not fit their delivery, for rules with "datedAhead" and "datedBack". The last one is genuine: it was
// held up on its way for nine days, which its lower Received line shows.
var demoWithDated bool

var demoDated = []struct {
	off  time.Duration // from the delivery, which is today
	held bool
	mail
}{
	{400 * 24 * time.Hour, false, mail{0, "Uhren Outlet <angebote@uhren-outlet.example>", "Luxusuhren ab 250 Euro", "Nur noch wenige Stück.", false}},
	{-60 * 24 * time.Hour, false, mail{0, "Zollstelle <info@paket-zollstelle.example>", "Offene Gebühren zu Ihrer Sendung", "Bitte zahlen Sie die Gebühren heute noch.", false}},
	{-9 * 24 * time.Hour, true, mail{0, "Gartenverein Sonnenhang <vorstand@sonnenhang.example>", "Einladung zum Hoffest", "Wer hilft beim Aufbau?", false}},
}

func rohDatiert(n int, account string, off time.Duration, held bool, m mail) string {
	a, _ := netmail.ParseAddress(m.from)
	now := time.Now()
	dated := now.Add(off).Format(time.RFC1123Z)
	raw := rohNeu(n, account, "dkim=none; spf=pass smtp.mailfrom="+a.Address, m)
	if held {
		raw = strings.Replace(raw, "Message-ID:", "Received: from pc.example (pc.example [192.0.2.98]) by out.example (Postfix) with ESMTPSA id H"+strconv.Itoa(n)+"; "+dated+"\r\nMessage-ID:", 1)
	}
	return strings.Replace(raw, "\r\nDate: "+now.Format(time.RFC1123Z), "\r\nDate: "+dated, 1)
}

// demoRead: notices nobody should overlook, half of them read already. Those are filed; the others wait until they are read. A locked account
// stays, read or not.
var demoRead = []struct {
	read bool
	mail
}{
	{true, mail{0, "Lichtblick Streaming <service@lichtblick-streaming.example>", "Dein Abo wurde gekündigt", "Dein Abo endet zum Monatsende.", false}},
	{false, mail{0, "Hosting Nordlicht <kundenservice@hosting-nordlicht.example>", "Bestätigung Ihrer Kündigung", "Wir bestätigen Ihre Kündigung. Ihr Vertrag endet zum 31. Januar.", false}},
	{true, mail{0, "Notizblock <sicherheit@notizblock.example>", "Dein Passwort wurde geändert", "Du warst das nicht? Dann melde dich bei uns.", false}},
	{false, mail{0, "Notizblock <sicherheit@notizblock.example>", "Neue Anmeldung bei deinem Notizblock-Konto", "Ein neues Gerät hat sich angemeldet.", false}},
	{true, mail{0, "Terminplaner <konto@terminplaner.example>", "Dein Konto wurde gesperrt", "Bitte melde dich bei uns.", false}},
}

func rohPDF(n int, account string, m pdfMail) string {
	to := account
	if m.to != "" {
		to = m.to
	}
	kopf, text, _ := strings.Cut(roh(n, to, m.mail), "Content-Type: ")
	if m.confirmed {
		kopf = bestaetigung(n, m.mail) + kopf
	}
	raw := kopf + "Content-Type: multipart/mixed; boundary=\"demo\"\r\n\r\n--demo\r\nContent-Type: " + text
	for _, f := range append([]demoFile{{m.name, m.pdf}}, m.more...) {
		raw += "--demo\r\nContent-Type: " + fileType(f.name) + "\r\nContent-Transfer-Encoding: base64\r\nContent-Disposition: attachment; " +
			"filename*=UTF-8''" + url.PathEscape(f.name) + "\r\n\r\n" + base64.StdEncoding.EncodeToString(f.data) + "\r\n"
	}
	return raw + "--demo--\r\n"
}

func fileType(name string) string {
	switch filepath.Ext(name) {
	case ".pdf":
		return "application/pdf"
	case ".jpg":
		return "image/jpeg"
	case ".png":
		return "image/png"
	case ".csv":
		return "text/csv"
	case ".zip":
		return "application/zip"
	case ".docx":
		return "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	case ".xlsx":
		return "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	}
	return "application/octet-stream"
}

// bestaetigung: the lines with which the mail provider says that the sender's domain is genuine
func bestaetigung(n int, m mail) string {
	a, _ := netmail.ParseAddress(m.from)
	d := domain(a.Address)
	datum := time.Now().AddDate(0, 0, -m.tage).Format(time.RFC1123Z)
	return fmt.Sprintf("Return-Path: <%s>\r\nReceived: from mail.%s (mail.%s [192.0.2.7]) by %s (Postfix) with ESMTPS id D%d; %s\r\n"+
		"Authentication-Results: mx1; dkim=pass header.d=%s; spf=pass (sender IP is 192.0.2.7) smtp.mailfrom=%s\r\n",
		a.Address, d, d, demoHost, n, datum, d, a.Address)
}

// demoOhneID: a mail to the first account without a Message-ID; a rule sorts it, but the log cannot name it afterwards.
var demoOhneID = mail{3, "Epic Games <help@epicgames.com>", "Dein Beleg über 0,00 Euro", "Vielen Dank für deinen kostenlosen Kauf.", false}

// demoReplyTo: a mail to the first account that wants its answers at another address, for the note beside a drafted reply
var demoReplyTo = mail{2, "Kulturhaus Lindenau <rundbrief@kulturhaus-lindenau.example>", "Offene Ateliers: Wer macht mit?", "Am 21. November öffnen die Ateliers.\n\nMeldet euch bis Monatsende, wenn ihr dabei sein wollt.", false}

var demoReplyAt = "Anmeldung <anmeldung@kulturhaus-lindenau.example>"

// kontenAnlegen: je Konto ein Testserver mit seinen Mails, accounts.json (die Ports aendern sich bei jedem Start)
// und der Tresor mit den Passwoertern.
func kontenAnlegen(t *ohneTest, store *accounts.Store, v *vault.Vault, sender string, twice, club bool) error {
	mode := "master"
	if v.HelloSign != nil { // --hello wartet
		mode = "hello"
	}
	if _, err := v.Init(mode); err != nil && !errors.Is(err, vault.ErrExists) { // there from an earlier demo with --dir
		return fmt.Errorf("Tresor: %w", err)
	}
	konten := map[string]any{}
	n := 0
	for _, k := range demoKonten {
		o := k.server
		o.User = k.user
		s := imaptest.Start(t, o)
		if firstServer == nil {
			firstServer = s
		} else if secondServer == nil {
			secondServer = s
		}
		for ordner, mails := range k.ordner {
			if ordner != "INBOX" {
				s.Create(t, ordner)
			}
			for _, m := range mails {
				n++
				var flags []imap.Flag
				if m.stern {
					flags = append(flags, imap.FlagFlagged)
				}
				s.AddAt(t, ordner, roh(n, k.user, m), time.Now().AddDate(0, 0, -m.tage), flags...) // arrived when it is dated, for rules by the age
			}
		}
		if k.user != demoKonten[0].user {
			s.Create(t, "Drafts") // found by its name
			for _, m := range demoChecked {
				n++
				s.Add(t, "INBOX", rohGeprueft(n, k.user, m.signer, pdfMail{mail: m.mail}))
				demoDNS.Disturb(m.signer, m.disturbed)
				for _, o := range demoOlder {
					if m.signer != "" {
						n++
						o.from = m.from
						s.Add(t, "INBOX", rohGeprueft(n, k.user, m.signer, pdfMail{mail: o}))
					}
				}
			}
			s.Create(t, houseFolder)
			for _, below := range houseFolders {
				s.Create(t, houseFolder+"/"+below)
			}
			for i, m := range demoOld {
				a, _ := netmail.ParseAddress(m.from)
				s.Add(t, houseFolder, rohGeprueft(demoOldFrom+i, k.user, domain(a.Address), m))
			}
		} else {
			s.CreateMarked(t, draftsFolder, imap.MailboxAttrDrafts)
			s.Create(t, "Spam")
			for _, m := range demoPDFs {
				n++
				s.Add(t, m.folder, rohPDF(n, k.user, m))
			}
			da := map[string]bool{"INBOX": true, "Spam": true}
			for _, l := range demoNewsletter {
				if !da[l.folder] {
					s.Create(t, l.folder)
					da[l.folder] = true
				}
				for _, r := range rohNewsletter(n+1, k.user, l, sender) {
					n++
					s.Add(t, l.folder, r)
				}
			}
			for _, m := range demoNeu {
				n++
				s.Add(t, "INBOX", rohNeu(n, k.user, m.results, m.mail))
			}
			for _, m := range slices.Concat(demoSigns, demoKnown) {
				n++
				s.Add(t, "INBOX", rohNeu(n, k.user, m.results+m.header, m.mail))
			}
			for _, m := range demoSignIn {
				n++
				a, _ := netmail.ParseAddress(m.from)
				s.AddAt(t, "INBOX", rohNeu(n, k.user, "dkim=pass header.d="+domain(a.Address)+"; spf=pass smtp.mailfrom="+a.Address, m.mail), time.Now().Add(-m.arrived))
			}
			if demoWithDated {
				for _, m := range demoDated {
					n++
					s.Add(t, "INBOX", rohDatiert(n, k.user, m.off, m.held, m.mail))
				}
			}
			for _, m := range demoRead {
				n++
				var flags []imap.Flag
				if m.read {
					flags = append(flags, imap.FlagSeen)
				}
				a, _ := netmail.ParseAddress(m.from)
				s.Add(t, "INBOX", rohNeu(n, k.user, "dkim=pass header.d="+domain(a.Address)+"; spf=pass smtp.mailfrom="+a.Address, m.mail), flags...)
			}
			s.Create(t, trashFolder)
			for i, m := range demoSpam {
				var flags []imap.Flag
				if m.seen {
					flags = append(flags, imap.FlagSeen)
				}
				s.Add(t, m.folder, rohNeu(demoSpamFrom+i, k.user, m.results, m.mail), flags...)
			}
			_, ohneID, _ := strings.Cut(roh(0, k.user, demoOhneID), "\r\n")
			s.Add(t, "INBOX", ohneID)
			n++
			s.Add(t, "INBOX", "Reply-To: "+demoReplyAt+"\r\n"+roh(n, k.user, demoReplyTo))
		}
		name := accounts.DeriveName(k.user)
		konten[name] = map[string]any{
			"label":  k.label,
			"method": accounts.SortServer,
			"imap":   map[string]any{"host": s.Host, "port": s.Port, "user": k.user},
			"sorter": map[string]any{"enabled": true, "sources": []string{"INBOX"}, "folderPaths": map[string]any{}},
			"backup": map[string]any{"enabled": true},
		}
		if err := v.Set(name, imaptest.Password); err != nil {
			return fmt.Errorf("Tresor: %w", err)
		}
	}
	if twice {
		name, konto, err := addTwice(t, v, filepath.Join(filepath.Dir(store.File), "MAIL"))
		if err != nil {
			return fmt.Errorf("--doppelt: %w", err)
		}
		konten[name] = konto
	}
	if club {
		name, konto, err := addBackedUp(t, v)
		if err != nil {
			return fmt.Errorf("--methoden: %w", err)
		}
		konten[name] = konto
	}
	b, err := json.MarshalIndent(konten, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(store.File, append(b, '\n'), 0o644)
}

// roh: the mail as text, or as HTML if its text starts with a tag
func roh(n int, to string, m mail) string {
	art := "plain"
	if strings.HasPrefix(m.text, "<") {
		art = "html"
	}
	datum := time.Now().AddDate(0, 0, -m.tage).Format(time.RFC1123Z)
	text := strings.ReplaceAll(m.text, "\n", "\r\n")
	from := m.from
	if a, err := netmail.ParseAddress(m.from); err == nil {
		from = a.String() // Name mit Umlauten als encoded-word (RFC 2047)
	}
	return fmt.Sprintf("Message-ID: <demo-%d@beispiel.de>\r\nDate: %s\r\nFrom: %s\r\nTo: %s\r\nSubject: %s\r\n"+
		"MIME-Version: 1.0\r\nContent-Type: text/%s; charset=utf-8\r\nContent-Transfer-Encoding: 8bit\r\n\r\n%s\r\n",
		n, datum, from, to, mime.QEncoding.Encode("utf-8", m.subject), art, text)
}
