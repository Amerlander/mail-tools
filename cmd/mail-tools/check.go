package main

import (
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"mail-tools/internal/accounts"
	"mail-tools/internal/home"
	"mail-tools/internal/rules"
	"mail-tools/internal/search"
)

// check: Welche Regel trifft auf eine Mail zu? (ohne Verbindung), wie "node src/index.js check" im Sorter.
func check(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("check", flag.ContinueOnError)
	fs.SetOutput(out)
	fs.Usage = func() {
		fmt.Fprintln(out, "mail-tools check: Welche Regel trifft auf eine Mail zu? (ohne Verbindung)")
		fmt.Fprintln(out, `Beispiel: mail-tools check --from "News <news@shop.de>" --subject "Angebot" --body "Textauszug"`)
		fs.PrintDefaults()
	}
	account := fs.String("account", "", "Konto (eigene Regeln, accounts/<konto>/ und common/ im Regelordner); ohne Angabe das einzige\n"+
		"mit eigenen Regeln oder mit Sortieren, sonst nur die Regeln fuer alle Konten")
	folder := rulesFlag(fs)
	from := fs.String("from", "", "Absender mit Name und Adresse")
	to := fs.String("to", "", "Empfaenger (To, Cc)")
	subject := fs.String("subject", "", "Betreff")
	source := fs.String("source", "INBOX", "Quellordner")
	body := fs.String("body", "", "Textauszug der Mail (fuer Inhaltsregeln, zweiter Durchgang), Links als \"[Text](Adresse)\"")
	replyTo := fs.String("reply-to", "", "Antwortadresse der Mail (Reply-To)")
	origin := fs.String("origin", "", "was ueber den Absender bekannt ist: "+strings.Join(rules.Origins, ", "))
	known := fs.Bool("known", false, "als waere der Absender dir bekannt: Du hast ihm geschrieben oder Mails von ihm einsortiert.\n"+
		"Dann gelten Spamregeln nicht, ausser sie nennen seine Adresse")
	var age time.Duration
	fs.Func("age", "wie lange die Mail schon da ist, etwa 5m, 23h oder 2d (fuer Regeln mit \"youngerThan\"); ohne Angabe gerade angekommen", func(s string) (err error) {
		age, err = rules.ParseAge(s)
		return err
	})
	var ahead, back time.Duration
	fs.Func("dated", "wie weit das Datum der Mail von der Zustellung abweicht: +3d danach, -30d davor (fuer Regeln mit \"datedAhead\" und\n\"datedBack\"); ohne Angabe passt es", func(s string) (err error) {
		ahead, back, err = rules.ParseDated(s)
		return err
	})
	read := fs.Bool("read", false, "als haettest du die Mail schon gelesen (fuer Regeln mit \"read\"); ohne Angabe ist sie neu")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unbekanntes Argument %q", fs.Arg(0))
	}
	if *origin != "" && !slices.Contains(rules.Origins, *origin) {
		return fmt.Errorf("--origin %s: eines von %s", *origin, strings.Join(rules.Origins, ", "))
	}
	h, err := home.Resolve()
	if err != nil {
		return err
	}
	src, err := ruleSource(h, *folder)
	if err != nil {
		return err
	}
	if *account == "" {
		if *account, err = usualAccount(src, accounts.Open(h.Dir)); err != nil {
			return err
		}
	}
	rs, err := src.Load(*account)
	if err != nil {
		return err
	}
	now := time.Now()
	msg := &rules.Message{From: rules.SenderText(*from), To: *to, Subject: *subject, Date: now, Arrived: now.Add(-age), Ahead: ahead, Back: back, Now: now, Headers: map[string]string{"reply-to": *replyTo}, Origin: *origin, Unread: !*read}
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "body" {
			msg.Excerpt(*body)
		}
	})
	var senders *search.Senders
	if *known {
		senders = search.Knowing(msg.From)
	}
	r, spared := senders.Classify(rs, msg, *source)
	if spared != nil {
		fmt.Fprintf(out, "%s gilt nicht, weil du den Absender kennst\n", spared.ID)
	}
	later := senders.AfterWait(rs, msg, *source, r)
	then := later.Then
	var until []string // it waits for
	if later.Read {
		until = append(until, "du sie gelesen hast")
	}
	if !later.Until.IsZero() {
		until = append(until, rules.AgeText(later.Until.Sub(msg.Arrived))+" nach der Ankunft um sind")
	}
	wait := strings.Join(until, " und ")
	if r == nil {
		fmt.Fprintln(out, "keine Regel")
		if then != nil && !then.Off && !then.Stays() {
			fmt.Fprintf(out, "Sobald %s: %s -> %s  (%s)\n", wait, then.ID, then.Folder, then.File)
		}
		return nil
	}
	inhalt := ""
	if r.UsesBody() {
		inhalt = "  [Inhaltsregel]"
	}
	if r.Off {
		inhalt += fmt.Sprintf("  [Gruppe \"%s\" ausgeschaltet, die Mail bleibt liegen]", r.Group)
	}
	if r.Suggest {
		inhalt += "  [schlaegt nur vor, die Mail bleibt bis zum Durchgehen liegen]"
	}
	fmt.Fprintf(out, "%s -> %s  (%s)%s\n", r.ID, r.Folder, r.File, inhalt)
	if !r.Waits() {
		return nil
	}
	fmt.Fprintf(out, "Wartet im Posteingang, bis %s, danach: ", wait)
	switch {
	case then == nil:
		fmt.Fprintln(out, "keine Regel")
	case then.Off:
		fmt.Fprintf(out, "%s -> %s  (%s)  [Gruppe \"%s\" ausgeschaltet, die Mail bleibt liegen]\n", then.ID, then.Folder, then.File, then.Group)
	default:
		fmt.Fprintf(out, "%s -> %s  (%s)\n", then.ID, then.Folder, then.File)
	}
	return nil
}
