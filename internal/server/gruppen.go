package server

import (
	"net/http"
	"slices"

	"mail-tools/internal/lang"
	"mail-tools/internal/rules"
)

// --- API: the rule groups (internal/rules/groups.go), what they do and whether they are on, and last the switch for new senders nothing
// confirms (rules.NewSendersKey), which a set of rules without groups has too. Switching one moves no mail, it counts from the next run on.

type regelGruppe struct {
	Key     string   `json:"key"`
	Name    string   `json:"name"`
	Text    string   `json:"text"`
	Folders []string `json:"folders"` // names, each once
	On      bool     `json:"on"`
}

func gruppenAusgabe(groups []rules.Group, folders rules.Folders) []regelGruppe {
	out := []regelGruppe{}
	for _, g := range groups {
		x := regelGruppe{Key: g.Key, Name: g.Name, Text: g.Text, Folders: []string{}, On: g.On}
		for _, key := range g.Folders {
			if f, _ := folders.Get(key); !slices.Contains(x.Folders, f.Name()) {
				x.Folders = append(x.Folders, f.Name())
			}
		}
		out = append(out, x)
	}
	return out
}

func (s *server) regelGruppen(w http.ResponseWriter, r *http.Request) {
	src := s.Rules()
	groups, err := src.Switches()
	s.gruppenAntwort(w, src, groups, err)
}

// regelGruppenSetzen: { "groups": { "<key>": true | false } }, the ones left out stay as they are.
func (s *server) regelGruppenSetzen(w http.ResponseWriter, r *http.Request) {
	var b struct{ Groups map[string]bool }
	if err := body(r, &b); err != nil {
		sendJSON(w, 400, apiError{Error: lang.T("Ungültige Anfrage: ") + err.Error()})
		return
	}
	src := s.Rules()
	groups, err := src.SetGroups(b.Groups)
	s.gruppenAntwort(w, src, groups, err)
}

func (s *server) gruppenAntwort(w http.ResponseWriter, src rules.Source, groups []rules.Group, err error) {
	folders, ferr := src.Folders()
	if err == nil {
		err = ferr
	}
	if err != nil {
		regelFehler(w, err)
		return
	}
	sendJSON(w, 200, gruppenAusgabe(groups, folders))
}
