package imapx_test

import (
	"bufio"
	"context"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"

	"mail-tools/internal/imapx"
	"mail-tools/internal/imapx/imaptest"
	"mail-tools/internal/provider"
)

// Portiert aus dem testConnection-Teil von packages/core/test/accounts.test.js, dazu Zeitlimits und Abbruch.

var plain = imapx.Options{Plain: true}

func TestVerbindungstest(t *testing.T) {
	s := imaptest.Start(t, imaptest.Options{})
	s.Create(t, "Archiv")
	s.Create(t, "Spam")
	s.Add(t, "INBOX", mail)
	r := imapx.TestConnection(context.Background(), s.Credentials(), plain)
	if !r.OK || r.Folders != 3 || r.Inbox != 1 {
		t.Errorf("Ordnerzahl: %+v", r)
	}
	if b, _ := r.MarshalJSON(); string(b) != `{"ok":true,"folders":3}` {
		t.Errorf("JSON: %s", b)
	}

	falsch := s.Credentials()
	falsch.Password = "falsch"
	r = imapx.TestConnection(context.Background(), falsch, plain)
	if r.OK || !strings.Contains(r.Error, "Anmeldung abgelehnt") {
		t.Errorf("falsches Passwort: %+v", r)
	}
	if b, _ := r.MarshalJSON(); !strings.HasPrefix(string(b), `{"ok":false,"error":"Anmeldung abgelehnt`) {
		t.Errorf("JSON: %s", b)
	}
}

const mail = "Message-ID: <a@test.example>\r\nSubject: Hallo\r\n\r\nHallo\r\n"

// go-imap stores the opened folder only after it said that SELECT is done, so its own count can be that of the folder before.
// That is rare, hence the many rounds.
func TestNumMessages(t *testing.T) {
	s := imaptest.Start(t, imaptest.Options{})
	s.Create(t, "Voll")
	for range 3 {
		s.Add(t, "Voll", mail)
	}
	ctx := t.Context()
	c, err := imapx.Dial(ctx, s.Credentials(), plain)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Logout()
	count := func(folder string, want int) {
		t.Helper()
		if _, err := c.Select(ctx, folder, true); err != nil {
			t.Fatal(err)
		}
		if n := c.NumMessages(); n != want {
			t.Fatalf("%s: %d mails, want %d", folder, n, want)
		}
	}
	for range 200 {
		count("INBOX", 0)
		count("Voll", 3)
	}

	// The folder stays open: what the server reports counts
	s.Add(t, "Voll", mail)
	if uids, err := c.AllUIDs(ctx); err != nil || len(uids) != 4 {
		t.Errorf("after one more mail: %v %v", uids, err)
	}
	count("Voll", 4)
}

func TestProbe(t *testing.T) {
	s := imaptest.Start(t, imaptest.Options{})
	if err := imapx.Probe(context.Background(), s.Host, s.Port, plain); err != nil {
		t.Errorf("IMAP server: %v", err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.Write([]byte("220 smtp ready\r\n"))
			c.Close()
		}
	}()
	if err := imapx.Probe(context.Background(), "127.0.0.1", ln.Addr().(*net.TCPAddr).Port, plain); err == nil {
		t.Error("a server that does not speak IMAP counts as one")
	}
}

func TestFehlertext(t *testing.T) {
	auth := &imap.Error{Type: imap.StatusResponseTypeNo, Code: imap.ResponseCodeAuthenticationFailed, Text: "Invalid credentials"}
	for _, c := range []struct {
		err  error
		host string
		want string
	}{
		{auth, "imap.gmail.com", "App-Passwort"},
		{auth, "x.de", "Passwort prüfen und neu speichern"},
		{&imap.Error{Type: imap.StatusResponseTypeNo, Text: "LOGIN failed."}, "x.de", "Anmeldung abgelehnt"},
		{&net.DNSError{Err: "no such host", Name: "foo", IsNotFound: true}, "foo", "„foo“ nicht gefunden"},
		{errors.New("dial tcp: connectex: No connection could be made because the target machine actively refused it."), "x.de", "lehnt Verbindungen auf Port 993 ab"},
		{&imapx.TimeoutError{Host: "x.de", Phase: "Antwort", After: time.Second}, "x.de", "Keine Antwort von „x.de“ auf Port 993"},
		{errors.New("tls: failed to verify certificate: x509: certificate signed by unknown authority"), "x.de", "Verschlüsselte Verbindung zu „x.de“ fehlgeschlagen"},
		{errors.New("irgendwas"), "x.de", "Verbindung fehlgeschlagen: irgendwas"},
	} {
		if got := imapx.Fehlertext(c.err, c.host, 993); !strings.Contains(got, c.want) {
			t.Errorf("%v: %q, erwartet %q", c.err, got, c.want)
		}
	}
}

func TestAbgelehnt(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	r := imapx.TestConnection(context.Background(), imapx.Credentials{Host: "127.0.0.1", Port: port}, plain)
	if r.OK || !strings.Contains(r.Error, "lehnt Verbindungen") {
		t.Errorf("%+v", r)
	}
}

// stummerServer nimmt Verbindungen an und schreibt greeting (leer: nichts), danach antwortet er nie.
func stummerServer(t *testing.T, greeting string) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			t.Cleanup(func() { c.Close() })
			if greeting != "" {
				c.Write([]byte(greeting))
			}
			go bufio.NewReader(c).WriteTo(discard{})
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port
}

type discard struct{}

func (discard) Write(b []byte) (int, error) { return len(b), nil }

func TestZeitlimits(t *testing.T) {
	kurz := imapx.Options{Plain: true, Timeouts: imapx.Timeouts{Connect: time.Second, Greeting: 200 * time.Millisecond, Socket: 300 * time.Millisecond}}

	// keine Begruessung
	port := stummerServer(t, "")
	start := time.Now()
	_, err := imapx.Dial(context.Background(), imapx.Credentials{Host: "127.0.0.1", Port: port}, kurz)
	var te *imapx.TimeoutError
	if !errors.As(err, &te) || te.Phase != "Begrüßung" || time.Since(start) > 3*time.Second {
		t.Errorf("Begruessung: %v nach %s", err, time.Since(start))
	}

	// Begruessung, dann Funkstille beim Anmelden
	port = stummerServer(t, "* OK bereit\r\n")
	_, err = imapx.Dial(context.Background(), imapx.Credentials{Host: "127.0.0.1", Port: port, User: "a", Password: "b"}, kurz)
	if !errors.As(err, &te) || te.Phase != "Antwort" {
		t.Errorf("Anmelden: %v", err)
	}
	if got := imapx.Fehlertext(err, "127.0.0.1", port); !strings.Contains(got, "Keine Antwort") {
		t.Errorf("Fehlertext: %s", got)
	}
}

func TestAbbruch(t *testing.T) {
	port := stummerServer(t, "* OK bereit\r\n")
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(100*time.Millisecond, cancel)
	start := time.Now()
	_, err := imapx.Dial(ctx, imapx.Credentials{Host: "127.0.0.1", Port: port, User: "a", Password: "b"}, plain)
	if !errors.Is(err, context.Canceled) || time.Since(start) > 3*time.Second {
		t.Errorf("Abbruch: %v nach %s", err, time.Since(start))
	}

	// Ein Abbruch vor dem Befehl beendet ihn, ohne die Verbindung zu schliessen
	s := imaptest.Start(t, imaptest.Options{})
	c, err := imapx.Dial(context.Background(), s.Credentials(), plain)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Logout()
	ctx, cancel = context.WithCancel(context.Background())
	cancel()
	if _, err := c.List(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("List nach Abbruch: %v", err)
	}
	if c.Err() != nil {
		t.Errorf("Verbindung sollte offen bleiben, wenn der Abbruch vor dem Befehl kommt: %v", c.Err())
	}
}

// What the providers answer when they want something other than the usual password.
func TestRefusal(t *testing.T) {
	for text, want := range map[string]string{
		"NO [ALERT] Application-specific password required: https://support.example/accounts": provider.AppPassword,
		"NO [AUTHENTICATIONFAILED] Invalid credentials (Failure)":                             provider.Refused,
		"NO [ALERT] Your account is not enabled for IMAP use.":                                provider.ImapOff,
		"NO IMAP access is disabled for your account":                                         provider.ImapOff,
		"NO LOGIN failed.": provider.Refused,
		"dial tcp: lookup imap.beispiel.example: no such host": "",
	} {
		if got := imapx.Refusal(errors.New(text)); got != want {
			t.Errorf("%s: %q, want %q", text, got, want)
		}
	}
}
