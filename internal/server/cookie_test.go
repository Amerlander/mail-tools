package server

import (
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"testing"
	"testing/fstest"
)

// Two Mail-Tools at localhost, opened in one browser: a cookie jar keeps cookies apart by host, not by port, as browsers do.
func TestTwoServersOneCookieJar(t *testing.T) {
	jar, _ := cookiejar.New(nil)
	browser := http.Client{Jar: jar}
	get := func(url string) int {
		t.Helper()
		res, err := browser.Get(url)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	open := func(token string) (port int) {
		ln, err := Listen(0)
		if err != nil {
			t.Fatal(err)
		}
		port = ln.Port()
		srv := &http.Server{Handler: New(Config{Port: port, Token: token, UI: fstest.MapFS{"index.html": {Data: []byte("page")}}})}
		go Serve(srv, ln)
		t.Cleanup(func() { srv.Close() })
		return port
	}
	const tokenA, tokenB = "aaaa1111", "bbbb2222"
	a, b := open(tokenA), open(tokenB)
	if c := get(PageURL(a, tokenA)); c != 200 {
		t.Fatalf("opening the first: %d", c)
	}
	if c := get(Origin(b)); c != 401 {
		t.Errorf("the second with the cookie of the first: %d", c)
	}
	if c := get(PageURL(b, tokenB)); c != 200 {
		t.Fatalf("opening the second: %d", c)
	}
	for round := range 3 {
		for _, port := range []int{a, b} {
			if c := get(Origin(port) + "/api/fassung"); c != 200 {
				t.Errorf("round %d, port %d: %d", round, port, c)
			}
		}
	}

	// A page opened before the update has the cookie by its former name. It goes on and gets the new one.
	at, _ := url.Parse(Origin(a))
	jar, _ = cookiejar.New(nil)
	jar.SetCookies(at, []*http.Cookie{{Name: CookieBefore, Value: tokenA, Path: "/"}})
	browser.Jar = jar
	if c := get(Origin(b) + "/api/fassung"); c != 401 {
		t.Errorf("the former cookie at another Mail-Tools: %d", c)
	}
	if c := get(Origin(a) + "/api/fassung"); c != 200 {
		t.Errorf("the former cookie: %d", c)
	}
	if cs := jar.Cookies(at); len(cs) != 1 || cs[0].Name != fmt.Sprintf("mt-%d", a) || cs[0].Value != tokenA {
		t.Errorf("cookies after the change: %v", cs)
	}
	if c := get(Origin(a) + "/api/fassung"); c != 200 {
		t.Errorf("after the change: %d", c)
	}
}

// Another server at localhost can set a cookie of the same name for a longer path, which the browser sends first.
func TestCookieBesideAnother(t *testing.T) {
	h := newServer(t)
	r := httptest.NewRequest("GET", "/api/fassung", nil)
	r.Host = "localhost:4780"
	r.Header.Set("Cookie", "mt-4780=wrong; mt-4780="+token)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Errorf("%d", w.Code)
	}
}
