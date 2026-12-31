package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"mail-tools/internal/agents"
	"mail-tools/internal/lang"
)

// --- API: „Einstellungen › Programm“ and the approval page (internal/agents). The agents themselves come in through /mcp
// (mcp.go). What loosens the protection answers with { signatur } and happens only once the passkey has signed it.

func (s *server) agentenRouten(mux *http.ServeMux) {
	mux.HandleFunc("GET /localhost", s.localhost)
	mux.HandleFunc("GET /api/agenten", s.agentenGet)
	mux.HandleFunc("PUT /api/agenten", s.agentenPut)
	mux.HandleFunc("POST /api/agenten", s.agentNeu)
	mux.HandleFunc("PATCH /api/agenten/{id}", s.agentAendern)
	mux.HandleFunc("DELETE /api/agenten/{id}", s.agentEntfernen)
	mux.HandleFunc("POST /api/agenten/{id}/sperren", s.agentSperren)
	mux.HandleFunc("POST /api/agenten/{id}/befehl", s.agentBefehl)
	mux.HandleFunc("POST /api/passkeys", s.passkeyNeu)
	mux.HandleFunc("DELETE /api/passkeys/{id}", s.passkeyEntfernen)
	mux.HandleFunc("POST /api/passkeys/signatur/{id}", s.signatur)
	mux.HandleFunc("GET /api/agenten/protokoll", s.agentenProtokoll)
	mux.HandleFunc("POST /api/agenten/protokoll/{id}/zurueck", s.protokollZurueck)
	mux.HandleFunc("GET /api/agenten/entwuerfe/{key}", s.entwurfAnsicht)
	mux.HandleFunc("POST /api/agenten/entwuerfe/{key}/postfach", s.entwurfPostfach)
	mux.HandleFunc("GET /api/anfragen", s.anfragenGet)
	mux.HandleFunc("GET /api/anfragen/{id}/inhalt", s.anfrageInhalt)
	mux.HandleFunc("POST /api/anfragen/{id}", s.anfrageAntwort)
}

// SetAgents is the switch in the tray menu.
func (S *Server) SetAgents(on bool) error {
	if S.s.Agents == nil {
		return nil
	}
	return S.s.Agents.SetEnabled(on)
}

// localhost leads from the old address 127.0.0.1 to the one passkeys work at. The token goes along, as the cookie is per name.
func (s *server) localhost(w http.ResponseWriter, r *http.Request) {
	u := PageURL(s.Port, s.Token)
	if tab := r.URL.Query().Get("tab"); reTab.MatchString(tab) {
		u += "&tab=" + tab
	}
	http.Redirect(w, r, u, http.StatusFound)
}

func agentenFehler(w http.ResponseWriter, err error) {
	var e *agents.Error
	if errors.As(err, &e) {
		sendJSON(w, 400, apiError{Error: e.Error(), Field: e.Field})
		return
	}
	sendJSON(w, 500, apiError{Error: fehlertext(err)})
}

// agentenAusgang: the answer to something that may need a signature.
func (s *server) agentenAusgang(w http.ResponseWriter, o agents.Outcome, err error) {
	if err != nil {
		agentenFehler(w, err)
		return
	}
	if o.Signature != nil {
		sendJSON(w, 200, map[string]any{"signatur": o.Signature})
		return
	}
	if n, ok := o.Value.(agents.NewAgent); ok {
		sendJSON(w, 200, map[string]any{"id": n.ID, "befehl": s.mcpBefehl(n.Token), "adresse": s.mcpAdresse(), "token": n.Token})
		return
	}
	sendJSON(w, 200, map[string]bool{"ok": true})
}

func (s *server) mcpAdresse() string { return Origin(s.Port) + "/mcp" }

// mcpBefehl adds Mail-Tools to Claude Code, for all folders.
func (s *server) mcpBefehl(token string) string {
	return `claude mcp add --scope user --transport http mail-tools ` + s.mcpAdresse() + ` --header "Authorization: Bearer ` + token + `"`
}

func (s *server) agentenGet(w http.ResponseWriter, r *http.Request) {
	st, err := s.Agents.State()
	if err != nil {
		agentenFehler(w, err)
		return
	}
	out := struct {
		agents.State
		Adresse string        `json:"adresse"`
		Schritt *agentSchritt `json:"schritt,omitempty"`
	}{State: st, Adresse: s.mcpAdresse()}
	if r.URL.Query().Get("schritt") != "" && s.Backup != nil { // the page shows how to connect one (schritte.go)
		b, err := s.Backup.GetStatus()
		if err == nil {
			out.Schritt, err = s.agentSchritt(b)
		}
		if err != nil {
			agentenFehler(w, err)
			return
		}
	}
	sendJSON(w, 200, out)
}

func (s *server) agentenPut(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Enabled *bool
		Note    *string // what every agent is told about the accounts

		AccountNotes map[string]string // what each account is for
	}
	if err := body(r, &b); err != nil || b.Enabled == nil && b.Note == nil && b.AccountNotes == nil {
		sendJSON(w, 400, apiError{Error: lang.T("Ungültige Anfrage.")})
		return
	}
	var err error
	if b.Note != nil || b.AccountNotes != nil {
		err = s.Agents.SetNotes(b.Note, b.AccountNotes)
	}
	if err == nil && b.Enabled != nil {
		err = s.Agents.SetEnabled(*b.Enabled)
	}
	if err != nil {
		agentenFehler(w, err)
		return
	}
	s.agentenGet(w, r)
}

func (s *server) agentAenderung(w http.ResponseWriter, r *http.Request) (c agents.Change, ok bool) {
	if err := body(r, &c); err != nil {
		sendJSON(w, 400, apiError{Error: lang.T("Ungültige Anfrage: ") + err.Error()})
		return c, false
	}
	if c.Accounts != nil {
		for _, name := range *c.Accounts {
			if _, err := s.Accounts.Get(name); err != nil {
				sendJSON(w, 400, apiError{Error: fehlertext(err), Field: "accounts"})
				return c, false
			}
		}
	}
	return c, true
}

func (s *server) agentNeu(w http.ResponseWriter, r *http.Request) {
	if c, ok := s.agentAenderung(w, r); ok {
		o, err := s.Agents.Add(c)
		s.agentenAusgang(w, o, err)
	}
}

func (s *server) agentAendern(w http.ResponseWriter, r *http.Request) {
	if c, ok := s.agentAenderung(w, r); ok {
		o, err := s.Agents.Update(r.PathValue("id"), c)
		s.agentenAusgang(w, o, err)
	}
}

func (s *server) agentEntfernen(w http.ResponseWriter, r *http.Request) {
	s.agentenAusgang(w, agents.Outcome{}, s.Agents.Remove(r.PathValue("id")))
}

// agentBefehl: a new command for an agent, because the first one was lost.
func (s *server) agentBefehl(w http.ResponseWriter, r *http.Request) {
	o, err := s.Agents.Renew(r.PathValue("id"))
	s.agentenAusgang(w, o, err)
}

func (s *server) agentSperren(w http.ResponseWriter, r *http.Request) {
	s.Agents.Lock(r.PathValue("id"))
	s.agentenAusgang(w, agents.Outcome{}, nil)
}

func (s *server) passkeyNeu(w http.ResponseWriter, r *http.Request) {
	o, err := s.Agents.AddPasskey()
	s.agentenAusgang(w, o, err)
}

func (s *server) passkeyEntfernen(w http.ResponseWriter, r *http.Request) {
	o, err := s.Agents.RemovePasskey(r.PathValue("id"))
	s.agentenAusgang(w, o, err)
}

// signatur takes what the passkey signed. The answer is that of the request it was for; making a further passkey answers
// with the next { signatur }.
func (s *server) signatur(w http.ResponseWriter, r *http.Request) {
	var b json.RawMessage
	if err := body(r, &b); err != nil {
		sendJSON(w, 400, apiError{Error: lang.T("Ungültige Anfrage: ") + err.Error()})
		return
	}
	o, err := s.Agents.Complete(r.PathValue("id"), b)
	s.agentenAusgang(w, o, err)
}

// agentenVorgang is a job that an agent started and that is running: the page follows it like one of its own.
type agentenVorgang struct {
	Art   string `json:"art"` // sortieren, sichern
	Agent string `json:"agent"`
}

func (s *server) agentenVorgang() *agentenVorgang {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.job != nil && s.job.Status == "running" && s.job.Agent != "" {
		return &agentenVorgang{"sortieren", s.job.Agent}
	}
	if s.Backup != nil {
		if j := s.Backup.Job(); j != nil && j.Status == "running" && j.Agent != "" {
			return &agentenVorgang{"sichern", j.Agent}
		}
	}
	return nil
}

// anfragenGet is what every page asks for every few seconds.
func (s *server) anfragenGet(w http.ResponseWriter, r *http.Request) {
	sendJSON(w, 200, map[string]any{"anfragen": s.Agents.Requests(), "vorgang": s.agentenVorgang()})
}

func (s *server) anfrageAntwort(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Antwort string
		Hinweis string // with „Ablehnen“: what the agent is to know
		Alle    bool   // with „Ablehnen“: all open requests of this agent
	}
	if err := body(r, &b); err != nil {
		sendJSON(w, 400, apiError{Error: lang.T("Ungültige Anfrage: ") + err.Error()})
		return
	}
	id := r.PathValue("id")
	if b.Antwort == agents.AnswerDeny {
		s.agentenAusgang(w, agents.Outcome{}, s.Agents.Deny(id, b.Hinweis, b.Alle))
		return
	}
	if antrag, ok := s.Agents.Subject(id); ok {
		if err := s.antragGilt(antrag); err != nil {
			var e *agents.Error
			if errors.As(err, &e) {
				s.Agents.Withdraw(id, e)
			}
			agentenFehler(w, err)
			return
		}
	}
	o, err := s.Agents.Answer(id, b.Antwort)
	s.agentenAusgang(w, o, err)
}

// fremdeSeite: does a page of another program ask? Pages at another port of localhost count as the same site, so the
// browser sends them our cookie. Whoever asks from there may not change anything.
func (s *server) fremdeSeite(r *http.Request) bool {
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		return false
	}
	switch r.Header.Get("Sec-Fetch-Site") {
	case "same-origin", "none":
		return false
	case "same-site", "cross-site":
		return true
	}
	// A browser that does not say it: an origin on this computer must be our own
	host, ok := strings.CutPrefix(r.Header.Get("Origin"), "http://")
	name, _, _ := strings.Cut(host, ":")
	return ok && (name == "localhost" || name == "127.0.0.1" || name == "[") && !s.allowedHosts[host]
}
