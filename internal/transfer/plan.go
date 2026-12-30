package transfer

import (
	"slices"
	"strings"

	"mail-tools/internal/lang"
	"mail-tools/internal/rules"
)

// Row says for one folder of the old account where its mails go and how many are missing there.
type Row struct {
	From    string `json:"from"`           // path in the old account
	Name    string `json:"name"`           // the same to show, levels separated by " / "
	To      string `json:"to"`             // path in the new account
	ToName  string `json:"toName"`         //
	Kind    string `json:"kind,omitempty"` // of the folder in the old account
	New     bool   `json:"new"`            // To does not exist yet
	Total   int    `json:"total"`          // mails in the folder
	Present int    `json:"present"`        // already in the new account
	Gone    int    `json:"gone"`           // copied earlier and no longer there, so probably deleted by the owner
	Missing int    `json:"missing"`
	Bytes   int64  `json:"bytes"` // of the missing ones
	Aside   bool   `json:"aside"` // trash and spam: only if asked for

	GoneBytes int64 `json:"goneBytes"`

	folder        *Folder
	missing, gone []Mail
}

// Plan compares the two accounts. own: the folder in the new account that takes everything, with the old folders below it;
// "": into the same folders, Inbox into Inbox and Sent into Sent. Folders without mails are left out. The order is the one of
// the old account, with inbox, sent, drafts and archive first, trash and spam last.
//
// Each mail in the new account counts for one mail in the old one: of two copies in two folders, both arrive.
func Plan(from, to *Mailbox, own string, done Record) []*Row {
	t := newTargets(to, own)
	inFolder := map[string]map[Key]int{} // by path
	inGroup := map[string]map[Key]int{}
	groups := map[string]string{}
	add := func(m map[string]map[Key]int, name string, k Key) {
		if m[name] == nil {
			m[name] = map[Key]int{}
		}
		m[name][k]++
	}
	for _, f := range to.Folders {
		groups[f.Path] = f.group
		for _, m := range f.Mails {
			add(inFolder, f.Path, m.Key)
			add(inGroup, f.group, m.Key)
		}
	}
	rows := []*Row{}
	for _, f := range from.Folders {
		if len(f.Mails) == 0 {
			continue
		}
		path, segments := t.path(f)
		rows = append(rows, &Row{From: f.Path, Name: show(f.Kind, f.Segments), To: path, ToName: show("", segments), Kind: f.Kind, New: !t.known[path],
			Total: len(f.Mails), Aside: aside(f.group), folder: f})
	}
	slices.SortStableFunc(rows, func(a, b *Row) int { return rank(a) - rank(b) })
	// First the mails that are in the very folder they belong to, then those that lie elsewhere
	for _, r := range rows {
		for _, m := range r.folder.Mails {
			if inFolder[r.To][m.Key] > 0 {
				inFolder[r.To][m.Key]--
				inGroup[groups[r.To]][m.Key]--
				r.Present++
			} else {
				r.missing = append(r.missing, m)
			}
		}
	}
	for _, r := range rows {
		var missing []Mail
		for _, m := range r.missing {
			switch g := inGroup[r.folder.group]; {
			case g[m.Key] > 0:
				g[m.Key]--
				r.Present++
			case done[place{r.From, m.Key}]:
				r.gone = append(r.gone, m)
				r.GoneBytes += m.Size
			default:
				missing = append(missing, m)
				r.Bytes += m.Size
			}
		}
		r.missing = missing
		r.Missing, r.Gone = len(missing), len(r.gone)
	}
	return rows
}

func rank(r *Row) int {
	if r.Aside {
		return 9
	}
	if i := slices.Index([]string{Inbox, Sent, Drafts, Archive, All}, r.Kind); i >= 0 {
		return i
	}
	return 8
}

const (
	inboxName   = "Posteingang"
	archiveName = "Archiv"
)

// show: how the interface names a folder.
func show(kind string, segments []string) string {
	if kind == Inbox || len(segments) == 1 && segments[0] == "INBOX" {
		return lang.Word(inboxName)
	}
	return strings.Join(segments, " / ")
}

// targets finds the place of a folder in the new account.
type targets struct {
	mb     *Mailbox
	own    string
	kinds  map[string]*Folder
	byName map[string]*Folder // by the folded segments
	known  map[string]bool    // paths that can take mails
}

func newTargets(mb *Mailbox, own string) *targets {
	t := &targets{mb: mb, own: mb.clean(own), kinds: map[string]*Folder{}, byName: map[string]*Folder{}, known: map[string]bool{}}
	for _, f := range mb.Folders {
		if f.Kind == All {
			continue
		}
		t.known[f.Path] = true
		t.byName[fold(f.Segments)] = f
		if f.Kind != "" && t.kinds[f.Kind] == nil {
			t.kinds[f.Kind] = f
		}
	}
	return t
}

func fold(segments []string) string { return rules.JSLower(strings.Join(segments, "\x00")) }

func (t *targets) path(f *Folder) (path string, segments []string) {
	if t.own != "" {
		s := []string{t.own}
		switch f.Kind {
		case Inbox:
			s = append(s, inboxName)
			if name := lang.Word(inboxName); t.byName[fold(s)] == nil { // the one a copy made before the language was changed stays the one
				s[1] = name
			}
		default:
			for _, x := range f.Segments {
				s = append(s, t.mb.clean(x))
			}
		}
		return t.named(s)
	}
	switch f.Kind {
	case Inbox:
		return "INBOX", []string{"INBOX"}
	case All:
		if a := t.kinds[Archive]; a != nil {
			return a.Path, a.Segments
		}
		return t.named([]string{archiveName})
	case "":
	default:
		if x := t.kinds[f.Kind]; x != nil {
			return x.Path, x.Segments
		}
	}
	return t.below(f.Segments)
}

// below: the folder with these names; one below Sent, say, comes below the folder that is Sent there.
func (t *targets) below(segments []string) (string, []string) {
	var s []string
	for i, x := range segments {
		if i == 0 && len(segments) > 1 {
			if k := t.kinds[kindByName(x)]; k != nil {
				s = slices.Clone(k.Segments)
				continue
			}
		}
		s = append(s, t.mb.clean(x))
	}
	return t.named(s)
}

// named: an existing folder of these names, in whatever case, else the path of a new one.
func (t *targets) named(segments []string) (string, []string) {
	if f := t.byName[fold(segments)]; f != nil {
		return f.Path, f.Segments
	}
	// Below an existing folder in its spelling
	for i := len(segments) - 1; i > 0; i-- {
		if f := t.byName[fold(segments[:i])]; f != nil {
			segments = append(slices.Clone(f.Segments), segments[i:]...)
			return f.Path + t.mb.delimiter + strings.Join(segments[i:], t.mb.delimiter), segments
		}
	}
	return t.mb.prefix + strings.Join(segments, t.mb.delimiter), segments
}

// clean: a folder name the server takes for one level. What separates the levels there, and control characters and
// wildcards, become "-".
func (mb *Mailbox) clean(name string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f || strings.ContainsRune(`*%\`, r) || strings.ContainsRune(mb.delimiter, r) {
			return '-'
		}
		return r
	}, name))
}
