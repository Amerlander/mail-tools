package backup

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"

	"github.com/emersion/go-imap/v2"

	"mail-tools/internal/jsonx"
	"mail-tools/internal/lang"
	"mail-tools/internal/sorter"
)

// Bringing folders together that are in the backup twice, because earlier versions of Mail-Tools wrote the same path in two ways
// (folders.go). A backup run does it before it fetches: only then the folders of the server are known. Mail by mail, written down like
// re-sorting, so that index, search, file check and second copy follow. The line in the sortlog has {"joined": true}: this is no run of
// anybody, it is in no list and cannot be undone, the next backup would do it again.
//
// Nothing is deleted or overwritten. A mail that is in both folders stays there twice, one that is only in the second copy keeps its folder
// there, and one that cannot be moved (its file is open in another program) waits for the next run.

type joining struct {
	dataDir, account, root string
	stateDir               string // of the sorter, with the log of the moves ("": none)
	index                  *Index
	states                 *StateLog // nil: the files are not recorded yet
	cold                   map[string]MailState
	log                    Logf

	runID    string
	names    folderNames
	sm       *Sortmap
	sortlog  *anhaenger // nil: nothing moved yet
	sortmap  *anhaenger
	emptied  []string // absolute
	moved    int
	unmoved  int
	coldLeft int
}

// run learns the names of the folders from the list of the server and brings together what belongs together. An error leaves the backup as
// usable as before, so the run goes on without.
func (j *joining) run(ctx context.Context, list []*imap.ListData) error {
	known, err := readFolders(j.dataDir, j.account)
	if err != nil {
		return err
	}
	mailboxes := make([]string, len(list))
	for i, l := range list {
		mailboxes[i] = l.Mailbox
	}
	if j.stateDir != "" {
		logged, err := sorter.LoggedFolders(j.stateDir, j.account)
		if err != nil {
			return err
		}
		mailboxes = append(mailboxes, logged...)
	}
	j.names = known.learn(layoutOf(list), mailboxes)
	j.names.mark(list)
	if !j.names.equal(known) {
		if err := writeJSON(FoldersFileFor(j.dataDir, j.account), j.names); err != nil {
			return err
		}
	}
	j.runID = isoNow()
	if j.sm, err = ReadSortmap(j.dataDir, j.account); err != nil {
		return err
	}
	defer func() {
		if j.sortlog != nil {
			j.sortlog.close()
			j.sortmap.close()
		}
	}()
	if err := j.catchUp(); err != nil {
		return err
	}
	for _, old := range slices.Sorted(maps.Keys(j.names.Former)) {
		if err := j.folder(ctx, old, j.names.Former[old]); err != nil {
			return err
		}
	}
	leereOrdnerEntfernen(j.root, j.emptied, []string{"INBOX"})
	if j.unmoved > 0 {
		j.log.log(mailsLie(j.unmoved) + lang.T(" noch im früheren Ordner: Verschieben ging nicht, zum Beispiel weil eine Datei geöffnet ist. Die nächste Sicherung versucht es noch einmal."))
	}
	if j.moved > 0 && j.coldLeft > 0 {
		j.log.log(mailsLie(j.coldLeft) + lang.T(" nur in der zweiten Kopie, dort weiter im früheren Ordner."))
	}
	return nil
}

// catchUp writes down what a crash kept from being written down: the mail is in the present folder already, but the index looks for it in the
// former one, and the mail would be saved once more.
func (j *joining) catchUp() error {
	for _, key := range j.index.Keys() {
		e, _ := j.index.Get(key)
		at := path.Dir(e.Path)
		to := j.names.now(at)
		if to == at || j.index.IsPresent(e) {
			continue
		}
		for n, name := 2, path.Base(e.Path); exists(filepath.Join(SafeJoin(j.root, to), name)); n++ {
			if FolderHoldsKey(filepath.Join(SafeJoin(j.root, to), name), key) {
				if err := j.write(key, e.Path, to+"/"+name); err != nil {
					return err
				}
				break
			}
			name = fmt.Sprintf("%s %d", path.Base(e.Path), n)
		}
	}
	return nil
}

func (j *joining) folder(ctx context.Context, old, to string) error {
	for _, m := range j.cold {
		if pfadGleich(path.Dir(m.Path), old) {
			j.coldLeft++
		}
	}
	dir, target := within(j.root, old), SafeJoin(j.root, to)
	if dir == "" || target == "" {
		return nil
	}
	was, err := os.Stat(dir)
	if err != nil || !was.IsDir() {
		return nil // there never was one under this name, or not any more
	}
	if is, err := os.Stat(target); err == nil && os.SameFile(was, is) {
		return nil // the system does not tell the two names apart („Alt.“ and „Alt“ on Windows)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	moved := 0
	for _, e := range entries {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !e.IsDir() {
			continue
		}
		from := filepath.Join(dir, e.Name())
		eml, md, ok := mailDateien(from)
		if !ok || eml == "" && !md {
			continue // a folder below, which has a name of its own
		}
		rel, key := old+"/"+e.Name(), ""
		if _, ok := j.cold[pfadSchluessel(rel)]; ok {
			continue // on its way to the second copy or back
		}
		if eml != "" {
			if key, err = KeyForEmlFile(filepath.Join(from, eml)); err != nil {
				j.unmoved++
				continue
			}
		}
		_, toRel, _, err := verschiebe(j.root, from, to, e.Name(), j.cold)
		if err != nil {
			j.unmoved++
			continue
		}
		if err := j.write(key, rel, toRel); err != nil {
			return err
		}
		moved++
	}
	if moved == 0 && len(entries) > 0 {
		return nil
	}
	j.emptied = append(j.emptied, dir)
	if moved > 0 {
		j.moved += moved
		j.log.log(lang.T("Ein Ordner, ein Pfad: %s jetzt in „%s“ statt in „%s“.", mailsLie(moved), to, old))
	}
	return nil
}

// write: the mail with this key ("": very old, without an .eml) went from one folder to the other.
func (j *joining) write(key, from, to string) (err error) {
	if j.sortlog == nil {
		if j.sortlog, err = oeffneAnhaenger(SortlogFileFor(j.dataDir, j.account)); err != nil {
			return err
		}
		if j.sortmap, err = oeffneAnhaenger(SortmapFileFor(j.dataDir, j.account)); err != nil {
			j.sortlog.close()
			j.sortlog = nil
			return err
		}
	}
	// The index first: it alone decides whether the mail is saved once more
	if key != "" {
		_, err = j.index.Moved(key, filepath.Join(j.root, filepath.FromSlash(from)), filepath.Join(j.root, filepath.FromSlash(to)))
	}
	at := isoNow()
	origin := path.Dir(to)
	z, sorted := j.sm.Current(from)
	if sorted {
		origin = z.Str("origin")
	}
	err = errors.Join(err, j.sortlog.write(jsonx.NewObject().Set("runId", j.runID).Set("account", j.account).Set("key", key).Set("from", from).
		Set("to", to).Set("rule", nil).Set("origin", origin).Set("at", at).Set("joined", true)))
	if sorted { // of any other the sortmap knows nothing
		err = errors.Join(err, j.sortmap.write(jsonx.NewObject().Set("key", key).Set("origin", origin).Set("current", to).Set("prev", from).
			Set("rule", get(z, "rule")).Set("at", at).Set("runId", j.runID)))
	}
	if j.states != nil {
		err = errors.Join(err, j.states.Moved(from, to)) // without this line the next check recognises the mail by its key
	}
	return err
}
