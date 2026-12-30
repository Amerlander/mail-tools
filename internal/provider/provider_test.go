package provider

import (
	"strings"
	"testing"
)

func TestFor(t *testing.T) {
	for host, want := range map[string]string{
		"outlook.office365.com": "Microsoft", "imap-mail.outlook.com": "Microsoft", "imap.gmail.com": "Gmail", "imap.mail.me.com": "iCloud",
		"imap.gmx.net": "GMX", "imap.web.de": "WEB.DE", "secureimap.t-online.de": "T-Online", "imap.mail.yahoo.com": "Yahoo",
		"imap.beispiel.de": "", "notgmail.com": "", "mein-web.de": "", "": "",
	} {
		got := ""
		if p := For(host); p != nil {
			got = p.Name
			if p.Need == "" || len(p.Steps) == 0 || !p.Blocked && p.refused == "" {
				t.Errorf("%s: incomplete", got)
			}
		}
		if got != want {
			t.Errorf("%s: %q, want %q", host, got, want)
		}
	}
}

func TestRefusal(t *testing.T) {
	for _, c := range []struct{ host, reason, want string }{
		{"imap.beispiel.de", Refused, "Adresse oder Passwort stimmt nicht"},
		{"imap.beispiel.de", AppPassword, "App-Passwort"},
		{"imap.beispiel.de", ImapOff, "IMAP ist in diesem Postfach ausgeschaltet"},
		{"imap.gmail.com", Refused, "nur ein App-Passwort"},
		{"imap.gmail.com", AppPassword, "nur ein App-Passwort"},
		{"imap.gmail.com", ImapOff, "ausgeschaltet"},
		{"imap.gmx.net", Refused, "oder der Zugriff über IMAP"},
	} {
		text, steps, _ := Refusal(c.host, c.reason)
		if !strings.Contains(text, c.want) || len(steps) == 0 {
			t.Errorf("%+v: %q %v", c, text, steps)
		}
	}
}

func TestCleanPassword(t *testing.T) {
	for _, c := range []struct{ host, in, want string }{
		{"imap.gmail.com", "abcd efgh ijkl mnop", "abcdefghijklmnop"},
		{"imap.gmail.com", " abcd\u00a0efgh ijkl mnop ", "abcdefghijklmnop"},
		{"imap.gmail.com", "mein altes passwort", "mein altes passwort"},
		{"imap.beispiel.de", "abcd efgh ijkl mnop", "abcd efgh ijkl mnop"},
	} {
		if got := CleanPassword(c.host, c.in); got != c.want {
			t.Errorf("%q: %q", c.in, got)
		}
	}
}
