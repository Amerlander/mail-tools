// rules: checks a set of rules and measures it on a backup, that of this repository or any other. „mail-tools rules“ checks one without this
// repository. A rule folder in use is changed in its place and has its own versions (internal/rules/folder.go).
//
//	go run ./cmd/rules <folder>                        # check: loads for every account, house style, folders, cases
//	go run ./cmd/rules -format <folder>                # write its files in the house style first
//	go run ./cmd/rules -measure <data folder> <folder> # how many mails of the backup there each rule hits; only reads
//	go run ./cmd/rules -cases <other folder> <folder>  # which mails from the cases of another set these rules put into the spam, and it does not
//
// <folder> is laid out like rules/ in this repository (rules/CLAUDE.md).
//
// -measure takes the files of <folder> as they are now and counts by where the mails lie today: genuine, spam, phishing, trash. Its flags,
// all before <folder>:
//
//	-rule <id>      only this rule (repeatable), by itself: all its hits, how many no other rule has, which rules have the rest
//	-when <file>    the same for a condition that is no rule yet: a file with what would stand under "when"
//	-examples <n>   up to n hits per group with sender, subject and path. These are real mails: never put them into the repository
//	-account <name> only this account
//	-against <dir>  compare with an older state of the rules in this folder: which mails <folder> would sort elsewhere. Not with -rule or -when
//
// -cases leaves out what may differ on purpose, with -all it names every mail that goes to another folder (cases.go).
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"reflect"

	mailtools "mail-tools"
	"mail-tools/internal/rules"
)

func main() {
	format := flag.Bool("format", false, "die Dateien vorher ins Hausformat bringen")
	var m measureArgs
	flag.StringVar(&m.home, "measure", "", "`Programmordner`: die Regeln am Backup dort messen, nur lesend")
	flag.Func("rule", "mit -measure: nur die Regel mit dieser `ID`, für sich allein (mehrfach möglich)", func(id string) error {
		m.ids = append(m.ids, id)
		return nil
	})
	flag.StringVar(&m.when, "when", "", "mit -measure: die Bedingung aus dieser `Datei` messen (nur das Objekt, das in einer Regel unter \"when\" steht)")
	flag.IntVar(&m.examples, "examples", 0, "mit -measure: bis zu so viele Treffer je Regel (mit -against: je Wechsel) und Gruppe zeigen (echte Mails, nur für die Konsole)")
	flag.StringVar(&m.against, "against", "", "mit -measure: mit dem älteren Regelstand in diesem `Regelordner` vergleichen, welche Mails jetzt woanders landen")
	flag.StringVar(&m.account, "account", "", "mit -measure: nur dieses `Konto`")
	cases := flag.String("cases", "", "die Testfälle aus diesem anderen `Regelordner` mit den Regeln durchgehen: was landet hier im Spam und dort nicht?")
	all := flag.Bool("all", false, "mit -cases: jeden Unterschied zeigen, nicht nur den Spam")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "go run ./cmd/rules [-format] <Regelordner>")
		fmt.Fprintln(os.Stderr, "go run ./cmd/rules -measure <Programmordner> [-rule <ID>] [-when <Datei>] [-examples <n>] [-account <Konto>] <Regelordner>")
		fmt.Fprintln(os.Stderr, "go run ./cmd/rules -measure <Programmordner> -against <alter Regelordner> [-examples <n>] [-account <Konto>] <Regelordner>")
		fmt.Fprintln(os.Stderr, "go run ./cmd/rules -cases <anderer Regelordner> [-all] <Regelordner>")
		flag.PrintDefaults()
	}
	flag.Parse()
	if flag.NArg() != 1 {
		flag.Usage()
		os.Exit(2)
	}
	var err error
	switch {
	case *cases == "" && *all:
		err = errors.New("-all gilt nur mit -cases")
	case *cases != "" && (*format || !reflect.DeepEqual(m, measureArgs{})):
		err = errors.New("-cases vergleicht nur, also nicht zusammen mit anderem außer -all")
	case *cases != "":
		err = compareCases(flag.Arg(0), *cases, *all, os.Stdout)
	default:
		err = start(flag.Arg(0), *format, m)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "Fehler:", err)
		os.Exit(1)
	}
}

func start(dir string, format bool, m measureArgs) error {
	switch {
	case m.home == "" && (m.ids != nil || m.when != "" || m.examples != 0 || m.account != "" || m.against != ""):
		return errors.New("-rule, -when, -examples, -account und -against gelten nur mit -measure")
	case m.home == "":
		return run(dir, format)
	case format:
		return errors.New("-measure liest nur, also nicht zusammen mit -format")
	case m.against != "" && (m.ids != nil || m.when != ""):
		return errors.New("-against vergleicht zwei ganze Regelstände, also nicht zusammen mit -rule oder -when")
	case m.examples < 0:
		return errors.New("-examples erwartet eine Zahl ab 0")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	return measure(ctx, dir, m, os.Stdout, os.Stderr)
}

func run(dir string, format bool) error {
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		return fmt.Errorf("Regelordner %s gibt es nicht", dir)
	}
	if format {
		changed, err := rules.FormatFolder(dir)
		for _, f := range changed {
			fmt.Println("Hausformat:", f)
		}
		if err != nil {
			return err
		}
	}
	n, problems := rules.Check(os.DirFS(dir), mailtools.Rules, mailtools.UI)
	if problems != nil {
		return errors.Join(problems...)
	}
	fmt.Printf("Regeln in Ordnung, %d Testfälle bestanden: %s\n", n, dir)
	shadows, err := rules.Shadows(os.DirFS(dir))
	for _, x := range shadows {
		fmt.Println("Hinweis:", x)
	}
	return err
}
