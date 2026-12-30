package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path"
	"slices"
	"strings"

	"mail-tools/internal/accounts"
	"mail-tools/internal/backup"
	"mail-tools/internal/home"
	"mail-tools/internal/imapx"
	"mail-tools/internal/sorter"
	"mail-tools/internal/vault"
)

// Command match: what the full match (internal/backup/match.go) would do with an account. It only looks: nothing is moved, and nothing written down.

func matchCmd(args []string, out io.Writer) error {
	fs := flagSet("match", "mail-tools match: zeigt, was der vollständige Abgleich im Backup verschieben würde.\n"+
		"Liest nur, weder im Backup noch auf dem Server ändert sich etwas.", out)
	account := fs.String("account", "", "nur dieses Konto (sonst nacheinander alle, deren Backup dem Postfach folgt)")
	all := fs.Bool("all", false, "alle Mails nennen, nicht nur ein paar Beispiele je Ordner")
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
	dir, err := home.ResolveDataDir(os.Getenv, h.Dir)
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
	seen := false
	for _, k := range list {
		if *account != "" && k.Name != *account || !backup.Matches(k) {
			continue
		}
		seen = true
		fmt.Fprintf(out, "\n=== %s ===\nLese alle Ordner auf dem Server, das kann bei einem großen Postfach ein paar Minuten dauern …\n", k.Name)
		_, cred, err := sorter.LoadAccount(store, v, k.Name, fragePasswort)
		if err == nil {
			err = showMatch(ctx, out, backup.ReconcileOptions{DataDir: dir.Path, StateDir: sorter.StateDir(h), Account: k,
				Connect: func(ctx context.Context) (*imapx.Conn, error) { return imapx.Dial(ctx, cred, imapx.Options{}) }}, *all) // without any Access it only reads
		}
		if ctx.Err() != nil {
			return errors.New("abgebrochen (Strg+C)")
		}
		if err != nil {
			fmt.Fprintln(out, "Fehler:", err)
		}
	}
	if !seen {
		return errors.New("kein Konto gefunden, dessen Backup dem Postfach folgt")
	}
	return nil
}

const matchExamples = 5 // per folder

func showMatch(ctx context.Context, out io.Writer, o backup.ReconcileOptions, all bool) error {
	o.ReadOnly = true
	r, err := backup.PlanReconcile(ctx, o)
	if err != nil {
		return err
	}
	count := func(n int, what string) {
		if n > 0 {
			fmt.Fprintf(out, "  %d %s\n", n, what)
		}
	}
	fmt.Fprintf(out, "%d Mails im Backup verglichen:\n", r.Considered)
	count(r.Right, "liegen schon im richtigen Ordner")
	count(len(r.Items), "würde der Abgleich im Backup verschieben")
	count(r.Resorted, "davon hatten nur die Regeln im Backup einsortiert")
	count(r.Gone, "sind nicht mehr auf dem Server")
	count(r.Vanished, "davon erst seit dem letzten Abgleich")
	count(r.Several, "liegen auf dem Server in mehreren Ordnern (bei Gmail: mehrere Labels) und bleiben")
	count(r.Archived, "liegen dort nur in „Alle Nachrichten“ oder einer anderen Sammelansicht und bleiben")
	count(r.Restored, "liegen dort nur in einem Ordner „Wiederhergestellt …“ und bleiben")
	count(r.Drafts+r.Versions, "sind Entwürfe oder dort in einer anderen Fassung und bleiben")
	count(r.Cold, "liegen nur in der zweiten Kopie und bleiben")
	count(r.Later, "wurden gerade sortiert, das Backup folgt von selbst")
	count(r.Absent, "sind auf dem Server, aber noch nicht im Backup: Die nächste Sicherung holt sie")
	if r.TooMany != nil {
		fmt.Fprintf(out, "\nAuf einmal fehlen %d von %d Mails: Der Abgleich würde nichts verschieben und auf der Übersicht fragen.\n", r.TooMany.N, r.TooMany.Of)
	}

	way := func(it backup.ResortItem) string { return path.Dir(it.Rel) + " → " + it.ToMailbox }
	ways := map[string][]backup.ResortItem{}
	for _, it := range r.Items {
		ways[way(it)] = append(ways[way(it)], it)
	}
	order := make([]string, 0, len(ways))
	for w := range ways {
		order = append(order, w)
	}
	slices.SortFunc(order, func(a, b string) int {
		if n := len(ways[b]) - len(ways[a]); n != 0 {
			return n
		}
		return strings.Compare(a, b)
	})
	for _, w := range order {
		items := ways[w]
		fmt.Fprintf(out, "\n%s: %d\n", w, len(items))
		n := len(items)
		if !all {
			n = min(n, matchExamples)
		}
		for _, it := range items[:n] {
			name := path.Base(it.Rel) // starts with the date
			fmt.Fprintf(out, "  %s  %s: %s\n", name[:min(10, len(name))], strings.TrimSpace(it.From), it.Subject)
		}
		if n < len(items) {
			fmt.Fprintf(out, "  und %d mehr (alle mit --all)\n", len(items)-n)
		}
	}
	return nil
}
