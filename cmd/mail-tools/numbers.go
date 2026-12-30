package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"regexp"
	"strings"
	"time"

	"mail-tools/internal/accounts"
	"mail-tools/internal/backup"
	"mail-tools/internal/home"
	"mail-tools/internal/imapx"
	"mail-tools/internal/sorter"
	"mail-tools/internal/vault"
)

// Command numbers: do the numbers of a mail server do what the fast sync of the backup expects of them (internal/backup/numbers.go)? It only
// reads; the one mail that has to be moved for it is moved by the owner in their mail program.

func numbersCmd(args []string, out io.Writer) error {
	fs := flagSet("numbers", "mail-tools numbers: prüft bei deinen Anbietern, ob die Nummern der Mails taugen, um Neues und Verschobenes zu finden.\n"+
		"Liest nur, auf dem Server ändert sich nichts.", out)
	account := fs.String("account", "", "nur dieses Konto (sonst nacheinander alle, die nicht pausiert sind)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unbekanntes Argument %q", fs.Arg(0))
	}
	h, err := home.Resolve()
	if err != nil {
		return err
	}
	store, v := accounts.Open(h.Dir), vault.Open(h.Dir)
	list, err := store.List()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	in := bufio.NewReader(os.Stdin)
	var results []string
	for _, k := range list {
		if *account != "" && k.Name != *account || *account == "" && !k.Backup.Enabled {
			continue
		}
		fmt.Fprintf(out, "\n=== %s (%s) ===\n", k.Name, k.Imap.Host)
		_, cred, err := sorter.LoadAccount(store, v, k.Name, fragePasswort)
		var r string
		if err == nil {
			r, err = checkNumbers(ctx, out, in, func(ctx context.Context) (backup.Client, error) {
				return backup.Connect(ctx, cred, imapx.Options{}, nil) // without any Access it only reads
			}, reGmail.MatchString(k.Imap.Host))
		}
		if ctx.Err() != nil {
			return errors.New("abgebrochen (Strg+C)")
		}
		if err != nil {
			fmt.Fprintln(out, "Fehler:", err)
			r = "nicht geprüft (Fehler)"
		}
		results = append(results, fmt.Sprintf("%s: %s", k.Imap.Host, r)) // without names, to be passed on
	}
	if len(results) == 0 {
		return errors.New("kein Konto gefunden")
	}
	fmt.Fprintf(out, "\n=== Ergebnis ===\n%s\n", strings.Join(results, "\n"))
	return nil
}

var reGmail = regexp.MustCompile(`(?i)(^|\.)(gmail|googlemail)\.com$`)

// checkNumbers checks one account and says in a line how it went.
func checkNumbers(ctx context.Context, out io.Writer, in *bufio.Reader, connect func(context.Context) (backup.Client, error), gmail bool) (string, error) {
	look := func() (*backup.Numbers, error) { // each time signed in anew
		c, err := connect(ctx)
		if err != nil {
			return nil, err
		}
		defer c.Logout()
		return backup.ReadNumbers(ctx, c, nil)
	}
	fmt.Fprintln(out, "Lese die Nummern aller Mails, das kann bei einem großen Postfach ein paar Minuten dauern …")
	first, err := look()
	if err != nil {
		return "", err
	}
	fmt.Fprintf(out, "%d Mails in %d Ordnern. Melde neu an und vergleiche …\n", first.Mails(), len(first.Folders))
	second, err := look()
	if err != nil {
		return "", err
	}
	problems := 0
	tell := func(c backup.NumbersChange) {
		for _, p := range c.Problems {
			fmt.Fprintf(out, "  NICHT wie erwartet, Ordner „%s“: %s\n", p.Folder, p.Text)
		}
		problems += len(c.Problems)
	}
	c := second.Since(first)
	tell(c)
	if len(c.Problems) == 0 {
		fmt.Fprintln(out, "  ok: Nach der neuen Anmeldung haben alle Mails dieselben Nummern.")
	}
	moved := "keine verschobene Mail gesehen"
	silent := 0
	for before := second; ; {
		fmt.Fprintln(out, "\nVerschiebe jetzt in deinem Mailprogramm eine alte Mail von einem Ordner in einen anderen.")
		if gmail {
			fmt.Fprintln(out, "Bei Gmail bitte außerdem eine andere Mail archivieren und einer dritten einen Stern geben.")
		}
		fmt.Fprint(out, "Danach hier Enter drücken (oder „w“ und Enter für: weiter ohne das). ")
		answer, err := in.ReadString('\n')
		if strings.EqualFold(strings.TrimSpace(answer), "w") || err != nil && answer == "" {
			fmt.Fprintln(out)
			break
		}
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		now, err := look()
		if err != nil {
			return "", err
		}
		c := now.Since(before)
		before = now
		tell(c)
		place := false
		for _, m := range c.Moved {
			if m.View {
				fmt.Fprintf(out, "  Zur Kenntnis: Eine Mail vom %s zeigt jetzt auch „%s“ (Nummer %d). Das ist kein Umzug.\n", day(m.Arrived), m.To, m.Is)
				continue
			}
			place = true
			fmt.Fprintf(out, "  ok: Eine Mail vom %s hatte in „%s“ die Nummer %d und hat in „%s“ jetzt die neue Nummer %d.\n", day(m.Arrived), m.From, m.Was, m.To, m.Is)
		}
		for _, m := range c.Unseen {
			silent++
			fmt.Fprintf(out, "  Zur Kenntnis: Eine Mail vom %s ist aus „%s“ weg und liegt noch in „%s“, dort ohne neue Nummer (%d). So etwas sieht erst der volle Abgleich.\n", day(m.Arrived), m.From, m.To, m.Is)
		}
		if place {
			moved = "verschobene Mail hat eine neue Nummer"
			break
		}
		fmt.Fprintln(out, "  Noch keine verschobene Mail gesehen. Manche Programme verschieben mit etwas Verzögerung.")
	}
	verdict := "alles wie erwartet"
	if problems > 0 {
		verdict = fmt.Sprintf("%d Mal NICHT wie erwartet", problems)
	}
	line := fmt.Sprintf("%d Ordner, %d Mails, %s, %s", len(second.Folders), second.Mails(), verdict, moved)
	if silent > 0 {
		line += fmt.Sprintf(", %d ohne neue Nummer (archiviert)", silent)
	}
	return line, nil
}

func day(t time.Time) string { return t.Local().Format("02.01.2006") }
