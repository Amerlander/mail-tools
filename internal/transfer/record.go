package transfer

import (
	"bufio"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
)

// The record of what was copied: transferred.jsonl in the data folder, one line for each mail, only appended to. With it, a
// later transfer does not bring back mails that the owner has deleted in the new account since.
//
//	{"from","to","folder","key"}   accounts by their name, folder in the old account

type recordLine struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Folder string `json:"folder"`
	Key    string `json:"key"`
}

type place struct {
	folder string
	key    Key
}

// Record is what was ever copied from one account to another.
type Record map[place]bool

// ReadRecord reads the record (file empty or not there: nothing was copied yet).
func ReadRecord(file, from, to string) (Record, error) {
	r := Record{}
	if file == "" {
		return r, nil
	}
	f, err := os.Open(file)
	if errors.Is(err, fs.ErrNotExist) {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	s.Buffer(nil, 1<<20)
	for s.Scan() {
		var l recordLine
		if json.Unmarshal(s.Bytes(), &l) != nil || l.From != from || l.To != to { // half a line after a power cut
			continue
		}
		p := place{folder: l.Folder}
		if k, err := hex.DecodeString(l.Key); err == nil && len(k) == len(p.key) {
			p.key = Key(k)
			r[p] = true
		}
	}
	return r, s.Err()
}

// recorder appends to the record.
type recorder struct {
	f        *os.File
	from, to string
}

func openRecorder(file, from, to string) (*recorder, error) {
	if file == "" {
		return &recorder{}, nil
	}
	f, err := os.OpenFile(file, os.O_CREATE|os.O_RDWR|os.O_APPEND, 0o644)
	if err != nil {
		return nil, err
	}
	// Half a line after a power cut must not swallow the next one
	if st, err := f.Stat(); err == nil && st.Size() > 0 {
		last := make([]byte, 1)
		if _, err := f.ReadAt(last, st.Size()-1); err == nil && last[0] != '\n' {
			f.WriteString("\n")
		}
	}
	return &recorder{f, from, to}, nil
}

func (r *recorder) add(folder string, k Key) error {
	if r.f == nil {
		return nil
	}
	b, err := json.Marshal(recordLine{r.from, r.to, folder, hex.EncodeToString(k[:])})
	if err != nil {
		return err
	}
	_, err = r.f.Write(append(b, '\n'))
	return err
}

func (r *recorder) close() {
	if r.f != nil {
		r.f.Close()
	}
}
