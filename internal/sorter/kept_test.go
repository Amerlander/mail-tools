package sorter

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/emersion/go-imap/v2"

	"mail-tools/internal/imapx/imaptest"
	"mail-tools/internal/mailparse"
)

// counting tells what is asked of the server.
type counting struct {
	*IMAP
	asked []string
}

func (c *counting) ReadMessages(ctx context.Context, mailbox, since string) ([]Mail, error) {
	c.asked = append(c.asked, "all")
	return c.IMAP.ReadMessages(ctx, mailbox, since)
}

func (c *counting) ReadUIDs(ctx context.Context, mailbox string, uids []uint32) ([]Mail, error) {
	c.asked = append(c.asked, fmt.Sprint("new ", uids))
	return c.IMAP.ReadUIDs(ctx, mailbox, uids)
}

func (c *counting) FetchBodies(ctx context.Context, mailbox string, uids []uint32, size, batchSize int, onBody func(uint32, mailparse.Body, []byte), onProgress func(int, int)) (int, error) {
	if len(uids) > 0 {
		sorted := slices.Sorted(slices.Values(uids))
		c.asked = append(c.asked, fmt.Sprint("texts ", sorted))
	}
	return c.IMAP.FetchBodies(ctx, mailbox, uids, size, batchSize, onBody, onProgress)
}

// The second pass reads only what is new, and sees what is gone and what has a star by now. Its plan is that of a pass without anything kept.
func TestKept(t *testing.T) {
	s := imaptest.Start(t, imaptest.Options{})
	add := func(n int, text string, flags ...imap.Flag) {
		s.Add(t, "INBOX", fmt.Sprintf("Message-ID: <k%d@test>\r\nDate: Mon, 01 Jun 2026 10:00:00 +0200\r\nFrom: Wer <wer@test.example>\r\nTo: info@test.example\r\nSubject: Nr. %d\r\n\r\n%s\r\n", n, n, text), flags...)
	}
	add(1, "eine Werbeanzeige")
	add(2, "nur Text")
	add(3, "noch eine Werbeanzeige")
	rs, live, kept := compile(t, contentRules), &counting{IMAP: goConnect(t, s)}, &Kept{}
	plan := func(c Client) string {
		t.Helper()
		p, err := PlanAccount(t.Context(), PlanOptions{Account: "k", Conf: Conf{Sources: []string{"INBOX"}}, Limit: 100, Client: c, Rules: rs})
		if err != nil {
			t.Fatal(err)
		}
		slices.SortFunc(p.Sources[0].Items, func(a, b Item) int { return int(a.UID) - int(b.UID) }) // they come as the texts do
		return fmt.Sprint(items(p), unmatched(p), len(p.Starred))
	}
	pass := func(want ...string) *Pass {
		t.Helper()
		live.asked = nil
		x := kept.Pass(live)
		if got, fresh := plan(x), plan(goConnect(t, s)); got != fresh {
			t.Errorf("plan %s, want %s", got, fresh)
		}
		if plan(x); !slices.Equal(live.asked, want) { // the second plan of the same pass asks nothing
			t.Errorf("asked for %q, want %q", live.asked, want)
		}
		return x
	}
	pass("all", "texts [1 2 3]")
	pass()

	add(4, "wieder eine Werbeanzeige")
	c := goConnect(t, s)
	if err := c.CreateFolder(t.Context(), "Weg", "/"); err != nil {
		t.Fatal(err)
	}
	if err := c.Move(t.Context(), "INBOX", []uint32{1}, "Weg"); err != nil {
		t.Fatal(err)
	}
	add(5, "Werbeanzeige mit Stern", imap.FlagFlagged)
	pass("new [4 5]", "texts [4]")
	if n := len(kept.boxes["INBOX"].bodies); n != 3 {
		t.Errorf("%d texts kept, want 3: that of the mail that is gone goes", n)
	}

	// A folder that is another one by now is read anew
	kept.boxes["INBOX"].uidValidity = "0"
	x := pass("all", "texts [2 3 4]")
	mails, _ := x.ReadMessages(t.Context(), "INBOX", "")
	mails[0].Origin = "changed"
	if again, _ := x.ReadMessages(t.Context(), "INBOX", ""); again[0].Origin != "" {
		t.Error("a plan writes into what is kept")
	}
	live.asked = nil
	for range 2 { // the plans of a pass ask for the sent mails of the last days, each one
		if _, err := x.ReadMessages(t.Context(), "INBOX", "2026-01-01"); err != nil {
			t.Fatal(err)
		}
	}
	if !slices.Equal(live.asked, []string{"all"}) {
		t.Errorf("the mails since a day: asked for %q", live.asked)
	}
	sum := 0
	for _, b := range kept.boxes["INBOX"].bodies {
		sum += b.bytes()
		if strings.Contains(string(b.head), "Werbeanzeige") {
			t.Error("the whole source is kept")
		}
	}
	if kept.size != sum {
		t.Errorf("size %d, want %d", kept.size, sum)
	}
}
