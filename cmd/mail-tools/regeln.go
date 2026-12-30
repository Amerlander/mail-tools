package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	mailtools "mail-tools"
	"mail-tools/internal/accounts"
	"mail-tools/internal/home"
	"mail-tools/internal/rules"
	"mail-tools/internal/sorter"
)

const rulesFlagText = "diesen `Regelordner` nehmen statt der Regeln im Datenordner (zum Ausprobieren, bevor sie gelten)"

// ruleSource: the rules of the data folder, or with --rules those of another folder (rules.Source.With).
func ruleSource(h home.Home, folder string) (rules.Source, error) {
	if folder == "" {
		return rules.Locate(h.Dir, mailtools.Rules, mailtools.UI), nil
	}
	if fi, err := os.Stat(filepath.Join(folder, rules.FoldersFile)); err != nil || fi.IsDir() {
		return rules.Source{}, fmt.Errorf("%s ist kein Regelordner (%s fehlt)", folder, rules.FoldersFile)
	}
	return rules.Locate(h.Dir, mailtools.Rules, mailtools.UI).With(folder), nil
}

// usualAccount: which account a command without --account means. The one the rules have an account folder for, else the
// one account that is sorted. Empty if there is none or more than one.
func usualAccount(src rules.Source, store *accounts.Store) (string, error) {
	if name, err := src.OnlyAccount(); err != nil || name != "" {
		return name, err
	}
	list, err := sorter.SortAccounts(store)
	if err != nil || len(list) != 1 {
		return "", err
	}
	return list[0].Name, nil
}

// needAccount: usualAccount for a command that cannot do without one.
func needAccount(src rules.Source, store *accounts.Store) (string, error) {
	name, err := usualAccount(src, store)
	if err != nil || name != "" {
		return name, err
	}
	list, err := sorter.SortAccounts(store)
	if err != nil {
		return "", err
	}
	if len(list) == 0 {
		return "", errors.New("--account fehlt (kein Konto steht auf \"Postfach sortieren\")")
	}
	var names []string
	for _, k := range list {
		names = append(names, k.Name)
	}
	return "", errors.New("--account fehlt: " + strings.Join(names, ", "))
}

func rulesFlag(fs *flag.FlagSet) *string { return fs.String("rules", "", rulesFlagText) }
