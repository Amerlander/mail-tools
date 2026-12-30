package sorter

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mail-tools/internal/imapx"
	"mail-tools/internal/imapx/imaptest"
)

// Die IMAP-Seite gegen den Testserver: Verschieben ohne MOVE, Abbruch und Zeitlimit mitten im Lauf.

func TestOhneMove(t *testing.T) {
	s := befuellt(t, imaptest.Options{NoMove: true})
	vorher := s.Count(t, "INBOX")
	state := t.TempDir()
	p := goPlan(t, s, repoRules(t), 5000)
	r, err := Apply(context.Background(), p, goConnect(t, s), state, "2026-06-01T09:00:00.000Z")
	if err != nil {
		t.Fatal(err)
	}
	if r.Moved != p.Moved || s.Count(t, "INBOX") != vorher-r.Moved {
		t.Errorf("Apply ohne MOVE: %d von %d, INBOX %d -> %d", r.Moved, p.Moved, vorher, s.Count(t, "INBOX"))
	}
	u, err := UndoRun(context.Background(), goConnect(t, s), state, beispielKonto, r.RunID, nil)
	if err != nil || u.Total != r.Moved || u.Restored != u.Total-u.NoID || s.Count(t, "INBOX") != vorher-u.NoID {
		t.Errorf("Undo ohne MOVE: %+v %v, INBOX %d", u, err, s.Count(t, "INBOX"))
	}
}

// The mail server's spam score (a long, folded header) reaches the rules and moves the mail; without it the mail stays.
func TestSpamScoreHeader(t *testing.T) {
	s := imaptest.Start(t, imaptest.Options{})
	const head = "Date: Mon, 01 Jun 2026 10:00:00 +0200\r\nFrom: Ratgeber Haushalt <support@muster-haus.example>\r\n" +
		"To: info@toepferei-holt.example\r\nSubject: Was viele nicht wissen\r\n"
	s.Add(t, "INBOX", "Message-ID: <a@test.example>\r\n"+head+
		"X-Spamd-Result: default: False [11.41 / 15.00];\r\n\tR_SPF_SOFTFAIL(0.00)[];\r\n\tDMARC_NA(0.00)[muster-haus.example]\r\n\r\nHallo\r\n")
	s.Add(t, "INBOX", "Message-ID: <b@test.example>\r\n"+head+"\r\nHallo\r\n")
	if p := goPlan(t, s, repoRules(t), 100); p.Moved != 1 {
		t.Errorf("%d mails planned, want 1 (the one with the score)", p.Moved)
	}
}

// cancelAfterMove bricht den Kontext nach der ersten Verschiebung ab.
type cancelAfterMove struct {
	*IMAP
	cancel context.CancelFunc
	moves  int
}

func (c *cancelAfterMove) Move(ctx context.Context, mailbox string, uids []uint32, dest string) error {
	err := c.IMAP.Move(ctx, mailbox, uids, dest)
	c.moves++
	c.cancel()
	return err
}

func TestAbbruchBeimVerschieben(t *testing.T) {
	s := befuellt(t, imaptest.Options{})
	vorher := s.Count(t, "INBOX")
	state := t.TempDir()
	p := goPlan(t, s, repoRules(t), 5000)
	ctx, cancel := context.WithCancel(context.Background())
	c := &cancelAfterMove{IMAP: goConnect(t, s), cancel: cancel}
	r, err := Apply(ctx, p, c, state, "2026-06-01T09:00:00.000Z")
	if !errors.Is(err, context.Canceled) || c.moves != 1 || r.Moved == 0 || r.Moved >= p.Moved {
		t.Fatalf("Abbruch: %v, %d Verschiebungen, %d von %d", err, c.moves, r.Moved, p.Moved)
	}
	// Protokoll und Postfach stimmen ueberein, der Teil laesst sich rueckgaengig machen
	if n := len(jsonlLines(t, filepath.Join(state, movesFile))); n != r.Moved || s.Count(t, "INBOX") != vorher-r.Moved {
		t.Errorf("Protokoll %d Zeilen, verschoben %d, INBOX %d", n, r.Moved, s.Count(t, "INBOX"))
	}
	// Mails ohne Message-ID lassen sich nicht wiederfinden (wie in Node), sie bleiben im Zielordner
	ohneID := 0
	for _, l := range jsonlLines(t, filepath.Join(state, movesFile)) {
		if strings.Contains(l, `"messageId":null`) {
			ohneID++
		}
	}
	u, err := UndoRun(context.Background(), goConnect(t, s), state, beispielKonto, r.RunID, nil)
	if err != nil || u.Total != r.Moved || u.NoID != ohneID || u.Restored != u.Total-ohneID || s.Count(t, "INBOX") != vorher-ohneID {
		t.Errorf("Undo nach Abbruch: %+v %v, INBOX %d", u, err, s.Count(t, "INBOX"))
	}
}

func TestZeitlimitUndAbbruchImProbelauf(t *testing.T) {
	s := befuellt(t, imaptest.Options{})
	rs := repoRules(t)
	kurz := imapx.Options{Plain: true, Timeouts: imapx.Timeouts{Connect: time.Second, Greeting: time.Second, Socket: 300 * time.Millisecond}}

	// Server schweigt mitten im Lauf: Zeitlimit, kein Plan
	proxy := s.Proxy(t)
	c, err := Connect(context.Background(), proxy.Credentials(s), kurz)
	if err != nil {
		t.Fatal(err)
	}
	proxy.Freeze()
	start := time.Now()
	_, err = PlanAccount(context.Background(), PlanOptions{Account: beispielKonto, Limit: 5000, Client: c, Rules: rs})
	var te *imapx.TimeoutError
	if !errors.As(err, &te) || time.Since(start) > 5*time.Second {
		t.Errorf("Zeitlimit: %v nach %s", err, time.Since(start))
	}

	// Abbruch, waehrend der Server schweigt: sofort zurueck
	proxy = s.Proxy(t)
	c, err = Connect(context.Background(), proxy.Credentials(s), imapx.Options{Plain: true})
	if err != nil {
		t.Fatal(err)
	}
	proxy.Freeze()
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(200*time.Millisecond, cancel)
	start = time.Now()
	_, err = PlanAccount(ctx, PlanOptions{Account: beispielKonto, Limit: 5000, Client: c, Rules: rs})
	if !errors.Is(err, context.Canceled) || time.Since(start) > 3*time.Second {
		t.Errorf("Abbruch: %v nach %s", err, time.Since(start))
	}
}
