package drafts

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"mail-tools/internal/imapx"
	"mail-tools/internal/transfer"
)

// Bringing a draft to the server. A connection can break while it is sent, and then nobody knows whether the server has it.
// So its Message-ID is written down before it is sent (drafts.json in the data folder). Whenever it is unclear, Mail-Tools
// looks for that Message-ID in the drafts folder first, right away or when the same draft is asked for again, also after a
// restart.

// keep: how long a draft is remembered. Until then the same one is not written a second time while the first is still there.
const keep = 7 * 24 * time.Hour

// retries: how long to wait before connecting again after the connection broke while sending
var retries = []time.Duration{time.Second, 5 * time.Second, 20 * time.Second}

var (
	// ErrNoFolder: nothing was written.
	ErrNoFolder = errors.New("no drafts folder")
	// ErrUnclear: the draft may be in the folder or not. Saving the same one again looks first.
	ErrUnclear = errors.New("unclear whether the draft arrived")
)

// Box remembers what was written. File is drafts.json in the data folder; it holds no text of a mail.
type Box struct {
	File string
	mu   sync.Mutex // one draft after another
}

// Saved says where a draft lies.
type Saved struct {
	Folder string // the name to show
	Before bool   // it was known to be there already, nothing was written
}

type entry struct {
	Draft string    `json:"draft"` // checksum of account and draft
	ID    string    `json:"messageId"`
	At    time.Time `json:"at"`
	There bool      `json:"there"` // the server has confirmed it
}

func (b *Box) read(now time.Time) ([]entry, error) {
	raw, err := os.ReadFile(b.File)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var list []entry
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, fmt.Errorf("%s: %w", b.File, err)
	}
	out := []entry{}
	for _, e := range list {
		if now.Sub(e.At) < keep {
			out = append(out, e)
		}
	}
	return out, nil
}

func (b *Box) write(list []entry) error {
	raw, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	tmp := b.File + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(append(raw, '\n'))
	if err = cmp.Or(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	return os.Rename(tmp, b.File)
}

func newMessageID(from string) string {
	b := make([]byte, 16)
	rand.Read(b)
	return "<" + hex.EncodeToString(b) + from[strings.LastIndexByte(from, '@'):] + ">"
}

// Save writes d into the drafts folder of the account that connect logs in to. Nothing was written if it fails, unless the
// error is ErrUnclear.
func (b *Box) Save(ctx context.Context, account string, d Draft, connect func(context.Context) (*imapx.Conn, error)) (Saved, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	same := d
	same.From.Name = "" // comes from the newest sent mail, which may be another one at the next try
	raw, err := json.Marshal(same)
	if err != nil {
		return Saved{}, err
	}
	sum := sha256.Sum256(append([]byte(account+"\x00"), raw...))
	e := entry{Draft: hex.EncodeToString(sum[:])}
	now := time.Now()
	list, err := b.read(now)
	if err != nil {
		return Saved{}, err
	}
	others := []entry{}
	for _, x := range list {
		if x.Draft == e.Draft {
			e = x
		} else {
			others = append(others, x)
		}
	}
	note := func() error { return b.write(append(others, e)) }

	maybe := e.ID != "" && !e.There // sent before, without an answer
	for i := 0; ; i++ {
		s, sent, err := b.attempt(ctx, d, &e, maybe, now, note, connect)
		maybe = maybe || sent
		var no *imap.Error
		switch {
		case err == nil:
			return s, nil
		case errors.As(err, &no) && no.Type != imap.StatusResponseTypeBye && sent:
			b.write(others) // the server refused it, so it is not there
			return s, err
		case !maybe, errors.Is(err, ErrNoFolder):
			return s, err
		case i == len(retries) || !sent && i == 0: // without a connection a call before could not tell either
			return s, fmt.Errorf("%w (%w)", ErrUnclear, err)
		}
		select {
		case <-ctx.Done():
			return s, fmt.Errorf("%w (%w)", ErrUnclear, ctx.Err())
		case <-time.After(retries[i]):
		}
	}
}

// attempt: once with one connection. sent is true as soon as the server may have the draft.
func (b *Box) attempt(ctx context.Context, d Draft, e *entry, maybe bool, now time.Time, note func() error,
	connect func(context.Context) (*imapx.Conn, error)) (s Saved, sent bool, err error) {
	conn, err := connect(ctx)
	if err != nil {
		return s, false, err
	}
	defer conn.Logout()
	if err := conn.May(imapx.Add); err != nil {
		return s, false, err
	}
	folders, err := conn.Mailboxes(ctx)
	if err != nil {
		return s, false, err
	}
	folder, name := transfer.DraftsFolder(folders)
	if folder == "" {
		return s, false, ErrNoFolder
	}
	s.Folder = name
	if e.ID != "" {
		there, err := has(ctx, conn, folder, e.ID)
		if err != nil {
			return s, false, err
		}
		if there {
			s.Before = e.There
			e.There = true
			note() // if that fails, the next one looks once more
			return s, false, nil
		}
		if !maybe { // it was there, and the owner has sent or deleted it: this is another one
			e.ID = ""
		}
	}
	if e.ID == "" {
		e.ID = newMessageID(d.From.Address)
	}
	e.At, e.There = now, false
	if err := note(); err != nil {
		return s, false, err
	}
	src := d.raw(e.ID, now)
	err = conn.Do(ctx, true, func(cl *imapclient.Client) error {
		cmd := cl.Append(folder, int64(len(src)), &imap.AppendOptions{Flags: []imap.Flag{imap.FlagDraft, imap.FlagSeen}, Time: now})
		_, werr := cmd.Write(src)
		cerr := cmd.Close()
		_, err := cmd.Wait() // the server's answer says more than a failed write
		return cmp.Or(err, werr, cerr)
	})
	if err != nil {
		return s, true, err
	}
	e.There = true
	note()
	return s, true, nil
}

// has looks for a mail by its Message-ID. The folder is opened to read only.
func has(ctx context.Context, conn *imapx.Conn, folder, id string) (bool, error) {
	if _, err := conn.Select(ctx, folder, true); err != nil {
		return false, err
	}
	found := false
	err := conn.Do(ctx, true, func(cl *imapclient.Client) error {
		data, err := cl.UIDSearch(&imap.SearchCriteria{Header: []imap.SearchCriteriaHeaderField{{Key: "Message-ID", Value: id}}}, nil).Wait()
		if err == nil {
			found = len(data.AllUIDs()) > 0
		}
		return err
	})
	return found, err
}
