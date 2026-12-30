package imapx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"regexp"
	"syscall"

	"github.com/emersion/go-imap/v2"

	"mail-tools/internal/lang"
	"mail-tools/internal/provider"
)

// Fehlertext uebersetzt einen Verbindungsfehler in einen verstaendlichen Satz mit naechstem Schritt, wie
// imapFehlertext in packages/core/src/imap-test.js.
func Fehlertext(err error, host string, port int) string {
	roh := err.Error()
	var ie *imap.Error
	if errors.As(err, &ie) {
		roh = fmt.Sprintf("%s %s %s", ie.Code, roh, ie.Text)
	}
	gmail := reGmail.MatchString(host)
	if (ie != nil && ie.Code == imap.ResponseCodeAuthenticationFailed) || reAuth.MatchString(roh) {
		if gmail {
			return lang.T("Anmeldung abgelehnt: Benutzer oder Passwort stimmt nicht. Gmail verlangt ein App-Passwort (Google-Konto > Sicherheit > App-Passwörter).")
		}
		return lang.T("Anmeldung abgelehnt: Benutzer oder Passwort stimmt nicht. Passwort prüfen und neu speichern.")
	}
	var dns *net.DNSError
	if (errors.As(err, &dns) && (dns.IsNotFound || dns.IsTemporary)) || reNotFound.MatchString(roh) {
		return lang.T("Server „%s“ nicht gefunden. Schreibweise des IMAP-Servers prüfen.", host)
	}
	if errors.Is(err, syscall.ECONNREFUSED) || reRefused.MatchString(roh) {
		return lang.T("Server „%s“ lehnt Verbindungen auf Port %d ab. Port prüfen (meist 993).", host, port)
	}
	var te *TimeoutError
	var ne net.Error
	if errors.As(err, &te) || (errors.As(err, &ne) && ne.Timeout()) || errors.Is(err, context.DeadlineExceeded) || reTimeout.MatchString(roh) {
		return lang.T("Keine Antwort von „%s“ auf Port %d. Server, Port und Internetverbindung prüfen.", host, port)
	}
	if reTLS.MatchString(roh) {
		return lang.T("Verschlüsselte Verbindung zu „%s“ fehlgeschlagen (%s). Port prüfen: 993 = SSL/TLS, 143 = STARTTLS.", host, cut(err.Error(), 80))
	}
	return lang.T("Verbindung fehlgeschlagen: ") + cut(err.Error(), 160)
}

var (
	reGmail    = regexp.MustCompile(`(?i)gmail|googlemail`)
	reAuth     = regexp.MustCompile(`(?i)AUTHENTICATIONFAILED|Invalid credentials|LOGIN failed|authentication failed`)
	reNotFound = regexp.MustCompile(`ENOTFOUND|EAI_AGAIN|no such host`)
	reRefused  = regexp.MustCompile(`(?i)ECONNREFUSED|connection refused|actively refused`)
	reTimeout  = regexp.MustCompile(`(?i)ETIMEDOUT|timeout|Timed out`)
	reTLS      = regexp.MustCompile(`(?i)CERT|certificate|self.signed|SSL|TLS|wrong version number|x509`)
)

// cut wie String#slice(0, n) (in Zeichen statt UTF-16-Einheiten, die Texte sind Fehlermeldungen).
func cut(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}

var (
	reAppPassword = regexp.MustCompile(`(?i)app(lication)?[- ]?(specific )?password`)
	reImapOff     = regexp.MustCompile(`(?i)not enabled for imap|imap (access |service )?(is |has been )?(disabled|not (enabled|allowed|activated|permitted))|enable imap`)
)

// Refusal: did the server answer and refuse the sign-in, and does it say why? One of the reasons in internal/provider, empty
// if it was something else, such as the network.
func Refusal(err error) string {
	roh := err.Error()
	var ie *imap.Error
	if errors.As(err, &ie) {
		roh = fmt.Sprintf("%s %s %s", ie.Code, roh, ie.Text)
	}
	switch {
	case reAppPassword.MatchString(roh):
		return provider.AppPassword
	case reImapOff.MatchString(roh):
		return provider.ImapOff
	case (ie != nil && ie.Code == imap.ResponseCodeAuthenticationFailed) || reAuth.MatchString(roh):
		return provider.Refused
	}
	return ""
}

// TestResult ist das Ergebnis des Verbindungstests: { ok: true, folders } oder { ok: false, error }.
type TestResult struct {
	OK      bool
	Folders int
	Inbox   int // mails in the inbox, not in the JSON; -1: the server did not say
	Error   string
	Refused string // why the server refused the sign-in (Refusal), not in the JSON
}

func (r TestResult) MarshalJSON() ([]byte, error) {
	if r.OK {
		return json.Marshal(struct {
			OK      bool `json:"ok"`
			Folders int  `json:"folders"`
		}{true, r.Folders})
	}
	return json.Marshal(struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}{false, r.Error})
}

// TestConnection: anmelden, Ordner zaehlen, abmelden. Liest und aendert keine Mails, wirft nicht. Wie
// testConnection in packages/core/src/imap-test.js (Zeitlimits TestTimeouts, wenn o keine setzt).
func TestConnection(ctx context.Context, cred Credentials, o Options) TestResult {
	if o.Timeouts == (Timeouts{}) {
		o.Timeouts = TestTimeouts
	}
	c, err := Dial(ctx, cred, o)
	if err != nil {
		return TestResult{Error: Fehlertext(err, cred.Host, cred.Port), Refused: Refusal(err)}
	}
	defer c.Logout()
	list, err := c.List(ctx)
	if err != nil {
		return TestResult{Error: Fehlertext(err, cred.Host, cred.Port)}
	}
	r := TestResult{OK: true, Folders: len(list), Inbox: -1}
	if _, err := c.Select(ctx, "INBOX", true); err == nil {
		r.Inbox = c.NumMessages()
	}
	return r
}
