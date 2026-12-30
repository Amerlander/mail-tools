package discover

import (
	"cmp"
	"encoding/binary"
	"net"
	"slices"
	"strconv"
	"strings"
)

// What dns_darwin.go gets from macOS: replies one by one, and records as they stand in the DNS (RFC 1035, 2782).

const (
	typeMX  = 15
	typeSRV = 33

	dnsNoSuchName   = -65538
	dnsNoSuchRecord = -65554
	dnsTimedOut     = -65568
)

// dnsAnswer collects the replies to one question.
type dnsAnswer struct {
	want    uint16
	records [][]byte
	code    int32
	done    bool
}

// add takes one reply. more: another one follows at once.
func (a *dnsAnswer) add(added, more bool, code int32, rrtype uint16, record []byte) {
	switch {
	case code != 0:
		a.code, a.done = code, true
		if len(a.records) > 0 {
			a.code = 0
		}
		return
	case rrtype == a.want && added && record != nil: // else the name is an alias, and the answer is still to come
		a.records = append(a.records, record)
	}
	a.done = !more && len(a.records) > 0
}

func dnsError(name string, code int32) error {
	e := &net.DNSError{Err: "DNS " + strconv.Itoa(int(code)), Name: name}
	switch code {
	case dnsNoSuchName, dnsNoSuchRecord:
		// Without a connection macOS says the same
		if online() {
			e.Err, e.IsNotFound = "no such host", true
		}
	case dnsTimedOut:
		e.IsTimeout = true
	}
	return e
}

// online: this computer has an address that leads beyond itself.
func online() bool {
	list, err := net.InterfaceAddrs()
	return err != nil || slices.ContainsFunc(list, func(a net.Addr) bool {
		n, ok := a.(*net.IPNet)
		return ok && n.IP.IsGlobalUnicast()
	})
}

// dnsName reads a name: parts with their length in front, up to an empty one.
func dnsName(b []byte) (string, bool) {
	var parts []string
	for len(b) > 0 {
		n := int(b[0])
		if n == 0 {
			return strings.Join(parts, ".") + ".", true
		}
		if n > 63 || len(b) < n+1 {
			break
		}
		parts, b = append(parts, string(b[1:n+1])), b[n+1:]
	}
	return "", false
}

// parseMX: the preferred one first
func parseMX(records [][]byte) (out []*net.MX) {
	for _, r := range records {
		if len(r) < 3 {
			continue
		}
		if host, ok := dnsName(r[2:]); ok {
			out = append(out, &net.MX{Host: host, Pref: binary.BigEndian.Uint16(r)})
		}
	}
	slices.SortStableFunc(out, func(a, b *net.MX) int { return cmp.Compare(a.Pref, b.Pref) })
	return out
}

// parseSRV: by priority, then the one with more weight first
func parseSRV(records [][]byte) (out []*net.SRV) {
	for _, r := range records {
		if len(r) < 7 {
			continue
		}
		if host, ok := dnsName(r[6:]); ok {
			out = append(out, &net.SRV{Target: host, Priority: binary.BigEndian.Uint16(r), Weight: binary.BigEndian.Uint16(r[2:]), Port: binary.BigEndian.Uint16(r[4:])})
		}
	}
	slices.SortStableFunc(out, func(a, b *net.SRV) int {
		return cmp.Or(cmp.Compare(a.Priority, b.Priority), cmp.Compare(b.Weight, a.Weight))
	})
	return out
}
