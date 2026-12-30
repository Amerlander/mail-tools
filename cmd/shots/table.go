package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"path"
	"slices"
	"strings"

	"mail-tools/internal/accounts"
	"mail-tools/internal/lang"
)

// shot is one picture.
type shot struct {
	file    string                                      // in the repository; its name without folder and ending is that of the shot
	demo    string                                      // switches of cmd/demo
	english bool                                        // what it shows
	mac     bool                                        // the page as it is on a Mac (packages/ui/public/system.js), whatever computer takes the picture
	alone   bool                                        // the steps change what other pictures of the same demo show: it gets one of its own
	hash    string                                      // the page to open, after the address of the demo
	before  func(ctx context.Context, dir string) error // for what no step can bring about: gets the data folder of the demo
	window  window
	steps   []step // one after the other; each is waited for
	cut     cut    // zero: the whole window
}

// name is the same for a picture of the guide in both languages.
func (s shot) name() string {
	n := strings.TrimSuffix(path.Base(s.file), path.Ext(s.file))
	if s.english {
		n = strings.TrimSuffix(n, englishEnd)
	}
	return n
}

const englishEnd = "-en" // of the name of an English file

// cut is the part of the page a picture shows: from the upper edge of one element to the lower one of another, as wide as the wider one, with some
// space around. The whole of it has to be in the window.
type cut struct {
	from, to             string
	above, beside, below float64
}

var (
	site  = window{1360, 850, 2}    // site/index.html shows them as 2720×1700
	guide = window{1080, 1600, 1.5} // high enough for the longest page
	wide  = window{1120, 1600, 1.5}
)

const webpQuality = 82

// The product page and the guide each show the same pictures in both languages, so whoever renews one after a change of the program renews the other
// as well.
var shots = slices.Concat(sitePictures(lang.German), guidePictures(lang.German), sitePictures(lang.English), guidePictures(lang.English))

// words picks the one of the language the pictures are taken in.
type words func(german, english string) string

func in(l lang.Language) words {
	return func(german, english string) string {
		if l == lang.English {
			return english
		}
		return german
	}
}

// inLanguage: pictures described for German, in this language.
func inLanguage(l lang.Language, pictures []shot) []shot {
	for i := range pictures {
		if p := &pictures[i]; l == lang.English {
			ext := path.Ext(p.file)
			p.file, p.demo, p.english = strings.TrimSuffix(p.file, ext)+englishEnd+ext, p.demo+" --lang en", true
		}
	}
	return pictures
}

// sitePictures: those of the product page in one language.
func sitePictures(l lang.Language) []shot {
	say := in(l)
	backedUp := see("#leiste-liste", say("gesichert heute", "backed up today"))
	return inLanguage(l, []shot{ // those that only look share one demo
		{file: "site/img/overview.webp", demo: "--benutzt", window: site, steps: []step{
			see("#ansichten h2", say("Absender warten auf dich", "senders are waiting for you")), see("li, tr", say("Töpferhof Lindenau", "Lindenau Pottery")), backedUp}},
		{file: "site/img/rules.webp", demo: "--benutzt", hash: "#sortieren/regeln", window: site, steps: []step{
			see("#gruppen-liste", say("Unbestätigt", "Unconfirmed")), see("#eigene-zeilen", say("museum-lindenau.example", "lindenau-museum.example")), backedUp}},
		{file: "site/img/newsletter.webp", demo: "--benutzt", hash: "#newsletter", window: site, steps: []step{
			see("#ansichten", say("Noch nicht entschieden", "Not decided yet")), backedUp}},
		{file: "site/img/restore.webp", demo: "--benutzt", alone: true, before: loseMails(say), hash: "#archiv/backup", window: site, steps: []step{
			backedUp, click("#restore > summary", ""), click("#wo-start", ""), see("#wo-titel", say("fehlen", "missing")),
			see("#wh-ordner", say("Ordner wählen", "Choose folders")), scroll("#restore", "", 0)}},
		{file: "site/img/transfer.webp", demo: "--benutzt", hash: "#postfaecher?uebertragen", window: site, steps: []step{
			backedUp, click("#ut-vergleichen", ""), see("#ut-vergleichen", say("Neu vergleichen", "Compare again")),
			see("#ansichten h3", say("fehlen in „Privat“", "missing in “Private”")), scroll("#ut-bereich", "", 17)}},
		{file: "site/img/dryrun.webp", demo: "--benutzt", alone: true, hash: "#postfaecher", window: site, steps: []step{
			backedUp, // its two runs have left nothing to sort: undone, the mails are in the inbox again, and the new senders known as such
			click("#lauf-zeilen [data-undo]", ""), click("#dlg-ok", ""), see("#lauf-zeilen tr:nth-child(1)", say("rückgängig gemacht", "undone")),
			click("#lauf-zeilen [data-undo]", ""), click("#dlg-ok", ""), see("#lauf-zeilen tr:nth-child(2)", say("rückgängig gemacht", "undone")),
			open("#postfaecher?sortieren"), click("#btn-dry", ""), see("#btn-apply", say("Mails auf dem Server verschieben", "mails on the server")),
			click("#sort-ergebnis .vg-ordner", say("Unbestätigt", "Unconfirmed")), scroll("#neu-sortieren", "", 17)}}, // it stands beside what the page says of fakes
		{file: "site/img/assistant.webp", demo: "--benutzt", alone: true, hash: "#assistent", window: site, steps: []step{ // it leaves a draft
			backedUp, click("#as-btn-posteingang", ""), see("#as-ende button", say("In einen eigenen Ordner", "Into a folder of its own"))}},
	})
}

// guidePictures: those of the guide in one language.
func guidePictures(l lang.Language) []shot {
	say := in(l)
	pictures := []shot{ // in the assistant one step leads to the next, so each begins anew
		{file: "docs/guide/umziehen.png", demo: "--umzug", alone: true, window: guide, steps: []step{
			see("#um-titel", say("festen Platz", "place to stay")), replace("#um-ordner", `^.*(?=\\Mail-Tools$)`, karla)},
			cut: cut{"#um-form", "#um-form", 12, 12, 12}},
		{file: "docs/guide/vorschlag.png", demo: "--leer", alone: true, window: guide, steps: append(threeAccounts(say, accounts.SortServer, accounts.SortServer),
			click("#er-ki button", say("Vorschlag erstellen", "Get a suggestion")), click("#ansichten a", say("Vorschlag ansehen", "View suggestion")),
			see("#ent-ordner", say("Bestellungen und Belege / Rechnungen", "Orders and receipts / Invoices"))),
			cut: cut{"#t-entwurf", "#ent-gruppen .blatt", 14, 20, 14}},
		{file: "docs/guide/methode.png", demo: "--leer", alone: true, window: guide, steps: append(connect(say, "info@beispiel.de"), asked(say)),
			cut: cut{".er-kopf", "#er-seite .knopf-zeile", 20, 20, 20}},
		{file: "docs/guide/ansehen.png", demo: "--leer", alone: true, window: guide, steps: look(say),
			cut: cut{".er-kopf", "#er-seite .blatt", 20, 20, 14}},
		{file: "docs/guide/vorschlaege.png", demo: "--leer", alone: true, window: wide, steps: suggestions(say),
			cut: cut{".er-kopf", "#er-aktion", 14, 20, 20}},
		{file: "docs/guide/postfaecher.png", demo: "--methoden", alone: true, hash: "#postfaecher", window: guide, steps: []step{
			see("#pf-liste", say("Alles abgeglichen: heute", "Everything matched: today")), see("#pf-liste", say("Zuletzt", "Last run")),
			fill("#zp-abstand", "24"), see("#zp-stand", say("Nächster Lauf", "Next run")), see("#zp-neu", say("Verbindung", "connection")),
			hide("#zp-master")}, // only the demo has a master password
			cut: cut{"#t-postfaecher", "#pf-liste", 14, 16, 14}},
	}
	windows := differentPictures(say, "Windows Hello", karla+`\Mail-Tools\MAIL`)
	mac := differentPictures(say, say("Touch ID oder deinem Mac-Passwort", "Touch ID or your Mac password"), "/Users/karla/Library/Application Support/Mail-Tools/MAIL")
	for i := range mac {
		mac[i].file, mac[i].mac = strings.TrimSuffix(mac[i].file, ".png")+"-mac.png", true
	}
	return inLanguage(l, slices.Concat(pictures, windows, mac))
}

// differentPictures: those of the guide that do not look the same under Windows and on a Mac. What the program itself says there and not the page is
// handed over: what protects the passwords, and where the backup is.
func differentPictures(say words, protection, backup string) []shot {
	return []shot{
		{file: "docs/guide/gmail.png", demo: "--leer", alone: true, window: guide, steps: []step{
			fill("#er-user", "karla@gmail.com"), see("#er-anbieter", say("App-Passwort", "app password")), see("#er-schutz", say("Ändern", "Change")),
			replace("#er-schutz", "Windows Hello", protection)},
			cut: cut{".er-kopf", "#er-form", 20, 20, 20}},
		{file: "docs/guide/wahl.png", demo: "--leer --claude --codex", alone: true, window: guide, // needs Claude Code and Codex installed and signed in; it only asks whether they are
			steps: append(threeAccounts(say, accounts.SortBackup, accounts.BackupOnly), see("#er-ki button", say("Vorschlag erstellen", "Get a suggestion"))),
			cut:   cut{".er-kopf", "#er-wege", 20, 20, 16}},
		{file: "docs/guide/schritte.png", demo: "--leer", alone: true, window: guide, steps: append(suggestions(say),
			click("#er-aktion button", say("Vorschau zeigen", "Show preview")), click("#er-aktion button", say("1.430 Mails verschieben", "Move 1,430 mails")),
			click("#er-seite button", say("Zur Übersicht", "To the overview")), replace("#ue-schritte code", `^.*MAIL$`, backup),
			replace("#ue-schritte", say(`\(.* frei\)`, `\(.* free\)`), say("(123 GB frei)", "(123 GB free)"))),
			cut: cut{"#ue-schritte", "#ue-schritte", 12, 12, 12.5}},
	}
}

// karla: the folder of the invented user, in place of that of whoever takes the pictures.
const karla = `C:\Users\Karla`

func connect(say words, address string) []step {
	return []step{fill("#er-user", address), see("#er-server", say("Mailserver gefunden", "Mail server found")), fill("#er-passwort", "geheim"),
		click("#er-form button", say("Verbinden", "Connect"))}
}

func asked(say words) step {
	return see("#er-titel", say("Was soll mit diesem Postfach geschehen?", "What should happen with this mailbox?"))
}

// with connects a mailbox and answers what is to happen with it.
func with(say words, address string, method accounts.Method) []step {
	return append(connect(say, address), asked(say), click("#er-m-"+string(method), ""), click("#er-seite button", say("Weiter", "Continue")))
}

// threeAccounts, the second and third with these methods.
func threeAccounts(say words, second, third accounts.Method) []step {
	another := click("#er-seite button", say("Weiteres Postfach verbinden", "Connect another mailbox"))
	return slices.Concat(with(say, "info@beispiel.de", accounts.SortServer), []step{another}, with(say, "privat@beispiel.de", second), []step{another}, with(say, "neu@beispiel.de", third),
		[]step{see("#er-titel", say("3 Postfächer verbunden", "3 mailboxes connected"))})
}

func look(say words) []step {
	return append(with(say, "info@beispiel.de", accounts.SortServer), click("#er-seite button", say("Selbst einrichten", "Set it up myself")),
		see("#er-titel", say("1.840 Mails im Posteingang", "1,840 mails in the inbox")))
}

func suggestions(say words) []step {
	return append(look(say), click("#er-seite button", say("Vorschläge ansehen", "View suggestions")),
		see("#er-titel", say("Was soll Mail-Tools sortieren?", "What should Mail-Tools sort?")))
}

// step is something to do or to wait for in the page: js is tried until it is true (page.js).
type step struct{ what, js string }

//go:embed page.js
var helpers string

func newStep(what, function string, args ...any) step {
	list, _ := json.Marshal(args)
	return step{what, "shots." + function + "(..." + string(list) + ")"}
}

func named(selector, text string) string {
	if text == "" {
		return selector
	}
	return fmt.Sprintf("%s with “%s”", selector, text)
}

// see waits until an element is visible and contains the text.
func see(selector, text string) step {
	return newStep("waiting for "+named(selector, text), "see", selector, text)
}

// click also waits until the button can be pressed. Its text has to be all it says.
func click(selector, text string) step {
	return newStep("clicking "+named(selector, text), "click", selector, text)
}

func fill(selector, value string) step {
	return newStep("filling in "+selector, "fill", selector, value)
}

// open goes to another page of the program.
func open(hash string) step {
	return newStep("opening "+hash, "open", hash)
}

// scroll puts the element y below the upper edge of the window.
func scroll(selector, text string, y int) step {
	return newStep("scrolling to "+named(selector, text), "scroll", selector, text, y)
}

// hide takes away what only the demo shows.
func hide(selector string) step {
	return newStep("hiding "+selector, "hide", selector)
}

// replace puts other words in place of what the pattern finds, for what depends on the computer.
func replace(selector, pattern, words string) step {
	return newStep("replacing "+pattern+" in "+selector, "replace", selector, pattern, words)
}
