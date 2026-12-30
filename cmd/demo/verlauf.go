package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"mail-tools/internal/accounts"
	"mail-tools/internal/rules"
	"mail-tools/internal/server"
)

// Earlier runs for the page „Postfächer“ (chart and list): the schedule over both accounts every two hours, single mails sorted in between as they came in, and
// a few runs by hand. Only the log knows their mails: undoing such a run finds none of them on the test server.

// Mails sorted per day, [0] is today: a usual day has 50 to 150, some have no run, and yesterday somebody tidied up old mails.
var verlaufTage = []int{41, 2243, 96, 74, 118, 0, 131, 88, 64, 57, 109, 142, 0, 0, 83, 97, 121, 69, 104, 55, 92, 0, 136, 78, 61, 113, 87, 147, 72, 99}

const (
	verlaufUndone = 9    // so many days ago there was a run by hand more, undone right away
	verlaufByHand = 2155 // of those of yesterday, in one run
)

var verlaufError = "Der Mailserver ist nicht erreichbar." // in the night two days ago, twice

type verlaufMail struct{ key, rule, from, subject string }

var verlaufMails = []verlaufMail{
	{"bestellungen", "bestellungen-rewe-kassenzettel", "REWE eBon <ebon@rewe.de>", "Dein REWE eBon vom %s"},
	{"server", "server-proxmox", "Proxmox VE <root@pve.beispiel.de>", "vzdump backup status: backup successful (%s)"},
	{"dev", "dev-github-notifications", "Mira Holt <notifications@github.com>", "Re: [werkstatt/kursplan] Kalender zeigt falschen Monat (%s)"},
	{"lesen", "lesen-tool-newsletter", "Tonwerk Magazin <redaktion@tonwerk.example>", "Die Ausgabe vom %s"},
	{"lesen", "newsletter-list-unsubscribe", "Keramikforum <hallo@keramikforum.example>", "Neue Antworten im Forum, %s"},
	{"spamWerbung", "spam-freispiele", "Casino Royal <bonus@casino-royal.example>", "Nur am %s: 200 Freispiele"},
	{"geld", "geld-dkb-info", "Meine Bank <info@bank.example>", "Ihr Kontoauszug vom %s"},
	{"konten", "konten-linkedin", "Jonas Reuter über LinkedIn <invitations@linkedin.com>", "Einladung vom %s"},
	{"bestellungen", "bestellungen-versand", "Werkstattbedarf Kühn <versand@werkstatt-kuehn.example>", "Versendet am %s"},
	{"lesen", "werbung-shops", "Möbelhaus Lindner <post@moebel-lindner.example>", "Angebote ab %s"},
	{"konten", "konten-google", "Google <no-reply@accounts.google.com>", "Neue Anmeldung am %s"},
	{"spamPhishing", "phishing-fake-dienste", "Paketdienst <x@paket-info.example>", "Ihr Paket vom %s wartet"},
}

var verlaufDate = "2.1." // of a day in their subjects

// verlaufAnlegen writes the log of the moves (dir) and the run history (runs) once; a folder of an earlier demo keeps its own.
func verlaufAnlegen(runs, dir string, folders rules.Folders) error {
	moves := filepath.Join(dir, "moves.jsonl")
	if _, err := os.Stat(moves); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	var log, undone, verlauf bytes.Buffer
	zeile := func(b *bytes.Buffer, v any) {
		enc := json.NewEncoder(b)
		enc.SetEscapeHTML(false)
		enc.Encode(v) // strings and numbers into a buffer: cannot fail
	}
	id := func(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }
	jetzt := time.Now()
	nr := 0
	bewege := func(t time.Time, konto string, n int, between bool) server.LaufSort {
		for range n {
			nr++
			m := verlaufMails[(nr*7+nr/12)%len(verlaufMails)]
			if d := t.YearDay(); nr%(2+d%4) == 0 { // no two days bring the same mix
				m = verlaufMails[d*5%len(verlaufMails)]
			}
			folder, _ := folders.Get(m.key)
			zeile(&log, struct {
				RunID     string `json:"runId"`
				Account   string `json:"account"`
				Source    string `json:"source"`
				Dest      string `json:"dest"`
				Rule      string `json:"rule"`
				MessageID string `json:"messageId"`
				From      string `json:"from"`
				Subject   string `json:"subject"`
				Between   bool   `json:"between,omitempty"`
			}{id(t), konto, "INBOX", strings.Join(folder.Path, "/"), m.rule, fmt.Sprintf("<verlauf-%d@beispiel.de>", nr),
				m.from, fmt.Sprintf(m.subject, t.Format(verlaufDate)), between})
		}
		if n == 0 {
			return server.LaufSort{Account: konto}
		}
		return server.LaufSort{Account: konto, RunID: id(t), Moved: n}
	}
	lauf := func(t time.Time, konto string, n int) server.LaufSort { return bewege(t, konto, n, false) }
	eintrag := func(t time.Time, trigger string, sort ...server.LaufSort) {
		l := server.Lauf{ID: "verlauf-" + id(t), At: id(t), FinishedAt: id(t.Add(time.Minute)), Trigger: trigger, Status: "done", Sort: sort}
		for _, k := range sort {
			if trigger == server.VonZeitplan { // by hand only the mailbox was sorted
				l.Backup = append(l.Backup, server.LaufSicherung{Account: k.Account, Status: "ok", Saved: k.Moved})
			}
		}
		zeile(&verlauf, l)
	}
	erstes, zweites := accounts.DeriveName(demoKonten[0].user), accounts.DeriveName(demoKonten[1].user)
	for tage := len(verlaufTage) - 1; tage >= 0; tage-- {
		n := verlaufTage[tage]
		um := func(stunde, minute int) time.Time {
			return time.Date(jetzt.Year(), jetzt.Month(), jetzt.Day()-tage, stunde, minute, 0, 0, time.Local)
		}
		if n == 0 {
			continue
		}
		t := um(6, 30)
		if tage == verlaufUndone {
			eintrag(t.Add(-time.Hour), server.VonOberflaeche, lauf(t.Add(-time.Hour), erstes, 412))
			zeile(&undone, struct {
				Account  string `json:"account"`
				RunID    string `json:"runId"`
				At       string `json:"at"`
				Total    int    `json:"total"`
				Restored int    `json:"restored"`
			}{erstes, id(t.Add(-time.Hour)), id(t.Add(-50 * time.Minute)), 412, 412})
		}
		if tage == 1 {
			eintrag(um(15, 0), server.VonOberflaeche, lauf(um(15, 0), erstes, verlaufByHand))
			n -= verlaufByHand
		}
		stunden := []int{}
		for h := 0; h < 24 && um(h, 10).Before(jetzt); h += 2 {
			stunden = append(stunden, h)
		}
		for i, h := range stunden {
			t := um(h, 10)
			if tage == 2 && (h == 2 || h == 4) {
				zeile(&verlauf, server.Lauf{ID: "verlauf-" + id(t), At: id(t), FinishedAt: id(t.Add(time.Minute)), Trigger: server.VonZeitplan, Status: "error",
					Errors: []server.LaufFehler{{Step: "sort", Account: zweites, Text: verlaufError}}})
				continue
			}
			teil := 0 // at night there is nothing to move
			if i == len(stunden)-1 {
				teil = n
			} else if h >= 6 {
				teil = n / (len(stunden) - i)
			}
			n -= teil
			if neu := um(h+1, 24+h); h >= 8 && teil > 3 && neu.Before(jetzt) { // a mail that came in between two runs
				teil--
				bewege(neu, erstes, 1, true)
			}
			eintrag(t, server.VonZeitplan, lauf(t, erstes, teil-teil/4), lauf(t.Add(20*time.Second), zweites, teil/4))
		}
	}
	if err := os.WriteFile(runs, verlauf.Bytes(), 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "undone.jsonl"), undone.Bytes(), 0o644); err != nil {
		return err
	}
	return os.WriteFile(moves, log.Bytes(), 0o644)
}
