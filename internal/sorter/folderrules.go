package sorter

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"

	"mail-tools/internal/mailparse"
	"mail-tools/internal/rules"
	"mail-tools/internal/search"
)

// Rules for a folder (rules/place.go). In a folder only the rules count that name it; those that name none count in the default folder. That gives
// two things: everything of one customer goes into a folder where its own rules sort it finer (a chain), and a mail the owner drags into a
// folder goes on from there.
//
// The plan follows a chain to its end, so that a mail moves once: Item.Dest is where it comes to rest, Item.Via the folders between. No rule puts
// a mail back into a folder that a rule took it out of (Origin.Left), so nothing goes round in circles; it stays where it is then. Once the owner
// drags it back there, it counts as new.
//
// Each run looks through these folders again, all of them, since a rule may ask how old a mail is or whether it was read. Which mails a rule is
// meant for, and with which nothing can happen any more, is in watch.go.

// Hop is a folder a mail passes on its way, and the rule that puts it there.
type Hop struct {
	Folder string `json:"folder"`
	Rule   string `json:"rule"`
}

// places knows which rules apply in which folder of the account.
type places struct {
	list     []FolderInfo
	rules    []*rules.Rule
	standard []string          // the default folders
	at       map[string]string // by the name in the rules, the folder on this account
	never    string            // the folder of the mails set aside
	known    map[string][]*rules.Rule
}

func newPlaces(list []FolderInfo, rs []*rules.Rule, conf Conf, never string) (*places, error) {
	x := &places{list: list, rules: rs, standard: conf.Sources, at: map[string]string{}, never: never, known: map[string][]*rules.Rule{}}
	if x.standard == nil {
		x.standard = []string{inbox}
	}
	for _, name := range rules.Places(rs) {
		path, err := placeOn(list, rs, conf, name)
		if err != nil {
			return nil, err
		}
		if path != "" {
			x.at[rules.PlaceKey(name)] = path
		}
	}
	return x, nil
}

// placeOn: the folder of this account that a name in "sources" means; empty if there is none.
func placeOn(list []FolderInfo, rs []*rules.Rule, conf Conf, name string) (string, error) {
	if rules.PlaceKey(name) == rules.PlaceKey(rules.Inbox) {
		return inbox, nil
	}
	if target, ok := rules.PlaceTarget(rs, name); ok {
		r, err := ResolveFolders(list, rules.Folders{target}, conf)
		return cmp.Or(r.Resolved[target.Key], r.Missing[target.Key]), err
	}
	path, err := FindFolder(list, name)
	var none *NoFolderError
	if !errors.As(err, &none) {
		return path, err
	}
	delimiter, _ := Namespace(list) // chosen for a target, and to be created with its first mail
	var chosen []FolderInfo
	for _, path := range conf.NewFolders {
		chosen = append(chosen, FolderInfo{Path: path, Delimiter: delimiter})
	}
	if path, err = FindFolder(chosen, name); errors.As(err, &none) {
		return "", nil // of another account
	}
	return path, err
}

func (x *places) isStandard(path string) bool {
	return slices.ContainsFunc(x.standard, func(s string) bool { return sameFolder(s, path) })
}

// allowed: rules may take mails out of this folder. Not out of spam and trash, nor what holds the owner's own mails or only shows those of others.
func (x *places) allowed(path string) bool {
	if sameFolder(path, inbox) {
		return true
	}
	delimiter, _ := Namespace(x.list)
	f := FolderInfo{Path: path, Delimiter: delimiter}
	if i := slices.IndexFunc(x.list, func(f FolderInfo) bool { return f.Path == path }); i >= 0 {
		f = x.list[i]
	}
	switch purpose(x.list, f) {
	case "spam", "papierkorb", "gesendet", "entwuerfe":
		return false
	}
	return path != x.never && !strings.EqualFold(f.SpecialUse, `\All`) && !strings.EqualFold(f.SpecialUse, `\Flagged`)
}

// rulesAt: the rules that apply in this folder.
func (x *places) rulesAt(path string) []*rules.Rule {
	if rs, ok := x.known[path]; ok {
		return rs
	}
	standard := x.isStandard(path)
	var rs []*rules.Rule
	if standard || x.allowed(path) {
		rs = rules.AtPlace(x.rules, standard, func(name string) bool { at := x.at[rules.PlaceKey(name)]; return at != "" && sameFolder(at, path) })
	}
	x.known[path] = rs
	return rs
}

// anyOwn: rules apply in some folder that is no default folder.
func (x *places) anyOwn() bool {
	there, missing := x.folders()
	return len(there)+len(missing) > 0
}

// own: the folder is no default folder, and rules apply there.
func (x *places) own(path string) bool { return !x.isStandard(path) && len(x.rulesAt(path)) > 0 }

// folders: all folders with rules of their own, there: those the server has.
func (x *places) folders() (there, missing []string) {
	for _, name := range rules.Places(x.rules) {
		path := x.at[rules.PlaceKey(name)]
		switch {
		case path == "" || !x.own(path) || slices.Contains(there, path) || slices.Contains(missing, path):
		case hasFolder(x.list, path):
			there = append(there, path)
		default:
			missing = append(missing, path)
		}
	}
	return there, missing
}

// RuleFolder is a folder of an account that rules may name in "sources".
type RuleFolder struct {
	Name string // as a rule names it
	Path string // on the server
}

// DefaultFolders: every folder that can be the default folder of the account.
func DefaultFolders(list []FolderInfo, conf Conf, unconfirmed rules.Folder) []RuleFolder {
	conf.Sources = []string{}
	return RuleFolders(list, conf, unconfirmed)
}

// RuleFolders: every folder of the account that rules may be made for, without the default folders.
func RuleFolders(list []FolderInfo, conf Conf, unconfirmed rules.Folder) (out []RuleFolder) {
	never, _, _, _ := resolveOne(list, unconfirmed, conf)
	x := &places{list: list, standard: conf.Sources, never: never}
	if x.standard == nil {
		x.standard = []string{inbox}
	}
	layout := LayoutOf(list)
	for _, f := range list {
		if f.NoMails || x.isStandard(f.Path) || !x.allowed(f.Path) {
			continue
		}
		out = append(out, RuleFolder{strings.Join(layout.Levels(f.Path), "/"), f.Path})
	}
	return out
}

// PlaceOn: the folder of the account that a rule means with the name it applies in; empty if the account has none. The rule may be new.
func PlaceOn(list []FolderInfo, r *rules.Rule, conf Conf) (string, error) {
	if r.In() == "" {
		return "", nil
	}
	return placeOn(list, []*rules.Rule{r}, conf, r.In())
}

// walker is a mail on its way through the folders.
type walker struct {
	Mail
	at    string        // the folder whose rules look at it now
	rules []*rules.Rule // there
	been  []string      // folders no rule puts it into (any more)
	steps []Hop
	item  Item // what is known of it from its first rule
	last  verdict
	wait  search.Wait // if no rule matches: what one will do with it later
}

// verdict: what the rules of one folder say to a mail.
type verdict struct {
	rule   *rules.Rule // nil: none
	byText bool
	open   bool // the text would have to be read, but was not
	final  bool // it will say the same tomorrow
}

// moves: the rule puts its mails somewhere.
func moves(r *rules.Rule) bool { return r != nil && !r.Off && !r.Stays() && !r.Suggest }

// judge asks the rules of each mail, first without its text, then by it. All lie in the folder source.
func (r *originReader) judge(ctx context.Context, p *Plan, folders []FolderInfo, source string, list []*walker) error {
	if len(list) == 0 {
		return nil
	}
	by := map[uint32]*walker{}
	mails := make([]Mail, len(list))
	for i, w := range list {
		mails[i], by[w.UID] = w.Mail, w
	}
	rulesOf := func(m Mail) []*rules.Rule { return by[m.UID].rules }
	if !r.sentRead && slices.ContainsFunc(mails, func(m Mail) bool { return r.Senders.WantsSent(rulesOf(m), m.message(nil), "") }) {
		if err := r.readSent(ctx, folders); err != nil {
			return err
		}
	}
	if err := r.read(ctx, source, mails, nil, func(m Mail) bool { return r.Senders.AsksOrigin(rulesOf(m), m.message(nil), "") }); err != nil {
		return err
	}
	settle := func(w *walker, body *mailparse.Body, spared *rules.Rule) {
		if rule := w.last.rule; rule != nil { // it matters only if the mail stays: its group is off, or its folder is out of bounds
			w.last.final = !rule.Stays() && len(rules.Changing(w.rules)) == 0
		} else if spared == nil {
			m := w.message(body)
			w.wait = r.Senders.AfterWait(w.rules, m, "", nil)
			m.Unread = true // the owner may mark it so again
			w.last.final = w.wait == search.Wait{} && r.Senders.AfterWait(w.rules, m, "", nil) == search.Wait{}
		}
	}
	var texts []Mail
	for i := range mails {
		w := by[mails[i].UID]
		w.Origin = mails[i].Origin
		found, spared := r.Senders.FirstPass(w.rules, w.message(nil), "")
		w.last = verdict{rule: found}
		if found == nil && rules.HasContentRules(w.rules) {
			w.last.open = true
			texts = append(texts, w.Mail)
			continue
		}
		settle(w, nil, spared)
	}
	if len(texts) == 0 {
		return nil
	}
	slices.SortStableFunc(texts, func(a, b Mail) int { return cmp.Compare(b.UID, a.UID) })
	if budget := max(0, r.MaxBodyChecks-p.BodyChecked-p.BodyErrors); len(texts) > budget {
		p.BodySkipped += len(texts) - budget
		p.BodyLimited, texts = true, texts[:budget]
	}
	if len(texts) == 0 {
		return nil
	}
	progress := func(done, total int) {
		if r.OnProgress != nil {
			r.OnProgress(Progress{r.Account, source, "text", done, total})
		}
	}
	progress(0, len(texts))
	errs, err := r.texts(ctx, source, "", texts, nil, rulesOf, func(uint32) { p.BodyChecked++ }, func(m Mail, body *mailparse.Body) {
		w := by[m.UID]
		w.Origin = m.Origin
		found, spared := r.Senders.SecondPass(w.rules, w.message(body), "")
		w.last = verdict{rule: found, byText: found != nil}
		settle(w, body, spared)
	}, progress)
	p.BodyErrors += errs
	return err
}

// target: the folder on this account that the rule sorts into; gone if the owner chose one that is not there any more.
type target func(r *rules.Rule) (path string, gone bool)

// walk takes the mails of the folder source from rule to rule until none moves them any more. again: the folder is sorted once more, so what is
// read or not says something only where the mail lies.
func (r *originReader) walk(ctx context.Context, p *Plan, x *places, to target, source string, again bool, list []*walker) error {
	for len(list) > 0 {
		for _, w := range list {
			w.settled = again && !sameFolder(w.at, source)
		}
		if err := r.judge(ctx, p, x.list, source, list); err != nil {
			return err
		}
		var next []*walker
		for _, w := range list {
			rule := w.last.rule
			if !moves(rule) {
				continue
			}
			dest, gone := to(rule)
			if gone {
				p.Gone = append(p.Gone, StayMail{Mail: w.Mail, RuleID: rule.ID, Folder: dest})
				w.last.final = false
				continue
			}
			if slices.ContainsFunc(w.been, func(f string) bool { return sameFolder(f, dest) }) {
				continue
			}
			w.step(dest, rule.ID, w.last.byText)
			if w.rules = x.rulesAt(dest); len(w.rules) > 0 {
				next = append(next, w)
			}
		}
		list = next
	}
	return nil
}

// step puts the mail into the next folder.
func (w *walker) step(dest, ruleID string, byText bool) {
	w.at, w.been, w.steps = dest, append(slices.Clip(w.been), dest), append(w.steps, Hop{dest, ruleID})
	w.item.ByContent = byText
}

// moved: the mail as an item of the plan, if it comes to rest in another folder than source.
func (w *walker) moved(source string) (Item, bool) {
	n := len(w.steps)
	if n == 0 || sameFolder(w.steps[n-1].Folder, source) {
		return Item{}, false
	}
	it := w.item
	it.UID, it.MessageID, it.From, it.Subject, it.Date = w.UID, w.MessageID, w.From, w.Subject, w.Date
	it.Dest, it.RuleID, it.Via = w.steps[n-1].Folder, w.steps[n-1].Rule, slices.Clone(w.steps[:n-1])
	return it, true
}

// leftFolders: the folders a rule has taken this mail out of, as long as nobody else moved it since; source: where it lies.
func leftFolders(origins map[string]Origin, m Mail, source string) []string {
	if m.MessageID == nil {
		return nil
	}
	if o, ok := origins[*m.MessageID]; ok && sameFolder(o.Last, source) {
		return o.Left
	}
	return nil
}

// spans splits UIDs where many others lie between them, so that a range from the first to the last asks for few mails nobody needs.
func spans(uids []uint32) (out [][]uint32) {
	const gap = 200
	uids = slices.Sorted(slices.Values(uids))
	start := 0
	for i := range uids {
		if i+1 == len(uids) || uids[i+1]-uids[i] > gap {
			out = append(out, uids[start:i+1])
			start = i + 1
		}
	}
	return out
}

// readSome reads these mails of a folder; without the ones that are gone.
func readSome(ctx context.Context, c Rereader, mailbox string, uids []uint32) (out []Mail, err error) {
	for _, part := range spans(uids) {
		mails, err := c.ReadUIDs(ctx, mailbox, part)
		if err != nil {
			return nil, err
		}
		out = append(out, mails...)
	}
	return out, nil
}

// ruleFolder sorts what lies in a folder with rules of its own: the mails that came in after each rule was made, in every run anew. Mails with a star stay, as do
// those the owner put there with „Falscher Ordner“, and those without a Message-ID, which nobody could bring back.
func (r *originReader) ruleFolder(ctx context.Context, p *Plan, x *places, to target, source string) ([]*walker, string, error) {
	uidValidity, err := r.Client.UIDValidity(ctx, source)
	if err != nil {
		return nil, "", err
	}
	rs := x.rulesAt(source)
	var mails []Mail
	var uids []uint32
	flags := map[uint32][]string{}
	var newest uint32
	some, partly := r.Client.(Rereader)
	if r.New != nil {
		partly = false
		if mails, newest, err = r.readNew(ctx, source, ""); err != nil {
			return nil, "", err
		}
		for _, m := range mails {
			uids, flags[m.UID] = append(uids, m.UID), m.Flags
		}
	} else if partly {
		if flags, err = some.ReadFlags(ctx, source); err != nil {
			return nil, "", err
		}
		for uid := range flags {
			uids = append(uids, uid)
		}
		slices.Sort(uids)
	} else {
		if mails, err = r.Client.ReadMessages(ctx, source, ""); err != nil {
			return nil, "", err
		}
		for _, m := range mails {
			uids, flags[m.UID] = append(uids, m.UID), m.Flags
		}
	}
	if len(uids) > 0 {
		newest = max(newest, slices.Max(uids))
	}
	watch := r.Watch.of(source, uidValidity, newest)
	marks := watch.marks(rs, newest)
	by := rulesDigest(rs, func(rule *rules.Rule) string { dest, _ := to(rule); return dest }, marks)
	done := watch.doneFor(by)
	first := newest + 1
	for _, next := range marks {
		first = min(first, next)
	}
	var open []uint32
	watch.Done, watch.DoneBy = nil, by
	if r.New != nil { // the others were not read, so nothing is known against them
		for uid := range done {
			if !slices.Contains(uids, uid) {
				watch.Done = append(watch.Done, uid)
			}
		}
		slices.Sort(watch.Done)
	}
	for _, uid := range uids {
		switch {
		case uid < first:
		case done[uid]:
			watch.Done = append(watch.Done, uid)
		case !(Mail{Flags: flags[uid]}).Flagged():
			open = append(open, uid)
		}
	}
	if len(open) == 0 {
		return nil, uidValidity, nil
	}
	if partly {
		if mails, err = readSome(ctx, some, source, open); err != nil {
			return nil, "", err
		}
	}
	wanted := map[uint32]bool{}
	for _, uid := range open {
		wanted[uid] = true
	}
	perAge := map[int][]*rules.Rule{} // the rules a mail meets, by how many they are: an older mail meets fewer
	var list []*walker
	for _, m := range mails {
		if !wanted[m.UID] || m.Flagged() || m.MessageID == nil {
			continue
		}
		if o := r.Origins[*m.MessageID]; o.ByHand && sameFolder(o.Last, source) {
			continue
		}
		n := 0
		for _, next := range marks {
			if next <= m.UID {
				n++
			}
		}
		meets, ok := perAge[n]
		if !ok {
			for _, rule := range rs {
				if marks[rule.ID] <= m.UID {
					meets = append(meets, rule)
				}
			}
			perAge[n] = meets
		}
		m.now = r.Now
		list = append(list, &walker{Mail: m, at: source, rules: meets, been: append([]string{source}, leftFolders(r.Origins, m, source)...)})
	}
	if err := r.walk(ctx, p, x, to, source, false, list); err != nil {
		return nil, "", err
	}
	for _, w := range list {
		if len(w.steps) == 0 && w.last.final && !w.last.open {
			watch.Done = append(watch.Done, w.UID)
		}
	}
	slices.Sort(watch.Done)
	return list, uidValidity, nil
}

// StandardRules: the rules that apply in the default folder of an account, for whoever classifies mails without its list of folders. standard is
// that folder as accounts.json has it. For these rules the source to classify with is empty.
func StandardRules(rs []*rules.Rule, conf Conf) []*rules.Rule {
	standard := inbox
	if len(conf.Sources) > 0 {
		standard = conf.Sources[0]
	}
	key := rules.PlaceKey(standard)
	if !strings.Contains(standard, "/") {
		key = rules.PlaceKey(strings.ReplaceAll(standard, ".", "/"))
	}
	return rules.AtPlace(rs, true, func(name string) bool {
		return rules.PlaceKey(name) == rules.PlaceKey(standard) || rules.PlaceKey(name) == key
	})
}

// standard: what is remembered of a default folder.
func (r *originReader) standard(ctx context.Context, source, uidValidity string) (*folderWatch, error) {
	var newest uint32
	if f := r.Watch.folders[source]; f != nil && f.From > 0 && f.UIDValidity != uidValidity { // the count begins anew after the mails that are there
		mails, err := r.Client.ReadMessages(ctx, source, "")
		if err != nil {
			return nil, err
		}
		for _, m := range mails {
			newest = max(newest, m.UID)
		}
	}
	return r.Watch.of(source, uidValidity, newest), nil
}

// alsoWaiting: the mails of a default folder a run looks at. Those that waited at the last one are among them, also if they came before from,
// since when the run reads. waited gets them. Mails from before the folder became the default one are left out.
func (r *originReader) alsoWaiting(ctx context.Context, source, from string, watch *folderWatch, messages []Mail, waited map[uint32]bool) ([]Mail, error) {
	missing := slices.Clone(watch.Open)
	for _, uid := range missing {
		waited[uid] = true
	}
	if from == "" { // all were read
		missing = nil
	}
	missing = slices.DeleteFunc(missing, func(uid uint32) bool { return slices.ContainsFunc(messages, func(m Mail) bool { return m.UID == uid }) })
	if some, ok := r.Client.(Rereader); ok && len(missing) > 0 {
		more, err := readSome(ctx, some, source, missing)
		if err != nil {
			return nil, err
		}
		messages = append(slices.Clone(messages), more...)
		slices.SortFunc(messages, func(a, b Mail) int { return cmp.Compare(a.UID, b.UID) })
	}
	if watch.From > 0 {
		messages = slices.DeleteFunc(slices.Clone(messages), func(m Mail) bool { return m.UID < watch.From })
	}
	return messages, nil
}

// settled: called now and once more after a folder, it gives the mails of that folder that stay for good.
func (p *Plan) settled() func() map[uint32]bool {
	lists := func() [][]StayMail { return [][]StayMail{p.Stay, p.Off, p.Spared} }
	unmatched, kept := len(p.Unmatched), len(p.Kept)
	var before []int
	for _, l := range lists() {
		before = append(before, len(l))
	}
	return func() map[uint32]bool {
		out := map[uint32]bool{}
		for _, m := range append(slices.Clone(p.Unmatched[unmatched:]), p.Kept[kept:]...) {
			out[m.UID] = true
		}
		for i, l := range lists() {
			for _, m := range l[before[i]:] {
				out[m.UID] = true
			}
		}
		return out
	}
}

// waitsIn: the mails of a folder that wait to get older or to be read, or for the owner to sort them away.
func (p *Plan) waitsIn(source string) map[uint32]bool {
	out := map[uint32]bool{}
	for _, list := range [][]StayMail{p.Waiting, p.Suggest} {
		for _, m := range list {
			if sameFolder(m.Source, source) {
				out[m.UID] = true
			}
		}
	}
	return out
}
