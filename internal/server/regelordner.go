package server

import (
	"errors"
	"fmt"
	"net/http"
	"os"

	"mail-tools/internal/lang"
	"mail-tools/internal/rules"
	"mail-tools/internal/versions"
)

// --- API: the user's rule folder with its versions (internal/rules/folder.go): files that were edited by hand, checking them and taking
// them over, the versions and bringing one back.

// regelnAnlegen creates the folder, unless the program is still where it does not want to stay (umzug.go).
func (s *server) regelnAnlegen() {
	if s.CreateRules == nil {
		return
	}
	if s.Umzug != nil {
		if _, offen := s.Umzug.Offer(); offen {
			return
		}
	}
	first := false
	if s.Accounts != nil {
		list, err := s.Accounts.List()
		first = err == nil && len(list) == 0
	}
	err := s.CreateRules(first)
	s.mu.Lock()
	s.regelnFehler = err
	s.mu.Unlock()
}

type regelOrdnerAus struct {
	Dir        string         `json:"dir,omitempty"` // empty: these rules have no versions
	Error      string         `json:"error,omitempty"`
	Edits      []regelDatei   `json:"edits"`
	Branch     string         `json:"branch,omitempty"`  // checked out in the folder instead of the one that counts
	Refused    []string       `json:"refused,omitempty"` // why the newest commit does not apply
	Versions   []regelVersion `json:"versions"`
	MainBranch string         `json:"mainBranch,omitempty"`

	Supplied *regelNeuigkeit `json:"supplied,omitempty"` // newer rules come with the program (neueregeln.go)
}

type regelDatei struct {
	File string `json:"file"`
	What string `json:"what"`
}

type regelVersion struct {
	ID      string `json:"id"`
	At      string `json:"at"`
	Title   string `json:"title"`
	Applies bool   `json:"applies,omitempty"`
}

func (s *server) regelOrdner(w http.ResponseWriter, r *http.Request) {
	out := regelOrdnerAus{Edits: []regelDatei{}, Versions: []regelVersion{}}
	h, err := s.Rules().History()
	if err != nil {
		regelFehler(w, err)
		return
	}
	if h == nil {
		s.mu.Lock()
		if s.regelnFehler != nil {
			out.Error = fehlertext(s.regelnFehler)
		}
		s.mu.Unlock()
		sendJSON(w, 200, out)
		return
	}
	out.Dir, out.Branch, out.MainBranch = h.Dir, h.Branch, versions.Branch
	for _, e := range h.Edits {
		out.Edits = append(out.Edits, regelDatei(e))
	}
	if h.Refused != nil {
		out.Refused = fehlerTexte(h.Refused.Problems)
		for _, f := range h.Refused.Failed {
			out.Refused = append(out.Refused, f.String())
		}
	}
	for _, v := range h.Versions {
		out.Versions = append(out.Versions, regelVersion{string(v.ID), v.At.UTC().Format("2006-01-02T15:04:05Z"), lang.Word(v.Title), v.ID == h.Applied})
	}
	if h.Branch == "" { // else nothing can be taken over
		if out.Supplied, err = s.neueRegeln(len(h.Edits) > 0); err != nil {
			fmt.Fprintln(os.Stderr, "supplied rules:", err) // the page has more to show than this hint
		}
	}
	sendJSON(w, 200, out)
}

func fehlerTexte(errs []error) []string {
	out := []string{}
	for _, err := range errs {
		out = append(out, fehlertext(err))
	}
	return out
}

type regelUebernommen struct {
	Title    string      `json:"title,omitempty"`    // of the new version; empty: nothing was taken over
	Problems []string    `json:"problems,omitempty"` // it cannot be
	Cases    []regelFall `json:"cases,omitempty"`    // it can, with token, if these cases are adapted
	Token    string      `json:"token,omitempty"`
}

// regelFall: a case that would go elsewhere.
type regelFall struct {
	From    string `json:"from"`
	Subject string `json:"subject"`
	Want    string `json:"want"` // the folder it should go to; empty: stays in the inbox
	Got     string `json:"got"`  // the same, as the rules are now
	Rule    string `json:"rule,omitempty"`
	Text    string `json:"text,omitempty"` // that rule in words
}

func (s *server) regelOrdnerUebernehmen(w http.ResponseWriter, r *http.Request) {
	var b struct{ Token string }
	if err := body(r, &b); err != nil {
		sendJSON(w, 400, apiError{Error: lang.T("Ungültige Anfrage: ") + err.Error()})
		return
	}
	src := s.Rules()
	t, err := src.TakeOver(b.Token)
	if err != nil {
		versionsFehler(w, err)
		return
	}
	out := regelUebernommen{Title: t.Title, Token: t.Token}
	if t.Problems != nil {
		out.Problems = fehlerTexte(t.Problems)
	}
	if out.Cases, err = regelFaelle(src, t.Failed); err != nil {
		regelFehler(w, err)
		return
	}
	sendJSON(w, 200, out)
}

func regelFaelle(src rules.Source, failed []rules.FailedCase) (out []regelFall, err error) {
	folders, err := src.Folders()
	if err != nil {
		return nil, err
	}
	name := func(key string) string {
		if f, ok := folders.Get(key); ok {
			return f.Name()
		}
		return key // of a folder that is new in the edited files
	}
	for _, f := range failed {
		x := regelFall{From: f.From, Subject: f.Subject}
		if f.Expect != nil {
			x.Want = name(*f.Expect)
		}
		if f.Rule != nil {
			x.Got, x.Rule, x.Text = f.Rule.FolderName(), f.Rule.ID, f.Rule.Label()
		}
		out = append(out, x)
	}
	return out, nil
}

func (s *server) regelVersionZurueck(w http.ResponseWriter, r *http.Request) {
	if err := s.Rules().BringBack(versions.ID(r.PathValue("id"))); err != nil {
		versionsFehler(w, err)
		return
	}
	sendJSON(w, 200, map[string]bool{"ok": true})
}

// versionsFehler: 409 where trying again helps.
func versionsFehler(w http.ResponseWriter, err error) {
	if errors.Is(err, versions.ErrBusy) || errors.Is(err, versions.ErrMoved) {
		sendJSON(w, 409, apiError{Error: fehlertext(err)})
		return
	}
	var in *rules.InputError
	if errors.As(err, &in) {
		sendJSON(w, 400, apiError{Error: in.Error()})
		return
	}
	regelFehler(w, err)
}
