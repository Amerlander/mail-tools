package sendercheck

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"mail-tools/internal/mailparse"
)

// FileName of the results in the data folder
const FileName = "sender-checks.jsonl"

// Store keeps results in a file, one line per mail, without addresses or subjects. Lines are only ever added: a crash can cut off
// the last one at most, which is skipped, and several processes can write at once; each reads what the others added. Safe for
// several goroutines.
type Store struct {
	file string

	mu    sync.Mutex
	read  int64 // so far the file is in kept and tests
	kept  map[string]Kept
	tests map[string]Test // by mailbox
}

// Kept is a result with the day of the check, 2026-12-27.
type Kept struct {
	Result
	Day string `json:"day"`
}

// Test of a mailbox: do its mails arrive as they were sent? Some providers change them (a line in the text, a word in the subject),
// and then genuine signatures do not fit any more. Each sender's domain counts once.
type Test struct {
	Valid  int    `json:"valid"`
	Broken int    `json:"broken"`
	Day    string `json:"day"`
}

// Of unchanged mails that are new, over 99 % check out (81,352 mails, December 2026): among 8 domains two broken signatures are then as
// good as impossible (0.3 %), while a provider that changes only every second mail gets through with 4 %.
const (
	testDomains = 8
	testShare   = 80 // percent
)

// Decided: enough signatures to tell.
func (t Test) Decided() bool { return t.Valid+t.Broken >= testDomains }

// Sound: the mails arrive unchanged, so a missing or broken signature says something about the sender.
func (t Test) Sound() bool { return t.Decided() && 100*t.Valid >= testShare*(t.Valid+t.Broken) }

// line of the file: a mail (Hash) or the test of a mailbox (Mailbox, a hash as well)
type line struct {
	Hash    string `json:"hash,omitempty"`
	Mailbox string `json:"mailbox,omitempty"`
	Kept
}

type testLine struct {
	Mailbox string `json:"mailbox"`
	Test
}

// Open does not read the file yet; it need not exist.
func Open(file string) *Store {
	s := &Store{file: file}
	s.forget()
	return s
}

func (s *Store) forget() { s.read, s.kept, s.tests = 0, map[string]Kept{}, map[string]Test{} }

// MailboxHash: the name of an account is made of its address, and there are no addresses in the files about senders.
func MailboxHash(account string) string {
	h := sha256.Sum256([]byte(account))
	return hex.EncodeToString(h[:])
}

// Test: the last test of the account's mailbox, the zero value without one.
func (s *Store) Test(account string) (Test, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.refresh(); err != nil {
		return Test{}, err
	}
	return s.tests[MailboxHash(account)], nil
}

// PutTest keeps a test of today. One that found too few signatures does not replace one that had enough.
func (s *Store) PutTest(account string, valid, broken int) error {
	t := Test{valid, broken, time.Now().Format(time.DateOnly)}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.refresh(); err != nil {
		return err
	}
	h := MailboxHash(account)
	if old := s.tests[h]; old == t || old.Decided() && !t.Decided() {
		return nil
	}
	b, err := json.Marshal(testLine{h, t})
	if err != nil {
		return err
	}
	if err := s.append(append(b, '\n')); err != nil {
		return err
	}
	return s.refresh()
}

// hashOf names a mail by its header lines. The Message-ID will not do, a forger could take that of a genuine mail; the header has the
// provider's own Received line in it. Line ends do not count, so the head alone from the server has the hash of the backed-up mail.
func hashOf(mail []byte) string {
	if e := mailparse.HeadEnd(mail); e >= 0 {
		mail = mail[:e]
	}
	s := sha256.Sum256(bytes.TrimRight(bytes.ReplaceAll(mail, []byte("\r\n"), []byte("\n")), "\r\n"))
	return hex.EncodeToString(s[:])
}

// Get: the kept result of a mail, of which the whole header is enough. ok = false: not checked yet.
func (s *Store) Get(mail []byte) (k Kept, ok bool, err error) {
	h := hashOf(mail)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.refresh(); err != nil {
		return Kept{}, false, err
	}
	k, ok = s.kept[h]
	k.Covers = slices.Clone(k.Covers)
	return k, ok, nil
}

// Put keeps the result of a mail. NoDNS is none and not kept, and a mail once confirmed stays so: its key may be gone by now.
func (s *Store) Put(mail []byte, r Result) error {
	if r.State == "" || r.Reason == NoDNS {
		return nil
	}
	l := line{Hash: hashOf(mail), Kept: Kept{r, time.Now().Format(time.DateOnly)}}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.refresh(); err != nil {
		return err
	}
	if k, ok := s.kept[l.Hash]; ok && (k.State == Confirmed || same(k.Result, r)) {
		return nil
	}
	b, err := json.Marshal(l)
	if err != nil {
		return err
	}
	if err := s.append(append(b, '\n')); err != nil {
		return err
	}
	return s.refresh()
}

// Check: the kept result of a whole mail, else it is checked now and the result kept. An error is one of the file; the result holds
// all the same.
func (s *Store) Check(ctx context.Context, c *Checker, mail []byte) (Result, error) {
	k, ok, err := s.Get(mail)
	if ok {
		return k.Result, nil
	}
	r := c.Check(ctx, mail)
	return r, errors.Join(err, s.Put(mail, r))
}

func same(a, b Result) bool {
	return a.State == b.State && a.Reason == b.Reason && a.Domain == b.Domain && slices.Equal(a.Covers, b.Covers)
}

// append adds a line in one go, so that lines of two processes never mix.
func (s *Store) append(b []byte) error {
	if err := os.MkdirAll(filepath.Dir(s.file), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(s.file, os.O_APPEND|os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	if fi, err := f.Stat(); err == nil && fi.Size() > 0 { // a line cut off by a crash must not swallow this one
		last := make([]byte, 1)
		if _, err := f.ReadAt(last, fi.Size()-1); err == nil && last[0] != '\n' {
			b = append([]byte("\n"), b...)
		}
	}
	_, err = f.Write(b)
	return errors.Join(err, f.Close())
}

// refresh reads what was added since the last time, up to the last whole line.
func (s *Store) refresh() error {
	fi, err := os.Stat(s.file)
	if errors.Is(err, fs.ErrNotExist) {
		s.forget()
		return nil
	}
	if err != nil {
		return err
	}
	if fi.Size() == s.read {
		return nil
	}
	if fi.Size() < s.read { // another file
		s.forget()
	}
	f, err := os.Open(s.file)
	if err != nil {
		return err
	}
	defer f.Close()
	b, err := io.ReadAll(io.NewSectionReader(f, s.read, fi.Size()-s.read))
	if err != nil {
		return err
	}
	b = b[:bytes.LastIndexByte(b, '\n')+1]
	s.read += int64(len(b))
	for l := range bytes.Lines(b) {
		var x line
		if json.Unmarshal(l, &x) != nil {
			continue
		}
		if len(x.Mailbox) == 2*sha256.Size {
			var t testLine
			if json.Unmarshal(l, &t) == nil {
				s.tests[t.Mailbox] = t.Test
			}
			continue
		}
		if len(x.Hash) != 2*sha256.Size {
			continue
		}
		switch x.State {
		case Confirmed, Unconfirmed, Unchecked:
			if s.kept[x.Hash].State != Confirmed {
				s.kept[x.Hash] = x.Kept
			}
		}
	}
	return nil
}
