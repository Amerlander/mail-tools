package main

import (
	netmail "net/mail"
	"slices"
	"strings"
)

// The demo in English (--lang en): not only the interface, which the program itself translates, but also the invented mails, their senders and the
// folders, for the pictures of the English product page. The program names the folders its rules sort into (rules.Source.NameFolders). Only the mails every demo has; those of --leer, --gewachsen, --doppelt, --mails and the
// like, and what stands in the attachments, stay German.
//
// What it says in English stands here by its German text, as in the catalogs of the program. A sender is a whole „Name <address>“, and the domain in
// its address takes the place of the German one everywhere, in the notes of the mail provider and in the signatures.

// speakEnglish changes the tables of the demo, before anything is made of them. It names the texts that have no English one here.
func speakEnglish() (missing []string) {
	say := func(texts ...*string) {
		for _, s := range texts {
			switch e, ok := inEnglish[*s]; {
			case *s == "" || ok && e == "": // nothing to say, or English already
			case ok:
				*s = e
			default:
				missing = append(missing, *s)
			}
		}
	}
	var domains []string // old, new, …
	for german, english := range inEnglish {
		g, err1 := netmail.ParseAddress(german)
		e, err2 := netmail.ParseAddress(english)
		if err1 == nil && err2 == nil && domain(g.Address) != domain(e.Address) {
			domains = append(domains, domain(g.Address), domain(e.Address))
		}
	}
	inDomains := strings.NewReplacer(domains...)
	technical := func(texts ...*string) {
		for _, s := range texts {
			*s = inDomains.Replace(*s)
		}
	}
	sayMail := func(m *mail) { say(&m.from, &m.subject, &m.text) }

	for i := range demoKonten {
		k := &demoKonten[i]
		say(&k.label)
		folders := map[string][]mail{}
		for name, mails := range k.ordner {
			for j := range mails {
				sayMail(&mails[j])
			}
			say(&name)
			folders[name] = mails
		}
		k.ordner = folders
	}
	for i := range demoGone {
		sayMail(&demoGone[i])
	}
	for i := range demoSortFiled {
		sayMail(&demoSortFiled[i].mail)
		say(&demoSortFiled[i].to)
	}
	sayMail(&demoSortKept)
	say(&archiveFolder)
	sayClub(say)
	sayOldStock(sayMail)
	for i := range demoSortNew {
		sayMail(&demoSortNew[i].mail)
	}
	for i := range demoChecked {
		technical(&demoChecked[i].signer)
		sayMail(&demoChecked[i].mail)
	}
	for i := range demoOlder {
		sayMail(&demoOlder[i])
	}
	for i := range demoOld {
		sayMail(&demoOld[i].mail)
	}
	for i := range demoPDFs {
		say(&demoPDFs[i].folder)
		sayMail(&demoPDFs[i].mail)
	}
	for i := range demoNewsletter {
		l := &demoNewsletter[i]
		say(&l.from, &l.folder)
		for j := range l.subjects {
			say(&l.subjects[j])
		}
	}
	for i := range demoUnsubscribed {
		say(&demoUnsubscribed[i])
	}
	for i := range demoNeu {
		technical(&demoNeu[i].results)
		sayMail(&demoNeu[i].mail)
	}
	for _, list := range []([]signedMail){demoSigns, demoKnown} {
		for i := range list {
			technical(&list[i].results, &list[i].header)
			sayMail(&list[i].mail)
		}
	}
	for i := range demoSpam {
		say(&demoSpam[i].folder)
		technical(&demoSpam[i].results)
		sayMail(&demoSpam[i].mail)
	}
	for i := range demoSignIn {
		sayMail(&demoSignIn[i].mail)
	}
	for i := range demoRead {
		sayMail(&demoRead[i].mail)
	}
	for i := range demoDated {
		sayMail(&demoDated[i].mail)
	}
	sayMail(&demoOhneID)
	sayMail(&demoReplyTo)
	say(&demoReplyAt)
	for i := range verlaufMails {
		say(&verlaufMails[i].from, &verlaufMails[i].subject)
	}
	verlaufDate = "2 January"
	say(&verlaufError)
	for i := range demoRules {
		for j := range demoRules[i].Conditions {
			c := &demoRules[i].Conditions[j]
			if technical(&c.Value); !strings.HasSuffix(c.Value, ".example") {
				say(&c.Value)
			}
		}
	}
	technical(&customerDomain)
	for i := range folderMails {
		sayMail(&folderMails[i].mail)
	}
	for _, folder := range []*string{&customerFolder, &customerInvoice, &booksFolder, &inFolder, &oldFolder, &deletedFolder, &invoicesFolder, &houseFolder, &houseFolders[0], &houseFolders[1], &draftsFolder, &trashFolder} {
		say(folder)
	}
	for i := range demoTidied {
		x := &demoTidied[i]
		say(&x.sender, &x.from, &x.to, &x.copy)
	}
	for name, mails := range demoTwice {
		if e := inEnglish[name]; e != "" {
			delete(demoTwice, name)
			demoTwice[e] = mails
		}
	}

	slices.Sort(missing)
	return slices.Compact(missing)
}

// inEnglish: "" where the German demo speaks English already.
var inEnglish = map[string]string{
	// accounts and folders; those the rules sort into as internal/lang/en.json names them
	"Info": "", "Privat": "Private",
	"INBOX": "", "Spam": "", "Lesen": "Reading", "Bestellungen und Belege": "Orders and receipts", "Benachrichtigungen": "Notifications",
	"Archiv": "Archive", "Rechnungen": "Invoices", "Gesendet": "Sent", "Entwürfe": "Drafts", "Töpferhof": "Pottery", "Familie": "Family", "Reisen": "Travel",
	"Haus": "House", "Garten": "Garden", "Heizung": "Heating", "Papierkorb": "Trash",

	// senders
	"REWE eBon <ebon@rewe.de>":                                          "",
	"Epic Games <help@epicgames.com>":                                   "",
	"Epic Games <help@acct.epicgames.com>":                              "",
	"Proxmox VE <root@pve.beispiel.de>":                                 "",
	"Karla Sommer <notifications@github.com>":                           "",
	"Mira Holt <notifications@github.com>":                              "",
	"GitHub <noreply@github.com>":                                       "",
	"Bosch Hausgeräte <info@bosch-home.com>":                            "Bosch Home <info@bosch-home.com>",
	"Karla Sommer über LinkedIn <invitations@linkedin.com>":             "Karla Sommer via LinkedIn <invitations@linkedin.com>",
	"Jonas Reuter über LinkedIn <invitations@linkedin.com>":             "Jonas Reuter via LinkedIn <invitations@linkedin.com>",
	"Anna Berger <anna.berger@example.org>":                             "",
	"PayPal Service <service@konto-pruefung.example>":                   "PayPal Service <service@account-check.example>",
	"Casino Royal <bonus@casino-royal.example>":                         "",
	"Töpferhof Lindenau <kurse@toepferhof-lindenau.example>":            "Lindenau Pottery <courses@lindenau-pottery.example>",
	"Steuerbüro Hansen <kanzlei@example.org>":                           "Hansen Tax Office <office@example.org>",
	"Werkstattbedarf Kühn <rechnung@werkstatt-kuehn.example>":           "Kuehn Tool Supply <billing@kuehn-tools.example>",
	"Werkstattbedarf Kühn <versand@werkstatt-kuehn.example>":            "Kuehn Tool Supply <shipping@kuehn-tools.example>",
	"Stadtwerke Lindenau <service@stadtwerke-lindenau.example>":         "Lindenau Power <service@lindenau-power.example>",
	"Druckerei Sommer <buero@druckerei-sommer.example>":                 "Sommer Printing <office@sommer-printing.example>",
	"Info <info@beispiel.de>":                                           "",
	"Privat <privat@beispiel.de>":                                       "Private <privat@beispiel.de>",
	"Lisa <lisa@example.org>":                                           "",
	"Scribe Team <hello@scribehow.com>":                                 "",
	"Google Search Console Team <sc-noreply@google.com>":                "",
	"Google <no-reply@accounts.google.com>":                             "",
	"Mail Delivery System <MAILER-DAEMON@mail.beispiel.de>":             "",
	"Oma <oma@example.org>":                                             "Grandma <grandma@example.org>",
	"Bahn Reiseservice <buchung@example.org>":                           "Railway Travel <booking@example.org>",
	"Stadtbücherei Lindenau <ausleihe@stadtbuecherei-lindenau.example>": "Lindenau City Library <loans@lindenau-library.example>",
	"Turnverein Lindenau <halle@turnverein-lindenau.example>":           "Lindenau Gymnastics Club <hall@lindenau-gymnastics.example>",
	"Praxis Weber <termin@zahnarzt-weber.example>":                      "Weber Dental Practice <appointments@weber-dental.example>",
	"Fahrrad Kruse <werkstatt@fahrrad-kruse.example>":                   "Kruse Bikes <workshop@kruse-bikes.example>",
	"Gartenfreunde Süd <vorstand@gartenfreunde-sued.example>":           "South Side Gardeners <board@south-side-gardeners.example>",
	"Musikschule Lindenau <buero@musikschule-lindenau.example>":         "Lindenau Music School <office@lindenau-music.example>",
	"Kino am Markt <karten@kino-am-markt.example>":                      "Market Square Cinema <tickets@market-square-cinema.example>",
	"Schreinerei Holm <post@schreinerei-holm.example>":                  "Holm Joinery <mail@holm-joinery.example>",
	"Kita Regenbogen <leitung@kita-regenbogen.example>":                 "Rainbow Nursery <head@rainbow-nursery.example>",
	"Paketdienst Nord <info@paketdienst-nord.example>":                  "Parcel North <info@parcel-north.example>",
	"Umfrage Zentrum <team@umfrage-zentrum.example>":                    "Survey Centre <team@survey-centre.example>",
	"Chor Lindenau <chor@chor-lindenau.example>":                        "Lindenau Choir <choir@lindenau-choir.example>",
	"Heizungsbau Petersen <buero@heizungsbau-petersen.example>":         "Petersen Heating <office@petersen-heating.example>",
	"Haustechnik Lorenz <buero@lorenz-haustechnik.example>":             "Lorenz Home Systems <office@lorenz-home-systems.example>",
	"Energie-Bonus <kontakt@energie-bonus.example>":                     "Energy Bonus <contact@energy-bonus.example>",
	"Gewinnspiel <info@gewinn.example>":                                 "Prize Draw <info@prize-draw.example>",
	"Tonwerk Magazin <redaktion@tonwerk.example>":                       "Kiln & Clay <editors@kiln-and-clay.example>",
	"Reiseportal Fernweh <angebote@fernweh.example>":                    "Faraway Travel <offers@faraway-travel.example>",
	"Technikmarkt Volt <news@volt-markt.example>":                       "Volt Electronics <news@volt-electronics.example>",
	"Möbelhaus Lindner <post@moebel-lindner.example>":                   "Lindner Furniture <mail@lindner-furniture.example>",
	"Stadtbücherei <rundbrief@buecherei.example>":                       "City Library <newsletter@city-library.example>",
	"Ölmühle Sorrento <angebot@oelmuehle-sorrento.example>":             "Sorrento Oil Mill <offers@sorrento-oil-mill.example>",
	"Gartenwelt <info@gartenwelt.example>":                              "Garden World <info@garden-world.example>",
	"Weinkontor Seidel <wein@weinkontor.example>":                       "Seidel Wines <wine@seidel-wines.example>",
	"Museum Lindenau <kasse@museum-lindenau.example>":                   "Lindenau Museum <desk@lindenau-museum.example>",
	"Dachprofi Direkt <team@dachprofi-direkt.example>":                  "Roof Pros Direct <team@roof-pros-direct.example>",
	"Hörgeräte Studie <studie@hoeren-heute.example>":                    "Hearing Aid Study <study@hearing-today.example>",
	"Bank Lindenau <service@bank-lindenau.example>":                     "Lindenau Bank <service@lindenau-bank.example>",
	"Baumann Elektrotechnik <no-reply@strandhotel-duene.example>":       "Baumann Electrical <no-reply@dune-beach-hotel.example>",
	"Steuerkanzlei Falk <no-reply@belegversand.example>":                "Falk Tax Advisers <no-reply@document-dispatch.example>",
	"Handwerk heute <no-reply@post-verteiler.example>":                  "Craft Today <no-reply@mail-dispatch.example>",
	"Cloud-Speicher <support@grosshandel-west.example>":                 "Cloud Storage <support@wholesale-west.example>",
	"Schuhhaus Aktuell <kontakt@baum-laden.example>":                    "Shoe House <contact@tree-shop.example>",
	"Keramik Athen <info@keramik-athen.example>":                        "Athens Ceramics <info@athens-ceramics.example>",
	"DHL Paketshop Kühn <laden@werkstatt-kuehn.example>":                "DHL Parcel Shop Kuehn <shop@kuehn-tools.example>",
	"DHL Paketshop <info@zustell-west.example>":                         "DHL Parcel Shop <info@delivery-west.example>",
	"PayPal <service@paypal.de>":                                        "",
	"Trading 212 <no-reply@info.trading212.com>":                        "",
	"netcup <mail@netcup.de>":                                           "",
	"ChatGPT <noreply@tm.openai.com>":                                   "",
	"Buhl <noreply@buhl.de>":                                            "",
	"Kickstarter <no-reply@kickstarter.com>":                            "",
	"Canva <no-reply@account.canva.com>":                                "",
	"IKEA <no.reply@ikea.com>":                                          "",
	"Decathlon <noreply@services.decathlon.de>":                         "",
	"Duolingo <hello@duolingo.com>":                                     "",
	"Disney+ <disneyplus@mail.disneyplus.com>":                          "",
	"Lichtblick Streaming <service@lichtblick-streaming.example>":       "Bright Side Streaming <service@bright-side-streaming.example>",
	"Hosting Nordlicht <kundenservice@hosting-nordlicht.example>":       "Northern Lights Hosting <support@northern-lights-hosting.example>",
	"Notizblock <sicherheit@notizblock.example>":                        "Notepad <security@notepad.example>",
	"Terminplaner <konto@terminplaner.example>":                         "Day Planner <account@day-planner.example>",
	"Kulturhaus Lindenau <rundbrief@kulturhaus-lindenau.example>":       "Lindenau Arts Centre <newsletter@lindenau-arts.example>",
	"Anmeldung <anmeldung@kulturhaus-lindenau.example>":                 "Registration <registration@lindenau-arts.example>",
	"Keramikforum <hallo@keramikforum.example>":                         "Ceramics Forum <hello@ceramics-forum.example>",
	"Speicher zu Hause <nas@speicher.fritz.box>":                        "Home Storage <nas@storage.fritz.box>",
	"Inkasso Nord <forderung@inkasso-nord.example>":                     "Northern Collections <claims@northern-collections.example>",
	"Geschäftsführung <chef@beispiel.de>":                               "Management <chef@beispiel.de>",
	"Reisewelt <angebote@reisewelt.example>":                            "Travel World <offers@travel-world.example>",
	"Meine Bank <info@bank.example>":                                    "My Bank <info@bank.example>",
	"Paketdienst <x@paket-info.example>":                                "Parcel Service <x@parcel-info.example>",

	// the third account of --methoden
	"Verein": "Club", "Ausstellung": "Exhibition", "Mira Holt <mira.holt@example.org>": "", "Jonas Reuter <jonas.reuter@example.org>": "",
	"Dein Beleg: Spieleabend": "Your receipt: game night", "Dein REWE eBon für die Vernissage": "Your REWE eBon for the opening",
	"Wer baut am Montag ab?": "Who takes the show down on Monday?", "Ich bringe zwei Kisten mit.": "I will bring two boxes.",
	"Texte für die Wandtafeln": "Texts for the wall panels", "Hier ist die letzte Fassung.": "Here is the final version.",
	"Hängung im großen Saal": "Hanging in the large hall", "Ich habe die Maße der Wände noch einmal geprüft.": "I have checked the size of the walls again.",
	"Leihverträge": "Loan agreements", "Zwei fehlen noch.": "Two are still missing.",

	// --altbestand
	"Notizen aus der Werkstattrunde": "Notes from the studio meeting", "Hier sind die Notizen von gestern.": "Here are the notes from yesterday.",
	"Fotos vom Kurs": "Photos of the course", "Die besten habe ich ausgesucht.": "I have picked the best ones.",
	"Frage zum Brennplan": "Question about the firing plan", "Passt der Donnerstag noch?": "Does Thursday still work?",
	"Schlüssel für das Lager": "Key for the storeroom", "Er liegt im Büro.": "It is in the office.",

	// the first account
	"Dein REWE eBon vom 12.10.": "Your REWE eBon of 12 October", "Danke für deinen Einkauf. Dein Bon liegt bei.": "Thank you for shopping with us. Your receipt is attached.",
	"Dein REWE eBon für den Ausflug": "Your REWE eBon for the outing", "Dein REWE eBon für den Workshop": "Your REWE eBon for the workshop", "Dein REWE eBon von heute": "Your REWE eBon of today", "Dein REWE eBon: Zahlung offen": "Your REWE eBon: payment due",
	"Dein Beleg: Rennspiel": "Your receipt: racing game", "Dein Beleg: Erweiterung": "Your receipt: expansion", "Frühlingsangebote im Shop": "Spring offers in the shop",
	"REWE eBon <ebon@rewe-kundenkonto.example>": "REWE eBon <ebon@rewe-account.example>",
	"Dein REWE eBon für das Sommerfest":         "Your REWE eBon for the summer party", "Dein REWE eBon für den Kurstag": "Your REWE eBon for the course day",
	"Re: [werkstatt/kursplan] Farben für die Kursarten (PR #7)": "Re: [studio/timetable] Colours for the kinds of courses (PR #7)",
	"Dein Beleg von Epic Games":                                 "Your Epic Games receipt", "Vielen Dank für deinen Kauf.": "Thank you for your purchase.",
	"backup successful": "", "vzdump backup status (pve.beispiel.de): backup successful": "", "Die Sicherung ist fertig.": "The backup is finished.",
	"Re: [werkstatt/kursplan] Druckansicht (PR #41)": "Re: [studio/timetable] Print view (PR #41)", "Sieht gut aus.": "Looks good.",
	"Jetzt -20 % im Shop": "Now 20% off in the shop", "Nur diese Woche: 20 % auf alles.": "This week only: 20% off everything.",
	"Ihr Ersatzteil ist unterwegs": "Your spare part is on its way", "Der Türgriff kommt am Donnerstag.": "The door handle arrives on Thursday.",
	"Ihr Ersatzteil: Liefertermin geändert": "Your spare part: new delivery date", "Der Türgriff kommt erst am Freitag.": "The door handle will not arrive until Friday.",
	"Karla hat Ihre Einladung angenommen": "Karla accepted your invitation", "Sie sind jetzt vernetzt.": "You are now connected.",
	"Anfrage: Workshop im November": "Request: workshop in November",
	"Hallo, hätten Sie im November Zeit für einen Workshop?\n\nViele Grüße\nAnna Berger": "Hello, would you have time for a workshop in November?\n\nBest wishes\nAnna Berger",
	"Ihr Konto wurde eingeschränkt":                                "Your account has been limited",
	"Bitte bestätigen Sie Ihre Daten.":                             "Please confirm your details.",
	"Nur heute: 200 Freispiele":                                    "Today only: 200 free spins",
	"Jetzt einlösen.":                                              "Redeem now.",
	"Brenntermin am Freitag":                                       "Firing on Friday",
	"Der Ofen ist am Freitag voll belegt.":                         "The kiln is full on Friday.",
	"Neue Glasuren sind da":                                        "New glazes are in",
	"Drei neue Farben stehen im Regal.":                            "Three new colours are on the shelf.",
	"Kurs am Samstag: noch zwei Plätze":                            "Course on Saturday: two places left",
	"Wer möchte noch mitmachen?":                                   "Who would like to join?",
	"Ihre Schalen sind gebrannt":                                   "Your bowls have been fired",
	"Abholung ab Dienstag.":                                        "Ready to collect from Tuesday.",
	"Werkstatt am Montag geschlossen":                              "Studio closed on Monday",
	"Ab Dienstag sind wir wieder da.":                              "We are back on Tuesday.",
	"Tonbestellung im Herbst":                                      "Clay order in autumn",
	"Bitte bis Monatsende melden.":                                 "Please let us know by the end of the month.",
	"Termine der offenen Werkstatt":                                "Open studio dates",
	"Jeden zweiten Donnerstag ab 18 Uhr.":                          "Every other Thursday from 6 pm.",
	"Unterlagen für die Steuererklärung":                           "Documents for the tax return",
	"Bitte schicken Sie uns die Belege bis Ende des Monats.":       "Please send us the receipts by the end of the month.",
	"Angebot Workshop Frühjahr":                                    "Quote for the spring workshop",
	"Anbei unser Angebot.":                                         "Our quote is attached.",
	"Rechnung 2207: Drehscheibe":                                   "Invoice 2207: potter's wheel",
	"Vielen Dank für Ihren Einkauf. Die Rechnung zur Drehscheibe.": "Thank you for your purchase. The invoice for the potter's wheel.",
	"Ihre Jahresabrechnung Strom":                                  "Your annual electricity bill",
	"Ihre Jahresabrechnung: 742 Euro, Guthaben 38 Euro.":           "Your annual bill: 742 euros, 38 euros in credit.",
	"Rechnung 1984: Brennofen":                                     "Invoice 1984: kiln",
	"Die Rechnung zum Brennofen, Garantie 5 Jahre.":                "The invoice for the kiln, 5 years of warranty.",
	"Rechnung Flyer Kursprogramm":                                  "Invoice for course flyers",
	"500 Flyer, wie besprochen.":                                   "500 flyers, as discussed.",
	"Re: Anfrage: Workshop im November":                            "Re: Request: workshop in November",
	"Gern, der 14.11. würde passen.":                               "Gladly, 14 November would suit me.",

	// the second account
	"Fotos vom Wochenende": "Photos from the weekend", "Hier sind die Fotos vom Ausflug!": "Here are the photos of our trip!",
	"Documentation that writes itself is here.": "", "Try our new feature.": "",
	"Traffic der Google-Suche für beispiel.de überwachen": "Monitor Google Search traffic for beispiel.de", "Ihre Website in der Google-Suche.": "Your website in Google Search.",
	"Undelivered Mail Returned to Sender": "", "This is the mail system. Your message could not be delivered.": "",
	"Brenntermin verschoben auf Samstag": "Firing moved to Saturday", "Der Ofen ist erst am Samstag frei.": "The kiln is not free until Saturday.",
	"Dein Platz im Kurs am Mittwoch": "Your place in the Wednesday course", "Wir freuen uns auf dich.": "We look forward to seeing you.",
	"Glasur nachbestellt": "Glaze reordered", "Das Blau ist nächste Woche wieder da.": "The blue will be back next week.",
	"Anmeldung zum Drehkurs": "Signed up for the throwing course", "Du bist dabei, wir beginnen um 18 Uhr.": "You are in, we start at 6 pm.",
	"Kursprogramm im Sommer": "Summer courses", "Drehen, Glasieren, Brennen.": "Throwing, glazing, firing.",
	"Wie geht es dir?": "How are you?", "Kommst du am Sonntag zum Kaffee?": "Are you coming for coffee on Sunday?",
	"Ihre Reiseverbindung nach Hamburg": "Your journey to Hamburg", "Hin- und Rückfahrt, 2 Personen.": "Return trip, 2 people.",
	"Re: Wie geht es dir?": "Re: How are you?", "Gut, ich bringe Kuchen mit!": "Fine, and I'll bring cake!",
	"Ihre Vormerkung liegt bereit": "Your reserved book is ready", "Sie können das Buch bis Samstag abholen.": "You can collect the book until Saturday.",
	"Halle am Donnerstag geschlossen": "Hall closed on Thursday", "Das Training fällt aus.": "There is no training.",
	"Ihr Termin am Montag um 9 Uhr": "Your appointment on Monday at 9", "Bitte bringen Sie Ihre Karte mit.": "Please bring your card.",
	"Ihr Rad ist fertig": "Your bike is ready", "Neue Bremsen und eine neue Kette.": "New brakes and a new chain.",
	"Arbeitseinsatz am Samstag": "Working day on Saturday", "Treffpunkt ist um 10 Uhr am Tor.": "We meet at the gate at 10.",
	"Vorspiel im Januar": "Recital in January", "Die Probe ist am Abend davor.": "The rehearsal is the evening before.",
	"Ihre Karten für Freitag": "Your tickets for Friday", "Reihe 7, Plätze 4 und 5.": "Row 7, seats 4 and 5.",
	"Ihr Regal: Maße bestätigt": "Your shelf: measurements confirmed", "Wir liefern in drei Wochen.": "We deliver in three weeks.",
	"Elternabend am Mittwoch": "Parents' evening on Wednesday", "Beginn ist um 19 Uhr.": "We start at 7 pm.",
	"Ihr Paket wartet: 2,99 Euro offen": "Your parcel is waiting: €2.99 due", "Bitte zahlen Sie die Gebühr heute noch.": "Please pay the fee today.",
	"Ihre Meinung ist 50 Euro wert": "Your opinion is worth €50", "Nur fünf Fragen.": "Only five questions.",
	"Noten für das Sommerkonzert": "Scores for the summer concert", "Die Noten liegen im Probenraum.": "The scores are in the rehearsal room.",
	"Öffnungszeiten im Herbst": "Opening hours in autumn", "Ab Montag gelten die neuen Zeiten.": "The new hours apply from Monday.",
	"Danke für Ihren Besuch": "Thank you for your visit", "Bis zum nächsten Mal.": "See you next time.",
	"Ihr Angebot vom Herbst": "Your quote from autumn",
	"Guten Tag,\n\nanbei unser Angebot für Ihr Dach.\n\nHeizungsbau Petersen": "Hello,\n\nour quote for your roof is attached.\n\nPetersen Heating",

	// with PDFs
	"Ihr Angebot 4711": "Your quote 4711",
	"Guten Tag,\n\nanbei wie besprochen unser Angebot.\n\nMit freundlichen Grüßen\nHaustechnik Lorenz": "Hello,\n\nas discussed, our quote is attached.\n\nKind regards\nLorenz Home Systems",
	"Fragen zum Haus": "Questions about the house", "Hallo Anna, meine Fragen im Anhang.": "Hello Anna, my questions are attached.",
	"Re: Fragen zum Haus": "Re: Questions about the house", "Antworten im Anhang. Viele Grüße, Anna": "Answers attached. Best wishes, Anna",
	"Ihre Unterlagen liegen bereit": "Your documents are ready", "Bitte öffnen Sie den Anhang.": "Please open the attachment.",
	"Sie haben gewonnen": "You have won", "Details im Anhang.": "Details attached.",
	"Datenblatt": "Data sheet", "Das Datenblatt im Anhang.": "The data sheet is attached.",
	"Lageplan": "Site plan", "Der Lageplan als Scan.": "The site plan as a scan.",

	// newsletters
	"Glasuren im Winter: 12 Rezepte": "Winter glazes: 12 recipes", "Zu Besuch in fünf Werkstätten": "A visit to five studios",
	"Porzellan gießen, Schritt für Schritt": "Casting porcelain, step by step", "Der neue Brennofen im Test": "The new kiln, tested",
	"Raku im Garten": "Raku in the garden", "Ton richtig lagern": "How to store clay",
	"Letzte Plätze: Lissabon ab 89 Euro": "Last seats: Lisbon from €89", "Dein Herbst am Meer": "Your autumn by the sea", "Städtereisen unter 100 Euro": "City breaks under €100",
	"Akkuschrauber zum Vereinspreis": "Cordless drills at club prices", "Nur heute: 20 % auf Leuchten": "Today only: 20% off lamps",
	"Regale für die Werkstatt": "Shelves for the workshop", "Sofas: neue Farben": "Sofas: new colours", "Lesungen im Januar": "Readings in January",
	"Re: [werkstatt/kursplan] Kalender zeigt falschen Monat": "Re: [studio/timetable] Calendar shows the wrong month",
	"[werkstatt/kursplan] Druckansicht (PR #41)":             "[studio/timetable] Print view (PR #41)",
	"[werkstatt/kursplan] Neue Version 2.3":                  "[studio/timetable] New version 2.3",
	"Öl zum halben Preis":                                    "Olive oil, half price", "Nur noch heute": "Last day today",
	"Ihr Startguthaben": "Your welcome bonus", "200 Freispiele warten": "200 free spins are waiting",
	"Tulpen jetzt setzen": "Plant your tulips now", "Hochbeete im Angebot": "Raised beds on offer", "Winterschutz für Rosen": "Winter care for roses",
	"Rotweine zum Fest": "Red wines for the holidays", "Neu aus der Pfalz": "New from the Palatinate",

	// new senders, and what gives a mail away
	"Ihre Anfrage zur Ausstellung": "Your question about the exhibition",
	"Guten Tag,\n\ngern zeigen wir Ihre Schalen im Frühjahr. Wann passt Ihnen ein Gespräch?\n\nMuseum Lindenau": "Hello,\n\nwe would love to show your bowls in spring. When could we talk?\n\nLindenau Museum",
	"Ihr Dach, unser Preis": "Your roof, our price", "Nur noch wenige Plätze in Ihrer Region.": "Only a few places left in your area.",
	"Haben Sie es gesehen?": "Did you see it?", "Wir haben Ihnen gestern geschrieben.": "We wrote to you yesterday.",
	"Testpersonen in Ihrer Nähe": "Testers near you", "Machen Sie mit.": "Take part.",
	"Neue Nachricht in Ihrem Postfach": "New message in your mailbox",
	demoBankHTML: strings.NewReplacer("Ihre Bank Lindenau", "Your Lindenau Bank", "Bank Lindenau", "Lindenau Bank", "Sehr geehrter Kunde,", "Dear customer,",
		"in Ihrem Postfach liegt eine neue Nachricht. Bitte melden Sie sich innerhalb von 24 Stunden an, sonst wird Ihr Zugang gesperrt.",
		"there is a new message in your mailbox. Please sign in within 24 hours, or your access will be blocked.",
		"Jetzt anmelden", "Sign in now", "bank-lindenau.anmeldung-24.example", "lindenau-bank.sign-in-24.example", "anmeldung-24.example", "sign-in-24.example").Replace(demoBankHTML),
	"Glasur für den Brennofen": "Glaze for the kiln", "Hallo, welche Glasur nehmt ihr gerade?\n\nAnna": "Hello, which glaze are you using at the moment?\n\nAnna",
	"Rechnung 2026-4471": "Invoice 2026-4471",
	"Sehr geehrte Damen und Herren,\n\nanbei erhalten Sie unsere Rechnung mit der Bitte um Ausgleich.\n\nBaumann Elektrotechnik GmbH": "Dear Sir or Madam,\n\nplease find our invoice attached and settle it at your earliest convenience.\n\nBaumann Electrical Ltd",
	"Rechnung 2026-0193": "Invoice 2026-0193",
	"Sehr geehrte Damen und Herren,\n\nanbei erhalten Sie unsere Rechnung mit der Bitte um Ausgleich.\n\nSteuerkanzlei Falk": "Dear Sir or Madam,\n\nplease find our invoice attached and settle it at your earliest convenience.\n\nFalk Tax Advisers",
	"Rechnung Einladungskarten": "Invoice for invitation cards",
	"Hallo, die Karten sind fertig, die Rechnung hängt an.\n\nDruckerei Sommer":                             "Hello, the cards are done, the invoice is attached.\n\nSommer Printing",
	"Rechnung schreiben leicht gemacht":                                                                     "Writing an invoice made easy",
	"Fünf Tipps für Selbstständige.":                                                                        "Five tips for the self-employed.",
	"Ihre 50 GB sind zu 99 % voll und werden bald gesperrt":                                                 "Your 50 GB are 99% full and will be blocked soon",
	"Bestätigen Sie Ihre Zahlungsdaten, sonst werden Ihre Fotos gelöscht.":                                  "Confirm your payment details, or your photos will be deleted.",
	"Wärme genau dort, wo Sie sie brauchen":                                                                 "Warmth right where you need it",
	"Komfort das ganze Jahr über, nur heute zum halben Preis.\n\nhttps://пример.baum-laden.example/angebot": "Comfort all year round, half price today only.\n\nhttps://пример.tree-shop.example/offer",
	"Workshop": "",
	"Αγαπητή Mira,\n\nτο πρόγραμμα του εργαστηρίου είναι εδώ:\nhttps://κεραμική.example/programm\n\nΜε εκτίμηση\nΕλένη": "",
	"Dein Paket liegt bei uns": "Your parcel is here with us",
	"Hallo, dein Paket ist da. Wir haben bis 18 Uhr offen.\n\nWerkstattbedarf Kühn mit DHL Paketshop": "Hello, your parcel has arrived. We are open until 6 pm.\n\nKuehn Tool Supply with DHL Parcel Shop",
	"Das Haus meines Onkels": "My uncle's house",
	"Hallo Mira,\n\ndurch die Erbschaft gehört das Haus jetzt mir. Behandle das bitte noch streng vertraulich.\n\nAnna": "Hello Mira,\n\nthrough the inheritance the house is mine now. Please keep this strictly confidential for now.\n\nAnna",
	"Zollgebühr offen": "Customs fee due", "Bitte zahlen Sie 2,99 Euro.": "Please pay €2.99.",
	"Ihr Paket wartet": "Your parcel is waiting", "Bitte bestätigen Sie Ihre Adresse.": "Please confirm your address.",

	// with --datum
	"Uhren Outlet <angebote@uhren-outlet.example>": "Watch Outlet <offers@watch-outlet.example>",
	"Luxusuhren ab 250 Euro":                       "Luxury watches from €250", "Nur noch wenige Stück.": "Only a few left.",
	"Zollstelle <info@paket-zollstelle.example>": "Customs Desk <info@parcel-customs.example>",
	"Offene Gebühren zu Ihrer Sendung":           "Fees due for your shipment", "Bitte zahlen Sie die Gebühren heute noch.": "Please pay the fees today.",
	"Gartenverein Sonnenhang <vorstand@sonnenhang.example>": "Sunny Slope Garden Club <board@sunny-slope.example>",
	"Einladung zum Hoffest":                                 "Invitation to the summer party", "Wer hilft beim Aufbau?": "Who helps to set up?",

	// in spam and in the trash
	"Schlüssel für die Werkstatt": "Key to the studio",
	"Hallo Mira,\n\nich lege dir den Schlüssel am Freitag in den Briefkasten.\n\nAnna":  "Hello Mira,\n\nI'll put the key in your letterbox on Friday.\n\nAnna",
	"Ihre Bestellung liegt zur Abholung bereit":                                         "Your order is ready to collect",
	"Guten Tag,\n\nder Ton ist da. Wir haben bis 18 Uhr offen.\n\nWerkstattbedarf Kühn": "Hello,\n\nthe clay is here. We are open until 6 pm.\n\nKuehn Tool Supply",
	"Lieferverzug beim weißen Ton":                                                      "White clay delayed",
	"Guten Tag,\n\nder weiße Ton kommt erst nächste Woche.\n\nWerkstattbedarf Kühn":     "Hello,\n\nthe white clay will not arrive until next week.\n\nKuehn Tool Supply",
	"Festplatte 2 meldet Fehler":                                                        "Disk 2 reports errors", "Die Festplatte in Schacht 2 meldet Lesefehler. Bitte tauschen.": "The disk in bay 2 reports read errors. Please replace it.",
	"Letzte Mahnung: Rechnung 88213":                                                               "Final reminder: invoice 88213",
	"Bitte überweisen Sie 249,90 Euro noch heute auf das Konto im Anhang.":                         "Please transfer €249.90 to the attached account today.",
	"Dringend: Überweisung heute noch":                                                             "Urgent: transfer needed today",
	"Bitte überweise heute 4.800 Euro an unseren neuen Lieferanten. Ich bin in einer Besprechung.": "Please transfer €4,800 to our new supplier today. I am in a meeting.",
	"Ich habe Zugriff auf dein Gerät":                                                              "I have access to your device", "Zahle in Bitcoin, sonst veröffentliche ich alles.": "Pay in Bitcoin, or I will publish everything.",
	"Neue Bankverbindung": "New bank details", "Hallo, bitte überweise ab jetzt auf mein neues Konto.\n\nAnna": "Hello, please use my new account for transfers from now on.\n\nAnna",
	"Bitte Zählerstand ablesen": "Please read your meter", "Bitte melden Sie uns Ihren Zählerstand bis Monatsende.": "Please send us your meter reading by the end of the month.",
	"Workshop: neuer Beginn 17 Uhr":                                       "Workshop: now starting at 5 pm",
	"Hallo Mira,\n\nwir fangen eine Stunde früher an. Passt das?\n\nAnna": "Hello Mira,\n\nwe are starting an hour earlier. Does that suit you?\n\nAnna",
	"Katalog Herbst": "Autumn catalogue", "Unser neuer Katalog ist da.": "Our new catalogue is out.",
	"Last Minute ans Meer": "Last minute to the sea", "Nur noch wenige Plätze.": "Only a few places left.",

	// signing in, and what is filed once it was read
	"Verifizierungscode zum Zurücksetzen des PayPal-Passworts": "Verification code to reset your PayPal password",
	"Ihr Code lautet 482 913. Er gilt 15 Minuten.":             "Your code is 482 913. It is valid for 15 minutes.",
	"Your verification code":                                   "", "Your code is 730 164.": "",
	"Anforderung Passwort CCP": "Password request CCP",
	"Über diesen Link vergeben Sie ein neues Passwort: https://www.netcup.de/passwort": "Use this link to set a new password: https://www.netcup.de/password",
	"Epic Games - Email Verification": "", "Confirm your address: https://www.epicgames.com/verify": "",
	"Dein ChatGPT-Code lautet 615 204": "Your ChatGPT code is 615 204", "Gib diesen Code ein, um dich anzumelden.": "Enter this code to sign in.",
	"G-482913 ist dein Google-Bestätigungscode": "G-482913 is your Google verification code", "Gib den Code niemandem weiter.": "Do not share this code with anyone.",
	"[GitHub] Please verify your device": "", "Verify your device: https://github.com/sessions/verified-device": "",
	"Bitte bestätigen Sie Ihre E-Mail-Adresse":                                                       "Please confirm your email address",
	"Über diesen Link bestätigen Sie Ihre Adresse: https://www.buhl.de/bestaetigen":                  "Use this link to confirm your address: https://www.buhl.de/confirm",
	"358 204 is your Kickstarter sign-in code":                                                       "",
	"Enter this code to sign in.":                                                                    "",
	"Dein Anmelde-Code lautet 640 117":                                                               "Your sign-in code is 640 117",
	"Gib den Code ein, um dich anzumelden.":                                                          "Enter the code to sign in.",
	"Bitte bestätige deine E-Mail-Adresse":                                                           "Please confirm your email address",
	"Über diesen Link bestätigst du deine Adresse: https://www.ikea.com/bestaetigen":                 "Use this link to confirm your address: https://www.ikea.com/confirm",
	"Aktiviere dein Decathlon-Konto":                                                                 "Activate your Decathlon account",
	"Über diesen Link aktivierst du dein Konto: https://www.decathlon.de/aktivieren":                 "Use this link to activate your account: https://www.decathlon.de/activate",
	"Dein Code für 40 % Rabatt auf Super Duolingo":                                                   "Your code for 40% off Super Duolingo",
	"Löse den Code bis Sonntag ein.":                                                                 "Redeem the code by Sunday.",
	"Neues Login bei Disney+":                                                                        "New login to Disney+",
	"Ein neues Gerät hat sich bei deinem Konto angemeldet.":                                          "A new device signed in to your account.",
	"Neue Anmeldung bei Ihrem PayPal-Konto":                                                          "New sign-in to your PayPal account",
	"Sie haben sich gerade angemeldet.":                                                              "You just signed in.",
	"Dein Abo wurde gekündigt":                                                                       "Your subscription has been cancelled",
	"Dein Abo endet zum Monatsende.":                                                                 "Your subscription ends at the end of the month.",
	"Bestätigung Ihrer Kündigung":                                                                    "Confirmation of your cancellation",
	"Wir bestätigen Ihre Kündigung. Ihr Vertrag endet zum 31. Januar.":                               "We confirm your cancellation. Your contract ends on 31 January.",
	"Dein Passwort wurde geändert":                                                                   "Your password was changed",
	"Du warst das nicht? Dann melde dich bei uns.":                                                   "That wasn't you? Then get in touch with us.",
	"Neue Anmeldung bei deinem Notizblock-Konto":                                                     "New sign-in to your Notepad account",
	"Ein neues Gerät hat sich angemeldet.":                                                           "A new device has signed in.",
	"Dein Konto wurde gesperrt":                                                                      "Your account has been locked",
	"Bitte melde dich bei uns.":                                                                      "Please get in touch with us.",
	"Dein Beleg über 0,00 Euro":                                                                      "Your receipt for €0.00",
	"Vielen Dank für deinen kostenlosen Kauf.":                                                       "Thank you for your free purchase.",
	"Offene Ateliers: Wer macht mit?":                                                                "Open studios: who is taking part?",
	"Am 21. November öffnen die Ateliers.\n\nMeldet euch bis Monatsende, wenn ihr dabei sein wollt.": "The studios open on 21 November.\n\nLet us know by the end of the month if you want to take part.",

	// the history, %s is a day
	"Dein REWE eBon vom %s": "Your REWE eBon of %s", "vzdump backup status: backup successful (%s)": "",
	"Re: [werkstatt/kursplan] Kalender zeigt falschen Monat (%s)": "Re: [studio/timetable] Calendar shows the wrong month (%s)",
	"Die Ausgabe vom %s": "The issue of %s", "Neue Antworten im Forum, %s": "New replies in the forum, %s", "Nur am %s: 200 Freispiele": "Only on %s: 200 free spins",
	"Ihr Kontoauszug vom %s": "Your bank statement of %s", "Einladung vom %s": "Invitation of %s", "Versendet am %s": "Shipped on %s",
	"Angebote ab %s": "Offers from %s", "Neue Anmeldung am %s": "New sign-in on %s", "Ihr Paket vom %s wartet": "Your parcel of %s is waiting",

	"Der Mailserver ist nicht erreichbar.": "The mail server cannot be reached.",

	// the rules of --benutzt
	"Handwerk heute": "Craft Today",

	// --ordner-regeln
	"Kunde Muster": "Customer Sample", "Rechnung": "Invoice", "Zur Buchhaltung": "For bookkeeping", "Bitte einsortieren": "Please sort",
	customer:                          "Sample Ltd <office@sample-ltd.example>",
	"Rechnung 88: Drehkurs im Herbst": "Invoice 88: wheel course in autumn",
	"Rechnung 1042: Schalen für die Kantine": "Invoice 1042: bowls for the canteen", "Rechnung 1043: Vasen": "Invoice 1043: vases", "Rechnung 1037: Teller": "Invoice 1037: plates",
	"Vielen Dank, die Rechnung hängt an.": "Thank you, the invoice is attached.",
	"Neue Maße für die Schalen":           "New size for the bowls", "Bitte zwei Zentimeter höher.": "Two centimetres higher, please.",
	"Muster für die Glasur": "Samples for the glaze", "Das dunkle Blau gefällt uns am besten.": "We like the dark blue best.",
	"Termin für die Abholung": "Date for the pick-up", "Donnerstag gegen zehn passt gut.": "Thursday at about ten suits us.",
	"Anfrage: Schalen für die Kantine": "Request: bowls for the canteen", "Wir brauchen 40 Schalen, was würden sie kosten?": "We need 40 bowls, what would they cost?",
	"Rechnung 2311: Glasuren": "Invoice 2311: glazes", "Vielen Dank für Ihren Einkauf.": "Thank you for your purchase.",
	"Rechnung Plakate": "Invoice for posters", "50 Plakate, wie besprochen.": "50 posters, as discussed.",
	"Ihr Abschlag für November": "Your instalment for November", "Wir buchen 62 Euro ab.": "We will debit €62.",
	"Dein REWE eBon vom 2.10.": "Your REWE eBon of 2 October",
}
