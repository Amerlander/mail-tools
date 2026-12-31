package backup

import (
	"context"
	"errors"
	"path"
	"slices"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"mail-tools/internal/accounts"
	"mail-tools/internal/imapx"
	"mail-tools/internal/lang"
	"mail-tools/internal/mailparse"
	"mail-tools/internal/search"
	"mail-tools/internal/sorter"
)

// „Backup und Postfach vergleichen“: what a backup run does for the mails that are new in a folder (look.go), for all mails of an account whatever their age.
// The dry run reads the key of every mail in every folder of the server and says which mails lie elsewhere there, Apply moves them. Nothing changes
// on the server, and a folder that cannot be read ends it before anything moves. When it runs, and what it has to ask before, is in match.go.
//
// It moves like re-sorting (ApplyAccount), so UndoResort takes it back and ListResortRuns names it; its lines have LookRule. The one difference
// to a backup run: a mail that only re-sorting took elsewhere goes back also in an account whose mailbox is not sorted. That is what comparing
// is for, and the dry run says how many there are (Resorted).

// Reconciliation: the dry run for one account. Its Items are the moves, all others stay.
type Reconciliation struct {
	*ResortPlan
	ReconcileCounts
	Preview *MatchPreview // set: the owner has to see this first
	TooMany *MatchMissing // set: too many mails are gone, Apply moves nothing

	account      accounts.Account
	from         sorter.Places // in the logs of the moves, from before the server was read
	moves        int           // of the items: the mail lies elsewhere on the server. The others vanished from it
	missing      []*wanderer   // gone, and nobody said why yet
	left         []goneLine    // to be noted: they stay where they are
	vanishFolder string        // where the others go
}

// ReconcileCounts: what became of the mails of the backup in a dry run.
type ReconcileCounts struct {
	Right int `json:"right"` // lie in the folder they have on the server

	// Of the moves
	ToTrash   int `json:"toTrash"`
	FromTrash int `json:"fromTrash"`
	ToSpam    int `json:"toSpam"`
	FromSpam  int `json:"fromSpam"`
	Resorted  int `json:"resorted"` // only re-sorting had put them where they are in the backup

	// Why mails stay that do not lie as on the server, or whose place there is not clear
	Several  int `json:"several"`  // in several folders, at Gmail with several labels
	Archived int `json:"archived"` // only in a view over all folders („Alle Nachrichten“) or among the drafts
	Restored int `json:"restored"` // only in a folder made by restoring
	Drafts   int `json:"drafts"`   // a draft in the backup: under its Message-ID the server may have another version
	Versions int `json:"versions"` // the trash has another version of the mail
	Cold     int `json:"cold"`     // only in the second copy, where they keep their folder
	Gone     int `json:"gone"`     // no longer on the server
	Vanished int `json:"vanished"` // of these: since the match before, and Mail-Tools did not delete them
	Later    int `json:"later"`    // sorted while the server was read; the backup follows that by the log of the moves

	Absent int `json:"absent"` // on the server, but not in the backup: the next fast sync loads them
}

// ReconcileOptions for PlanReconcile.
type ReconcileOptions struct {
	DataDir, StateDir string
	Account           accounts.Account
	Connect           func(ctx context.Context) (*imapx.Conn, error)
	OnFollow          func(*FollowResult)   // what of earlier runs the backup caught up on, before the server is asked
	OnProgress        func(CheckProgress)   // on the server
	OnCompare         func(done, total int) // then: the mails that lie elsewhere, looked at one by one
	ReadOnly          bool                  // writes nothing down and catches up on nothing: only for looking (`mail-tools match`)
}

// wanderer: a mail that lies elsewhere on the server.
type wanderer struct {
	key, at, to string // to: the folder of the server
	rel         string
	uids        []imap.UID // there; the trash may have several versions of it
	trash       bool       // one of the two folders is the trash, the other is not: is it this version of the mail?
	resorted    bool
	back        bool // to is a folder of the backup: a vanished mail is there again, but its place is not clear

	head     *mailHead
	date     time.Time // its Date line, zero without a valid one
	received bool
}

type mailHead struct{ from, subject string }

// PlanReconcile compares. It moves nothing but what the backup still has to follow by the log of the moves, or it could not tell which of the
// two is older. Afterwards it is known which mails lie on the server (known.go).
func PlanReconcile(ctx context.Context, o ReconcileOptions) (*Reconciliation, error) {
	t0 := time.Now()
	name := o.Account.Name
	root, err := AccountRoot(o.DataDir, name)
	if err != nil {
		return nil, err
	}
	if !istOrdner(root) {
		return nil, &StatusError{400, lang.T("Von diesem Postfach ist noch nichts gesichert.")}
	}
	if !o.ReadOnly {
		f, err := Follow{DataDir: o.DataDir, StateDir: o.StateDir, Account: name}.Run()
		if o.OnFollow != nil {
			o.OnFollow(f)
		}
		if err != nil {
			return nil, err
		}
	}
	index := oeffneIndex(o.DataDir, name, root)
	if index == nil {
		return nil, &StatusError{400, lang.T("Das Verzeichnis der gesicherten Mails fehlt. Bitte dieses Postfach zuerst sichern.")}
	}
	l := newLook(o.DataDir, o.StateDir, name, index)
	if l == nil {
		return nil, lang.Error("Es ist nicht lesbar, wie weit das Backup dem Sortieren gefolgt ist")
	}
	was, err := ReadMatch(o.DataDir, o.Account)
	if err != nil {
		return nil, err
	}
	cold, err := loadCold(o.DataDir, name)
	if err != nil {
		return nil, err
	}
	index.cold = cold // the index names them, although nothing lies there

	conn, err := o.Connect(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Logout()
	if err := l.readAll(ctx, conn, o.OnProgress); err != nil {
		return nil, err
	}
	r, moves, err := l.reconcile(root, cold)
	if err != nil {
		return nil, err
	}
	r.account, r.from, r.Absent = o.Account, l.from, len(l.absentKeys)
	if moves, err = l.checkMoves(ctx, conn, r, moves, o.OnCompare); err != nil {
		return nil, err
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err := l.plan(r, moves); err != nil {
		return nil, err
	}
	r.moves = len(r.Items)
	if err := l.vanished(ctx, r, o, was, cold); err != nil {
		return nil, err
	}
	r.Ms = time.Since(t0).Milliseconds()
	if o.ReadOnly {
		return r, nil
	}
	return r, l.conclude(r, o, was)
}

// reconcile decides for every mail of the index.
func (l *look) reconcile(root string, cold map[string]MailState) (*Reconciliation, []*wanderer, error) {
	r := &Reconciliation{ResortPlan: &ResortPlan{Account: l.account, CreatedAt: isoNow(), Items: []ResortItem{}, SourceDirs: []string{"INBOX"}, compares: true}}
	names, err := l.names()
	if err != nil {
		return nil, nil, err
	}
	restored, err := ReadRestored(l.dataDir, l.account)
	if err != nil {
		return nil, nil, err
	}
	own, err := l.ownMoves()
	if err != nil {
		return nil, nil, err
	}
	resorted, err := l.resorted()
	if err != nil {
		return nil, nil, err
	}
	noted, err := readGone(VanishedFileFor(l.dataDir, l.account))
	if err != nil {
		return nil, nil, err
	}
	deleted, err := readGone(DeletedFileFor(l.dataDir, l.account))
	if err != nil {
		return nil, nil, err
	}
	expired, err := readGone(ExpiredFileFor(l.dataDir, l.account))
	if err != nil {
		return nil, nil, err
	}
	known, err := ReadKnown(l.dataDir, l.account)
	if err != nil {
		return nil, nil, err
	}
	sm, err := ReadSortmap(l.dataDir, l.account)
	if err != nil {
		return nil, nil, err
	}
	var ours map[string]bool // the folders for vanished mails
	r.vanishFolder, ours = l.vanishFolder(root, noted, sm)
	kinds := l.kinds(restored)
	drafts, trash := folderPaths(names.Layout, draftFolders(l.folders)), folderPaths(names.Layout, trashFolders(l.folders))
	var moves []*wanderer
	for _, key := range l.index.Keys() {
		e, ok := l.index.Get(key)
		if !ok {
			continue
		}
		r.Considered++
		at := path.Dir(e.Path)
		there, kind := l.places(key, e.Path, names.Layout, kinds)
		_, inCopy := cold[pfadSchluessel(e.Path)]
		switch {
		case own[key]:
			r.Later++
		case len(there) == 0:
			r.Gone++
			switch {
			case noted.gone(key) || deleted.gone(key) || expired.gone(key) || isDrafts(at, drafts):
			case ours[pfadSchluessel(at)]: // a crash came between the move and its line
				r.left = append(r.left, goneLine{Key: key, Folder: sm.Former(e.Path), To: at})
			case known.Has(key):
				r.missing = append(r.missing, &wanderer{key: key, rel: e.Path, at: at})
			}
		case slices.ContainsFunc(there, func(mailbox string) bool { return names.holds(at, mailbox) }):
			r.Right++
		case ours[pfadSchluessel(at)] && (len(there) > 1 || kind == kindRestored || kind == kindNone) && !inCopy && sm.Former(e.Path) != "":
			moves = append(moves, &wanderer{key: key, rel: e.Path, at: at, to: sm.Former(e.Path), back: true})
		case isDrafts(at, drafts):
			r.Drafts++
		case kind == kindRestored:
			r.Restored++
		case kind == kindNone:
			r.Archived++
		case len(there) > 1:
			r.Several++
		case inCopy:
			r.Cold++
		default:
			w := &wanderer{key: key, rel: e.Path, at: at, to: there[0]}
			w.trash = isTrash(at, trash) != isTrash(FolderPath(names.Layout, w.to), trash)
			for _, s := range l.seen[key] {
				if s.mailbox == w.to {
					w.uids = append(w.uids, s.uid)
				}
			}
			w.resorted = slices.ContainsFunc(resorted[pfadSchluessel(e.Path)], func(folder string) bool { return names.holds(folder, w.to) })
			moves = append(moves, w)
		}
	}
	return r, moves, nil
}

// names: with what the server says now. Only a backup run writes that down, because it moves what lies under another path then.
func (l *look) names() (folderNames, error) {
	names, err := readFolders(l.dataDir, l.account)
	if err != nil {
		return names, err
	}
	var mailboxes []string
	for _, f := range l.folders {
		mailboxes = append(mailboxes, f.Mailbox)
	}
	return names.learn(layoutOf(l.folders), mailboxes), nil
}

// checkMoves reads the head of each mail in the backup, and leaves out those the server has in another version (drafts.go).
func (l *look) checkMoves(ctx context.Context, conn *imapx.Conn, r *Reconciliation, moves []*wanderer, progress func(done, total int)) ([]*wanderer, error) {
	if err := l.readWanderers(ctx, moves, progress); err != nil {
		return nil, err
	}
	moves = slices.DeleteFunc(moves, func(w *wanderer) bool {
		if w.head == nil { // the index is behind; the next backup saves the mail anew
			r.Missing++
		}
		return w.head == nil
	})
	inTrash := map[string][]*wanderer{}
	var mailboxes []string
	for _, w := range moves {
		if w.trash {
			if inTrash[w.to] == nil {
				mailboxes = append(mailboxes, w.to)
			}
			inTrash[w.to] = append(inTrash[w.to], w)
		}
	}
	other := map[*wanderer]bool{}
	slices.Sort(mailboxes)
	for _, mailbox := range mailboxes {
		same, err := l.sameVersions(ctx, conn, mailbox, inTrash[mailbox])
		if err != nil {
			return nil, checkError(ctx, mailbox, err)
		}
		for _, w := range inTrash[mailbox] {
			other[w] = !same[w.key]
		}
	}
	return slices.DeleteFunc(moves, func(w *wanderer) bool {
		if other[w] {
			r.Versions++
		}
		return other[w]
	}), nil
}

// readWanderers reads the head of each mail in the backup. progress may be nil.
func (l *look) readWanderers(ctx context.Context, list []*wanderer, progress func(done, total int)) error {
	if progress == nil {
		progress = func(int, int) {}
	}
	const batch = 200
	for i := 0; i < len(list); i += batch {
		progress(i, len(list))
		inParallel(ctx, checkReader, list[i:min(i+batch, len(list))], func(w *wanderer) {
			file := firstEml(l.index.Abs(Entry{Path: w.rel}))
			if file == "" {
				return
			}
			head, _, err := mailparse.ReadMailHead(file)
			if err != nil {
				return
			}
			w.head = &mailHead{}
			if m, _, err := mailparse.HeadMessage(head); err == nil {
				w.head.from, w.head.subject, w.date, w.received = m.From, m.Subject, m.Date, m.Headers["received"] != ""
			}
		})
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	progress(len(list), len(list))
	return nil
}

// sameVersions: which of these mails does the server have in the folder just as the backup does? A mail that was received never was a draft, and
// that shows in its head on both sides. Any other is read as a whole.
func (l *look) sameVersions(ctx context.Context, conn *imapx.Conn, mailbox string, list []*wanderer) (map[string]bool, error) {
	if _, err := conn.Select(ctx, mailbox, true); err != nil {
		return nil, err
	}
	same := map[string]bool{}
	byUID := map[imap.UID]*wanderer{}
	var received []uint32
	for _, w := range list {
		for _, uid := range w.uids {
			byUID[uid] = w
			if w.received {
				received = append(received, uint32(uid))
			}
		}
	}
	line := &imap.FetchItemBodySection{Specifier: imap.PartSpecifierHeader, HeaderFields: []string{"Received"}, Peek: true}
	for part := range slices.Chunk(received, fetchBatch) {
		err := conn.FetchEach(ctx, uidSet(part), &imap.FetchOptions{UID: true, BodySection: []*imap.FetchItemBodySection{line}}, func(m *imapclient.FetchMessageBuffer) {
			if w := byUID[m.UID]; w != nil && len(m.BodySection) > 0 && ParseHeaders(m.BodySection[0].Bytes)["received"] != "" {
				same[w.key] = true
			}
		})
		if err != nil {
			return nil, err
		}
	}
	var whole []uint32
	for _, w := range list {
		for _, uid := range w.uids {
			if !same[w.key] {
				whole = append(whole, uint32(uid))
			}
		}
	}
	for part := range slices.Chunk(whole, fetchBatch) {
		err := conn.FetchEach(ctx, uidSet(part), &imap.FetchOptions{UID: true, BodySection: []*imap.FetchItemBodySection{{Peek: true}}}, func(m *imapclient.FetchMessageBuffer) {
			w := byUID[m.UID]
			if w == nil || len(m.BodySection) == 0 {
				return
			}
			src := m.BodySection[0].Bytes
			mail, err := mailparse.Parse(src, mailparse.Options{})
			if err == nil && KeyForMail(src, mail.MessageID) == w.key && l.index.holds(w.rel, versionOf(&Message{Source: src, Mail: mail}, w.key, true)) {
				same[w.key] = true
			}
		})
		if err != nil {
			return nil, err
		}
	}
	return same, nil
}

// plan makes the moves the items of the plan, and counts them.
func (l *look) plan(r *Reconciliation, moves []*wanderer) error {
	names, err := l.names()
	if err != nil {
		return err
	}
	sm, err := ReadSortmap(l.dataDir, l.account)
	if err != nil {
		return err
	}
	trash, aside := folderPaths(names.Layout, trashFolders(l.folders)), map[string]bool{}
	for mailbox, is := range trashAndSpam(l.folders) {
		if is {
			aside[pfadSchluessel(FolderPath(names.Layout, mailbox))] = true
		}
	}
	count := func(folder string, inTrash, inSpam *int) {
		switch folder = names.now(folder); {
		case isTrash(folder, trash):
			*inTrash++
		case aside[pfadSchluessel(folder)] || search.IsSpamFolder(folder):
			*inSpam++
		}
	}
	rule := LookRule
	for _, w := range moves {
		to, origin := FolderPath(names.Layout, w.to), names.now(w.at)
		if w.back {
			to = names.now(w.to)
		}
		if to == "" {
			continue // it leads out of the backup
		}
		if z, ok := sm.Current(w.rel); ok {
			origin = z.Str("origin")
		}
		r.Items = append(r.Items, ResortItem{Rel: w.rel, Key: w.key, Origin: origin, Rule: &rule, ToMailbox: to, From: w.head.from, Subject: w.head.subject})
		count(w.at, &r.FromTrash, &r.FromSpam)
		count(to, &r.ToTrash, &r.ToSpam)
		if w.resorted {
			r.Resorted++
		}
	}
	return nil
}

// Apply moves what the dry run said. A mail that was sorted on the server since is left to the log of the moves: that is newer. Its number
// is the second result. Whoever calls it for a dry run with a Preview has the answer of the owner.
func (r *Reconciliation) Apply(ctx context.Context, dataDir, stateDir, runID string, onProgress func(ResortProgress)) (*ApplyResult, int, error) {
	if r.TooMany != nil {
		return nil, 0, &StatusError{409, lang.T("Auf dem Server fehlen auf einmal auffällig viele Mails. Bitte zuerst die Frage in der Übersicht beantworten.")}
	}
	if _, err := (Follow{DataDir: dataDir, StateDir: stateDir, Account: r.Account}).Run(); err != nil {
		return nil, 0, err
	}
	own, err := (&look{dataDir: dataDir, stateDir: stateDir, account: r.Account, from: r.from}).ownMoves()
	if err != nil {
		return nil, 0, err
	}
	p := *r.ResortPlan
	p.Items = slices.DeleteFunc(slices.Clone(p.Items), func(it ResortItem) bool { return own[it.Key] })
	res, err := ApplyAccount(ctx, dataDir, &p, runID, onProgress)
	if res != nil {
		err = errors.Join(err, r.noteMoved(dataDir, runID))
	}
	if err == nil && !res.Cancelled {
		err = changeMatch(dataDir, r.account, (*MatchState).matched)
	}
	return res, len(r.Items) - len(p.Items), err
}
