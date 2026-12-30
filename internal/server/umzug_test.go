package server

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"mail-tools/internal/umzug"
)

type umzugStub struct {
	offen      bool
	err        error
	s          *Server
	belegtBeim string
	renew      bool
}

func (u *umzugStub) Offer() (umzug.Offer, bool) {
	return umzug.Offer{From: `C:\D`, Target: umzug.Target{Dir: `C:\M`}}, u.offen
}
func (u *umzugStub) Check(dir string) (umzug.Target, error) {
	return umzug.Target{Dir: dir}, u.err
}
func (u *umzugStub) Stay() error { u.offen = false; return nil }
func (u *umzugStub) Move(dir string, renew bool) (umzug.Result, error) {
	u.renew = renew
	u.s.s.mu.Lock()
	u.belegtBeim = u.s.s.belegt()
	u.s.s.mu.Unlock()
	return umzug.Result{Target: umzug.Target{Dir: dir}}, u.err
}

func TestUmzug(t *testing.T) {
	u := &umzugStub{offen: true}
	ende := 0
	srv := New(Config{Port: 4780, Token: token, Home: `C:\D`, Umzug: u, UmzugEnde: func() { ende++ }})
	u.s = srv
	angebot := func() (out umzugOut) {
		json.Unmarshal(do(srv, "GET", "/api/umzug", "", true).Body.Bytes(), &out)
		return
	}
	if a := angebot(); a.Home != `C:\D` || a.Offer == nil || a.Offer.Dir != `C:\M` {
		t.Fatalf("%+v", a)
	}

	// a folder that does not work: the reason beside the field, nothing ends, nothing stays locked
	u.err = &umzug.Error{Text: "Cloud"}
	for _, path := range []string{"/api/umzug", "/api/umzug/pruefen"} {
		if w := do(srv, "POST", path, `{"dir":"C:\\M"}`, true); w.Code != 400 || !strings.Contains(w.Body.String(), `"field":"dir"`) {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
	}
	u.err = errors.New("voll")
	if w := do(srv, "POST", "/api/umzug", `{"dir":"C:\\M"}`, true); w.Code != 500 || ende != 0 || srv.s.neustartStand() != "" {
		t.Fatalf("%d, ended %d, %q", w.Code, ende, srv.s.neustartStand())
	}

	// a job runs: no move
	u.err = nil
	srv.s.kontoAktion = true
	if w := do(srv, "POST", "/api/umzug", `{"dir":"C:\\M"}`, true); w.Code != 409 {
		t.Fatalf("during a job: %d", w.Code)
	}
	srv.s.kontoAktion = false

	if w := do(srv, "POST", "/api/umzug", `{"dir":"C:\\M"}`, true); w.Code != 200 || ende != 1 || u.belegtBeim == "" || u.renew {
		t.Fatalf("%d %s, ended %d, locked %q, renew %v", w.Code, w.Body, ende, u.belegtBeim, u.renew)
	}
	srv.s.neustart = ""
	if do(srv, "POST", "/api/umzug", `{"dir":"C:\\M","update":true}`, true); !u.renew {
		t.Fatal("asked to update, only opened")
	}

	if do(srv, "POST", "/api/umzug/bleiben", "", true); angebot().Offer != nil {
		t.Fatal("asks again")
	}
	// without a move there is only the folder
	if w := do(New(Config{Port: 4780, Token: token, Home: `C:\D`}), "GET", "/api/umzug", "", true); w.Code != 200 || strings.Contains(w.Body.String(), "offer") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}
