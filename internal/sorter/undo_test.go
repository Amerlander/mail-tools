package sorter

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"mail-tools/internal/imapx/imaptest"
	"mail-tools/internal/jsonx"
)

// Undo in packages: UndoRun finds the mails of a target folder together and moves them back with one command per package.

const undoneID = "2026-12-01T08:00:00.000Z"

// undoServer: a server with target folders and a log to fill.
type undoServer struct {
	*imaptest.Server
	t     *testing.T
	state string
}

func newUndoServer(t *testing.T, folders ...string) *undoServer {
	t.Helper()
	s := &undoServer{imaptest.Start(t, imaptest.Options{}), t, t.TempDir()}
	for _, f := range folders {
		s.Create(t, f)
	}
	return s
}

// put adds a mail with this Message-ID header (empty: none) to a folder.
func (s *undoServer) put(folder, id string) {
	s.t.Helper()
	if id != "" {
		id = "Message-ID: " + id + "\r\n"
	}
	s.Add(s.t, folder, id+"From: Mira Holt <mira@toepferei-holt.example>\r\nSubject: Hallo\r\n\r\nHallo\r\n")
}

// logged: the run moved a mail with this Message-ID (empty: none) from source to dest.
func (s *undoServer) logged(source, dest, id string) {
	s.t.Helper()
	var mid any
	if id != "" {
		mid = id
	}
	line := jsonx.NewObject().Set("runId", undoneID).Set("account", beispielKonto).Set("source", source).Set("dest", dest).
		Set("rule", "shop").Set("messageId", mid).Set("from", "").Set("subject", "Hallo")
	if err := appendLines(s.state, movesFile, []*jsonx.Object{line}); err != nil {
		s.t.Fatal(err)
	}
}

func (s *undoServer) counts(folders ...string) []int {
	s.t.Helper()
	var out []int
	for _, f := range folders {
		out = append(out, s.Count(s.t, f))
	}
	return out
}

// watchedMoves notes the size of each package; after is called behind each.
type watchedMoves struct {
	*IMAP
	sizes []int
	after func()
}

func (c *watchedMoves) Move(ctx context.Context, mailbox string, uids []uint32, dest string) error {
	err := c.IMAP.Move(ctx, mailbox, uids, dest)
	c.sizes = append(c.sizes, len(uids))
	if c.after != nil {
		c.after()
	}
	return err
}

func (c *watchedMoves) MoveBack(context.Context, string, string, string) (bool, error) {
	return false, errors.New("undo must not go mail by mail")
}

func TestUndoInPackages(t *testing.T) {
	s := newUndoServer(t, "Belege", "Lesen", "Anderswo")
	for i := range 450 {
		id := fmt.Sprintf("<beleg-%d@test.example>", i)
		s.logged("INBOX", "Belege", id)
		if i%100 == 7 { // five mails the owner moved on
			s.put("Anderswo", id)
		} else {
			s.put("Belege", id)
		}
	}
	s.put("Belege", "<fremd@test.example>") // not of the run
	s.put("Belege", "")
	s.logged("INBOX", "Belege", "") // it has no Message-ID
	for i := range 3 {              // few: searched one by one
		id := fmt.Sprintf("<news-%d@test.example>", i)
		s.logged("INBOX", "Lesen", id)
		if i > 0 {
			s.put("Lesen", id)
		}
	}
	s.put("Lesen", "<fremd-2@test.example>")

	c := &watchedMoves{IMAP: goConnect(t, s.Server)}
	var steps [][2]int
	u, err := UndoRun(context.Background(), c, s.state, beispielKonto, undoneID, func(done, total int) { steps = append(steps, [2]int{done, total}) })
	if len(u.Mails) != 447 || slices.Contains(u.Mails, "<beleg-7@test.example>") {
		t.Errorf("%d mails named", len(u.Mails))
	}
	if u.Mails = nil; err != nil || !reflect.DeepEqual(u, UndoResult{Total: 454, Restored: 447, NoID: 1}) {
		t.Fatalf("undo: %+v %v", u, err)
	}
	if got := s.counts("INBOX", "Belege", "Lesen", "Anderswo"); !slices.Equal(got, []int{447, 2, 1, 5}) {
		t.Errorf("INBOX, Belege, Lesen, Anderswo: %v", got)
	}
	if !slices.Equal(c.sizes, []int{200, 200, 45, 2}) {
		t.Errorf("packages: %v", c.sizes)
	}
	// First the mails that are gone, then package by package
	if want := [][2]int{{0, 453}, {5, 453}, {205, 453}, {405, 453}, {450, 453}, {451, 453}, {453, 453}}; !reflect.DeepEqual(steps, want) {
		t.Errorf("progress: %v, want %v", steps, want)
	}
	want := []string{`{"account":"` + beispielKonto + `","runId":"` + undoneID + `","total":453,"restored":447}`}
	if got := jsonlLines(t, filepath.Join(s.state, undoneFile), "at", "mails");!slices.Equal(got, want) {
		t.Errorf("undone.jsonl: %q", got)
	}
}

// Cancelled during the first package: it goes back whole, the run does not count as undone, and the next attempt brings back the rest. The log
// names the mails of both.
func TestUndoCancelled(t *testing.T) {
	s := newUndoServer(t, "Belege", "Lesen")
	for i := range 250 {
		id := fmt.Sprintf("<beleg-%d@test.example>", i)
		s.logged("INBOX", "Belege", id)
		s.put("Belege", id)
	}
	s.logged("INBOX", "Lesen", "<news@test.example>")
	s.put("Lesen", "<news@test.example>")

	ctx, cancel := context.WithCancel(context.Background())
	c := &watchedMoves{IMAP: goConnect(t, s.Server), after: cancel}
	u, err := UndoRun(ctx, c, s.state, beispielKonto, undoneID, nil)
	if !errors.Is(err, context.Canceled) || u.Restored != 200 || u.Total != 251 {
		t.Fatalf("cancelled: %+v %v", u, err)
	}
	if got := s.counts("INBOX", "Belege", "Lesen"); !slices.Equal(got, []int{200, 50, 1}) {
		t.Errorf("cancelled, INBOX, Belege, Lesen: %v", got)
	}
	undone := func() []undoneLine {
		t.Helper()
		got, err := readUndone(s.state)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := undone(); len(got) != 1 || !got[0].Partial || !slices.Equal(got[0].Mails, u.Mails) || len(u.Mails) != 200 {
		t.Errorf("undone.jsonl after cancelling: %d lines, %d mails", len(got), len(u.Mails))
	}
	if runs, err := ListRuns(s.state, 10); err != nil || len(runs) != 1 || runs[0].Undone != nil {
		t.Errorf("after cancelling: %+v %v", runs, err)
	}
	if got, err := UndoneRuns(s.state); err != nil || len(got) != 0 {
		t.Errorf("undone runs after cancelling: %v %v", got, err)
	}

	u, err = UndoRun(context.Background(), goConnect(t, s.Server), s.state, beispielKonto, undoneID, nil)
	if err != nil || u.Restored != 51 || u.Total != 251 {
		t.Errorf("second attempt: %+v %v", u, err)
	}
	if got := s.counts("INBOX", "Belege", "Lesen"); !slices.Equal(got, []int{251, 0, 0}) {
		t.Errorf("second attempt, INBOX, Belege, Lesen: %v", got)
	}
	if got := undone(); len(got) != 2 || got[1].Partial || len(got[1].Mails) != 51 {
		t.Errorf("undone.jsonl: %d lines", len(got))
	}
}

// A target folder deleted or renamed since counts like mails that are no longer there; all others go back.
func TestUndoMissingFolder(t *testing.T) {
	s := &undoServer{imaptest.Start(t, imaptest.Options{Deleted: "Shops"}), t, t.TempDir()}
	for _, f := range []string{"Belege", "Umbenannt", "Shops/Kleidung"} {
		s.Create(t, f)
	}
	for _, m := range [][2]string{{"Weg", "<weg-1@test.example>"}, {"Weg", "<weg-2@test.example>"}, {"Shops", "<shop@test.example>"},
		{"Belege", "<beleg-1@test.example>"}, {"Belege", "<beleg-2@test.example>"}, {"Belege", ""}} {
		s.logged("INBOX", m[0], m[1])
	}
	s.put("Umbenannt", "<weg-1@test.example>")
	s.put("Belege", "<beleg-1@test.example>")
	s.put("Belege", "<beleg-2@test.example>")
	s.put("Belege", "")

	var steps [][2]int
	u, err := UndoRun(context.Background(), goConnect(t, s.Server), s.state, beispielKonto, undoneID, func(done, total int) { steps = append(steps, [2]int{done, total}) })
	if err != nil || !reflect.DeepEqual(u, UndoResult{Total: 6, Restored: 2, NoID: 1, Mails: []string{"<beleg-1@test.example>", "<beleg-2@test.example>"}}) {
		t.Fatalf("undo: %+v %v", u, err)
	}
	if got := s.counts("INBOX", "Belege", "Umbenannt"); !slices.Equal(got, []int{2, 1, 1}) {
		t.Errorf("INBOX, Belege, Umbenannt: %v", got)
	}
	if want := [][2]int{{0, 5}, {2, 5}, {3, 5}, {5, 5}}; !reflect.DeepEqual(steps, want) {
		t.Errorf("progress: %v, want %v", steps, want)
	}
	runs, err := ListRuns(s.state, 10)
	if err != nil || len(runs) != 1 || runs[0].Count != 6 || runs[0].NoID != 1 || runs[0].Undone == nil || runs[0].Undone.Restored != 2 {
		t.Errorf("earlier runs: %+v %v", runs, err)
	}
}

// A mail whose original folder is gone goes into the inbox, which is noted; the folder is not made again.
func TestUndoMissingSource(t *testing.T) {
	s := &undoServer{imaptest.Start(t, imaptest.Options{Deleted: "Shops"}), t, t.TempDir()}
	for _, f := range []string{"Belege", "Lesen", "Shops/Kleidung"} {
		s.Create(t, f)
	}
	for _, m := range [][3]string{{"Lesen", "Belege", "<lesen-1@test.example>"}, {"Weg", "Belege", "<weg-1@test.example>"}, {"Weg", "Belege", "<weg-2@test.example>"},
		{"Lesen", "Belege", "<lesen-2@test.example>"}, {"Shops", "Belege", "<shop@test.example>"}, {"INBOX", "Belege", "<eingang@test.example>"},
		{"Weg", "INBOX", "<weg-3@test.example>"}, {"Weg", "Belege", ""}} {
		s.logged(m[0], m[1], m[2])
		s.put(m[1], m[2])
	}
	s.logged("Weg", "Belege", "<fort@test.example>") // no longer in its target folder
	s.put("Belege", "<weg-1@test.example>")          // a further copy goes along and does not count

	var last [2]int
	u, err := UndoRun(context.Background(), goConnect(t, s.Server), s.state, beispielKonto, undoneID, func(done, total int) { last = [2]int{done, total} })
	slices.Sort(u.Inbox)
	slices.Sort(u.Mails)
	if err != nil || !reflect.DeepEqual(u, UndoResult{Total: 9, Restored: 7, NoID: 1,
		Mails: []string{"<eingang@test.example>", "<lesen-1@test.example>", "<lesen-2@test.example>", "<shop@test.example>", "<weg-1@test.example>",
			"<weg-2@test.example>", "<weg-3@test.example>"},
		Inbox: []string{"<shop@test.example>", "<weg-1@test.example>", "<weg-2@test.example>", "<weg-3@test.example>"}}) {
		t.Fatalf("undo: %+v %v", u, err)
	}
	if got := s.counts("INBOX", "Lesen", "Belege"); !slices.Equal(got, []int{6, 2, 1}) {
		t.Errorf("INBOX, Lesen, Belege: %v", got)
	}
	folders, err := goConnect(t, s.Server).ListFolders(context.Background())
	if err != nil || hasFolder(folders, "Weg") || hasFolder(folders, "Shops") {
		t.Errorf("the folder was made again: %+v %v", folders, err)
	}
	if last != [2]int{8, 8} {
		t.Errorf("progress ends at %v", last)
	}
	want := []string{`{"account":"` + beispielKonto + `","runId":"` + undoneID + `","total":8,"restored":7,"inbox":4}`}
	if got := jsonlLines(t, filepath.Join(s.state, undoneFile), "at", "mails", "toInbox");!slices.Equal(got, want) {
		t.Errorf("undone.jsonl: %q", got)
	}
	runs, err := ListRuns(s.state, 10)
	if err != nil || len(runs) != 1 || runs[0].Count != 9 || runs[0].Undone == nil || runs[0].Undone.Restored != 7 || runs[0].Undone.Inbox != 4 {
		t.Errorf("earlier runs: %+v %v", runs, err)
	}
}

// unwritable: the folder is there, but the server takes no mail into it.
type unwritable struct {
	*IMAP
	folder string
}

func (c unwritable) Move(ctx context.Context, mailbox string, uids []uint32, dest string) error {
	if dest == c.folder {
		return errUnreadable
	}
	return c.IMAP.Move(ctx, mailbox, uids, dest)
}

// A folder that is there but refuses the mails is not gone: the undo ends, and the run does not count as undone.
func TestUndoUnwritableSource(t *testing.T) {
	s := newUndoServer(t, "Belege", "Lesen")
	for _, m := range [][2]string{{"Weg", "<weg@test.example>"}, {"Lesen", "<lesen@test.example>"}} {
		s.logged(m[0], "Belege", m[1])
		s.put("Belege", m[1])
	}
	u, err := UndoRun(context.Background(), unwritable{goConnect(t, s.Server), "Lesen"}, s.state, beispielKonto, undoneID, nil)
	if !errors.Is(err, errUnreadable) || u.Restored != 1 || s.Count(t, "Belege") != 1 {
		t.Errorf("undo: %+v %v", u, err)
	}
	if got, err := readUndone(s.state); err != nil || len(got) != 1 || !got[0].Partial || !slices.Equal(got[0].ToInbox, []string{"<weg@test.example>"}) {
		t.Errorf("undone.jsonl: %+v %v", got, err)
	}
}

// unreadable: the folder is there, but the server does not let it be read.
type unreadable struct {
	*IMAP
	folder string
}

var errUnreadable = errors.New("NO [NOPERM] Permission denied")

func (c unreadable) FindIDs(ctx context.Context, mailbox string, ids []string) (map[string][]uint32, error) {
	if mailbox == c.folder {
		return nil, errUnreadable
	}
	return c.IMAP.FindIDs(ctx, mailbox, ids)
}

// Any other error ends the undo without a note, also behind a folder that is gone.
func TestUndoUnreadableFolder(t *testing.T) {
	s := newUndoServer(t, "Belege", "Lesen")
	s.logged("INBOX", "Weg", "<weg@test.example>")
	for _, f := range []string{"Belege", "Lesen"} {
		s.logged("INBOX", f, "<"+f+"@test.example>")
		s.put(f, "<"+f+"@test.example>")
	}
	u, err := UndoRun(context.Background(), unreadable{goConnect(t, s.Server), "Belege"}, s.state, beispielKonto, undoneID, nil)
	if !errors.Is(err, errUnreadable) || !reflect.DeepEqual(u, UndoResult{Total: 3}) {
		t.Errorf("undo: %+v %v", u, err)
	}
	if got := jsonlLines(t, filepath.Join(s.state, undoneFile)); len(got) != 0 {
		t.Errorf("undone.jsonl: %q", got)
	}
}

// Several mails with one Message-ID in the target folder, with few mails (searched) and with many (the folder is read).
func TestUndoDuplicates(t *testing.T) {
	for _, others := range []int{0, searchedIDs + 5} {
		t.Run(fmt.Sprintf("%d others", others), func(t *testing.T) {
			s := newUndoServer(t, "Belege", "Lesen", "Alt")
			move := func(source, dest, id string) {
				s.logged(source, dest, id)
				s.put(dest, id)
			}
			for i := range others {
				move("INBOX", "Belege", fmt.Sprintf("<beleg-%d@test.example>", i))
			}
			// The run moved both copies, from two folders: each goes back to its own
			move("INBOX", "Belege", "<zwei@test.example>")
			move("Alt", "Belege", "<zwei@test.example>")
			// It moved one, and another copy lay there already: both go back, one counts
			s.put("Belege", "<einer@test.example>")
			move("INBOX", "Belege", "<einer@test.example>")
			// It moved two, one is gone since
			move("INBOX", "Belege", "<fort@test.example>")
			s.logged("INBOX", "Belege", "<fort@test.example>")
			// The same mail in another target folder
			move("INBOX", "Lesen", "<einer@test.example>")

			var last [2]int
			u, err := UndoRun(context.Background(), goConnect(t, s.Server), s.state, beispielKonto, undoneID, func(done, total int) { last = [2]int{done, total} })
			if len(u.Mails) != others+5 {
				t.Errorf("named: %q", u.Mails)
			}
			if u.Mails = nil; err != nil || !reflect.DeepEqual(u, UndoResult{Total: others + 6, Restored: others + 5}) {
				t.Errorf("undo: %+v %v", u, err)
			}
			if got := s.counts("INBOX", "Alt", "Belege", "Lesen"); !slices.Equal(got, []int{others + 5, 1, 0, 0}) {
				t.Errorf("INBOX, Alt, Belege, Lesen: %v", got)
			}
			if last != [2]int{others + 6, others + 6} {
				t.Errorf("progress ends at %v", last)
			}
		})
	}
}

// Both ways of finding mails agree, also on headers that are not just <id>, and on an empty folder.
func TestFindIDs(t *testing.T) {
	s := newUndoServer(t, "Belege", "Leer")
	for _, h := range []string{"<a@test.example>", "\r\n <gefaltet@test.example>", "<zusatz@test.example> (added by mail.example)",
		"ohne-klammern@test.example", "<a@test.example>", "<Umlaut-ü@test.example>", ""} {
		s.put("Belege", h)
	}
	ids := []string{"<a@test.example>", "<gefaltet@test.example>", "<zusatz@test.example>", "ohne-klammern@test.example", "<Umlaut-ü@test.example>", "<fehlt@test.example>"}
	want := map[string][]uint32{"<a@test.example>": {1, 5}, "<gefaltet@test.example>": {2}, "<zusatz@test.example>": {3},
		"ohne-klammern@test.example": {4}, "<Umlaut-ü@test.example>": {6}}
	many := slices.Clone(ids)
	for i := range searchedIDs {
		many = append(many, fmt.Sprintf("<fehlt-%d@test.example>", i))
	}
	c := goConnect(t, s.Server)
	for _, list := range [][]string{ids, many} {
		if got, err := c.FindIDs(context.Background(), "Belege", list); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%d IDs: %v %v, want %v", len(list), got, err, want)
		}
		if got, err := c.FindIDs(context.Background(), "Leer", list); err != nil || len(got) != 0 {
			t.Errorf("%d IDs in an empty folder: %v %v", len(list), got, err)
		}
	}
}
