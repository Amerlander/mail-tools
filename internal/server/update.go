package server

import (
	"net/http"

	"mail-tools/internal/lang"
	"mail-tools/internal/update"
)

// --- Updates from the releases on GitHub (internal/update). A build of one's own does not look for any, and the demo has
// no updater at all: both only say so. The restart into the new version is that of neustart.go.

func (s *server) updateStatus() update.Status {
	if s.Update == nil {
		return update.Status{Build: update.Build()}
	}
	return s.Update.Status()
}

func (s *server) updateGet(w http.ResponseWriter, r *http.Request) {
	sendJSON(w, 200, s.updateStatus())
}

// updatePut {auto}: install updates by themselves?
func (s *server) updatePut(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Auto *bool `json:"auto"`
	}
	if err := body(r, &b); err != nil {
		sendJSON(w, 400, apiError{Error: lang.T("Ungültige Anfrage: ") + err.Error()})
		return
	}
	if s.Update == nil || b.Auto == nil {
		sendJSON(w, 400, apiError{Error: lang.T("Hier gibt es keine Updates.")})
		return
	}
	s.updateDo(w, s.Update.SetAuto(*b.Auto))
}

func (s *server) updateCheck(w http.ResponseWriter, r *http.Request) {
	if s.Update == nil {
		sendJSON(w, 400, apiError{Error: lang.T("Hier gibt es keine Updates.")})
		return
	}
	s.updateDo(w, s.Update.CheckNow(r.Context()))
}

func (s *server) updateInstall(w http.ResponseWriter, r *http.Request) {
	if s.Update == nil {
		sendJSON(w, 400, apiError{Error: lang.T("Hier gibt es keine Updates.")})
		return
	}
	s.updateDo(w, s.Update.Install())
}

func (s *server) updateDo(w http.ResponseWriter, err error) {
	if err != nil {
		sendJSON(w, 400, apiError{Error: err.Error()})
		return
	}
	sendJSON(w, 200, s.updateStatus())
}
