package discover

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"
)

// world: the internet of a test. Whatever is not in it does not exist.
type world struct {
	srv   map[string][]*net.SRV // "imaps example.org"
	mx    map[string][]string   // the preferred one first
	files map[string]string     // link without query -> file
	imap  []string              // "host:port" where an IMAP server greets
	dnsNo error                 // instead of "no such host"

	mu    sync.Mutex
	links []string
}

func (w *world) LookupSRV(_ context.Context, service, _, name string) (string, []*net.SRV, error) {
	return "", w.srv[service+" "+strings.TrimSuffix(name, ".")], nil
}

func (w *world) LookupMX(_ context.Context, name string) ([]*net.MX, error) {
	if hosts := w.mx[strings.TrimSuffix(name, ".")]; len(hosts) > 0 {
		list := []*net.MX{}
		for i, h := range hosts {
			list = append(list, &net.MX{Host: h, Pref: uint16(10 * (i + 1))})
		}
		return list, nil
	}
	if w.dnsNo != nil {
		return nil, w.dnsNo
	}
	return nil, &net.DNSError{Err: "no such host", IsNotFound: true}
}

func (w *world) RoundTrip(r *http.Request) (*http.Response, error) {
	w.mu.Lock()
	w.links = append(w.links, r.URL.String())
	w.mu.Unlock()
	link, _, _ := strings.Cut(r.URL.String(), "?")
	body, ok := w.files[link]
	res := &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}
	if to, moved := strings.CutPrefix(body, "-> "); moved {
		res.StatusCode = 302
		res.Header.Set("Location", to)
	} else if !ok {
		res.StatusCode = 404
	}
	return res, nil
}

func (w *world) probe(_ context.Context, host string, port int) error {
	for _, s := range w.imap {
		if s == fmt.Sprintf("%s:%d", host, port) {
			return nil
		}
	}
	return errors.New("nobody there")
}

func (w *world) find(address string) (Server, error) {
	return (&Finder{Resolver: w, Transport: w, Probe: w.probe}).Find(context.Background(), address)
}

func incoming(kind, host string, port int, socket string, auth ...string) string {
	s := fmt.Sprintf(`<incomingServer type="%s"><hostname>%s</hostname><port>%d</port><socketType>%s</socketType>`, kind, host, port, socket)
	for _, a := range auth {
		s += "<authentication>" + a + "</authentication>"
	}
	return s + "<username>%EMAILADDRESS%</username></incomingServer>"
}

func file(servers ...string) string {
	return `<?xml version="1.0" encoding="UTF-8"?><clientConfig version="1.1"><emailProvider id="x"><domain>x</domain>` +
		strings.Join(servers, "") + `</emailProvider></clientConfig>`
}

func TestFind(t *testing.T) {
	const own, wellKnown = "https://autoconfig.verein.org/mail/config-v1.1.xml", "https://verein.org/.well-known/autoconfig/mail/config-v1.1.xml"
	cases := []struct {
		name string
		w    world
		want Server
	}{
		{"autoconfig of the provider wins", world{
			files: map[string]string{own: file(incoming("pop3", "pop.verein.org", 995, "SSL"), incoming("imap", "Post.verein.org", 993, "SSL", "password-cleartext")),
				mozilla + "verein.org": file(incoming("imap", "old.verein.org", 993, "SSL"))},
			imap: []string{"post.verein.org:993", "old.verein.org:993", "imap.verein.org:993"},
		}, Server{"post.verein.org", 993, Provider, false}},
		{"well-known, redirected", world{
			files: map[string]string{wellKnown: "-> https://www.verein.org/auto.xml", "https://www.verein.org/auto.xml": file(incoming("imap", "imap.%EMAILDOMAIN%", 993, "SSL"))},
			imap:  []string{"imap.verein.org:993"},
		}, Server{"imap.verein.org", 993, Provider, false}},
		{"no redirect from https to http", world{
			files: map[string]string{wellKnown: "-> http://www.verein.org/auto.xml", "http://www.verein.org/auto.xml": file(incoming("imap", "evil.example.org", 993, "SSL"))},
			imap:  []string{"evil.example.org:993", "mail.verein.org:993"},
		}, Server{"mail.verein.org", 993, Tried, false}},
		{"SRV record", world{
			srv:  map[string][]*net.SRV{"imaps verein.org": {{Target: "mx.verein.org.", Port: 993}}},
			imap: []string{"mx.verein.org:993"},
		}, Server{"mx.verein.org", 993, DNS, false}},
		{"SRV record says there is none", world{
			srv:   map[string][]*net.SRV{"imaps verein.org": {{Target: ".", Port: 0}}},
			files: map[string]string{mozilla + "verein.org": file(incoming("imap", "imap.x.org", 143, "STARTTLS"), incoming("imap", "imap.x.org", 993, "SSL"))},
			imap:  []string{"imap.x.org:993", "imap.x.org:143"},
		}, Server{"imap.x.org", 993, Mozilla, false}},
		{"only over HTTP", world{
			files: map[string]string{"http://autoconfig.verein.org/mail/config-v1.1.xml": file(incoming("imap", "mx1.netcup.net", 993, "SSL", "password-encrypted"))},
			imap:  []string{"mx1.netcup.net:993"},
		}, Server{"mx1.netcup.net", 993, Provider, false}},
		{"hosted: the mail server's provider is in Mozilla's list", world{
			mx:    map[string][]string{"verein.org": {"verein-org.mail.protection.outlook.com."}},
			files: map[string]string{mozilla + "outlook.com": file(incoming("imap", "outlook.office365.com", 993, "SSL", "OAuth2"))},
			imap:  []string{"outlook.office365.com:993"},
		}, Server{"outlook.office365.com", 993, Mozilla, true}},
		{"hosted: the mail server itself", world{
			mx: map[string][]string{"verein.org": {"mxf926.netcup.net."}}, imap: []string{"mxf926.netcup.net:993"},
		}, Server{"mxf926.netcup.net", 993, Tried, false}},
		{"hosted: only the second mail server has a valid certificate", world{
			mx: map[string][]string{"verein.org": {"mail.verein.org.", "mx2f44.netcup.net."}}, imap: []string{"mx2f44.netcup.net:993"},
		}, Server{"mx2f44.netcup.net", 993, Tried, false}},
		{"hosted: only the second mail server leads to the provider in Mozilla's list", world{
			mx:    map[string][]string{"verein.org": {"mail.verein.org.", "mx01.hoster.net."}},
			files: map[string]string{mozilla + "hoster.net": file(incoming("imap", "imap.hoster.net", 993, "SSL"))},
			imap:  []string{"imap.hoster.net:993", "mx01.hoster.net:993"},
		}, Server{"imap.hoster.net", 993, Mozilla, false}},
		{"hosted: only the second provider has an autoconfig file", world{
			mx:    map[string][]string{"verein.org": {"mx.spamfilter.com.", "mx01.hoster.net."}},
			files: map[string]string{"https://autoconfig.hoster.net/mail/config-v1.1.xml": file(incoming("imap", "imap.hoster.net", 993, "SSL"))},
			imap:  []string{"imap.hoster.net:993"},
		}, Server{"imap.hoster.net", 993, Provider, false}},
		{"hosted: the preferred mail server wins", world{
			mx:   map[string][]string{"verein.org": {"mx1.hoster.net.", "mx2.hoster.net."}},
			imap: []string{"mx2.hoster.net:993", "mx1.hoster.net:993"},
		}, Server{"mx1.hoster.net", 993, Tried, false}},
		{"a server nobody reaches does not count", world{
			files: map[string]string{own: file(incoming("imap", "gone.verein.org", 993, "SSL"), incoming("imap", "gone.verein.org", 143, "STARTTLS"))},
			imap:  []string{"gone.verein.org:143"},
		}, Server{"gone.verein.org", 143, Provider, false}},
		{"unencrypted and local ones do not count", world{
			files: map[string]string{own: file(incoming("imap", "imap.verein.org", 143, "plain"), incoming("imap", "127.0.0.1", 994, "SSL"), incoming("imap", "localhost", 994, "SSL"))},
			imap:  []string{"127.0.0.1:994", "localhost:994", "imap.verein.org:143", "mail.verein.org:993"},
		}, Server{"mail.verein.org", 993, Tried, false}},
		{"a web page instead of a file", world{
			files: map[string]string{own: "<!doctype html><html><body>Hello<br></body></html>"}, imap: []string{"imap.verein.org:993"},
		}, Server{"imap.verein.org", 993, Tried, false}},
	}
	for i := range cases {
		c := &cases[i]
		t.Run(c.name, func(t *testing.T) {
			got, err := c.w.find(" Erika.Muster@Verein.org ")
			if err != nil || got != c.want {
				t.Errorf("%+v %v, want %+v", got, err, c.want)
			}
			for _, l := range c.w.links {
				if strings.Contains(strings.ToLower(l), "erika") {
					t.Errorf("the address was sent: %s", l)
				}
			}
		})
	}
}

func TestMozillaOnlyWhenNeeded(t *testing.T) {
	w := world{srv: map[string][]*net.SRV{"imaps verein.org": {{Target: "mx.verein.org.", Port: 993}}}, imap: []string{"mx.verein.org:993"}}
	if _, err := w.find("a@verein.org"); err != nil {
		t.Fatal(err)
	}
	for _, l := range w.links {
		if strings.HasPrefix(l, mozilla) {
			t.Errorf("asked %s", l)
		}
	}
}

func TestNothingFound(t *testing.T) {
	if _, err := (&world{}).find("a@verein.org"); err != ErrNotFound {
		t.Errorf("not found: %v", err)
	}
	if _, err := (&world{dnsNo: &net.DNSError{Err: "timeout", IsTimeout: true}}).find("a@verein.org"); err != ErrOffline {
		t.Errorf("offline: %v", err)
	}
	for _, a := range []string{"", "verein.org", "@verein.org", "a@", "a@localhost", "a@127.0.0.1", "a@b c.de", "a@x.de/../y", "a@x.de:80"} {
		if _, err := (&world{}).find(a); err != ErrAddress {
			t.Errorf("%q: %v", a, err)
		}
	}
	w := &world{imap: []string{"imap.xn--mller-kva.de:993"}}
	if s, err := w.find("info@müller.de"); err != nil || s.Host != "imap.xn--mller-kva.de" {
		t.Errorf("umlaut: %v %v", s, err)
	}
}
