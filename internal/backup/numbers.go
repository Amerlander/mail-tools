package backup

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/emersion/go-imap/v2"
)

// Do the numbers of a server do what the fast sync (sync.go) expects of them? The check only reads (`mail-tools numbers`): it reads the numbers of
// every folder, signs in again and compares, and after the owner moved an old mail by hand it looks for the number the mail got. Like the other
// commands it speaks German only.

// Numbers of an account: by the path of the folder.
type Numbers struct {
	Folders map[string]*FolderNumbers
	order   []string // as a sync reads them
	list    []*imap.ListData
}

// FolderNumbers of one folder. Next: the number the server announces for the next mail, 0 if it does not.
type FolderNumbers struct {
	Validity, Next uint32
	Mails          []Head // ascending
}

func (f *FolderNumbers) last() uint32 {
	if len(f.Mails) == 0 {
		return 0
	}
	return f.Mails[len(f.Mails)-1].UID
}

// Mails in all folders.
func (n *Numbers) Mails() int {
	sum := 0
	for _, f := range n.Folders {
		sum += len(f.Mails)
	}
	return sum
}

// ReadNumbers reads the header lines of all mails. progress may be nil.
func ReadNumbers(ctx context.Context, c Client, progress func(folder string)) (*Numbers, error) {
	list, err := c.Mailboxes(ctx)
	if err != nil {
		return nil, err
	}
	n := &Numbers{Folders: map[string]*FolderNumbers{}, list: list}
	for _, mb := range mailboxOrder(list) {
		if mb.skip {
			continue
		}
		if progress != nil {
			progress(mb.path)
		}
		f := &FolderNumbers{}
		if f.Validity, f.Next, err = c.Open(ctx, mb.path); err != nil {
			return nil, checkError(ctx, mb.path, err)
		}
		if f.Mails, err = c.Heads(ctx, mb.path, HeadQuery{First: 1, headFields: headFields{Arrived: true}}); err != nil {
			return nil, checkError(ctx, mb.path, err)
		}
		n.Folders[mb.path] = f
		n.order = append(n.order, mb.path)
	}
	return n, nil
}

// NumbersProblem: what a sync by the numbers would trip over.
type NumbersProblem struct{ Folder, Text string }

// NewNumber: a mail that lay in another folder before, and what number it got where it lies now.
type NewNumber struct {
	From, To string
	Was, Is  uint32
	Arrived  time.Time
	View     bool // To is a view over other folders (Gmail: „Markiert“)
}

// NumbersChange: what happened between two looks.
type NumbersChange struct {
	Problems []NumbersProblem
	Came     int         // new mails, those of Moved among them
	Moved    []NewNumber // known before from another folder
	// Unseen: mails that left a folder and got no new number anywhere, although they still lie in another one. The fast sync does not see that.
	Unseen []NewNumber // Is is the number they had there all along
}

// Since compares with an earlier look.
func (n *Numbers) Since(before *Numbers) NumbersChange {
	var out NumbersChange
	problem := func(folder, text string) { out.Problems = append(out.Problems, NumbersProblem{folder, text}) }
	views := map[string]bool{}
	for _, mb := range mailboxOrder(n.list) {
		views[mb.path] = mb.rang > 0
	}
	type spot struct {
		folder string
		Head
	}
	was, is, gone, came := map[string][]spot{}, map[string][]spot{}, map[string][]spot{}, map[string]bool{}
	for _, folder := range before.order {
		for _, h := range before.Folders[folder].Mails {
			was[h.Key] = append(was[h.Key], spot{folder, h})
		}
	}
	for _, folder := range n.order {
		now, old := n.Folders[folder], before.Folders[folder]
		if now.Next > 0 && now.last() >= now.Next {
			problem(folder, fmt.Sprintf("Der Server nennt %d als nächste Nummer, es gibt aber schon die %d.", now.Next, now.last()))
		}
		if old != nil && old.Validity != now.Validity {
			problem(folder, fmt.Sprintf("Der Server hat den Ordner neu nummeriert (vorher %d, jetzt %d).", old.Validity, now.Validity))
			continue
		}
		had, has := map[uint32]Head{}, map[uint32]bool{}
		if old != nil {
			if now.Next > 0 && now.Next < old.Next {
				problem(folder, fmt.Sprintf("Die nächste Nummer ist kleiner geworden (vorher %d, jetzt %d).", old.Next, now.Next))
			}
			for _, h := range old.Mails {
				had[h.UID] = h
			}
		}
		for _, h := range now.Mails {
			has[h.UID] = true
			is[h.Key] = append(is[h.Key], spot{folder, h})
			if o, ok := had[h.UID]; ok {
				if o.Key != h.Key {
					problem(folder, fmt.Sprintf("Unter der Nummer %d liegt jetzt eine andere Mail.", h.UID))
				}
				continue
			}
			if old != nil && (h.UID <= old.last() || h.UID < old.Next) {
				problem(folder, fmt.Sprintf("Eine neue Mail hat die Nummer %d bekommen, erwartet war mindestens %d.", h.UID, max(old.Next, old.last()+1)))
			}
			out.Came++
			came[h.Key] = true
			for _, w := range was[h.Key] {
				if w.folder != folder && !views[w.folder] {
					out.Moved = append(out.Moved, NewNumber{w.folder, folder, w.UID, h.UID, h.Arrived, views[folder]})
					break
				}
			}
		}
		for uid, h := range had {
			if !has[uid] {
				gone[h.Key] = append(gone[h.Key], spot{folder, h})
			}
		}
	}
	for key, list := range gone {
		// Gone from a view only (Gmail takes „Wichtig“ off by itself), the mail lies where it lay
		i := slices.IndexFunc(list, func(s spot) bool { return !views[s.folder] })
		if i >= 0 && len(is[key]) > 0 && !came[key] {
			g, there := list[i], is[key][0]
			out.Unseen = append(out.Unseen, NewNumber{g.folder, there.folder, g.UID, there.UID, there.Arrived, views[there.folder]})
		}
	}
	slices.SortFunc(out.Unseen, func(a, b NewNumber) int { return int(a.Was) - int(b.Was) })
	return out
}
