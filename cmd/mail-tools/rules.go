package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	mailtools "mail-tools"
	"mail-tools/internal/home"
	"mail-tools/internal/rules"
)

// rulesCmd checks a rule folder as the page „Regeln“ does before it takes changes over, and changes no rule. For whoever edits the
// files, and their agents (rules/ANLEITUNG.md, rules/GUIDE.md).
func rulesCmd(args []string, out io.Writer) error {
	fl := flag.NewFlagSet("rules", flag.ContinueOnError)
	fl.SetOutput(out)
	fl.Usage = func() {
		fmt.Fprintln(out, "mail-tools rules [--format] [<Regelordner>]: Sind die Regeln in Ordnung? Ohne Angabe die im Datenordner, so wie die Dateien gerade dort liegen.")
		fmt.Fprintln(out, "Geprüft wird: Lädt alles? Kommen die Testfälle (fixtures.json) dorthin, wo sie sollen? Übernommen wird dabei nichts, das geht unter „Regeln“.")
		fl.PrintDefaults()
	}
	format := fl.Bool("format", false, "die Dateien vorher einheitlich formatieren")
	if err := fl.Parse(args); err != nil {
		return err
	}
	if fl.NArg() > 1 {
		return fmt.Errorf("unbekanntes Argument %q", fl.Arg(1))
	}
	dir := fl.Arg(0)
	if dir == "" {
		h, err := home.Resolve()
		if err != nil {
			return err
		}
		dir = filepath.Join(h.Dir, "rules")
	}
	if fi, err := os.Stat(filepath.Join(dir, rules.FoldersFile)); err != nil || fi.IsDir() {
		return fmt.Errorf("%s ist kein Regelordner (%s fehlt)", dir, rules.FoldersFile)
	}
	if *format {
		changed, err := rules.FormatFolder(dir)
		for _, f := range changed {
			fmt.Fprintln(out, "formatiert:", f)
		}
		if err != nil {
			return err
		}
	}
	r := rules.Inspect(os.DirFS(dir), mailtools.Rules, mailtools.UI)
	if r.Problems != nil {
		return errors.Join(r.Problems...)
	}
	for _, f := range r.Failed {
		fmt.Fprintf(out, "Testfall Nr. %d: %v\n", f.Index+1, f)
	}
	if n := len(r.Failed); n > 0 {
		return fmt.Errorf("%d von %d Testfällen kommen woanders hin als erwartet. Entweder die Regel ändern oder „expect“ in %s", n, r.Cases, rules.CasesFile)
	}
	fmt.Fprintf(out, "Regeln in Ordnung, %d Testfälle bestanden: %s\n", r.Cases, dir)
	shadows, err := rules.Shadows(os.DirFS(dir))
	for _, x := range shadows {
		fmt.Fprintln(out, "Hinweis:", x)
	}
	return err
}
