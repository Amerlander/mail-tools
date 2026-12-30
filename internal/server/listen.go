package server

import (
	"errors"
	"fmt"
	"net"
	"net/http"
)

// --- Where Mail-Tools listens. Its address is http://localhost:<port>, because passkeys belong to a name and not to an IP
// address. „localhost“ is 127.0.0.1 and ::1, and a browser may take either, so both have to be ours: otherwise another
// program on the same port of the other one would get the token.

// Listeners on the same port of 127.0.0.1 and ::1.
type Listeners []net.Listener

func (l Listeners) Port() int { return l[0].Addr().(*net.TCPAddr).Port }

func (l Listeners) Close() {
	for _, x := range l {
		x.Close()
	}
}

// Listen on this port (0: a free one). An error if another program has it at either address. Without IPv6 on the computer
// 127.0.0.1 is enough.
func Listen(port int) (Listeners, error) {
	v6 := false
	if probe, err := net.Listen("tcp6", "[::1]:0"); err == nil {
		v6 = true
		probe.Close()
	}
	for try := 0; ; try++ {
		a, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", port))
		if err != nil {
			return nil, err
		}
		if !v6 {
			return Listeners{a}, nil
		}
		b, err := net.Listen("tcp6", fmt.Sprintf("[::1]:%d", a.Addr().(*net.TCPAddr).Port))
		if err == nil {
			return Listeners{a, b}, nil
		}
		a.Close()
		if port != 0 || try == 20 {
			return nil, err
		}
	}
}

// ListenNear: this port, or if it is taken a free one.
func ListenNear(port int) (Listeners, error) {
	if l, err := Listen(port); err == nil {
		return l, nil
	}
	return Listen(0)
}

// Serve answers at all of them until the server is shut down.
func Serve(srv *http.Server, l Listeners) error {
	ends := make(chan error, len(l))
	for _, x := range l {
		go func() { ends <- srv.Serve(x) }()
	}
	var first error
	for range l {
		err := <-ends
		if first == nil || errors.Is(first, http.ErrServerClosed) {
			first = err
		}
		if !errors.Is(err, http.ErrServerClosed) {
			srv.Close() // one address alone would be half a Mail-Tools
		}
	}
	return first
}

// Origin of the page, for the browser and the passkeys.
func Origin(port int) string { return fmt.Sprintf("http://localhost:%d", port) }

// PageURL opens the page.
func PageURL(port int, token string) string { return Origin(port) + "/?token=" + token }
