package backup

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"

	"mail-tools/internal/lang"
	"mail-tools/internal/rules"
	"mail-tools/internal/search"
)

// Measuring a set of rules, single rules or a condition on the backed-up mails (cmd/rules -measure): how many mails they hit, by where
// these lie today. Only reads: no file is written, no server and no DNS asked.
//
// Every mail is looked at as if it came into the inbox now, in the two passes of sorting. The owner's own mails (sent ones, drafts)
// are left out, no rule ever sees them. Whom the owner knows plays no part (search.Senders.Spares): the numbers are those of the rules alone.
//
// With an older set beside it (cmd/rules -against) both are applied to every mail in one go, and what counts is where it would go.

// MeasureGroup is where a mail lies today.
type MeasureGroup int

const (
	MeasureGenuine MeasureGroup = iota // everything that is none of the others
	MeasureSpam
	MeasurePhishing
	MeasureTrash
)

// MeasureCounts: numbers by MeasureGroup.
type MeasureCounts [4]int

func (c MeasureCounts) Sum() (n int) {
	for _, x := range c {
		n += x
	}
	return n
}

type MeasureOptions struct {
	DataDir  string
	Accounts []string     // empty: all that have a backup
	Rules    rules.Source // to be measured
	Folders  Rules        // where the mails were sorted to: the rules of the data folder, which may be others, and the folders the owner chose

	// Both empty: the set as a whole, each mail counts for the rule that sorts it. Else each of these by itself, whatever other rules say.
	RuleIDs   []string
	Condition *rules.Rule // rules.CompileCondition

	Against *rules.Source // compare with this older set: which mails Rules would sort elsewhere (Measured.Changes); only for the set as a whole

	Examples   int                                // so many hits per rule and group, the newest
	Judge      func(account string) *search.Judge // nil: the origin of all mails is unchecked
	Cold       *Upkeep                            // to read mails that are only in the second copy; nil: they are only counted
	OnProgress func(account string, mails int)
}

// Measured is the result.
type Measured struct {
	Accounts []string
	Mails    MeasureCounts // all that were measured
	Rules    []*MeasuredRule
	None     MeasureCounts // no rule hits them; only for the set as a whole

	// Only with Against. The three together are all mails that were measured.
	Same       MeasureCounts    // the same rule, the same folder
	SameFolder MeasureCounts    // another rule or none, but the mail comes into the same folder or stays all the same
	Changes    []*MeasureChange // it comes elsewhere, the most mails first

	Own        int   // left out: sent mails and drafts
	NoEml      int   // left out: without the mail itself
	Unreadable int   // left out
	NoText     int   // measured, but without the content rules
	Cold       int   // measured, read from the second copy
	Away       int   // left out: only in the second copy, which cannot be read now
	AwayWhy    error // why

	NoPhishing bool // the rules of the data folder have no folder of its own for it: it counts as spam
}

// MeasuredRule: the hits of one rule.
type MeasuredRule struct {
	Rule *rules.Rule // MeasureOptions.Condition for the condition
	Hits MeasureCounts

	// For single rules only:
	Alone  MeasureCounts   // hits that no other rule of the set has
	Others []*MeasuredRule // which rules sort the rest of the hits when this one is not there (only Rule and Hits), the most first

	Examples [4][]MeasureExample
}

// MeasureChange: the mails that Old sorted and New sorts, into another folder. nil: no rule.
type MeasureChange struct {
	Old, New *rules.Rule
	Hits     MeasureCounts
	Examples [4][]MeasureExample
}

// MeasureExample is a hit. File: the .eml.
type MeasureExample struct{ From, Subject, File string }

func ruleKey(r *rules.Rule) string { return r.File + "\x00" + r.ID }

// changeKey is one side of a change. The file is no part of it: a rule that only moved to another one is still the same.
type changeKey struct {
	id, folder string
	off        bool
}

func changeKeyOf(r *rules.Rule) changeKey {
	if r == nil {
		return changeKey{}
	}
	return changeKey{r.ID, r.Folder, r.Off}
}

func (k changeKey) compare(b changeKey) int {
	return cmp.Or(cmp.Compare(k.id, b.id), cmp.Compare(k.folder, b.folder))
}

// measureProbe is a rule measured by itself, with the others of the account.
type measureProbe struct {
	rule   []*rules.Rule // just this one
	others []*rules.Rule
}

// measureAccount: what the mails of an account are measured with.
type measureAccount struct {
	name   string
	rules  []*rules.Rule
	probes []measureProbe
	old    []*rules.Rule // MeasureOptions.Against
	judge  *search.Judge
	places measurePlaces

	chosen, oldChosen map[string]string // Rules.Chosen for either set
}

type measureJob struct {
	a     *measureAccount
	file  string
	group MeasureGroup
	cold  bool
}

type measureHit struct {
	rule  *rules.Rule
	other *rules.Rule // sorts the mail when rule is not there
}

// measuredMail is what the rules make of one mail.
type measuredMail struct {
	msg    *rules.Message
	hits   []measureHit
	old    *rules.Rule // with MeasureOptions.Against: what sorted it before
	noText bool
}

// Measure measures. See MeasureOptions.
func Measure(ctx context.Context, o MeasureOptions) (*Measured, error) {
	single := len(o.RuleIDs) > 0 || o.Condition != nil
	accounts, err := search.AccountDirs(o.DataDir)
	if err != nil {
		return nil, err
	}
	for _, a := range o.Accounts {
		if !slices.Contains(accounts, a) {
			return nil, fmt.Errorf("Konto „%s“ hat kein Backup in %s (dort: %s)", a, o.DataDir, cmp.Or(strings.Join(accounts, ", "), "keines"))
		}
	}
	if len(o.Accounts) > 0 {
		accounts = o.Accounts
	}
	if len(accounts) == 0 {
		return nil, fmt.Errorf("in %s liegt kein Backup", o.DataDir)
	}

	c := &measuring{single: single, against: o.Against != nil, examples: o.Examples, out: &Measured{Accounts: accounts}, rules: map[string]*measuredRule{},
		changes: map[[2]changeKey]*MeasureChange{}, progress: o.OnProgress}
	var list []*measureAccount
	found := map[string]bool{}
	for _, name := range accounts {
		a := &measureAccount{name: name}
		if a.rules, err = o.Rules.Load(name); err != nil {
			return nil, err
		}
		if a.places, err = o.Folders.measurePlaces(name); err != nil {
			return nil, err
		}
		if o.Against != nil {
			if err = a.against(o); err != nil {
				return nil, err
			}
		}
		c.out.NoPhishing = c.out.NoPhishing || len(a.places.phishing) == 0
		if o.Judge != nil {
			a.judge = o.Judge(name)
		}
		for i, r := range a.rules {
			if single && !slices.Contains(o.RuleIDs, r.ID) {
				continue
			}
			found[r.ID] = true
			c.rule(r)
			if single {
				a.probes = append(a.probes, measureProbe{[]*rules.Rule{r}, slices.Concat(a.rules[:i], a.rules[i+1:])})
			}
		}
		if o.Condition != nil {
			c.rule(o.Condition)
			a.probes = append(a.probes, measureProbe{[]*rules.Rule{o.Condition}, a.rules})
		}
		list = append(list, a)
	}
	for _, id := range o.RuleIDs {
		if !found[id] {
			return nil, fmt.Errorf("die Regel „%s“ gibt es im Regelordner nicht (für die gemessenen Konten)", id)
		}
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	jobs := make(chan measureJob, 256)
	var wg sync.WaitGroup
	for range max(4, runtime.NumCPU()/2) { // the owner goes on working
		wg.Go(func() {
			for j := range jobs {
				if ctx.Err() == nil {
					c.mail(j)
				}
			}
		})
	}
	for _, a := range list {
		if err = c.account(ctx, a, o, jobs); err != nil {
			cancel()
			break
		}
	}
	close(jobs)
	wg.Wait()
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		return nil, err
	}
	return c.result(), nil
}

// measuring collects the results.
type measuring struct {
	single   bool
	against  bool
	examples int
	progress func(account string, mails int)

	mu      sync.Mutex
	out     *Measured
	rules   map[string]*measuredRule // by ruleKey
	order   []*measuredRule
	changes map[[2]changeKey]*MeasureChange // from, to
}

type measuredRule struct {
	MeasuredRule
	others map[string]*MeasuredRule
}

func (c *measuring) rule(r *rules.Rule) *measuredRule {
	k := ruleKey(r)
	if c.rules[k] == nil {
		m := &measuredRule{MeasuredRule{Rule: r}, map[string]*MeasuredRule{}}
		c.rules[k] = m
		c.order = append(c.order, m)
	}
	return c.rules[k]
}

// account names the mails of an account, those in the backup folder and those that are only in the second copy.
func (c *measuring) account(ctx context.Context, a *measureAccount, o MeasureOptions, jobs chan<- measureJob) error {
	root := filepath.Join(o.DataDir, a.name)
	own := 0
	send := func(file, folder string, cold bool) {
		if search.IsOwnFolder(folder) {
			own++
			return
		}
		select {
		case jobs <- measureJob{a, file, a.places.group(folder), cold}:
		case <-ctx.Done():
		}
	}
	files := make(chan string, 256)
	failed := make(chan error, 1)
	noEml := 0
	go func() {
		failed <- walkEml(ctx, root, files, func(dir string) {
			if !search.IsOwnFolder(path.Dir(relVon(root, dir))) {
				noEml++
			}
		})
	}()
	for f := range files {
		send(f, path.Dir(path.Dir(relVon(root, f))), false)
	}
	if err := <-failed; err != nil {
		return err
	}
	cold, err := loadCold(o.DataDir, a.name)
	if err != nil {
		return err
	}
	away, damaged := 0, 0
	var why error
	for _, m := range cold {
		folder := path.Dir(m.Path)
		switch {
		case exists(SafeJoin(root, m.Path)): // the run that takes it away was cut off
		case search.IsOwnFolder(folder):
			own++
		case m.eml() == "":
			damaged++
		case away > 0: // the copy is not asked again
			away++
		case o.Cold == nil:
			away, why = 1, errors.New("die zweite Kopie wird nicht gelesen")
		default:
			file, _, err := o.Cold.ColdFile(a.name, m.Path+"/"+m.eml())
			if err != nil {
				away, why = 1, err
				continue
			}
			send(file, folder, true)
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.out.Own += own
	c.out.NoEml += noEml
	c.out.Unreadable += damaged
	c.out.Away += away
	c.out.AwayWhy = cmp.Or(c.out.AwayWhy, why)
	return ctx.Err()
}

func (c *measuring) mail(j measureJob) {
	m, err := j.a.measure(j.file, c.single)
	c.mu.Lock()
	defer c.mu.Unlock()
	if err != nil {
		c.out.Unreadable++
		return
	}
	c.out.Mails[j.group]++
	if n := c.out.Mails.Sum(); n%5000 == 0 && c.progress != nil {
		c.progress(j.a.name, n)
	}
	if j.cold {
		c.out.Cold++
	}
	if m.noText {
		c.out.NoText++
	}
	if len(m.hits) == 0 {
		c.out.None[j.group]++
	}
	example := MeasureExample{m.msg.From, m.msg.Subject, j.file}
	if c.against {
		var now *rules.Rule
		if len(m.hits) > 0 {
			now = m.hits[0].rule
		}
		c.compare(j, m.old, now, example)
	}
	for _, h := range m.hits {
		r := c.rule(h.rule)
		r.Hits[j.group]++
		if h.other != nil {
			k := ruleKey(h.other)
			if r.others[k] == nil {
				r.others[k] = &MeasuredRule{Rule: h.other}
			}
			r.others[k].Hits[j.group]++
		} else if c.single {
			r.Alone[j.group]++
		}
		r.Examples[j.group] = newestOf(r.Examples[j.group], example, c.examples)
	}
}

// compare counts a mail by what the older set and this one make of it. c.mu is held.
func (c *measuring) compare(j measureJob, old, now *rules.Rule, example MeasureExample) {
	from, to := changeKeyOf(old), changeKeyOf(now)
	switch {
	case placeOf(old, j.a.oldChosen) != placeOf(now, j.a.chosen):
		k := [2]changeKey{from, to}
		x := c.changes[k]
		if x == nil {
			x = &MeasureChange{Old: old, New: now}
			c.changes[k] = x
		}
		x.Hits[j.group]++
		x.Examples[j.group] = newestOf(x.Examples[j.group], example, c.examples)
	case from.id != to.id:
		c.out.SameFolder[j.group]++
	default:
		c.out.Same[j.group]++
	}
}

// against loads the older set, and which folders the owner's choice makes of the keys of either.
func (a *measureAccount) against(o MeasureOptions) (err error) {
	if a.old, err = o.Against.Load(a.name); err == nil {
		a.oldChosen, err = Rules{Source: *o.Against, FolderPaths: o.Folders.FolderPaths}.Chosen(a.name)
	}
	if err != nil {
		return fmt.Errorf("alter Regelstand: %w", err)
	}
	a.chosen, err = Rules{Source: o.Rules, FolderPaths: o.Folders.FolderPaths}.Chosen(a.name)
	return err
}

// placeOf: the folder a rule brings a mail to, as placeKey writes it. "": it stays where it is.
func placeOf(r *rules.Rule, chosen map[string]string) string {
	if r == nil || r.Off || r.Stays() {
		return ""
	}
	return placeKey(cmp.Or(chosen[r.Folder], TargetMailbox(r.Path)))
}

// measure: which rules hit the mail, in a single measurement each of the probes, else the one that sorts it.
func (a *measureAccount) measure(file string, single bool) (m measuredMail, err error) {
	defer func() {
		if recover() != nil {
			err = lang.Error("Mail nicht lesbar")
		}
	}()
	head, msg, err := readMessage(file, a.judge)
	if err != nil {
		return m, err
	}
	m.msg = msg
	sorts := func(rs []*rules.Rule) *rules.Rule {
		r, _, _, unreadable := einordnen(file, head, msg, nil, rs, "INBOX", rules.HasContentRules(rs))
		m.noText = m.noText || unreadable
		return r
	}
	if !single {
		if r := sorts(a.rules); r != nil {
			m.hits = append(m.hits, measureHit{rule: r})
		}
		m.old = sorts(a.old) // without Against there are none
		return m, nil
	}
	for _, p := range a.probes {
		if r := sorts(p.rule); r != nil {
			m.hits = append(m.hits, measureHit{r, sorts(p.others)})
		}
	}
	return m, nil
}

// newestOf adds a hit to the n newest ones, by the name of the mail folder, which begins with the date.
func newestOf(list []MeasureExample, x MeasureExample, n int) []MeasureExample {
	newer := func(a, b MeasureExample) int {
		return cmp.Or(cmp.Compare(filepath.Base(filepath.Dir(b.File)), filepath.Base(filepath.Dir(a.File))), cmp.Compare(a.File, b.File))
	}
	if n <= 0 || len(list) == n && newer(x, list[n-1]) > 0 {
		return list
	}
	at, _ := slices.BinarySearchFunc(list, x, newer)
	list = slices.Insert(list, at, x)
	return list[:min(n, len(list))]
}

func (c *measuring) result() *Measured {
	for _, m := range c.order {
		for _, x := range m.others {
			m.Others = append(m.Others, x)
		}
		slices.SortFunc(m.Others, func(a, b *MeasuredRule) int {
			return cmp.Or(cmp.Compare(b.Hits.Sum(), a.Hits.Sum()), cmp.Compare(ruleKey(a.Rule), ruleKey(b.Rule)))
		})
		c.out.Rules = append(c.out.Rules, &m.MeasuredRule)
	}
	// As they apply: those of an account before the common ones, which came with the first account already
	slices.SortStableFunc(c.out.Rules, func(a, b *MeasuredRule) int {
		return cmp.Compare(measureOrder(a.Rule), measureOrder(b.Rule))
	})
	c.out.Changes = slices.SortedFunc(maps.Values(c.changes), func(a, b *MeasureChange) int {
		return cmp.Or(cmp.Compare(b.Hits.Sum(), a.Hits.Sum()), changeKeyOf(a.Old).compare(changeKeyOf(b.Old)), changeKeyOf(a.New).compare(changeKeyOf(b.New)))
	})
	return c.out
}

func measureOrder(r *rules.Rule) int {
	switch {
	case r.ID == "": // the condition
		return 2
	case strings.HasPrefix(r.File, "common/"):
		return 1
	}
	return 0
}

// --- Where a mail lies

const phishingKey = "spamPhishing"

// measurePlaces: the folders for spam and phishing of an account, as placeKey writes them.
type measurePlaces struct{ spam, phishing []string }

// measurePlaces: the folders of all keys that begin with „spam“, the way the program names them in the backup of the account. Phishing
// counts as spam where it goes into the same folder.
func (r Rules) measurePlaces(account string) (p measurePlaces, err error) {
	folders, err := r.Source.Folders()
	if err != nil {
		return p, err
	}
	chosen, err := r.Chosen(account)
	if err != nil {
		return p, err
	}
	for _, f := range folders {
		if !strings.HasPrefix(f.Key, "spam") {
			continue
		}
		into := &p.spam
		if f.Key == phishingKey {
			into = &p.phishing
		}
		*into = append(*into, placeKey(TargetMailbox(f.Path)))
		if f.NotJunk != nil {
			*into = append(*into, placeKey(TargetMailbox(f.NotJunk)))
		}
		if to := chosen[f.Key]; to != "" {
			*into = append(*into, placeKey(to))
		}
	}
	p.phishing = slices.DeleteFunc(p.phishing, func(f string) bool { return slices.Contains(p.spam, f) })
	return p, nil
}

// placeKey makes folders comparable; some servers separate the levels with dots.
func placeKey(folder string) string { return strings.ReplaceAll(NormMailbox(folder), ".", "/") }

func (p measurePlaces) group(folder string) MeasureGroup {
	k := placeKey(folder)
	in := func(places []string) bool {
		return slices.ContainsFunc(places, func(f string) bool { return k == f || strings.HasPrefix(k, f+"/") })
	}
	switch {
	case search.IsTrashFolder(folder):
		return MeasureTrash
	case in(p.phishing):
		return MeasurePhishing
	case in(p.spam) || search.IsSpamFolder(folder):
		return MeasureSpam
	}
	return MeasureGenuine
}
