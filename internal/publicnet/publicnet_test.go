package publicnet

import (
	"net/netip"
	"testing"
)

func TestPublic(t *testing.T) {
	own := []netip.Prefix{netip.MustParsePrefix("2a02:8109:aaaa::/48"), netip.MustParsePrefix("81.20.30.0/29")}
	for a, want := range map[string]bool{
		"93.184.215.14": true, "2606:2800:21f:cb07::1": true, "::ffff:93.184.215.14": true,
		"127.0.0.1": false, "127.9.9.9": false, "0.0.0.0": false, "10.1.2.3": false, "172.16.0.1": false, "192.168.178.1": false, "::ffff:192.168.178.1": false,
		"169.254.169.254": false, "100.100.1.1": false, "224.0.0.251": false, "255.255.255.255": false, "198.18.0.1": false, "192.0.2.7": false,
		"::1": false, "::": false, "fe80::1": false, "fe80::1%eth0": false, "fd12:3456::1": false, "ff02::1": false, "64:ff9b::c0a8:b201": false, "2002:c0a8:b201::1": false,
		"2a02:8109:aaaa:7::20": false, "81.20.30.2": false, // a device at home with a public address
		"2a02:8109:bbbb::20": true, "81.20.30.9": true,
	} {
		if got := Public(netip.MustParseAddr(a), own); got != want {
			t.Errorf("%s: %v", a, got)
		}
	}
}
