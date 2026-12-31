package sorter

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"mail-tools/internal/accounts"
	"mail-tools/internal/jsonx"
	"mail-tools/internal/lang"
	"mail-tools/internal/rules"
	"mail-tools/internal/search"
)

// New senders whose origin nothing confirms are set aside, into a folder of their own (rules.UnconfirmedKey), and wait there
// for the owner's word. Not into spam: a missing signature is normal for small senders, and in earlier years even failed
// checks were genuine first mails now and then. What decides is search.Senders; without an index of the backup nothing is
// set aside, because then nobody is known.
//
//   - Check failed, or one of the owner's own addresses forged: before the rules, which go by the sender's name and would file
//     the forgery among the genuine mails. Only the owner's own rules and those for spam come first.
//   - Not confirmed: only if no rule knows the mail, and only if the owner wants it (PlanOptions.NewAside).
//
// Only unread mails: what the owner has read and left in the inbox stays there. And only once: a mail the owner takes out of the
// folder is not set aside again.

// Rule IDs in plan and log
const (
	UnconfirmedRule = "unbestaetigt"
	FailedRule      = "pruefung-fehlgeschlagen"
)

// IsAsideRule: the mail was set aside, no rule of the set or the owner moved it.
func IsAsideRule(id string) bool { return id == UnconfirmedRule || id == FailedRule }

// recentlyWritten: so far back the sent mails on the server are read, for people written to since the last backup.
const recentlyWritten = 14 * 24 * time.Hour

// Seen: read already.
func (m Mail) Seen() bool { return m.has(`\Seen`) }

func (m Mail) has(flag string) bool {
	for _, f := range m.Flags {
		if strings.EqualFold(f, flag) {
			return true
		}
	}
	return false
}

// NewSenders: whom the owner of the account knows; nil if that cannot be told (search.Service.Senders).
func NewSenders(index *search.Service, store *accounts.Store, account string, conf Conf, folders rules.Folders) (*search.Senders, error) {
	if index == nil {
		return nil, nil
	}
	own, err := ownAddresses(store)
	if err != nil {
		return nil, err
	}
	return index.Senders(account, own, asideFolders(conf, folders))
}

// NewEarlySenders is NewSenders before the first backup of the account, by what its mailbox says (ReadDealings), and those of the other accounts that
// are set up with it. index may be nil.
func NewEarlySenders(index *search.Service, store *accounts.Store, conf Conf, folders rules.Folders, dealings []Dealings) (*search.Senders, error) {
	own, err := ownAddresses(store)
	if err != nil {
		return nil, err
	}
	var to, filed []string
	for _, d := range dealings {
		to, filed = append(to, d.To...), append(filed, d.Filed...)
	}
	return index.EarlySenders(own, asideFolders(conf, folders), to, filed)
}

func ownAddresses(store *accounts.Store) (own []string, err error) {
	list, err := store.List()
	if err != nil {
		return nil, err
	}
	for _, k := range list {
		if strings.Contains(k.Imap.User, "@") {
			own = append(own, k.Imap.User)
		}
	}
	return own, nil
}

// asideFolders: where strangers are put, so what lies there says nothing about its senders.
func asideFolders(conf Conf, folders rules.Folders) []string {
	aside := []string{strings.Join(folders.Unconfirmed().Path, "/")}
	if o := conf.FolderPaths.Str(rules.UnconfirmedKey); o != "" {
		aside = append(aside, o)
	}
	return aside
}

// asideRules: for the mails to be set aside the rule that says so, by UID. candidate says whether the rules leave a mail for it.
func asideRules(ctx context.Context, o *originReader, folders []FolderInfo, source string, messages []Mail, candidate func(Mail) bool) (map[uint32]string, error) {
	stranger := func(m Mail) bool {
		return !m.Flagged() && !m.Seen() && (o.Senders.Stranger(m.From) || o.Senders.Own(m.From)) && candidate(m)
	}
	out := map[uint32]string{}
	var err error
	if o.NewAside {
		newest := messages
		if o.New != nil {
			newest = nil // a few new ones do not stand for the mailbox
		}
		err = o.read(ctx, source, messages, newest, stranger)
	} else {
		err = o.readFailed(ctx, source, messages, stranger)
	}
	if err != nil {
		return out, err
	}
	byUID := map[uint32]Mail{}
	for _, m := range messages {
		rule := ""
		switch m.Origin {
		case rules.OriginFailed:
			rule = FailedRule
		case rules.OriginUnsigned, rules.OriginForeign:
			if o.NewAside && !o.Senders.Own(m.From) {
				rule = UnconfirmedRule
			}
		}
		if rule != "" && stranger(m) {
			byUID[m.UID], out[m.UID] = m, rule
		}
	}
	if len(out) == 0 {
		return out, nil
	}
	if err := o.readSent(ctx, folders); err != nil {
		return nil, err
	}
	for uid := range out {
		if m := byUID[uid]; !o.Senders.Own(m.From) && !o.Senders.Stranger(m.From) {
			delete(out, uid)
		}
	}
	return out, nil
}

// readSent: somebody written to since the last backup is known too. Once per run.
func (r *originReader) readSent(ctx context.Context, folders []FolderInfo) error {
	if r.sentRead {
		return nil
	}
	for _, f := range folders {
		if f.SpecialUse != `\Sent` && !search.IsSentFolder(f.Path) {
			continue
		}
		sent, err := r.Client.ReadMessages(ctx, f.Path, time.Now().Add(-recentlyWritten).Format("2006-01-02"))
		if err != nil {
			return err
		}
		for _, m := range sent {
			r.Senders.Wrote(m.To)
		}
	}
	r.sentRead = true
	return nil
}

// MoveAside moves mails that were set aside, all of one account, to folder: rules.InboxKey if their sender is genuine, else a key
// of targets. It is one run in the log, under ManualRule like Correct, so it is undone as a whole. moved: the mails it found; the
// others are gone from the folder they were set aside in. k is nil if that is so for all. After an error moved holds what
// was moved until then.
func MoveAside(ctx context.Context, c Client, stateDir string, conf Conf, mails []AsideMail, folder string, targets rules.Folders) (k *Correction, moved []AsideMail, err error) {
	target, ok := targets.Get(folder)
	if !ok && folder != rules.InboxKey {
		return nil, nil, ErrNoTarget
	}
	folders, err := c.ListFolders(ctx)
	if err != nil {
		return nil, nil, err
	}
	dest := inbox
	if folder != rules.InboxKey {
		var create bool
		var delimiter string
		if dest, create, delimiter, err = resolveOne(folders, target, conf); err != nil {
			return nil, nil, err
		}
		if create {
			if err := c.CreateFolder(ctx, dest, delimiter); err != nil {
				return nil, nil, err
			}
		}
	}
	runID := NewRunID()
	for _, m := range mails {
		if sameFolder(m.Dest, dest) || !hasFolder(folders, m.Dest) {
			continue
		}
		found, err := c.MoveBack(ctx, m.Dest, m.MessageID, dest)
		if err != nil {
			return k, moved, err
		}
		if !found {
			continue
		}
		k = &Correction{runID, m.Dest, dest, LayoutOf(folders)}
		moved = append(moved, m)
		line := jsonx.NewObject().Set("runId", runID).Set("account", m.Account).Set("source", m.Dest).Set("dest", dest).
			Set("rule", ManualRule).Set("messageId", m.MessageID).Set("from", m.From).Set("subject", m.Subject)
		if err := appendLines(stateDir, movesFile, []*jsonx.Object{line}); err != nil {
			return k, moved, lang.Errorf("Die Mail ist verschoben, das Protokoll ließ sich aber nicht schreiben: %w", err)
		}
	}
	return k, moved, nil
}

// maxLoadSize: bytes of a mail LoadAside loads. More than mail providers take.
const maxLoadSize = 100 << 20

// LoadAside gives a mail that was set aside as it lies on the server, where it stays unread. GoneError: it is not there any more.
func LoadAside(ctx context.Context, c Client, m AsideMail) (raw []byte, err error) {
	folders, err := c.ListFolders(ctx)
	if err != nil {
		return nil, err
	}
	if !hasFolder(folders, m.Dest) {
		return nil, &GoneError{m.Dest}
	}
	found, err := c.FindIDs(ctx, m.Dest, []string{m.MessageID})
	if err != nil {
		return nil, err
	}
	uids := found[m.MessageID]
	if len(uids) == 0 {
		return nil, &GoneError{m.Dest}
	}
	return loadWhole(ctx, c, m.Dest, uids[len(uids)-1])
}

func loadWhole(ctx context.Context, c Client, folder string, uid uint32) (raw []byte, err error) {
	err = c.FetchWhole(ctx, folder, []uint32{uid}, maxLoadSize, func(mails [][]byte) bool {
		raw = mails[0]
		return false
	})
	if err == nil && raw == nil {
		err = lang.Error("Der Mailserver gibt diese Mail nicht heraus, oder sie ist zu groß.")
	}
	return raw, err
}

// ErrNowhere: LoadAnywhere has found the mail in no folder.
var ErrNowhere = errors.New("the mail is in no folder")

// LoadAnywhere gives a mail as it lies on the server, in whichever folder, where it stays unread. It looks in those first that likely names, then in
// the inbox, and last in spam and trash.
func LoadAnywhere(ctx context.Context, c Client, messageID string, likely func(folder string) bool) ([]byte, error) {
	folders, err := c.ListFolders(ctx)
	if err != nil {
		return nil, err
	}
	rank := func(f FolderInfo) int {
		switch {
		case likely(f.Path):
			return 0
		case sameFolder(f.Path, inbox):
			return 1
		case IsSpam(folders, f.Path) || IsTrash(folders, f.Path):
			return 3
		}
		return 2
	}
	order := slices.DeleteFunc(slices.Clone(folders), func(f FolderInfo) bool { return f.NoMails })
	slices.SortStableFunc(order, func(a, b FolderInfo) int { return cmp.Compare(rank(a), rank(b)) })
	for _, f := range order {
		found, err := c.FindIDs(ctx, f.Path, []string{messageID})
		if err != nil {
			return nil, err
		}
		if uids := found[messageID]; len(uids) > 0 {
			return loadWhole(ctx, c, f.Path, uids[len(uids)-1])
		}
	}
	return nil, ErrNowhere
}

// AsideMail is a mail that was set aside and, by the log, still lies where it was put.
type AsideMail struct {
	RunKey
	MovedMail
}

// AsideSince: the mails set aside by runs since then, the oldest first.
func AsideSince(stateDir string, since time.Time) ([]AsideMail, error) {
	ab := since.UTC().Format("2006-01-02T15:04:05.000Z")
	lines, err := TailLines(filepath.Join(stateDir, movesFile), func(first []byte) bool {
		var e struct{ RunID string }
		return json.Unmarshal(first, &e) == nil && e.RunID != "" && e.RunID < ab
	})
	if err != nil {
		return nil, err
	}
	undone, err := UndoneRuns(stateDir)
	if err != nil {
		return nil, err
	}
	var order []mailKey
	open := map[mailKey]*AsideMail{}
	for _, line := range lines {
		if len(open) == 0 && !bytes.Contains(line, []byte(UnconfirmedRule)) && !bytes.Contains(line, []byte(FailedRule)) {
			continue
		}
		var e AsideMail
		if json.Unmarshal(line, &e) != nil || e.RunID < ab || e.MessageID == "" || undone[e.Account+"|"+e.RunID] {
			continue
		}
		k := mailKey{e.Account, e.MessageID}
		delete(open, k) // moved again since
		if IsAsideRule(e.Rule) {
			open[k] = &e
			order = append(order, k)
		}
	}
	var out []AsideMail
	for _, k := range order {
		if m := open[k]; m != nil {
			out = append(out, *m)
			delete(open, k)
		}
	}
	return out, nil
}
