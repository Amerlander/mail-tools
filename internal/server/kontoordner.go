package server

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"mail-tools/internal/accounts"
	"mail-tools/internal/jsonx"
	"mail-tools/internal/lang"
	"mail-tools/internal/ruledraft"
	"mail-tools/internal/rules"
	"mail-tools/internal/sorter"
)

// --- API: which folders an account sorts into (sorter.folderPaths in accounts.json): what the rules name, a folder the account has
// already, or a new one with a name of the owner's. The same choice in the assistant and under „Postfächer“
// (ordnerwahl.js). Choosing changes nothing on the server: a new folder is created with the first mail.
//
// A chosen folder can disappear or be renamed in the mail program. Every look at the server notes that (ordnerGesehen), so that the
// overview, which never asks the server, can say so.

// ordnerListe is what an account had on its server when the choice was opened. Saving goes by it.
type ordnerListe struct {
	list []sorter.FolderInfo
	at   time.Time
}

type wahlOrdner struct {
	Path string `json:"path"`
	Name string `json:"name"`
}

// States of ordnerPlatz
const (
	platzDa      = "there"
	platzNeu     = "new"     // created with the first mail
	platzWeg     = "gone"    // chosen, but not there any more
	platzMehrere = "several" // not chosen, and several folders have the name of the rules
)

// ordnerPlatz: where the mails of one target folder of the rules go on an account.
type ordnerPlatz struct {
	Key    string     `json:"key"`    // one of its keys, names it when saving
	Target string     `json:"target"` // the folder as the rules name it
	Groups []string   `json:"groups"` // keys of the rule groups that sort there
	Now    wahlOrdner `json:"now"`
	State  string     `json:"state"`
	Fits   string     `json:"fits,omitempty"` // path of a folder that fits by its name, while the target has none yet
	New    string     `json:"new"`            // name of the new folder the rules would create; empty if there is one with that name
}

type kontoOrdner struct {
	Account string        `json:"account"`
	Places  []ordnerPlatz `json:"places"`
	Folders []wahlOrdner  `json:"folders"` // what there is to choose from
}

// kontoOrdnerAus puts together the choice of an account from its folders (wahlListe).
func (s *server) kontoOrdnerAus(src rules.Source, k accounts.Account, list []sorter.FolderInfo) (*kontoOrdner, error) {
	folders, err := src.Folders()
	if err != nil {
		return nil, err
	}
	groups, err := src.Groups()
	if err != nil {
		return nil, err
	}
	conf, ziele := sorter.ConfOf(k), zielNamen(folders)
	out := &kontoOrdner{Account: k.Name, Places: []ordnerPlatz{}, Folders: []wahlOrdner{}}
	for _, f := range sorter.Choosable(list) {
		out.Folders = append(out.Folders, wahlOrdner{f.Path, ziele.name(f.Path)})
	}
	if s.nurBackup(k) { // those of the server and those of the backup alone are one list
		slices.SortStableFunc(out.Folders, func(a, b wahlOrdner) int { return strings.Compare(rules.FoldText(a.Name), rules.FoldText(b.Name)) })
	}
	for _, p := range folders.Places() {
		x := ordnerPlatz{Key: p.Keys[0], Target: p.Name(), Groups: []string{}}
		for _, g := range groups {
			if slices.ContainsFunc(g.Folders, func(key string) bool { return slices.Contains(p.Keys, key) }) {
				x.Groups = append(x.Groups, g.Key)
			}
		}
		path, there := sorter.Default(list, p.Folder)
		if !slices.ContainsFunc(list, func(f sorter.FolderInfo) bool { return !f.NoMails && f.Path == path }) {
			x.New = ziele.name(path)
		}
		if s.nurBackup(k) {
			if path, there = platzImBackup(list, p.Folder, conf); there {
				x.State = platzDa
			} else if x.State = platzNeu; conf.FolderPaths.Str(x.Key) == "" {
				x.Fits = sorter.Fitting(list, p.Usual)
			}
			x.Now = wahlOrdner{path, ziele.name(path)}
			out.Places = append(out.Places, x)
			continue
		}
		r, err := sorter.ResolveFolders(list, rules.Folders{p.Folder}, conf)
		switch {
		case err != nil:
			x.State, x.Now = platzMehrere, wahlOrdner{"", p.Name()}
		case r.Gone[x.Key] != "":
			x.State, path = platzWeg, r.Gone[x.Key]
		case r.Missing[x.Key] != "":
			x.State, path = platzNeu, r.Missing[x.Key]
			if conf.FolderPaths.Str(x.Key) == "" && !there {
				x.Fits = sorter.Fitting(list, p.Usual)
			}
		default:
			x.State, path = platzDa, r.Resolved[x.Key]
		}
		if err == nil {
			x.Now = wahlOrdner{path, ziele.name(path)}
		}
		out.Places = append(out.Places, x)
	}
	return out, nil
}

// kontoOrdnerGet asks the server which folders there are (Windows Hello may appear). In the assistant it has just done so.
func (s *server) kontoOrdnerGet(w http.ResponseWriter, r *http.Request) {
	k, err := s.Accounts.Get(r.PathValue("name"))
	if err != nil {
		kontoFehler(w, err)
		return
	}
	antwort := func(list []sorter.FolderInfo) {
		s.mu.Lock()
		if s.ordnerListen == nil {
			s.ordnerListen = map[string]ordnerListe{}
		}
		s.ordnerListen[k.Name] = ordnerListe{list, time.Now()}
		s.mu.Unlock()
		src, k, err := s.regelnFuer(r, k)
		if err == nil {
			list, err = s.wahlListe(r.Context(), k, list)
		}
		var out *kontoOrdner
		if err == nil {
			out, err = s.kontoOrdnerAus(src, k, list)
		}
		if err != nil {
			sendJSON(w, 500, apiError{Error: fehlertext(err)})
			return
		}
		sendJSON(w, 200, out)
	}
	if id := r.URL.Query().Get("dryRunId"); id != "" {
		s.mu.Lock()
		d := s.setupDryRun(id)
		s.mu.Unlock()
		if d == nil || d.account != k.Name {
			sendJSON(w, 410, apiError{Error: lang.Word(setupAbgelaufen)})
			return
		}
		antwort(d.setup.list)
		return
	}
	if !envPassword() {
		if missing, err := s.Vault.Missing([]string{k.Name}); err != nil || len(missing) > 0 {
			sendJSON(w, 400, apiError{Error: lang.T("Für %s ist kein Passwort gespeichert. Zuerst das Passwort setzen.", k.Display)})
			return
		}
	}
	s.exklusiv(w, func() {
		c, _, err := s.postfach(r.Context(), k.Name)
		if err != nil {
			sendJSON(w, 502, apiError{Error: fehlertext(err)})
			return
		}
		defer c.Logout()
		list, err := c.ListFolders(r.Context())
		if err != nil {
			sendJSON(w, 502, apiError{Error: fehlertext(err)})
			return
		}
		if k, err = s.ordnerAbgleichen(k, list); err != nil {
			sendJSON(w, 500, apiError{Error: fehlertext(err)})
			return
		}
		antwort(list)
	})
}

// kontoOrdnerPut saves the choice: { "places": [{ "key", "path" }] } for a folder that is there, { "key", "name" } for a new one. The
// targets left out stay as they are. ?entwurf: both for the draft of the rules (entwurf.go), its folders and its choice.
func (s *server) kontoOrdnerPut(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Places []struct{ Key, Path, Name string }
	}
	if err := body(r, &b); err != nil {
		sendJSON(w, 400, apiError{Error: lang.T("Ungültige Anfrage: ") + err.Error()})
		return
	}
	name := r.PathValue("name")
	if _, err := s.Accounts.Get(name); err != nil {
		kontoFehler(w, err)
		return
	}
	s.mu.Lock()
	l, ok := s.ordnerListen[name]
	s.mu.Unlock()
	if !ok || time.Since(l.at) > planTTL {
		sendJSON(w, 410, apiError{Error: lang.T("Die Ordner wurden vor längerer Zeit gelesen. Bitte die Auswahl noch einmal öffnen.")})
		return
	}
	entwurf := r.URL.Query().Has("entwurf")
	if entwurf && s.assistentArbeitet() {
		sendJSON(w, 409, apiError{Error: lang.Word(belegtAssistent)})
		return
	}
	s.exklusiv(w, func() { // no run may be under way: it would go by the folders of before
		vorher, err := s.Accounts.Get(name)
		if err != nil {
			kontoFehler(w, err)
			return
		}
		src, k, err := s.regelnFuer(r, vorher)
		if err != nil {
			regelFehler(w, err)
			return
		}
		folders, err := src.Folders()
		if err != nil {
			regelFehler(w, err)
			return
		}
		list, err := s.wahlListe(r.Context(), k, l.list)
		if err != nil {
			sendJSON(w, 500, apiError{Error: fehlertext(err)})
			return
		}
		places, waehlbar := folders.Places(), sorter.Choosable(list)
		var gewaehlt []string
		for _, x := range b.Places {
			i := slices.IndexFunc(places, func(p rules.Place) bool { return slices.Contains(p.Keys, x.Key) })
			if i < 0 {
				sendJSON(w, 400, apiError{Error: lang.T("Diesen Zielordner gibt es in den Regeln nicht: ") + x.Key})
				return
			}
			p, path, neu := places[i], x.Path, false
			if path == "" {
				// The name the rules give is always good, also „Spam-Verdacht“
				if std, da := sorter.Default(list, p.Folder); !da && x.Name == zielNamen(folders).name(std) {
					path, neu = std, true
				} else if path, neu, err = sorter.NewFolder(list, x.Name); err != nil {
					sendJSON(w, 400, apiError{Error: err.Error(), Field: x.Key})
					return
				}
			} else if !slices.ContainsFunc(waehlbar, func(f sorter.FolderInfo) bool { return f.Path == path }) &&
				path != k.Sorter.FolderPaths.Str(x.Key) {
				sendJSON(w, 400, apiError{Error: lang.T("In diesen Ordner kann Mail-Tools nicht sortieren."), Field: x.Key})
				return
			}
			if s.nurBackup(k) {
				k.Sorter = mitOrdnerImBackup(k.Sorter, l.list, folders, p, path)
			} else {
				k.Sorter = mitOrdner(k.Sorter, l.list, folders, p, path, neu)
			}
			gewaehlt = append(gewaehlt, fmt.Sprintf("mails for „%s“ (%s) go to its folder „%s“", p.Name(), p.Keys[0], zielNamen(folders).name(path)))
		}
		if entwurf { // the account gets them when the draft is taken over
			err := s.entwurf.box.Choose(vorher, accounts.FolderChoice{FolderPaths: k.Sorter.FolderPaths, NewFolders: k.Sorter.NewFolders})
			if err == nil && len(gewaehlt) > 0 {
				err = s.entwurf.box.Note(fmt.Sprintf("in the account %s %s", name, strings.Join(gewaehlt, "; ")))
			}
			if err != nil {
				regelFehler(w, err)
				return
			}
			s.entwurfMerken("hand", "")
		} else {
			if k, err = s.ordnerSpeichern(k); err != nil {
				kontoFehler(w, err)
				return
			}
			s.ordnerGesehen(k, l.list, folders)
			s.vorschauenNachOrdner(k, folders)
		}
		out, err := s.kontoOrdnerAus(src, k, list)
		if err != nil {
			sendJSON(w, 500, apiError{Error: fehlertext(err)})
			return
		}
		sendJSON(w, 200, out)
	})
}

// mitOrdner: the settings with this folder for the target. Where the rules give the same one anyway, nothing needs to be written down.
func mitOrdner(z accounts.Sorter, list []sorter.FolderInfo, folders rules.Folders, p rules.Place, path string, neu bool) accounts.Sorter {
	z.FolderPaths = ohnePlatz(z.FolderPaths, p)
	vorgabe, da := sorter.Default(list, p.Folder)
	anders := slices.ContainsFunc(sorter.Suggest(list, folders, sorter.Conf{FolderPaths: z.FolderPaths, NewFolders: z.NewFolders}),
		func(c sorter.Choice) bool { return slices.Contains(p.Keys, c.Key) })
	mehrere := !da && !neu
	if path == vorgabe && !anders && !mehrere {
		return z
	}
	return ordnerEintragen(z, p, path, neu)
}

// ohnePlatz: the chosen folders without the one of this target.
func ohnePlatz(paths *jsonx.Object, p rules.Place) *jsonx.Object {
	out := jsonx.NewObject()
	for _, key := range paths.Keys() {
		if !slices.Contains(p.Keys, key) {
			v, _ := paths.Get(key)
			out.Set(key, v)
		}
	}
	return out
}

// ordnerEintragen writes the folder down for the target. neu: the server does not have it.
func ordnerEintragen(z accounts.Sorter, p rules.Place, path string, neu bool) accounts.Sorter {
	z.FolderPaths = ohnePlatz(z.FolderPaths, p)
	for _, key := range p.Keys {
		z.FolderPaths.Set(key, path)
	}
	if neu && !slices.Contains(z.NewFolders, path) {
		z.NewFolders = append(slices.Clip(z.NewFolders), path)
	}
	return z
}

// ordnerSpeichern writes the folders of the account down, without new ones nothing leads to any more.
func (s *server) ordnerSpeichern(k accounts.Account) (accounts.Account, error) {
	neu := slices.DeleteFunc(slices.Clone(k.Sorter.NewFolders), func(path string) bool {
		return !slices.ContainsFunc(k.Sorter.FolderPaths.Keys(), func(key string) bool { return k.Sorter.FolderPaths.Str(key) == path })
	})
	return s.Accounts.Update(k.Name, accounts.Patch{Sorter: &accounts.SorterPatch{FolderPaths: k.Sorter.FolderPaths, NewFolders: &neu}})
}

// vorschauenNachOrdner: previews still name the folders of before. The count of the assistant is corrected, so that a choice there
// needs no new one; all others have to be made again.
func (s *server) vorschauenNachOrdner(k accounts.Account, folders rules.Folders) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, d := range s.dryRuns {
		if d.setup != nil && d.account == k.Name {
			if neu := d.umgelenkt(folders, sorter.ConfOf(k)); neu != nil {
				s.dryRuns[id] = neu
				continue
			}
		} else if !slices.Contains(d.names, k.Name) {
			continue
		}
		delete(s.dryRuns, id)
	}
}

// umgelenkt: the count of the assistant with other folders for the same mails; nil if it has to be made again. The dry run itself
// never changes once it is stored, somebody may be reading it.
func (d *dryRun) umgelenkt(folders rules.Folders, conf sorter.Conf) *dryRun {
	alt := d.plans[d.account]
	if len(alt.Gone) > 0 {
		return nil // nobody counted where those would go
	}
	places, err := plaetze(d.setup.list, folders, conf)
	if err != nil {
		return nil
	}
	x, p := *d.setup, *alt
	x.places, p.ToCreate, p.Sources = places, []string{}, slices.Clone(alt.Sources)
	for i, src := range p.Sources {
		src.Items = slices.Clone(src.Items)
		for j := range src.Items {
			it := &src.Items[j]
			at := places[x.folderOf[it.RuleID]]
			if at.dest == "" || at.weg {
				return nil
			}
			it.Dest = at.dest
			if at.neu && !slices.Contains(p.ToCreate, at.dest) {
				p.ToCreate = append(p.ToCreate, at.dest)
			}
		}
		p.Sources[i] = src
	}
	out := *d
	out.setup, out.plans = &x, map[string]*sorter.Plan{d.account: &p}
	return &out
}

// plaetze: where every target is on the account.
func plaetze(list []sorter.FolderInfo, folders rules.Folders, conf sorter.Conf) (map[string]platz, error) {
	r, err := sorter.ResolveFolders(list, folders, conf)
	if err != nil {
		return nil, err
	}
	out := map[string]platz{}
	for key, dest := range r.Resolved {
		out[key] = platz{dest: dest}
	}
	for key, dest := range r.Missing {
		out[key] = platz{dest: dest, neu: true}
	}
	for key, dest := range r.Gone {
		out[key] = platz{dest: dest, weg: true}
	}
	return out, nil
}

// ordnerWieVorher gives a further account of the assistant the folder names of the one before, once: a folder of that name is used if there
// is one, otherwise it is a new one. Where the name does not work on this account, it gets a suggestion like the first one.
func (s *server) ordnerWieVorher(name string, list []sorter.FolderInfo, folders rules.Folders) error {
	z := s.setupLesen()
	if z.Account != name || z.Named {
		return nil
	}
	konten, err := s.Accounts.List()
	if err != nil {
		return err
	}
	if vor, ok := z.vorbild(konten); ok {
		k, err := s.Accounts.Get(name)
		if err != nil {
			return err
		}
		eigene := zielNamen(folders).eigeneOrdner(vor)
		for range 2 { // whether a name has to be written down depends on the folder above it, which may come later
			for _, p := range folders.Places() {
				if path, neu, err := sorter.NewFolder(list, cmp.Or(eigene[p.Keys[0]], p.Name())); err == nil {
					k.Sorter = mitOrdner(k.Sorter, list, folders, p, path, neu)
				}
			}
		}
		if _, err := s.ordnerSpeichern(k); err != nil {
			return err
		}
	}
	return s.setupAendern(func(z *setupState) { z.Named = true })
}

// ordnerVorschlagen gives a new account the folders that fit (sorter.Suggest). The page shows them before anything moves.
func (s *server) ordnerVorschlagen(name string, list []sorter.FolderInfo, folders rules.Folders) (sorter.Conf, error) {
	k, err := s.Accounts.Get(name)
	if err != nil {
		return sorter.Conf{}, err
	}
	choices := sorter.Suggest(list, folders, sorter.ConfOf(k))
	if len(choices) == 0 {
		return sorter.ConfOf(k), nil
	}
	for _, c := range choices {
		k.Sorter.FolderPaths.Set(c.Key, c.Path)
		if c.New && !slices.Contains(k.Sorter.NewFolders, c.Path) {
			k.Sorter.NewFolders = append(k.Sorter.NewFolders, c.Path)
		}
	}
	k, err = s.ordnerSpeichern(k)
	return sorter.ConfOf(k), err
}

// ordnerFuerEntwurf does for the draft what these two do by hand: in the setup with the AI an account gets the folders it has already, and for the rest the
// names of the accounts before it. Those are side by side on one page, so a folder of its own goes first here. Each target is looked at once: what the
// user chooses instead stays. It returns the draft with it.
func (s *server) ordnerFuerEntwurf(d *ruledraft.Draft, k accounts.Account, davor []accounts.Account, list []sorter.FolderInfo, folders rules.Folders) (*ruledraft.Draft, error) {
	neu, offen := d.With(k), map[string]bool{}
	for _, f := range folders {
		if !slices.Contains(d.Suggested[k.Name], f.Key) {
			offen[f.Key] = true
		}
	}
	if len(offen) == 0 {
		return d, nil
	}
	nimm := func(key, path string, isNew bool) {
		if !offen[key] || neu.Sorter.FolderPaths.Str(key) != "" {
			return
		}
		neu.Sorter.FolderPaths.Set(key, path)
		if isNew && !slices.Contains(neu.Sorter.NewFolders, path) {
			neu.Sorter.NewFolders = append(neu.Sorter.NewFolders, path)
		}
	}
	for _, c := range sorter.Suggest(list, folders, sorter.ConfOf(neu)) {
		nimm(c.Key, c.Path, c.New)
	}
	ziele := zielNamen(folders)
	for _, p := range folders.Places() {
		if _, state := zielOrt(list, p.Folder, sorter.ConfOf(neu)); state != platzNeu {
			continue
		}
		for _, v := range davor {
			name := ziele.eigeneOrdner(d.With(v))[p.Keys[0]]
			if name == "" {
				continue
			}
			if path, isNew, err := sorter.NewFolder(list, name); err == nil { // otherwise the name does not work here
				for _, key := range p.Keys {
					nimm(key, path, isNew)
				}
			}
			break
		}
	}
	if err := s.entwurf.box.Suggest(k, accounts.FolderChoice{FolderPaths: neu.Sorter.FolderPaths, NewFolders: neu.Sorter.NewFolders}, slices.Sorted(maps.Keys(offen))); err != nil {
		return nil, err
	}
	d, err := s.entwurf.box.Open()
	if err == nil && d == nil {
		err = ruledraft.ErrNone
	}
	return d, err
}

// --- Folders that are gone: folders-gone.json, account -> paths

type fehlendZustand struct{ mu sync.Mutex }

func (s *server) fehlendLaden() map[string][]string {
	out := map[string][]string{}
	if b, err := os.ReadFile(s.FehlendFile); err == nil {
		json.Unmarshal(b, &out)
	}
	return out
}

// ordnerFehlen: the chosen folders of the account that were not on the server when it was last asked.
func (s *server) ordnerFehlen(k accounts.Account) []string {
	if s.FehlendFile == "" {
		return nil
	}
	s.fehlend.mu.Lock()
	defer s.fehlend.mu.Unlock()
	return slices.DeleteFunc(s.fehlendLaden()[k.Name], func(path string) bool { // chosen anew since
		return !slices.ContainsFunc(k.Sorter.FolderPaths.Keys(), func(key string) bool { return k.Sorter.FolderPaths.Str(key) == path })
	})
}

// fehlendMerken: these folders of the account are gone (none: all are there). If that cannot be written down, the next look will tell.
func (s *server) fehlendMerken(name string, paths []string) {
	if s.FehlendFile == "" {
		return
	}
	s.fehlend.mu.Lock()
	defer s.fehlend.mu.Unlock()
	z := s.fehlendLaden()
	if slices.Equal(z[name], paths) {
		return
	}
	if z[name] = paths; len(paths) == 0 {
		delete(z, name)
	}
	b, err := json.MarshalIndent(z, "", "  ")
	if err != nil {
		return
	}
	os.MkdirAll(filepath.Dir(s.FehlendFile), 0o755)
	tmp := s.FehlendFile + ".tmp"
	if os.WriteFile(tmp, append(b, '\n'), 0o644) == nil {
		os.Rename(tmp, s.FehlendFile)
	}
}

// ordnerGesehen notes which chosen folders of the account are gone, and its folders for the tree (ordnerbaum.go).
func (s *server) ordnerGesehen(k accounts.Account, list []sorter.FolderInfo, folders rules.Folders) {
	var weg []string
	conf := sorter.ConfOf(k)
	for _, f := range folders { // one by one: a name that is there several times must not hide the rest
		if r, err := sorter.ResolveFolders(list, rules.Folders{f}, conf); err == nil && r.Gone[f.Key] != "" && !slices.Contains(weg, r.Gone[f.Key]) {
			weg = append(weg, r.Gone[f.Key])
		}
	}
	s.fehlendMerken(k.Name, weg)
	s.ordnerMerken(k.Name, list)
}

// ordnerAbgleichen: what the list of the server says about the folders of the account is written down.
func (s *server) ordnerAbgleichen(k accounts.Account, list []sorter.FolderInfo) (accounts.Account, error) {
	folders, err := s.Rules().Folders()
	if err != nil {
		return k, err
	}
	s.ordnerGesehen(k, list, folders)
	var da []string
	for _, f := range list {
		if !f.NoMails {
			da = append(da, f.Path)
		}
	}
	if err := s.Accounts.FoldersExist(k.Name, da); err != nil {
		return k, err
	}
	return s.Accounts.Get(k.Name)
}

// ordnerNachPlan does the same after a dry run, which knows only the targets of its rules.
func (s *server) ordnerNachPlan(name string, p *sorter.Plan) error {
	s.fehlendMerken(name, p.GoneFolders)
	s.ordnerMerken(name, p.Folders)
	return s.Accounts.FoldersExist(name, p.Found)
}

// ordnerNachVerschieben: a single move created its folder, or found that it is gone.
func (s *server) ordnerNachVerschieben(name string, k *sorter.Correction, err error) {
	var weg *sorter.GoneTargetError
	if errors.As(err, &weg) {
		if konto, err := s.Accounts.Get(name); err == nil {
			if paths := s.ordnerFehlen(konto); !slices.Contains(paths, weg.Path) {
				s.fehlendMerken(name, append(paths, weg.Path))
			}
		}
		return
	}
	if k != nil {
		s.Accounts.FoldersExist(name, []string{k.Dest})
	}
}

// --- What the folders of an account are called

// eigeneOrdner: the names of the folders chosen for the account, by key of the target.
func (z zielNamen) eigeneOrdner(k accounts.Account) map[string]string {
	out := map[string]string{}
	for _, f := range z {
		if path := k.Sorter.FolderPaths.Str(f.Key); path != "" {
			out[f.Key] = z.name(path)
		}
	}
	return out
}

// ordnerName: how the target of a rule is called on this account. Without an account, or a folder of its own, as in the rules.
func (s *server) ordnerName(account string) func(r *rules.Rule) string {
	var eigene map[string]string
	if k, err := s.Accounts.Get(account); account != "" && err == nil {
		eigene = s.zielNamen().eigeneOrdner(k)
	}
	return func(r *rules.Rule) string {
		if n := eigene[r.Folder]; n != "" {
			return n
		}
		return r.FolderName()
	}
}

// regelAnsicht: rules.View with the folders of the account, that of the rule itself where it applies to one only.
func (s *server) regelAnsicht(rs []*rules.Rule, account string) []rules.RuleView {
	out := rules.View(rs)
	name := map[string]func(*rules.Rule) string{}
	for i, r := range rs {
		k := account
		if k == "" {
			k = r.Account
		}
		if name[k] == nil {
			name[k] = s.ordnerName(k)
		}
		out[i].FolderPath = name[k](r)
	}
	return out
}

// ordnerPfade: the chosen folders by account, for re-sorting the backup.
func ordnerPfade(konten []accounts.Account) map[string]*jsonx.Object {
	out := map[string]*jsonx.Object{}
	for _, k := range konten {
		out[k.Name] = k.Sorter.FolderPaths
	}
	return out
}
