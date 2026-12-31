package backup

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/emersion/go-imap/v2"

	"mail-tools/internal/accounts"
	"mail-tools/internal/imapx"
	"mail-tools/internal/lang"
	"mail-tools/internal/search"
)

// The full match of a mailbox with its backup: what the fast sync (sync.go) cannot see. It saves what is missing, compares every mail
// (reconcile.go), moves in the backup what lies elsewhere on the server, and finds the mails that vanished from there. A backup run does it after the
// fast sync: by hand (mode "voll") and when it is due (MatchDue). After it the deletion period has its turn (clear.go).
//
// Two things it does not decide by itself. The first match of an existing backup may move a lot, so it only counts, and the overview asks. And if
// conspicuously many mails are gone at once (tooMany), the mailbox may be broken or another one: then nothing moves until the owner says that they
// really are gone.
//
// Who counts as vanished: a mail the backup saw on the server before (known.go), and that lies in none of its folders now, unless Mail-Tools deleted it
// (gone.go). What was gone before the first match stays where it is, or everything ever deleted would move at once. If a folder cannot be read there is
// no result at all, and readAll looks once more, so that a mail moved meanwhile does not count.
//
// <account>_match.json in the backup folder is where the account stands (MatchState). The second copy leaves it out: a backup it took the place of
// asks again before it moves anything.

// MatchFileFor: <dataDir>/<account>_match.json
func MatchFileFor(dataDir, name string) string { return filepath.Join(dataDir, name+"_match.json") }

// MatchState is where the full match of an account stands.
type MatchState struct {
	// Under the same name the account may be another mailbox today: then it begins anew
	Server string `json:"server"`
	User   string `json:"user"`

	Moves     bool          `json:"moves,omitempty"`     // the first preview was answered, or there was nothing to ask: from now on it moves
	Baseline  string        `json:"baseline,omitempty"`  // when it was written down which mails were gone already
	MatchedAt string        `json:"matchedAt,omitempty"` // when everything was matched last
	TriedAt   string        `json:"triedAt,omitempty"`   // the last one since then that did not get to its end
	Error     string        `json:"error,omitempty"`     // why, "": it was cancelled
	Preview   *MatchPreview `json:"preview,omitempty"`   // waits for the owner
	Missing   *MatchMissing `json:"missing,omitempty"`   // the same
	Once      bool          `json:"once,omitempty"`      // one match is offered although the owner may want none otherwise (OfferMatch)

	Clear ClearState `json:"clear,omitzero"` // the deletion period (clear.go), also of an account that is not matched
}

// MatchPreview: what the first match would move.
type MatchPreview struct {
	At       string `json:"at"`
	Moves    int    `json:"moves"`
	Resorted int    `json:"resorted"` // of these: only sorting the backup had put them where they are
}

// MatchMissing: too many mails are gone at once.
type MatchMissing struct {
	At string `json:"at"`
	N  int    `json:"n"`
	Of int    `json:"of"` // so many should have been there
	// Accepted: the owner said that so many are really gone. The next match takes them for vanished
	Accepted int `json:"accepted,omitempty"`
}

const (
	matchRetry  = 24 * time.Hour // after one that failed or was cancelled
	matchRounds = 5              // so often readAll looks for mails that moved while it read
	missingMin  = 100            // more than so many gone at once, and more than a tenth of the mailbox, are conspicuous
)

func tooMany(n, of int) bool { return n > missingMin && n*10 > of }

var matchMu sync.Mutex

func readMatchFile(dataDir, account string) (MatchState, error) {
	var m MatchState
	b, err := os.ReadFile(MatchFileFor(dataDir, account))
	if errors.Is(err, os.ErrNotExist) {
		return m, nil
	}
	if err != nil {
		return m, err
	}
	if json.Unmarshal(b, &m) != nil {
		return MatchState{}, nil // it begins anew, and asks before it moves anything
	}
	return m, nil
}

// ReadMatch: the zero state if this mailbox was never matched.
func ReadMatch(dataDir string, k accounts.Account) (MatchState, error) {
	m, err := readMatchFile(dataDir, k.Name)
	if m.Server != k.Imap.Host || m.User != k.Imap.User {
		return MatchState{Server: k.Imap.Host, User: k.Imap.User}, err
	}
	return m, err
}

func changeMatch(dataDir string, k accounts.Account, change func(*MatchState)) error {
	matchMu.Lock()
	defer matchMu.Unlock()
	m, err := ReadMatch(dataDir, k)
	if err != nil {
		return err
	}
	change(&m)
	return writeJSON(MatchFileFor(dataDir, k.Name), m)
}

// askAgain: the owner took a match back. The next one would undo that without a word, so it asks first.
func askAgain(dataDir, account string) error {
	matchMu.Lock()
	defer matchMu.Unlock()
	m, err := readMatchFile(dataDir, account)
	if err != nil || !m.Moves {
		return err
	}
	m.Moves = false
	return writeJSON(MatchFileFor(dataDir, account), m)
}

func (m *MatchState) matched() {
	m.Moves, m.MatchedAt = true, isoNow()
	m.TriedAt, m.Error, m.Preview, m.Missing, m.Once = "", "", nil, nil, false
}

// OfferMatch: the rules do not sort the backup of this account any more, and what they did there says nothing about the mailbox. The next match begins anew: it
// asks before it moves anything, and what is gone from the mailbox by now stays where it is. That is offered once even if the owner wants no matches.
func OfferMatch(dataDir string, k accounts.Account) error {
	return changeMatch(dataDir, k, func(m *MatchState) { *m = MatchState{Server: m.Server, User: m.User, Once: true} })
}

// DeclineMatch: the owner wants no match, not even the one offered.
func DeclineMatch(dataDir string, k accounts.Account) error {
	if m, err := ReadMatch(dataDir, k); err != nil || !m.Once {
		return err
	}
	return changeMatch(dataDir, k, func(m *MatchState) { m.Once, m.Preview = false, nil })
}

// Matches: is the mailbox of this account matched at all? Where the rules sort the backup, they decide on the folders, not the mailbox.
func Matches(k accounts.Account) bool { return k.Backup.Enabled && k.Method != accounts.SortBackup }

// Due: does the match go along with the next sync? Days count, not hours, so that a sync once a day finds it due on the same day of the week.
func (m MatchState) Due(every accounts.MatchEvery, now time.Time) bool {
	if every == accounts.MatchNever && !m.Once || m.Preview != nil {
		return false
	}
	if m.Missing != nil && m.Missing.Accepted > 0 { // the owner answered, but something else was running
		return true
	}
	if lately(m.TriedAt, now) {
		return false
	}
	last := m.MatchedAt
	if m.Missing != nil {
		last = max(last, m.Missing.At)
	}
	t, ok := parseISO(last)
	if !ok {
		return true
	}
	t = t.In(time.Local)
	next := t.AddDate(0, 0, 7)
	if every == accounts.MatchMonth {
		next = t.AddDate(0, 1, 0)
	}
	return ymd(now.In(time.Local)) >= ymd(next)
}

// AnswerMoves: the owner saw what the first match would move, and wants it.
func AnswerMoves(dataDir string, k accounts.Account) error {
	return changeMatch(dataDir, k, func(m *MatchState) { m.Moves, m.Preview, m.TriedAt = true, nil, "" })
}

// AnswerGone: the missing mails the overview asked about are really gone.
func AnswerGone(dataDir string, k accounts.Account) error {
	return changeMatch(dataDir, k, func(m *MatchState) {
		if m.Missing != nil {
			m.Missing.Accepted, m.TriedAt = m.Missing.N, ""
		}
	})
}

// --- Reading

// readAll sees every mail of the account that is in the backup, and notes those that are not. A mail that moves while this reads may have been in
// neither folder. In its new one it has a new number, so readAll asks for these until no folder has any: then every mail that was on the server at that
// moment was seen (settled).
func (l *look) readAll(ctx context.Context, conn *imapx.Conn, progress func(CheckProgress)) error {
	if progress == nil {
		progress = func(CheckProgress) {}
	}
	marks := map[string]folderMark{}
	for round := 0; round <= matchRounds && !l.settled; round++ {
		list, err := conn.Mailboxes(ctx)
		if err != nil {
			return checkError(ctx, "", err)
		}
		l.folders = list
		var boxes []mailboxInfo
		for _, mb := range mailboxOrder(list) {
			if !mb.skip {
				boxes = append(boxes, mb)
			}
		}
		news := false
		for i, mb := range boxes {
			report := func(done, total int) {
				progress(CheckProgress{Folders: len(boxes), FoldersDone: i, Folder: mb.path, Total: total, Done: done})
			}
			mark, ok := marks[mb.path]
			if ok {
				ok, err = l.readNew(ctx, conn, mb.path, &mark)
				news = news || ok
			} else {
				err = l.readFolder(ctx, conn, mb.path, &mark, report)
				news = true
			}
			if err != nil {
				return checkError(ctx, mb.path, err)
			}
			marks[mb.path] = mark
		}
		l.settled = !news
	}
	return nil
}

// OnServer: every mail of the mailbox, by its key in the backup. It reads their headers, which takes minutes for a large mailbox.
func OnServer(ctx context.Context, conn *imapx.Conn, progress func(CheckProgress)) (map[string]bool, error) {
	l := &look{index: NewIndex("", ""), seen: map[string][]sighting{}, absent: map[string][]uint32{}, absentKeys: map[string]bool{}}
	if err := l.readAll(ctx, conn, progress); err != nil {
		return nil, err
	}
	if !l.settled {
		return nil, lang.Error("im Postfach kommen gerade zu viele Mails an")
	}
	return l.absentKeys, nil
}

// folderMark: up to where readAll has read a folder.
type folderMark struct{ validity, next uint32 }

func (l *look) readFolder(ctx context.Context, conn *imapx.Conn, folder string, m *folderMark, progress func(done, total int)) (err error) {
	if m.validity, err = conn.Reopen(ctx, folder); err != nil {
		return err
	}
	m.next = conn.UIDNext()
	return readFolderKeys(ctx, conn, folder, func(key string, uid imap.UID) {
		m.next = max(m.next, uint32(uid)+1)
		l.sees(folder, key, uid)
	}, progress)
}

// readNew reads what came to the folder since. True: something did, also if it is gone again.
func (l *look) readNew(ctx context.Context, conn *imapx.Conn, folder string, m *folderMark) (bool, error) {
	validity, err := conn.Reopen(ctx, folder)
	if err != nil {
		return false, err
	}
	if validity != m.validity {
		return false, lang.Error("der Server hat die Mails neu nummeriert")
	}
	next := conn.UIDNext()
	if next != 0 && next <= m.next {
		return false, nil
	}
	uids, err := conn.UIDsFrom(ctx, m.next)
	if err != nil {
		return false, err
	}
	read := map[uint32]bool{}
	for part := range slices.Chunk(uids, fetchBatch) {
		if err := readHeads(ctx, conn, uidSet(part), headFields{}, func(h Head) {
			read[h.UID] = true
			l.sees(folder, h.Key, imap.UID(h.UID))
		}); err != nil {
			return false, err
		}
	}
	news := len(uids) > 0 || next > m.next
	m.next = max(m.next, next)
	for _, u := range uids {
		if !read[u] { // gone already, or left out by the server: the next round tells
			m.next = u
			break
		}
		m.next = max(m.next, u+1)
	}
	return news, nil
}

func (l *look) sees(folder, key string, uid imap.UID) {
	if e, ok := l.index.Get(key); ok && (len(l.seen[key]) > 0 || l.index.IsPresent(e)) {
		l.seen[key] = append(l.seen[key], sighting{mailbox: folder, savedAt: e.Path, uid: uid})
		return
	}
	l.absent[folder] = append(l.absent[folder], uint32(uid))
	l.absentKeys[key] = true
}

// loadAbsent makes the next fast sync look at the mails that are not in the backup. Without marks it looks at all of them anyway.
func (l *look) loadAbsent(k accounts.Account) error {
	marks := readSync(l.dataDir, l.account, k.Imap)
	if marks == nil || len(l.absent) == 0 {
		return nil
	}
	for mailbox, uids := range l.absent {
		if m, ok := marks[mailbox]; ok {
			again(marks, mailbox, slices.DeleteFunc(slices.Clone(uids), func(u uint32) bool { return u >= m.Next })...)
		}
	}
	return writeSync(l.dataDir, l.account, k.Imap, marks)
}

// --- Vanished mails

// hidesArchive: Gmail has every mail in „Alle Nachrichten“, but the owner may have hidden that folder from mail programs. Then an archived mail looks
// like a deleted one.
func (l *look) hidesArchive(host string) bool {
	return reGmailHost.MatchString(host) && !slices.ContainsFunc(l.folders, func(f *imap.ListData) bool {
		return slices.ContainsFunc(f.Attrs, func(a imap.MailboxAttr) bool { return strings.EqualFold(string(a), string(imap.MailboxAttrAll)) })
	})
}

// setAsideHere: a folder of the backup for trash or spam. A mail that is gone from there stays, that is what these are for.
func (l *look) setAsideHere(names folderNames) func(folder string) bool {
	marked := map[string]bool{}
	for mailbox, is := range trashAndSpam(l.folders) {
		if is {
			marked[pfadSchluessel(FolderPath(names.Layout, mailbox))] = true
		}
	}
	return func(folder string) bool {
		folder = names.now(folder)
		return marked[pfadSchluessel(folder)] || search.IsTrashFolder(folder) || search.IsSpamFolder(folder)
	}
}

// vanished says what becomes of the mails that are nowhere on the server.
func (l *look) vanished(ctx context.Context, r *Reconciliation, o ReconcileOptions, was MatchState, cold map[string]MailState) error {
	missing := r.missing
	if !l.settled || l.hidesArchive(o.Account.Imap.Host) {
		return nil // the next match looks again
	}
	if was.Baseline == "" {
		for _, w := range missing {
			r.left = append(r.left, goneLine{Key: w.key, Folder: w.at, Before: true})
		}
		return nil
	}
	names, err := l.names()
	if err != nil {
		return err
	}
	sm, err := ReadSortmap(l.dataDir, l.account)
	if err != nil {
		return err
	}
	var warm []*wanderer
	for _, w := range missing {
		if _, ok := cold[pfadSchluessel(w.rel)]; !ok {
			warm = append(warm, w)
		}
	}
	if err := l.readWanderers(ctx, warm, nil); err != nil {
		return err
	}
	// Earlier versions wrote no line for what they deleted. That limit is only the one of the last run, but what was gone before the first match does not
	// count anyway
	limit, _ := time.Parse("2006-01-02", ReadState(l.dataDir, l.account).Str("deletedBefore"))
	aside, rule := l.setAsideHere(names), VanishRule
	for _, w := range missing {
		m, isCold := cold[pfadSchluessel(w.rel)]
		if !isCold && w.head == nil { // the index is behind
			r.Missing++
			continue
		}
		if !limit.IsZero() && (isCold && mailTime(m, time.Now()).Before(limit) || !isCold && !w.date.IsZero() && w.date.Before(limit)) {
			continue
		}
		note := goneLine{Key: w.key, Folder: w.at}
		if aside(w.at) {
			r.left = append(r.left, note)
			continue
		}
		r.Vanished++
		if isCold || o.Account.Backup.Stay {
			r.left = append(r.left, note)
			continue
		}
		origin := names.now(w.at)
		if z, ok := sm.Current(w.rel); ok {
			origin = z.Str("origin")
		}
		r.Items = append(r.Items, ResortItem{Rel: w.rel, Key: w.key, Origin: origin, Rule: &rule, ToMailbox: r.vanishFolder, From: w.head.from, Subject: w.head.subject})
	}
	accepted := 0
	if was.Missing != nil {
		accepted = was.Missing.Accepted
	}
	if of := len(l.seen) + r.Vanished; tooMany(r.Vanished-accepted, of) {
		r.TooMany = &MatchMissing{At: isoNow(), N: r.Vanished, Of: of}
	}
	return nil
}

// conclude writes down what the dry run found, before anything moves.
func (l *look) conclude(r *Reconciliation, o ReconcileOptions, was MatchState) error {
	if err := l.remember(true); err != nil {
		return err
	}
	if err := l.loadAbsent(o.Account); err != nil {
		return err
	}
	if there := l.whole(o.Account.Imap.Host); there != nil && r.TooMany == nil {
		if err := writeThere(l.dataDir, l.account, o.Account.Imap, r.CreatedAt, there); err != nil {
			return err
		}
	}
	baseline := was.Baseline == "" && l.settled && !l.hidesArchive(o.Account.Imap.Host)
	if baseline {
		if err := writeGone(VanishedFileFor(l.dataDir, l.account), r.left); err != nil {
			return err
		}
		r.left = nil
	}
	asks := !was.Moves && r.moves > 0
	if asks {
		r.Preview = &MatchPreview{At: isoNow(), Moves: r.moves, Resorted: r.Resorted}
	}
	return changeMatch(l.dataDir, o.Account, func(m *MatchState) {
		if baseline {
			m.Baseline = isoNow()
		}
		m.Preview, m.Moves = r.Preview, m.Moves || !asks
		m.TriedAt, m.Error = "", ""
		switch {
		case r.TooMany == nil && m.Missing != nil && m.Missing.Accepted == 0:
			m.Missing = nil // they are back
		case r.TooMany != nil:
			m.Missing = r.TooMany
		}
	})
}

// noteMoved writes down the vanished mails that this run moved, going by its log, and those that stay.
func (r *Reconciliation) noteMoved(dataDir, runID string) error {
	lines, err := readJsonl(SortlogFileFor(dataDir, r.Account))
	if err != nil {
		return err
	}
	notes := slices.Clone(r.left)
	for _, z := range lines {
		if z.Str("runId") == runID && z.Str("rule") == VanishRule {
			notes = append(notes, goneLine{Key: z.Str("key"), Folder: path.Dir(z.Str("from")), To: path.Dir(z.Str("to"))})
		}
	}
	return writeGone(VanishedFileFor(dataDir, r.Account), notes)
}

// --- As part of a backup run

// MatchResult: what the full match of a run did.
type MatchResult struct {
	RunID    string        `json:"runId,omitempty"` // of the moves, for undoing them; "": none
	Moved    int           `json:"moved"`           // because they lie elsewhere on the server
	Vanished int           `json:"vanished"`        // nowhere on the server any more, since the match before
	Aside    int           `json:"aside"`           // of these: moved to the folder for them
	Failed   int           `json:"failed"`          // could not be moved, the next match tries again
	Preview  *MatchPreview `json:"preview,omitempty"`
	Missing  *MatchMissing `json:"missing,omitempty"`
	Error    string        `json:"error,omitempty"`

	done bool // everything was matched
}

// blocks says why nothing may be deleted on the server after this ("": it may). A mail that could not be moved in the backup has to stay where the next match
// sees it.
func (m *MatchResult) blocks() string {
	switch {
	case m.Preview != nil:
		return lang.T("Zuerst fragt die Übersicht, ob das Backup die Ordner des Postfachs übernehmen soll.")
	case m.Missing != nil:
		return lang.T("Dort fehlen auffällig viele Mails. Bitte zuerst die Frage in der Übersicht beantworten.")
	case !m.done:
		return lang.T("Das Postfach ließ sich nicht ganz abgleichen: ") + m.Error
	case m.Failed > 0:
		return lang.T("Im Backup ließen sich nicht alle Mails verschieben, zum Beispiel weil eine Datei geöffnet ist.")
	}
	return ""
}

// match matches the mailbox after the fast sync. sync looks at the mails that turned out to be missing in the backup.
func (s *Service) match(ctx context.Context, dataDir string, k accounts.Account, o AccountOptions, sync func() Run) *MatchResult {
	m := &MatchResult{}
	fail := func(err error) *MatchResult {
		text := ""
		if ctx.Err() == nil {
			text = errorText(err, k.Imap)
		}
		m.Error = text
		if err := changeMatch(dataDir, k, func(m *MatchState) { m.TriedAt, m.Error = isoNow(), text }); err != nil {
			o.Events.log(lang.T("Zustand nicht gespeichert: ") + err.Error())
		}
		return m
	}
	o.Events.phase("abgleichen")
	o.Events.log(lang.T("Alles abgleichen: lese, welche Mails in welchem Ordner liegen …"))
	plan, err := PlanReconcile(ctx, ReconcileOptions{DataDir: dataDir, StateDir: s.c.StateDir, Account: k,
		Connect: func(ctx context.Context) (*imapx.Conn, error) { return s.c.Dial(ctx, k.Imap, o.Password, 0) },
		OnProgress: func(p CheckProgress) {
			o.Events.progress(p.Done, p.Total, lang.T("Ordner %d von %d", p.FoldersDone+1, p.Folders)+" | "+p.Folder)
		},
	})
	if err != nil {
		return fail(err)
	}
	if plan.Absent > 0 {
		o.Events.log(lang.T("%d Mails fehlten noch im Backup und werden geladen.", plan.Absent))
		o.Events.phase("sichern")
		if r := sync(); r.Status != "ok" {
			return fail(errors.New(strOr(r.Error)))
		}
		o.Events.phase("abgleichen")
	}
	m.Vanished, m.Preview, m.Missing = plan.Vanished, plan.Preview, plan.TooMany
	switch {
	case m.Missing != nil:
		o.Events.log(lang.T("Auf dem Server fehlen auf einmal %d von %d Mails. Verschoben wird nichts, die Übersicht fragt nach.", m.Missing.N, m.Missing.Of))
		return m
	case m.Preview != nil:
		o.Events.log(lang.T("%d Mails liegen im Backup anders als im Postfach. Verschoben wird noch nichts, die Übersicht fragt nach.", m.Preview.Moves))
		return m
	}
	runID := isoNow()
	res, _, err := plan.Apply(ctx, dataDir, s.c.StateDir, runID, nil)
	if err == nil && res.Cancelled {
		err = context.Canceled
	}
	if res != nil {
		m.Aside = res.Summary.Get(VanishRule)
		m.Moved, m.Failed = res.Moved-m.Aside, res.Failed
		if res.Moved > 0 {
			m.RunID = runID
		}
	}
	if err != nil {
		return fail(err)
	}
	m.done = true
	o.Events.log(m.text())
	return m
}

func (m *MatchResult) text() string {
	text := lang.T("Alles abgeglichen.")
	if m.Moved > 0 {
		text += " " + lang.T("Im Backup verschoben, weil sie auf dem Server woanders liegen: %d.", m.Moved)
	}
	if m.Vanished > 0 {
		text += " " + lang.T("Vom Server verschwunden: %d.", m.Vanished)
	}
	return text
}

// MatchDue: does the full match of this account go along with the next sync, or the deletion period, which needs one?
func (s *Service) MatchDue(k accounts.Account) bool {
	dd, err := s.c.DataDir()
	if err != nil {
		return false
	}
	m, err := ReadMatch(dd.Path, k)
	return err == nil && (Matches(k) && m.Due(k.Backup.Match, s.c.Now()) || m.clearDue(k, s.c.Now()))
}
