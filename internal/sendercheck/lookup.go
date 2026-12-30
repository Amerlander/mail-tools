package sendercheck

import (
	"context"
	"errors"
	"net"
	"strings"
	"sync"
	"time"

	"mail-tools/internal/rules"
)

// Lookup asks the DNS for the TXT records of a name, which ends in a dot. Only a *net.DNSError with IsNotFound says that there are none.
type Lookup func(ctx context.Context, name string) ([]string, error)

// lookupTime is how long one key may take. Windows does not listen to a context, its query goes on in the background then.
const lookupTime = 5 * time.Second

// Checker checks the mails of one run and asks for each key once, whatever the answer. Make a new one for the next run. Safe for
// several goroutines.
type Checker struct {
	lookup Lookup
	limit  time.Duration

	mu    sync.Mutex
	asked map[string]*answer
	vain  int // so many keys in a row, up to the last one, without a clear answer
}

type answer struct {
	done chan struct{} // closed once the rest is there
	txts []string
	err  error
}

// New: nil asks the DNS of this computer; tests and the demo bring an invented one.
func New(lookup Lookup) *Checker {
	if lookup == nil {
		lookup = secondOpinion(net.DefaultResolver.LookupTXT, (&net.Resolver{PreferGo: true}).LookupTXT)
	}
	return &Checker{lookup: lookup, limit: lookupTime, asked: map[string]*answer{}}
}

// secondOpinion asks the resolver of the system, which knows about VPNs and the like, and without a clear answer Go's own. On Windows
// the first one is unclear in two cases though the DNS works: a missing name asked for again within seconds comes back as a
// timeout, and a key behind two aliases (CNAME) comes back as no records, without an error.
func secondOpinion(system, own Lookup) Lookup {
	return func(ctx context.Context, name string) ([]string, error) {
		if txts, err := system(ctx, name); len(txts) > 0 && err == nil || notFound(err) {
			return txts, err
		}
		return own(ctx, name)
	}
}

func notFound(err error) bool {
	var d *net.DNSError
	return errors.As(err, &d) && d.IsNotFound && !d.IsTemporary && !d.IsTimeout
}

// noKeyText tells reasonOf that the key does not exist; the library passes on nothing but the text of an error.
const noKeyText = "[mail-tools: the key does not exist]"

// Errors for the library. It takes only a net.Error that calls itself temporary for a disturbed DNS, everything else for a missing key.
var (
	errNoKey     = errors.New(noKeyText)
	errNotAsked  = errors.New("not asked for")
	errDisturbed = &net.DNSError{Err: "no clear answer", IsTemporary: true}
)

// key: the records of name, for a signature of a domain that belongs to org.
func (c *Checker) key(ctx context.Context, name, org string) ([]string, error) {
	name = strings.ToLower(name)
	if !plainName(name) || rules.OrgDomain(name) != org {
		return nil, errNotAsked
	}
	c.mu.Lock()
	a := c.asked[name]
	if a == nil {
		a = &answer{done: make(chan struct{})}
		c.asked[name] = a
		go c.ask(a, name+".") // the dot keeps the system from trying the domain of its own network
	}
	c.mu.Unlock()
	select {
	case <-a.done:
		return a.txts, a.err
	case <-ctx.Done():
		return nil, errDisturbed
	}
}

// ask does not end with the mail that asked first, others may wait for the same key.
func (c *Checker) ask(a *answer, name string) {
	defer close(a.done)
	ctx, cancel := context.WithTimeout(context.Background(), c.limit)
	defer cancel()
	type reply struct {
		txts []string
		err  error
	}
	got := make(chan reply, 1)
	go func() {
		txts, err := c.lookup(ctx, name)
		got <- reply{txts, err}
	}()
	a.err = errDisturbed
	select {
	case r := <-got:
		switch {
		case notFound(r.err):
			a.err = errNoKey
		case r.err == nil && len(r.txts) > 0:
			a.txts, a.err = r.txts, nil
		}
	case <-ctx.Done():
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if a.err == errDisturbed {
		c.vain++
	} else {
		c.vain = 0
	}
}

// downAfter: so many keys in a row without a clear answer mean that it is not single domains whose DNS is disturbed.
const downAfter = 5

// Down: the DNS as a whole seems to be out of reach. A long run had better go on later.
func (c *Checker) Down() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.vain >= downAfter
}

// plainName: a name the DNS can have. A forger could otherwise write one that the resolver refuses, which would pass for a
// disturbed DNS and leave the mail unchecked for good.
func plainName(s string) bool {
	if len(s) > 253 {
		return false
	}
	for label := range strings.SplitSeq(s, ".") {
		if label == "" || len(label) > 63 || strings.ContainsFunc(label, func(r rune) bool {
			return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_')
		}) {
			return false
		}
	}
	return true
}
