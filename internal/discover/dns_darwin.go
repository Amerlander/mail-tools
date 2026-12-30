package discover

import (
	"context"
	"net"
	"sync"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
	"golang.org/x/sys/unix"
)

// MX and SRV through macOS itself. Go would ask the DNS server on its own, and that is mostly the router: macOS (15 and
// later) then asks the owner whether Mail-Tools may find devices on the local network, in the middle of typing an address.

type systemDNS struct {
	query   func(ref *uintptr, flags, iface uint32, name string, rrtype, class uint16, reply, id uintptr) int32
	socket  func(ref uintptr) int32
	process func(ref uintptr) int32
	free    func(ref uintptr)
	reply   uintptr

	mu   sync.Mutex
	last uintptr
	open map[uintptr]*dnsAnswer
}

const ( // dns_sd.h
	dnsMore          = 0x1
	dnsAdd           = 0x2
	dnsIntermediates = 0x1000 // also says that there is no such record
	dnsTimeout       = 0x10000
)

var system = sync.OnceValues(func() (*systemDNS, error) {
	lib, err := purego.Dlopen("/usr/lib/libSystem.B.dylib", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
	if err != nil {
		return nil, err
	}
	d := &systemDNS{open: map[uintptr]*dnsAnswer{}}
	purego.RegisterLibFunc(&d.query, lib, "DNSServiceQueryRecord")
	purego.RegisterLibFunc(&d.socket, lib, "DNSServiceRefSockFD")
	purego.RegisterLibFunc(&d.process, lib, "DNSServiceProcessResult")
	purego.RegisterLibFunc(&d.free, lib, "DNSServiceRefDeallocate")
	d.reply = purego.NewCallback(func(_ uintptr, flags, _ uint32, code int32, _ uintptr, rrtype, _, size uint16, data unsafe.Pointer, _ uint32, id uintptr) {
		d.mu.Lock()
		a := d.open[id]
		d.mu.Unlock()
		if a == nil {
			return
		}
		var record []byte
		if code == 0 && size > 0 && data != nil {
			record = append(record, unsafe.Slice((*byte)(data), size)...)
		}
		a.add(flags&dnsAdd != 0, flags&dnsMore != 0, code, rrtype, record)
	})
	return d, nil
})

// systemResolver answers like net.DefaultResolver.
func systemResolver() Resolver {
	d, err := system()
	if err != nil {
		return net.DefaultResolver
	}
	return d
}

func (d *systemDNS) LookupMX(ctx context.Context, name string) ([]*net.MX, error) {
	records, err := d.lookup(ctx, name, typeMX)
	return parseMX(records), err
}

func (d *systemDNS) LookupSRV(ctx context.Context, service, proto, name string) (string, []*net.SRV, error) {
	full := "_" + service + "._" + proto + "." + name
	records, err := d.lookup(ctx, full, typeSRV)
	return full, parseSRV(records), err
}

func (d *systemDNS) lookup(ctx context.Context, name string, rrtype uint16) ([][]byte, error) {
	a := &dnsAnswer{want: rrtype}
	d.mu.Lock()
	d.last++
	id := d.last
	d.open[id] = a
	d.mu.Unlock()
	defer func() {
		d.mu.Lock()
		delete(d.open, id)
		d.mu.Unlock()
	}()
	var ref uintptr
	if code := d.query(&ref, dnsIntermediates|dnsTimeout, 0, name, rrtype, 1, d.reply, id); code != 0 {
		return nil, dnsError(name, code)
	}
	defer d.free(ref)
	for !a.done {
		if ctx.Err() != nil {
			return nil, &net.DNSError{Err: ctx.Err().Error(), Name: name, IsTimeout: true}
		}
		// The replies come in on a socket, in small steps so that the end of ctx is noticed
		p := []unix.PollFd{{Fd: d.socket(ref), Events: unix.POLLIN}}
		n, err := unix.Poll(p, int((100 * time.Millisecond).Milliseconds()))
		if err != nil && err != unix.EINTR {
			return nil, &net.DNSError{Err: err.Error(), Name: name}
		}
		if n > 0 {
			if code := d.process(ref); code != 0 { // calls reply
				return nil, dnsError(name, code)
			}
		}
	}
	if a.code != 0 {
		return nil, dnsError(name, a.code)
	}
	return a.records, nil
}
