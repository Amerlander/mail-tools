// Package imaptest startet fuer Tests einen IMAP-Server im Speicher (go-imap v2 imapmemserver) auf 127.0.0.1,
// ohne Verschluesselung. Den nutzen die Go-Tests, fuer die Vergleiche auch imapflow in Node, und cmd/demo.
package imaptest

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log"
	"net"
	"net/mail"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"

	"mail-tools/internal/imapx"
)

const (
	User     = "test@example.org"
	Password = "geheim"
)

// T ist der Teil von testing.TB, den der Server braucht. Tests geben ihr *testing.T, cmd/demo einen Ersatz ohne Test.
type T interface {
	Helper()
	Fatal(args ...any)
	Cleanup(func())
}

// Server ist ein laufender Testserver mit einem Benutzer (Options.User, sonst User; Passwort Password) und dem
// Ordner INBOX.
type Server struct {
	Host string
	Port int
	User string
	// Dated: from now on Add gives a mail the day of its Date line as the one it arrived. Otherwise all of them have arrived just now
	Dated bool
	user  *imapmemserver.User
	log   *commands
}

// commands: what clients asked for that changes something on the server, or could.
type commands struct {
	mu   sync.Mutex
	list []string

	open, idle, peak int // connections, see Connections
}

func (c *commands) add(format string, args ...any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.list = append(c.list, fmt.Sprintf(format, args...))
}

// Commands: every command so far that changes the server or could: SELECT (not EXAMINE), CREATE, DELETE, RENAME, APPEND, STORE, EXPUNGE, COPY and MOVE,
// each with its folder. What a test does through Server itself is not among them.
func (s *Server) Commands() []string {
	s.log.mu.Lock()
	defer s.log.mu.Unlock()
	return slices.Clone(s.log.list)
}

// Moving: those of Commands that can take a mail out of a folder.
func (s *Server) Moving() []string {
	return slices.DeleteFunc(s.Commands(), func(c string) bool {
		name, _, _ := strings.Cut(c, " ")
		return !slices.Contains([]string{"DELETE", "RENAME", "STORE", "EXPUNGE", "COPY", "MOVE"}, name)
	})
}

// recording: a session that notes these commands
type recording struct {
	imapserver.SessionIMAP4rev2
	log *commands
}

func (r recording) Select(mailbox string, o *imap.SelectOptions) (*imap.SelectData, error) {
	if o == nil || !o.ReadOnly {
		r.log.add("SELECT %s", mailbox)
	}
	return r.SessionIMAP4rev2.Select(mailbox, o)
}

func (r recording) Create(mailbox string, o *imap.CreateOptions) error {
	r.log.add("CREATE %s", mailbox)
	return r.SessionIMAP4rev2.Create(mailbox, o)
}

func (r recording) Delete(mailbox string) error {
	r.log.add("DELETE %s", mailbox)
	return r.SessionIMAP4rev2.Delete(mailbox)
}

func (r recording) Rename(mailbox, to string, o *imap.RenameOptions) error {
	r.log.add("RENAME %s", mailbox)
	return r.SessionIMAP4rev2.Rename(mailbox, to, o)
}

func (r recording) Append(mailbox string, l imap.LiteralReader, o *imap.AppendOptions) (*imap.AppendData, error) {
	r.log.add("APPEND %s", mailbox)
	return r.SessionIMAP4rev2.Append(mailbox, l, o)
}

func (r recording) Expunge(w *imapserver.ExpungeWriter, uids *imap.UIDSet) error {
	r.log.add("EXPUNGE")
	return r.SessionIMAP4rev2.Expunge(w, uids)
}

func (r recording) Store(w *imapserver.FetchWriter, set imap.NumSet, flags *imap.StoreFlags, o *imap.StoreOptions) error {
	r.log.add("STORE")
	return r.SessionIMAP4rev2.Store(w, set, flags, o)
}

func (r recording) Copy(set imap.NumSet, dest string) (*imap.CopyData, error) {
	r.log.add("COPY %s", dest)
	return r.SessionIMAP4rev2.Copy(set, dest)
}

func (r recording) Move(w *imapserver.MoveWriter, set imap.NumSet, dest string) error {
	r.log.add("MOVE %s", dest)
	return r.SessionIMAP4rev2.Move(w, set, dest)
}

// Options: NoMove schaltet die Erweiterung MOVE ab (dann verschiebt go-imap mit COPY, STORE, EXPUNGE), User ersetzt
// den Benutzernamen. AppendLimit: larger mails are refused by APPEND (0: the default of go-imap). SearchLimit: a search
// finds no more than this many mails (0: all). OnAppend is called before the server reads a mail that APPEND brings
// (stored false) and once it has stored it, before it answers (stored true). OnCreate is called before a client creates a folder.
// An error is the server's refusal.
type Options struct {
	NoMove      bool
	User        string
	AppendLimit uint32
	SearchLimit int
	OnAppend    func(stored bool) error
	OnCreate    func(name string) error
	Junk        string                  // the folder that is the provider's own for spam (\Junk), named so only when asked
	Deleted     string                  // a deleted folder that stays in the list until it is created again, as the level above others (\Noselect)
	Refuse      string                  // the sign-in fails with this text, whatever the password
	Delim       rune                    // what separates the levels of a folder path (0: "/"); not together with Junk or Deleted
	OnSelect    func(name string) error // called before a client opens a folder; an error is the server's refusal
	NoIdle      bool                    // the server does not know IDLE
	MaxConns    int                     // so many connections may be signed in at once, the next one is refused (0: any number)
	NoUIDPlus   bool                    // the server only deletes everything in a folder that is marked for it
	OnExpunge   func() error            // called before it does, or before it deletes some of it; an error is its refusal
}

// deleting: a session that tells about EXPUNGE
type deleting struct {
	imapserver.SessionIMAP4rev2
	on func() error
}

func (d deleting) Expunge(w *imapserver.ExpungeWriter, uids *imap.UIDSet) error {
	if err := d.on(); err != nil {
		return err
	}
	return d.SessionIMAP4rev2.Expunge(w, uids)
}

// crowded: a session that is refused when too many are signed in already
type crowded struct {
	imapserver.SessionIMAP4rev2
	most int
	log  *commands
	in   *bool
}

func (c crowded) Login(user, password string) error {
	c.log.mu.Lock()
	full := c.most > 0 && c.log.open >= c.most
	if !full {
		c.log.open++
		c.log.peak = max(c.log.peak, c.log.open)
		*c.in = true
	}
	c.log.mu.Unlock()
	if full {
		return &imap.Error{Type: imap.StatusResponseTypeNo, Code: imap.ResponseCodeUnavailable, Text: "Maximum number of connections from user exceeded"}
	}
	return c.SessionIMAP4rev2.Login(user, password)
}

func (c crowded) Close() error {
	c.log.mu.Lock()
	if *c.in {
		c.log.open--
		*c.in = false
	}
	c.log.mu.Unlock()
	return c.SessionIMAP4rev2.Close()
}

func (c crowded) Idle(w *imapserver.UpdateWriter, stop <-chan struct{}) error {
	c.log.mu.Lock()
	c.log.idle++
	c.log.mu.Unlock()
	defer func() {
		c.log.mu.Lock()
		c.log.idle--
		c.log.mu.Unlock()
	}()
	return c.SessionIMAP4rev2.Idle(w, stop)
}

// Connections: how many are signed in now, how many of them wait with IDLE, and the most that ever were signed in at once.
func (s *Server) Connections() (open, idle, peak int) {
	s.log.mu.Lock()
	defer s.log.mu.Unlock()
	return s.log.open, s.log.idle, s.log.peak
}

// withoutIdle takes IDLE out of what the server says it can do; the library always names it.
type withoutIdle struct{ net.Listener }

type withoutIdleConn struct{ net.Conn }

func (l withoutIdle) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	return withoutIdleConn{c}, err
}

func (c withoutIdleConn) Write(b []byte) (int, error) {
	_, err := c.Conn.Write(bytes.ReplaceAll(b, []byte(" IDLE"), nil))
	return len(b), err
}

// opening: a session that tells about SELECT and EXAMINE
type opening struct {
	imapserver.SessionIMAP4rev2
	on func(name string) error
}

func (o opening) Select(mailbox string, options *imap.SelectOptions) (*imap.SelectData, error) {
	if err := o.on(mailbox); err != nil {
		return nil, err
	}
	return o.SessionIMAP4rev2.Select(mailbox, options)
}

// separated: a session with another separator than the library's. Its folders are plain names there, so only the list tells.
type separated struct {
	imapserver.SessionIMAP4rev2
	user  *imapmemserver.User
	delim rune
}

func (s separated) List(w *imapserver.ListWriter, ref string, patterns []string, options *imap.ListOptions) error {
	var list []*imap.ListData
	func() {
		u := reflect.ValueOf(s.user).Elem() // as in CreateMarked
		mu := (*sync.Mutex)(u.FieldByName("mutex").Addr().UnsafePointer())
		mu.Lock()
		defer mu.Unlock()
		for _, k := range u.FieldByName("mailboxes").MapKeys() {
			name := k.String()
			if !slices.ContainsFunc(patterns, func(p string) bool { return imapserver.MatchList(name, s.delim, ref, p) }) {
				continue
			}
			l := &imap.ListData{Mailbox: name, Delim: s.delim}
			if options != nil && options.ReturnSpecialUse {
				l.Attrs = slices.Clone(*marksOf(s.user, name))
			}
			list = append(list, l)
		}
	}()
	slices.SortFunc(list, func(a, b *imap.ListData) int { return strings.Compare(a.Mailbox, b.Mailbox) })
	for _, l := range list {
		if err := w.WriteList(l); err != nil {
			return err
		}
	}
	return nil
}

// watched: a session that tells about APPEND
type watched struct {
	imapserver.SessionIMAP4rev2
	on func(stored bool) error
}

func (w watched) Append(mailbox string, r imap.LiteralReader, o *imap.AppendOptions) (*imap.AppendData, error) {
	if err := w.on(false); err != nil {
		return nil, err
	}
	d, err := w.SessionIMAP4rev2.Append(mailbox, r, o)
	if err == nil {
		err = w.on(true)
	}
	return d, err
}

// special: a session that names the provider's spam folder
type special struct {
	imapserver.SessionIMAP4rev2
	junk string
}

func (s special) List(w *imapserver.ListWriter, ref string, patterns []string, options *imap.ListOptions) error {
	if options != nil && options.ReturnSpecialUse {
		if err := w.WriteList(&imap.ListData{Mailbox: s.junk, Delim: '/', Attrs: []imap.MailboxAttr{imap.MailboxAttrJunk}}); err != nil {
			return err
		}
	}
	return s.SessionIMAP4rev2.List(w, ref, patterns, options)
}

// deleted: a session that still lists a deleted folder
type deleted struct {
	imapserver.SessionIMAP4rev2
	folder string
}

func (d deleted) List(w *imapserver.ListWriter, ref string, patterns []string, options *imap.ListOptions) error {
	if _, err := d.Status(d.folder, &imap.StatusOptions{}); err == nil {
		return d.SessionIMAP4rev2.List(w, ref, patterns, options)
	}
	if err := w.WriteList(&imap.ListData{Mailbox: d.folder, Delim: '/', Attrs: []imap.MailboxAttr{imap.MailboxAttrNoSelect}}); err != nil {
		return err
	}
	return d.SessionIMAP4rev2.List(w, ref, patterns, options)
}

// creating: a session that tells about CREATE
type creating struct {
	imapserver.SessionIMAP4rev2
	on func(name string) error
}

func (c creating) Create(mailbox string, options *imap.CreateOptions) error {
	if err := c.on(mailbox); err != nil {
		return err
	}
	return c.SessionIMAP4rev2.Create(mailbox, options)
}

// refusing: a session nobody can sign in to
type refusing struct {
	imapserver.SessionIMAP4rev2
	text string
}

func (r refusing) Login(string, string) error {
	return &imap.Error{Type: imap.StatusResponseTypeNo, Code: imap.ResponseCodeAlert, Text: r.text}
}

// limited: a session with an APPEND limit of its own
type limited struct {
	imapserver.SessionIMAP4rev2
	limit uint32
}

func (l limited) AppendLimit() uint32 { return l.limit }

// capped: a session whose searches leave out mails
type capped struct {
	imapserver.SessionIMAP4rev2
	limit int
}

func (c capped) Search(kind imapserver.NumKind, criteria *imap.SearchCriteria, options *imap.SearchOptions) (*imap.SearchData, error) {
	d, err := c.SessionIMAP4rev2.Search(kind, criteria, options)
	if err != nil || kind != imapserver.NumKindUID {
		return d, err
	}
	if uids, ok := d.All.(imap.UIDSet).Nums(); ok && len(uids) > c.limit {
		d.All = imap.UIDSetNum(uids[:c.limit]...)
	}
	return d, nil
}

// Start startet den Server; er endet mit dem Test.
func Start(t T, o Options) *Server {
	t.Helper()
	mem := imapmemserver.New()
	if o.User == "" {
		o.User = User
	}
	u := imapmemserver.NewUser(o.User, Password)
	mem.AddUser(u)
	caps := imap.CapSet{imap.CapIMAP4rev1: {}, imap.CapUIDPlus: {}, imap.CapMove: {}, imap.CapSpecialUse: {}}
	if o.NoMove {
		delete(caps, imap.CapMove)
	}
	if o.NoUIDPlus {
		delete(caps, imap.CapUIDPlus)
	}
	asked := &commands{}
	srv := imapserver.New(&imapserver.Options{
		NewSession: func(*imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
			var s imapserver.Session = recording{mem.NewSession().(imapserver.SessionIMAP4rev2), asked}
			s = crowded{s.(imapserver.SessionIMAP4rev2), o.MaxConns, asked, new(bool)}
			if o.Delim != 0 {
				s = separated{s.(imapserver.SessionIMAP4rev2), u, o.Delim}
			}
			if o.AppendLimit > 0 {
				s = limited{s.(imapserver.SessionIMAP4rev2), o.AppendLimit}
			}
			if o.SearchLimit > 0 {
				s = capped{s.(imapserver.SessionIMAP4rev2), o.SearchLimit}
			}
			if o.OnAppend != nil {
				s = watched{s.(imapserver.SessionIMAP4rev2), o.OnAppend}
			}
			if o.Junk != "" {
				s = special{s.(imapserver.SessionIMAP4rev2), o.Junk}
			}
			if o.Deleted != "" {
				s = deleted{s.(imapserver.SessionIMAP4rev2), o.Deleted}
			}
			if o.OnCreate != nil {
				s = creating{s.(imapserver.SessionIMAP4rev2), o.OnCreate}
			}
			if o.OnExpunge != nil {
				s = deleting{s.(imapserver.SessionIMAP4rev2), o.OnExpunge}
			}
			if o.OnSelect != nil {
				s = opening{s.(imapserver.SessionIMAP4rev2), o.OnSelect}
			}
			if o.Refuse != "" {
				s = refusing{s.(imapserver.SessionIMAP4rev2), o.Refuse}
			}
			return s, nil, nil
		},
		Caps:         caps,
		InsecureAuth: true,
		Logger:       log.New(io.Discard, "", 0),
	})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	if o.NoIdle {
		ln = withoutIdle{ln}
	}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	s := &Server{Host: "127.0.0.1", Port: port, User: o.User, user: u, log: asked}
	s.Create(t, "INBOX")
	return s
}

// Credentials fuer imapx.Dial (mit imapx.Options{Plain: true}).
func (s *Server) Credentials() imapx.Credentials {
	return imapx.Credentials{Host: s.Host, Port: s.Port, User: s.User, Password: Password}
}

// Create legt einen Ordner an.
func (s *Server) Create(t T, name string) {
	t.Helper()
	if err := s.user.Create(name, nil); err != nil {
		t.Fatal(err)
	}
}

// Rename renames a folder, as somebody does in the mail program.
func (s *Server) Rename(t T, name, to string) {
	t.Helper()
	if err := s.user.Rename(name, to, nil); err != nil {
		t.Fatal(err)
	}
}

// Delete takes a folder away with its mails, as a mail program would.
func (s *Server) Delete(t T, name string) {
	t.Helper()
	if err := s.user.Delete(name); err != nil {
		t.Fatal(err)
	}
}

// CreateMarked makes a folder that the server says something about (SPECIAL-USE), \Drafts for example.
func (s *Server) CreateMarked(t T, name string, mark imap.MailboxAttr) {
	t.Helper()
	s.Create(t, name)
	*marksOf(s.user, name) = []imap.MailboxAttr{mark}
}

// marksOf a folder: the library lists them but offers no way to set them (beta.8 drops them in Create).
func marksOf(u *imapmemserver.User, name string) *[]imap.MailboxAttr {
	box := reflect.ValueOf(u).Elem().FieldByName("mailboxes").MapIndex(reflect.ValueOf(name)).Elem().FieldByName("specialUse")
	return (*[]imap.MailboxAttr)(box.Addr().UnsafePointer())
}

type literal struct {
	*bytes.Reader
}

func (l literal) Size() int64 { return int64(l.Reader.Size()) }

// Add legt eine Mail (Rohtext) mit Flags in einen Ordner; die UIDs zaehlen ab 1.
func (s *Server) Add(t T, mailbox, raw string, flags ...imap.Flag) {
	t.Helper()
	arrived := time.Time{}
	if s.Dated {
		m, err := mail.ReadMessage(strings.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		arrived, _ = m.Header.Date()
	}
	s.AddAt(t, mailbox, raw, arrived, flags...)
}

// AddAt is Add with the date the mail arrived (zero: now).
func (s *Server) AddAt(t T, mailbox, raw string, date time.Time, flags ...imap.Flag) {
	t.Helper()
	if _, err := s.user.Append(mailbox, literal{bytes.NewReader([]byte(raw))}, &imap.AppendOptions{Flags: flags, Time: date}); err != nil {
		t.Fatal(err)
	}
}

// Count: Anzahl Mails im Ordner.
func (s *Server) Count(t T, mailbox string) int {
	t.Helper()
	st, err := s.user.Status(mailbox, &imap.StatusOptions{NumMessages: true})
	if err != nil {
		t.Fatal(err)
	}
	return int(*st.NumMessages)
}

// Mail as it lies on the server.
type Mail struct {
	Raw   []byte
	Flags []imap.Flag
}

// Mails of a folder, oldest first.
func (s *Server) Mails(t T, mailbox string) []Mail {
	t.Helper()
	ctx := context.Background()
	c, err := imapx.Dial(ctx, s.Credentials(), imapx.Options{Plain: true})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Logout()
	n, err := c.Select(ctx, mailbox, true)
	if err != nil {
		t.Fatal(err)
	}
	var out []Mail
	if n == 0 {
		return out
	}
	set := imap.UIDSet{}
	set.AddRange(1, 0)
	err = c.FetchEach(ctx, set, &imap.FetchOptions{Flags: true, BodySection: []*imap.FetchItemBodySection{{Peek: true}}}, func(m *imapclient.FetchMessageBuffer) {
		out = append(out, Mail{m.BodySection[0].Bytes, m.Flags})
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// Proxy leitet Verbindungen an den Server weiter; Freeze haelt sie an (der Server schweigt dann), fuer Tests von
// Zeitlimit und Abbruch mitten in einem Befehl.
type Proxy struct {
	Port   int
	frozen chan struct{}
	once   sync.Once
	mu     sync.Mutex
	conns  []net.Conn
}

// Cut breaks off all connections made so far.
func (p *Proxy) Cut() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, c := range p.conns {
		c.Close()
	}
	p.conns = nil
}

// Proxy startet einen Proxy vor dem Server; er endet mit dem Test.
func (s *Server) Proxy(t T) *Proxy {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	p := &Proxy{Port: ln.Addr().(*net.TCPAddr).Port, frozen: make(chan struct{})}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			up, err := net.Dial("tcp", net.JoinHostPort(s.Host, strconv.Itoa(s.Port)))
			if err != nil {
				c.Close()
				continue
			}
			t.Cleanup(func() { c.Close(); up.Close() })
			p.mu.Lock()
			p.conns = append(p.conns, c, up)
			p.mu.Unlock()
			go p.pipe(c, up)
			go p.pipe(up, c)
		}
	}()
	return p
}

func (p *Proxy) pipe(dst, src net.Conn) {
	buf := make([]byte, 32<<10)
	for {
		n, err := src.Read(buf)
		select {
		case <-p.frozen:
			<-make(chan struct{}) // nie mehr weiterleiten (die Verbindung schliesst der Test)
		default:
		}
		if n > 0 {
			if _, err := dst.Write(buf[:n]); err != nil {
				return
			}
		}
		if err != nil {
			dst.Close()
			return
		}
	}
}

// Freeze: ab jetzt kommt nichts mehr durch.
func (p *Proxy) Freeze() { p.once.Do(func() { close(p.frozen) }) }

// Credentials ueber den Proxy.
func (p *Proxy) Credentials(s *Server) imapx.Credentials {
	c := s.Credentials()
	c.Port = p.Port
	return c
}
