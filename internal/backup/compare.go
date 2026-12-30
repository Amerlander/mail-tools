package backup

import "path"

// What the interface compares before anything moves: how many mails lie in the folders of the backup, and which mails of the server
// lie elsewhere there.

// FolderCount: how many mails a folder of the backup holds, those only in the second copy included.
type FolderCount struct {
	Folder string // relative to the account, as it is written there
	N      int
}

// FolderCounts of an account by its index, by folder without upper and lower case where the drive makes none; empty without an index. Mails whose key is in
// except do not count.
func FolderCounts(dataDir, account string, except map[string]bool) (map[string]FolderCount, error) {
	root, err := AccountRoot(dataDir, account)
	if err != nil {
		return nil, err
	}
	out := map[string]FolderCount{}
	index := oeffneIndex(dataDir, account, root)
	if index == nil {
		return out, nil
	}
	for key, e := range index.m {
		if except[key] {
			continue
		}
		dir := path.Dir(e.Path)
		c, ok := out[pfadSchluessel(dir)]
		if !ok {
			c.Folder = dir
		}
		c.N++
		out[pfadSchluessel(dir)] = c
	}
	return out, nil
}

// CountIn: the entry of FolderCounts for this folder.
func CountIn(counts map[string]FolderCount, folder string) (FolderCount, bool) {
	c, ok := counts[pfadSchluessel(folder)]
	return c, ok
}

// Elsewhere: which of the mails, by Message-ID, are backed up in another folder than mailbox, a path on the server where they lie.
func Elsewhere(dataDir, account, mailbox string, ids []string) (map[string]bool, error) {
	root, err := AccountRoot(dataDir, account)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	index := oeffneIndex(dataDir, account, root)
	if index == nil || len(ids) == 0 {
		return out, nil
	}
	cold, err := loadCold(dataDir, account)
	if err != nil {
		return nil, err
	}
	names, err := readFolders(dataDir, account)
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		e, ok := index.Get(NormalizeMessageID(id))
		if at := path.Dir(e.Path); !ok || names.holds(at, mailbox) || otherCopy(at, FolderPath(names.Layout, mailbox)) {
			continue
		}
		if _, ok := cold[pfadSchluessel(e.Path)]; !ok { // else it keeps its folder in the second copy
			out[id] = true
		}
	}
	return out, nil
}
