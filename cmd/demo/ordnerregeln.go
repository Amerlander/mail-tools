package main

import (
	"fmt"
	"os"

	"mail-tools/internal/rules"
)

// --ordner-regeln: rules for folders. What a customer writes goes to „Kunde Muster“, and a rule for that folder sends the invoices on. „Zur Buchhaltung“
// and „Bitte einsortieren“ are folders the owner drags mails into: the first one still waits for a rule, the second one can become the default folder.
// Of the mails in „Kunde Muster“ two are older than 30 days, for a rule that clears them out to „Archiv“.

const customer = "Muster GmbH <buero@muster-gmbh.example>"

var customerDomain = "muster-gmbh.example"

var ( // in English with --lang en (english.go)
	customerFolder  = "Kunde Muster"
	customerInvoice = "Rechnung"
	booksFolder     = "Zur Buchhaltung"
	inFolder        = "Bitte einsortieren"
	oldFolder       = "Archiv"
)

// folderMails go into the first account, by their folder.
var folderMails = []struct {
	folder *string // nil: the inbox, once the rules are there and --benutzt has made its runs
	mail
}{
	{nil, mail{0, customer, "Rechnung 1042: Schalen für die Kantine", "Vielen Dank, die Rechnung hängt an.", false}},
	{nil, mail{0, customer, "Rechnung 1043: Vasen", "Vielen Dank, die Rechnung hängt an.", false}},
	{nil, mail{1, customer, "Neue Maße für die Schalen", "Bitte zwei Zentimeter höher.", false}},
	{nil, mail{1, "Töpferhof Lindenau <kurse@toepferhof-lindenau.example>", "Rechnung 88: Drehkurs im Herbst", "Vielen Dank, die Rechnung hängt an.", false}}, // for the sentence the stand-in of the assistant understands
	{&customerFolder, mail{12, customer, "Muster für die Glasur", "Das dunkle Blau gefällt uns am besten.", false}},
	{&customerFolder, mail{38, customer, "Termin für die Abholung", "Donnerstag gegen zehn passt gut.", false}},
	{&customerFolder, mail{45, customer, "Anfrage: Schalen für die Kantine", "Wir brauchen 40 Schalen, was würden sie kosten?", false}},
	{&booksFolder, mail{3, "Werkstattbedarf Kühn <rechnung@werkstatt-kuehn.example>", "Rechnung 2311: Glasuren", "Vielen Dank für Ihren Einkauf.", false}},
	{&booksFolder, mail{9, "Druckerei Sommer <buero@druckerei-sommer.example>", "Rechnung Plakate", "50 Plakate, wie besprochen.", false}},
	{&booksFolder, mail{21, "Stadtwerke Lindenau <service@stadtwerke-lindenau.example>", "Ihr Abschlag für November", "Wir buchen 62 Euro ab.", false}},
	{&inFolder, mail{2, "REWE eBon <ebon@rewe.de>", "Dein REWE eBon vom 2.10.", "Danke für deinen Einkauf. Dein Bon liegt bei.", false}},
	{&inFolder, mail{4, customer, "Rechnung 1037: Teller", "Vielen Dank, die Rechnung hängt an.", false}},
}

// folderPrepare adds the mails that lie in a folder to those of the first account.
func folderPrepare() {
	here := demoKonten[0].ordner
	here[customerFolder] = nil
	for _, m := range folderMails {
		if m.folder != nil {
			here[*m.folder] = append(here[*m.folder], m.mail)
		}
	}
}

// folderRules makes the target folder and the two rules of the chain, as on the page „Regeln“, and lets the customer write.
func folderRules(t *ohneTest, port int, token string) error {
	for i, m := range folderMails {
		if m.folder == nil {
			firstServer.Add(t, "INBOX", roh(9200+i, demoKonten[0].user, m.mail))
		}
	}
	api := newDemoAPI(port, token)
	var da []rules.OwnRule
	if err := api.frage("GET", "/api/regeln/eigene", nil, &da); err != nil {
		return fmt.Errorf("--ordner-regeln: %w", err)
	}
	for _, r := range da {
		if r.In != "" {
			return nil // an earlier demo's folder (--dir)
		}
	}
	for _, f := range []rules.FolderEdit{
		{Name: customerFolder, Icon: "projekt", Color: "tuerkis", Group: "bestellungen"},
		{Name: oldFolder, Icon: "ordner", Color: "grau", Group: "bestellungen"},
	} {
		f.Do = rules.NewFolder
		if err := api.frage("POST", "/api/regeln/zielordner", f, nil); err != nil {
			return fmt.Errorf("--ordner-regeln: %w", err)
		}
	}
	var targets struct {
		Folders []struct{ Key, Name string }
	}
	if err := api.frage("GET", "/api/regeln/zielordner", nil, &targets); err != nil {
		return fmt.Errorf("--ordner-regeln: %w", err)
	}
	key := ""
	for _, f := range targets.Folders {
		if f.Name == customerFolder {
			key = f.Key
		}
	}
	for _, r := range []rules.OwnRule{
		{Folder: key, Conditions: []rules.Condition{{Field: "from", Value: customerDomain}}},
		{Folder: "rechnungen", In: customerFolder, Conditions: []rules.Condition{{Field: "subject", Value: customerInvoice}}},
	} {
		if err := api.frage("POST", "/api/regeln/eigene", r, nil); err != nil {
			return fmt.Errorf("--ordner-regeln: %w", err)
		}
	}
	fmt.Fprintf(os.Stderr, "--ordner-regeln: Regeln für „%s“ angelegt. „%s“ und „%s“ haben noch keine\n", customerFolder, booksFolder, inFolder)
	return nil
}
