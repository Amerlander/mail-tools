package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	mailtools "mail-tools"
	"mail-tools/internal/accounts"
	"mail-tools/internal/backup"
	"mail-tools/internal/home"
	"mail-tools/internal/jsonx"
	"mail-tools/internal/rules"
	"mail-tools/internal/search"
	"mail-tools/internal/sendercheck"
)

// measureArgs are the flags for -measure.
type measureArgs struct {
	home     string // data folder of Mail-Tools
	account  string
	ids      []string
	when     string // file with a condition
	against  string // folder with an older state of the rules
	examples int
}

// measure says on out how many of the backed-up mails the rules in dir hit. It only reads the data folder; progress goes to log.
func measure(ctx context.Context, dir string, a measureArgs, out, log io.Writer) error {
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		return fmt.Errorf("Regelordner %s gibt es nicht", dir)
	}
	if a.against != "" {
		if fi, err := os.Stat(a.against); err != nil || !fi.IsDir() {
			return fmt.Errorf("den alten Regelordner %s (-against) gibt es nicht", a.against)
		}
	}
	o, err := measureOptions(dir, a)
	if err != nil {
		return err
	}
	o.OnProgress = func(_ string, mails int) { fmt.Fprintf(log, "%d Mails gelesen …\n", mails) }
	fmt.Fprintln(log, "Lese das Backup in", o.DataDir)
	debug.SetGCPercent(1000) // little of what is read stays, so with the usual 100 most of the time goes into collecting it
	t0 := time.Now()
	m, err := backup.Measure(ctx, o)
	if errors.Is(err, context.Canceled) {
		return errors.New("abgebrochen")
	}
	if err != nil {
		return err
	}
	fmt.Fprintf(log, "Fertig nach %d s\n", int(time.Since(t0).Seconds()+0.5))
	printMeasured(out, m, a, dir, o.DataDir)
	return nil
}

// measureOptions opens what is needed from the data folder. Nothing here may write: so not rules.Locate, which can leave a marker.
func measureOptions(dir string, a measureArgs) (o backup.MeasureOptions, err error) {
	if fi, err := os.Stat(a.home); err != nil || !fi.IsDir() {
		return o, fmt.Errorf("Datenordner %s gibt es nicht", a.home)
	}
	// Not the environment of this process: the folder named is the one that is measured
	dd, err := home.ResolveDataDir(func(string) string { return "" }, a.home)
	if err != nil {
		return o, err
	}
	if fi, err := os.Stat(dd.Path); err != nil || !fi.IsDir() {
		return o, fmt.Errorf("im Datenordner %s liegt kein Backup (%s gibt es nicht)", a.home, dd.Path)
	}
	set := rules.Source{FS: os.DirFS(dir), Path: dir, General: mailtools.Rules}
	o = backup.MeasureOptions{DataDir: dd.Path, Rules: set, Folders: backup.Rules{Source: set}, RuleIDs: a.ids, Examples: a.examples}
	if a.against != "" {
		o.Against = &rules.Source{FS: os.DirFS(a.against), Path: a.against, General: mailtools.Rules}
	}
	if a.account != "" {
		o.Accounts = []string{a.account}
	}
	if a.when != "" {
		if o.Condition, err = readCondition(a.when, set); err != nil {
			return o, err
		}
	}

	installed := filepath.Join(a.home, "rules")
	if _, err := os.Stat(filepath.Join(installed, rules.FoldersFile)); err == nil {
		o.Folders.Source = rules.Source{FS: os.DirFS(installed), Path: installed}
	}
	store := &accounts.Store{File: filepath.Join(a.home, "accounts.json")}
	list, err := store.List()
	if err != nil {
		return o, err
	}
	o.Folders.FolderPaths = map[string]*jsonx.Object{}
	for _, x := range list {
		o.Folders.FolderPaths[x.Name] = x.Sorter.FolderPaths
	}
	// Who sent a mail, as far as it was noted or checked before. A judge looks nothing up, and the index is never opened.
	o.Judge = search.New(search.Options{DataDir: func() (string, error) { return dd.Path, nil }, Hosts: store.Hosts,
		SenderChecks: sendercheck.Open(filepath.Join(a.home, sendercheck.FileName)),
		SenderNotes:  search.OpenPlaces(filepath.Join(a.home, search.PlacesFile))}).Judge
	// Never started, so it only says where the mails are that lie in the second copy alone
	o.Cold = backup.NewUpkeep(backup.UpkeepConfig{DataDir: func() (home.DataDir, error) { return dd, nil }, CopyFile: filepath.Join(a.home, "copy.json")})
	return o, nil
}

func readCondition(file string, set rules.Source) (*rules.Rule, error) {
	raw, err := os.ReadFile(file)
	if err != nil {
		return nil, fmt.Errorf("Bedingung nicht lesbar: %w", err)
	}
	kinds, err := set.Kinds()
	if err != nil {
		return nil, err
	}
	return rules.CompileCondition(raw, filepath.Base(file), kinds)
}

// --- Output

var groupNames = [4]string{"echt", "Spam", "Phishing", "Papierkorb"}

// table is printed as a whole, because the longest name sets the width.
type table []tableRow

type tableRow struct {
	name   string
	counts *backup.MeasureCounts // nil: a heading; without a name an empty line
}

func (t *table) heading(name string)                     { *t = append(*t, tableRow{name, nil}) }
func (t *table) row(name string, c backup.MeasureCounts) { *t = append(*t, tableRow{name, &c}) }

func (t table) print(out io.Writer) {
	width := 0
	for _, r := range t {
		width = max(width, utf8.RuneCountInString(r.name))
	}
	for _, r := range t {
		switch c := r.counts; {
		case c != nil:
			fmt.Fprintf(out, "%-*s %8d %8d %9d %11d %8d\n", width, r.name, c[0], c[1], c[2], c[3], c.Sum())
		case r.name == "":
			fmt.Fprintln(out)
		default:
			fmt.Fprintf(out, "%-*s %8s %8s %9s %11s %8s\n", width, r.name, groupNames[0], groupNames[1], groupNames[2], groupNames[3], "gesamt")
		}
	}
}

func ruleName(r *rules.Rule) string {
	if r.ID == "" {
		return "Bedingung " + r.File
	}
	return r.ID + " -> " + r.Folder
}

func printMeasured(out io.Writer, m *backup.Measured, a measureArgs, dir, dataDir string) {
	accounts := fmt.Sprintf("%d Konten", len(m.Accounts))
	if len(m.Accounts) == 1 {
		accounts = "Konto " + m.Accounts[0]
	}
	fmt.Fprintf(out, "Regeln: %s\n", dir)
	if a.against != "" {
		fmt.Fprintf(out, "Verglichen mit: %s\n", a.against)
	}
	fmt.Fprintf(out, "Backup: %s, %s\nGezählt nach dem Ordner, in dem die Mail heute liegt.\n\n", dataDir, accounts)

	var t table
	var none []string // rules without a hit
	switch {
	case a.against != "":
		t = changeTable(m)
	case len(a.ids) > 0 || a.when != "":
		t = singleTable(m)
	default:
		t, none = setTable(m)
	}
	if a.against == "" {
		t.row("alle gemessenen Mails", m.Mails)
	}
	t.print(out)

	fmt.Fprintln(out)
	if a.against != "" && len(m.Changes) == 0 {
		fmt.Fprintln(out, "Keine Mail käme in einen anderen Ordner.")
	}
	if none != nil {
		fmt.Fprintf(out, "%d Regeln ohne Treffer: %s\n", len(none), strings.Join(none, ", "))
	}
	note := func(n int, format string, args ...any) {
		if n > 0 {
			fmt.Fprintf(out, "%d %s\n", n, fmt.Sprintf(format, args...))
		}
	}
	note(m.Own, "eigene Mails (gesendet, Entwürfe) nicht gemessen: Regeln sehen sie nie")
	note(m.Cold, "Mails aus der zweiten Kopie gelesen, nur dort liegen sie noch")
	note(m.Away, "Mails nicht gemessen, sie liegen nur in der zweiten Kopie: %v", m.AwayWhy)
	note(m.NoEml, "Mail-Ordner ohne .eml nicht gemessen")
	note(m.Unreadable, "Mails nicht lesbar und nicht gemessen (auch gerade verschobene)")
	note(m.NoText, "Mails ohne lesbaren Text, Inhaltsregeln konnten dort nicht treffen")
	if m.NoPhishing {
		fmt.Fprintln(out, "Phishing hat hier keinen eigenen Ordner und zählt als Spam.")
	}
	if a.against != "" {
		for _, x := range m.Changes {
			printExamples(out, changeName(x), x.Examples)
		}
		return
	}
	for _, r := range m.Rules {
		printExamples(out, ruleName(r.Rule), r.Examples)
	}
}

// changeTable: what the two states of the rules make of the mails, then every change to another folder.
func changeTable(m *backup.Measured) (t table) {
	var moved backup.MeasureCounts
	for _, x := range m.Changes {
		for g, n := range x.Hits {
			moved[g] += n
		}
	}
	t.heading("Alte und neue Regeln verglichen")
	t.row("gleiches Ergebnis", m.Same)
	t.row("nur die Regel wechselt, Ordner bleibt", m.SameFolder)
	t.row("anderer Ordner", moved)
	t.row("alle gemessenen Mails", m.Mails)
	if len(m.Changes) > 0 {
		t.heading("")
		t.heading("Anderer Ordner: alt => neu")
	}
	for _, x := range m.Changes {
		t.row(changeName(x), x.Hits)
	}
	return t
}

func changeName(x *backup.MeasureChange) string {
	side := func(r, other *rules.Rule) string {
		switch {
		case r == nil:
			return "keine Regel"
		case r.Off:
			return r.ID + " (Gruppe aus, bleibt liegen)"
		case other != nil && !other.Off && r.Folder == other.Folder: // the key is the same, but folders.json has another path for it
			return ruleName(r) + " (" + strings.Join(r.Path, "/") + ")"
		}
		return ruleName(r)
	}
	return side(x.Old, x.New) + "  =>  " + side(x.New, x.Old)
}

// setTable: every rule with the mails it sorts. none: those without any.
func setTable(m *backup.Measured) (t table, none []string) {
	t.heading("Regel (zählt die Mails, die sie sortiert)")
	for _, r := range m.Rules {
		if r.Hits.Sum() == 0 {
			none = append(none, r.Rule.ID)
			continue
		}
		t.row(ruleName(r.Rule), r.Hits)
	}
	t.row("keine Regel", m.None)
	return t, none
}

// singleTable: each rule by itself, and what the others make of its hits.
func singleTable(m *backup.Measured) (t table) {
	for _, r := range m.Rules {
		t.heading(ruleName(r.Rule))
		t.row("  Treffer, für sich allein", r.Hits)
		t.row("  davon hätte sonst keine Regel", r.Alone)
		for _, x := range r.Others {
			t.row("  davon sonst "+ruleName(x.Rule), x.Hits)
		}
		t.heading("")
	}
	return t
}

func printExamples(out io.Writer, name string, examples [4][]backup.MeasureExample) {
	for g, list := range examples {
		if len(list) == 0 {
			continue
		}
		fmt.Fprintf(out, "\nBeispiele %s, %s:\n", name, groupNames[g])
		for _, x := range list {
			fmt.Fprintf(out, "  %s | %s\n    %s\n", harmless(x.From), harmless(x.Subject), x.File)
		}
	}
}

// harmless: strangers wrote this, and a terminal obeys control characters.
func harmless(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return ' '
	}, s)
}
