// Package unsubtest is a sender of newsletters on this computer, for tests and the demo: it takes requests to unsubscribe
// and remembers them. Client gives the only client that may reach it. The real program must not import this package
// (TestRealProgramHasNoWayAround in internal/unsub).
package unsubtest

import (
	"crypto/x509"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"time"

	"mail-tools/internal/unsub"
)

// Request is one that arrived.
type Request struct {
	At           time.Time
	Method, Path string
	Header       http.Header
	Body         string
}

// Server answers by the beginning of the path: /ok 200, /fehler 500, /umleitung a redirect to /ok, /stumm nothing until
// the server is closed.
type Server struct {
	URL string // https://127.0.0.1:<port>

	srv       *httptest.Server
	closed    chan struct{}
	onRequest func(Request)
	mu        sync.Mutex
	requests  []Request
}

// Start: onRequest (may be nil) hears of every request.
func Start(onRequest func(Request)) *Server {
	s := &Server{closed: make(chan struct{}), onRequest: onRequest}
	s.srv = httptest.NewTLSServer(http.HandlerFunc(s.answer))
	s.URL = s.srv.URL
	return s
}

// Close stops the server.
func (s *Server) Close() {
	close(s.closed)
	s.srv.Close()
}

// Client may reach this server and otherwise what every client may.
func (s *Server) Client() *unsub.Client {
	roots := x509.NewCertPool()
	roots.AddCert(s.srv.Certificate())
	return unsub.NewForTestServer(netip.MustParseAddrPort(s.srv.Listener.Addr().String()), roots)
}

// Requests: all that arrived so far.
func (s *Server) Requests() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Request(nil), s.requests...)
}

func (s *Server) answer(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	req := Request{time.Now(), r.Method, r.URL.RequestURI(), r.Header.Clone(), string(b)}
	s.mu.Lock()
	s.requests = append(s.requests, req)
	s.mu.Unlock()
	if s.onRequest != nil {
		s.onRequest(req)
	}
	switch {
	case strings.HasPrefix(r.URL.Path, "/ok"):
		w.WriteHeader(http.StatusOK)
	case strings.HasPrefix(r.URL.Path, "/umleitung"):
		http.Redirect(w, r, "/ok/umgeleitet", http.StatusFound)
	case strings.HasPrefix(r.URL.Path, "/stumm"):
		select {
		case <-s.closed:
		case <-r.Context().Done():
		}
	default:
		w.WriteHeader(http.StatusInternalServerError)
	}
}
