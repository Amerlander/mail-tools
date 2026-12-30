package sorter

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"mail-tools/internal/imapx/imaptest"
	"mail-tools/internal/mailparse"
)

// loadCounter notes for how many mails FetchBodies was called with which size.
type loadCounter struct {
	*IMAP
	loads []string
}

func (c *loadCounter) FetchBodies(ctx context.Context, mailbox string, uids []uint32, size, batchSize int, onBody func(uint32, mailparse.Body, []byte), onProgress func(int, int)) (int, error) {
	c.loads = append(c.loads, fmt.Sprintf("%d KB: %d", size>>10, len(uids)))
	return c.IMAP.FetchBodies(ctx, mailbox, uids, size, batchSize, onBody, onProgress)
}

// The links of a long mail are read to the end, but only where a rule depends on them.
func TestLinksFurtherDown(t *testing.T) {
	s := imaptest.Start(t, imaptest.Options{})
	add := func(subject, html string) {
		s.Add(t, "INBOX", "Message-ID: <"+strings.ReplaceAll(subject, " ", "-")+"@test.example>\r\nFrom: Shop <a@shop.example>\r\nTo: info@toepferei-holt.example\r\nSubject: "+subject+
			"\r\nMIME-Version: 1.0\r\nContent-Type: text/html; charset=utf-8\r\n\r\n<p>Guten Tag</p>"+html+"\r\n")
	}
	const evil, own = `<a href="https://evil.example">www.bank.example</a>`, `<a href="https://shop.example">Shop</a>`
	long := strings.Repeat("<p>"+strings.Repeat("Text ", 14)+"</p>\r\n", 400) // 30 KB
	add("Rechnung short", evil)
	add("Rechnung long and foreign", evil+long+evil)
	add("Rechnung long and own", evil+long+own)
	add("Konto long", long+evil)
	add("Konto seen", evil+long)
	add("Hallo long", evil+long)
	rs := compile(t, `{ "rules": [
		{ "id": "links", "folder": "spamPhishing", "when": { "subject": "Rechnung", "links": "other" } },
		{ "id": "disguise", "folder": "spamPhishing", "when": { "subject": "Konto", "disguisedLink": "other" } }] }`)
	c := &loadCounter{IMAP: goConnect(t, s)}
	p, err := PlanAccount(context.Background(), PlanOptions{Account: beispielKonto, Conf: Conf{Sources: []string{"INBOX"}}, Limit: 100, Client: c, Rules: rs})
	if err != nil {
		t.Fatal(err)
	}
	var moved []string
	for _, it := range p.Sources[0].Items {
		moved = append(moved, it.Subject)
	}
	slices.Sort(moved)
	if want := []string{"Konto long", "Konto seen", "Rechnung long and foreign", "Rechnung short"}; !slices.Equal(moved, want) {
		t.Errorf("moved %q, want %q", moved, want)
	}
	if want := []string{"23 KB: 6", "256 KB: 3"}; !slices.Equal(c.loads, want) {
		t.Errorf("loaded %q, want %q", c.loads, want)
	}
	if p.BodyChecked != 6 || p.BodyErrors != 0 {
		t.Errorf("%d texts checked, %d errors", p.BodyChecked, p.BodyErrors)
	}
}
