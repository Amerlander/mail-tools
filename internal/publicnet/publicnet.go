// Package publicnet connects to addresses a mail names, and then only on the internet: never to this computer or into the home network. A mail
// could otherwise have Mail-Tools call the router or another device there.
package publicnet

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"syscall"
	"time"
)

// ErrHome: the address is on this computer or in the home network. Nothing was sent.
var ErrHome = errors.New("not an address on the internet")

// DialContext is for the transport of an HTTP client, which must not have a proxy: that would be what the check sees. exempt is for tests and the
// demo only, the one address on this computer that may be reached all the same (the zero value: none).
func DialContext(limit time.Duration, exempt netip.AddrPort) func(ctx context.Context, network, address string) (net.Conn, error) {
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		own := Own()
		d := net.Dialer{Timeout: limit, Control: func(_, address string, _ syscall.RawConn) error {
			// The address the connection really goes to, after the name was looked up: a name can point anywhere
			a, err := netip.ParseAddrPort(address)
			if err != nil || !(exempt.IsValid() && a == exempt) && !Public(a.Addr(), own) {
				return ErrHome
			}
			return nil
		}}
		return d.DialContext(ctx, network, address)
	}
}

// notPublic: what netip does not know as private or local but does not lead to a sender on the internet either
var notPublic = func() (out []netip.Prefix) {
	for _, s := range []string{
		"0.0.0.0/8", "100.64.0.0/10" /* provider's NAT, Tailscale */, "192.0.0.0/24", "192.0.2.0/24", "192.88.99.0/24", "198.18.0.0/15",
		"198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4",
		"2001::/23" /* Teredo and other special ones */, "2001:db8::/32", "2002::/16" /* 6to4: contains an IPv4 address */, "3fff::/20",
	} {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}()

var globalIPv6 = netip.MustParsePrefix("2000::/3")

// Public: is this an address on the internet, outside the networks this computer is in (Own)?
func Public(a netip.Addr, own []netip.Prefix) bool {
	a = a.Unmap().WithZone("")
	if !a.IsGlobalUnicast() || a.IsPrivate() || a.Is6() && !globalIPv6.Contains(a) { // not: loopback, link-local, multicast, unspecified
		return false
	}
	for _, list := range [][]netip.Prefix{notPublic, own} {
		for _, p := range list {
			if p.Contains(a) {
				return false
			}
		}
	}
	return true
}

// Own: the networks of this computer. With IPv6 the devices at home have public addresses too, told apart only by
// the prefix the provider gave the home: /48 is the largest one usual.
func Own() (out []netip.Prefix) {
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		n, ok := a.(*net.IPNet)
		if !ok {
			continue
		}
		ip, ok := netip.AddrFromSlice(n.IP)
		if !ok {
			continue
		}
		ip = ip.Unmap()
		bits, _ := n.Mask.Size()
		if bits == 0 {
			continue // would be everything
		}
		if ip.Is6() {
			bits = min(bits, 48)
		}
		if p, err := ip.Prefix(bits); err == nil {
			out = append(out, p)
		}
	}
	return out
}
