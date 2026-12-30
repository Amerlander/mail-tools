package backup

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
)

// Which mails of the backup were found on the server? The full match has to tell one that was there and is missing now from one that was never seen
// there (reconcile.go). The comparison (reconcile.go) writes down all it finds, every backup run those it looked at.
// Once known stays known, also after the mail left the server.
//
// <account>_known.jsonl in the backup folder, only appended to:
//
//	{"key": "…", "at": "…"}        this mail was found on the server
//	{"compared": true, "at": "…"}  the whole account was read; before the first of these lines a missing mail means nothing

// KnownFileFor: <dataDir>/<account>_known.jsonl
func KnownFileFor(dataDir, name string) string {
	return filepath.Join(dataDir, name+"_known.jsonl")
}

type knownLine struct {
	Key      string `json:"key,omitempty"`
	Compared bool   `json:"compared,omitempty"`
	At       string `json:"at"`
}

// Known: the mails of an account that were found on the server.
type Known struct {
	keys       map[string]bool
	ComparedAt string // when the whole account was read last, "": never
}

// Has: was the mail with this key (as in the index) found? nil: nothing is known.
func (k *Known) Has(key string) bool { return k != nil && k.keys[key] }

func ReadKnown(dataDir, account string) (*Known, error) {
	k := &Known{keys: map[string]bool{}}
	b, err := os.ReadFile(KnownFileFor(dataDir, account))
	if errors.Is(err, os.ErrNotExist) {
		return k, nil
	}
	if err != nil {
		return nil, err
	}
	for line := range bytes.Lines(b) {
		var z knownLine
		if json.Unmarshal(line, &z) != nil {
			continue // cut off by a crash
		}
		if z.Key != "" {
			k.keys[z.Key] = true
		}
		if z.Compared {
			k.ComparedAt = z.At
		}
	}
	return k, nil
}

// remember writes down the mails this look saw, also that they are there again (gone.go). compared: it was one at the whole account.
func (l *look) remember(compared bool) error {
	known, err := ReadKnown(l.dataDir, l.account)
	if err != nil {
		return err
	}
	var b bytes.Buffer
	now := isoNow()
	add := func(z knownLine) {
		line, _ := json.Marshal(z)
		b.Write(append(line, '\n'))
	}
	for _, key := range slices.Sorted(maps.Keys(l.seen)) {
		if !known.Has(key) {
			add(knownLine{Key: key, At: now})
		}
	}
	if compared {
		add(knownLine{Compared: true, At: now})
	}
	if b.Len() > 0 {
		a, err := oeffneAnhaenger(KnownFileFor(l.dataDir, l.account))
		if err != nil {
			return err
		}
		_, err = a.f.WriteString(a.prefix + b.String())
		if err := errors.Join(err, a.close()); err != nil {
			return err
		}
	}
	return l.returned()
}
