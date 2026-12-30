package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io/fs"
	"net"
	"net/http"
	netmail "net/mail"
	"os"
	"path/filepath"
	"strings"
	"time"

	"mail-tools/internal/accounts"
	"mail-tools/internal/unsub/unsubtest"
)

// Newsletters for the page „Newsletter“. The requests to unsubscribe go to a sender on this computer (unsubtest), never to
// the internet; what arrived there is listed on a page of its own, whose address stands on stderr.

type newsletter struct {
	from      string
	folder    string
	subjects  []string // one mail each
	tage      []int    // their age
	confirmed bool
	link      string // „<sender>“ is the sender on this computer; empty: only by mail
	click     bool
}

var demoNewsletter = []newsletter{
	{"Tonwerk Magazin <redaktion@tonwerk.example>", "Lesen", []string{"Glasuren im Winter: 12 Rezepte", "Zu Besuch in fünf Werkstätten", "Porzellan gießen, Schritt für Schritt", "Der neue Brennofen im Test", "Raku im Garten", "Ton richtig lagern"}, []int{1, 8, 15, 22, 29, 36}, true, "<sender>/ok/tonwerk?abo=8f3a", true},
	{"Reiseportal Fernweh <angebote@fernweh.example>", "INBOX", []string{"Letzte Plätze: Lissabon ab 89 Euro", "Dein Herbst am Meer", "Städtereisen unter 100 Euro"}, []int{2, 5, 12}, true, "<sender>/ok/fernweh?kunde=5521", true},
	{"Technikmarkt Volt <news@volt-markt.example>", "INBOX", []string{"Akkuschrauber zum Vereinspreis", "Nur heute: 20 % auf Leuchten"}, []int{3, 10}, true, "<sender>/fehler/volt?id=77", true},
	{"Möbelhaus Lindner <post@moebel-lindner.example>", "Bestellungen und Belege", []string{"Regale für die Werkstatt", "Sofas: neue Farben"}, []int{4, 33}, true, "https://example.org/abmelden?kunde=1203", false},
	{"Stadtbücherei <rundbrief@buecherei.example>", "Lesen", []string{"Lesungen im Januar"}, []int{6}, true, "", false},
	{"Mira Holt <notifications@github.com>", "Benachrichtigungen", []string{"Re: [werkstatt/kursplan] Kalender zeigt falschen Monat", "[werkstatt/kursplan] Druckansicht (PR #41)", "Re: [werkstatt/kursplan] Druckansicht (PR #41)", "[werkstatt/kursplan] Neue Version 2.3"}, []int{1, 2, 3, 9}, true, "https://github.com/notifications/unsubscribe/demo", true},
	{"Ölmühle Sorrento <angebot@oelmuehle-sorrento.example>", "INBOX", []string{"Öl zum halben Preis", "Nur noch heute"}, []int{2, 7}, false, "<sender>/ok/darf-nie-ankommen", true},
	{"Casino Royal <bonus@casino-royal.example>", "INBOX", []string{"Ihr Startguthaben"}, []int{20}, true, "<sender>/ok/darf-nie-ankommen", true},
	{"Casino Royal <bonus@casino-royal.example>", "Spam", []string{"200 Freispiele warten"}, []int{2}, true, "<sender>/ok/darf-nie-ankommen", true},
	// Unsubscribed earlier (newsletterEntschieden)
	{"Gartenwelt <info@gartenwelt.example>", "INBOX", []string{"Tulpen jetzt setzen", "Hochbeete im Angebot", "Winterschutz für Rosen"}, []int{3, 11, 40}, true, "<sender>/ok/gartenwelt?id=9", true},
	{"Weinkontor Seidel <wein@weinkontor.example>", "Lesen", []string{"Rotweine zum Fest", "Neu aus der Pfalz"}, []int{27, 41}, true, "<sender>/ok/weinkontor?id=3", true},
}

// rohNewsletter: the mails of a newsletter, from the number n on
func rohNewsletter(n int, to string, l newsletter, sender string) (out []string) {
	a, _ := netmail.ParseAddress(l.from)
	link := strings.ReplaceAll(l.link, "<sender>", sender)
	for i, subject := range l.subjects {
		m := mail{l.tage[i], l.from, subject, "Diese Ausgabe im Browser lesen …", false}
		kopf := ""
		if l.confirmed {
			kopf = bestaetigung(n+i, m) + "DKIM-Signature: v=1; a=rsa-sha256; d=" + domain(a.Address) + "; s=demo; h=From:Subject:Date:List-Unsubscribe:List-Unsubscribe-Post; bh=ZGVtbw==; b=ZGVtbw==\r\n"
		}
		ziele := []string{"<mailto:abmelden@" + domain(a.Address) + ">"}
		if link != "" {
			ziele = append(ziele, "<"+link+">")
		}
		kopf += "List-Unsubscribe: " + strings.Join(ziele, ", ") + "\r\n"
		if l.click {
			kopf += "List-Unsubscribe-Post: List-Unsubscribe=One-Click\r\n"
		}
		out = append(out, kopf+roh(n+i, to, m))
	}
	return out
}

func domain(address string) string { return address[strings.LastIndexByte(address, '@')+1:] }

var demoUnsubscribed = []string{"Gartenwelt <info@gartenwelt.example>", "Weinkontor Seidel <wein@weinkontor.example>"}

// newsletterEntschieden: two senders unsubscribed a month ago, one of them goes on. A folder of an earlier demo keeps its own.
func newsletterEntschieden(file string) error {
	if _, err := os.Stat(file); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	at := time.Now().AddDate(0, 0, -24).UTC().Format("2006-01-02T15:04:05.000Z")
	var list []map[string]string
	for _, from := range demoUnsubscribed {
		a, _ := netmail.ParseAddress(from)
		list = append(list, map[string]string{"account": accounts.DeriveName(demoKonten[0].user), "address": a.Address, "name": a.Name, "unsubscribedAt": at, "how": "klick", "triedAt": at})
	}
	b, err := json.MarshalIndent(map[string]any{"senders": list}, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Clean(file), append(b, '\n'), 0o644)
}

// absenderSeite shows what arrived at the sender. Returns its address.
func absenderSeite(s *unsubtest.Server) (string, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	go http.Serve(ln, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><html lang="de"><meta charset="utf-8"><meta http-equiv="refresh" content="1"><title>Beim Absender angekommen</title>`+
			`<style>body{font:18px/1.6 system-ui;max-width:46rem;margin:3rem auto;padding:0 1rem;color:#1b1c1d;background:#fafafa}pre{font:15px/1.6 Consolas,monospace;background:#e6ecea;border-radius:12px;padding:16px 20px;white-space:pre-wrap;overflow-wrap:anywhere}</style>`+
			`<h1>Beim Absender angekommen</h1>`)
		list := s.Requests()
		if len(list) == 1 {
			fmt.Fprint(w, "<p>1 Anfrage bisher.</p>")
		} else {
			fmt.Fprintf(w, "<p>%d Anfragen bisher.</p>", len(list))
		}
		for _, q := range list {
			fmt.Fprintf(w, "<pre>%s  %s %s\n%s\n\n%s</pre>", q.At.Format("15:04:05"), html.EscapeString(q.Method), html.EscapeString(q.Path), html.EscapeString(kopfzeilen(q.Header)), html.EscapeString(q.Body))
		}
	}))
	return "http://" + ln.Addr().String() + "/", nil
}

func kopfzeilen(h http.Header) string {
	var b strings.Builder
	h.Write(&b)
	return strings.TrimSpace(strings.ReplaceAll(b.String(), "\r\n", "\n"))
}
