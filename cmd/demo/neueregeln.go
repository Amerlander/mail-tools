package main

import (
	"fmt"
	"strings"

	mailtools "mail-tools"
	"mail-tools/internal/lang"
	"mail-tools/internal/rules"
	"mail-tools/internal/rules/oldrules"
)

// --neue-regeln: an installation from the end of December 2026, whose supplied rules this program has better ones for, and new ones. The user has
// changed one rule and one list, switched one rule off, deleted two, and made one of their own: a line for each case of internal/rules/newer.go.

func oldRuleFolder(dir string) error {
	old, err := oldrules.Open(".", mailtools.Rules)
	if err != nil {
		return fmt.Errorf("--neue-regeln, im Ordner des Repositorys starten: %w", err)
	}
	created, err := rules.CreateFor(false, dir, old, mailtools.UI)
	if err != nil || !created { // an earlier demo's folder (--dir)
		return err
	}
	src := func() rules.Source { return rules.Locate(dir, mailtools.Rules, mailtools.UI) }
	if err := src().NameFolders(lang.Current()); err != nil {
		return err
	}
	// changed: LinkedIn among what is only to be read, and one more word in a list against fraud that two rules go by
	at, id := "common/40-konten-dienste.json", "konten-linkedin"
	text, err := src().Text(at, id)
	if err != nil {
		return err
	}
	edits := []rules.RuleEdit{{At: at, ID: id, Do: rules.SetText, Text: strings.Replace(text.Text, `"folder": "konten"`, `"folder": "lesen"`, 1)}}
	at, id = "common/96-spam-inhalt.json", "inhalt-betrug-konto"
	if text, err = src().Text(at, id); err != nil {
		return err
	}
	before, list, _ := strings.Cut(text.Lists, `"betrug-drohung"`)
	edits = append(edits,
		rules.RuleEdit{At: at, ID: id, Do: rules.SetText, Text: text.Text, Lists: before + `"betrug-drohung"` + strings.Replace(list, `"patterns": [`, `"patterns": ["letzte mahnung", `, 1)},
		rules.RuleEdit{At: "common/97-werbung-betreff.json", ID: "werbung-betreff-aktion", Do: rules.SwitchOff},
		rules.RuleEdit{At: "common/30-dev.json", ID: "dev-tools", Do: rules.DeleteRule},
		rules.RuleEdit{At: "common/50-bestellungen.json", ID: "bestellungen-epic", Do: rules.DeleteRule})
	for _, e := range edits {
		p, err := src().ApplyEdit(e, "")
		if err == nil && !p.Done { // cases that go elsewhere then
			_, err = src().ApplyEdit(e, p.Token)
		}
		if err != nil {
			return fmt.Errorf("--neue-regeln, %s: %w", e.ID, err)
		}
	}
	_, _, err = src().CreateOwn(rules.OwnRule{Folder: "lesen", Conditions: []rules.Condition{{Field: "from", Value: "turnverein-lindenau.example"}}})
	return err
}
