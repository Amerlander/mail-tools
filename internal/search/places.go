package search

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"mail-tools/internal/rules"
	"mail-tools/internal/sendercheck"
)

// Where a provider that authnote.go does not know puts its note: the places learned from the mails of a mailbox (learn.go), and the
// file that keeps them. Why it is so: docs/plan/sender-check-plan.md, „Learned note“.

// PlacesFile: name of the file in the data folder
const PlacesFile = "sender-notes.json"

// Names in a note that go by the server of the Received line, because a provider may have many. Any other name stands for itself.
const (
	nameServer = "{server}" // the server's full name
	nameLabel  = "{label}"  // its short name, mx2f44 of mx2f44.netcup.net
	nameDomain = "{domain}" // any name in its domain
)

// Place of a provider's note in the header of a mail.
type Place struct {
	Name   string `json:"name"`            // in the note: nameServer, nameLabel, nameDomain or the name itself
	Server string `json:"server"`          // the provider's Received line is by this server or one in this domain
	Inner  bool   `json:"inner,omitempty"` // that line is the second one, on top stands one of an inner machine of the provider (Gmail)
	Below  bool   `json:"below,omitempty"` // the note may follow that line directly; else it stands above it, where no sender gets to
	Near   bool   `json:"near,omitempty"`  // Below: mails that another machine of the provider handed over carry it too
	First  string `json:"first"`           // the days it counts for, 2026-12-27 (UTC)
	Last   string `json:"last,omitempty"`  // "": still
}

// hop: who handed a mail over, by a Received line
type hop int

const (
	hopInner   hop = iota // the server itself or a machine in its own network
	hopNear               // another machine in the server's domain. The sender can cause that too, by the name it gives itself.
	hopOutside            // the mail came straight from outside
)

var (
	reBy   = regexp.MustCompile(`(?i)(?:^|\s)by\s`)
	reLMTP = regexp.MustCompile(`(?i)\swith\s+(?:UTF8)?LMTP`) // the last step into the mailbox
)

func hopOf(received string) hop {
	from := received
	if at := reBy.FindStringIndex(received); at != nil {
		if from = received[:at[0]]; reLMTP.MatchString(received[at[0]:]) {
			return hopInner
		}
	}
	if len(from) < 5 || !strings.EqualFold(from[:5], "from ") {
		return hopInner
	}
	by := receivedBy(received)
	inside, outside := false, false
	for _, w := range strings.FieldsFunc(strings.ToLower(from[5:]), func(r rune) bool { return strings.ContainsRune(" \t()[];,=", r) }) {
		if a, err := netip.ParseAddr(strings.TrimPrefix(w, "ipv6:")); err == nil {
			if a.IsPrivate() || a.IsLoopback() || a.IsLinkLocalUnicast() || a.IsUnspecified() {
				inside = true
			} else {
				outside = true
			}
			continue
		}
		if w == by || rules.OrgDomain(w) != "" && rules.OrgDomain(w) == rules.OrgDomain(by) {
			return hopNear
		}
	}
	if outside {
		return hopOutside
	}
	name := strings.ToLower(strings.Fields(from)[1]) // no address there, or only one of an inner network: the name decides
	if inside || rules.OrgDomain(name) == "" || strings.HasSuffix(name, ".localdomain") || strings.HasSuffix(name, ".localhost") {
		return hopInner
	}
	return hopOutside
}

// serverOf: what stands for the servers of a provider, their domain or, without one, the server itself; "" for a mere address.
func serverOf(by string) string {
	if _, err := netip.ParseAddr(by); err == nil || by == "" {
		return ""
	}
	if org := rules.OrgDomain(by); org != "" {
		return org
	}
	return by
}

// line: index of the provider's own Received line, the one written as the mail came in, -1 if it is not where it should be
func (p Place) line(h []headerLine) int {
	i := firstReceived(h)
	if i < 0 {
		return -1
	}
	if p.Inner {
		if hopOf(h[i].value) != hopInner {
			return -1
		}
		k := firstReceived(h[i+1:])
		if k < 0 {
			return -1
		}
		i += 1 + k
	}
	if serverOf(receivedBy(h[i].value)) != p.Server {
		return -1
	}
	return i
}

// named: does the note bear the provider's name, as its server by writes it?
func (p Place) named(l headerLine, by string) bool {
	if l.name != "authentication-results" {
		return false
	}
	id := strings.ToLower(noteID(l.value))
	switch p.Name {
	case nameServer:
		return id == by
	case nameLabel:
		label, _, _ := strings.Cut(by, ".")
		return id == label
	case nameDomain:
		return id != "" && serverOf(id) == serverOf(by)
	}
	return id == p.Name
}

// notes: the values of the notes that stand where only the provider can have put them
func (p Place) notes(h []headerLine) []string {
	i := p.line(h)
	if i < 0 {
		return nil
	}
	by := receivedBy(h[i].value)
	var out []string
	for _, l := range h[:i] {
		if p.named(l, by) {
			out = append(out, l.value)
		}
	}
	if out != nil || !p.Below {
		return out
	}
	// Below it only the first line is the provider's, and only if this server noted something about this mail at all
	if from := hopOf(h[i].value); from == hopInner || from == hopNear && !p.Near {
		return nil
	}
	for _, l := range h[i+1:] {
		if p.named(l, by) {
			return []string{l.value}
		}
		if l.name != "received-spf" {
			break
		}
	}
	return nil
}

// wrote: a note with the provider's name, anywhere in the mail h
func (p Place) wrote(h []headerLine, l headerLine) bool {
	i := p.line(h)
	if i < 0 {
		i = firstReceived(h) // on a detour within the provider
	}
	return i >= 0 && serverOf(receivedBy(h[i].value)) == p.Server && p.named(l, receivedBy(h[i].value))
}

// same place, whatever the time
func (p Place) same(q Place) bool {
	return p.Name == q.Name && p.Server == q.Server && p.Inner == q.Inner && p.Below == q.Below
}

func dayOf(t time.Time) string { return t.UTC().Format(time.DateOnly) }

// learnedProvider: nil without a place
func learnedProvider(places []Place, h []headerLine) *provider {
	if len(places) == 0 {
		return nil
	}
	return &provider{
		wrote: func(l headerLine) bool {
			return slices.ContainsFunc(places, func(p Place) bool { return p.wrote(h, l) })
		},
		trusted: func(h []headerLine) []string {
			for _, p := range places {
				if notes := p.notes(h); notes != nil {
					return notes
				}
			}
			return nil
		},
	}
}

// --- The file

// States of a mailbox. Without one nobody has looked yet.
const (
	NotesLearned = "learned" // the provider's note counts
	NotesNone    = "none"    // it writes none, or none that can be trusted
	NotesFew     = "few"     // too few mails to tell
)

// Learned is what is known about the notes in a mailbox.
type Learned struct {
	State  string  `json:"state"`
	Day    string  `json:"day"`              // when it was last looked at, 2026-12-27
	Places []Place `json:"places,omitempty"` // the newest last; earlier ones stay valid for their time
}

// at: the places that count for a mail delivered then
func (l Learned) at(t time.Time) []Place {
	day := dayOf(t)
	var out []Place
	for _, p := range l.Places {
		if p.First <= day && (p.Last == "" || day <= p.Last) {
			out = append(out, p)
		}
	}
	return out
}

// open: the place that counts for new mails, nil without one
func (l *Learned) open() *Place {
	if n := len(l.Places); n > 0 && l.Places[n-1].Last == "" {
		return &l.Places[n-1]
	}
	return nil
}

// trace puts what Place.history found in the backup in the place of the open one, and of what was known about those times.
func (l *Learned) trace(found []Place) {
	keep := slices.DeleteFunc(l.Places[:len(l.Places)-1], func(p Place) bool {
		return slices.ContainsFunc(found, func(q Place) bool { return p.same(q) && p.First <= cmp.Or(q.Last, "9") && q.First <= p.Last })
	})
	l.Places = append(slices.Clone(keep), found...)
}

// PlaceStore keeps the places in a file, without addresses. Safe for several goroutines.
type PlaceStore struct {
	file string

	mu    sync.Mutex
	mtime time.Time
	size  int64
	boxes map[string]Learned
}

// OpenPlaces does not read the file yet; it need not exist.
func OpenPlaces(file string) *PlaceStore { return &PlaceStore{file: file, boxes: map[string]Learned{}} }

// Get: what is known about the mailbox of an account, the zero value if nobody has looked yet
func (s *PlaceStore) Get(account string) (Learned, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.refresh(); err != nil {
		return Learned{}, err
	}
	l := s.boxes[sendercheck.MailboxHash(account)]
	l.Places = slices.Clone(l.Places)
	return l, nil
}

// Put replaces it.
func (s *PlaceStore) Put(account string, l Learned) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.refresh(); err != nil {
		return err
	}
	s.boxes[sendercheck.MailboxHash(account)] = l
	b, err := json.MarshalIndent(map[string]any{"mailboxes": s.boxes}, "", "  ")
	if err != nil {
		return err
	}
	s.mtime = time.Time{} // read again, whatever becomes of the file
	if err := os.MkdirAll(filepath.Dir(s.file), 0o755); err != nil {
		return err
	}
	tmp := fmt.Sprintf("%s.%d.tmp", s.file, os.Getpid())
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.file)
}

func (s *PlaceStore) refresh() error {
	fi, err := os.Stat(s.file)
	if errors.Is(err, fs.ErrNotExist) {
		s.mtime, s.size, s.boxes = time.Time{}, 0, map[string]Learned{}
		return nil
	}
	if err != nil {
		return err
	}
	if fi.ModTime().Equal(s.mtime) && fi.Size() == s.size {
		return nil
	}
	b, err := os.ReadFile(s.file)
	if err != nil {
		return err
	}
	var f struct {
		Mailboxes map[string]Learned `json:"mailboxes"`
	}
	if json.Unmarshal(b, &f) != nil || f.Mailboxes == nil { // damaged: nothing is known, and it is learned again
		f.Mailboxes = map[string]Learned{}
	}
	s.mtime, s.size, s.boxes = fi.ModTime(), fi.Size(), f.Mailboxes
	return nil
}
