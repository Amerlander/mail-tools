// Package lookout notices new mails in a few folders of an account, without reading any: whoever is told looks at them. It has two ways.
//
//   - Looking: every few minutes it signs in, asks each folder with STATUS for the UID its next mail gets, and signs out again. Any server can do that.
//   - Listening: one connection stays open on the first folder, the inbox, and the server says itself when a mail comes in there or leaves (IDLE, RFC 2177).
//     Then all folders are asked: a mail that left the inbox may have been dragged into one of them. A mail dragged there from elsewhere is noticed
//     with the next look, which goes on every few minutes as well, on the same connection.
//
// Providers limit how many connections an account may have open at once, and the mail program of the owner needs some of them. So it is never more than
// this one, and none once the server refuses one.
package lookout

import (
	"context"
	"errors"
	"io"
	"net"
	"slices"
	"sync"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"mail-tools/internal/imapx"
)

// State of a folder: the UID its next mail gets, valid with the UIDVALIDITY.
type State struct {
	UIDValidity uint32
	Next        uint32
}

// Config of a Lookout. All functions are called one after the other.
type Config struct {
	Dial    func(ctx context.Context) (*imapx.Conn, error)                       // signs in; the connection only reads
	Folders func(ctx context.Context, c *imapx.Conn) (paths []string, err error) // the folders to watch, the one to listen to first; asked at every look
	Seen    func(folder string, s State)                                         // how far a folder has got, told at every look, whether anything is new or not

	Every  time.Duration // between two looks
	Listen bool          // to the first folder, if the server can do that

	Retry time.Duration // the first wait after an error, doubled with each further one; zero: half a minute
}

// Status is what a Lookout does right now.
type Status struct {
	Folders   []string  // all it watches
	Listening bool      // to the first of them
	NoIdle    bool      // the server cannot do that
	Refused   bool      // the server allows too few connections for that, or does not want to
	LookedAt  time.Time // the last look that worked
	Err       error     // why the last one did not; nil: it did
}

const (
	retryDefault = 30 * time.Second
	longestWait  = time.Hour
	settle       = 200 * time.Millisecond // several mails moved at once come one by one
	forgive      = 6 * time.Hour          // so long after a refusal it does not listen
)

// Lookout watches the folders of one account while Run runs.
type Lookout struct {
	Config

	mu      sync.Mutex
	st      Status
	refused time.Time
	hang    context.CancelFunc // ends the connection that is open; nil: none is
}

// New makes a Lookout; Run starts it.
func New(c Config) *Lookout {
	if c.Retry == 0 {
		c.Retry = retryDefault
	}
	return &Lookout{Config: c}
}

// Status is what it does right now.
func (l *Lookout) Status() Status {
	l.mu.Lock()
	defer l.mu.Unlock()
	st := l.st
	st.Folders = slices.Clone(st.Folders)
	return st
}

// Refused: somebody else was refused a connection to the account. If one stays open here, it is closed to make room. True: there was one.
func (l *Lookout) Refused() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.hang == nil || !l.st.Listening {
		return false
	}
	l.st.Refused, l.st.Listening, l.refused = true, false, time.Now()
	l.hang()
	return true
}

// Run watches until ctx ends, and returns once its connection is closed.
func (l *Lookout) Run(ctx context.Context) {
	fails := 0
	for ctx.Err() == nil {
		start := time.Now()
		err := l.watch(ctx)
		if ctx.Err() != nil {
			return
		}
		l.mu.Lock()
		if time.Since(l.refused) < time.Since(start) { // it was closed to make room, which is no error
			err = nil
		}
		if l.st.LookedAt.After(start) {
			fails = 0
		}
		l.st.Err = err
		l.mu.Unlock()
		wait := l.Every
		switch {
		case err == nil:
		case Refused(err): // a wrong password, say: asking often may get the account locked
			wait = max(l.Every, l.backoff(fails))
			fails++
		default: // no network, say
			wait = min(l.Every, l.backoff(fails))
			fails++
		}
		if !pause(ctx, wait) {
			return
		}
	}
}

func (l *Lookout) backoff(fails int) time.Duration { return min(l.Retry<<min(fails, 12), longestWait) }

// pause waits. False: ctx has ended.
func pause(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// Refused: the server answered and wants no connection: too many are open already, or the password is wrong. Not: it could not be reached.
func Refused(err error) bool {
	var no *imap.Error
	var op *net.OpError
	if errors.As(err, &no) {
		return true
	}
	return !errors.As(err, &op) && (errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF))
}

// watch looks once, and where it listens again and again until the connection breaks.
func (l *Lookout) watch(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	c, err := l.Dial(ctx)
	if err != nil {
		return err
	}
	defer c.Close()
	idle := false
	if l.Listen {
		if idle, err = c.HasIdle(ctx); err != nil {
			return err
		}
	}
	l.mu.Lock()
	l.hang = cancel
	l.st.NoIdle = l.Listen && !idle
	l.st.Refused = l.st.Refused && time.Since(l.refused) < forgive
	listen := idle && !l.st.Refused
	l.mu.Unlock()
	defer func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.hang, l.st.Listening = nil, false
	}()
	for {
		want, err := l.Folders(ctx, c)
		if err != nil {
			return err
		}
		folders, err := l.look(ctx, c, want, listen)
		if listen && l.deaf(err) { // the server does not let this folder be opened
			listen = false
			folders, err = l.look(ctx, c, want, listen)
		}
		if err != nil {
			return err
		}
		l.mu.Lock()
		on := listen && !l.st.Refused && len(folders) > 0
		l.st.Folders, l.st.LookedAt, l.st.Err, l.st.Listening = folders, time.Now(), nil, on
		l.mu.Unlock()
		if !on {
			c.Logout()
			return nil
		}
		if err := c.Idle(ctx, l.Every); err != nil {
			l.deaf(err)
			return err
		}
		if !pause(ctx, settle) {
			return ctx.Err()
		}
	}
}

// deaf: the server said no to what listening needs. For a while it only looks then.
func (l *Lookout) deaf(err error) bool {
	var no *imap.Error
	if !errors.As(err, &no) {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.st.Refused, l.st.Listening, l.refused = true, false, time.Now()
	return true
}

// look asks each folder how far it has got, and gives back those there are. With open the first one is open afterwards; it is opened before the others are asked, so
// that whatever happens there meanwhile ends the next Idle at once.
func (l *Lookout) look(ctx context.Context, c *imapx.Conn, folders []string, open bool) (there []string, err error) {
	for i, f := range folders {
		var s State
		if i == 0 && open {
			if s.UIDValidity, err = c.Reopen(ctx, f); err == nil {
				s.Next = c.UIDNext()
			}
		}
		if err == nil && s.Next == 0 { // or the server did not say when it opened
			s, err = status(ctx, c, f)
		}
		var no *imap.Error
		if errors.As(err, &no) && (i > 0 || !open) {
			err = nil // gone meanwhile, or not to be opened
			continue
		} else if err != nil {
			return nil, err
		}
		there = append(there, f)
		l.Seen(f, s)
	}
	return there, nil
}

func status(ctx context.Context, c *imapx.Conn, folder string) (s State, err error) {
	err = c.Do(ctx, true, func(cl *imapclient.Client) error {
		d, err := cl.Status(folder, &imap.StatusOptions{UIDNext: true, UIDValidity: true}).Wait()
		if err == nil {
			s = State{d.UIDValidity, uint32(d.UIDNext)}
		}
		return err
	})
	return s, err
}
