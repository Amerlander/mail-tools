package sorter

import (
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"

	"mail-tools/internal/imapx/imaptest"
)

func dealtMail(from, to string, days int) string {
	return fmt.Sprintf("Message-ID: <%d-%s>\r\nDate: %s\r\nFrom: %s\r\nTo: %s\r\nSubject: x\r\n\r\nx\r\n", days, to, time.Now().AddDate(0, 0, -days).Format(time.RFC1123Z), from, to)
}

func TestReadDealings(t *testing.T) {
	refuse := ""
	s := imaptest.Start(t, imaptest.Options{Junk: "Unerwünscht", OnSelect: func(name string) error {
		if name == refuse {
			return errors.New("no access")
		}
		return nil
	}})
	const me = "Ich <ich@example.net>"
	for _, f := range []string{"Lesen", "Kunden", "Spam", "Trash", "Drafts", "Unerwünscht", "Unbestätigt"} {
		s.Create(t, f)
	}
	read := func(soft time.Duration) (Dealings, error) {
		t.Helper()
		return readDealings(t.Context(), goConnect(t, s), []string{"Unbestätigt"}, soft)
	}
	if d, err := read(time.Minute); err != nil || d.Sent || len(d.To) != 0 {
		t.Errorf("no folder for sent mail: %+v %v", d, err)
	}
	s.CreateMarked(t, "Raus", imap.MailboxAttrSent) // by its mark, the other by its name
	s.Create(t, "Sent")
	s.Add(t, "Raus", dealtMail(me, "Anna <anna@a.example>, bernd@b.example", 900))
	s.Add(t, "Sent", dealtMail(me, "Carla <carla@c.example>", 1))
	for _, f := range []string{"INBOX", "Lesen", "Kunden", "Spam", "Trash", "Drafts", "Unerwünscht", "Unbestätigt"} {
		s.Add(t, f, dealtMail("Alt <alt@"+f[:3]+".example>", me, 60))
		s.Add(t, f, dealtMail("Neu <neu@"+f[:3]+".example>", me, 3))
	}
	want := func(d Dealings, sent bool, to, filed []string) {
		t.Helper()
		slices.Sort(d.To)
		slices.Sort(d.Filed)
		if d.Sent != sent || !slices.Equal(d.To, to) || !slices.Equal(d.Filed, filed) {
			t.Errorf("got %+v", d)
		}
	}
	to, filed := []string{"Anna <anna@a.example>,  <bernd@b.example>", "Carla <carla@c.example>"}, []string{"Alt <alt@Kun.example>", "Alt <alt@Les.example>"}
	d, err := read(time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	want(d, true, to, filed)

	if d, err = read(-time.Second); err != nil || len(d.To)+len(d.Filed) != 0 {
		t.Errorf("no time left: %+v %v", d, err)
	}
	refuse = "Kunden" // one folder less, nothing else
	if d, err = read(time.Minute); err != nil {
		t.Fatal(err)
	}
	want(d, true, to, filed[1:])
	refuse = "Sent"
	if d, err = read(time.Minute); err == nil || d.Sent {
		t.Errorf("sent mail cannot be read: %+v %v", d, err)
	}
}

// Only the newest mails count, so that a large mailbox does not hold up the assistant.
func TestReadDealingsLimit(t *testing.T) {
	s := imaptest.Start(t, imaptest.Options{})
	s.Create(t, "Sent")
	s.Create(t, "Lesen")
	for i := range dealtSent + 10 {
		s.Add(t, "Sent", dealtMail("ich@example.net", fmt.Sprintf("a%d@x.example", i), 1))
	}
	for range dealtFolder + 10 {
		s.Add(t, "Lesen", dealtMail("a@b.example", "ich@example.net", 90))
	}
	d, err := readDealings(t.Context(), goConnect(t, s), nil, time.Minute)
	if err != nil || len(d.To) != dealtSent || len(d.Filed) != dealtFolder || slices.Contains(d.To, " <a9@x.example>") || !slices.Contains(d.To, " <a10@x.example>") {
		t.Errorf("%d recipients, %d senders, %v", len(d.To), len(d.Filed), err)
	}
}
