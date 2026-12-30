package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"time"

	"github.com/emersion/go-imap/v2"

	"mail-tools/internal/accounts"
	"mail-tools/internal/backup"
	"mail-tools/internal/imapx/imaptest"
	"mail-tools/internal/mailparse"
	"mail-tools/internal/sorter"
	"mail-tools/internal/vault"
)

// --doppelt: a third account whose server separates the levels of its folders with "." and keeps them all below the inbox, with a backup
// of an earlier version. That one saved mails under the path as the server writes it and re-sorted others into the one of the rules, so
// that „Bestellungen und Belege“ and „Projekte / Ausstellung“ are there twice. The next backup brings them together.

const twiceAccount = "verein@beispiel.de"

// demoTwice: by folder, as its levels are. resorted: earlier versions saved them in the inbox and moved them in the backup afterwards.
var demoTwice = map[string]struct{ saved, resorted []mail }{
	"Bestellungen und Belege": {
		saved: []mail{
			{33, "Kunstbedarf Nord <service@kunstbedarf-nord.example>", "Ihre Bestellung 5120: Passepartouts", "40 Passepartouts, 30 x 40 cm.", false},
			{29, "Druckerei Sommer <buero@druckerei-sommer.example>", "Auftrag Plakate A2", "120 Plakate, Lieferung am Mittwoch.", false},
			{18, "Kunstbedarf Nord <service@kunstbedarf-nord.example>", "Ihre Bestellung 5188: Bilderschienen", "Wir haben die Schienen heute verschickt.", false},
		},
		resorted: []mail{
			{47, "Kunstbedarf Nord <service@kunstbedarf-nord.example>", "Ihre Bestellung 4977: Klebeband", "Vielen Dank für Ihre Bestellung.", false},
			{44, "Getränke Lindner <bestellung@getraenke-lindner.example>", "Lieferung für die Vernissage", "Zwölf Kisten, gekühlt.", false},
		},
	},
	"Projekte.Ausstellung": {
		saved: []mail{
			{31, "Mira Holt <mira.holt@example.org>", "Hängung im großen Saal", "Ich habe die Maße der Wände noch einmal geprüft.", false},
			{24, "Kulturhaus Lindenau <rundbrief@kulturhaus-lindenau.example>", "Schlüssel für den Saal", "Der Schlüssel liegt ab Montag bereit.", false},
			{12, "Jonas Reuter <jonas.reuter@example.org>", "Texte für die Wandtafeln", "Anbei die letzte Fassung.", false},
		},
		resorted: []mail{
			{52, "Mira Holt <mira.holt@example.org>", "Ideen für die Ausstellung", "Drei Räume, drei Themen?", false},
			{49, "Jonas Reuter <jonas.reuter@example.org>", "Leihverträge", "Zwei fehlen noch.", false},
			{41, "Stadt Lindenau <kultur@stadt-lindenau.example>", "Zusage der Förderung", "Wir freuen uns, Ihnen zusagen zu können.", false},
		},
	},
	"Gesendet": {
		saved: []mail{{23, "Verein <verein@beispiel.de>", "Re: Schlüssel für den Saal", "Danke, wir holen ihn am Montag ab.", false}},
	},
}

// addTwice makes the server and the backup of the earlier version, and says what belongs into accounts.json.
func addTwice(t *ohneTest, v *vault.Vault, dataDir string) (string, map[string]any, error) {
	name := accounts.DeriveName(twiceAccount)
	s := imaptest.Start(t, imaptest.Options{User: twiceAccount, Delim: '.'})
	root := filepath.Join(dataDir, name)
	index := backup.NewIndex(backup.IndexFileFor(dataDir, name), root)
	states := &backup.StateLog{File: backup.StatesFileFor(dataDir, name)}
	defer states.Close()
	ctx := context.Background()
	_, err := os.Stat(root) // with --dir, a folder of an earlier demo keeps its own
	fresh := errors.Is(err, fs.ErrNotExist)
	n := 9100
	// as an earlier version did: under the path of the server, whatever separates its levels
	save := func(mailbox string, m mail) error {
		src := roh(n, twiceAccount, m)
		parsed, err := mailparse.Parse([]byte(src), mailparse.Options{})
		if err != nil {
			return err
		}
		msg := &backup.Message{Source: []byte(src), Mail: parsed, Mailbox: backup.Mailbox{Path: mailbox, Name: path.Base(mailbox)}, UID: uint32(n)}
		if st := backup.SaveIfNotExist(ctx, msg, root, backup.SaveOptions{Index: index, States: states}); st != backup.Saved {
			return fmt.Errorf("%s: %q", m.subject, st)
		}
		return nil
	}
	plan := &backup.ResortPlan{Account: name, SourceDirs: []string{}}
	for _, folder := range slices.Sorted(maps.Keys(demoTwice)) {
		mailbox := "INBOX." + folder
		s.Create(t, mailbox)
		for _, m := range demoTwice[folder].saved {
			n++
			s.Add(t, mailbox, roh(n, twiceAccount, m))
			if fresh {
				if err := save(mailbox, m); err != nil {
					return "", nil, err
				}
			}
		}
		for _, m := range demoTwice[folder].resorted {
			n++
			s.Add(t, mailbox, roh(n, twiceAccount, m))
			if fresh {
				if err := save("INBOX", m); err != nil {
					return "", nil, err
				}
				key := fmt.Sprintf("demo-%d@beispiel.de", n)
				e, _ := index.Get(key)
				rule := "projekte-ausstellung"
				if folder == "Bestellungen und Belege" {
					rule = "bestellungen-versand"
				}
				plan.Items = append(plan.Items, backup.ResortItem{Rel: e.Path, Key: key, Origin: "INBOX", Rule: &rule, From: m.from, Subject: m.subject,
					ToMailbox: backup.FolderPath(sorter.Layout{Delimiter: "."}, folder)})
			}
		}
	}
	s.CreateMarked(t, "INBOX.Entwürfe", imap.MailboxAttrDrafts)
	s.Create(t, "INBOX.Papierkorb")
	s.Add(t, "INBOX", roh(9200, twiceAccount, mail{1, "Mira Holt <mira.holt@example.org>", "Wer baut am Montag ab?", "Ich bringe zwei Kisten mit.", false}))
	if fresh {
		run := time.Now().AddDate(0, 0, -40).UTC().Format("2006-01-02T15:04:05.000Z")
		if _, err := backup.ApplyAccount(ctx, dataDir, plan, run, nil); err != nil {
			return "", nil, err
		}
	}
	return name, map[string]any{
		"label":  "Verein",
		"method": accounts.SortServer,
		"imap":   map[string]any{"host": s.Host, "port": s.Port, "user": twiceAccount},
		"sorter": map[string]any{"enabled": true, "sources": []string{"INBOX"}, "folderPaths": map[string]any{}},
		"backup": map[string]any{"enabled": true},
	}, v.Set(name, imaptest.Password)
}
