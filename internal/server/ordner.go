package server

import (
	"net/http"
	"strings"
)

// --- API: colour and icon of the target folders (folders.json of the rules). The interface looks up every folder it
// names, so a folder looks the same on every page and for every account, also where an account keeps it under a path of
// its own. Several keys of the rules may lead to one folder; it is listed once, with all of them.

type ordnerBild struct {
	Keys  []string `json:"keys"` // any of them names the folder; a rule made here gets the first
	Name  string   `json:"name"` // „6 Benachrichtigungen / Community“
	Icon  string   `json:"icon"`
	Color string   `json:"color"`
}

// mailArt: a kind of mail an own rule can name.
type mailArt struct {
	Key  string `json:"key"`
	Name string `json:"name"` // „eine Rechnung“
}

type ordnerAusgabe struct {
	Kinds   []mailArt                    `json:"kinds"` // beside the folders, what else the rules bring for the dialog of an own rule
	Folders []ordnerBild                 `json:"folders"`
	Paths   map[string]map[string]string `json:"paths"` // account -> path on its server -> key, only where it differs
	Own     map[string]map[string]string `json:"own"`   // account -> key -> name of the folder chosen there (kontoordner.go)
}

func (o *ordnerAusgabe) setPath(account, path, key string) {
	if o.Paths[account] == nil {
		o.Paths[account] = map[string]string{}
	}
	if o.Paths[account][path] == "" { // several targets may lead to one folder: it looks like the first
		o.Paths[account][path] = key
	}
}

func (s *server) ordner(w http.ResponseWriter, r *http.Request) {
	out := ordnerAusgabe{Kinds: []mailArt{}, Folders: []ordnerBild{}, Paths: map[string]map[string]string{},
		Own: map[string]map[string]string{}}
	src := s.Rules()
	folders, err := src.Folders()
	if err != nil {
		sendJSON(w, 500, apiError{Error: fehlertext(err)})
		return
	}
	kinds, _ := src.Kinds() // a broken file is reported where rules are shown; the folders look right all the same
	for _, k := range kinds {
		out.Kinds = append(out.Kinds, mailArt{k.Key, k.Name})
	}
	for _, p := range folders.Places() {
		out.Folders = append(out.Folders, ordnerBild{p.Keys, p.Name(), p.Icon, p.Color})
	}
	konten, err := s.Accounts.List()
	if err != nil {
		sendJSON(w, 500, apiError{Error: fehlertext(err)})
		return
	}
	for _, k := range konten {
		if own := zielNamen(folders).eigeneOrdner(k); len(own) > 0 {
			out.Own[k.Name] = own
		}
		for _, f := range folders { // where the first path is the provider's own spam folder
			if f.NotJunk != nil {
				out.setPath(k.Name, strings.Join(f.NotJunk, "/"), f.Key)
			}
		}
		for _, key := range k.Sorter.FolderPaths.Keys() {
			path := k.Sorter.FolderPaths.Str(key)
			if _, ok := folders.Get(key); path == "" || !ok {
				continue
			}
			out.setPath(k.Name, path, key)
		}
	}
	sendJSON(w, 200, out)
}
