package sendercheck

import (
	"bytes"
	"context"
	"crypto"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/emersion/go-msgauth/dkim"
)

// dns is an invented DNS: records by name without the last dot.
type dns struct {
	mu      sync.Mutex
	records map[string][]string
	fail    error // for every name
	asked   []string
}

func (d *dns) lookup(_ context.Context, name string) ([]string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	name = strings.TrimSuffix(name, ".")
	d.asked = append(d.asked, name)
	if d.fail != nil {
		return nil, d.fail
	}
	if r, ok := d.records[name]; ok {
		return r, nil
	}
	return nil, &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
}

type world struct {
	*testing.T
	dns
	keys map[string]crypto.Signer // by selector
}

func newWorld(t *testing.T) *world {
	return &world{T: t, dns: dns{records: map[string][]string{}}, keys: map[string]crypto.Signer{}}
}

// key makes a key and publishes it.
func (w *world) key(selector, domain string) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		w.Fatal(err)
	}
	w.keys[selector] = priv
	w.records[selector+"._domainkey."+domain] = []string{"v=DKIM1; k=ed25519; p=" + base64.StdEncoding.EncodeToString(pub)}
}

func (w *world) sign(mail, selector, domain string, change ...func(*dkim.SignOptions)) string {
	w.Helper()
	if w.keys[selector] == nil {
		w.key(selector, domain)
	}
	o := &dkim.SignOptions{Domain: domain, Selector: selector, Signer: w.keys[selector], HeaderCanonicalization: dkim.CanonicalizationRelaxed,
		BodyCanonicalization: dkim.CanonicalizationRelaxed}
	for _, f := range change {
		f(o)
	}
	var b bytes.Buffer
	if err := dkim.Sign(&b, strings.NewReader(mail), o); err != nil {
		w.Fatal(err)
	}
	return b.String()
}

func (w *world) check(mail string) Result {
	return New(w.lookup).Check(context.Background(), []byte(mail))
}

func (w *world) want(what string, got Result, state State, reason Reason) {
	w.Helper()
	if got.State != state || got.Reason != reason {
		w.Errorf("%s: %+v, want %s %s", what, got, state, reason)
	}
	if (got.State == Confirmed) != (got.Domain != "") {
		w.Errorf("%s: a domain only if confirmed: %+v", what, got)
	}
}

const plain = "Received: from out.bank.example by mx.provider.example; Sun, 27 Dec 2026 10:00:00 +0100\r\n" +
	"From: Die Bank <info@bank.example>\r\n" +
	"To: erika@privat.example\r\n" +
	"Subject: Kontoauszug\r\n" +
	"List-Unsubscribe: <https://bank.example/u/1>\r\n" +
	"List-Unsubscribe-Post: List-Unsubscribe=One-Click\r\n" +
	"\r\n" +
	"Guten Tag,\r\n\r\nanbei der Auszug.\r\n"

func expired(o *dkim.SignOptions) { o.Expiration = time.Now().Add(-time.Hour) }

func TestResults(t *testing.T) {
	w := newWorld(t)
	valid := w.sign(plain, "s1", "bank.example")
	got := w.check(valid)
	w.want("valid", got, Confirmed, "")
	if got.Domain != "bank.example" || !slices.Equal(got.Covers, []string{ListUnsubscribe, ListUnsubscribePost}) {
		t.Errorf("valid: %+v", got)
	}
	w.want("line ends of a backup", w.check(strings.ReplaceAll(valid, "\r\n", "\n")), Confirmed, "")
	w.want("not signed", w.check(plain), Unconfirmed, Unsigned)
	w.want("changed body", w.check(strings.Replace(valid, "der Auszug", "die Rechnung", 1)), Unconfirmed, Broken)
	w.want("longer body", w.check(valid+"PS\r\n"), Unconfirmed, Broken)
	w.want("changed subject", w.check(strings.Replace(valid, "Kontoauszug", "Mahnung", 1)), Unconfirmed, Broken)
	w.want("expired", w.check(w.sign(plain, "s1", "bank.example", expired)), Unchecked, Expired)

	w.asked = nil
	w.want("foreign", w.check(w.sign(plain, "s1", "mailer.example")), Unconfirmed, Foreign)
	if len(w.asked) > 0 {
		t.Errorf("asked for the key of somebody else: %v", w.asked)
	}

	delete(w.records, "s1._domainkey.bank.example")
	w.want("missing key", w.check(valid), Unchecked, NoKey)
	for what, r := range map[string][]string{
		"withdrawn key": {"v=DKIM1; p="}, "malformed key": {"v=DKIM1; k=ed25519; p=abc"}, "two keys": {"v=DKIM1; p=", "v=DKIM1; p="},
	} {
		w.records["s1._domainkey.bank.example"] = r
		w.want(what, w.check(valid), Unconfirmed, Unusable)
	}
	w.key("s1", "bank.example")
	w.want("another key", w.check(valid), Unconfirmed, Broken)
}

func TestRSA(t *testing.T) {
	w := newWorld(t)
	for bits, want := range map[int]State{2048: Confirmed, 1024: Confirmed} {
		k, err := rsa.GenerateKey(rand.Reader, bits)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := x509.MarshalPKIXPublicKey(&k.PublicKey)
		w.keys["r"] = k
		w.records["r._domainkey.bank.example"] = []string{"v=DKIM1; k=rsa; p=" + base64.StdEncoding.EncodeToString(b)}
		w.want(fmt.Sprint(bits), w.check(w.sign(plain, "r", "bank.example")), want, "")
	}
}

func TestDisturbedDNS(t *testing.T) {
	w := newWorld(t)
	mail := w.sign(plain, "s1", "bank.example")
	for what, err := range map[string]error{
		"temporary":            &net.DNSError{Err: "server misbehaving", IsTemporary: true},
		"unmarked, as Windows": &net.DNSError{Err: "dnsquery: DNS server failure."},
		"something else":       errors.New("no network"),
		"both at once":         &net.DNSError{Err: "?", IsNotFound: true, IsTemporary: true},
	} {
		w.fail = err
		w.want(what, w.check(mail), Unchecked, NoDNS)
	}
	w.fail = nil
	w.records["s1._domainkey.bank.example"] = nil
	w.want("no records, but no error", w.check(mail), Unchecked, NoDNS)

	// a resolver that listens to no context, as that of Windows
	hang := make(chan struct{})
	defer close(hang)
	c := New(func(context.Context, string) ([]string, error) { <-hang; return nil, nil })
	c.limit = 20 * time.Millisecond
	w.want("too slow", c.Check(context.Background(), []byte(mail)), Unchecked, NoDNS)
	c = New(func(context.Context, string) ([]string, error) { <-hang; return nil, nil })
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	w.want("cancelled", c.Check(ctx, []byte(mail)), Unchecked, NoDNS)
}

func TestSender(t *testing.T) {
	w := newWorld(t)
	valid := w.sign(plain, "s1", "bank.example")
	from := "From: Die Bank <info@bank.example>\r\n"
	for what, mail := range map[string]string{
		"second From on top":           "From: x@evil.example\r\n" + valid,
		"second From below":            strings.Replace(valid, "To: ", "From: x@evil.example\r\nTo: ", 1),
		"the same From twice":          from + valid,
		"second From, odd writing":     "fROM : x@evil.example\r\n" + valid,
		"no From":                      strings.Replace(valid, from, "", 1),
		"From without a domain":        strings.Replace(valid, from, "From: Die Bank\r\n", 1),
		"From in one's own network":    strings.Replace(valid, from, "From: nas@localhost\r\n", 1),
		"second From in the odd fold ": "From\r\n : x@evil.example\r\n" + valid,
	} {
		w.want(what, w.check(mail), Unconfirmed, NoSender)
	}
	// signed as it is, and still not one sender
	two := strings.Replace(plain, from, "From: info@bank.example, x@evil.example\r\n", 1)
	w.want("two addresses", w.check(w.sign(two, "s1", "bank.example")), Unconfirmed, NoSender)

	for _, x := range []struct {
		from, signer string
		state        State
		reason       Reason
	}{
		{"info@news.bank.example", "bank.example", Confirmed, ""},
		{"info@bank.example", "mail.bank.example", Confirmed, ""},
		{"info@BANK.example", "Bank.Example", Confirmed, ""},
		{"info@bücher.example", "xn--bcher-kva.example", Confirmed, ""},
		{"info@one.co.uk", "two.co.uk", Unconfirmed, Foreign},
		{"info@one.co.uk", "co.uk", Unconfirmed, Foreign},
		{"info@bank.example", "notbank.example", Unconfirmed, Foreign},
		{"info@bank.example", "bank.example.evil.example", Unconfirmed, Foreign},
	} {
		w := newWorld(t)
		w.key("s", strings.ToLower(x.signer))
		mail := w.sign(strings.Replace(plain, "info@bank.example", x.from, 1), "s", x.signer)
		w.want(x.from+" signed by "+x.signer, w.check(mail), x.state, x.reason)
	}
}

// What no DNS can have is not asked for: the error would pass for a disturbed DNS.
func TestOddNames(t *testing.T) {
	w := newWorld(t)
	valid := w.sign(plain, "s1", "bank.example")
	w.fail = errors.New("invalid name")
	w.asked = nil
	for _, x := range [][2]string{
		{"s=s1", "s=s1..x"}, {"s=s1", "s=" + strings.Repeat("a", 64)}, {"s=s1", "s=ä"}, {"s=s1", "s=a!b"}, {"s=s1", "s="},
		{"d=bank.example", "d=bank.example."}, {"d=bank.example", "d=ｂank.example"},
	} {
		mail := strings.Replace(valid, x[0]+";", x[1]+";", 1)
		if mail == valid {
			t.Fatal("not replaced: " + x[0])
		}
		if got := w.check(mail); got.State != Unconfirmed {
			t.Errorf("%s: %+v", x[1], got)
		}
	}
	if len(w.asked) > 0 {
		t.Errorf("asked: %q", w.asked)
	}
}

func TestSeveralSignatures(t *testing.T) {
	w := newWorld(t)
	own := w.sign(plain, "s1", "bank.example")
	w.want("a foreign one on top", w.check(w.sign(own, "m", "mailer.example")), Confirmed, "")
	w.want("a foreign one below", w.check(w.sign(w.sign(plain, "m", "mailer.example"), "s1", "bank.example")), Confirmed, "")
	delete(w.records, "s2._domainkey.bank.example")
	both := w.sign(own, "s2", "bank.example")
	delete(w.records, "s2._domainkey.bank.example")
	w.want("one key missing", w.check(both), Confirmed, "")
	changed := strings.Replace(both, "Auszug", "Einzug", 1)
	w.want("one key missing, one broken", w.check(changed), Unconfirmed, Broken)
	w.want("one expired, one broken", w.check(w.sign(changed, "s3", "bank.example", expired)), Unchecked, Expired)

	// A crowd of foreign ones does not hide the own one, and of a crowd of own ones only some are checked.
	var crowd strings.Builder
	for i := range 50 {
		fmt.Fprintf(&crowd, "DKIM-Signature: v=1; a=ed25519-sha256; d=evil%d.example; s=x; h=From; bh=AAAA; b=AAAA\r\n", i)
	}
	w.want("50 foreign ones", w.check(crowd.String()+own), Confirmed, "")
	w.asked = nil
	w.want("50 own ones", w.check(strings.ReplaceAll(strings.ReplaceAll(crowd.String(), "d=evil", "d=a"), ".example;", ".bank.example;")+plain), Unchecked, NoKey)
	if len(w.asked) != maxSignatures {
		t.Errorf("%d keys asked for", len(w.asked))
	}
}

func TestCovers(t *testing.T) {
	w := newWorld(t)
	only := func(h ...string) func(*dkim.SignOptions) { return func(o *dkim.SignOptions) { o.HeaderKeys = h } }
	covers := func(what, mail string, want ...string) {
		t.Helper()
		got := w.check(mail)
		w.want(what, got, Confirmed, "")
		if !slices.Equal(got.Covers, want) {
			t.Errorf("%s: covers %v, want %v", what, got.Covers, want)
		}
	}
	covers("none", w.sign(plain, "s1", "bank.example", only("From")))
	covers("one", w.sign(plain, "s1", "bank.example", only("From", "List-Unsubscribe")), ListUnsubscribe)
	// each signature one of them: a request needs one that covers both
	covers("one each", w.sign(w.sign(plain, "s1", "bank.example", only("From", "List-Unsubscribe")), "s1", "bank.example", only("From", "List-Unsubscribe-Post")),
		ListUnsubscribePost)
	covers("the better one", w.sign(w.sign(plain, "s1", "bank.example"), "s1", "bank.example", only("From")), ListUnsubscribe, ListUnsubscribePost)
	covers("a link of somebody else on top", "List-Unsubscribe: <https://evil.example>\r\n"+w.sign(plain, "s1", "bank.example"), ListUnsubscribePost)
	without := strings.Replace(plain, "List-Unsubscribe-Post: List-Unsubscribe=One-Click\r\n", "", 1)
	covers("signed as missing", w.sign(without, "s1", "bank.example", only("From", "List-Unsubscribe", "List-Unsubscribe-Post")), ListUnsubscribe)
}

func TestEachKeyOnce(t *testing.T) {
	w := newWorld(t)
	valid, missing := w.sign(plain, "s1", "bank.example"), w.sign(plain, "s2", "bank.example")
	delete(w.records, "s2._domainkey.bank.example")
	c := New(w.lookup)
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() { w.want("valid", c.Check(context.Background(), []byte(valid)), Confirmed, "") })
		wg.Go(func() { w.want("missing", c.Check(context.Background(), []byte(missing)), Unchecked, NoKey) })
	}
	wg.Wait()
	if len(w.asked) != 2 {
		t.Errorf("asked: %v", w.asked)
	}
}

func TestSecondOpinion(t *testing.T) {
	missing := &net.DNSError{IsNotFound: true}
	for _, x := range []struct {
		what  string
		txts  []string
		err   error
		asked bool
	}{
		{"key", []string{"k"}, nil, false}, {"missing", nil, missing, false},
		{"unclear", nil, &net.DNSError{Err: "dnsquery: timeout"}, true}, {"nothing", nil, nil, true},
	} {
		asked := false
		secondOpinion(func(context.Context, string) ([]string, error) { return x.txts, x.err },
			func(context.Context, string) ([]string, error) { asked = true; return nil, missing })(context.Background(), "x.")
		if asked != x.asked {
			t.Errorf("%s: asked again = %v", x.what, asked)
		}
	}
}
