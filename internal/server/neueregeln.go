package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sync"

	"mail-tools/internal/lang"
	"mail-tools/internal/ruledraft"
	"mail-tools/internal/rules"
)

// --- Newer supplied rules (internal/rules/newer.go): the hint on the page „Regeln“, hiding it, and in the draft that puts them in the choice between
// the user's version and the supplied one. The rules never change by themselves.

// regelNeuigkeit is the hint; nil: there is nothing new, or it is hidden.
type regelNeuigkeit struct {
	New    int    `json:"new"`
	Better int    `json:"better"`
	State  string `json:"state,omitempty"` // why they cannot be looked at just now
}

// regelNeuigkeit.State
const (
	neuImEntwurf = "here"  // they can: the draft that is open has them
	neuEntwurf   = "draft" // another draft is open
	neuVonHand   = "edits" // files were edited in the rule folder
)

// neuVersteckt is supplied-hidden.json in the data folder: for which improvements the hint was hidden, rule -> rules.News.Rules. An improvement that
// comes later has another value, and the hint is back.
type neuVersteckt struct {
	Rules map[string]string `json:"rules"`
}

type neueRegelnZustand struct{ mu sync.Mutex }

func (s *server) neueRegeln(edited bool) (*regelNeuigkeit, error) {
	if s.entwurf.box == nil {
		return nil, nil
	}
	news, err := s.Rules().News()
	if err != nil || !news.Any() || s.neueVersteckt(news) {
		return nil, err
	}
	out := &regelNeuigkeit{New: news.New, Better: news.Better}
	d, err := s.entwurf.box.Open()
	switch {
	case err != nil || d != nil && !d.Newer:
		out.State = neuEntwurf
	case d != nil:
		out.State = neuImEntwurf
	case edited:
		out.State = neuVonHand
	}
	return out, nil
}

func (s *server) neueVersteckt(news rules.News) bool {
	s.neu.mu.Lock()
	defer s.neu.mu.Unlock()
	var v neuVersteckt
	b, err := os.ReadFile(s.NeueRegelnFile)
	if err != nil || json.Unmarshal(b, &v) != nil {
		return false
	}
	for id, sum := range news.Rules {
		if v.Rules[id] != sum {
			return false
		}
	}
	return true
}

// neueRegelnAusblenden: „Ausblenden“, until the next improvement.
func (s *server) neueRegelnAusblenden(w http.ResponseWriter, r *http.Request) {
	news, err := s.Rules().News()
	if err != nil {
		regelFehler(w, err)
		return
	}
	s.neu.mu.Lock()
	defer s.neu.mu.Unlock()
	if s.NeueRegelnFile == "" {
		sendJSON(w, 404, apiError{Error: lang.T("Hier lässt sich nichts ausblenden.")})
		return
	}
	b, err := json.MarshalIndent(neuVersteckt{news.Rules}, "", "  ")
	if err == nil {
		err = os.MkdirAll(filepath.Dir(s.NeueRegelnFile), 0o755)
	}
	tmp := s.NeueRegelnFile + ".tmp"
	if err == nil {
		err = os.WriteFile(tmp, append(b, '\n'), 0o644)
	}
	if err == nil {
		err = os.Rename(tmp, s.NeueRegelnFile)
	}
	if err != nil {
		sendJSON(w, 500, apiError{Error: fehlertext(err)})
		return
	}
	sendJSON(w, 200, map[string]bool{"ok": true})
}

// entwurfMitgeliefert: the draft moves the installation on to the supplied rules of this program, also if it changes nothing.
type entwurfMitgeliefert struct {
	Newer  bool          `json:"newer"` // it was begun for them, and not by „Neu einrichten“
	Offers []entwurfWahl `json:"offers"`
}

// entwurfWahl is something the user changed or deleted, and Mail-Tools has a better one.
type entwurfWahl struct {
	ID       string             `json:"id"`
	What     string             `json:"what"`
	Name     string             `json:"name"`
	Rule     bool               `json:"rule,omitempty"`
	Deleted  bool               `json:"deleted,omitempty"`
	Taken    bool               `json:"taken"`
	Mine     *entwurfRegelSeite `json:"mine,omitempty"`
	New      *entwurfRegelSeite `json:"new,omitempty"`
	Fields   []entwurfFeld      `json:"fields,omitempty"`   // of a folder or a group
	OnlyMine *rules.Part        `json:"onlyMine,omitempty"` // of a list or a kind of mail: what only this one looks for
	OnlyNew  *rules.Part        `json:"onlyNew,omitempty"`
	Users    []string           `json:"users,omitempty"` // the rules that go by it, in words
}

type entwurfFeld struct {
	Name string `json:"name"`
	Mine string `json:"mine"`
	New  string `json:"new"`
}

func mitgeliefert(d *ruledraft.Draft, t *ruledraft.Tried) (*entwurfMitgeliefert, error) {
	if d.Supplied == "" {
		return nil, nil
	}
	offers, err := d.Offers(t)
	if err != nil {
		return nil, err
	}
	out := &entwurfMitgeliefert{Newer: d.Newer, Offers: []entwurfWahl{}}
	for _, o := range offers {
		x := entwurfWahl{ID: o.ID, What: lang.Word(o.What), Name: lang.Word(o.Name), Rule: o.What == "Regel", Deleted: o.Deleted, Taken: o.Taken,
			Mine: regelSeite(o.Mine), New: regelSeite(o.New)}
		for _, r := range []*entwurfRegelSeite{x.Mine, x.New} {
			if r != nil {
				r.Note = "" // that of a supplied rule is for whoever maintains the rules
			}
		}
		switch o.What {
		case "Ordner":
			x.Name = o.Name // as it is called on the server
		case "Liste", "Art von Mail":
			x.OnlyMine, x.OnlyNew = &o.OnlyMine, &o.OnlyNew
		}
		for _, f := range o.Fields {
			x.Fields = append(x.Fields, entwurfFeld{lang.Word(f.Name), f.Mine, f.New})
		}
		for _, r := range o.Users {
			x.Users = append(x.Users, r.Label())
		}
		out.Offers = append(out.Offers, x)
	}
	return out, nil
}

// neueWaehlen: { do: "supplied", id, on } takes the supplied one of an offer, or goes back to that of the user.
func (s *server) neueWaehlen(id string, on bool) error {
	return s.entwurf.box.Take(id, on, func(o rules.Offer) string {
		what := map[string]string{"Regel": "rule", "Liste": "list", "Art von Mail": "kind", "Ordner": "folder", "Gruppe": "group"}[o.What]
		name := fmt.Sprintf("%s (%s)", o.Name, o.File)
		switch {
		case on:
			return fmt.Sprintf("chose the %s %s as it comes with Mail-Tools now", what, name)
		case o.Deleted:
			return fmt.Sprintf("leaves the %s %s out after all, which comes with Mail-Tools", what, name)
		}
		return fmt.Sprintf("keeps their own version of the %s %s", what, name)
	})
}
