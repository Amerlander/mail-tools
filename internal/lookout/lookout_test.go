package lookout

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"

	"mail-tools/internal/imapx"
	"mail-tools/internal/imapx/imaptest"
)

const mail = "Message-ID: <%d@test.example>\r\nSubject: Hallo\r\n\r\nHallo\r\n"

// watching is a Lookout on a test server, and what it told.
type watching struct {
	*Lookout
	t       *testing.T
	srv     *imaptest.Server
	mu      sync.Mutex
	next    map[string]uint32
	folders []string
	dial    int
	n       int // mails added
}

func watch(t *testing.T, o imaptest.Options, listen bool, every time.Duration, folders ...string) *watching {
	srv := imaptest.Start(t, o)
	for _, f := range folders {
		if f != "INBOX" {
			srv.Create(t, f)
		}
	}
	return watchOn(t, srv, srv.Credentials(), listen, every, folders...)
}

func watchOn(t *testing.T, srv *imaptest.Server, cred imapx.Credentials, listen bool, every time.Duration, folders ...string) *watching {
	w := &watching{t: t, srv: srv, next: map[string]uint32{}, folders: folders}
	w.Lookout = New(Config{Listen: listen, Every: every, Retry: 20 * time.Millisecond,
		Dial: func(ctx context.Context) (*imapx.Conn, error) {
			w.mu.Lock()
			w.dial++
			w.mu.Unlock()
			return imapx.Dial(ctx, cred, imapx.Options{Plain: true})
		},
		Folders: func(context.Context, *imapx.Conn) ([]string, error) {
			w.mu.Lock()
			defer w.mu.Unlock()
			return slices.Clone(w.folders), nil
		},
		Seen: func(folder string, s State) {
			w.mu.Lock()
			defer w.mu.Unlock()
			w.next[folder] = max(w.next[folder], s.Next)
		}})
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		w.Run(ctx)
		close(done)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	return w
}

// until waits for something to become true. A busy computer may take long for it.
func (w *watching) until(what string, ok func() bool) {
	w.t.Helper()
	for end := time.Now().Add(time.Minute); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if ok() {
			return
		}
	}
	open, idle, peak := w.srv.Connections()
	w.t.Fatalf("not in time: %s; %+v, open %d, idle %d, peak %d", what, w.Status(), open, idle, peak)
}

func (w *watching) add(folder string) {
	w.t.Helper()
	w.n++
	w.srv.Add(w.t, folder, fmt.Sprintf(mail, w.n))
}

func (w *watching) seen(folder string, next uint32) func() bool {
	return func() bool {
		w.mu.Lock()
		defer w.mu.Unlock()
		return w.next[folder] >= next
	}
}

func (w *watching) listening() bool {
	_, idle, _ := w.srv.Connections()
	return w.Status().Listening && idle == 1
}

func (w *watching) dialled() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.dial
}

// drag moves all mails of the inbox, as a mail program does.
func (w *watching) drag(to string) {
	w.t.Helper()
	ctx := context.Background()
	c, err := imapx.Dial(ctx, w.srv.Credentials(), imapx.Options{Plain: true, Access: imapx.Move})
	if err != nil {
		w.t.Fatal(err)
	}
	defer c.Logout()
	if _, err := c.Select(ctx, "INBOX", false); err != nil {
		w.t.Fatal(err)
	}
	if _, err := c.Client().Move(imap.UIDSet{{Start: 1, Stop: 0}}, to).Wait(); err != nil {
		w.t.Fatal(err)
	}
}

// With an hour between two looks only the server can have told.
func TestListen(t *testing.T) {
	w := watch(t, imaptest.Options{}, true, time.Hour, "INBOX", "A", "B", "C", "D")
	w.until("listens", w.listening)
	for i := range 2 {
		w.add("INBOX")
		w.until("mail in the inbox", w.seen("INBOX", uint32(i+2)))
		w.until("listens again", w.listening)
	}
	w.drag("D")
	w.until("mails dragged out of the inbox", w.seen("D", 3))
	if _, _, peak := w.srv.Connections(); w.dialled() != 1 || peak != 2 {
		t.Errorf("signed in %d times, %d at once; want one connection for all folders, beside that of the mail program", w.dialled(), peak)
	}
	if got := w.srv.Commands(); slices.ContainsFunc(got, func(c string) bool { return c != "SELECT INBOX" && c != "MOVE D" }) {
		t.Errorf("it only reads, but: %v", got)
	}
}

// Dragged from elsewhere: the inbox says nothing, the next look finds it. It needs no other connection.
func TestListenAndLook(t *testing.T) {
	w := watch(t, imaptest.Options{MaxConns: 1}, true, 50*time.Millisecond, "INBOX", "A")
	w.until("listens", w.listening)
	w.add("A")
	w.until("mail in the folder", w.seen("A", 2))
	if w.dialled() != 1 {
		t.Errorf("signed in %d times", w.dialled())
	}
}

func TestLook(t *testing.T) {
	w := watch(t, imaptest.Options{}, false, 20*time.Millisecond, "INBOX", "A")
	w.until("first look", w.seen("A", 1))
	w.add("A")
	w.until("mail in the folder", w.seen("A", 2))
	w.until("nothing stays open", func() bool { open, _, peak := w.srv.Connections(); return peak == 1 && open == 0 })
	if st := w.Status(); st.Listening || st.NoIdle || st.Refused || st.Err != nil || !slices.Equal(st.Folders, []string{"INBOX", "A"}) {
		t.Errorf("status %+v", st)
	}
}

func TestNoIdle(t *testing.T) {
	w := watch(t, imaptest.Options{NoIdle: true}, true, 20*time.Millisecond, "INBOX", "A")
	w.until("first look", w.seen("A", 1))
	w.add("A")
	w.until("mail in the folder", w.seen("A", 2))
	w.until("nothing stays open", func() bool { open, _, peak := w.srv.Connections(); return peak == 1 && open == 0 })
	if st := w.Status(); !st.NoIdle || st.Listening || st.Err != nil {
		t.Errorf("status %+v", st)
	}
}

// Somebody else is refused a connection: the one that is open closes for it, and the looks go on.
func TestRefused(t *testing.T) {
	w := watch(t, imaptest.Options{MaxConns: 1}, true, 300*time.Millisecond, "INBOX", "A")
	w.until("listens", w.listening)
	if _, err := imapx.Dial(t.Context(), w.srv.Credentials(), imapx.Options{Plain: true}); !Refused(err) {
		t.Fatalf("not refused: %v", err)
	}
	if !w.Refused() || w.Refused() {
		t.Error("the connection closes, and then there is none")
	}
	w.until("made room", func() bool { open, _, _ := w.srv.Connections(); return open == 0 })
	w.add("A")
	w.until("still looks", w.seen("A", 2))
	if st := w.Status(); !st.Refused || st.Listening || st.Err != nil {
		t.Errorf("status %+v", st)
	}
}

func TestFolderNotOpened(t *testing.T) {
	w := watch(t, imaptest.Options{OnSelect: func(string) error { return &imap.Error{Type: imap.StatusResponseTypeNo, Text: "not now"} }}, true, 20*time.Millisecond, "INBOX", "A")
	w.until("looks all the same", w.seen("A", 1))
	w.add("INBOX")
	w.until("mail in the inbox", w.seen("INBOX", 2))
}

func TestConnectionLost(t *testing.T) {
	srv := imaptest.Start(t, imaptest.Options{})
	p := srv.Proxy(t)
	w := watchOn(t, srv, p.Credentials(srv), true, time.Hour, "INBOX")
	w.until("listens", w.listening)
	p.Cut()
	w.add("INBOX")
	w.until("what came in meanwhile", w.seen("INBOX", 2))
	w.until("listens again", w.listening)
	w.add("INBOX")
	w.until("a mail after that", w.seen("INBOX", 3))
}

func TestWrongPassword(t *testing.T) {
	srv := imaptest.Start(t, imaptest.Options{})
	cred := srv.Credentials()
	cred.Password = "wrong"
	w := watchOn(t, srv, cred, true, 50*time.Millisecond, "INBOX")
	w.until("says so", func() bool { return Refused(w.Status().Err) })
	time.Sleep(600 * time.Millisecond)
	if n := w.dialled(); n > 6 {
		t.Errorf("tried %d times in half a second, should wait longer each time", n)
	}
}

func TestUnreachable(t *testing.T) {
	_, err := imapx.Dial(t.Context(), imapx.Credentials{Host: "127.0.0.1", Port: 1}, imapx.Options{Plain: true})
	if err == nil || Refused(err) || errors.Is(err, context.Canceled) {
		t.Errorf("no server is no refusal: %v", err)
	}
}

// The folders are asked for anew at each look; one that is gone is left out.
func TestFoldersChange(t *testing.T) {
	w := watch(t, imaptest.Options{}, true, 50*time.Millisecond, "INBOX", "Alt")
	w.until("both", w.seen("Alt", 1))
	w.srv.Create(t, "Neu")
	w.srv.Delete(t, "Alt")
	w.mu.Lock()
	w.folders = []string{"INBOX", "Alt", "Neu"}
	w.mu.Unlock()
	w.until("the new one", w.seen("Neu", 1))
	w.until("without the old one", func() bool { return slices.Equal(w.Status().Folders, []string{"INBOX", "Neu"}) })
}
