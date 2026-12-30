package discover

import (
	"context"
	"errors"
	"net"
	"os"
	"testing"
	"time"
)

func TestRecordsOfTheDNS(t *testing.T) {
	name := "\x05mail2\x07example\x03org\x00"
	mx := parseMX([][]byte{[]byte("\x00\x14" + name), []byte("\x00\x0a\x04mail\x07example\x03org\x00"), []byte("\x00"), []byte("\x00\x05\x09short"), []byte("\x00\x00\x00")})
	if len(mx) != 3 || mx[0].Host != "." || mx[1].Host != "mail.example.org." || mx[1].Pref != 10 || mx[2].Host != "mail2.example.org." {
		t.Errorf("MX: %+v", mx)
	}
	srv := parseSRV([][]byte{[]byte("\x00\x01\x00\x00\x03\xe1" + name), []byte("\x00\x00\x00\x01\x00\x8f" + name), []byte("\x00\x00\x00\x05\x03\xe1" + name), []byte("\x00\x00\x00\x00\x00\x00")})
	if len(srv) != 3 || srv[0].Port != 993 || srv[0].Weight != 5 || srv[1].Port != 143 || srv[2].Priority != 1 || srv[2].Target != "mail2.example.org." {
		t.Errorf("SRV: %+v", srv)
	}
}

func TestRepliesOfTheDNS(t *testing.T) {
	a := &dnsAnswer{want: typeMX}
	a.add(true, false, 0, 5, []byte("alias")) // the name is an alias: the answer follows
	if a.done {
		t.Error("done after the alias")
	}
	a.add(true, true, 0, typeMX, []byte("1"))
	if a.done {
		t.Error("done although more follows")
	}
	a.add(true, false, 0, typeMX, []byte("2"))
	if !a.done || len(a.records) != 2 || a.code != 0 {
		t.Errorf("%+v", a)
	}
	b := &dnsAnswer{want: typeMX}
	if b.add(false, false, dnsNoSuchRecord, typeMX, nil); !b.done || b.code != dnsNoSuchRecord {
		t.Errorf("%+v", b)
	}
}

// The real DNS, with domains that are meant for examples or belong to the internet itself; only when asked for.
func TestSystemResolver(t *testing.T) {
	if os.Getenv("MAIL_TOOLS_DNS_TEST") == "" {
		t.Skip("MAIL_TOOLS_DNS_TEST is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	r := systemResolver()
	t.Logf("%T", r)
	if mx, err := r.LookupMX(ctx, "ietf.org."); err != nil || len(mx) == 0 {
		t.Errorf("MX: %v %v", mx, err)
	} else {
		t.Logf("MX %s %d", mx[0].Host, mx[0].Pref)
	}
	if _, srv, err := r.LookupSRV(ctx, "imaps", "tcp", "fastmail.com."); err != nil || len(srv) == 0 || srv[0].Port != 993 {
		t.Errorf("SRV: %v %v", srv, err)
	} else {
		t.Logf("SRV %s %d", srv[0].Target, srv[0].Port)
	}
	for _, name := range []string{"does-not-exist.invalid.", "no-such-name.ietf.org."} {
		start := time.Now()
		_, err := r.LookupMX(ctx, name)
		var de *net.DNSError
		if !errors.As(err, &de) || !de.IsNotFound {
			t.Errorf("%s: %v", name, err)
		}
		t.Logf("%s: %v after %v", name, err, time.Since(start).Round(time.Millisecond))
	}
}
