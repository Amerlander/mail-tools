package backup

import (
	"os"
	"path/filepath"
	"slices"

	"mail-tools/internal/lang"
)

// Repair puts the intact version of a mail from the second copy back into the backup, once the owner confirmed it.
//
// Two steps, because the second copy may hang on a slow or dead network drive: PrepareRepair only reads it, while
// everything else goes on; Apply writes to the backup and takes a moment.
type Repair struct {
	u                      *Upkeep
	dataDir, account, path string
	files                  map[string][]byte // as in the second copy, only those with their recorded checksum
}

const notListed = "Diese Mail steht nicht mehr in der Liste."

// PrepareRepair reads the files of a mail on the list from the second copy. It writes nothing.
func (u *Upkeep) PrepareRepair(account, p string) (*Repair, error) {
	dd, err := u.c.DataDir()
	if err != nil {
		return nil, err
	}
	if _, err := AccountRoot(dd.Path, account); err != nil {
		return nil, &StatusError{400, err.Error()}
	}
	if !slices.ContainsFunc(readCheck(dd.Path, account).Findings, func(f Finding) bool { return f.Path == p }) {
		return nil, &StatusError{400, notListed}
	}
	states, err := LoadStates(StatesFileFor(dd.Path, account))
	if err != nil {
		return nil, err
	}
	m, ok := states.Get(p)
	if !ok {
		return nil, &StatusError{409, lang.T("Von dieser Mail ist nicht vermerkt, wie sie beim Sichern aussah. Es wurde nichts geändert.")}
	}
	dir := u.copySettings().Dir
	if dir == "" {
		return nil, &StatusError{409, lang.T("Es ist keine zweite Kopie eingerichtet.")}
	}
	if _, err := readMark(dir); err != nil {
		return nil, &StatusError{409, err.Error() + lang.T(" Im Backup wurde nichts geändert.")}
	}
	target, err := LoadStates(StatesFileFor(dir, account))
	if err != nil {
		return nil, &StatusError{409, lang.T("Die zweite Kopie lässt sich nicht lesen: ") + systemText(err)}
	}
	r := &Repair{u: u, dataDir: dd.Path, account: account, path: p, files: map[string][]byte{}}
	if folder := copyFolders(target, filepath.Join(dir, account))(m); folder != "" {
		for _, want := range m.Files {
			if b, is, err := readState(folder, want.Name); err == nil && is.Size == want.Size && is.Sum == want.Sum {
				r.files[want.Name] = b
			}
		}
	}
	return r, nil
}

// Apply replaces the files that are not as recorded and takes the mail off the list. Files that are fine stay as they
// are. The damaged version goes only once every intact file is completely on the drive beside it.
func (r *Repair) Apply() error {
	r.u.Pause()
	defer r.u.Resume()
	root, err := AccountRoot(r.dataDir, r.account)
	if err != nil {
		return &StatusError{400, err.Error()}
	}
	c := readCheck(r.dataDir, r.account)
	i := slices.IndexFunc(c.Findings, func(f Finding) bool { return f.Path == r.path })
	states, err := LoadStates(StatesFileFor(r.dataDir, r.account)) // anew: things may have changed since PrepareRepair
	if err != nil {
		return err
	}
	m, ok := states.Get(r.path)
	folder := SafeJoin(root, r.path)
	if i < 0 || !ok || folder == "" {
		return &StatusError{400, notListed}
	}
	_, bad := verify(folder, m)
	if err := r.replace(folder, m, bad); err != nil {
		return err
	}
	if kind, _ := verify(folder, m); kind != "" {
		return &StatusError{500, lang.T("Die Mail ist nach dem Zurückholen noch nicht wie gesichert. Ist das Laufwerk des Backups in Ordnung?")}
	}
	c.Findings = slices.Delete(c.Findings, i, i+1)
	return writeJSON(CheckFileFor(r.dataDir, r.account), c)
}

func (r *Repair) replace(folder string, m MailState, names []string) error {
	type pair struct{ tmp, file string }
	var ready []pair
	defer func() { // those not renamed because something failed
		for _, p := range ready {
			os.Remove(p.tmp)
		}
	}()
	for _, name := range names { // all of them before anything is written
		want, _ := m.file(name)
		b, ok := r.files[name]
		if !ok || int64(len(b)) != want.Size || checksum(b) != want.Sum || SafeJoin(folder, name) == "" {
			return &StatusError{409, lang.T("In der zweiten Kopie liegt keine unversehrte Fassung dieser Mail mehr. Im Backup wurde nichts geändert.")}
		}
	}
	for _, name := range names {
		want, _ := m.file(name)
		p := pair{file: SafeJoin(folder, name)}
		p.tmp = p.file + ".mt-tmp"
		ready = append(ready, p)
		err := os.MkdirAll(filepath.Dir(p.file), 0o755)
		if err == nil {
			err = writeSynced(p.tmp, r.files[name])
		}
		if err != nil {
			return &StatusError{500, lang.T("Schreiben ins Backup gescheitert, die Mail ist noch wie zuvor: ") + systemText(err)}
		}
		setMod(p.tmp, want.Mod)
		if is, err := sumState(folder, name+".mt-tmp"); err != nil || is.Size != want.Size || is.Sum != want.Sum {
			return &StatusError{500, lang.T("Das Laufwerk des Backups hat die Datei nicht richtig gespeichert. Die Mail ist noch wie zuvor.")}
		}
	}
	for len(ready) > 0 {
		if err := os.Rename(ready[0].tmp, ready[0].file); err != nil {
			return &StatusError{500, lang.T("Die beschädigte Datei lässt sich nicht ersetzen. Ist sie in einem anderen Programm geöffnet? ") + systemText(err)}
		}
		ready = ready[1:]
	}
	return nil
}
