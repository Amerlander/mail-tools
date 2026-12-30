// Package provider knows what some mail providers want before a program may sign in: a password of its own for programs, or IMAP
// switched on in the settings of the mailbox. It is said in the chosen language, to be shown as it is.
//
// The steps follow the help pages of the providers (checked in December 2026) and name no more menu items than needed, because
// those change.
package provider

import (
	"regexp"
	"strings"

	"mail-tools/internal/lang"
)

// Provider is one that wants something special.
type Provider struct {
	Name  string   `json:"name"`
	Need  string   `json:"need"`  // a sentence, shown before the password is asked for
	Steps []string `json:"steps"` // how to get there
	Link  string   `json:"link,omitempty"`

	Blocked bool `json:"blocked,omitempty"` // no way in: Mail-Tools lacks the sign-in it wants

	refused string // what a refused sign-in means here
	host    *regexp.Regexp
}

func again() string { return lang.T("Danach hier noch einmal „Verbinden“.") }

func imapSwitch(name, page string) []string {
	return []string{
		lang.T("Im Browser bei %s anmelden (%s) und in den Einstellungen von „E-Mail“ den Punkt „POP3/IMAP Abruf“ öffnen.", name, page),
		lang.T("„POP3 und IMAP Zugriff erlauben“ anhaken und speichern."),
		lang.T("Ist bei %s die Zwei-Faktor-Anmeldung an: in den Sicherheitseinstellungen ein anwendungsspezifisches Passwort anlegen und hier statt des normalen eintragen.", name),
		again(),
	}
}

// providers are said in the chosen language, so they are made anew each time.
func providers() []Provider {
	return []Provider{
		{
			Name: "Microsoft", host: regexp.MustCompile(`(^|\.)(office365|outlook|hotmail|live)\.com$`), Blocked: true,
			Need: lang.T("Outlook.com, Hotmail und Microsoft 365 lassen Programme nur über eine Anmeldung herein, die Mail-Tools nicht beherrscht. Ein Passwort würde abgelehnt, auch ein App-Passwort."),
			Steps: []string{
				lang.T("Mit einem Postfach bei einem anderen Anbieter anfangen."),
				lang.T("Oder neue Mails in den Einstellungen von Outlook an ein solches Postfach weiterleiten und dort sortieren lassen."),
			},
		},
		{
			Name: "Gmail", host: regexp.MustCompile(`(^|\.)(gmail|googlemail)\.com$`),
			Need: lang.T("Gmail nimmt hier nicht dein Google-Passwort, sondern ein App-Passwort."),
			Steps: []string{
				lang.T("Im Google-Konto die „Bestätigung in zwei Schritten“ einschalten, falls sie noch aus ist."),
				lang.T("Die Seite „App-Passwörter“ öffnen und eins mit dem Namen „Mail-Tools“ anlegen. Google zeigt 16 Buchstaben."),
				lang.T("Die 16 Buchstaben hier als Passwort einfügen."),
			},
			Link:    "https://myaccount.google.com/apppasswords",
			refused: lang.T("Google hat die Anmeldung abgelehnt. Hier gilt nur ein App-Passwort, nicht dein Google-Passwort."),
		},
		{
			Name: "iCloud", host: regexp.MustCompile(`(^|\.)(me|icloud|mac)\.com$`),
			Need: lang.T("iCloud nimmt hier nicht dein Apple-Passwort, sondern ein app-spezifisches Passwort."),
			Steps: []string{
				lang.T("Beim Apple Account anmelden und „Anmeldung und Sicherheit“ öffnen."),
				lang.T("Unter „App-spezifische Passwörter“ eins mit dem Namen „Mail-Tools“ anlegen."),
				lang.T("Es hier als Passwort einfügen."),
			},
			Link:    "https://account.apple.com",
			refused: lang.T("Apple hat die Anmeldung abgelehnt. Hier gilt nur ein app-spezifisches Passwort, nicht dein Apple-Passwort."),
		},
		{
			Name: "Yahoo", host: regexp.MustCompile(`(^|\.)(yahoo|aol)\.(com|de)$`),
			Need: lang.T("Yahoo und AOL nehmen hier nicht dein normales Passwort, sondern ein App-Passwort."),
			Steps: []string{
				lang.T("Im Browser anmelden und in den Kontoeinstellungen die „Kontosicherheit“ öffnen."),
				lang.T("Dort ein App-Passwort mit dem Namen „Mail-Tools“ erstellen."),
				lang.T("Es hier als Passwort einfügen."),
			},
			refused: lang.T("Der Anbieter hat die Anmeldung abgelehnt. Hier gilt nur ein App-Passwort, nicht dein normales Passwort."),
		},
		{
			Name: "T-Online", host: regexp.MustCompile(`(^|\.)t-online\.de$`),
			Need: lang.T("T-Online nimmt hier nicht das Passwort deines Telekom-Logins, sondern ein eigenes „Passwort für E-Mail-Programme“."),
			Steps: []string{
				lang.T("Im Kundencenter der Telekom anmelden und die Einstellungen zu Login und Sicherheit öffnen."),
				lang.T("Ein „Passwort für E-Mail-Programme“ festlegen."),
				lang.T("Es hier als Passwort eintragen."),
			},
			refused: lang.T("T-Online hat die Anmeldung abgelehnt. Hier gilt nur das „Passwort für E-Mail-Programme“, nicht das des Telekom-Logins."),
		},
		{
			Name: "GMX", host: regexp.MustCompile(`(^|\.)gmx\.(net|de|com|at|ch)$`),
			Need:    lang.T("Bei GMX muss der Zugriff über IMAP eingeschaltet sein."),
			Steps:   imapSwitch("GMX", "gmx.net"),
			refused: lang.T("GMX hat die Anmeldung abgelehnt: Entweder stimmt das Passwort nicht, oder der Zugriff über IMAP ist noch ausgeschaltet."),
		},
		{
			Name: "WEB.DE", host: regexp.MustCompile(`(^|\.)web\.de$`),
			Need:    lang.T("Bei WEB.DE muss der Zugriff über IMAP eingeschaltet sein."),
			Steps:   imapSwitch("WEB.DE", "web.de"),
			refused: lang.T("WEB.DE hat die Anmeldung abgelehnt: Entweder stimmt das Passwort nicht, oder der Zugriff über IMAP ist noch ausgeschaltet."),
		},
	}
}

// For finds the provider by its IMAP server, nil if it wants nothing special that is known here.
func For(host string) *Provider {
	host = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	list := providers()
	for i := range list {
		if list[i].host.MatchString(host) {
			return &list[i]
		}
	}
	return nil
}

// Why a server refused the sign-in, as far as it says so (imapx.Refusal)
const (
	Refused     = "auth"         // password or name wrong, or anything a server does not want to tell
	AppPassword = "app-password" // it wants a password made for programs
	ImapOff     = "imap-off"     // IMAP is switched off for this mailbox
)

// Refusal: what a refused sign-in means and what to do, for the provider of host. reason is one of the above.
func Refusal(host, reason string) (text string, steps []string, link string) {
	p := For(host)
	if p == nil {
		p = &Provider{refused: lang.T("Der Mailserver hat die Anmeldung abgelehnt: Adresse oder Passwort stimmt nicht."), Steps: []string{
			lang.T("Das Passwort prüfen: Es ist das deines Postfachs. Am einfachsten im Browser beim Anbieter damit anmelden."),
			lang.T("Manche Anbieter verlangen für Programme ein eigenes „App-Passwort“, vor allem mit Zwei-Faktor-Anmeldung."),
			lang.T("Bei manchen muss IMAP in den Einstellungen des Postfachs erst eingeschaltet werden."),
		}}
	}
	switch reason {
	case AppPassword:
		if For(host) == nil {
			return lang.T("Der Anbieter verlangt für Programme ein eigenes „App-Passwort“."), []string{
				lang.T("Im Browser beim Anbieter anmelden und in den Sicherheitseinstellungen ein App-Passwort anlegen."),
				lang.T("Es hier statt des normalen Passworts eintragen.")}, ""
		}
	case ImapOff:
		if For(host) == nil || p.Name == "Gmail" {
			return lang.T("Der Zugriff über IMAP ist in diesem Postfach ausgeschaltet."), []string{
				lang.T("Im Browser beim Anbieter anmelden und in den Einstellungen des Postfachs IMAP einschalten. Bei einem Konto der Firma oder Schule kann das nur deren Verwaltung."),
				again()}, ""
		}
		return lang.T("Der Zugriff über IMAP ist in diesem Postfach ausgeschaltet."), p.Steps, p.Link
	}
	return p.refused, p.Steps, p.Link
}

var appGroups = regexp.MustCompile(`^[a-z]{4}([\s\x{a0}]+[a-z]{4}){3}$`)

// CleanPassword takes the gaps out of an app password as Google shows it, in four groups of four letters.
func CleanPassword(host, password string) string {
	if p := For(host); p != nil && p.Name == "Gmail" && appGroups.MatchString(strings.TrimSpace(password)) {
		return strings.Map(func(r rune) rune {
			if r >= 'a' && r <= 'z' {
				return r
			}
			return -1
		}, password)
	}
	return password
}
