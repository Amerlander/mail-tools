package server

import (
	"encoding/json"
	"strings"
	"testing"

	"mail-tools/internal/update"
)

func TestUpdateAPI(t *testing.T) {
	get := func(srv *Server, path string) (st update.Status, raw string) {
		w := do(srv, "GET", path, "", true)
		json.Unmarshal(w.Body.Bytes(), &st)
		return st, w.Body.String()
	}
	// the demo has no updater, a build of one's own never looks: the page says so, the bar at the top stays out of it
	for _, u := range []*update.Updater{nil, {}} {
		srv := New(Config{Port: 4780, Token: token, Update: u})
		if st, raw := get(srv, "/api/update"); st.Checks || st.Version != "" || raw == "" {
			t.Fatalf("%s", raw)
		}
		if _, raw := get(srv, "/api/fassung"); strings.Contains(raw, "update") {
			t.Fatalf("%s", raw)
		}
		if w := do(srv, "POST", "/api/update/check", "", true); w.Code != 400 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
	}
	srv := New(Config{Port: 4780, Token: token, Update: &update.Updater{Version: "v1.0.0"}})
	if w := do(srv, "PUT", "/api/update", `{"auto":false}`, true); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if st, raw := get(srv, "/api/update"); st.Auto || !st.Checks || st.Version != "v1.0.0" {
		t.Fatalf("%s", raw)
	}
	if _, raw := get(srv, "/api/fassung"); !strings.Contains(raw, `"update":{"version":"v1.0.0"`) {
		t.Fatalf("%s", raw)
	}
	if w := do(srv, "POST", "/api/update/install", "", true); w.Code != 400 {
		t.Fatalf("nothing to install: %d %s", w.Code, w.Body)
	}
	if w := do(srv, "PUT", "/api/update", `{}`, true); w.Code != 400 {
		t.Fatalf("no choice: %d %s", w.Code, w.Body)
	}
}
