package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"mail-tools/internal/accounts"
	"mail-tools/internal/backup"
	"mail-tools/internal/home"
	"mail-tools/internal/imapx"
	"mail-tools/internal/imapx/imaptest"
)

// The command names what the full match would do and changes nothing, neither in the backup nor on the server.
func TestMatchOnlyLooks(t *testing.T) {
	ctx := context.Background()
	srv := imaptest.Start(t, imaptest.Options{})
	srv.Create(t, "Kunden")
	for _, id := range []string{"a@x", "b@x", "c@x"} {
		srv.Add(t, "INBOX", "Message-ID: <"+id+">\r\nFrom: Anna <anna@a.example>\r\nSubject: Mail "+id+"\r\nDate: Mon, 2 Mar 2015 10:00:00 +0100\r\n\r\nHallo\r\n")
	}
	dir, state := t.TempDir(), t.TempDir()
	k := accounts.Account{Name: "konto", Method: accounts.BackupOnly, Imap: accounts.Imap{Host: srv.Host, Port: srv.Port, User: srv.User},
		Backup: accounts.Backup{Enabled: true, Match: accounts.MatchWeek}}
	dial := func(ctx context.Context) (*imapx.Conn, error) {
		return imapx.Dial(ctx, srv.Credentials(), imapx.Options{Plain: true})
	}
	s := backup.New(backup.Config{DataDir: func() (home.DataDir, error) { return home.DataDir{Path: dir}, nil }, StateDir: state, IMAP: imapx.Options{Plain: true},
		Dial: func(ctx context.Context, _ accounts.Imap, _ string, _ imapx.Access) (*imapx.Conn, error) { return dial(ctx) }})
	if r := s.BackupAccount(ctx, k, backup.AccountOptions{Mode: "voll", Password: imaptest.Password}); r.Status != "ok" {
		t.Fatalf("%+v", r)
	}

	c, err := imapx.Dial(ctx, srv.Credentials(), imapx.Options{Plain: true, Access: imapx.Move | imapx.Delete})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Logout()
	if _, err := c.Select(ctx, "INBOX", false); err != nil {
		t.Fatal(err)
	}
	if err := c.Do(ctx, false, func(cl *imapclient.Client) error {
		if _, err := cl.Move(imap.UIDSetNum(1), "Kunden").Wait(); err != nil {
			return err
		}
		if err := cl.Store(imap.UIDSetNum(2), &imap.StoreFlags{Op: imap.StoreFlagsAdd, Flags: []imap.Flag{imap.FlagDeleted}}, nil).Close(); err != nil {
			return err
		}
		return cl.Expunge().Close()
	}); err != nil {
		t.Fatal(err)
	}

	before, commands := files(t, dir, state), len(srv.Commands())
	var out strings.Builder
	if err := showMatch(ctx, &out, backup.ReconcileOptions{DataDir: dir, StateDir: state, Account: k, Connect: dial}, false); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"3 Mails im Backup verglichen", "  1 liegen schon", "  2 würde", "  1 sind nicht mehr", "  1 davon erst",
		"INBOX → Kunden: 1\n  2015-03-02  Anna <anna@a.example>: Mail a@x", "INBOX → Auf dem Server gelöscht: 1\n  2015-03-02  Anna <anna@a.example>: Mail b@x"} {
		if !strings.Contains(out.String(), s) {
			t.Errorf("output lacks %q:\n%s", s, out.String())
		}
	}
	if now := files(t, dir, state); now != before {
		t.Errorf("the command changed the backup:\n%s\nbefore:\n%s", now, before)
	}
	for _, c := range srv.Commands()[commands:] {
		if strings.Contains(c, "SELECT") || strings.Contains(c, "MOVE") || strings.Contains(c, "STORE") {
			t.Errorf("the command does more than read: %s", c)
		}
	}
}

// files: every file below the folders, with a sum of what it holds
func files(t *testing.T, dirs ...string) string {
	t.Helper()
	var b strings.Builder
	for _, dir := range dirs {
		if err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			data, err := os.ReadFile(p)
			fmt.Fprintf(&b, "%s %x\n", p, sha256.Sum256(data))
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	return b.String()
}
