package server

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"mail-tools/internal/accounts"
	"mail-tools/internal/backup"
	"mail-tools/internal/search"
	"mail-tools/internal/sorter"
)

// --- API: one tree of folders for all accounts that sort, to choose what to sort again (neusortieren.go, ordnerbaum.js). Folders of the same
// name are one row, also where they only mean the same („Sent“, „Gesendet“). The tree is there at once: it is made of what the servers
// listed when they were last asked, which every look at a mailbox notes in account-folders.json in the data folder. Of an account sorted only in the
// backup it has the folders there.

type ordnerMerker struct{ mu sync.Mutex }

// gemerkteOrdner: the folders of an account as its server listed them.
type gemerkteOrdner struct {
	At      string            `json:"at"`
	Folders []gemerkterOrdner `json:"folders"`
}

type gemerkterOrdner struct {
	Path       string `json:"path"`
	Delimiter  string `json:"delimiter,omitempty"`
	SpecialUse string `json:"specialUse,omitempty"`
	NoMails    bool   `json:"noMails,omitempty"`
}

// ordnerListenLaden: an unreadable file is none, the next look at the servers writes it anew. Call under s.gemerkt.mu.
func (s *server) ordnerListenLaden() map[string]gemerkteOrdner {
	out := map[string]gemerkteOrdner{}
	if b, err := os.ReadFile(s.OrdnerFile); err == nil {
		json.Unmarshal(b, &out)
	}
	return out
}

// ordnerMerken: these are the folders of the account by now. If that cannot be written down, the tree stays as it was.
func (s *server) ordnerMerken(name string, list []sorter.FolderInfo) {
	if s.OrdnerFile == "" || len(list) == 0 {
		return
	}
	s.gemerkt.mu.Lock()
	defer s.gemerkt.mu.Unlock()
	z := s.ordnerListenLaden()
	neu := gemerkteOrdner{At: isoNow()}
	for _, f := range list {
		neu.Folders = append(neu.Folders, gemerkterOrdner{f.Path, f.Delimiter, f.SpecialUse, f.NoMails})
	}
	if alt, ok := z[name]; ok && slices.Equal(alt.Folders, neu.Folders) {
		return
	}
	z[name] = neu
	b, err := json.MarshalIndent(z, "", "  ")
	if err != nil {
		return
	}
	os.MkdirAll(filepath.Dir(s.OrdnerFile), 0o755)
	tmp := s.OrdnerFile + ".tmp"
	if os.WriteFile(tmp, append(b, '\n'), 0o644) == nil {
		os.Rename(tmp, s.OrdnerFile)
	}
}

// ordnerAngelegt: a run has created these folders.
func (s *server) ordnerAngelegt(name, delimiter string, paths []string) {
	if len(paths) == 0 {
		return
	}
	s.gemerkt.mu.Lock()
	list := s.ordnerListenLaden()[name].liste()
	s.gemerkt.mu.Unlock()
	if len(list) == 0 {
		return
	}
	for _, p := range paths {
		if !slices.ContainsFunc(list, func(f sorter.FolderInfo) bool { return f.Path == p }) {
			list = append(list, sorter.FolderInfo{Path: p, Delimiter: delimiter})
		}
	}
	s.ordnerMerken(name, list)
}

func (g gemerkteOrdner) liste() []sorter.FolderInfo {
	var out []sorter.FolderInfo
	for _, f := range g.Folders {
		out = append(out, sorter.FolderInfo{Path: f.Path, Delimiter: f.Delimiter, SpecialUse: f.SpecialUse, NoMails: f.NoMails})
	}
	return out
}

type ordnerBaum struct {
	Accounts []baumKonto  `json:"accounts"`
	Folders  []baumOrdner `json:"folders"`
}

type baumKonto struct {
	Account string `json:"account"`
	At      string `json:"at,omitempty"` // when its folders changed last; empty: nobody has asked its server yet, only the inbox is known
}

// baumOrdner is one row. Key and Label have a segment for each level („posteingang/projekte“, „Posteingang/Projekte“).
type baumOrdner struct {
	Key      string        `json:"key"`
	Label    string        `json:"label"`
	Purpose  string        `json:"purpose,omitempty"` // posteingang, spam, papierkorb: also what lies below the last two
	Accounts []baumPlaetze `json:"accounts"`
}

type baumPlaetze struct {
	Account string   `json:"account"`
	Paths   []string `json:"paths"`             // on its server; several where two of its folders mean the same
	Sorted  bool     `json:"sorted,omitempty"`  // a run has put mails there; not said of spam
	Default bool     `json:"default,omitempty"` // the default folder of the account, which an ordinary run sorts
}

// baumPfad: the levels of a folder in the tree. The folder the server marks as spam or trash is called that, whatever it is named and
// wherever it lies („[Gmail]/Spam“).
func baumPfad(list []sorter.FolderInfo, l sorter.Layout, f sorter.FolderInfo) string {
	levels := l.Levels(f.Path)
	for _, x := range list {
		name := map[string]string{`\junk`: "Spam", `\trash`: "Papierkorb"}[strings.ToLower(x.SpecialUse)]
		if name == "" {
			continue
		}
		if x.Path == f.Path {
			levels = []string{name}
		} else if below, ok := strings.CutPrefix(f.Path, x.Path+x.Delimiter); ok && x.Delimiter != "" {
			levels = append([]string{name}, strings.Split(below, x.Delimiter)...)
		}
	}
	for i := range levels {
		levels[i] = strings.ReplaceAll(levels[i], "/", "-") // separates the levels here
	}
	return strings.Join(levels, "/")
}

// backupOrdner: the folders of an account sorted in the backup, as if the backup were a server; standard: which of them is the default folder.
func (s *server) backupOrdner(ctx context.Context, k accounts.Account) (list []sorter.FolderInfo, sorted []string, standard string, err error) {
	dataDir, err := s.dataDir()
	if err != nil {
		return nil, nil, "", err
	}
	folders, err := backup.SortFolders(ctx, dataDir, s.StateDir, k.Name, backup.StandardFolder(k))
	for _, f := range folders {
		i := sorter.FolderInfo{Path: f.Path, Delimiter: "/"}
		switch {
		case f.Spam:
			i.SpecialUse = `\Junk`
		case f.Trash:
			i.SpecialUse = `\Trash`
		}
		list = append(list, i)
		if f.Sorted {
			sorted = append(sorted, f.Path)
		}
		if f.Default {
			standard = f.Path
		}
	}
	return list, sorted, standard, err
}

// ordnerBaumGet: GET /api/sorter/ordner. Asks no server.
func (s *server) ordnerBaumGet(w http.ResponseWriter, r *http.Request) {
	konten, err := s.nochmalKonten()
	if err != nil {
		sendJSON(w, 500, apiError{Error: fehlertext(err)})
		return
	}
	s.gemerkt.mu.Lock()
	gemerkt := s.ordnerListenLaden()
	s.gemerkt.mu.Unlock()
	out := ordnerBaum{Accounts: []baumKonto{}, Folders: []baumOrdner{}}
	var groups []search.Group
	rows := map[string]*baumOrdner{}
	for _, k := range konten {
		name := k.Name
		standard := standardOrdner(sorter.ConfOf(k).Sources)
		g := gemerkt[name]
		list := g.liste()
		var sorted []string
		if k.FilesBackup() {
			if list, sorted, standard, err = s.backupOrdner(r.Context(), k); err != nil {
				sendJSON(w, 500, apiError{Error: fehlertext(err)})
				return
			}
			g.At = isoNow()
		} else {
			origins, err := sorter.ReadOrigins(s.StateDir, name)
			if err != nil {
				sendJSON(w, 500, apiError{Error: fehlertext(err)})
				return
			}
			sorted = sorter.SortedFolders(list, origins)
		}
		if len(list) == 0 {
			list = []sorter.FolderInfo{{Path: "INBOX", Delimiter: "/"}}
			if !istPosteingang(standard) {
				list = append(list, sorter.FolderInfo{Path: standard, Delimiter: "/"})
			}
		}
		out.Accounts = append(out.Accounts, baumKonto{name, g.At})
		layout := sorter.LayoutOf(list)
		for _, f := range sorter.Sortable(list) {
			path := baumPfad(list, layout, f)
			key := search.FolderKey(path)
			groups = append(groups, search.Group{Account: name, Folder: path, N: 1})
			x := rows[key]
			if x == nil {
				x = &baumOrdner{Key: key}
				rows[key] = x
			}
			spam := sorter.IsSpam(list, f.Path)
			switch {
			case strings.EqualFold(f.Path, "INBOX"):
				x.Purpose = "posteingang"
			case spam:
				x.Purpose = "spam"
			case sorter.IsTrash(list, f.Path):
				x.Purpose = "papierkorb"
			}
			i := slices.IndexFunc(x.Accounts, func(a baumPlaetze) bool { return a.Account == name })
			if i < 0 {
				i = len(x.Accounts)
				x.Accounts = append(x.Accounts, baumPlaetze{Account: name})
			}
			a := &x.Accounts[i]
			a.Paths = append(a.Paths, f.Path)
			a.Default = a.Default || strings.EqualFold(f.Path, standard)
			a.Sorted = a.Sorted || !spam && slices.Contains(sorted, f.Path)
		}
	}
	for _, m := range search.MergeFolders(groups) {
		x := rows[m.Key]
		x.Label = m.Label
		out.Folders = append(out.Folders, *x)
	}
	sendJSON(w, 200, out)
}
