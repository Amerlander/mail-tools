package sorter

import (
	"bytes"
	"context"
	"slices"
	"strings"

	"mail-tools/internal/mailparse"
)

// Trying rules again and again on the same mails (a draft of the rules, internal/server/entwurf.go). The first pass reads the whole inbox and the
// beginning of many texts, which takes minutes; Kept holds that in memory, so that the next one asks the server only what is new, what is gone
// and what has a star by now. Nothing of it is ever written down.

// keptMax: so many bytes of texts and headers are kept for an account. What comes after that is read again each time.
const keptMax = 192 << 20

// Rereader is a client that can tell what has changed in a folder.
type Rereader interface {
	Client
	// ReadFlags: the flags of all mails in the folder, by UID.
	ReadFlags(ctx context.Context, mailbox string) (map[uint32][]string, error)
	// ReadUIDs is ReadMessages for these mails.
	ReadUIDs(ctx context.Context, mailbox string, uids []uint32) ([]Mail, error)
}

// Kept is what was read of one account. Not for several passes at once.
type Kept struct {
	boxes map[string]*keptBox
	size  int
}

type keptBox struct {
	uidValidity string
	mails       []Mail
	bodies      map[bodyKey]keptBody
	heads       map[uint32][]byte
}

type bodyKey struct {
	uid  uint32
	size int
}

type keptBody struct {
	mailparse.Body
	head []byte
}

// Pass reads through what is kept. Within one pass a folder stays as it was at the first look, so that plans made in it can be compared.
type Pass struct {
	Rereader
	kept    *Kept
	folders []FolderInfo
	looked  map[string]bool
	since   map[[2]string][]Mail // the mails of a folder since a day: whom the owner wrote to lately, which every plan asks for
}

var _ Client = (*Pass)(nil)

func (k *Kept) Pass(c Rereader) *Pass {
	if k.boxes == nil {
		k.boxes = map[string]*keptBox{}
	}
	return &Pass{Rereader: c, kept: k, looked: map[string]bool{}, since: map[[2]string][]Mail{}}
}

func (p *Pass) ListFolders(ctx context.Context) ([]FolderInfo, error) {
	if p.folders == nil {
		list, err := p.Rereader.ListFolders(ctx)
		if err != nil {
			return nil, err
		}
		p.folders = list
	}
	return slices.Clone(p.folders), nil
}

// look brings the folder up to date, once in a pass.
func (p *Pass) look(ctx context.Context, mailbox string) (*keptBox, error) {
	box := p.kept.boxes[mailbox]
	if p.looked[mailbox] {
		return box, nil
	}
	validity, err := p.Rereader.UIDValidity(ctx, mailbox)
	if err != nil {
		return nil, err
	}
	if box == nil || box.uidValidity != validity {
		mails, err := p.Rereader.ReadMessages(ctx, mailbox, "")
		if err != nil {
			return nil, err
		}
		if box != nil {
			for key, b := range box.bodies {
				p.kept.size -= b.bytes()
				delete(box.bodies, key)
			}
			for _, h := range box.heads {
				p.kept.size -= len(h)
			}
		}
		box = &keptBox{uidValidity: validity, mails: mails, bodies: map[bodyKey]keptBody{}, heads: map[uint32][]byte{}}
	} else {
		flags, err := p.Rereader.ReadFlags(ctx, mailbox)
		if err != nil {
			return nil, err
		}
		var mails []Mail
		for _, m := range box.mails {
			if f, ok := flags[m.UID]; ok {
				m.Flags = f
				mails = append(mails, m)
				delete(flags, m.UID)
			} else {
				p.kept.forget(box, m.UID)
			}
		}
		var fresh []uint32
		for uid := range flags {
			fresh = append(fresh, uid)
		}
		if len(fresh) > 0 {
			slices.Sort(fresh)
			more, err := p.Rereader.ReadUIDs(ctx, mailbox, fresh)
			if err != nil {
				return nil, err
			}
			mails = append(mails, more...)
		}
		// Whole only now: an error above leaves what was there
		again := *box
		again.mails = mails
		box = &again
	}
	p.kept.boxes[mailbox], p.looked[mailbox] = box, true
	return box, nil
}

func (b keptBody) bytes() int {
	n := len(b.Text) + len(b.head)
	for _, l := range b.Links {
		n += len(l.Text) + len(l.URL)
	}
	return n
}

func (k *Kept) forget(box *keptBox, uid uint32) {
	for key, b := range box.bodies {
		if key.uid == uid {
			k.size -= b.bytes()
			delete(box.bodies, key)
		}
	}
	k.size -= len(box.heads[uid])
	delete(box.heads, uid)
}

func (p *Pass) UIDValidity(ctx context.Context, mailbox string) (string, error) {
	box, err := p.look(ctx, mailbox)
	if err != nil {
		return "", err
	}
	return box.uidValidity, nil
}

// ReadMessages hands out copies: a plan writes into the mails it gets.
func (p *Pass) ReadMessages(ctx context.Context, mailbox, since string) ([]Mail, error) {
	if since != "" {
		key := [2]string{mailbox, since}
		list, ok := p.since[key]
		if !ok {
			var err error
			if list, err = p.Rereader.ReadMessages(ctx, mailbox, since); err != nil {
				return nil, err
			}
			p.since[key] = list
		}
		return append([]Mail{}, list...), nil
	}
	box, err := p.look(ctx, mailbox)
	if err != nil {
		return nil, err
	}
	return append([]Mail{}, box.mails...), nil
}

func (p *Pass) FetchBodies(ctx context.Context, mailbox string, uids []uint32, size, batchSize int, onBody func(uint32, mailparse.Body, []byte), onProgress func(int, int)) (int, error) {
	box, err := p.look(ctx, mailbox)
	if err != nil {
		return 0, err
	}
	var missing []uint32
	for _, uid := range uids {
		if b, ok := box.bodies[bodyKey{uid, size}]; ok {
			onBody(uid, b.Body, b.head)
		} else {
			missing = append(missing, uid)
		}
	}
	have := len(uids) - len(missing)
	if have > 0 && onProgress != nil {
		onProgress(have, len(uids))
	}
	return p.Rereader.FetchBodies(ctx, mailbox, missing, size, batchSize, func(uid uint32, body mailparse.Body, head []byte) {
		b := keptBody{body, nil}
		b.Text, b.head = strings.Clone(body.Text), bytes.Clone(head) // else the whole source would stay in memory with them
		if n := b.bytes(); p.kept.size+n <= keptMax {
			p.kept.size += n
			box.bodies[bodyKey{uid, size}] = b
		}
		onBody(uid, body, head)
	}, func(done, total int) {
		if onProgress != nil {
			onProgress(have+done, len(uids))
		}
	})
}

func (p *Pass) FetchHeads(ctx context.Context, mailbox string, uids []uint32, onHead func(uint32, []byte)) error {
	box, err := p.look(ctx, mailbox)
	if err != nil {
		return err
	}
	var missing []uint32
	for _, uid := range uids {
		if h, ok := box.heads[uid]; ok {
			onHead(uid, h)
		} else {
			missing = append(missing, uid)
		}
	}
	return p.Rereader.FetchHeads(ctx, mailbox, missing, func(uid uint32, head []byte) {
		if p.kept.size+len(head) <= keptMax {
			p.kept.size += len(head)
			box.heads[uid] = bytes.Clone(head)
		}
		onHead(uid, head)
	})
}
