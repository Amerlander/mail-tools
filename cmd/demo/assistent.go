package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"mail-tools/internal/assistant"
	"mail-tools/internal/assistant/standin"
)

// demoAssistenten: the stand-in, which takes its time so that one can follow it, or the real Claude Code and Codex with the sign-in of whoever runs the
// demo (--claude, --codex, or both to choose from). All work on the invented mails of the demo. ohne: both, as they answer where they are not installed.
// fallen: the page the stand-in builds about a draft tries what no such page may do (--fallen). schnell: the stand-in does not take its time (--ki-regeln).
func demoAssistenten(claude, codex, ohne, fallen, schnell bool) (out []assistant.Program) {
	if ohne {
		return []assistant.Program{nichtDa{&assistant.Claude{}, assistant.ErrMissing}, nichtDa{&assistant.Codex{}, assistant.ErrNoCodex}}
	}
	if claude {
		out = append(out, &assistant.Claude{})
	}
	if codex {
		out = append(out, &assistant.Codex{})
	}
	if out == nil {
		pace := 1200 * time.Millisecond
		if schnell {
			pace = 0
		}
		out = append(out, &standin.Program{Pace: pace, Traps: fallen})
	}
	return out
}

type nichtDa struct {
	assistant.Program
	err error
}

func (nichtDa) Installed() bool               { return false }
func (n nichtDa) Ready(context.Context) error { return n.err }
func (n nichtDa) Run(context.Context, assistant.Job, func(assistant.Event)) error {
	return n.err
}

// vieleAbsender: n mails as they gather over years, for --voll: to measure what the assistant uses for a large mailbox. A few senders write often, most
// of them hardly ever, and next to nobody has a rule.
func vieleAbsender(n int) []mail {
	oft := []mail{ // the frequent ones: newsletters, shops, notices, clubs
		{from: "Gartenwelt Rundbrief <news@gartenwelt-rundbrief.example>", subject: "Gartentipps der Woche %d"},
		{from: "Fahrplan Regionalverkehr <info@regionalverkehr-nord.example>", subject: "Fahrplanänderung Linie %d"},
		{from: "Backstube Ahrens <post@backstube-ahrens.example>", subject: "Brot der Woche %d"},
		{from: "Forum Holzwerken <noreply@forum-holzwerken.example>", subject: "Neue Antwort im Thema „Werkbank %d“"},
		{from: "Webshop Farbenfroh <service@farbenfroh-shop.example>", subject: "Bestellbestätigung Nr. %d"},
		{from: "Webshop Farbenfroh <service@farbenfroh-shop.example>", subject: "Deine Bestellung %d wurde verschickt"},
		{from: "Serverwache <alarm@serverwache.example>", subject: "Prüfung %d: alles in Ordnung"},
		{from: "Sportverein Lindenau <verteiler@sv-lindenau.example>", subject: "Training und Spiele, Woche %d"},
		{from: "Kursplattform Lernzeit <kurse@lernzeit.example>", subject: "Neue Lektion %d ist online"},
		{from: "Stadtteilbibliothek <ausleihe@bibliothek-ost.example>", subject: "Leihfrist endet bald, Ausweis %d"},
		{from: "Stromnetz Nord <rechnung@stromnetz-nord.example>", subject: "Ihre Abschlagsrechnung %d"},
		{from: "Reiseblog Fernweh <hallo@fernweh-blog.example>", subject: "Reisebrief Nr. %d"},
	}
	const vorn = "Anna Bernd Carla Doris Emil Frieda Gustav Hanna Ida Jonas Karl Lena Moritz Nora Otto Paula"
	out := make([]mail, n)
	for i := range out {
		var m mail
		switch x := i * 7919 % 100; {
		case x < 60: // the more in front, the more often
			m = oft[(x*x/300)%len(oft)]
			m.subject = fmt.Sprintf(m.subject, i+1)
		case x < 85: // some hundred firms that write now and then
			k := (i*31 + x) % 400
			art := []string{"Praxis", "Werkstatt", "Verlag", "Hotel", "Verein", "Agentur", "Handel", "Studio"}[k%8]
			m = mail{from: fmt.Sprintf("%s Nr. %d <kontakt@firma-%d.example>", art, k, k), subject: fmt.Sprintf([]string{"Ihr Termin am %d.", "Angebot %d", "Rückfrage zu Vorgang %d", "Neuigkeiten, Ausgabe %d"}[i%4], i%28+1)}
		default: // people
			k := (i*17 + x) % 900
			name := strings.Fields(vorn)[k%16]
			m = mail{from: fmt.Sprintf("%s Beispiel <%s%d@privat-%d.example>", name, name, k, k), subject: []string{"Sonntag?", "Kurze Frage", "Danke!", "Bilder vom Ausflug", "Können wir telefonieren?"}[i%5]}
		}
		m.tage, m.text = 1+i%900, "Beispieltext."
		out[i] = m
	}
	return out
}
