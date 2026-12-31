package server

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"mail-tools/internal/agents"
	"mail-tools/internal/drafts"
	"mail-tools/internal/lang"
	"mail-tools/internal/rules"
	"mail-tools/internal/search"
	"mail-tools/internal/sorter"
)

// --- API: what exactly an agent wants to change, for the approval page, and what it has changed, for the log with its way
// back. All of it is for the owner alone; the agent gets none of these answers.

// antragInhalt is what the approval page shows of a request that changes something. One of the four parts is set.
type antragInhalt struct {
	// A rule: before (nil: a new one) and after (nil: it is to be deleted), and what it would catch
	Vorher        *rules.RuleView `json:"vorher,omitempty"`
	Nachher       *rules.RuleView `json:"nachher,omitempty"`
	Treffer       *regelVorschau  `json:"treffer,omitempty"`
	TrefferFehler string          `json:"trefferFehler,omitempty"`
	Ort           *antragOrt      `json:"ort,omitempty"`    // the folder it is for
	Ordner        *antragOrdner   `json:"ordner,omitempty"` // the target folder that is made with it

	Verschieben []vorschauKonto `json:"verschieben,omitempty"` // the mails of the dry run
	Zurueck     *laufMails      `json:"zurueck,omitempty"`     // the mails of the run to undo
	Entwurf     *entwurfInhalt  `json:"entwurf,omitempty"`     // the draft to write
}

// antragOrdner: a target folder that is not there yet.
type antragOrdner struct {
	Name  string `json:"name"`
	Icon  string `json:"icon"`
	Color string `json:"color"`
	Group string `json:"group,omitempty"` // name of its group; empty: the rules have none
}

func neuerAntragOrdner(src rules.Source, f rules.FolderEdit) (*antragOrdner, error) {
	out := &antragOrdner{Name: f.Name, Icon: f.Icon, Color: f.Color}
	groups, err := src.Groups()
	for _, g := range groups {
		if g.Key == f.Group {
			out.Group = g.Name
		}
	}
	return out, err
}

// antragOrt: the folder a rule is for, with the mails that lie in it already.
type antragOrt struct {
	Name   string `json:"name"`
	Mails  *int   `json:"mails,omitempty"`  // nil: nobody can tell just now
	Backup bool   `json:"backup,omitempty"` // counted in the backup, at least in part: a server did not answer, or the vault would have to be opened for it
	For    string `json:"for"`              // which mails there the rule is for
}

// The values of antragOrt.For.
const (
	ortNeue      = "new"  // those that come in from now on
	ortAlle      = "all"  // also those that are there
	ortWieBisher = "same" // as before the change
)

const antragOrtFrist = 8 * time.Second // so long the page waits for the mail servers; a call waits three minutes for its approval

func (s *server) antragOrt(ctx context.Context, vorher, r *rules.Rule, auchDa bool) (*antragOrt, error) {
	if r.In() == "" {
		return nil, nil
	}
	out := &antragOrt{Name: rules.PlaceName(r.In()), For: ortWieBisher}
	if auchDa {
		out.For = ortAlle
	} else if ortNeu(vorher, r, false) {
		out.For = ortNeue
	}
	konten, err := s.ortKonten(regelNur(r))
	if err != nil {
		return nil, err
	}
	n, offen := 0, []string{}
	if s.Vault.WillAsk() == "" || envPassword() {
		ctx, cancel := context.WithTimeout(ctx, antragOrtFrist)
		defer cancel()
		n, offen = s.ortMails(ctx, r, konten)
	} else { // nobody expects that question before they have approved anything
		for _, k := range konten {
			offen = append(offen, k.Name)
		}
	}
	if len(offen) > 0 {
		if s.Search == nil {
			return out, nil
		}
		groups, err := s.Search.ScopedFolders(search.NewScope(offen))
		if err != nil {
			return out, nil // no index yet
		}
		in := s.imOrt(r)
		for _, g := range groups {
			if in(g.Account, g.Folder) {
				n += g.N
			}
		}
		out.Backup = true
	}
	out.Mails = &n
	return out, nil
}

// antragFehler: the request cannot be carried out any more as it was asked. It is withdrawn, and the agent told why.
func antragFehler(text, agent string) *agents.Error { return &agents.Error{Text: text, Agent: agent} }

// antragGilt checks whether a request still stands as it was asked; nil if so. Any other error is one of reading files.
func (s *server) antragGilt(antrag any) error {
	switch x := antrag.(type) {
	case *regelAntrag:
		now, err := s.Rules().OwnNow()
		if err != nil {
			return err
		}
		if x.change.Before != nil && string(now[x.change.ID]) != string(x.change.Before) {
			return antragFehler(lang.T("Du hast diese Regel inzwischen geändert oder gelöscht. Der Agent muss neu fragen."), errRegelAnders.Error())
		}
		if _, err := s.Rules().WithFolder(x.change); errors.Is(err, rules.ErrFolderThere) {
			return antragFehler(lang.T("Den Ordner „%s“ gibt es inzwischen schon. Der Agent muss neu fragen.", x.change.Folder.Name), errOrdnerDa.Error())
		} else if err != nil {
			return err
		}
	case *verschiebeAntrag:
		if s.agentProbelauf(x.agent, x.id) == nil {
			return antragFehler(lang.T("Der Probelauf ist abgelaufen. Der Agent muss einen neuen machen."), errProbelauf.Error())
		}
	case *entwurfAntrag:
		if x.bisher != nil {
			return s.entwurfNoch(x.bisher)
		}
	case *zurueckAntrag:
		_, err := s.zurueckLauf(x.lauf)
		if errors.Is(err, errLaufZurueck) {
			return antragFehler(lang.T("Dieser Lauf ist schon rückgängig gemacht."), errLaufZurueck.Error())
		}
		return err
	}
	return nil
}

func (s *server) anfrageInhalt(w http.ResponseWriter, r *http.Request) {
	antrag, ok := s.Agents.Subject(r.PathValue("id"))
	if !ok {
		sendJSON(w, 404, apiError{Error: lang.T("Diese Anfrage ist schon beantwortet oder abgelaufen.")})
		return
	}
	if err := s.antragGilt(antrag); err != nil {
		var e *agents.Error
		if errors.As(err, &e) {
			s.Agents.Withdraw(r.PathValue("id"), e)
			sendJSON(w, 410, apiError{Error: e.Error()})
			return
		}
		sendJSON(w, 500, apiError{Error: fehlertext(err)})
		return
	}
	out, err := s.inhalt(r.Context(), antrag)
	if err != nil {
		sendJSON(w, 500, apiError{Error: fehlertext(err)})
		return
	}
	sendJSON(w, 200, out)
}

func (s *server) inhalt(ctx context.Context, antrag any) (*antragInhalt, error) {
	out := &antragInhalt{}
	switch x := antrag.(type) {
	case *regelAntrag:
		src, err := s.Rules().WithFolder(x.change)
		if err != nil {
			return nil, err
		}
		if x.change.Folder != nil {
			if out.Ordner, err = neuerAntragOrdner(src, *x.change.Folder); err != nil {
				return nil, err
			}
		}
		view := func(raw []byte) (*rules.Rule, *rules.RuleView, error) {
			if raw == nil {
				return nil, nil, nil
			}
			r, err := src.OwnVersion(raw)
			if err != nil {
				return nil, nil, err
			}
			return r, &rules.View([]*rules.Rule{r})[0], nil
		}
		var vorher, rule *rules.Rule
		if vorher, out.Vorher, err = view(x.change.Before); err != nil {
			return nil, err
		}
		if rule, out.Nachher, err = view(x.change.After); err != nil || rule == nil {
			return out, err
		}
		if out.Ort, err = s.antragOrt(ctx, vorher, rule, x.auchDa); err != nil {
			return nil, err
		}
		// Counted here and now, in the accounts the rule is for, which are all the agent's. With spam, unlike what the agent
		// gets to see: only so it shows that a rule would take mails out of there.
		if s.Search == nil {
			out.TrefferFehler = lang.T("Noch kein Suchindex vorhanden.")
			return out, nil
		}
		if out.Treffer, err = s.regelTreffer(ctx, rule, s.sucheFuer(rule), true); err != nil {
			var se *search.Error
			if !errors.As(err, &se) {
				return nil, err
			}
			out.TrefferFehler = se.Msg
		}
	case *verschiebeAntrag:
		d := s.agentProbelauf(x.agent, x.id)
		if d == nil {
			return nil, errVorschauWeg
		}
		ziele := s.zielNamen()
		for _, name := range d.names {
			if k := ziele.vorschau(name, d.plans[name]); len(k.Mails) > 0 {
				k.Stay = []bleibtMail{}
				out.Verschieben = append(out.Verschieben, k)
			}
		}
	case *entwurfAntrag:
		out.Entwurf = x.inhalt()
	case *zurueckAntrag:
		l, err := sorter.MailsOf(s.StateDir, []sorter.RunKey{x.lauf})
		if err != nil {
			return nil, err
		}
		m := s.zielNamen().lauf(l[0])
		out.Zurueck = &m
	}
	return out, nil
}

// --- The log

const protokollSeite = 50

// What the button of a change in the log does
const (
	zurueckLoeschen  = "loeschen" // delete the rule the agent made
	zurueckFassung   = "fassung"  // bring back how the rule was before
	zurueckAnlegen   = "anlegen"  // bring back the rule the agent deleted
	zurueckOrdner    = "ordner"   // delete the folder the agent made with a rule, which is gone or sorts elsewhere by now
	zurueckRueckgang = "lauf"     // undo the runs
	standUndone      = "rückgängig gemacht"
	standTeils       = "zum Teil rückgängig gemacht"
	standGeloescht   = "inzwischen gelöscht"
	standGeaendert   = "inzwischen geändert"
	standWiederDa    = "wieder da"
	standWieVorher   = "wieder wie vorher"
)

type protokollEintrag struct {
	agents.Entry
	Zurueck string `json:"zurueck,omitempty"`
	Stand   string `json:"stand,omitempty"`  // what became of it since
	Ordner  string `json:"ordner,omitempty"` // with a folder the agent made: what taking the change back does with it

	Laeufe []agents.Run `json:"laeufe,omitempty"` // with zurueckRueckgang: the runs still to undo

	Entwurf *protokollEntwurf `json:"entwurf,omitempty"` // with a draft that can be brought into another mailbox
}

// protokollEntwurf: where the draft of a change lies now. Only its newest change in the list has it.
type protokollEntwurf struct {
	Key   string `json:"key"`
	Konto string `json:"konto"`
}

// The values of protokollEintrag.Ordner.
const (
	ordnerGeht   = "geht"   // it goes as well
	ordnerBleibt = "bleibt" // it stays: another rule needs it
)

// mitOrdner adds to the state of a change what becomes of the folder that was made with it: it goes back with the rule, or alone once
// that is gone, as long as it is what the agent made of it and no other rule needs it.
func (out *protokollEintrag) mitOrdner(c rules.OwnChange, made func(e rules.FolderEdit, except string) (there, used bool)) {
	weg, except := out.Zurueck != "", "" // the rule goes or sorts elsewhere again
	if weg {
		except = c.ID
	}
	there, used := made(*c.Folder, except)
	switch {
	case !there:
	case weg && used:
		out.Ordner = ordnerBleibt
	case weg:
		out.Ordner = ordnerGeht
	case !used:
		out.Zurueck, out.Ordner = zurueckOrdner, ordnerGeht
	}
}

// protokollStand says for each change whether it can still be taken back. A rule only as long as it is what the agent made
// of it: what came later, from the owner or from another call, has to be taken back first.
func (s *server) protokollStand(list []agents.Entry) ([]protokollEintrag, error) {
	out := make([]protokollEintrag, len(list))
	var now map[string]string
	var undone map[string]bool
	var made func(rules.FolderEdit, string) (there, used bool)
	var entwuerfe map[string]drafts.Known
	for i, e := range list {
		out[i].Entry = e
		if e.Change == nil {
			continue
		}
		if c := e.Change.Rule; c != nil {
			if now == nil {
				raw, err := s.Rules().OwnNow()
				if err != nil {
					return nil, err
				}
				now = map[string]string{}
				for id, r := range raw {
					now[id] = string(r)
				}
			}
			ist, da := now[c.ID]
			switch {
			case c.Before != nil && string(c.Before) == string(c.After): // it was only to sort the mails that lie in its folder as well
			case c.After == nil && !da:
				out[i].Zurueck = zurueckAnlegen
			case c.After == nil:
				out[i].Stand = lang.Word(standWiederDa)
			case !da:
				out[i].Stand = lang.Word(standGeloescht)
			case ist == string(c.After) && c.Before == nil:
				out[i].Zurueck = zurueckLoeschen
			case ist == string(c.After):
				out[i].Zurueck = zurueckFassung
			case ist == string(c.Before):
				out[i].Stand = lang.Word(standWieVorher)
			default:
				out[i].Stand = lang.Word(standGeaendert)
			}
			if c.Folder != nil {
				if made == nil {
					var err error
					if made, err = s.Rules().MadeFolders(); err != nil {
						return nil, err
					}
				}
				out[i].mitOrdner(*c, made)
			}
		} else if d := e.Change.Draft; d != nil && d.Key != "" {
			if entwuerfe == nil {
				var err error
				if entwuerfe, err = s.drafts.Known(); err != nil {
					return nil, err
				}
			}
			if k, ok := entwuerfe[d.Key]; ok {
				out[i].Entwurf = &protokollEntwurf{Key: k.Key, Konto: k.Account}
				delete(entwuerfe, d.Key)
			}
		} else if !e.Change.Undone && len(e.Change.Runs) > 0 {
			if undone == nil {
				var err error
				if undone, err = sorter.UndoneRuns(s.StateDir); err != nil {
					return nil, err
				}
			}
			for _, r := range e.Change.Runs {
				if !undone[r.Account+"|"+r.RunID] {
					out[i].Laeufe = append(out[i].Laeufe, r)
				}
			}
			if len(out[i].Laeufe) > 0 {
				out[i].Zurueck = zurueckRueckgang
			}
			switch len(out[i].Laeufe) {
			case 0:
				out[i].Stand = lang.Word(standUndone)
			case len(e.Change.Runs):
			default:
				out[i].Stand = lang.Word(standTeils)
			}
		}
	}
	return out, nil
}

// agentenProtokoll: the newest ?anzahl=<n>; ?nur=aenderungen leaves out what changed nothing.
func (s *server) agentenProtokoll(w http.ResponseWriter, r *http.Request) {
	n, _ := strconv.Atoi(r.URL.Query().Get("anzahl"))
	list, total := s.Agents.Log(r.URL.Query().Get("nur") == "aenderungen", 0, max(n, protokollSeite))
	out, err := s.protokollStand(list)
	if err != nil { // the rules cannot be read: the calls are still worth seeing
		out = make([]protokollEintrag, len(list))
		for i, e := range list {
			out[i].Entry = e
		}
	}
	sendJSON(w, 200, map[string]any{"eintraege": out, "gesamt": total})
}

// protokollZurueck takes a change of a rule back. Runs are undone as a job like any other (sorterUndo).
func (s *server) protokollZurueck(w http.ResponseWriter, r *http.Request) {
	e, ok := s.Agents.Entry(r.PathValue("id"))
	if !ok || e.Change == nil || e.Change.Rule == nil {
		sendJSON(w, 404, apiError{Error: lang.T("Dieser Eintrag steht nicht mehr im Protokoll. Seite neu laden.")})
		return
	}
	src := s.Rules().Titled(func(t string) string { return t + lang.T(" (Änderung eines Agenten zurückgenommen)") })
	stand, err := s.protokollStand([]agents.Entry{e})
	if err != nil {
		regelFehler(w, err)
		return
	}
	if stand[0].Zurueck == zurueckOrdner {
		err = src.DropFolder(e.Change.Rule.Folder.Key)
	} else {
		zurueck := e.Change.Rule.Back()
		if stand[0].Ordner != ordnerGeht {
			zurueck.Folder = nil
		}
		err = src.ApplyOwn(zurueck)
	}
	switch {
	case errors.Is(err, rules.ErrFolderUsed): // since the page looked
		sendJSON(w, 409, apiError{Error: err.Error()})
	case errors.Is(err, rules.ErrOwnChanged):
		sendJSON(w, 409, apiError{Error: err.Error() + lang.T(" Unter „Regeln“ steht, wie sie jetzt ist.")})
	case err != nil:
		regelFehler(w, err)
	default:
		sendJSON(w, 200, map[string]bool{"ok": true})
	}
}
