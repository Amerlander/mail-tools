package unsub_test

import (
	"context"
	"errors"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mail-tools/internal/unsub"
	"mail-tools/internal/unsub/unsubtest"
)

func start(t *testing.T) *unsubtest.Server {
	s := unsubtest.Start(nil)
	t.Cleanup(s.Close)
	return s
}

// send returns the error, which must be made for the owner and must not name the link or its host
func send(t *testing.T, c *unsub.Client, ctx context.Context, link string) *unsub.Error {
	t.Helper()
	err := c.OneClick(ctx, link)
	if err == nil {
		return nil
	}
	var e *unsub.Error
	if !errors.As(err, &e) {
		t.Fatalf("%T: %v", err, err)
	}
	if u, _ := url.Parse(link); strings.Contains(e.Msg, "http") || strings.Contains(e.Msg, "geheim") || u != nil && u.Hostname() != "" && strings.Contains(e.Msg, u.Hostname()) {
		t.Errorf("the message gives the link away: %s", e.Msg)
	}
	return e
}

func TestOneClick(t *testing.T) {
	s := start(t)
	if err := send(t, s.Client(), context.Background(), s.URL+"/ok/liste?an=geheim#weg"); err != nil {
		t.Fatal(err)
	}
	r := s.Requests()
	if len(r) != 1 || r[0].Method != "POST" || r[0].Path != "/ok/liste?an=geheim" || r[0].Body != "List-Unsubscribe=One-Click" {
		t.Fatalf("requests: %+v", r)
	}
	if got := r[0].Header.Get("Content-Type"); got != "application/x-www-form-urlencoded" {
		t.Errorf("Content-Type: %s", got)
	}
	for k := range r[0].Header { // nothing about the owner, nothing nobody thought of
		if k != "Content-Type" && k != "Content-Length" && k != "User-Agent" && k != "Connection" {
			t.Errorf("header %s: %v", k, r[0].Header[k])
		}
	}
}

func TestNoClearSuccess(t *testing.T) {
	s := start(t)
	c := s.Client()
	if err := send(t, c, context.Background(), s.URL+"/umleitung/geheim"); err == nil || !err.Sent {
		t.Errorf("redirect: %v", err)
	}
	if err := send(t, c, context.Background(), s.URL+"/fehler/geheim"); err == nil || !err.Sent || !strings.Contains(err.Msg, "500") {
		t.Errorf("500: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	if err := send(t, c, ctx, s.URL+"/stumm/geheim"); err == nil || !err.Sent {
		t.Errorf("no answer: %v", err)
	}
	if r := s.Requests(); len(r) != 3 { // no second try, no redirect followed
		t.Errorf("requests: %+v", r)
	}
}

func TestNeverIntoTheHomeNetwork(t *testing.T) {
	s := start(t)
	port := s.URL[strings.LastIndexByte(s.URL, ':'):]
	hits := 0
	ln, err := net.Listen("tcp", "127.0.0.1:0") // any other server on this computer
	if err != nil {
		t.Fatal(err)
	}
	other := &http.Server{Handler: http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits++ })}
	go other.Serve(ln)
	defer other.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	real := &unsub.Client{} // the client of the program
	for _, link := range []string{
		s.URL + "/ok/geheim", "https://localhost" + port + "/ok/geheim", // a name that points home
		"https://[::1]" + port + "/ok", "https://[::ffff:127.0.0.1]" + port + "/ok", "https://0.0.0.0" + port + "/ok",
	} {
		if err := send(t, real, ctx, link); err == nil || err.Sent {
			t.Errorf("%s: %v", link, err)
		}
		if err := real.CheckPage(ctx, link); err == nil {
			t.Errorf("page %s is allowed", link)
		}
	}
	// The way around for the tests leads to the test server only
	if err := send(t, s.Client(), ctx, "https://"+ln.Addr().String()+"/ok"); err == nil || err.Sent {
		t.Errorf("another server on this computer: %v", err)
	}
	for _, link := range []string{"http" + strings.TrimPrefix(s.URL, "https") + "/ok", "ftp://x.example/", "https://a:b@127.0.0.1" + port + "/ok", "nichts"} {
		if err := send(t, s.Client(), ctx, link); err == nil || err.Sent {
			t.Errorf("%s: %v", link, err)
		}
	}
	if len(s.Requests()) != 0 || hits != 0 {
		t.Errorf("requests arrived: %v, %d", s.Requests(), hits)
	}
}

// The way around the address check exists for tests and the demo only: nothing else may name it, so no setting of the
// program can lead there.
func TestRealProgramHasNoWayAround(t *testing.T) {
	root := filepath.Join("..", "..")
	seen := 0
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		if d.IsDir() && strings.HasPrefix(d.Name(), ".") && rel != "." {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(rel, ".go") || strings.HasSuffix(rel, "_test.go") {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if strings.Contains(string(b), "NewForTestServer") && rel != "internal/unsub/unsub.go" && rel != "internal/unsub/unsubtest/unsubtest.go" {
			t.Errorf("%s makes a client that reaches this computer", rel)
		}
		if strings.Contains(string(b), `"mail-tools/internal/unsub/unsubtest"`) {
			seen++
			if !strings.HasPrefix(rel, "cmd/demo/") {
				t.Errorf("%s uses the test server", rel)
			}
		}
		return nil
	})
	if err != nil || seen == 0 {
		t.Errorf("%v, the demo is not found either (%d): does the test still look in the right place?", err, seen)
	}
}
