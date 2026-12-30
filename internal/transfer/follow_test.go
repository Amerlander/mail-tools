package transfer

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/emersion/go-imap/v2/imapclient"

	"mail-tools/internal/imapx"
	"mail-tools/internal/imapx/imaptest"
)

func TestFollow(t *testing.T) {
	fastRetries(t)
	from := server(t, imaptest.Options{}, map[string][]string{
		"INBOX": {"a", "refused before"}, "Newsletter": {"n"}, "Spam": {"spam"}, "Trash": {"t"}, "Drafts": nil, "Leer": nil})
	to := server(t, imaptest.Options{}, map[string][]string{"INBOX": {"a"}, "Archiv": nil})
	src := read(t, from)
	// Not ticked: the newsletters. Ticked: the trash
	f := NewFollow("alt", "neu", src, "", Plan(src, read(t, to), "", nil), []string{"INBOX", "Trash"})
	calls := 0
	o := StepOptions{RecordFile: filepath.Join(t.TempDir(), "transferred.jsonl"), Known: &Mailbox{}, ConnectFrom: dial(from.Credentials()),
		ConnectTo: func(ctx context.Context) (*imapx.Conn, error) {
			calls++
			return dial(to.Credentials())(ctx)
		}}
	step := func(copied int) {
		t.Helper()
		r, err := f.Step(t.Context(), o)
		if err != nil || r.Copied != copied || r.Failed+r.Lost != 0 {
			t.Fatal(r, err)
		}
	}
	step(0) // what was missing before stays for the owner to decide
	if calls != 0 {
		t.Error("asked the new account without need")
	}

	for folder, id := range map[string]string{"INBOX": "new", "Newsletter": "n2", "Spam": "s2", "Trash": "t2", "Drafts": "d2", "Leer": "l2"} {
		from.Add(t, folder, raw(id, id))
	}
	step(3)
	if to.Count(t, "INBOX") != 2 || to.Count(t, "Trash") != 1 || to.Count(t, "Leer") != 1 {
		t.Error("folders")
	}
	step(0)

	// The old provider forwards it too: there already
	from.Add(t, "INBOX", raw("fwd", "fwd"))
	to.Add(t, "INBOX", raw("fwd", "fwd"))
	step(0)

	mover := func(s *imaptest.Server) *sorterStub {
		c, err := dial(s.Credentials())(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(c.Logout)
		return &sorterStub{t, c}
	}
	// Deleted in the new account, then put away in the old one, also after a restart: does not come back
	gone := mover(to)
	to.Create(t, "Weg")
	gone.move("INBOX", "new", "Weg")
	if err := deleteAll(t.Context(), gone.c, "Weg"); err != nil {
		t.Fatal(err)
	}
	mover(from).move("INBOX", "new", "Leer")
	o.Known = &Mailbox{}
	step(0)

	// An error leaves the place where it was
	from.Add(t, "INBOX", raw("late", "late"))
	broken := o
	broken.ConnectTo = func(context.Context) (*imapx.Conn, error) { return nil, errors.New("offline") }
	if _, err := f.Step(t.Context(), broken); err == nil || err.Error() != "offline" {
		t.Fatal(err)
	}
	step(1)

	// A folder made since is part of it
	from.Create(t, "Neu")
	from.Add(t, "Neu", raw("x", "x"))
	step(1)
	if to.Count(t, "Neu") != 1 {
		t.Error("new folder")
	}
}

func deleteAll(ctx context.Context, c *imapx.Conn, folder string) error {
	return c.Do(ctx, false, func(cl *imapclient.Client) error { return cl.Delete(folder).Wait() })
}
