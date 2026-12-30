package backup

import (
	"context"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"mail-tools/internal/accounts"
	"mail-tools/internal/jsonx"
	"mail-tools/internal/mailparse"
	"mail-tools/internal/rules"
	"mail-tools/internal/search"
	"mail-tools/internal/sorter"
)

// Where do the rules want the mails of the backup? One answer for everything that asks: filing new mails while they are saved (filing.go), „Neu sortieren …“,
// and the hint after a change of the rules. Only so „Neu sortieren“ right after a backup finds nothing to do.
//
// The rules see a mail as if it had just come into the folder it was saved from, read and old enough for every rule. As on the server (sorter/folderrules.go),
// a folder with rules of its own has only those, and a mail goes on from folder to folder until no rule moves it any more. Without a rule it goes back to the
// folder it came from, unless its group is switched off: then it stays where it is.
//
// Sent mails, drafts, spam and trash keep what they hold, and only a mail a rule put there goes on from there. What the owner filed stays as well, in
// Mail-Tools or in the mail program, and what was set aside for them. Both are only an offer if the owner chose the folder they lie in. So is, in an
// account whose mailbox is sorted, what lies in another folder than the default one without Mail-Tools having put it there: as on the server (sorter/resort.go).

// PlanOptions for PlanAccount.
type PlanOptions struct {
	DataDir     string
	StateDir    string // of the sorter: its log says what the owner filed ("": not asked)
	Account     string
	Standard    string // the default folder of the account on the server; "": the inbox
	Rules       []*rules.Rule
	Fingerprint *string
	OnProgress  func(ResortProgress)
	Concurrency int
	Judge       *search.Judge     // where the mails come from, for rules with "origin"; it looks nothing up in the DNS. nil: all are unchecked
	Chosen      map[string]string // Rules.Chosen
	Senders     *search.Senders   // whom the owner knows today: spam rules pass them over; nil: nobody can tell

	Sorted   bool            // the mailbox is sorted
	OnServer map[string]bool // mails that lie on the server, by key: they are sorted there, and the backup follows
	Folders  []string        // only what lies in these folders of the backup (FoldersOf); nil: everywhere
	Keys     map[string]bool // only these mails; nil: all
	Moved    bool            // only what Mail-Tools put where it is by a rule

	Since         string // only mails of this day or later (2026-01-31); "": all
	StandardSince string // the same for what lies in the default folder without a rule having put it there („Nur Mails ab“ of a sorted mailbox)
}

// tooOld: the owner left out mails of that time. One without a date is never too old.
func (p *planner) tooOld(c candidate, date time.Time) bool {
	since := p.Since
	if since == "" && c.standard {
		since = p.StandardSince
	}
	from, err := time.ParseInLocation(time.DateOnly, since, time.Local)
	return err == nil && !date.IsZero() && date.Before(from)
}

// StandardFolder: the default folder of the account, for PlanOptions.Standard.
func StandardFolder(k accounts.Account) string {
	if len(k.Sorter.Sources) == 0 {
		return ""
	}
	return k.Sorter.Sources[0]
}

// FoldersOf: the folders of the backup for these of the server.
func FoldersOf(dataDir, account string, mailboxes []string) ([]string, error) {
	names, err := readFolders(dataDir, account)
	return folderPaths(names.Layout, mailboxes), err
}

// How a mail came to lie where it does
type placedBy int

const (
	byNobody placedBy = iota // it was saved there, or went back there
	byRule
	byOwner // in Mail-Tools or in the mail program
	byCheck // set aside, because nothing confirms its sender
)

type candidate struct {
	rel, key string
	origin   string // where it goes back to if no rule matches
	start    string // the folder whose rules meet it first
	standard bool   // it waits in the default folder
	offered  bool
}

type planResult struct {
	kind         string // missing, noEml, error, tooOld, mail
	c            candidate
	msg          *rules.Message
	last         *rules.Rule // the rule that has the last word; nil: none matches
	to           string      // where the mail belongs; "": it stays where it is
	spared       bool
	text, noText bool // its text was read, or could not be
	open         bool // a rule asks where it comes from, and that is still being checked
}

// PlanAccount works out what the rules would move in the backup of an account. It moves and writes nothing.
func PlanAccount(ctx context.Context, o PlanOptions) (*ResortPlan, error) {
	t0 := time.Now()
	root, err := AccountRoot(o.DataDir, o.Account)
	if err != nil {
		return nil, err
	}
	plan := &ResortPlan{Account: o.Account, Fingerprint: o.Fingerprint, CreatedAt: isoNow(), SourceDirs: []string{}, Items: []ResortItem{}, ContentRules: []string{},
		Examples: map[string][]Example{}, Folders: map[string]string{}}
	if !istOrdner(root) {
		plan.NoBackup = true
		return plan, nil
	}
	p := &planner{PlanOptions: o, root: root, plan: plan}
	list, err := p.candidates(ctx)
	if err != nil {
		return nil, err
	}
	results := p.ask(ctx, list)
	if ctx.Err() != nil {
		return nil, ErrResortAborted
	}
	for _, r := range results {
		p.enter(r)
	}
	for _, r := range o.Rules {
		if r.UsesBody() {
			plan.ContentRules = append(plan.ContentRules, r.ID)
		}
	}
	plan.Ms = time.Since(t0).Milliseconds()
	return plan, nil
}

type planner struct {
	PlanOptions
	root     string
	plan     *ResortPlan
	names    folderNames
	standard string            // the default folder in the backup
	at       map[string]string // by rules.PlaceKey of a name in "sources", the folder of the backup

	mu    sync.Mutex
	rules map[string][]*rules.Rule // by pfadSchluessel of a folder, those that apply there
}

// candidates: the mails the rules may move, in the order of their paths.
func (p *planner) candidates(ctx context.Context) (out []candidate, err error) {
	chosen := map[string]bool{}
	for _, f := range p.Folders {
		chosen[pfadSchluessel(f)] = true
	}
	err = p.each(ctx, func(dir string, by placedBy, c candidate) {
		if p.OnServer[c.key] || p.Keys != nil && !p.Keys[c.key] || p.Folders != nil && !chosen[pfadSchluessel(dir)] {
			return
		}
		junk, elsewhere := p.names.aside(dir) && by != byRule, by == byNobody && !pfadGleich(dir, p.standard)
		switch {
		case p.Moved && by != byRule, by == byCheck:
			return
		case junk && p.Folders == nil:
			return
		case by == byOwner && p.Folders == nil:
			p.plan.Known++
			return
		}
		c.offered, c.standard = junk || by == byOwner || p.Sorted && elsewhere, by == byNobody && !elsewhere
		out = append(out, c)
	})
	slices.SortFunc(out, func(a, b candidate) int { return strings.Compare(a.rel, b.rel) })
	return out, err
}

// each calls see for every mail the rules know: not for sent mails, drafts and what vanished from the server, nor for what is only in the second copy.
func (p *planner) each(ctx context.Context, see func(dir string, by placedBy, c candidate)) (err error) {
	if p.names, err = readFolders(p.DataDir, p.Account); err != nil {
		return err
	}
	p.standard = "INBOX"
	if p.Standard != "" {
		p.standard = FolderPath(p.names.Layout, p.Standard)
	}
	p.plan.SourceDirs = []string{"INBOX", p.standard}
	p.places()
	index, err := readIndex(ctx, p.DataDir, p.Account, p.root)
	if err != nil {
		return err
	}
	cold, err := loadCold(p.DataDir, p.Account)
	if err != nil {
		return err
	}
	sm, err := ReadSortmap(p.DataDir, p.Account)
	if err != nil {
		return err
	}
	moved := map[string]sorter.Origin{}
	if p.StateDir != "" {
		origins, err := sorter.ReadOrigins(p.StateDir, p.Account)
		if err != nil {
			return err
		}
		for id, o := range origins {
			moved[NormalizeMessageID(id)] = o
		}
	}
	for _, key := range index.Keys() {
		e, ok := index.Get(key)
		dir := path.Dir(e.Path)
		if !ok || p.names.own(dir) {
			continue
		}
		if _, ok := cold[pfadSchluessel(e.Path)]; ok { // only in the second copy: it stays where it is
			continue
		}
		line, _ := sm.Current(e.Path)
		if line.Str("rule") == VanishRule { // the folder for vanished mails is none the rules know
			continue
		}
		by, c := p.placed(e.Path, line, moved[key])
		c.key = key
		see(dir, by, c)
	}
	return nil
}

// SortFolder is a folder of the backup whose mails can be sorted again.
type SortFolder struct {
	Path        string
	Sorted      bool // a rule put mails there
	Default     bool // the default folder
	Spam, Trash bool // by its name: of one only the server marked nobody knows which of both it is, so it goes by its own
}

// SortFolders: the folders of the backup that hold mails the rules may move, by their paths. standard as in PlanOptions.
func SortFolders(ctx context.Context, dataDir, stateDir, account, standard string) ([]SortFolder, error) {
	root, err := AccountRoot(dataDir, account)
	if err != nil {
		return nil, err
	}
	out := map[string]*SortFolder{}
	add := func(dir string) *SortFolder {
		f := out[pfadSchluessel(dir)]
		if f == nil {
			f = &SortFolder{Path: dir}
			out[pfadSchluessel(dir)] = f
		}
		return f
	}
	p := &planner{PlanOptions: PlanOptions{DataDir: dataDir, StateDir: stateDir, Account: account, Standard: standard}, root: root, plan: &ResortPlan{}}
	if istOrdner(root) {
		if err := p.each(ctx, func(dir string, by placedBy, c candidate) {
			f := add(dir)
			f.Sorted = f.Sorted || by == byRule
			f.Trash = search.IsTrashFolder(dir)
			f.Spam = !f.Trash && search.IsJunkFolder(dir)
		}); err != nil {
			return nil, err
		}
	}
	add("INBOX")
	if standard == "" {
		standard = "INBOX"
	}
	add(FolderPath(p.names.Layout, standard)).Default = true
	list := []SortFolder{}
	for _, f := range out {
		list = append(list, *f)
	}
	slices.SortFunc(list, func(a, b SortFolder) int { return strings.Compare(a.Path, b.Path) })
	return list, nil
}

// placed: how the mail at rel came there, and where it was before. line: of the sortmap, nil without one; o: what the log of the moves on the server says.
func (p *planner) placed(rel string, line *jsonx.Object, o sorter.Origin) (placedBy, candidate) {
	dir := path.Dir(rel)
	here := candidate{rel: rel, origin: dir, start: dir}
	run := o.Last != "" && p.names.holds(dir, o.Last) // the last move there ended in this folder
	rule, origin := line.Str("rule"), line.Str("origin")
	switch {
	case rule == LookRule && pfadGleich(dir, p.standard):
		return byNobody, here
	case rule == LookRule, rule == sorter.ManualRule, rule == sorter.NoSpamRule:
		return byOwner, here
	case sorter.IsAsideRule(rule) || run && o.Aside:
		return byCheck, here
	case run && o.ByHand:
		return byOwner, here
	case origin != "" && SafeJoin(p.root, origin) == "": // made up
		return byNobody, here
	case origin != "":
		here.origin, here.start = origin, origin
		if rule == "" && pfadGleich(origin, dir) {
			return byNobody, here
		}
		return byRule, here
	case run && o.Start != "" && FolderPath(p.names.Layout, o.First) != "":
		here.origin, here.start = FolderPath(p.names.Layout, o.First), FolderPath(p.names.Layout, o.Start)
		return byRule, here
	}
	return byNobody, here
}

// places: which folders of the backup the names in "sources" mean.
func (p *planner) places() {
	p.at, p.rules = map[string]string{}, map[string][]*rules.Rule{}
	for _, name := range rules.Places(p.Rules) {
		to := ""
		if target, ok := rules.PlaceTarget(p.Rules, name); ok {
			to = p.target(target.Key, target.Path)
		} else if rules.PlaceKey(name) == rules.PlaceKey(rules.Inbox) {
			to = "INBOX"
		} else {
			levels := strings.Split(name, "/")
			for i := range levels {
				levels[i] = strings.TrimSpace(levels[i])
			}
			if len(levels) > 1 && strings.EqualFold(levels[0], rules.Inbox) && p.names.BelowInbox {
				levels = levels[1:]
			}
			to = TargetMailbox(levels)
		}
		p.at[rules.PlaceKey(name)] = to
	}
}

// target: the folder of the backup for a target of the rules.
func (p *planner) target(key string, folder []string) string {
	if to := p.Chosen[key]; to != "" {
		return to
	}
	return TargetMailbox(folder)
}

// rulesAt: the rules that apply in a folder of the backup.
func (p *planner) rulesAt(folder string) []*rules.Rule {
	p.mu.Lock()
	defer p.mu.Unlock()
	rs, ok := p.rules[pfadSchluessel(folder)]
	if !ok {
		rs = rules.AtPlace(p.Rules, pfadGleich(folder, p.standard), func(name string) bool { return pfadGleich(p.at[rules.PlaceKey(name)], folder) })
		p.rules[pfadSchluessel(folder)] = rs
	}
	return rs
}

func (p *planner) ask(ctx context.Context, list []candidate) []planResult {
	out := make([]planResult, len(list))
	var mu sync.Mutex
	done := 0
	say := func() {
		if p.OnProgress != nil {
			p.OnProgress(ResortProgress{p.Account, "lesen", done, len(list)})
		}
	}
	say()
	jobs := make(chan int)
	var wg sync.WaitGroup
	n := p.Concurrency
	if n <= 0 {
		n = 8
	}
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				out[i] = p.mail(list[i])
				mu.Lock()
				if done++; done%250 == 0 {
					say()
				}
				mu.Unlock()
			}
		}()
	}
	for i := range list {
		if ctx.Err() != nil {
			break
		}
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	say()
	return out
}

// mail takes one mail through the rules.
func (p *planner) mail(c candidate) (r planResult) {
	defer func() {
		if recover() != nil {
			r = planResult{kind: "error"}
		}
	}()
	abs := SafeJoin(p.root, c.rel)
	if abs == "" {
		return planResult{kind: "missing"}
	}
	eml, _, ok := mailDateien(abs)
	switch {
	case !ok:
		return planResult{kind: "missing"}
	case eml == "":
		return planResult{kind: "noEml"}
	}
	file := filepath.Join(abs, eml)
	head, _, err := mailparse.ReadMailHead(file)
	if err != nil {
		return planResult{kind: "error"}
	}
	msg, _, err := mailparse.HeadMessage(head)
	if err != nil {
		return planResult{kind: "error"}
	}
	if p.tooOld(c, msg.Date) {
		return planResult{kind: "tooOld"}
	}
	msg.Origin = p.Judge.RuleOrigin(head, msg)
	r = planResult{kind: "mail", c: c, msg: msg}
	rs := p.rulesAt(c.start)
	if len(rs) == 0 {
		rs = p.rulesAt(p.standard)
	}
	been := []string{c.start}
	for {
		rule, spared, text, noText := einordnen(file, head, msg, p.Senders, rs, "", rules.HasContentRules(rs))
		r.text, r.noText = r.text || text, r.noText || noText
		r.open = r.open || !p.Judge.Settled(head, msg) && (p.Senders.AsksOrigin(rs, msg, "") || text && p.Senders.AsksOriginByText(rs, msg, ""))
		if rule == nil || rule.Off || rule.Stays() {
			if r.last == nil {
				r.last, r.spared = rule, spared != nil
			}
			break
		}
		to := p.target(rule.Folder, rule.Path)
		if slices.ContainsFunc(been, func(f string) bool { return pfadGleich(f, to) }) {
			if r.last == nil { // it lies there already
				r.last, r.to = rule, to
			}
			break
		}
		r.last, r.to, been = rule, to, append(been, to)
		if rs = p.rulesAt(to); len(rs) == 0 {
			break
		}
	}
	if r.to == "" && (r.last == nil || r.last.Stays()) {
		r.to = c.origin
	}
	return r
}

// enter counts a mail, and plans its move.
func (p *planner) enter(r planResult) {
	plan := p.plan
	switch r.kind {
	case "tooOld":
		return
	case "missing":
		plan.Missing++
		return
	case "noEml":
		plan.NoEml++
		return
	case "error":
		plan.Errors++
		return
	}
	plan.Considered++
	if r.text {
		plan.BodyChecked++
	}
	if r.noText {
		plan.BodyErrors++
	}
	if r.open {
		plan.open = append(plan.open, r.c.key)
	}
	if r.last == nil {
		plan.Unmatched++
		if r.spared {
			plan.Spared++
		}
	}
	if r.to == "" {
		plan.Off++
		return
	}
	if pfadGleich(r.to, path.Dir(r.c.rel)) {
		if r.last != nil {
			plan.AlreadySorted++
		}
		return
	}
	it := ResortItem{Rel: r.c.rel, Key: r.c.key, Origin: r.c.origin, ToMailbox: r.to, From: r.msg.From, Subject: r.msg.Subject, Date: r.msg.Date, Offered: r.c.offered}
	if r.last != nil {
		it.Rule, it.ByContent = &r.last.ID, r.last.UsesBody()
	}
	plan.Items = append(plan.Items, it)
	plan.count(it)
}

// count adds a mail that would move to the numbers of the plan. An offer is none yet.
func (p *ResortPlan) count(it ResortItem) {
	if it.Offered {
		p.Offered++
		return
	}
	if it.Rule == nil {
		p.Back++
		return
	}
	id := *it.Rule
	p.Summary.Add(id, 1)
	p.Folders[id] = it.ToMailbox
	if len(p.Examples[id]) < beispiele {
		p.Examples[id] = append(p.Examples[id], Example{it.From, it.Subject})
	}
}

// Moves: how many mails the plan moves unless the owner unticks some.
func (p *ResortPlan) Moves() int { return len(p.Items) - p.Offered }

// Without returns the plan without the mails skip names by their position. Offers are only in it if pick names them. p itself stays as it is.
func (p *ResortPlan) Without(skip, pick map[int]bool) *ResortPlan {
	out := *p
	out.reset()
	for i, it := range p.Items {
		if skip[i] || it.Offered && !pick[i] {
			continue
		}
		it.Offered = false
		out.Items = append(out.Items, it)
		out.count(it)
	}
	return &out
}

// OnlyHere returns the plan without the mails that lie on the server, by key: these are sorted there.
func (p *ResortPlan) OnlyHere(onServer map[string]bool) *ResortPlan {
	out := *p
	out.reset()
	for _, it := range p.Items {
		if !onServer[it.Key] {
			out.Items = append(out.Items, it)
			out.count(it)
		}
	}
	return &out
}

func (p *ResortPlan) reset() {
	p.Items, p.Offered, p.Back, p.Summary, p.Examples, p.Folders = []ResortItem{}, 0, 0, sorter.Counts{}, map[string][]Example{}, map[string]string{}
}

// readIndex: which mails the backup holds. Without the file that is read from the folders, and nothing is written: the next backup run makes the file.
func readIndex(ctx context.Context, dataDir, account, root string) (*Index, error) {
	x := NewIndex(IndexFileFor(dataDir, account), root)
	ok, err := x.Load()
	if err != nil || ok {
		return x, err
	}
	m, _, _, err := x.readMails(ctx, nil, 500)
	if ctx.Err() != nil {
		return nil, ErrResortAborted
	}
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	x.m = m
	return x, nil
}
