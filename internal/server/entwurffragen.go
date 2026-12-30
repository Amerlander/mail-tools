package server

import (
	"maps"
	"slices"
	"strings"

	"mail-tools/internal/accounts"
	"mail-tools/internal/lang"
	"mail-tools/internal/ruledraft"
	"mail-tools/internal/rules"
	"mail-tools/internal/sorter"
)

// --- What Mail-Tools asks about the draft, because only the user can know it: whether folders of the accounts that look alike are meant to be one, and
// whether mails may go into a folder that holds something else. Found by the names and senders of what is there, never by the assistant. A question that
// stays open keeps nothing back; its text says what holds then.

type entwurfFrage struct {
	ID      string        `json:"id"`
	Key     string        `json:"key"` // of the target
	Title   string        `json:"title"`
	Text    string        `json:"text"`
	Options []frageOption `json:"options"`
}

type frageOption struct {
	Take   string `json:"take"`
	Text   string `json:"text"`
	Choose string `json:"choose,omitempty"` // the account whose folder the user is to choose; not an answer yet

	ordner map[string]string // account -> name of the folder there (sorter.NewFolder)
}

// frageKonto: an account that gets mails for a target, and nobody has chosen a folder for it.
type frageKonto struct {
	name, titel string
	path, state string
	aehnlich    string // name of a folder with nearly the same name, while its own would be a new one
	inhalt      *ordnerInhalt
}

func (s *server) entwurfFragen(x *entwurfPlan, folders rules.Folders, d *ruledraft.Draft, list []accounts.Account) []entwurfFrage {
	out := []entwurfFrage{}
	ziele := zielNamen(folders)
	for _, p := range folders.Places() {
		var konten []frageKonto
		for _, k := range list {
			ordner, conf := x.ordner[k.Name], sorter.ConfOf(d.With(k))
			if x.kommt[p.Keys[0]][k.Name] == 0 || slices.ContainsFunc(p.Keys, func(key string) bool { return conf.FolderPaths.Str(key) != "" }) {
				continue
			}
			f := frageKonto{name: k.Name, titel: s.kontoName(k.Name)}
			f.path, f.state = zielOrt(ordner, p.Folder, conf)
			switch {
			case f.state == platzNeu && p.NotJunk == nil:
				if path := sorter.Similar(ordner, p); path != "" {
					f.aehnlich = ziele.name(path)
				}
			case f.state == platzDa:
				f.inhalt = x.inhalt[k.Name+"|"+f.path]
			}
			konten = append(konten, f)
		}
		if p.NotJunk != nil {
			out = append(out, spamFrage(p, konten, ziele)...)
			continue
		}
		out = append(out, namensFrage(p, konten)...)
		for _, k := range konten {
			out = append(out, inhaltFrage(p, k, x)...)
		}
	}
	return slices.DeleteFunc(out, func(f entwurfFrage) bool { return d.Answered[f.ID] != "" })
}

func frageID(art string, p rules.Place, was ...string) string {
	return rules.ConflictID("question|"+art, p.Keys[0], strings.Join(was, "|"))
}

func anf(s string) string { return lang.T("„%s“", s) }

// reihe: „a“, „b“ und „c“
func reihe(list []string) string {
	q := make([]string, len(list))
	for i, s := range list {
		q[i] = anf(s)
	}
	if len(q) < 2 {
		return strings.Join(q, "")
	}
	return strings.Join(q[:len(q)-1], ", ") + lang.T(" und ") + q[len(q)-1]
}

// namensFrage: an account has a folder that may be the same thing under another name.
func namensFrage(p rules.Place, konten []frageKonto) []entwurfFrage {
	name := p.Name()
	eigene, alle, neu := map[string]string{}, map[string]string{}, map[string]string{}
	var namen, wo, id []string
	schon := false // an account has the folder of the rules
	for _, k := range konten {
		alle[k.name], neu[k.name] = name, name
		schon = schon || k.state == platzDa
		if k.aehnlich == "" {
			continue
		}
		eigene[k.name] = k.aehnlich
		id = append(id, k.name, k.aehnlich)
		if !slices.Contains(namen, k.aehnlich) {
			namen = append(namen, k.aehnlich)
		}
		wo = append(wo, k.titel)
	}
	if len(eigene) == 0 {
		return nil
	}
	f := entwurfFrage{ID: frageID("names", p, id...), Key: p.Keys[0]}
	if len(eigene) == len(konten) && len(namen) == 1 { // nobody would have the other name
		f.Title = lang.T("Den Ordner %s nehmen, den es schon gibt?", anf(namen[0]))
		f.Text = lang.T("Er liegt in %s und heißt fast wie %s. Ohne Antwort legt Mail-Tools %s neu an.", reihe(wo), anf(name), anf(name))
		f.Options = []frageOption{{Take: "own", Text: lang.T("Ja, %s nehmen", anf(namen[0])), ordner: eigene}, {Take: "target", Text: lang.T("Nein, %s anlegen", anf(name)), ordner: neu}}
		return []entwurfFrage{f}
	}
	f.Title = lang.T("%s und %s zusammenlegen?", reihe(namen), anf(name))
	f.Text = lang.T("%s gibt es in %s schon. Zusammengelegt kommen neue Mails überall in denselben Ordner, und was schon in einem anderen liegt, bleibt dort. Ohne Antwort kommen sie in %s.",
		reihe(namen), reihe(wo), anf(name))
	f.Options = []frageOption{{Take: "target", Text: lang.T("Ja, in %s", anf(name)), ordner: alle}}
	if len(namen) == 1 && !schon {
		andere := map[string]string{}
		for k := range maps.Keys(alle) {
			andere[k] = namen[0]
		}
		f.Options = append(f.Options, frageOption{Take: "other", Text: lang.T("Ja, in %s", anf(namen[0])), ordner: andere})
	}
	f.Options = append(f.Options, frageOption{Take: "own", Text: lang.T("Getrennt lassen"), ordner: eigene})
	return []entwurfFrage{f}
}

// inhaltFrage: a new target has the name of a folder that is there and holds mails of others.
func inhaltFrage(p rules.Place, k frageKonto, x *entwurfPlan) []entwurfFrage {
	if k.inhalt == nil || k.inhalt.n == 0 {
		return nil
	}
	for _, m := range x.mails {
		if m.Account == k.name && slices.ContainsFunc(m.Mails, func(m entwurfMail) bool { return m.Key == p.Keys[0] && k.inhalt.wer[absenderWer(m.From)] > 0 }) {
			return nil
		}
	}
	name := p.Name()
	return []entwurfFrage{{
		ID: frageID("content", p, k.name, k.path), Key: p.Keys[0],
		Title:   lang.T("In %s gibt es schon einen Ordner %s mit anderen Mails. Dazulegen?", anf(k.titel), anf(name)),
		Text:    lang.T("Darin: %s, vor allem von %s. Ohne Antwort kommen die neuen dazu.", zahlWort(k.inhalt.n, lang.T("Mail"), lang.T("Mails")), strings.Join(k.inhalt.namen, ", ")),
		Options: []frageOption{{Take: "same", Text: lang.T("Ja, dazulegen")}, {Take: "choose", Text: lang.T("Anderer Ordner …"), Choose: k.name}},
	}}
}

// spamFrage: the spam folder of the provider is not used, so that spam suspicions have another name there than elsewhere.
func spamFrage(p rules.Place, konten []frageKonto, ziele zielNamen) []entwurfFrage {
	sonst := ziele.name(strings.Join(p.NotJunk, "/"))
	alle := map[string]string{}
	var anbieter, andere []string
	for _, k := range konten {
		if ziele.name(k.path) == sonst {
			anbieter = append(anbieter, k.titel)
		} else {
			andere = append(andere, k.titel)
		}
		alle[k.name] = sonst
	}
	if len(anbieter) == 0 || len(andere) == 0 {
		return nil
	}
	return []entwurfFrage{{
		ID: frageID("spam", p, append(slices.Clone(anbieter), andere...)...), Key: p.Keys[0],
		Title: lang.T("Spam-Verdacht in allen Postfächern in %s?", anf(sonst)),
		Text: lang.T("In %s gehört der Ordner %s dem Anbieter, der ihn von selbst leert. Dort nimmt Mail-Tools deshalb %s, in %s dagegen %s. Ohne Antwort bleibt es so.",
			reihe(anbieter), anf(p.Name()), anf(sonst), reihe(andere), anf(p.Name())),
		Options: []frageOption{{Take: "same", Text: lang.T("Ja, überall %s", anf(sonst)), ordner: alle}, {Take: "own", Text: lang.T("So lassen")}},
	}}
}
