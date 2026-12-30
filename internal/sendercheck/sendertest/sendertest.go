// Package sendertest signs mails and has the keys for them in an invented DNS, for the tests and cmd/demo.
package sendertest

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"net"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/emersion/go-msgauth/dkim"
)

const selector = "s1"

// DNS knows the keys of the domains Sign was called for. Safe for several goroutines.
type DNS struct {
	mu    sync.Mutex
	keys  map[string]ed25519.PrivateKey
	gone  map[string]bool
	down  map[string]bool
	asked []string
}

func New() *DNS {
	return &DNS{keys: map[string]ed25519.PrivateKey{}, gone: map[string]bool{}, down: map[string]bool{}}
}

// Sign puts a signature of domain over all headers and the body on top of a mail (with CRLF).
func (d *DNS) Sign(mail, domain string) string { return d.SignUntil(mail, domain, time.Time{}) }

// SignUntil: with a signature that expires, unless the time is zero
func (d *DNS) SignUntil(mail, domain string, expires time.Time) string {
	d.mu.Lock()
	key := d.keys[domain]
	if key == nil { // always the same for a domain: a demo started again still knows the keys of its backup
		seed := sha256.Sum256([]byte(domain))
		key = ed25519.NewKeyFromSeed(seed[:])
		d.keys[domain] = key
	}
	d.mu.Unlock()
	var b bytes.Buffer
	if err := dkim.Sign(&b, strings.NewReader(mail), &dkim.SignOptions{Domain: domain, Selector: selector, Signer: key, Expiration: expires,
		HeaderCanonicalization: dkim.CanonicalizationRelaxed, BodyCanonicalization: dkim.CanonicalizationRelaxed}); err != nil {
		panic(err)
	}
	return b.String()
}

// Withdraw: the key of the domain exists no more.
func (d *DNS) Withdraw(domain string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.gone[domain] = true
}

// Disturb: asked for the key of the domain, the DNS gives no clear answer (or does again).
func (d *DNS) Disturb(domain string, down bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.down[domain] = down
}

// Asked: the domains whose keys were asked for since the last call, sorted
func (d *DNS) Asked() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := d.asked
	d.asked = nil
	slices.Sort(out)
	return out
}

// Lookup is a sendercheck.Lookup.
func (d *DNS) Lookup(_ context.Context, name string) ([]string, error) {
	domain := strings.TrimPrefix(strings.TrimSuffix(name, "."), selector+"._domainkey.")
	d.mu.Lock()
	defer d.mu.Unlock()
	d.asked = append(d.asked, domain)
	if d.down[domain] {
		return nil, &net.DNSError{Err: "server misbehaving", Name: name, IsTemporary: true}
	}
	key := d.keys[domain]
	if key == nil || d.gone[domain] {
		return nil, &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
	}
	return []string{"v=DKIM1; k=ed25519; p=" + base64.StdEncoding.EncodeToString(key.Public().(ed25519.PublicKey))}, nil
}
