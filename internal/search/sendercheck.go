package search

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"mail-tools/internal/mailparse"
)

// The step after the index: new mails whose provider left no note that counts, and that sorting has not checked because their
// origin did not matter there, are checked from the backup. The search in attachments and the newsletters need the others too.

const (
	stepLimit   = 2 * time.Minute // for the whole step, see Checks
	stepBatch   = 50              // so many mails are checked before the index gets their results
	stepMax     = 25 << 20        // bytes; larger mails are left unchecked
	stepTestDay = 1               // the self-test is repeated daily, here the mails of all folders are at hand
	stepHeads   = 300             // so many of the newest mails are looked through for it, and for learning
	stepReaders = 8               // headers read side by side
)

type senderDoc struct {
	id                    int64
	account, eml, address string
}

// checkSenders first looks at each mailbox as a whole: where its provider puts its note, and the self-test. Then it checks these
// mails and enters the confirmed ones in the index. What was checked stays when cancelled.
func (x *indexRun) checkSenders(db *dbConn) error {
	if x.SenderChecks == nil {
		return nil
	}
	x.mu.Lock()
	x.stats.Phase = "absender"
	x.mu.Unlock()
	x.melde(true)
	w, err := newWriter(context.Background(), db)
	if err != nil {
		return err
	}
	defer w.close()
	accounts, err := x.docAccounts(db)
	if err != nil {
		return err
	}
	until := time.Now().Add(stepLimit)
	for _, a := range accounts { // before the mails, a note may count for them then
		if x.aborted() {
			break
		}
		c := x.judge(a).Checks(time.Until(until))
		if err := x.look(db, c); err != nil {
			return err
		}
		if err := x.applyPlaces(db, w, c.j); err != nil {
			return err
		}
	}
	docs, err := x.uncheckedDocs(db)
	if err != nil {
		return err
	}
	for account, list := range docs {
		j := x.judge(account)
		c := j.Checks(time.Until(until))
		for len(list) > 0 && !x.aborted() {
			n := min(stepBatch, len(list))
			if err := x.checkBatch(db, w, j, c, list[:n]); err != nil {
				return err
			}
			list = list[n:]
		}
	}
	if x.aborted() {
		return errAbbruch
	}
	return nil
}

// uncheckedDocs: mails without a word about their sender, by account: those of the last days, and those that came into the index
// just now, whatever date the sender gave them. Spam only counts for the newsletters, which have to know when a sender one gets
// other mails from ends up there.
func (x *indexRun) uncheckedDocs(db *dbConn) (map[string][]senderDoc, error) {
	ids := make([]string, len(x.unchecked))
	for i, id := range x.unchecked {
		ids[i] = strconv.FormatInt(id, 10)
	}
	rows, err := db.QueryContext(context.Background(), `SELECT d.id, d.account, d.eml, d.sender_addr, d.folder FROM docs d
    WHERE d.note = ? AND d.trash = 0 AND d.sender_addr <> '' AND d.size <= ? AND (d.date_ts >= ? OR d.id IN (`+strings.Join(ids, ",")+`))
    AND (d.spam = 0 OR d.unsub > 0 AND EXISTS (SELECT 1 FROM docs o WHERE o.unsub > 0 AND o.spam = 0 AND o.trash = 0 AND o.account = d.account AND o.sender_addr = d.sender_addr))
    ORDER BY d.date_ts DESC, d.id DESC`, noteNone, stepMax, time.Now().Add(-newFor-24*time.Hour).UnixMilli())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	docs, err := scanSenderDocs(rows)
	out := map[string][]senderDoc{}
	for _, d := range docs {
		out[d.account] = append(out[d.account], d)
	}
	return out, err
}

// scanSenderDocs: id, account, eml, sender_addr and folder of each row, without the owner's own mails
func scanSenderDocs(rows *sql.Rows) (out []senderDoc, err error) {
	for rows.Next() {
		var d senderDoc
		var folder string
		if err := rows.Scan(&d.id, &d.account, &d.eml, &d.address, &folder); err != nil {
			return nil, err
		}
		if !isSentFolder(folder) && !IsDraftsFolder(folder) {
			out = append(out, d)
		}
	}
	return out, rows.Err()
}

func (x *indexRun) checkBatch(db *dbConn, w *writer, j *Judge, c *Checks, list []senderDoc) error {
	raws := make([][]byte, len(list))
	var whole [][]byte
	for i, d := range list {
		file, err := x.find(d.account, d.eml)
		if err != nil { // only in the second copy, which is out of reach
			continue
		}
		raw, err := os.ReadFile(file)
		if err != nil {
			continue // gone or moved since: the next update
		}
		raws[i] = raw
		if _, missing := j.origin(raw, d.address); missing == openMail && c.head(raw) {
			whole = append(whole, raw)
		}
	}
	if len(whole) > 0 {
		c.Mails(x.ctx, whole)
	}
	return tx(db, func() error {
		for i, d := range list {
			if raws[i] == nil {
				continue
			}
			if note := j.note(raws[i], d.address); note != noteNone {
				unsub, _ := unsubOf(raws[i], j, d.address)
				if _, err := w.exec("updateNote", note, unsub, d.id); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

func (x *indexRun) docAccounts(db *dbConn) ([]string, error) {
	rows, err := db.QueryContext(context.Background(), `SELECT DISTINCT account FROM docs`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var a string
		if err := rows.Scan(&a); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// look: Checks.Learn and Checks.Test with the newest mails of the backup
func (x *indexRun) look(db *dbConn, c *Checks) error {
	learn, test := c.learnDue(true), c.testDue(stepTestDay)
	if !learn && !test {
		return nil
	}
	rows, err := db.QueryContext(context.Background(), `SELECT eml, folder FROM docs WHERE account = ? AND spam = 0 AND trash = 0 AND size <= ?
    ORDER BY date_ts DESC`, c.j.account, stepMax)
	if err != nil {
		return err
	}
	var files []string
	for len(files) < stepHeads && rows.Next() { // received ones, however many the owner has sent
		var eml, folder string
		if err := rows.Scan(&eml, &folder); err != nil {
			rows.Close()
			return err
		}
		if isSentFolder(folder) || IsDraftsFolder(folder) {
			continue
		}
		if file, err := x.find(c.j.account, eml); err == nil {
			files = append(files, file)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	var from []string
	var heads [][]byte
	for _, f := range files {
		if head, _, err := mailparse.ReadMailHead(f); err == nil {
			from, heads = append(from, f), append(heads, head)
		}
	}
	load := func(which []int) error {
		var mails [][]byte
		for _, i := range which {
			if raw, err := os.ReadFile(from[i]); err == nil {
				mails = append(mails, raw)
			}
		}
		c.Mails(x.ctx, mails)
		return nil
	}
	if learn {
		if err := c.Learn(x.ctx, heads, load); err != nil {
			return err
		}
	}
	if test {
		return c.Test(x.ctx, heads, load)
	}
	return nil
}

// applied: with which places the notes of an account were entered in the index (meta)
type applied struct {
	Places []Place `json:"places"`
	Before int     `json:"before"`         // so many mails are older than the open place
	Away   int64   `json:"away,omitempty"` // a mail that could not be read, because the second copy was out of reach
}

// noteDoc: a received mail in the index
type noteDoc struct {
	senderDoc
	aside       bool // in spam or trash
	note, unsub int
}

// applyPlaces: if other places count in a mailbox than when its mails were indexed, all of them are looked at again: first for the days
// since when the note stands there, then for what it says. That takes their headers only.
func (x *indexRun) applyPlaces(db *dbConn, w *writer, j *Judge) error {
	if j == nil || j.places == nil || providerFor(j.host) != nil {
		return nil
	}
	l, err := j.places.Get(j.account)
	if err != nil {
		return err
	}
	key := "sender-notes:" + j.account
	var was applied
	if v := getMeta(db, key); v != nil {
		json.Unmarshal([]byte(*v), &was)
	}
	before := 0
	if p := l.open(); p != nil {
		if before, err = x.mailsBefore(db, j.account, p.First); err != nil {
			return err
		}
	}
	// Older mails came into the backup since: maybe the note counts for them as well
	if slices.Equal(was.Places, l.Places) && before < was.Before+was.Before/10+learnMails && !x.back(db, j.account, was.Away) {
		return nil
	}
	docs, err := x.noteDocs(db, j.account)
	if err != nil {
		return err
	}
	var mu sync.Mutex
	now := applied{}
	read := func(do func(d noteDoc, head []byte)) {
		parallel(x.ctx, stepReaders, len(docs), func(i int) {
			file, err := x.find(docs[i].account, docs[i].eml)
			if err != nil {
				mu.Lock()
				now.Away = docs[i].id
				mu.Unlock()
				return
			}
			if head, _, err := mailparse.ReadMailHead(file); err == nil {
				do(docs[i], head)
			}
		})
	}
	if p := l.open(); p != nil {
		var s, near []sighting
		read(func(d noteDoc, head []byte) {
			h := headerLines(head)
			at, ok := delivered(h)
			if !ok {
				return
			}
			should, hit := p.sight(h)
			beside, nearHit := p.nearSight(h)
			mu.Lock()
			defer mu.Unlock()
			// A note in spam proves nothing, a missing one does: a forged one could have stood there
			if should && !(d.aside && hit) {
				s = append(s, sighting{at: at, org: fromOrg(h, d.address), hit: hit})
			}
			if beside && !(d.aside && nearHit) {
				near = append(near, sighting{at: at, hit: nearHit})
			}
		})
		if x.aborted() {
			return errAbbruch
		}
		l.trace(p.history(s, near))
		if err := j.places.Put(j.account, l); err != nil {
			return err
		}
		if now.Before, err = x.mailsBefore(db, j.account, l.open().First); err != nil {
			return err
		}
	}
	var changed []noteDoc
	read(func(d noteDoc, head []byte) {
		note := j.note(head, d.address)
		unsub, _ := unsubOf(head, j, d.address)
		if note != d.note || unsub != d.unsub {
			d.note, d.unsub = note, unsub
			mu.Lock()
			defer mu.Unlock()
			changed = append(changed, d)
		}
	})
	if x.aborted() {
		return errAbbruch
	}
	now.Places = l.Places
	v, err := json.Marshal(now)
	if err != nil {
		return err
	}
	return tx(db, func() error {
		for _, d := range changed {
			if _, err := w.exec("updateNote", d.note, d.unsub, d.id); err != nil {
				return err
			}
		}
		// Old mails that were done with because of a note may be without one now. Those checked already keep their result.
		if _, err := db.ExecContext(context.Background(), `DELETE FROM old_checks WHERE again = 0 AND id IN (SELECT id FROM docs WHERE account = ?)`, j.account); err != nil {
			return err
		}
		return setMeta(db, key, string(v))
	})
}

func (x *indexRun) mailsBefore(db *dbConn, account, day string) (n int, err error) {
	t, err := time.Parse(time.DateOnly, day)
	if err != nil {
		return 0, err
	}
	err = db.QueryRowContext(context.Background(), `SELECT count(*) FROM docs WHERE account = ? AND date_ts < ?`, account, t.UnixMilli()).Scan(&n)
	return n, err
}

// back: this mail can be read again, so the second copy is in reach.
func (x *indexRun) back(db *dbConn, account string, id int64) bool {
	var eml string
	if id == 0 || db.QueryRowContext(context.Background(), `SELECT eml FROM docs WHERE id = ?`, id).Scan(&eml) != nil {
		return false
	}
	_, err := x.find(account, eml)
	return err == nil
}

func (x *indexRun) noteDocs(db *dbConn, account string) ([]noteDoc, error) {
	rows, err := db.QueryContext(context.Background(), `SELECT id, account, eml, coalesce(sender_addr, ''), folder, spam + trash > 0, note, unsub FROM docs WHERE account = ?`, account)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []noteDoc
	for rows.Next() {
		var d noteDoc
		var folder string
		if err := rows.Scan(&d.id, &d.account, &d.eml, &d.address, &folder, &d.aside, &d.note, &d.unsub); err != nil {
			return nil, err
		}
		if !isSentFolder(folder) && !IsDraftsFolder(folder) {
			out = append(out, d)
		}
	}
	return out, rows.Err()
}
