// Package imapx ist die IMAP-Verbindung der Go-Fassung (go-imap v2): Anmelden, Zeitlimits und Abbruch.
// Darauf bauen der Sortierer (internal/sorter/imap.go) und spaeter das Backup auf.
//
// Zeitlimits wie imapflow: Verbindungsaufbau, Begruessung und Funkstille (keine Daten vom Server, waehrend ein
// Befehl laeuft). Wird eines ueberschritten oder der Kontext abgebrochen, schliesst Do die Verbindung, der
// laufende Befehl endet mit Fehler und jeder weitere auch. Befehle, die etwas veraendern (Verschieben, Anlegen),
// laufen mit interruptible=false: ein Abbruch wirkt erst danach, damit das Protokoll jede Verschiebung kennt.
package imapx

import (
	"context"
	"crypto/tls"
	"errors"
	"mime"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"mail-tools/internal/lang"
	"mail-tools/internal/mailparse"
)

// Credentials sind die Zugangsdaten eines Kontos.
type Credentials struct {
	Host     string
	Port     int
	User     string
	Password string
}

// Timeouts: Connect fuer TCP und TLS, Greeting fuer die Begruessung des Servers, Socket fuer Funkstille waehrend
// eines Befehls.
type Timeouts struct {
	Connect, Greeting, Socket time.Duration
}

var (
	// SorterTimeouts wie die Standardwerte von imapflow (connect in packages/sorter/src/imap.js).
	SorterTimeouts = Timeouts{Connect: 90 * time.Second, Greeting: 16 * time.Second, Socket: 5 * time.Minute}
	// TestTimeouts wie der Verbindungstest (packages/core/src/imap-test.js).
	TestTimeouts = Timeouts{Connect: 15 * time.Second, Greeting: 15 * time.Second, Socket: 30 * time.Second}
)

// Options fuer Dial. Port 143 verbindet mit STARTTLS, jeder andere mit TLS. Ohne Verschluesselung: mit Plain (Tests)
// und zu einem Server auf diesem Rechner (127.0.0.1, ::1, localhost) auf einem anderen Port als 993 und 143, wie
// imapflow (verschluesselt nur auf 993); die Daten verlassen den Rechner dann nicht.
type Options struct {
	Timeouts
	Plain  bool
	Access Access // what it may change on the server, by itself nothing
}

// TimeoutError: Der Server hat zu lange nicht geantwortet, die Verbindung ist geschlossen.
type TimeoutError struct {
	Host  string
	Phase string // "Verbindung", "Begruessung" oder "Antwort"
	After time.Duration
}

func (e *TimeoutError) Error() string {
	return lang.T("Zeitüberschreitung (timeout): keine %s von %s nach %s, Verbindung abgebrochen", e.Phase, e.Host, e.After)
}

// Conn ist eine angemeldete Verbindung.
type Conn struct {
	Host string
	c    *imapclient.Client
	raw  *activityConn
	t    Timeouts

	access Access

	mu     sync.Mutex
	err    error // warum die Verbindung geschlossen wurde (Zeitlimit, Abbruch)
	cmd    sync.Mutex
	sel    string // ausgewaehlter Ordner
	selRO  bool
	selUID uint32
	selNum uint32 // mails in it, as the server said when it opened
	selNxt uint32 // UIDNext
	selNew bool   // no command answered since: Client().Mailbox() may not know the folder yet

	news chan struct{} // the server said, without being asked, that a mail came into the open folder or left it (Idle)
}

// activityConn merkt sich, wann zuletzt Daten vom Server kamen. Sending counts too: the server only answers once it has all of
// a large mail, and on a slow line that takes longer than Socket.
type activityConn struct {
	net.Conn
	last atomic.Int64
}

func (a *activityConn) touch() { a.last.Store(time.Now().UnixNano()) }

func (a *activityConn) idle() time.Duration {
	return time.Duration(time.Now().UnixNano() - a.last.Load())
}

func (a *activityConn) Read(b []byte) (int, error) {
	n, err := a.Conn.Read(b)
	if n > 0 {
		a.touch()
	}
	return n, err
}

func (a *activityConn) Write(b []byte) (int, error) {
	n, err := a.Conn.Write(b)
	if n > 0 {
		a.touch()
	}
	return n, err
}

// Dial verbindet und meldet an. ctx bricht den Aufbau ab, gilt danach aber nicht fuer die Verbindung (jeder
// Befehl bekommt seinen eigenen Kontext).
func Dial(ctx context.Context, cred Credentials, o Options) (*Conn, error) {
	c, err := connect(ctx, cred, o)
	if err != nil {
		return nil, err
	}
	if err := c.Do(ctx, true, func(cl *imapclient.Client) error { return cl.Login(cred.User, cred.Password).Wait() }); err != nil {
		c.Close()
		return nil, err
	}
	return c, nil
}

// Probe connects like Dial (encrypted, with a valid certificate for host) up to the greeting, without logging in: is there an
// IMAP server that Dial can use?
func Probe(ctx context.Context, host string, port int, o Options) error {
	c, err := connect(ctx, Credentials{Host: host, Port: port}, o)
	if err != nil {
		return err
	}
	c.Close()
	return nil
}

// connect: Dial up to the greeting, not logged in yet
func connect(ctx context.Context, cred Credentials, o Options) (*Conn, error) {
	if o.Timeouts == (Timeouts{}) {
		o.Timeouts = SorterTimeouts
	}
	addr := net.JoinHostPort(cred.Host, strconv.Itoa(cred.Port))
	d := net.Dialer{Timeout: o.Connect}
	nc, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() && ctx.Err() == nil {
			return nil, &TimeoutError{cred.Host, lang.T("Verbindung"), o.Connect}
		}
		return nil, err
	}
	raw := &activityConn{Conn: nc}
	raw.touch()
	var conn net.Conn = raw
	tlsConf := &tls.Config{ServerName: cred.Host, NextProtos: []string{"imap"}}
	o.Plain = o.Plain || (isLoopback(cred.Host) && cred.Port != 993 && cred.Port != 143)
	if !o.Plain && cred.Port != 143 {
		tc := tls.Client(raw, tlsConf)
		hctx, cancel := context.WithTimeout(ctx, o.Connect)
		err := tc.HandshakeContext(hctx)
		cancel()
		if err != nil {
			nc.Close()
			if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
				return nil, &TimeoutError{cred.Host, lang.T("Verbindung"), o.Connect}
			}
			return nil, err
		}
		conn = tc
	}
	c := &Conn{Host: cred.Host, raw: raw, t: o.Timeouts, access: o.Access, news: make(chan struct{}, 1)}
	news := func() {
		select {
		case c.news <- struct{}{}:
		default:
		}
	}
	opts := &imapclient.Options{WordDecoder: &mime.WordDecoder{CharsetReader: mailparse.CharsetReader}, TLSConfig: tlsConf,
		UnilateralDataHandler: &imapclient.UnilateralDataHandler{
			Expunge: func(uint32) { news() },
			Mailbox: func(d *imapclient.UnilateralDataMailbox) {
				if d.NumMessages != nil {
					news()
				}
			},
		}}
	greet := &TimeoutError{cred.Host, lang.T("Begrüßung"), o.Greeting}
	if !o.Plain && cred.Port == 143 {
		// NewStartTLS wartet auf die Begruessung und schaltet um; das Zeitlimit wacht ueber die rohe Verbindung
		var cl *imapclient.Client
		err = c.watch(ctx, true, o.Greeting, greet, func() error {
			var err error
			cl, err = imapclient.NewStartTLS(conn, opts)
			return err
		}, func() { nc.Close() })
		c.c = cl
	} else {
		c.c = imapclient.New(conn, opts)
		err = c.watch(ctx, true, o.Greeting, greet, c.c.WaitGreeting, nil)
	}
	if err != nil {
		if c.c != nil {
			c.c.Close()
		}
		nc.Close()
		return nil, err
	}
	return c, nil
}

func isLoopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// Client ist die go-imap-Verbindung; Befehle nur innerhalb von Do aufrufen.
func (c *Conn) Client() *imapclient.Client { return c.c }

// Err: warum die Verbindung geschlossen wurde (nil, solange sie offen ist oder ordentlich abgemeldet).
func (c *Conn) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

func (c *Conn) abort(err error, closeFn func()) {
	c.mu.Lock()
	if c.err == nil {
		c.err = err
	}
	c.mu.Unlock()
	if c.c != nil {
		c.c.Close()
	}
	if closeFn != nil {
		closeFn()
	}
}

// Do fuehrt fn mit Zeitlimit (Funkstille laenger als Socket) aus. interruptible: ein abgebrochener ctx schliesst
// die Verbindung sofort, sonst wirkt er erst nach fn (fuer Befehle, die etwas veraendern). Befehle laufen
// nacheinander.
func (c *Conn) Do(ctx context.Context, interruptible bool, fn func(*imapclient.Client) error) error {
	c.cmd.Lock()
	defer c.cmd.Unlock()
	err := c.watch(ctx, interruptible, c.t.Socket, &TimeoutError{c.Host, lang.T("Antwort"), c.t.Socket}, func() error { return fn(c.c) }, nil)
	var no *imap.Error
	if err == nil || errors.As(err, &no) {
		c.selNew = false // the server answered
	}
	return err
}

func (c *Conn) watch(ctx context.Context, interruptible bool, limit time.Duration, timeoutErr error, fn func() error, closeFn func()) error {
	if err := c.Err(); err != nil {
		return err
	}
	if interruptible {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	c.raw.touch()
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		tick := min(time.Second, max(limit/4, 5*time.Millisecond))
		t := time.NewTicker(tick)
		defer t.Stop()
		var cancel <-chan struct{}
		if interruptible {
			cancel = ctx.Done()
		}
		for {
			select {
			case <-stop:
				return
			case <-cancel:
				c.abort(ctx.Err(), closeFn)
				return
			case <-t.C:
				if c.raw.idle() > limit {
					c.abort(timeoutErr, closeFn)
					return
				}
			}
		}
	}()
	err := fn()
	close(stop)
	<-done
	if e := c.Err(); e != nil {
		return e
	}
	return err
}

// Select waehlt einen Ordner (readOnly: EXAMINE) und liefert dessen UIDValidity. Ist er schon ausgewaehlt
// (schreibend, oder lesend und nur Lesen verlangt), bleibt es dabei, wie getMailboxLock in imapflow.
// For writing only a connection that may move, delete or put a draft away opens it (Access): every move and every deletion passes here.
func (c *Conn) Select(ctx context.Context, mailbox string, readOnly bool) (uint32, error) {
	if !readOnly && c.access&(Move|Delete|PutAway) == 0 {
		return 0, &DeniedError{Move}
	}
	if c.sel == mailbox && (!c.selRO || readOnly) {
		return c.selUID, nil
	}
	c.sel = ""
	select {
	case <-c.news: // the answer says it anew
	default:
	}
	var data *imap.SelectData
	err := c.Do(ctx, true, func(cl *imapclient.Client) error {
		var err error
		data, err = cl.Select(mailbox, &imap.SelectOptions{ReadOnly: readOnly}).Wait()
		return err
	})
	if err != nil {
		return 0, err
	}
	c.sel, c.selRO, c.selUID = mailbox, readOnly, data.UIDValidity
	c.selNum, c.selNxt, c.selNew = data.NumMessages, uint32(data.UIDNext), true
	return data.UIDValidity, nil
}

// Reopen opens a folder for reading, also if it is open already: the server then says anew what is in it (UIDNext).
func (c *Conn) Reopen(ctx context.Context, mailbox string) (uint32, error) {
	c.sel = ""
	return c.Select(ctx, mailbox, true)
}

// UIDNext: the number the next mail in the selected folder gets, as the server said when it opened. 0: it did not say.
func (c *Conn) UIDNext() uint32 { return c.selNxt }

// ErrNoIdle: the server does not know IDLE (RFC 2177).
var ErrNoIdle = errors.New("the server does not know IDLE")

// HasIdle: the server knows IDLE.
func (c *Conn) HasIdle(ctx context.Context) (has bool, err error) {
	err = c.Do(ctx, true, func(cl *imapclient.Client) error {
		has = cl.Caps().Has(imap.CapIdle)
		return nil
	})
	return has, err
}

// Idle waits until the server says that a mail came into the open folder or left it, or until longest is over. What changed since the folder was opened
// counts too, so nothing gets lost between Reopen and Idle. Servers end a connection that is silent for half an hour, and some routers do so much earlier
// without a word: longest should stay well below. A cancelled ctx closes the connection.
func (c *Conn) Idle(ctx context.Context, longest time.Duration) error {
	if has, err := c.HasIdle(ctx); err != nil {
		return err
	} else if !has {
		return ErrNoIdle
	}
	var idle *imapclient.IdleCommand
	if err := c.Do(ctx, true, func(cl *imapclient.Client) (err error) {
		idle, err = cl.Idle()
		return err
	}); err != nil {
		return err
	}
	t := time.NewTimer(longest)
	defer t.Stop()
	select {
	case <-c.news:
	case <-t.C:
	case <-c.c.Closed():
	case <-ctx.Done():
		c.abort(ctx.Err(), nil)
	}
	return c.Do(ctx, true, func(*imapclient.Client) error {
		if err := idle.Close(); err != nil {
			return err
		}
		return idle.Wait()
	})
}

// NumMessages: how many mails the folder opened with Select holds, with the changes the server reported since. Use this instead
// of Client().Mailbox(): go-imap ends the wait for SELECT before it stores the folder, so right afterwards Mailbox() can still
// be nil or the folder before. It has stored it by the time the next command is answered.
func (c *Conn) NumMessages() int {
	if !c.selNew {
		if mb := c.c.Mailbox(); mb != nil {
			return int(mb.NumMessages)
		}
	}
	return int(c.selNum)
}

// Logout meldet ab (hoechstens Greeting lang) und schliesst die Verbindung.
func (c *Conn) Logout() {
	if c.Err() == nil && c.c != nil {
		ctx, cancel := context.WithTimeout(context.Background(), c.t.Greeting)
		c.cmd.Lock()
		c.watch(ctx, true, c.t.Greeting, errors.New("logout"), func() error { return c.c.Logout().Wait() }, nil)
		c.cmd.Unlock()
		cancel()
	}
	c.Close()
}

// Close schliesst die Verbindung ohne Abmelden.
func (c *Conn) Close() {
	c.mu.Lock()
	if c.err == nil {
		c.err = lang.Error("Verbindung geschlossen")
	}
	c.mu.Unlock()
	if c.c != nil {
		c.c.Close()
	}
}

// List liefert alle Ordner (LIST "" "*").
func (c *Conn) List(ctx context.Context) ([]*imap.ListData, error) {
	var list []*imap.ListData
	err := c.Do(ctx, true, func(cl *imapclient.Client) error {
		var err error
		list, err = cl.List("", "*", nil).Collect()
		return err
	})
	return list, err
}
