package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"golang.org/x/term"

	"mail-tools/internal/accounts"
	"mail-tools/internal/backup"
	"mail-tools/internal/home"
	"mail-tools/internal/imapx"
	"mail-tools/internal/search"
	"mail-tools/internal/sendercheck"
	"mail-tools/internal/server"
	"mail-tools/internal/sorter"
	"mail-tools/internal/vault"
)

// Befehle sort und undo wie in packages/sorter/src/index.js. Strg+C bricht ab: ein Probelauf sofort, Verschieben
// und Rueckgaengig nach der laufenden Verschiebung (bis dahin steht alles im Protokoll).

type umgebung struct {
	home     home.Home
	accounts *accounts.Store
	vault    *vault.Vault
}

func oeffnen() (umgebung, error) {
	h, err := home.Resolve()
	if err != nil {
		return umgebung{}, err
	}
	u := umgebung{h, accounts.Open(h.Dir), vault.Open(h.Dir)}
	// The data folder may be of a version without methods, if the interface was not started since
	return u, server.ChangeOver(server.Config{Accounts: u.accounts, StateDir: sorter.StateDir(h),
		Backup:       backup.New(backup.Config{DataDir: u.dataDir, Accounts: u.accounts.List, Vault: u.vault, StateDir: sorter.StateDir(h)}),
		ZeitplanFile: filepath.Join(h.Dir, "schedule.json"), SetupFile: filepath.Join(h.Dir, "setup.json")})
}

func (u umgebung) dataDir() (home.DataDir, error) { return home.ResolveDataDir(os.Getenv, u.home.Dir) }

// fragePasswort: IMAP-Passwort auf der Konsole, wenn es weder in IMAP_PASSWORD noch im Tresor steht.
func fragePasswort(user string) (string, error) {
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		return "", nil
	}
	fmt.Fprintf(os.Stderr, "IMAP-Passwort fuer %s: ", user)
	b, err := term.ReadPassword(fd)
	fmt.Fprintln(os.Stderr)
	return string(b), err
}

func flagSet(name, title string, out io.Writer) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(out)
	fs.Usage = func() {
		fmt.Fprintln(out, title)
		fs.PrintDefaults()
	}
	return fs
}

func sortCmd(args []string, out io.Writer) error {
	fs := flagSet("sort", "mail-tools sort: Posteingang nach Regeln sortieren (Standard: Probelauf, nur anzeigen)", out)
	account := fs.String("account", "", "Konto oder all (alle mit \"Postfach sortieren\"); ohne Angabe das einzige mit eigenen Regeln oder mit \"Postfach sortieren\"")
	folder := rulesFlag(fs)
	apply := fs.Bool("apply", false, "wirklich verschieben (nur Konten mit \"Postfach sortieren\")")
	top := fs.Int("top", 15, "Anzahl Absender ohne Regel in der Ausgabe")
	limit := fs.Int("limit", 500, "max. Verschiebungen pro Lauf")
	since := fs.String("since", "", "nur Mails ab JJJJ-MM-TT (sonst accounts.json)")
	watch := fs.Int("watch", 0, "alle N Minuten wiederholen (Passwort wird einmal abgefragt)")
	var folders []string
	fs.Func("source", "statt des Posteingangs diesen schon sortierten `Ordner` neu sortieren, z. B. \"Lesen\" (mehrfach moeglich): "+
		"Treffer in den Ordner der Regel, von Mail-Tools einsortierte ohne Regel zurueck; ohne --since alle Mails, --apply fragt vorher", func(v string) error {
		if v == "" {
			return errors.New("Ordner fehlt")
		}
		folders = append(folders, v)
		return nil
	})
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unbekanntes Argument %q", fs.Arg(0))
	}
	if folders != nil && *watch > 0 {
		return errors.New("--source und --watch schliessen sich aus")
	}
	u, err := oeffnen()
	if err != nil {
		return err
	}
	src, err := ruleSource(u.home, *folder)
	if err != nil {
		return err
	}
	if *account == "" {
		if *account, err = needAccount(src, u.accounts); err != nil {
			return err
		}
	}
	names, err := sorter.AccountNames(u.accounts, *account)
	if err != nil {
		return err
	}
	if *apply { // before it asks for a password
		if err := sorter.MayMove(u.accounts, names...); err != nil {
			return err
		}
	}
	// Passwoerter einmal laden (fuer --watch)
	type konto struct {
		conf sorter.Conf
		cred imapx.Credentials
	}
	loaded := map[string]konto{}
	for _, name := range names {
		conf, cred, err := sorter.LoadAccount(u.accounts, u.vault, name, fragePasswort)
		if err != nil {
			return err
		}
		loaded[name] = konto{conf, cred}
	}
	index := search.New(search.Options{DataDir: func() (string, error) {
		d, err := home.ResolveDataDir(os.Getenv, u.home.Dir)
		return d.Path, err
	}, Hosts: u.accounts.Hosts, SenderChecks: sendercheck.Open(filepath.Join(u.home.Dir, sendercheck.FileName)),
		SenderNotes: search.OpenPlaces(filepath.Join(u.home.Dir, search.PlacesFile))}) // the index is only read: whom the owner knows
	defer index.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	eingabe := bufio.NewReader(os.Stdin)
	run := func() error {
		src, err := ruleSource(u.home, *folder) // afresh for every round of --watch
		if err != nil {
			return err
		}
		for _, name := range names {
			fmt.Fprintf(out, "\n=== %s ===\n", name)
			rs, err := src.Load(name)
			if err != nil {
				return err
			}
			o := sorter.PlanOptions{Account: name, Conf: loaded[name].conf, Limit: *limit, Since: *since, Rules: rs, Folders: folders, Judge: index.Judge(name)}
			if o.Origins, err = sorter.ReadOrigins(sorter.StateDir(u.home), name); err != nil {
				return err
			}
			ziele, err := src.Folders()
			if err != nil {
				return err
			}
			o.Unconfirmed = ziele.Unconfirmed()
			if o.NewAside, err = src.SetsNewAside(); err != nil {
				return err
			}
			if o.Senders, err = sorter.NewSenders(index, u.accounts, name, o.Conf, ziele); err != nil {
				return err
			}
			var confirm func(*sorter.SortResult) bool
			if folders != nil {
				confirm = func(r *sorter.SortResult) bool { return bestaetigen(out, eingabe, r.Plan) }
			}
			var c *sorter.IMAP
			if *apply { // looks at the method again: with --watch it may have changed
				c, err = sorter.ConnectToSort(ctx, u.accounts, name, loaded[name].cred, imapx.Options{})
			} else {
				c, err = sorter.Connect(ctx, loaded[name].cred, imapx.Options{})
			}
			if err != nil {
				return err
			}
			o.Client = c
			// Rules of another folder are only tried here: what is remembered of the owner's own ones stays as it is, and no mail leaves their folders
			if folders == nil {
				if o.Watch, err = sorter.ReadWatch(sorter.StateDir(u.home), name); err != nil {
					c.Logout()
					return err
				}
				o.Arriving = *folder != ""
			}
			r, err := sorter.SortAccount(ctx, o, *apply, sorter.StateDir(u.home), confirm)
			c.Logout()
			if err == nil && o.Watch != nil && !o.Arriving {
				err = o.Watch.Save(sorter.StateDir(u.home))
			}
			var fehlt *sorter.NoFolderError
			if *account == "all" && errors.As(err, &fehlt) {
				fmt.Fprintln(out, "Uebersprungen:", err)
				continue
			}
			if r != nil && folders != nil && !*apply {
				printZiele(out, r.Plan)
			}
			if r != nil && (err == nil || r.Applied) {
				printResult(out, name, r, *top)
			}
			if r != nil && *since == "" && *folder == "" {
				if serr := sorter.RecordSuggestions(sorter.StateDir(u.home), r.Plan, o.Conf); err == nil {
					err = serr
				}
			}
			if r != nil && *apply {
				if ferr := u.accounts.FoldersExist(name, r.Plan.Found); err == nil {
					err = ferr
				}
			}
			if err != nil {
				return abbruch(err)
			}
		}
		return nil
	}
	if err := run(); err != nil {
		return err
	}
	if *watch <= 0 {
		return nil
	}
	if !*apply {
		fmt.Fprintln(out, "Hinweis: --watch ohne --apply sortiert nichts, es zeigt nur an.")
	}
	t := time.NewTicker(time.Duration(*watch) * time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
			if err := run(); err != nil {
				if ctx.Err() != nil {
					return err
				}
				fmt.Fprintln(os.Stderr, "Fehler:", err)
			}
		}
	}
}

// printZiele: what a re-sort (--source) plans, per folder and target, with a few examples.
func printZiele(out io.Writer, p *sorter.Plan) {
	for _, s := range p.Sources {
		fmt.Fprintf(out, "\nAus %q: %d Mails\n", s.Source, len(s.Items))
		var ziele sorter.Counts
		for _, it := range s.Items {
			ziele.Add(it.Dest, 1)
		}
		for _, ziel := range ziele.Keys() {
			fmt.Fprintf(out, "  %5d  -> %s\n", ziele.Get(ziel), ziel)
			gezeigt := 0
			for _, it := range s.Items {
				if it.Dest == ziel && gezeigt < 3 {
					fmt.Fprintf(out, "           %s | %s\n", it.From, it.Subject)
					gezeigt++
				}
			}
		}
	}
	if p.NoID > 0 {
		fmt.Fprintf(out, "  Ohne Message-ID, bleiben liegen (nicht rueckgaengig zu machen): %d\n", p.NoID)
	}
}

// bestaetigen shows the plan of a re-sort and asks before anything moves.
func bestaetigen(out io.Writer, in *bufio.Reader, p *sorter.Plan) bool {
	printZiele(out, p)
	if p.Moved == 0 {
		return false
	}
	fmt.Fprintf(out, "\n%d Mails verschieben? (j/n) ", p.Moved)
	antwort, _ := in.ReadString('\n')
	fmt.Fprintln(out)
	return strings.EqualFold(strings.TrimSpace(antwort), "j")
}

// abbruch: Strg+C verstaendlich melden.
func abbruch(err error) error {
	if errors.Is(err, context.Canceled) {
		return errors.New("abgebrochen (Strg+C); was schon verschoben ist, steht im Protokoll und laesst sich rueckgaengig machen")
	}
	return err
}

// printResult wie printResult in packages/sorter/src/index.js.
func printResult(out io.Writer, account string, r *sorter.SortResult, top int) {
	ids := append([]string{}, r.Summary.Keys()...)
	sort.SliceStable(ids, func(i, j int) bool { return r.Summary.Get(ids[i]) > r.Summary.Get(ids[j]) })
	if r.Applied {
		fmt.Fprintf(out, "\nVerschoben: %d\n", r.Moved)
	} else {
		fmt.Fprintf(out, "\nDry-Run, wuerde verschieben: %d (mit --apply ausfuehren)\n", r.Moved)
	}
	for _, id := range ids {
		fmt.Fprintf(out, "  %5d  %s\n", r.Summary.Get(id), id)
	}
	if len(r.CreatedFolders) > 0 {
		was := "Wuerde anlegen"
		if r.Applied {
			was = "Neu angelegte"
		}
		fmt.Fprintf(out, "%s Ordner: %s\n", was, strings.Join(r.CreatedFolders, ", "))
	}
	if r.Limited {
		fmt.Fprintln(out, "  Limit erreicht, erneut starten fuer den Rest.")
	}
	if r.BodyChecked > 0 {
		grenze := ""
		if r.BodyLimited {
			grenze = " (Obergrenze erreicht)"
		}
		fmt.Fprintf(out, "Text geprueft (Inhaltsregeln) bei %d Mails%s\n", r.BodyChecked, grenze)
	}
	if r.Plan != nil && len(r.Plan.Kept) > 0 {
		fmt.Fprintf(out, "Von Hand dorthin verschoben, bleiben liegen: %d\n", len(r.Plan.Kept))
	}
	if r.Plan != nil && len(r.Plan.Stay) > 0 {
		fmt.Fprintf(out, "Durch eigene Regel, bleiben liegen: %d\n", len(r.Plan.Stay))
		var n sorter.Counts
		for _, m := range r.Plan.Stay {
			n.Add(m.RuleID, 1)
		}
		for _, id := range n.Keys() {
			fmt.Fprintf(out, "  %5d  %s\n", n.Get(id), id)
		}
	}
	waiting := func(where string, list []sorter.StayMail) {
		if len(list) == 0 {
			return
		}
		fmt.Fprintf(out, "Warten noch %s, der erste Lauf danach sortiert sie: %d\n", where, len(list))
		for _, m := range list[:min(top, len(list))] {
			dann := "keine Regel ohne Text"
			switch {
			case m.Group != "":
				dann = fmt.Sprintf("bleibt liegen, Gruppe \"%s\" ausgeschaltet", m.Group)
			case m.Folder != "":
				dann = fmt.Sprintf("%s (%s)", m.Folder, m.Then)
			}
			bis := "bis " + m.Until.Local().Format("02.01. 15:04")
			if m.Read && m.Until.IsZero() {
				bis = "bis gelesen"
			} else if m.Read {
				bis = "bis gelesen, frühestens " + m.Until.Local().Format("02.01. 15:04")
			}
			fmt.Fprintf(out, "         %s: %s | %s  -> %s\n", bis, m.From, m.Subject, dann)
		}
	}
	if r.Plan != nil {
		waiting("im Posteingang", r.Plan.Waiting)
		waiting("in Ordnern mit eigenen Regeln", r.Plan.Later)
	}
	if r.Plan != nil && len(r.Plan.Suggest) > 0 {
		fmt.Fprintf(out, "Nur vorgeschlagen, bleiben bis zum Durchgehen auf der Startseite liegen: %d\n", len(r.Plan.Suggest))
		for _, m := range r.Plan.Suggest[:min(top, len(r.Plan.Suggest))] {
			fmt.Fprintf(out, "         %s | %s  -> %s (%s)\n", m.From, m.Subject, m.Folder, m.RuleID)
		}
	}
	if r.Plan != nil && len(r.Plan.Spared) > 0 {
		fmt.Fprintf(out, "Spamregel trifft, aber du kennst den Absender, bleiben liegen: %d\n", len(r.Plan.Spared))
		for _, m := range r.Plan.Spared[:min(top, len(r.Plan.Spared))] {
			fmt.Fprintf(out, "         %s | %s  (%s)\n", m.From, m.Subject, m.RuleID)
		}
	}
	if r.Plan != nil && len(r.Plan.Off) > 0 {
		fmt.Fprintf(out, "Gruppe ausgeschaltet, bleiben liegen: %d\n", len(r.Plan.Off))
		n := r.Plan.OffByGroup()
		for _, name := range n.Keys() {
			fmt.Fprintf(out, "  %5d  %s\n", n.Get(name), name)
		}
	}
	if r.Plan != nil {
		for _, path := range r.Plan.GoneFolders {
			n := 0
			for _, m := range r.Plan.Gone {
				if m.Folder == path {
					n++
				}
			}
			fmt.Fprintf(out, "Der gewaehlte Ordner %q ist nicht mehr da, Mails dafuer bleiben liegen: %d. In der Oberflaeche auf der Seite Postfaecher einen anderen waehlen.\n", path, n)
		}
	}
	fmt.Fprintf(out, "\nOhne Regel liegen geblieben: %d\n", len(r.Unmatched))
	var senders sorter.Counts
	for _, m := range r.Unmatched {
		senders.Add(m.From, 1)
	}
	froms := append([]string{}, senders.Keys()...)
	sort.SliceStable(froms, func(i, j int) bool { return senders.Get(froms[i]) > senders.Get(froms[j]) })
	for _, f := range froms[:min(top, len(froms))] {
		fmt.Fprintf(out, "  %5d  %s\n", senders.Get(f), f)
	}
	if r.Applied {
		fmt.Fprintf(out, "\nRueckgaengig: mail-tools undo --account %s --run %s\n", account, r.RunID)
	}
}

func undoCmd(args []string, out io.Writer) error {
	fs := flagSet("undo", "mail-tools undo: einen Lauf rueckgaengig machen", out)
	account := fs.String("account", "", "Konto; ohne Angabe dasselbe wie bei sort")
	runID := fs.String("run", "", "Lauf-ID aus der Ausgabe von sort (Pflicht)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unbekanntes Argument %q", fs.Arg(0))
	}
	if *runID == "" {
		fs.Usage()
		return errors.New("--run fehlt (Lauf-ID aus der Ausgabe von sort)")
	}
	u, err := oeffnen()
	if err != nil {
		return err
	}
	if *account == "" {
		src, err := ruleSource(u.home, "")
		if err != nil {
			return err
		}
		if *account, err = needAccount(src, u.accounts); err != nil {
			return err
		}
	}
	if err := sorter.MayMove(u.accounts, *account); err != nil {
		return err
	}
	_, cred, err := sorter.LoadAccount(u.accounts, u.vault, *account, fragePasswort)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	c, err := sorter.ConnectToSort(ctx, u.accounts, *account, cred, imapx.Options{})
	if err != nil {
		return err
	}
	defer c.Logout()
	r, err := sorter.UndoRun(ctx, c, sorter.StateDir(u.home), *account, *runID, nil)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return fmt.Errorf("abgebrochen (Strg+C) nach %d von %d Mails; erneut starten fuer den Rest", r.Restored, r.Total)
		}
		return err
	}
	fmt.Fprintf(out, "Zurueckgeschoben: %d von %d\n", r.Restored, r.Total)
	if n := len(r.Inbox); n > 0 {
		fmt.Fprintf(out, "Davon im Posteingang, weil es ihren urspruenglichen Ordner nicht mehr gibt: %d\n", n)
	}
	if r.NoID > 0 {
		fmt.Fprintf(out, "Ohne Message-ID, nicht wiederzufinden, bleiben liegen: %d\n", r.NoID)
	}
	return nil
}
