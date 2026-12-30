package backup

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"mail-tools/internal/accounts"
	"mail-tools/internal/jsonx"
	"mail-tools/internal/lang"
	"mail-tools/internal/mailparse"
	"mail-tools/internal/rules"
	"mail-tools/internal/search"
	"mail-tools/internal/sorter"
)

// „Backup sortieren“: the mailbox stays as it is, and every new mail is filed by the rules in the backup, once, when it is saved. Afterwards it stays there,
// whatever becomes of it in the mailbox (look.go follows nothing in such an account, and nothing is matched).
//
// A mail is saved in the folder it came from and filed at the end of the same run, when also the sent mails are there, which say whom the owner knows. What is
// not filed yet stands in <account>_unfiled.jsonl, written before the mail itself: {"key": "…"} per line. So a cancelled run, a crash, an open file or rules that
// cannot be read lose nothing, the next run goes on. A mail also stays in it while a rule asks where it comes from and that is still being checked
// (search.Judge.Settled).
//
// Where the mails belong says PlanAccount, as for „Neu sortieren …“. The moves have "filed" in the sortlog: that is no run of its own that one could undo.

// UnfiledFileFor: <dataDir>/<account>_unfiled.jsonl
func UnfiledFileFor(dataDir, name string) string {
	return filepath.Join(dataDir, name+"_unfiled.jsonl")
}

func isFiled(line *jsonx.Object) bool { return get(line, "filed") == true }

// FilingRules gives what PlanAccount needs of the rules of an account: Rules, Fingerprint, Chosen, Judge and Senders. dealings: whom the owner has dealt with, by the
// mails that are not filed yet, or (all) by the whole backup, for an account the search index does not know yet.
type FilingRules func(account string, dealings func(all bool) sorter.Dealings) (PlanOptions, error)

// ErrFileLater, from FilingRules: this account is not to be filed yet. Its mails wait, and nothing is wrong.
var ErrFileLater = errors.New("not to be filed yet")

const (
	filingChecks    = 300 // mails whose signature is checked in one run
	filingCheckSize = 5 << 20
	filingLimit     = 20 * time.Second
	filingNewest    = 200  // headers for the look at the mailbox as a whole
	filingDealt     = 5000 // the newest sent mails, and as many filed ones
)

// filer files the new mails of one account.
type filer struct {
	dataDir, stateDir string
	account           accounts.Account
	root              string
	rules             FilingRules
	events            Events

	names folderNames
	index *Index
	log   *anhaenger // of the file, nil: not open
	bad   bool       // it could not be written, and the owner has heard of that
}

// note writes down that this mail is still to be filed. If that fails it is saved all the same: then it stays in its folder until „Neu sortieren …“.
func (f *filer) note(key string) {
	err := func() (err error) {
		if f.log == nil {
			if f.log, err = oeffneAnhaenger(UnfiledFileFor(f.dataDir, f.account.Name)); err != nil {
				return err
			}
		}
		return f.log.write(jsonx.NewObject().Set("key", key))
	}()
	if err != nil && !f.bad {
		f.bad = true
		f.events.log(lang.T("Es wurde nicht vermerkt, welche Mails noch einzusortieren sind: ") + err.Error())
	}
}

// flush: what note wrote is on the drive.
func (f *filer) flush() error {
	if f == nil || f.log == nil {
		return nil
	}
	return f.log.f.Sync()
}

func (f *filer) close() {
	if f.log != nil {
		f.log.close()
		f.log = nil
	}
}

func readUnfiled(dataDir, account string) (keys map[string]bool, err error) {
	lines, err := readJsonl(UnfiledFileFor(dataDir, account))
	keys = map[string]bool{}
	for _, z := range lines {
		if key := z.Str("key"); key != "" {
			keys[key] = true
		}
	}
	return keys, err
}

// left writes down what is still to be filed.
func (f *filer) left(keys map[string]bool) error {
	file := UnfiledFileFor(f.dataDir, f.account.Name)
	if len(keys) == 0 {
		if err := os.Remove(file); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	var b bytes.Buffer
	for _, key := range slices.Sorted(maps.Keys(keys)) {
		line, _ := json.Marshal(key)
		b.WriteString(`{"key":` + string(line) + "}\n")
	}
	if err := writeSynced(file+".tmp", b.Bytes()); err != nil {
		return err
	}
	return os.Rename(file+".tmp", file)
}

// run files what is to be filed and says how many mails it moved. Whatever goes wrong here, the mails are saved: it does not spoil the backup.
func (f *filer) run(ctx context.Context) (moved int) {
	f.close()
	err := func() error {
		keys, err := readUnfiled(f.dataDir, f.account.Name)
		if err != nil || len(keys) == 0 {
			return err
		}
		f.events.phase("einsortieren")
		if err := f.open(ctx, keys); err != nil || len(keys) == 0 {
			return errors.Join(err, f.left(keys))
		}
		plan, err := f.plan(ctx, keys)
		if err != nil {
			return err
		}
		plan.files = true
		r, err := ApplyAccount(ctx, f.dataDir, plan, isoNow(), nil)
		if r != nil {
			moved = r.Moved
		}
		if err != nil || r.Cancelled {
			return err // those that moved already are where they belong, the next run sees that
		}
		still := map[string]bool{}
		for _, key := range slices.Concat(plan.open, r.failed) {
			still[key] = true
		}
		return f.left(still)
	}()
	switch {
	case ctx.Err() != nil, errors.Is(err, ErrFileLater):
	case err != nil:
		f.events.log(lang.T("Neue Mails sind gesichert, aber noch nicht einsortiert. Die nächste Sicherung versucht es noch einmal: ") + err.Error())
	case moved > 0:
		f.events.log(lang.T("Neue Mails im Backup einsortiert: %d.", moved))
	}
	return moved
}

// open reads what is needed, and takes out of keys the mails that are not to be filed any more: they are gone, or the owner took back a run that moved them.
func (f *filer) open(ctx context.Context, keys map[string]bool) (err error) {
	if f.names, err = readFolders(f.dataDir, f.account.Name); err != nil {
		return err
	}
	if f.index, err = readIndex(ctx, f.dataDir, f.account.Name, f.root); err != nil {
		return err
	}
	sm, err := ReadSortmap(f.dataDir, f.account.Name)
	if err != nil {
		return err
	}
	maps.DeleteFunc(keys, func(key string, _ bool) bool {
		e, ok := f.index.Get(key)
		line, _ := sm.Current(e.Path)
		return !ok || line.Str("undoOf") != ""
	})
	return nil
}

func (f *filer) plan(ctx context.Context, keys map[string]bool) (*ResortPlan, error) {
	var more []string // senders of mails this plan files
	early := false
	look := func(checks bool) (*ResortPlan, error) {
		o, err := f.rules(f.account.Name, func(all bool) sorter.Dealings {
			early = early || all
			d := f.dealings(keys, all)
			d.Filed = append(d.Filed, more...)
			return d
		})
		if err != nil {
			return nil, err
		}
		o.DataDir, o.StateDir, o.Account, o.Keys = f.dataDir, f.stateDir, f.account.Name, keys
		o.Standard = StandardFolder(f.account)
		o.OnProgress = func(p ResortProgress) { f.events.progress(p.Done, p.Total, "") }
		plan, err := PlanAccount(ctx, o)
		if err != nil || !checks || len(plan.open) == 0 || o.Judge == nil {
			return plan, err
		}
		f.check(ctx, o.Judge, plan.open)
		return PlanAccount(ctx, o)
	}
	plan, err := look(true)
	if err != nil || !early {
		return plan, err
	}
	// Of a first backup: mail that has been filed for a while makes its sender known (search.KnownAfter), and soon the index will say so of what is filed now
	before := time.Now().Add(-search.KnownAfter)
	for _, it := range plan.Items {
		if it.Rule != nil && !it.Date.IsZero() && it.Date.Before(before) && !f.names.aside(it.ToMailbox) && !pfadGleich(it.ToMailbox, "INBOX") {
			more = append(more, it.From)
		}
	}
	if !slices.ContainsFunc(plan.Items, func(it ResortItem) bool { return f.names.aside(it.ToMailbox) }) || len(more) == 0 {
		return plan, nil
	}
	return look(false)
}

// newest: the mail folders of the backup that are wanted, the newest first and at most n. They are called by the date of the mail.
func (f *filer) newest(n int, want func(key, folder string) bool) (out []string) {
	for _, key := range f.index.Keys() {
		if e, ok := f.index.Get(key); ok && want(key, path.Dir(e.Path)) {
			out = append(out, e.Path)
		}
	}
	slices.SortFunc(out, func(a, b string) int { return cmp.Compare(path.Base(b), path.Base(a)) })
	return out[:min(n, len(out))]
}

// eml: the file of a mail, "" if it is gone or only in the second copy.
func (f *filer) eml(rel string) string {
	abs := SafeJoin(f.root, rel)
	if abs == "" {
		return ""
	}
	name, _, _ := mailDateien(abs)
	if name == "" {
		return ""
	}
	return filepath.Join(abs, name)
}

func (f *filer) head(rel string) (head []byte, msg *rules.Message) {
	defer func() {
		if recover() != nil {
			head, msg = nil, nil
		}
	}()
	file := f.eml(rel)
	if file == "" {
		return nil, nil
	}
	head, _, err := mailparse.ReadMailHead(file)
	if err != nil {
		return nil, nil
	}
	if msg, _, err = mailparse.HeadMessage(head); err != nil {
		return nil, nil
	}
	return head, msg
}

func (f *filer) dealings(keys map[string]bool, all bool) (d sorter.Dealings) {
	asked := func(key string) bool { return all || keys[key] }
	sent := func(folder string) bool {
		return search.IsSentFolder(folder) || slices.ContainsFunc(f.names.Own, func(x string) bool { return pfadGleich(x, folder) })
	}
	for _, rel := range f.newest(filingDealt, func(key, folder string) bool { return asked(key) && sent(folder) }) {
		if _, msg := f.head(rel); msg != nil {
			d.Sent, d.To = true, append(d.To, msg.To)
		}
	}
	if !all { // the index knows the others
		return d
	}
	until := time.Now().Add(-search.KnownAfter).Format(time.DateOnly)
	n := 0
	for _, rel := range f.newest(1<<30, func(_, folder string) bool {
		return !pfadGleich(folder, "INBOX") && !f.names.own(folder) && !f.names.aside(folder)
	}) {
		if strings.Compare(path.Base(rel), until) >= 0 {
			continue
		}
		if n++; n > filingDealt {
			break
		}
		if _, msg := f.head(rel); msg != nil {
			d.Filed = append(d.Filed, msg.From)
		}
	}
	return d
}

// check finds out where these mails come from, as a sorting run on the server does (sorter/sendercheck.go), but from the files. What it does not get to is left to the
// next run.
func (f *filer) check(ctx context.Context, judge *search.Judge, keys []string) {
	c := judge.Checks(filingLimit)
	read := func(rel string) []byte {
		file := f.eml(rel)
		if fi, err := os.Stat(file); file == "" || err != nil || fi.Size() > filingCheckSize {
			return nil
		}
		raw, _ := os.ReadFile(file)
		return raw
	}
	mails := func(rels []string) {
		for part := range slices.Chunk(rels, 20) {
			var raws [][]byte
			for _, rel := range part {
				if raw := read(rel); raw != nil {
					raws = append(raws, raw)
				}
			}
			if !c.Mails(ctx, raws) {
				return
			}
		}
	}
	var sample []string
	var heads [][]byte
	newest := func(look func(context.Context, [][]byte, func([]int) error) error) {
		if sample == nil {
			for _, rel := range f.newest(filingNewest, func(_, folder string) bool { return !f.names.own(folder) && !f.names.aside(folder) }) {
				if head, _ := f.head(rel); head != nil {
					sample, heads = append(sample, rel), append(heads, head)
				}
			}
		}
		look(ctx, heads, func(which []int) error { // its error says only that the DNS did not answer
			var rels []string
			for _, i := range which {
				rels = append(rels, sample[i])
			}
			mails(rels)
			return nil
		})
	}
	if c.WantsNotes() {
		newest(c.Learn)
	}
	want := map[string]bool{}
	for _, key := range keys {
		want[key] = true
	}
	var whole, open []string
	for _, rel := range f.newest(filingChecks, func(key, _ string) bool { return want[key] }) {
		head, msg := f.head(rel)
		if msg == nil {
			continue
		}
		open = append(open, rel)
		if c.Head(head, msg) {
			whole = append(whole, rel)
		}
	}
	mails(whole)
	if slices.ContainsFunc(open, func(rel string) bool {
		head, msg := f.head(rel)
		return msg != nil && c.WantsTest(head, msg)
	}) {
		newest(c.Test)
	}
}
