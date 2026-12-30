// Package discover finds the IMAP server of a mail address, so that nobody has to look it up. It asks what mail providers
// publish for this, the most trustworthy first:
//
//  1. the provider's autoconfig file over HTTPS (autoconfig.<domain> or <domain>/.well-known/autoconfig, as for Thunderbird)
//  2. SRV records in the DNS (_imaps._tcp and _imap._tcp, RFC 6186)
//  3. Mozilla's list of providers, the one Thunderbird uses
//  4. the autoconfig file over HTTP: Netcup and others serve it for their customers' domains without a certificate
//  5. 1 and 3 for the providers the domain's mail goes to (MX records), for domains hosted there
//  6. the usual names imap.<domain> and mail.<domain>, and the MX hosts themselves (Netcup, All-Inkl)
//
// An answer counts once an IMAP server with a valid certificate greets there. The mail address itself is sent to nobody, only its
// domain, and to Mozilla only if 1 and 2 have nothing. No password is involved.
package discover

import (
	"context"
	"encoding/xml"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"golang.org/x/net/html/charset"
	"golang.org/x/net/idna"
	"golang.org/x/net/publicsuffix"

	"mail-tools/internal/imapx"
	"mail-tools/internal/lang"
)

const (
	timeLimit = 20 * time.Second // for everything
	stepLimit = 4 * time.Second  // for one request, one DNS lookup or one connection
	readMax   = 256 << 10        // of an autoconfig file
	mxMax     = 4                // mail servers of a domain that are looked at
	mozilla   = "https://autoconfig.thunderbird.net/v1.1/"
)

// Source: where a server comes from.
type Source string

const (
	Provider Source = "provider" // the provider's autoconfig file
	DNS      Source = "dns"      // SRV record
	Mozilla  Source = "mozilla"  // Mozilla's list
	Tried    Source = "tried"    // a usual name at which an IMAP server answered
)

// Server: port 993 or another one with TLS from the start, or port 143 with STARTTLS (what imapx.Dial can do).
type Server struct {
	Host   string
	Port   int
	Source Source
	// OAuth: the provider names OAuth as the only way to log in, which Mail-Tools cannot do
	OAuth bool
}

var (
	ErrAddress  = lang.Error("Das sieht nicht nach einer E-Mail-Adresse aus (name@beispiel.de).")
	ErrNotFound = lang.Error("Zu dieser Adresse ist kein IMAP-Server zu finden. Er steht in der Hilfe des Anbieters.")
	ErrOffline  = lang.Error("Die Suche nach dem IMAP-Server braucht eine Internetverbindung.")
)

// Resolver is the part of net.Resolver that is needed here.
type Resolver interface {
	LookupSRV(ctx context.Context, service, proto, name string) (string, []*net.SRV, error)
	LookupMX(ctx context.Context, name string) ([]*net.MX, error)
}

// Finder looks servers up. The zero value is the one for the real program; the fields are for tests.
type Finder struct {
	Resolver  Resolver
	Transport http.RoundTripper
	Probe     func(ctx context.Context, host string, port int) error
}

// Find returns the IMAP server for a mail address, or ErrAddress, ErrNotFound, ErrOffline.
func (f *Finder) Find(ctx context.Context, address string) (Server, error) {
	domain, err := domainOf(address)
	if err != nil {
		return Server{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, timeLimit)
	defer cancel() // also ends what is still being asked once there is an answer

	// Everything is asked at once and looked at in order. Only Mozilla is asked when its turn comes.
	autoconfig := start(func() []Server {
		return f.config(ctx, "https://autoconfig."+domain+"/mail/config-v1.1.xml", domain, Provider)
	})
	wellKnown := start(func() []Server {
		return f.config(ctx, "https://"+domain+"/.well-known/autoconfig/mail/config-v1.1.xml", domain, Provider)
	})
	srv := start(func() []Server { return f.srv(ctx, domain) })
	plain := start(func() []Server {
		return f.config(ctx, "http://autoconfig."+domain+"/mail/config-v1.1.xml", domain, Provider)
	})
	mx := start(func() mxResult { return f.mx(ctx, domain) })
	names := []func() string{
		func() string { return "imap." + domain },
		func() string { return "mail." + domain },
	}
	hosting := []func() []Server{}
	for i := range mxMax {
		names = append(names, func() string { return at(mx().hosts, i) })
		hosting = append(hosting, start(func() []Server {
			if p := at(mx().providers, i); p != "" {
				return f.config(ctx, "https://autoconfig."+p+"/mail/config-v1.1.xml", domain, Provider)
			}
			return nil
		}))
	}
	usual := []func() []Server{}
	for _, host := range names {
		usual = append(usual, start(func() []Server {
			if h := host(); usableHost(h) && f.probe(ctx, h, 993) == nil {
				return []Server{{Host: h, Port: 993, Source: Tried}}
			}
			return nil
		}))
	}

	steps := append([]func() []Server{
		autoconfig, wellKnown, srv,
		func() []Server { return f.config(ctx, mozilla+domain, domain, Mozilla) },
		plain,
	}, hosting...)
	steps = append(steps, func() (out []Server) {
		asked := []func() []Server{}
		for _, p := range mx().providers {
			asked = append(asked, start(func() []Server { return f.config(ctx, mozilla+p, domain, Mozilla) }))
		}
		for _, answer := range asked {
			out = append(out, answer()...)
		}
		return out
	})
	steps = append(steps, usual...)
	for _, step := range steps {
		for _, s := range step() {
			if s.Source == Tried || f.probe(ctx, s.Host, s.Port) == nil {
				return s, nil
			}
		}
	}
	if mx().offline {
		return Server{}, ErrOffline
	}
	return Server{}, ErrNotFound
}

// start runs fn at once; the function it returns waits for the result.
func start[T any](fn func() T) func() T {
	var out T
	done := make(chan struct{})
	go func() {
		defer close(done)
		out = fn()
	}()
	return func() T {
		<-done
		return out
	}
}

// at: the i-th entry, "" if there are not that many
func at(list []string, i int) string {
	if i < len(list) {
		return list[i]
	}
	return ""
}

// domainOf: the part after the @, as it stands in the DNS (umlauts as xn--)
func domainOf(address string) (string, error) {
	address = strings.TrimSpace(address)
	i := strings.LastIndexByte(address, '@')
	if i < 1 {
		return "", ErrAddress
	}
	d, err := idna.Lookup.ToASCII(address[i+1:])
	if err != nil || !usableHost(d) {
		return "", ErrAddress
	}
	return d, nil
}

var reLabel = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// usableHost: a name on the internet, lowercase, neither an address in digits nor a single word such as localhost. To this
// computer imapx.Dial would connect unencrypted.
func usableHost(h string) bool {
	labels := strings.Split(h, ".")
	if len(h) > 253 || len(labels) < 2 || net.ParseIP(h) != nil || labels[len(labels)-1] == "localhost" {
		return false
	}
	for _, l := range labels {
		if !reLabel.MatchString(l) {
			return false
		}
	}
	return true
}

func (f *Finder) probe(ctx context.Context, host string, port int) error {
	ctx, cancel := context.WithTimeout(ctx, stepLimit)
	defer cancel()
	if f.Probe != nil {
		return f.Probe(ctx, host, port)
	}
	return imapx.Probe(ctx, host, port, imapx.Options{Timeouts: imapx.Timeouts{Connect: stepLimit, Greeting: stepLimit, Socket: stepLimit}})
}

// --- DNS

type mxResult struct {
	hosts     []string // the domain's mail servers, the preferred one first, at most mxMax
	providers []string // their domains, each once, without the one the address has
	offline   bool     // no answer from the DNS
}

func (f *Finder) mx(ctx context.Context, domain string) mxResult {
	ctx, cancel := context.WithTimeout(ctx, stepLimit)
	defer cancel()
	list, err := f.resolver().LookupMX(ctx, domain+".")
	if len(list) == 0 {
		var de *net.DNSError
		return mxResult{offline: errors.As(err, &de) && !de.IsNotFound}
	}
	// Often only a later one leads to the provider: Netcup sets mail.<domain> first, whose certificate has another name, and then
	// its own mail server.
	out := mxResult{}
	for _, r := range list { // sorted by preference
		h := hostname(r.Host)
		if !usableHost(h) || slices.Contains(out.hosts, h) {
			continue
		}
		out.hosts = append(out.hosts, h)
		if p, err := publicsuffix.EffectiveTLDPlusOne(h); err == nil && p != domain && !slices.Contains(out.providers, p) {
			out.providers = append(out.providers, p)
		}
		if len(out.hosts) == mxMax {
			break
		}
	}
	return out
}

func (f *Finder) srv(ctx context.Context, domain string) (out []Server) {
	ctx, cancel := context.WithTimeout(ctx, stepLimit)
	defer cancel()
	for _, service := range []string{"imaps", "imap"} {
		_, list, _ := f.resolver().LookupSRV(ctx, service, "tcp", domain+".")
		for _, r := range list { // sorted by priority; "." says that there is no such service
			if s := (Server{Host: hostname(r.Target), Port: int(r.Port), Source: DNS}); usableHost(s.Host) && (service == "imaps") == (s.Port != 143) {
				out = append(out, s)
			}
		}
	}
	return out
}

func (f *Finder) resolver() Resolver {
	if f.Resolver != nil {
		return f.Resolver
	}
	return systemResolver()
}

func hostname(s string) string { return strings.ToLower(strings.TrimSuffix(strings.TrimSpace(s), ".")) }

// --- Autoconfig files

// config fetches an autoconfig file and returns its IMAP servers; none, if there is no such file.
func (f *Finder) config(ctx context.Context, link, domain string, source Source) []Server {
	ctx, cancel := context.WithTimeout(ctx, stepLimit)
	defer cancel()
	if source == Provider {
		// Some providers answer only with an address. The local part does not matter for the server, so it is a made-up one.
		link += "?emailaddress=" + url.QueryEscape("mail@"+domain)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return nil
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; autoconfig)")
	c := http.Client{Transport: f.Transport, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 || via[0].URL.Scheme == "https" && req.URL.Scheme != "https" {
			return errors.New("redirect refused")
		}
		return nil
	}}
	res, err := c.Do(req)
	if err != nil {
		return nil
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil
	}
	return parse(io.LimitReader(res.Body, readMax), domain, source)
}

// parse reads the format https://wiki.mozilla.org/Thunderbird:Autoconfiguration:ConfigFileFormat
func parse(r io.Reader, domain string, source Source) (out []Server) {
	var file struct {
		XMLName  xml.Name `xml:"clientConfig"`
		Incoming []struct {
			Type           string   `xml:"type,attr"`
			Hostname       string   `xml:"hostname"`
			Port           int      `xml:"port"`
			SocketType     string   `xml:"socketType"`
			Authentication []string `xml:"authentication"`
		} `xml:"emailProvider>incomingServer"`
	}
	d := xml.NewDecoder(r)
	d.CharsetReader = charset.NewReaderLabel
	if d.Decode(&file) != nil {
		return nil
	}
	for _, encryption := range []string{"SSL", "STARTTLS"} { // TLS from the start comes first (RFC 8314)
		for _, in := range file.Incoming {
			s := Server{Host: hostname(strings.ReplaceAll(in.Hostname, "%EMAILDOMAIN%", domain)), Port: in.Port, Source: source}
			if !strings.EqualFold(in.Type, "imap") || strings.TrimSpace(in.SocketType) != encryption || !usableHost(s.Host) ||
				s.Port < 1 || s.Port > 65535 || (encryption == "STARTTLS") != (s.Port == 143) {
				continue
			}
			password := len(in.Authentication) == 0
			for _, a := range in.Authentication {
				password = password || !strings.EqualFold(strings.TrimSpace(a), "OAuth2")
			}
			s.OAuth = !password
			out = append(out, s)
		}
	}
	return out
}
