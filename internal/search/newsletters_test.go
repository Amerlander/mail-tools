package search

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	unsubHead = "List-Unsubscribe: <mailto:weg@bank.example>, <https://bank.example/u?id=42>\nList-Unsubscribe-Post: List-Unsubscribe=One-Click\n"
	sigAll    = "DKIM-Signature: v=1; a=rsa-sha256; d=bank.example; s=s1;\n\th=From:Subject:List-Unsubscribe:\n\t List-Unsubscribe-Post; bh=x=; b=AbC\n\tdEf==\n"
	noteAll   = "Authentication-Results: mx2f44; dkim=pass header.d=bank.example; spf=pass smtp.mailfrom=a@bank.example\n"
)

func TestUnsubOf(t *testing.T) {
	sig := func(d, s, b, h string) string {
		return fmt.Sprintf("DKIM-Signature: v=1; d=%s; s=%s; h=%s; b=%s\n", d, s, h, b)
	}
	const both, less = "from:list-unsubscribe:list-unsubscribe-post", "from:list-unsubscribe"
	for _, c := range []struct {
		name, host, mail string
		want             int
		link             string
	}{
		{"covered", netcup, netcupTop + noteAll + sigAll + unsubHead, unsubClick, "https://bank.example/u?id=42"},
		{"no header", netcup, netcupTop + noteAll + sigAll, unsubNone, ""},
		{"DMARC through SPF alone", strato, stratoTop + "Authentication-Results: strato.com; dmarc=pass header.from=\"bank.example\"; dkim=none; spf=pass smtp.mailfrom=\"a@bank.example\"\n" + stratoEnd + sigAll + unsubHead, unsubPage, "https://bank.example/u?id=42"},
		{"signature leaves out List-Unsubscribe-Post", netcup, netcupTop + noteAll + sig("bank.example", "s1", "x", less) + unsubHead, unsubPage, "https://bank.example/u?id=42"},
		{"note without a signature in the mail", netcup, netcupTop + noteAll + unsubHead, unsubPage, "https://bank.example/u?id=42"},
		{"two signatures of the domain, one does not cover", netcup, netcupTop + noteAll + sigAll + sig("bank.example", "s2", "y", less) + unsubHead, unsubPage, "https://bank.example/u?id=42"},
		{"covered by a stranger's signature only", netcup, netcupTop + "Authentication-Results: mx2f44; dkim=pass header.d=evil.example; dkim=pass header.d=bank.example\n" + sig("evil.example", "s", "z", both) + sig("bank.example", "s1", "x", "from:subject") + unsubHead, unsubPage, "https://bank.example/u?id=42"},
		{"the signature that covers failed", netcup, netcupTop + "Authentication-Results: mx2f44; dkim=fail header.d=bank.example\n" + sigAll + unsubHead, unsubPage, "https://bank.example/u?id=42"},
		{"result smuggled in behind SPF", netcup, netcupTop + "Authentication-Results: mx2f44; spf=pass smtp.mailfrom=a@bank.example; dkim=pass header.d=bank.example\n" + sigAll + unsubHead, unsubPage, "https://bank.example/u?id=42"},
		{"forged note", netcup, netcupTop + "Subject: x\n" + noteAll + sigAll + unsubHead, unsubPage, "https://bank.example/u?id=42"},
		{"unknown provider", "imap.example.org", netcupTop + noteAll + sigAll + unsubHead, unsubPage, "https://bank.example/u?id=42"},
		{"Gmail names the signature: the one that covers", gmail, gmailTop + "Authentication-Results: mx.google.com; dkim=pass header.i=@bank.example header.s=s1 header.b=AbCd; spf=none\n" + sigAll + sig("bank.example", "s2", "y", less) + unsubHead, unsubClick, "https://bank.example/u?id=42"},
		{"Gmail names the signature: the other one", gmail, gmailTop + "Authentication-Results: mx.google.com; dkim=pass header.i=@bank.example header.s=s2 header.b=y; spf=none\n" + sigAll + sig("bank.example", "s2", "y", less) + unsubHead, unsubPage, "https://bank.example/u?id=42"},
		{"header twice", netcup, netcupTop + noteAll + sigAll + "List-Unsubscribe: <https://evil.example/>\n" + unsubHead, unsubMail, ""},
		{"without List-Unsubscribe-Post", netcup, netcupTop + noteAll + sigAll + "List-Unsubscribe: <https://bank.example/u>\n", unsubPage, "https://bank.example/u"},
		{"only by mail", netcup, netcupTop + noteAll + sigAll + "List-Unsubscribe: <mailto:weg@bank.example>\n", unsubMail, ""},
		{"not encrypted", netcup, netcupTop + noteAll + sigAll + "List-Unsubscribe: <http://bank.example/u>\nList-Unsubscribe-Post: List-Unsubscribe=One-Click\n", unsubMail, ""},
		{"password in the link", netcup, netcupTop + noteAll + sigAll + "List-Unsubscribe: <https://a:b@bank.example/u>\n", unsubMail, ""},
		{"folded inside the link", netcup, netcupTop + noteAll + sigAll + "List-Unsubscribe: <https://bank.example/\n\tu/1>\nList-Unsubscribe-Post: List-Unsubscribe=One-Click\n", unsubClick, "https://bank.example/u/1"},
	} {
		kind, link := unsubOf([]byte(strings.ReplaceAll(c.mail+from, "\n", "\r\n")), &Judge{host: c.host}, "info@bank.example")
		if kind != c.want || link != c.link {
			t.Errorf("%s: %d %q, want %d %q", c.name, kind, link, c.want, c.link)
		}
	}
}

func TestNewsletters(t *testing.T) {
	fx := newFileFixture(t)
	day := func(n int) time.Time { return time.Now().AddDate(0, 0, -n) }
	mail := func(folder, name, domain string, days int, confirmed bool, unsub string) string {
		head := fmt.Sprintf("Message-ID: <%s@x>\nFrom: %s <info@%s>\nTo: ich@example.net\nSubject: %s\nDate: %s\n%s\nText", name, strings.ToUpper(domain[:3]), domain, name, day(days).Format(time.RFC1123Z), unsub)
		if confirmed {
			head = netcupTop + "Authentication-Results: mx2f44; dkim=pass header.d=" + domain + "\n" + strings.ReplaceAll(sigAll, "bank.example", domain) + head
		}
		return writeMail(t, fx.dataDir, kontoA, folder, day(days).Format("2006-01-02")+"_10-00-00 "+name, strings.ReplaceAll(head, "\n", "\r\n"))
	}
	list := func(domain, id string, click bool) string {
		s := "List-Unsubscribe: <https://" + domain + "/u/" + id + ">\n"
		if click {
			s += "List-Unsubscribe-Post: List-Unsubscribe=One-Click\n"
		}
		return s
	}
	mail("INBOX", "k1", "klick.example", 9, true, list("klick.example", "alt", true))
	newest := mail("5 Lesen", "k2", "klick.example", 3, true, list("klick.example", "neu", true))
	mail("INBOX", "k3", "klick.example", 1, false, list("evil.example", "falsch", true)) // forged: counts, but gives no link
	mail("Trash", "k4", "klick.example", 0, true, list("klick.example", "weg", true))
	mail("INBOX", "ohne", "klick.example", 0, true, "") // no newsletter
	page := mail("INBOX", "s1", "seite.example", 2, true, list("seite.example", "1", false))
	mail("INBOX", "f1", "fremd.example", 2, false, list("fremd.example", "1", true))
	mail("Spam", "p1", "nurspam.example", 2, true, list("nurspam.example", "1", true))
	mail("INBOX", "p2", "jetztspam.example", 5, true, list("jetztspam.example", "1", true))
	mail("Spam", "p3", "jetztspam.example", 2, true, list("jetztspam.example", "2", true))
	mail("INBOX", "p4", "nachgemacht.example", 5, true, list("nachgemacht.example", "1", true))
	mail("Spam", "p5", "nachgemacht.example", 2, false, list("evil.example", "2", true)) // forged in spam: says nothing
	mail("INBOX", "alt", "alt.example", 400, true, list("alt.example", "1", true))
	mail("Sent", "eigen", "eigen.example", 2, true, list("eigen.example", "1", true))
	fx.index("aktualisieren")

	since := day(180)
	got, err := fx.s.Newsletters(context.Background(), since)
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, n := range got {
		lines = append(lines, fmt.Sprintf("%s %d %s %s confirmed=%v spam=%v way=%s dates=%d", n.Address, n.Count, n.Folder, n.Subject, n.Confirmed, n.Spam, n.Way, len(n.Dates)))
	}
	eq(t, "senders", sorted(lines), sorted([]string{
		"info@klick.example 3 INBOX k3 confirmed=true spam=false way=klick dates=2",
		"info@seite.example 1 INBOX s1 confirmed=true spam=false way=seite dates=1",
		"info@fremd.example 1 INBOX f1 confirmed=false spam=false way= dates=0",
		"info@jetztspam.example 1 Spam p3 confirmed=true spam=true way= dates=1",
		"info@nachgemacht.example 1 INBOX p4 confirmed=true spam=false way=klick dates=1",
	}))

	link := func(domain string) string {
		l, way, err := fx.s.UnsubLink(context.Background(), kontoA, "info@"+domain, since)
		if err != nil {
			if l != "" || strings.Contains(err.Error(), "https") {
				t.Errorf("%s: link in %q %q", domain, l, err)
			}
			return "-"
		}
		return way + " " + l
	}
	eq(t, "newest confirmed mail", link("klick.example"), "klick https://klick.example/u/neu")
	eq(t, "page", link("seite.example"), "seite https://seite.example/u/1")
	for _, d := range []string{"fremd.example", "nurspam.example", "jetztspam.example", "alt.example", "eigen.example", "unbekannt.example"} {
		eq(t, d, link(d), "-")
	}

	// The mail itself decides, not what the index remembers of it
	raw, _ := os.ReadFile(newest)
	os.WriteFile(newest, []byte(strings.Replace(string(raw), "dkim=pass", "dkim=fail", 1)), 0o644)
	eq(t, "changed since", link("klick.example"), "klick https://klick.example/u/alt")

	// Only in the second copy: the link comes from there, and while the copy is out of reach that is what is said
	copied := &coldCopy{dir: filepath.Join(t.TempDir(), "copy")}
	fx.s.o.Cold = copied
	rel, _ := filepath.Rel(fx.dataDir, page)
	to := filepath.Join(copied.dir, rel)
	if err := errors.Join(os.MkdirAll(filepath.Dir(to), 0o755), os.Rename(page, to)); err != nil {
		t.Fatal(err)
	}
	eq(t, "second copy", link("seite.example"), "seite https://seite.example/u/1")
	copied.away = errors.New("Kopie nicht erreichbar")
	if l, _, err := fx.s.UnsubLink(context.Background(), kontoA, "info@seite.example", since); l != "" || err == nil || err.Error() != "Kopie nicht erreichbar" {
		t.Errorf("copy out of reach: %q %v", l, err)
	}
}

// coldCopy: every mail that is not in the backup folder is in dir.
type coldCopy struct {
	dir  string
	away error
}

func (c *coldCopy) ColdMails(string, func(string, int64, int64)) error { return nil }

func (c *coldCopy) ColdFile(account, eml string) (string, bool, error) {
	if c.away != nil {
		return "", true, c.away
	}
	return filepath.Join(c.dir, account, filepath.FromSlash(eml)), true, nil
}
