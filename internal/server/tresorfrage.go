package server

import (
	"net/http"
	"runtime"
	"time"
)

// --- The vault waits for the owner: Windows Hello, Touch ID or the master password. Its window may lie behind the browser, and nothing that needs a mailbox
// goes on before it is answered. So every page asks for this all the time, and says it (packages/ui/public/tresorfrage.js).

// tresorFrage is GET /api/tresor.
type tresorFrage struct {
	Asks    string `json:"asks"`            // mode of the vault that is being opened: hello, touchid, keychain, master; empty: nobody is asked
	Seconds int    `json:"seconds"`         // for how long already. The page waits a moment: an answer given at once needs no words
	Front   bool   `json:"front,omitempty"` // its window can be brought to the front from here
}

func (s *server) tresorGet(w http.ResponseWriter, r *http.Request) {
	out := tresorFrage{}
	if q := s.Vault.Question(); q != nil {
		out = tresorFrage{Asks: q.Mode, Seconds: int(time.Since(q.Since).Seconds()), Front: q.Mode == "hello" && (runtime.GOOS == "windows" || s.Vault.Front != nil)}
	}
	sendJSON(w, 200, out)
}

// tresorNachVorn: POST /api/tresor/vorn. ok: false if there is no window, or Windows left it where it is.
func (s *server) tresorNachVorn(w http.ResponseWriter, r *http.Request) {
	sendJSON(w, 200, map[string]bool{"ok": s.Vault.ToFront()})
}
