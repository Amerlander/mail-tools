package drafts

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"mail-tools/internal/imapx"
	"mail-tools/internal/mailparse"
	"mail-tools/internal/transfer"
)

// Another version of a draft. IMAP cannot change a mail: the new version is written first, and once the server has confirmed it the former one goes
// into the trash of its account, from where the owner can take it back. Nothing is deleted. If the connection breaks in between, both lie there,
// and drafts.json knows which one still has to go.

var (
	// ErrUnknown: no such draft is remembered.
	ErrUnknown = errors.New("this draft is not known")
	// ErrGone: it no longer lies in the drafts folder: sent, deleted, or saved anew by a mail program under another Message-ID.
	ErrGone = errors.New("the draft is no longer in the drafts folder")
	// ErrEdited: the owner has changed it.
	ErrEdited = errors.New("the draft was changed in the mail program")
	// ErrOther: another version has been written since the caller looked.
	ErrOther = errors.New("the draft has another version by now")
	// ErrNoTrash: there is no place for the former version. Nothing was written.
	ErrNoTrash = errors.New("no trash folder")
)

// Known is a draft that can be changed.
type Known struct {
	Key     string
	Agent   string // the ID of the agent that wrote it
	Account string
	Content Draft     // as it was written last
	Version string    // names this version
	At      time.Time // when it was written

	id string // Message-ID of this version
}

// Mail is the draft as it was written, without what the owner has changed since.
func (k Known) Mail() []byte { return k.Content.raw(k.id, k.At) }

func (e entry) known() (Known, bool) {
	if e.Key == "" || e.Content == nil {
		return Known{}, false
	}
	return Known{Key: e.Key, Agent: e.Agent, Account: e.Account, Content: *e.Content, Version: e.Draft, At: e.At, id: e.ID}, true
}

// Known: the drafts that can be changed, by their keys.
func (b *Box) Known() (map[string]Known, error) {
	list, err := b.read(time.Now())
	if err != nil {
		return nil, err
	}
	out := map[string]Known{}
	for _, e := range list {
		if k, ok := e.known(); ok {
			out[k.Key] = k
		}
	}
	return out, nil
}

// ByMessageID finds the draft that lies in the account under this Message-ID.
func (b *Box) ByMessageID(account, id string) (Known, bool, error) {
	list, err := b.read(time.Now())
	if err != nil {
		return Known{}, false, err
	}
	for _, e := range list {
		if k, ok := e.known(); ok && e.Account == account && e.ID == strings.TrimSpace(id) {
			return k, true, nil
		}
	}
	return Known{}, false, nil
}

// Change writes d in the place of the draft k, in the account given, which may be another one. Only as long as the draft is as it was written: what
// the owner has changed stays theirs. The errors are those of Save and the ones above.
func (b *Box) Change(ctx context.Context, k Known, account string, d Draft, connect Connect) (Saved, error) {
	return b.replace(ctx, k, connect, func(now version, there [][]byte) (version, func(string, time.Time) []byte, error) {
		for _, raw := range there {
			if !now.Content.is(raw) {
				return version{}, nil, ErrEdited
			}
		}
		v, err := newVersion(account, d)
		return v, d.raw, err
	})
}

// MoveTo brings the draft k into another account of the owner, with that one's sender. It stays as it lies there now, with all the owner has changed
// or attached.
func (b *Box) MoveTo(ctx context.Context, k Known, account string, from Address, connect Connect) (Saved, error) {
	return b.replace(ctx, k, connect, func(now version, there [][]byte) (version, func(string, time.Time) []byte, error) {
		if now.Account == account {
			return now, nil, nil
		}
		d := *now.Content
		d.From = from
		v, err := newVersion(account, d)
		return v, func(id string, _ time.Time) []byte { return withSender(there[len(there)-1], from, id) }, err
	})
}

// replace: next makes the new version from the one that applies and from what lies in the drafts folder of it (at least one mail).
func (b *Box) replace(ctx context.Context, k Known, connect Connect, next func(now version, there [][]byte) (version, func(string, time.Time) []byte, error)) (Saved, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := time.Now()
	list, err := b.read(now)
	if err != nil {
		return Saved{}, err
	}
	i := slices.IndexFunc(list, func(e entry) bool { return e.Key == k.Key && e.Content != nil })
	if i < 0 {
		return Saved{}, ErrUnknown
	}
	if list[i].Draft != k.Version {
		return Saved{}, ErrOther
	}
	e := list[i]
	others := slices.Delete(slices.Clone(list), i, i+1)
	folder, there, err := look(ctx, e.version, connect)
	if err != nil {
		return Saved{}, err
	}
	if len(there) == 0 && !e.There && len(e.Old) > 0 { // the last version has never arrived: the one before still applies
		e.version, e.Old = e.Old[len(e.Old)-1], slices.Clone(e.Old[:len(e.Old)-1])
		if folder, there, err = look(ctx, e.version, connect); err != nil {
			return Saved{}, err
		}
	}
	if len(there) == 0 {
		return Saved{}, ErrGone
	}
	e.There = true
	v, mail, err := next(e.version, there)
	if err != nil {
		return Saved{}, err
	}
	s := Saved{Key: e.Key, Folder: folder, Before: true}
	if v.Draft != e.Draft {
		before := append(slices.Clone(others), e)
		e = entry{version: v, Key: e.Key, Agent: e.Agent, Old: append(slices.Clone(e.Old), e.version)}
		if s, err = b.put(ctx, &e, others, before, now, mail, connect); err != nil {
			return s, err
		}
		s.Before = false
	}
	rest := []version{}
	for _, old := range e.Old {
		if putAway(ctx, old, connect) != nil {
			rest = append(rest, old)
		}
	}
	e.Old = rest
	s.Left = len(rest) > 0
	b.write(append(others, e)) // if that fails, the next one looks for them once more
	return s, nil
}

// look: the drafts folder of the account, as it is shown, and the mails with the Message-ID of this version in it.
func look(ctx context.Context, v version, connect Connect) (folder string, there [][]byte, err error) {
	conn, err := connect(ctx, v.Account, 0)
	if err != nil {
		return "", nil, err
	}
	defer conn.Logout()
	folders, err := conn.Mailboxes(ctx)
	if err != nil {
		return "", nil, err
	}
	path, folder := transfer.DraftsFolder(folders)
	if path == "" {
		return "", nil, nil
	}
	if trash, _ := transfer.TrashFolder(folders); trash == "" {
		return folder, nil, ErrNoTrash
	}
	if _, err := conn.Select(ctx, path, true); err != nil {
		return folder, nil, err
	}
	uids, err := find(ctx, conn, v.ID)
	if err != nil || len(uids) == 0 {
		return folder, nil, err
	}
	err = conn.FetchEach(ctx, imap.UIDSetNum(uids...), &imap.FetchOptions{UID: true, BodySection: []*imap.FetchItemBodySection{{Peek: true}}},
		func(m *imapclient.FetchMessageBuffer) {
			if len(m.BodySection) > 0 {
				there = append(there, m.BodySection[0].Bytes)
			}
		})
	return folder, there, err
}

var errMarked = errors.New("other mails in the folder are marked as deleted, and the server cannot leave them out")

// putAway moves a former version into the trash. One that is not there any more needs nothing.
func putAway(ctx context.Context, v version, connect Connect) error {
	conn, err := connect(ctx, v.Account, imapx.PutAway)
	if err != nil {
		return err
	}
	defer conn.Logout()
	if err := conn.May(imapx.PutAway); err != nil {
		return err
	}
	folders, err := conn.Mailboxes(ctx)
	if err != nil {
		return err
	}
	from, _ := transfer.DraftsFolder(folders)
	trash, _ := transfer.TrashFolder(folders)
	if from == "" || trash == "" || from == trash {
		return ErrNoTrash
	}
	if _, err := conn.Select(ctx, from, false); err != nil {
		return err
	}
	uids, err := find(ctx, conn, v.ID)
	if err != nil || len(uids) == 0 {
		return err
	}
	return conn.Do(ctx, false, func(cl *imapclient.Client) error {
		if !cl.Caps().Has(imap.CapMove) && !cl.Caps().Has(imap.CapUIDPlus) { // moving ends with an EXPUNGE of all that is marked then
			marked, err := cl.UIDSearch(&imap.SearchCriteria{Flag: []imap.Flag{imap.FlagDeleted}}, nil).Wait()
			if err != nil {
				return err
			}
			if slices.ContainsFunc(marked.AllUIDs(), func(u imap.UID) bool { return !slices.Contains(uids, u) }) {
				return errMarked
			}
		}
		_, err := cl.Move(imap.UIDSetNum(uids...), trash).Wait()
		return err
	})
}

// is: the mail says what the draft says. Only what a reader sees counts, and no spaces and line breaks: some servers write a mail anew.
func (d Draft) is(raw []byte) bool {
	m, err := mailparse.Parse(raw, mailparse.Options{})
	if err != nil || len(m.Attachments) > 0 {
		return false
	}
	list := func(l *mailparse.AddressList, want []Address) bool {
		n := 0
		if l != nil {
			for _, a := range l.Value {
				if n >= len(want) || !strings.EqualFold(a.Address, want[n].Address) {
					return false
				}
				n++
			}
		}
		return n == len(want)
	}
	words := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	return list(m.From, []Address{d.From}) && list(m.To, d.To) && list(m.Cc, d.Cc) && list(m.Bcc, nil) &&
		words(m.Subject) == words(d.Subject) && words(CleanText(m.Text)) == words(d.whole())
}

// withSender: the same mail from another sender and under another Message-ID.
func withSender(raw []byte, from Address, id string) []byte {
	var b bytes.Buffer
	b.WriteString("Message-ID: " + id + "\r\nFrom: " + header(from) + "\r\n")
	skip := false
	for len(raw) > 0 {
		line := raw
		if i := bytes.IndexByte(raw, '\n'); i >= 0 {
			line = raw[:i+1]
		}
		if len(bytes.TrimRight(line, "\r\n")) == 0 { // the end of the head
			break
		}
		raw = raw[len(line):]
		if line[0] != ' ' && line[0] != '\t' { // otherwise it goes on with the line before
			name, _, _ := bytes.Cut(line, []byte(":"))
			switch strings.ToLower(string(bytes.TrimSpace(name))) {
			case "message-id", "from", "sender", "reply-to", "return-path":
				skip = true
			default:
				skip = false
			}
		}
		if !skip {
			b.Write(line)
		}
	}
	b.Write(raw)
	return b.Bytes()
}
