package backup

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"mail-tools/internal/accounts"
	"mail-tools/internal/lang"
)

// Which mails are on the server? What still is there stays in the backup, whatever the period of the last place (expire.go) says.
//
// <account>_there.jsonl in the backup folder has the keys of all mails that the last complete pass over the mailbox saw, and of those every sync saw since. A mail
// that left the server meanwhile stays in it until the next pass, which errs on the side of keeping.
//
//	{"server": "…", "user": "…", "at": "…", "n": 4711}  when the pass began, and how many keys it found
//	{"key": "…"}                                         so many times, and after them what came since
//
// The pass is that of the full match (match.go) or of the first backup, which sees everything. Where nothing is matched, a run makes one for this alone
// (passFor), once a month and only while there is a period. A mailbox that is paused or removed gets no more, and nothing of it expires. If too many mails were
// gone at once (tooMany), the pass does not count until the owner said why.
//
// The second copy leaves the file out: taking the place of the backup, it has to look at the mailbox first.

const (
	thereFor   = 62 * 24 * time.Hour // so long a pass counts: that of a month, and time to miss one
	thereAfter = 30 * 24 * time.Hour // so old it has to be before a run makes one of its own
)

// thereLock: Windows does not replace or remove a file that somebody reads, and the overview reads it while a pass writes.
var thereLock sync.RWMutex

// ThereFileFor: <dataDir>/<account>_there.jsonl
func ThereFileFor(dataDir, name string) string { return filepath.Join(dataDir, name+"_there.jsonl") }

type thereHead struct {
	// Under the same name the account may be another mailbox today
	Server string `json:"server"`
	User   string `json:"user"`
	At     string `json:"at"`
	N      int    `json:"n"`
}

type thereKey struct {
	Key string `json:"key"`
}

func (h thereHead) of(k accounts.Imap) bool { return h.Server == k.Host && h.User == k.User }

// counts: may something expire by this pass?
func (h thereHead) counts(k accounts.Account, now time.Time) bool {
	t, ok := parseISO(h.At)
	return ok && k.Backup.Enabled && h.of(k.Imap) && now.Sub(t) < thereFor
}

// readThereHead: the zero one if there was no pass, or its file is unreadable.
func readThereHead(dataDir, account string) thereHead {
	thereLock.RLock()
	defer thereLock.RUnlock()
	var h thereHead
	f, err := os.Open(ThereFileFor(dataDir, account))
	if err != nil {
		return h
	}
	defer f.Close()
	line, err := bufio.NewReader(f).ReadBytes('\n')
	if err != nil || json.Unmarshal(line, &h) != nil {
		return thereHead{}
	}
	return h
}

// readThere: keys is nil without a pass. A file that lacks something is an error: whoever reads it is about to delete what is not in it.
func readThere(dataDir, account string) (h thereHead, keys map[string]bool, err error) {
	thereLock.RLock()
	b, err := os.ReadFile(ThereFileFor(dataDir, account))
	thereLock.RUnlock()
	if errors.Is(err, os.ErrNotExist) {
		return h, nil, nil
	}
	if err != nil {
		return h, nil, err
	}
	first, rest, _ := bytes.Cut(b, []byte("\n"))
	if err := json.Unmarshal(first, &h); err != nil {
		return thereHead{}, nil, err
	}
	keys = make(map[string]bool, h.N)
	n := 0
	for line := range bytes.Lines(rest) {
		var z thereKey
		if json.Unmarshal(line, &z) != nil || z.Key == "" {
			continue // cut off by a crash: that sync did not get to its marks, so the next one sees the mail again
		}
		keys[z.Key] = true
		n++
	}
	if n < h.N {
		return thereHead{}, nil, lang.Errorf("Die Datei %s ist unvollständig", filepath.Base(ThereFileFor(dataDir, account)))
	}
	return h, keys, nil
}

func thereLines(b *bytes.Buffer, keys []string) {
	enc := json.NewEncoder(b)
	enc.SetEscapeHTML(false)
	for _, key := range keys {
		enc.Encode(thereKey{key})
	}
}

// writeThere replaces the file by that of a pass.
func writeThere(dataDir, account string, k accounts.Imap, at string, keys map[string]bool) error {
	line, err := json.Marshal(thereHead{k.Host, k.User, at, len(keys)})
	if err != nil {
		return err
	}
	b := bytes.NewBuffer(append(line, '\n'))
	thereLines(b, slices.Sorted(maps.Keys(keys)))
	file := ThereFileFor(dataDir, account)
	if err := writeSynced(file+".tmp", b.Bytes()); err != nil {
		return err
	}
	thereLock.Lock()
	defer thereLock.Unlock()
	return os.Rename(file+".tmp", file)
}

// addThere notes what a sync saw. Without a pass there is nothing to add to.
func addThere(dataDir, account string, k accounts.Imap, saw map[string]bool) error {
	if len(saw) == 0 {
		return nil
	}
	h, keys, err := readThere(dataDir, account)
	if err != nil {
		thereLock.Lock()
		defer thereLock.Unlock()
		return os.Remove(ThereFileFor(dataDir, account)) // of no use: until the next pass everything stays
	}
	if keys == nil || !h.of(k) {
		return nil
	}
	var b bytes.Buffer
	thereLines(&b, slices.DeleteFunc(slices.Sorted(maps.Keys(saw)), func(key string) bool { return keys[key] }))
	if b.Len() == 0 {
		return nil
	}
	a, err := oeffneAnhaenger(ThereFileFor(dataDir, account))
	if err != nil {
		return err
	}
	_, err = a.f.WriteString(a.prefix + b.String())
	if err == nil {
		err = a.f.Sync()
	}
	return errors.Join(err, a.close())
}

// noteThere writes down what a sync saw, also one that did not get to its end. pass: it saw everything there is.
func (l *look) noteThere(k accounts.Account, at string, pass bool) error {
	delete(l.there, "") // the server did not deliver its lines
	if pass {
		return writeThere(l.dataDir, l.account, k.Imap, at, l.there)
	}
	return addThere(l.dataDir, l.account, k.Imap, l.there)
}

// whole: the keys of every mail that a look at the whole mailbox saw, nil if it may lack some.
func (l *look) whole(host string) map[string]bool {
	if !l.settled || l.hidesArchive(host) {
		return nil
	}
	out := map[string]bool{}
	for key := range l.absentKeys {
		out[key] = true
	}
	for key := range l.seen {
		out[key] = true
	}
	return out
}

// passFor makes a pass where there is a period of the last place, but no match did one lately. Whatever goes wrong here does not spoil the run: until the next
// one everything stays.
func (s *Service) passFor(ctx context.Context, dataDir string, k accounts.Account, o AccountOptions) {
	if s.c.Upkeep == nil || s.c.StateDir == "" || !s.c.Upkeep.expires() {
		return
	}
	now := s.c.Now()
	h := readThereHead(dataDir, k.Name)
	if t, ok := parseISO(h.At); ok && h.of(k.Imap) && now.Sub(t) < thereAfter {
		return
	}
	if m, err := ReadMatch(dataDir, k); err != nil || m.waits(k) == "missing" {
		return
	}
	o.Events.phase("abgleichen")
	o.Events.log(lang.T("Für den Zeitraum im Backup: lese, welche Mails noch auf dem Server liegen …"))
	err := func() error {
		conn, err := s.c.Dial(ctx, k.Imap, o.Password, 0)
		if err != nil {
			return err
		}
		defer conn.Logout()
		l := &look{index: NewIndex("", ""), seen: map[string][]sighting{}, absent: map[string][]uint32{}, absentKeys: map[string]bool{}}
		if err := l.readAll(ctx, conn, func(p CheckProgress) {
			o.Events.progress(p.Done, p.Total, lang.T("Ordner %d von %d", p.FoldersDone+1, p.Folders)+" | "+p.Folder)
		}); err != nil {
			return err
		}
		keys := l.whole(k.Imap.Host)
		if keys == nil {
			return nil
		}
		return writeThere(dataDir, k.Name, k.Imap, iso(now), keys)
	}()
	if err != nil && ctx.Err() == nil {
		o.Events.log(lang.T("Es ließ sich nicht lesen, welche Mails noch auf dem Server liegen. Bis das gelingt, bleiben sie alle im Backup: ") + errorText(err, k.Imap))
	}
}
