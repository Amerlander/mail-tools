package backup

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"mail-tools/internal/accounts"
	"mail-tools/internal/imapx"
	"mail-tools/internal/lang"
	"mail-tools/internal/mailparse"
)

// The deletion period (accounts.Backup.ServerMonths): what is older goes from the server, to free space there, and stays in the backup. It is the last step
// of a full match (match.go), and only of one that got to its end: then the backup has every mail in its place, and what somebody else deleted is known. With
// „Backup sortieren“ nothing is matched. There a run that looked at every mail comes before it, once a week.
//
// Old is a mail by its Date line and by the day it arrived. A new one that claims to be from 1998 stays.
//
// The owner cannot get a mail back from the server that this deletes, so nothing is taken for granted. Each mail is loaded whole and compared with the file
// in the backup, which has to be the one that was recorded when it was saved (filestate.go), here or in the second copy:
//
//   - some senders use a Message-ID twice, and the backup has only the first of these mails;
//   - some servers write the source anew at every fetch. So it is enough if the date and all that a reader sees are the same.
//
// Any doubt keeps the mail on the server, and the next run looks again. Right before the deletion the server is asked once more for the star and whether the
// mail still is in its folder, and the settings whether the period still holds. The mail is written down before it goes (gone.go), so that no match takes it
// for one the owner deleted, whatever breaks off in between.

// ClearState is where the deletion period of an account stands, in its MatchState.
type ClearState struct {
	Months  int       `json:"months,omitempty"` // the period of the last deletion that got to its end; 0: none did since the period was set
	At      string    `json:"at,omitempty"`     // when mails were last deleted, or there was nothing to delete
	Before  string    `json:"before,omitempty"` // YYYY-MM-DD: what was older went
	N       int       `json:"n,omitempty"`
	Kept    ClearKept `json:"kept,omitzero"`
	TriedAt string    `json:"triedAt,omitempty"` // one since then that did not get to its end
	Error   string    `json:"error,omitempty"`   // why, "": it was cancelled
}

// ClearKept: how many old mails stay on the server, and why.
type ClearKept struct {
	Starred  int `json:"starred,omitempty"`
	Restored int `json:"restored,omitempty"` // put back from the backup
	Away     int `json:"away,omitempty"`     // only in the second copy, which is out of reach
	Unproven int `json:"unproven,omitempty"` // the backup has no file of it that is as it was recorded
	Other    int `json:"other,omitempty"`    // the backup has another mail under its Message-ID
}

// Cleared: what the deletion period did in a run.
type Cleared struct {
	Before string    `json:"before"`
	N      int       `json:"n"`
	Kept   ClearKept `json:"kept"`
	Error  string    `json:"error,omitempty"` // why it did not begin, or not get to its end
}

// clears: does this account have a deletion period that may be followed? Gmail has every mail in „Alle Nachrichten“ as well: deleting it there takes it out of
// the whole mailbox, and from another folder only the label.
func clears(k accounts.Account) bool {
	return k.Backup.ServerMonths > 0 && k.Backup.Enabled && MayClear(k)
}

// MayClear: can this account have a deletion period at all?
func MayClear(k accounts.Account) bool { return !reGmailHost.MatchString(k.Imap.Host) }

// NewPeriod: the owner switched the period on or off, or chose another one. What is old by it goes with the next sync.
func NewPeriod(dataDir string, k accounts.Account) error {
	m, err := ReadMatch(dataDir, k)
	if err != nil || m.Clear == (ClearState{}) {
		return err
	}
	return changeMatch(dataDir, k, func(m *MatchState) { m.Clear = ClearState{} })
}

func lately(at string, now time.Time) bool {
	t, ok := parseISO(at)
	return ok && now.Before(t.Add(matchRetry)) && !now.Before(t)
}

// waits: the question the owner has to answer before anything is deleted. One left over from another method counts for nothing where nothing is matched.
func (m MatchState) waits(k accounts.Account) string {
	switch {
	case !Matches(k):
	case m.Preview != nil:
		return "preview"
	case m.Missing != nil && m.Missing.Accepted == 0:
		return "missing"
	}
	return ""
}

// clearDue: does a deletion go along with the next sync, although no match is due? A new or shorter period does not wait for one, and what broke off is
// tried again after a day.
func (m MatchState) clearDue(k accounts.Account, now time.Time) bool {
	c := m.Clear
	if !clears(k) || m.waits(k) != "" || Matches(k) && lately(m.TriedAt, now) || lately(c.TriedAt, now) {
		return false
	}
	if c.Months == 0 || k.Backup.ServerMonths < c.Months || c.TriedAt != "" {
		return true
	}
	return !Matches(k) && MatchState{MatchedAt: c.At}.Due(accounts.MatchWeek, now)
}

// --- What is old

// OldMails: what a period would delete, for the question before it is switched on.
type OldMails struct {
	Before   string `json:"before"`
	N        int    `json:"n"`        // would go, as far as the backup proves to have them
	Starred  int    `json:"starred"`  // old too, and stay
	Restored int    `json:"restored"` // the same
}

// CountOld only reads.
func CountOld(ctx context.Context, conn *imapx.Conn, dataDir string, k accounts.Account, months int, now time.Time) (OldMails, error) {
	c := &clearing{conn: &IMAPClient{Conn: conn}, out: &Cleared{}}
	n := OldMails{}
	err := c.begin(dataDir, k.Name, months, now)
	if err == nil {
		err = c.folders(ctx, func(_ context.Context, _ mailboxInfo, _ uint32, old []Head) error {
			n.N += len(old)
			return nil
		})
	}
	n.Before, n.Starred, n.Restored = c.out.Before, c.out.Kept.Starred, c.out.Kept.Restored
	return n, err
}

// clearing: a deletion at work.
type clearing struct {
	conn     *IMAPClient
	limit    time.Time
	restored *Restored
	side     folderSide
	out      *Cleared
	events   Events

	dataDir, account string
	index            *Index
	states           *States
	copyAway         func() bool // the second copy cannot be read now
	holds            func() bool // the settings still say so
}

func (c *clearing) begin(dataDir, account string, months int, now time.Time) (err error) {
	c.out.Before = DeleteCutoffFor(months, now)
	c.limit, _ = atMidnight(c.out.Before)
	c.dataDir, c.account = dataDir, account
	if c.restored, err = ReadRestored(dataDir, account); err != nil {
		return lang.Errorf("Protokoll der wiederhergestellten Mails nicht lesbar, deshalb nichts gelöscht: %w", err)
	}
	return nil
}

// folders tells the old mails of every folder that may go by what the server says of them, and counts the others. Views over other folders are left out:
// deleted there, a mail would be gone from its folder too, starred or not.
func (c *clearing) folders(ctx context.Context, each func(ctx context.Context, mb mailboxInfo, validity uint32, old []Head) error) error {
	list, err := c.conn.Mailboxes(ctx)
	if err != nil {
		return checkError(ctx, "", err)
	}
	c.side = sideOf(list)
	boxes := slices.DeleteFunc(mailboxOrder(list), func(mb mailboxInfo) bool { return mb.skip || mb.rang > 0 })
	for i, mb := range boxes {
		c.events.progress(i, len(boxes), lang.T("Ordner %d von %d", i+1, len(boxes))+" | "+mb.path)
		validity, err := c.conn.Reopen(ctx, mb.path)
		var heads []Head
		if err == nil {
			heads, err = c.conn.arrivedBefore(ctx, c.limit)
		}
		if err != nil {
			return checkError(ctx, mb.path, err)
		}
		var old []Head
		for _, h := range heads {
			switch {
			case h.Key == "" || !h.Arrived.Before(c.limit) || h.Date.IsZero() || !h.Date.Before(c.limit):
			case c.restored.folders[mb.path] || c.restored.keys[h.Key]:
				c.out.Kept.Restored++
			case h.Flagged:
				c.out.Kept.Starred++
			default:
				old = append(old, h)
			}
		}
		if len(old) == 0 {
			continue
		}
		if err := each(ctx, mb, validity, old); err != nil {
			return err
		}
	}
	return nil
}

// arrivedBefore reads the header lines of the mails in the open folder that may have arrived before the limit. The server counts in whole days, in whatever
// time zone it likes, so Head.Arrived decides. One the search leaves out waits for the next time.
func (c *IMAPClient) arrivedBefore(ctx context.Context, limit time.Time) ([]Head, error) {
	var uids []uint32
	err := c.Do(ctx, true, func(cl *imapclient.Client) error {
		data, err := cl.UIDSearch(&imap.SearchCriteria{Before: limit.AddDate(0, 0, 2)}, nil).Wait()
		if err == nil {
			for _, u := range data.AllUIDs() {
				uids = append(uids, uint32(u))
			}
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	slices.Sort(uids)
	var out []Head
	for part := range slices.Chunk(uids, deleteBatch) {
		if err := readHeads(ctx, c.Conn, uidSet(part), headFields{Arrived: true, Date: true, Flags: true}, func(h Head) { out = append(out, h) }); err != nil {
			return nil, err
		}
	}
	slices.SortFunc(out, func(a, b Head) int { return int(int64(a.UID) - int64(b.UID)) })
	return out, nil
}

// --- Is it in the backup?

// evidence: what the backup can say about a mail, the better the higher.
type evidence int

const (
	unproven evidence = iota // no file, a damaged one, or nothing was recorded to compare it with
	another                  // another mail under the same Message-ID
	outOfReach
	proven
)

// saved: does the backup provably have this very mail?
func (c *clearing) saved(m *Message, key string) evidence {
	v := versionOf(m, key, true)
	found := unproven
	e, ok := c.index.Get(key)
	if ok {
		if found = c.at(e.Path, m, v); found == proven {
			return proven
		}
	}
	if p := c.index.versionAt(v, m); p != "" && !(ok && samePath(p, e.Path)) { // a draft of it, or one in the trash
		found = max(found, c.at(p, m, v))
	}
	return found
}

// at: is this mail the one that lies in that folder of the backup, and is that undamaged?
func (c *clearing) at(p string, m *Message, v version) evidence {
	recorded, ok := c.states.Get(p)
	name := recorded.eml()
	want, has := recorded.file(name)
	if !ok || !has {
		return unproven
	}
	var b []byte
	var err error
	if _, cold := c.index.Cold(Entry{Path: p}); cold {
		if b, err = c.index.ReadCold(p + "/" + name); err != nil && c.copyAway() {
			return outOfReach
		}
	} else {
		b, err = os.ReadFile(filepath.Join(c.index.Abs(Entry{Path: p}), filepath.FromSlash(name)))
	}
	if err != nil || int64(len(b)) != want.Size || checksum(b) != want.Sum {
		return unproven
	}
	if bytes.Equal(toCRLF(b), toCRLF(m.Source)) {
		return proven
	}
	here, err := mailparse.Parse(b, mailparse.Options{})
	if err == nil && KeyForMail(b, here.MessageID) == v.key && here.HasDate && here.Date.Equal(m.Mail.Date) && shownContent(here) == v.shown {
		return proven
	}
	return another
}

// --- Deleting

// folder deletes the old mails of a folder that the backup provably has.
func (c *clearing) folder(ctx context.Context, mb mailboxInfo, validity uint32, old []Head) error {
	for part := range slices.Chunk(old, fetchBatch) {
		var uids, ready []uint32
		keys := map[uint32]string{}
		for _, h := range part {
			uids = append(uids, h.UID)
		}
		err := c.conn.Load(ctx, mb.path, uids, func(uid uint32, src []byte) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			mail, err := mailparse.Parse(src, mailparse.Options{})
			if err != nil {
				c.out.Kept.Unproven++
				return nil
			}
			m := c.side.message(mb, uid, src)
			m.Mail = mail
			key := KeyForMail(src, mail.MessageID)
			switch {
			case c.restored.Has(m): // without a Message-ID its header lines did not say so
				c.out.Kept.Restored++
				return nil
			case !mail.HasDate || mail.DateInvalid || !mail.Date.Before(c.limit):
				return nil
			}
			switch c.saved(m, key) {
			case proven:
				ready, keys[uid] = append(ready, uid), key
			case outOfReach:
				c.out.Kept.Away++
			case another:
				c.out.Kept.Other++
			default:
				c.out.Kept.Unproven++
			}
			return nil
		})
		if err == nil {
			err = c.delete(ctx, mb.path, validity, ready, keys)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// delete takes these mails off the server, but for those that have a star by now or lie elsewhere.
func (c *clearing) delete(ctx context.Context, mailbox string, validity uint32, uids []uint32, keys map[uint32]string) error {
	if len(uids) == 0 {
		return nil
	}
	now, err := c.conn.Select(ctx, mailbox, false)
	if err != nil {
		return err
	}
	if now != validity {
		return lang.Error("der Server hat die Mails neu nummeriert")
	}
	flags, err := c.conn.flags(ctx, uids)
	if err != nil {
		return err
	}
	var going []uint32
	var lines []goneLine
	for _, u := range uids {
		is, there := flags[u]
		switch {
		case !there:
		case isFlagged(is):
			c.out.Kept.Starred++
		default:
			going, lines = append(going, u), append(lines, goneLine{Key: keys[u], Folder: mailbox})
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if !c.holds() {
		return lang.Error("die Einstellungen des Postfachs haben sich inzwischen geändert")
	}
	if len(going) == 0 {
		return nil
	}
	if err := writeGone(DeletedFileFor(c.dataDir, c.account), lines); err != nil {
		return lang.Errorf("Es lässt sich nicht vermerken, was gelöscht wird: %w", err)
	}
	n, err := c.conn.DeleteByUID(ctx, mailbox, going)
	c.out.N += n
	return err
}

func isFlagged(flags []imap.Flag) bool {
	return slices.ContainsFunc(flags, func(f imap.Flag) bool { return strings.EqualFold(string(f), string(imap.FlagFlagged)) })
}

// flags of these mails in the open folder. One that is not in it any more is not in the result.
func (c *IMAPClient) flags(ctx context.Context, uids []uint32) (map[uint32][]imap.Flag, error) {
	out := map[uint32][]imap.Flag{}
	err := c.FetchEach(ctx, uidSet(uids), &imap.FetchOptions{UID: true, Flags: true}, func(m *imapclient.FetchMessageBuffer) {
		out[uint32(m.UID)] = m.Flags
	})
	return out, err
}

// clear is the last step of a run in which everything was matched. nil: this account has no period.
func (s *Service) clear(ctx context.Context, dataDir string, k accounts.Account, o AccountOptions) *Cleared {
	if !clears(k) {
		return nil
	}
	o.Events.phase("loeschen")
	c := &clearing{out: &Cleared{}, events: o.Events, holds: func() bool { return s.stillClears(k) }, copyAway: func() bool { return s.c.Upkeep.CopyError() != nil }}
	err := func() error {
		if err := c.begin(dataDir, k.Name, k.Backup.ServerMonths, s.c.Now()); err != nil {
			return err
		}
		var err error
		if c.index, err = OpenIndex(ctx, IndexFileFor(dataDir, k.Name), filepath.Join(dataDir, k.Name), o.Events.Log, false); err != nil {
			return err
		}
		cold, err := loadCold(dataDir, k.Name)
		if err == nil {
			err = c.index.AdoptCold(cold)
		}
		if err == nil {
			c.states, err = LoadStates(StatesFileFor(dataDir, k.Name))
		}
		if err != nil {
			return err
		}
		defer c.states.Close()
		c.index.ReadCold = s.c.Upkeep.coldReader(k.Name)
		conn, err := s.c.Dial(ctx, k.Imap, o.Password, imapx.Delete)
		if err != nil {
			return err
		}
		defer conn.Logout()
		c.conn = &IMAPClient{Conn: conn}
		return c.folders(ctx, c.folder)
	}()
	if err != nil && ctx.Err() == nil {
		c.out.Error = errorText(err, k.Imap)
	}
	if e := changeMatch(dataDir, k, func(m *MatchState) { m.Clear.did(k.Backup.ServerMonths, c.out, err != nil) }); e != nil {
		o.Events.log(lang.T("Zustand nicht gespeichert: ") + e.Error())
	}
	o.Events.log(c.out.text())
	return c.out
}

// did writes down what a deletion did.
func (c *ClearState) did(months int, out *Cleared, brokeOff bool) {
	if out.N > 0 || !brokeOff {
		c.At, c.Before, c.N, c.Kept = isoNow(), out.Before, out.N, out.Kept
	}
	if brokeOff {
		c.TriedAt, c.Error = isoNow(), out.Error
	} else {
		c.Months, c.TriedAt, c.Error = months, "", ""
	}
}

// stillClears: the owner may have changed the settings since the run began.
func (s *Service) stillClears(was accounts.Account) bool {
	list, err := s.c.Accounts()
	if err != nil {
		return false
	}
	i := slices.IndexFunc(list, func(k accounts.Account) bool { return k.Name == was.Name })
	return i >= 0 && clears(list[i]) && list[i].Backup.ServerMonths <= was.Backup.ServerMonths && list[i].Method == was.Method && list[i].Imap == was.Imap
}

func (c *Cleared) text() string {
	text := lang.T("Auf dem Server gelöscht, weil älter als %s: %d.", c.Before, c.N)
	if c.Error != "" {
		text += " " + lang.T("Dann brach es ab: ") + c.Error
	}
	stay := func(n int, why string) {
		if n > 0 {
			text += " " + why
		}
	}
	stay(c.Kept.Starred, lang.T("Mit Stern, bleiben dort: %d.", c.Kept.Starred))
	stay(c.Kept.Restored, lang.T("Wiederhergestellt, bleiben dort: %d.", c.Kept.Restored))
	stay(c.Kept.Away, lang.T("Nur in der zweiten Kopie, die gerade nicht da ist, bleiben dort: %d.", c.Kept.Away))
	stay(c.Kept.Unproven, lang.T("Im Backup nicht nachweislich unversehrt, bleiben dort: %d.", c.Kept.Unproven))
	stay(c.Kept.Other, lang.T("Im Backup liegt unter ihrer Kennung eine andere Mail, bleiben dort: %d.", c.Kept.Other))
	return text
}
