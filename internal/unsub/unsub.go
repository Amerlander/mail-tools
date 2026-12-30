// Package unsub sends the one-click request to unsubscribe from a newsletter (RFC 8058). Beside the images the backup
// loads if the owner has switched that on (internal/backup/images.go), it is the only place in Mail-Tools that contacts
// a sender. It sends exactly one request, over HTTPS only, to addresses on the internet only, and nothing about the owner
// but the link itself. It never tries again and follows no redirect.
//
// The link identifies the owner to the sender, and so may the host in it. No error of this package contains either.
package unsub

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/netip"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"mail-tools/internal/lang"
	"mail-tools/internal/publicnet"
)

const (
	timeLimit = 20 * time.Second
	readMax   = 64 << 10 // of the answer, which nobody looks at
	// userAgent says what the request is, not who sends it
	userAgent = "Mozilla/5.0 (compatible; List-Unsubscribe=One-Click)"
)

// Error says in the owner's words why unsubscribing is not certain. Sent: the request may have reached the sender.
type Error struct {
	Msg  string
	Sent bool
}

func (e *Error) Error() string { return lang.Word(e.Msg) }

var (
	errLink        = &Error{Msg: "Der Link zum Abmelden ist unbrauchbar. Es wurde nichts gesendet."}
	errHome        = &Error{Msg: "Der Link zum Abmelden führt in dein Heimnetz oder auf diesen Computer. Es wurde nichts gesendet."}
	errUnreachable = &Error{Msg: "Der Server des Absenders ist nicht erreichbar. Es wurde nichts gesendet."}
	errNoAnswer    = &Error{Msg: "Der Absender hat nicht geantwortet. Ob die Abmeldung ankam, ist unklar.", Sent: true}
	errRedirect    = &Error{Msg: "Der Absender hat die Abmeldung nicht bestätigt, sondern auf eine andere Seite verwiesen.", Sent: true}
)

// Client sends the requests. The zero value is the one for the real program.
type Client struct {
	// Only for the demo and the tests (NewForTestServer): the one address on this computer that may be reached
	exempt netip.AddrPort
	roots  *x509.CertPool
}

// NewForTestServer is for the package unsubtest and nobody else: a client that may also reach this one address, although it
// is on this computer. The program never calls it, and no setting leads here (TestRealProgramHasNoWayAround).
func NewForTestServer(addr netip.AddrPort, roots *x509.CertPool) *Client {
	return &Client{exempt: addr, roots: roots}
}

func parse(link string) (*url.URL, error) {
	u, err := url.Parse(link)
	if err != nil || !strings.EqualFold(u.Scheme, "https") || u.Hostname() == "" || u.User != nil {
		return nil, errLink
	}
	u.Fragment = ""
	return u, nil
}

// OneClick unsubscribes with one request. nil: the sender confirmed it (2xx); any other error is an *Error.
func (c *Client) OneClick(ctx context.Context, link string) error {
	u, err := parse(link)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, timeLimit)
	defer cancel()
	var connected atomic.Bool // from here on something may have arrived
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{GotConn: func(httptrace.GotConnInfo) { connected.Store(true) }})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), strings.NewReader("List-Unsubscribe=One-Click"))
	if err != nil {
		return errLink
	}
	req.GetBody = nil // so that net/http cannot send it a second time
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", userAgent)
	t := &http.Transport{
		// No Proxy: a proxy would be what the address check sees. No HTTP/2 either, which comes only on request with
		// a dialer of one's own.
		DialContext:            publicnet.DialContext(timeLimit, c.exempt),
		TLSClientConfig:        &tls.Config{RootCAs: c.roots},
		DisableKeepAlives:      true,
		DisableCompression:     true,
		MaxResponseHeaderBytes: readMax,
	}
	defer t.CloseIdleConnections()
	res, err := t.RoundTrip(req) // not http.Client: no cookies, no redirects
	switch {
	case errors.Is(err, publicnet.ErrHome):
		return errHome
	case err != nil && !connected.Load():
		return errUnreachable
	case err != nil:
		return errNoAnswer
	}
	defer res.Body.Close()
	io.Copy(io.Discard, io.LimitReader(res.Body, readMax))
	switch {
	case res.StatusCode >= 200 && res.StatusCode < 300:
		return nil
	case res.StatusCode >= 300 && res.StatusCode < 400:
		return errRedirect
	}
	return &Error{Msg: lang.T("Der Absender hat die Abmeldung nicht bestätigt (Antwort %d).", res.StatusCode), Sent: true}
}

// CheckPage: may the browser open this link? The browser connects by itself later, so this rules out links that plainly
// lead into the home network, not a name that changes its address in between.
func (c *Client) CheckPage(ctx context.Context, link string) error {
	u, err := parse(link)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, timeLimit/2)
	defer cancel()
	addrs, err := net.DefaultResolver.LookupNetIP(ctx, "ip", u.Hostname())
	if err != nil || len(addrs) == 0 {
		return &Error{Msg: lang.T("Die Seite zum Abmelden ist nicht erreichbar.")}
	}
	own := publicnet.Own()
	for _, a := range addrs {
		if !publicnet.Public(a, own) {
			return &Error{Msg: lang.T("Der Link zum Abmelden führt in dein Heimnetz oder auf diesen Computer. Er wurde nicht geöffnet.")}
		}
	}
	return nil
}
