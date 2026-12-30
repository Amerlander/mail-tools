package main

import (
	"time"

	"github.com/emersion/go-imap/v2"

	"mail-tools/internal/accounts"
	"mail-tools/internal/imapx/imaptest"
	"mail-tools/internal/vault"
)

// --methoden: one mailbox for each of the three methods. The first is sorted on the server and the second only in the backup, as with --backup-sortieren; this
// third one is only backed up.

const clubAccount = "verein@beispiel.de"

var (
	clubLabel  = "Verein"
	clubFolder = "Ausstellung"
)

// clubMails: the rules know the sender of the first three, and leave them where they are all the same.
var clubMails = []struct {
	folder string
	mail   mail
}{
	{"INBOX", mail{1, "REWE eBon <ebon@rewe.de>", "Dein REWE eBon für das Sommerfest", "Danke für deinen Einkauf. Dein Bon liegt bei.", false}},
	{"INBOX", mail{4, "Epic Games <help@epicgames.com>", "Dein Beleg: Spieleabend", "Vielen Dank für deinen Kauf.", false}},
	{"INBOX", mail{9, "REWE eBon <ebon@rewe.de>", "Dein REWE eBon für die Vernissage", "Danke für deinen Einkauf. Dein Bon liegt bei.", false}},
	{"INBOX", mail{2, "Mira Holt <mira.holt@example.org>", "Wer baut am Montag ab?", "Ich bringe zwei Kisten mit.", false}},
	{"INBOX", mail{6, "Jonas Reuter <jonas.reuter@example.org>", "Texte für die Wandtafeln", "Hier ist die letzte Fassung.", false}},
	{"", mail{12, "Mira Holt <mira.holt@example.org>", "Hängung im großen Saal", "Ich habe die Maße der Wände noch einmal geprüft.", false}}, // in clubFolder
	{"", mail{20, "Jonas Reuter <jonas.reuter@example.org>", "Leihverträge", "Zwei fehlen noch.", false}},
}

// addBackedUp makes the server of the third mailbox and says what belongs into accounts.json.
func addBackedUp(t *ohneTest, v *vault.Vault) (string, map[string]any, error) {
	s := imaptest.Start(t, imaptest.Options{User: clubAccount})
	clubServer = s
	s.Create(t, clubFolder)
	s.CreateMarked(t, draftsFolder, imap.MailboxAttrDrafts)
	for i, m := range clubMails {
		folder := m.folder
		if folder == "" {
			folder = clubFolder
		}
		s.AddAt(t, folder, roh(9300+i, clubAccount, m.mail), time.Now().AddDate(0, 0, -m.mail.tage))
	}
	name := accounts.DeriveName(clubAccount)
	return name, map[string]any{
		"label":  clubLabel,
		"method": accounts.BackupOnly,
		"imap":   map[string]any{"host": s.Host, "port": s.Port, "user": clubAccount},
		"sorter": map[string]any{"enabled": false, "sources": []string{"INBOX"}, "folderPaths": map[string]any{}},
		"backup": map[string]any{"enabled": true},
	}, v.Set(name, imaptest.Password)
}

// sayClub: in English.
func sayClub(say func(...*string)) {
	say(&clubLabel, &clubFolder)
	for i := range clubMails {
		m := &clubMails[i].mail
		say(&m.from, &m.subject, &m.text)
	}
}
