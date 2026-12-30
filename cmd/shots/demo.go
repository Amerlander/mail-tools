package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"mail-tools/internal/accounts"
	"mail-tools/internal/imapx"
	"mail-tools/internal/imapx/imaptest"
	"mail-tools/internal/proctree"
)

// program is one that this command has started, with everything it starts itself.
type program struct {
	cmd  *exec.Cmd
	tree *proctree.Tree
}

func start(cmd *exec.Cmd) (*program, error) {
	proctree.Prepare(cmd)
	cmd.WaitDelay = 2 * time.Second
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	tree, err := proctree.Hold(cmd.Process.Pid)
	if err != nil {
		cmd.Process.Kill()
		cmd.Wait()
		return nil, err
	}
	return &program{cmd, tree}, nil
}

// end ends it and all it has started: with --umzug that is the program the demo leaves running.
func (p *program) end() {
	p.tree.End()
	p.cmd.Wait()
}

type demo struct {
	*program
	url string
}

const demoTimeout = 2 * time.Minute // --benutzt sorts and backs up twice first, --umzug builds the program

// startDemo starts the built demo on a free port and waits for its address.
func startDemo(ctx context.Context, exe, dir string, flags []string) (*demo, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close() // should somebody else take it now, the demo takes another one
	cmd := exec.Command(exe, append([]string{"--dir", dir, "--port", strconv.Itoa(port)}, flags...)...)
	var said bytes.Buffer // read only once the demo has ended
	cmd.Stderr = &said
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	p, err := start(cmd)
	if err != nil {
		return nil, fmt.Errorf("the demo does not start: %w", err)
	}
	address := make(chan string, 1)
	go func() {
		defer close(address)
		for lines := bufio.NewScanner(out); lines.Scan(); {
			if _, url, ok := strings.Cut(lines.Text(), "Demo läuft: "); ok {
				address <- url
				return
			}
		}
	}()
	select {
	case url, ok := <-address:
		if ok {
			return &demo{p, url}, nil
		}
		err = errors.New("the demo ended early")
	case <-time.After(demoTimeout):
		err = fmt.Errorf("the demo is not ready after %v", demoTimeout)
	case <-ctx.Done():
		err = ctx.Err()
	}
	p.end()
	if last := strings.TrimSpace(said.String()); last != "" && ctx.Err() == nil {
		err = fmt.Errorf("%w (%s)", err, last[strings.LastIndexByte(last, '\n')+1:])
	}
	return nil, err
}

// loseMails deletes some mails on the mail server of the demo that are in the backup, so that there is something to restore.
func loseMails(say words) func(ctx context.Context, dir string) error {
	return func(ctx context.Context, dir string) error {
		return lose(ctx, dir, map[string]uint32{say("Rechnungen", "Invoices"): 3, say("Bestellungen und Belege", "Orders and receipts"): 2, say("Archiv", "Archive"): 1})
	}
}

// lose deletes so many mails in each of these folders of the first account.
func lose(ctx context.Context, dir string, folders map[string]uint32) error {
	const user = "info@beispiel.de"
	list, err := accounts.Open(dir).List()
	if err != nil {
		return err
	}
	i := slices.IndexFunc(list, func(a accounts.Account) bool { return a.Imap.User == user })
	if i < 0 {
		return fmt.Errorf("the demo has no account %s", user)
	}
	at := list[i].Imap
	if ip := net.ParseIP(at.Host); ip == nil || !ip.IsLoopback() {
		return fmt.Errorf("%s is not the test server of the demo", at.Host)
	}
	c, err := imapx.Dial(ctx, imapx.Credentials{Host: at.Host, Port: at.Port, User: user, Password: imaptest.Password}, imapx.Options{Timeouts: imapx.TestTimeouts, Access: imapx.Delete})
	if err != nil {
		return err
	}
	defer c.Logout()
	for name, mails := range folders {
		if _, err := c.Select(ctx, name, false); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		var first imap.SeqSet
		first.AddRange(1, mails)
		if err := c.Do(ctx, true, func(cl *imapclient.Client) error {
			if err := cl.Store(first, &imap.StoreFlags{Op: imap.StoreFlagsAdd, Silent: true, Flags: []imap.Flag{imap.FlagDeleted}}, nil).Close(); err != nil {
				return err
			}
			return cl.Expunge().Close()
		}); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	return nil
}
