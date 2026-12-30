package transfer

import (
	"context"
	"slices"

	"mail-tools/internal/imapx"
	"mail-tools/internal/lang"
)

// Following: after a transfer, the mails that still reach the old account go along by themselves, until the owner ends it.
// For every folder it is known up to where it was read. A step reads only what came after that, and connects to the new
// account only if there is something. Whatever is there already is not copied again: a mail that only moved to another folder
// of the old account, or one that the old provider forwards as well.

// Place is up to where a folder was read: the first UID not read yet.
type Place struct {
	UIDValidity uint32 `json:"validity"`
	Next        uint32 `json:"next"`
}

// Follow says what goes along.
type Follow struct {
	From string `json:"from"` // account names, as in the record
	To   string `json:"to"`
	Own  string `json:"own,omitempty"` // as for Plan
	// By default all folders do, new ones too, except drafts (a new mail with every change), trash and spam
	Skip   []string         `json:"skip,omitempty"` // folders the owner left out
	Also   []string         `json:"also,omitempty"` // trash and spam folders the owner wants
	Places map[string]Place `json:"places"`         // by path in the old account
}

// NewFollow begins where the check read the old account. rows are those of Plan, folders the ones (Row.From) the owner wants.
func NewFollow(from, to string, box *Mailbox, own string, rows []*Row, folders []string) Follow {
	f := Follow{From: from, To: to, Own: own, Places: box.places()}
	for _, r := range rows {
		switch wanted := slices.Contains(folders, r.From); {
		case wanted && r.Aside:
			f.Also = append(f.Also, r.From)
		case !wanted && !r.Aside:
			f.Skip = append(f.Skip, r.From)
		}
	}
	return f
}

func (f *Follow) wants(x *Folder) bool {
	switch {
	case x.group == Drafts:
		return false
	case aside(x.group):
		return slices.Contains(f.Also, x.Path)
	}
	return !slices.Contains(f.Skip, x.Path)
}

func (mb *Mailbox) places() map[string]Place {
	p := make(map[string]Place, len(mb.Folders))
	for _, f := range mb.Folders {
		p[f.Path] = Place{f.UIDValidity, f.next}
	}
	return p
}

// add takes in what was read later. Mails that are gone since stay known: the owner deleted them, they are not to come back.
func (mb *Mailbox) add(later *Mailbox) {
	for _, f := range later.Folders {
		i := slices.IndexFunc(mb.Folders, func(o *Folder) bool { return o.Path == f.Path })
		if i >= 0 && mb.Folders[i].UIDValidity == f.UIDValidity {
			f.Mails = slices.Concat(mb.Folders[i].Mails, f.Mails)
		}
	}
	*mb = *later
}

// StepOptions for Follow.Step.
type StepOptions struct {
	RecordFile string
	// Known is the new account as the steps before found it; the first one reads it whole and fills it in.
	Known *Mailbox

	ConnectFrom, ConnectTo func(ctx context.Context) (*imapx.Conn, error)
}

// Step copies what is new since the last one. With an error the next step begins at the same place again.
func (f *Follow) Step(ctx context.Context, o StepOptions) (*Result, error) {
	none := &Result{Refused: []string{}}
	from, err := readSince(ctx, o.ConnectFrom, f.Places)
	if err != nil {
		return none, err
	}
	places := from.places()
	from.Folders = slices.DeleteFunc(from.Folders, func(x *Folder) bool { return len(x.Mails) == 0 || !f.wants(x) })
	if len(from.Folders) == 0 {
		f.Places = places
		return none, nil
	}
	record, err := ReadRecord(o.RecordFile, f.From, f.To)
	if err != nil {
		return none, lang.Errorf("Protokoll der Übertragung nicht lesbar: %w", err)
	}
	copied := map[Key]bool{} // from whatever folder: it may have moved since
	for p := range record {
		copied[p.key] = true
	}
	to, err := readSince(ctx, o.ConnectTo, o.Known.places())
	if err != nil {
		return none, err
	}
	o.Known.add(to)
	rows := Plan(from, o.Known, f.Own, record)
	for _, r := range rows {
		r.missing = slices.DeleteFunc(r.missing, func(m Mail) bool { return copied[m.Key] })
		r.Missing, r.Bytes = len(r.missing), 0
		for _, m := range r.missing {
			r.Bytes += m.Size
		}
	}
	rows = slices.DeleteFunc(rows, func(r *Row) bool { return r.Missing == 0 })
	if len(rows) == 0 {
		f.Places = places
		return none, nil
	}
	res, err := Run(ctx, Options{From: from, To: o.Known, Rows: rows, RecordFile: o.RecordFile, FromName: f.From, ToName: f.To,
		ConnectFrom: o.ConnectFrom, ConnectTo: o.ConnectTo})
	if err == nil {
		f.Places = places
	}
	return res, err
}

// readSince connects and reads what came after the places. A folder that is not among them, or was made anew, is read whole.
func readSince(ctx context.Context, connect func(context.Context) (*imapx.Conn, error), places map[string]Place) (*Mailbox, error) {
	conn, err := connect(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Logout()
	return readFrom(ctx, conn, places, func(Progress) {})
}
