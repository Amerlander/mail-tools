package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"mail-tools/internal/accounts"
	"mail-tools/internal/rules"
)

// --gewachsen: rules that have been there for years, for „Regeln optimieren“. One never gets a mail because the one before it takes them all, one is for an
// event that is over, and one also takes the invoices of a shop, which the owner has moved by hand every time. The log begins 13 months ago.

const (
	ruleShop     = "eigene:toepferbedarf-winkler"
	ruleMagazine = "eigene:keramikmagazin"
)

const grownRules = `{
  "rules": [
    { "id": "` + ruleShop + `", "folder": "lesen", "when": { "from": "toepferbedarf-winkler.example" } },
    { "id": "` + ruleMagazine + `", "folder": "lesen", "when": { "from": "keramikmagazin.example" } },
    { "id": "eigene:kunstmarkt-2024", "folder": "bestellungen", "when": { "subject": "Kunstmarkt 2024" } },
    { "id": "eigene:keramikmagazin-redaktion", "folder": "dev", "when": { "from": "redaktion@keramikmagazin.example" } }
  ]
}
`

const (
	shop     = "Töpferbedarf Winkler <post@toepferbedarf-winkler.example>"
	magazine = "Keramikmagazin <redaktion@keramikmagazin.example>"
)

var grownMails = []mail{
	{3, shop, "Neue Tone im Herbst", "Drei neue Massen für die Drehscheibe.", false},
	{12, shop, "Glasuren im Angebot", "Bis Monatsende alle Glasuren günstiger.", false},
	{25, shop, "Tag der offenen Werkstatt", "Wir zeigen unsere neuen Öfen.", false},
	{4, shop, "Rechnung 3120: Steinzeugton", "Vielen Dank für Ihren Einkauf. Die Rechnung hängt an.", false},
	{16, shop, "Rechnung 3077: Glasur Seladon", "Vielen Dank für Ihren Einkauf. Die Rechnung hängt an.", false},
	{31, shop, "Rechnung 2991: Drehwerkzeug", "Vielen Dank für Ihren Einkauf. Die Rechnung hängt an.", false},
	{47, shop, "Rechnung 2954: Ofenplatten", "Vielen Dank für Ihren Einkauf. Die Rechnung hängt an.", false},
	{6, magazine, "Heft 11: Salzbrand", "Das neue Heft ist da.", false},
	{36, magazine, "Heft 10: Raku im Garten", "Das neue Heft ist da.", false},
}

// grownLate arrives after the runs, so that a dry run has something to sort.
var grownLate = []mail{
	{0, shop, "Rechnung 3168: Porzellanmasse", "Vielen Dank für Ihren Einkauf. Die Rechnung hängt an.", false},
	{0, shop, "Tonpaket zum halben Preis", "Ton, Glasur und Werkzeug in einem Paket.", false},
	{0, magazine, "Heft 12: Brennen mit Holz", "Das neue Heft ist da.", false},
}

// grownPrepare: the own rules lie beside the rule folder, as before there was one, so that it takes them in with its first version.
func grownPrepare(dir string) error {
	demoKonten[0].ordner["INBOX"] = append(demoKonten[0].ordner["INBOX"], grownMails...)
	if _, err := os.Stat(filepath.Join(dir, "rules")); !errors.Is(err, fs.ErrNotExist) {
		return err // of an earlier demo
	}
	// The group against spam is on, so that there are quiet rules that have to stay.
	return errors.Join(os.WriteFile(filepath.Join(dir, rules.OwnFileName), []byte(grownRules), 0o644),
		os.WriteFile(filepath.Join(dir, rules.ChoiceFileName), []byte(`{ "groups": { "spam": true } }`+"\n"), 0o644))
}

// grownHistory puts older runs before the history of verlaufAnlegen: a mail of the shop and one of the magazine every month.
func grownHistory(dir string, folders rules.Folders) error {
	file := filepath.Join(dir, "moves.jsonl")
	recent, err := os.ReadFile(file)
	if err != nil || bytes.Contains(recent, []byte(ruleShop)) {
		return err
	}
	var log bytes.Buffer
	enc := json.NewEncoder(&log)
	enc.SetEscapeHTML(false)
	folder, _ := folders.Get("lesen")
	for month := 13; month >= 2; month-- {
		at := time.Now().AddDate(0, -month, 0)
		for i, m := range []verlaufMail{{"", ruleShop, shop, "Neues im %s"}, {"", ruleMagazine, magazine, "Heft vom %s"}} {
			if err := enc.Encode(map[string]string{"runId": at.UTC().Format("2006-01-02T15:04:05.000Z"), "account": accounts.DeriveName(demoKonten[0].user), "source": "INBOX",
				"dest": strings.Join(folder.Path, "/"), "rule": m.rule, "messageId": fmt.Sprintf("<gewachsen-%d-%d@beispiel.de>", month, i), "from": m.from,
				"subject": fmt.Sprintf(m.subject, at.Format("1.2006"))}); err != nil {
				return err
			}
		}
	}
	return os.WriteFile(file, append(log.Bytes(), recent...), 0o644)
}

// grownCorrect moves the invoices of the shop by hand, as with „Falscher Ordner“, and lets more mails arrive.
func grownCorrect(t *ohneTest, port int, token string) error {
	api := newDemoAPI(port, token)
	account := accounts.DeriveName(demoKonten[0].user)
	var runs []struct{ Account, RunID string }
	if err := api.frage("GET", "/api/sorter/runs", nil, &runs); err != nil {
		return err
	}
	moved := 0
	for _, r := range runs {
		if r.Account != account {
			continue
		}
		var list []struct {
			Mails []struct {
				Rule, Subject, MessageID string
				ByHand                   any
			}
		}
		if err := api.frage("GET", "/api/sorter/runs/mails?run="+url.QueryEscape(r.Account+"|"+r.RunID), nil, &list); err != nil {
			return err
		}
		for _, x := range list {
			for _, m := range x.Mails {
				if m.Rule != ruleShop || m.ByHand != nil || !strings.HasPrefix(m.Subject, "Rechnung") {
					continue
				}
				if err := api.frage("POST", "/api/sorter/korrektur", map[string]string{"account": r.Account, "runId": r.RunID, "messageId": m.MessageID, "folder": "rechnungen"}, nil); err != nil {
					return fmt.Errorf("--gewachsen: %w", err)
				}
				moved++
			}
		}
	}
	for i, m := range grownLate {
		firstServer.Add(t, "INBOX", roh(9100+i, demoKonten[0].user, m))
	}
	fmt.Fprintf(os.Stderr, "--gewachsen: %d Rechnungen von Hand verschoben, %d neue Mails im Posteingang. Jetzt „Assistent › Regeln optimieren“\n", moved, len(grownLate))
	return nil
}
