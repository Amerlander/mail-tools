package search

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"mail-tools/internal/lang"
)

// Cold knows the mails that are only in the second copy of the backup (backup.Upkeep). They stay in the index like any
// other; only to open one, the copy has to be within reach.
type Cold interface {
	// ColdMails calls fn for each of them: the .eml relative to the account folder, size, modification time in ms.
	ColdMails(account string, fn func(eml string, size, mtime int64)) error
	// ColdFile: where the .eml lies in the copy. cold false: it is none of those; an error says why it cannot be read now.
	ColdFile(account, eml string) (file string, cold bool, err error)
}

func pathKey(account, eml string) string {
	if runtime.GOOS == "windows" {
		eml = strings.ToLower(eml)
	}
	return account + "\x00" + eml
}

// coldMails: all of them for these accounts, by pathKey.
func (x *indexRun) coldMails(accounts []string) (map[string]*item, error) {
	out := map[string]*item{}
	if x.Cold == nil {
		return out, nil
	}
	for _, a := range accounts {
		err := x.Cold.ColdMails(a, func(eml string, size, mtime int64) {
			dir := parentRel(eml)
			out[pathKey(a, eml)] = &item{account: a, folder: parentRel(dir), dir: dir, eml: eml, size: size, mtime: mtime}
		})
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// addCold treats the mails that are only in the second copy as found: known ones stay as they are, others are read from
// there. Without the copy those have to wait for a later update; that counts as one error per account.
//
// cold was asked before the folders were read: a mail that came back since was not there then, one that left since was.
// So whoever is in either list is not gone.
func (x *indexRun) addCold(accounts []string, cold map[string]*item, known []*knownDoc, seen map[string]bool, fresh []*item) ([]*item, error) {
	now, err := x.coldMails(accounts)
	if err != nil {
		return nil, err
	}
	for k, it := range now {
		cold[k] = it
	}
	if len(cold) == 0 {
		return fresh, nil
	}
	for k := range seen { // read in the backup folder just now
		a, eml, _ := strings.Cut(k, "\x00")
		delete(cold, pathKey(a, eml))
	}
	for _, d := range known {
		k := pathKey(d.account, d.eml)
		if cold[k] != nil {
			delete(cold, k)
			seen[d.account+"\x00"+d.eml] = true
			x.stats.Seen++
			x.stats.Unchanged++
		}
	}
	away, why := map[string]int{}, map[string]error{}
	for _, it := range cold {
		if away[it.account] > 0 {
			away[it.account]++
			continue
		}
		file, isCold, err := x.Cold.ColdFile(it.account, it.eml)
		if err != nil {
			away[it.account], why[it.account] = 1, err
			continue
		}
		it.abs = file
		if !isCold {
			it.abs = filepath.Join(x.DataDir, it.account, filepath.FromSlash(it.eml))
		}
		x.stats.Seen++
		fresh = append(fresh, it)
	}
	for a, n := range away {
		x.fehler(filepath.Join(x.DataDir, a), lang.Errorf("%d Mails noch nicht im Index: %w", n, why[a]))
	}
	return fresh, nil
}

// find: where the .eml is now, in the backup folder or in the second copy.
func (x *indexRun) find(account, eml string) (string, error) {
	file := filepath.Join(x.DataDir, account, filepath.FromSlash(eml))
	if _, err := os.Stat(file); err == nil || x.Cold == nil {
		return file, nil
	}
	if c, cold, err := x.Cold.ColdFile(account, eml); cold {
		return c, err
	}
	return file, nil
}

// extract reads a mail for the index. It may have gone to the second copy since it was found.
func (x *indexRun) extract(it *item) (*Record, error) {
	j := x.judge(it.account)
	r, err := extractFile(it.abs, j)
	if err != nil && os.IsNotExist(err) {
		file, e := x.find(it.account, it.eml)
		if e != nil {
			return nil, e
		}
		if file != it.abs {
			return extractFile(file, j)
		}
	}
	return r, err
}
