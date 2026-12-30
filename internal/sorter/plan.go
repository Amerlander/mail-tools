// Package sorter sortiert ein Postfach nach den Regeln: Plan (Probelauf) und Ausfuehren, portiert aus
// packages/sorter/src/sorter.js.
//
// Plan, Ausfuehren, Rueckgaengig und die Liste der Laeufe gegen die Schnittstelle Client; IMAP (go-imap v2) in
// imap.go. Ein abgebrochener Kontext beendet einen Probelauf sofort, Ausfuehren und Rueckgaengig nach der
// laufenden Verschiebung (jede ausgefuehrte Verschiebung steht dann im Protokoll).
package sorter

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"sort"
	"strings"
	"time"

	"mail-tools/internal/jsonx"
	"mail-tools/internal/mailparse"
	"mail-tools/internal/rules"
	"mail-tools/internal/search"
)

// Mail ist eine Mail im Quellordner (Umschlag und einige Kopfzeilen, kein Text), wie readMessages in
// packages/sorter/src/imap.js sie liefert.
type Mail struct {
	UID       uint32            `json:"uid"`
	MessageID *string           `json:"messageId"`
	From      string            `json:"from"`
	To        string            `json:"to"`
	Subject   string            `json:"subject"`
	Date      *time.Time        `json:"date"`
	Flags     []string          `json:"-"`
	Headers   map[string]string `json:"headers"`
	Origin    string            `json:"-"` // rules.Message.Origin, read only where it matters
	Arrived   time.Time         `json:"-"` // when the server took it in (INTERNALDATE), unlike Date, which the sender writes
	Ahead     time.Duration     `json:"-"` // rules.Message.Ahead
	Back      time.Duration     `json:"-"` // rules.Message.Back

	now     time.Time // of the run, so that a mail has the same age in all of it (rules.Message.Now)
	settled bool      // in a folder sorted again where no mails arrive: nobody waits there until it is read
}

// Flagged: markiert (Stern), solche Mails werden nie angefasst.
func (m Mail) Flagged() bool {
	for _, f := range m.Flags {
		if f == `\Flagged` {
			return true
		}
	}
	return false
}

func (m Mail) message(body *mailparse.Body) *rules.Message {
	msg := &rules.Message{From: m.From, To: m.To, Subject: m.Subject, Headers: m.Headers, Origin: m.Origin, Arrived: m.Arrived, Ahead: m.Ahead, Back: m.Back, Now: m.now, Unread: !m.Seen() && !m.settled}
	if body != nil {
		msg.Body, msg.Links, msg.LinksCut = &body.Text, body.Links, body.LinksCut
	}
	if m.Date != nil {
		msg.Date = *m.Date
	}
	return msg
}

// Client ist die Verbindung zum Postfach. Die Methoden sperren den Ordner selbst (wie getMailboxLock).
type Client interface {
	ListFolders(ctx context.Context) ([]FolderInfo, error)
	UIDValidity(ctx context.Context, mailbox string) (string, error)
	// ReadMessages: alle Mails des Ordners, ab since ("JJJJ-MM-TT", leer: alle).
	ReadMessages(ctx context.Context, mailbox, since string) ([]Mail, error)
	// FetchBodies laedt den Anfang der Mails (size Bytes, BODY.PEEK, sie bleiben ungelesen) in Paketen zu batchSize und
	// gibt jeden Text mit den Kopfzeilen davor an onBody. Fehler einer Mail oder eines Pakets werden uebersprungen und gezaehlt.
	// onProgress nach jedem Paket.
	FetchBodies(ctx context.Context, mailbox string, uids []uint32, size, batchSize int, onBody func(uid uint32, body mailparse.Body, head []byte), onProgress func(done, total int)) (errors int, err error)
	// FetchHeads gives the whole header of each mail to onHead, as it lies on the server (the order of the lines counts, authnote.go
	// in internal/search). The mails stay unread.
	FetchHeads(ctx context.Context, mailbox string, uids []uint32, onHead func(uid uint32, head []byte)) error
	// FetchWhole gives the mails to onMails as they are, in packages, in the order of uids, until onMails wants no more. The mails stay
	// unread. Larger ones than maxSize bytes and those that cannot be read are left out.
	FetchWhole(ctx context.Context, mailbox string, uids []uint32, maxSize int64, onMails func(mails [][]byte) (more bool)) error
	// Present: die UIDValidity und welche der UIDs noch da und nicht markiert sind.
	Present(ctx context.Context, mailbox string, uids []uint32) (uidValidity string, present map[uint32]bool, err error)
	// CreateFolder legt einen Ordner samt fehlender Oberordner an und abonniert ihn.
	CreateFolder(ctx context.Context, path, delimiter string) error
	Move(ctx context.Context, mailbox string, uids []uint32, dest string) error
	// MarkRead marks these mails as read, marked are those that were not. MarkUnread takes that back.
	MarkRead(ctx context.Context, mailbox string, uids []uint32) (marked []uint32, err error)
	MarkUnread(ctx context.Context, mailbox string, uids []uint32) error
	// FindIDs: the UIDs in the folder for each Message-ID, ascending, every copy of a mail. An ID that is not there is missing.
	FindIDs(ctx context.Context, mailbox string, messageIDs []string) (map[string][]uint32, error)
	// MoveBack sucht im Ordner from die Mail mit der Message-ID und schiebt sie nach to (false: nicht da).
	MoveBack(ctx context.Context, from, messageID, to string) (bool, error)
}

// Conf ist die Sortier-Einstellung eines Kontos (accounts.json, sorter).
type Conf struct {
	Sources     []string
	Since       string
	FolderPaths *jsonx.Object // folders chosen for targets: key -> exact path
	NewFolders  []string      // those of them that are created with the first mail (accounts.Sorter)
}

// Counts zaehlt je Regel-ID, in der Reihenfolge des ersten Auftretens (wie ein Objekt in JavaScript).
type Counts struct {
	keys []string
	n    map[string]int
}

func (c *Counts) Add(id string, n int) {
	if c.n == nil {
		c.n = map[string]int{}
	}
	if _, ok := c.n[id]; !ok {
		c.keys = append(c.keys, id)
	}
	c.n[id] += n
}

func (c *Counts) Get(id string) int { return c.n[id] }
func (c *Counts) Keys() []string    { return c.keys }

func (c Counts) MarshalJSON() ([]byte, error) {
	o := jsonx.NewObject()
	for _, k := range c.keys {
		o.Set(k, float64(c.n[k]))
	}
	return jsonx.Marshal(o, "")
}

// Item ist eine geplante Verschiebung.
type Item struct {
	UID       uint32  `json:"uid"`
	RuleID    string  `json:"ruleId"`
	Dest      string  `json:"dest"`
	MessageID *string `json:"messageId"`
	From      string  `json:"from"`
	Subject   string  `json:"subject"`
	ByContent bool    `json:"byContent,omitempty"`
	Via       []Hop   `json:"via,omitempty"` // the folders whose rules sent it on, in order; RuleID is the rule that chose Dest (folderrules.go)

	Date  *time.Time `json:"-"`
	Filed bool       `json:"-"` // with Folders: no run put it where it is, but the owner or a mail program

	Offered bool   `json:"-"` // only an offer (PlanOptions.Offer): it moves if the owner picks it
	Why     string `json:"-"` // out of spam or trash: what the check found (rescue.go)
	WhyRule string `json:"-"` // with WhyRule: the ID of that spam rule
}

// Source ist ein Quellordner im Plan.
type Source struct {
	Source      string `json:"source"`
	UIDValidity string `json:"uidValidity"`
	Items       []Item `json:"items"`
	Own         bool   `json:"-"` // a folder with rules of its own, not one where mails arrive
}

// Plan ist das Ergebnis eines Probelaufs fuer ein Konto.
type Plan struct {
	Account     string   `json:"account"`
	Since       *string  `json:"since"`
	Limit       int      `json:"limit"`
	Delimiter   string   `json:"delimiter"`
	Sources     []Source `json:"sources"`
	ToCreate    []string `json:"toCreate"`
	Summary     Counts   `json:"summary"`
	Moved       int      `json:"moved"` // without the offers
	Offered     int      `json:"-"`     // items that are only an offer (Item.Offered)
	Unmatched   []Mail   `json:"unmatched"`
	Limited     bool     `json:"limited"`
	BodyChecked int      `json:"bodyChecked"`
	BodyErrors  int      `json:"bodyErrors"`
	BodySkipped int      `json:"bodySkipped"`    // ungematcht, aber wegen Obergrenze/Limit/Abbruch ohne Textpruefung
	BodyLimited bool     `json:"bodyLimited"`    // Obergrenze MaxBodyChecks erreicht
	NoID        int      `json:"noId,omitempty"` // Folders only: would move, but has no Message-ID to undo it by
	Layout      Layout   `json:"-"`              // of the paths, for the backup
	Partial     bool     `json:"-"`              // it looked only at new mails (PlanOptions.New)

	Starred []Mail     `json:"-"` // stay because of their star, no rule looked at them
	Kept    []Mail     `json:"-"` // stay because the owner put them there (ManualRule), no rule looked at them
	Stay    []StayMail `json:"-"` // stay because an own rule wants them in the inbox (rules.InboxKey)
	Waiting []StayMail `json:"-"` // stay for a time or until they are read: a rule keeps them in the inbox until then (rules.Rule.Waits), or none matches before
	Later   []StayMail `json:"-"` // lie in a folder with rules of its own (folderrules.go), and one of them will match once they are older or read
	Suggest []StayMail `json:"-"` // stay until the owner sorts them away: their rule only suggests it (rules.Rule.Suggest, suggest.go)
	Off     []StayMail `json:"-"` // stay because the group of their rule is switched off (rules.Rule.Off)
	Gone    []StayMail `json:"-"` // stay because the folder chosen for them is not there any more (Resolved.Gone)
	Spared  []StayMail `json:"-"` // stay because the owner knows the sender, so the spam rule that matches does not count, its group on or off (search.Senders.Spares)

	GoneFolders []string     `json:"-"` // those folders, whether there is a mail for them or not
	Found       []string     `json:"-"` // folders of Conf.NewFolders that exist by now
	Folders     []FolderInfo `json:"-"` // all folders of the account, as the server listed them
}

// StayMail is a mail that stays, and the rule that matches it. Group: the name of its group, where that is why; Folder: the one
// that is gone. Of a mail that waits: Until when, or Read if until the owner has read it (both: whatever comes last), and the rule Then with
// the Folder the first run after that sorts it by (both empty: none but perhaps one by its text, which was not read), or the Group of that rule
// if it is switched off. RuleID is empty if no rule keeps it, only none matches before. Of a suggestion: the Folder its rule suggests.
// Key: the target that Folder is, and Source where the mail lies, of both.
type StayMail struct {
	Mail
	RuleID, Group, Folder, Key, Source string

	Until time.Time
	Read  bool
	Then  string
}

// OffByGroup: how many mails stay because of which group.
func (p *Plan) OffByGroup() (n Counts) {
	for _, m := range p.Off {
		n.Add(m.Group, 1)
	}
	return n
}

// Without returns the plan without the items skip names by their position, counted through all sources in order.
// p itself stays as it is. Offers are only in it if pick names them.
func (p *Plan) Without(skip, pick map[int]bool) *Plan {
	out := *p
	out.Sources, out.Summary, out.Moved, out.Offered = make([]Source, len(p.Sources)), Counts{}, 0, 0
	n := 0
	for i, s := range p.Sources {
		items := []Item{}
		for _, it := range s.Items {
			if !skip[n] && (!it.Offered || pick[n]) {
				it.Offered = false
				items = append(items, it)
				out.Summary.Add(it.RuleID, 1)
				out.Moved++
			}
			n++
		}
		s.Items = items
		out.Sources[i] = s
	}
	return &out
}

// MaxBodyChecks: hoechstens so viele Mails pro Lauf (alle Quellordner zusammen) bekommen ihren Text fuer
// Inhaltsregeln nachgeladen.
const MaxBodyChecks = 5000

// Progress meldet das Nachladen der Mailtexte (phase "text").
type Progress struct {
	Account string `json:"account"`
	Source  string `json:"source"`
	Phase   string `json:"phase"`
	Done    int    `json:"done"`
	Total   int    `json:"total"`
}

// PlanOptions fuer PlanAccount. MaxBodyChecks 0: MaxBodyChecks, BodyBatchSize 0: 50.
type PlanOptions struct {
	Account       string
	Conf          Conf
	Limit         int
	Since         string // leer: Conf.Since
	Client        Client
	Rules         []*rules.Rule
	MaxBodyChecks int
	BodyBatchSize int
	OnProgress    func(Progress)
	Folders       []string // sort these folders again instead of Conf.Sources (see resort.go)
	// Offer, with Folders: mails no run put where they are move only if the owner picks them (Item.Offered), and those in spam and trash go
	// through a check of their own (rescue.go). The inbox may be among the folders, it is sorted as ever.
	Offer       bool
	Origins     map[string]Origin // what the log says of the mails (ReadOrigins): which the owner put where they are
	Judge       *search.Judge     // where the mails come from (sendercheck.go); nil: all are unchecked
	Senders     *search.Senders   // whom the owner knows: spam rules pass them over; nil: nobody can tell
	SentRead    bool              // Senders comes from the mailbox itself, so the newest sent mails need not be read again (readSent)
	Unconfirmed rules.Folder      // where new senders are set aside, with Senders (unconfirmed.go); without a path none are
	NewAside    bool              // new senders nothing confirms are set aside too (rules.Source.SetsNewAside), not only those whose check failed
	Now         time.Time         // the moment the age of the mails is meant for; zero: now
	Watch       *Watch            // what is remembered of the folders with rules (watch.go), changed by the plan; nil: nothing is, then no mail leaves the folders with rules of their own

	Arriving bool // look only at the folders where mails arrive, not into those with rules of their own; what is remembered must not be saved then

	// New: look only at what came into these folders since the last look, between two runs (partial.go): by path the UID to begin with. Leave: the
	// Message-IDs of mails that wait for the next whole run.
	New   map[string]uint32
	Leave map[string]bool

	OnRead func(source string, messages []Mail) // hears of all mails of a folder, before they are sorted; nil: nobody listens
}

// PlanAccount liest und klassifiziert, verschiebt nichts. Das Ergebnis enthaelt pro Quellordner die
// UIDValidity und die konkreten UIDs samt Ziel.
//
// Zwei Durchgaenge: Erst alle Regeln ohne Mailtext (nur Umschlag/Kopfzeilen). Enthaelt das Regelset
// Inhaltsregeln, wird fuer die dabei ungematchten Mails (neueste zuerst, hoechstens MaxBodyChecks pro Lauf) der
// Textanfang nachgeladen und nur die Inhaltsregeln werden geprueft. Ein abgebrochener ctx beendet den Plan mit
// ctx.Err().
//
// A mail that a rule keeps in the inbox while it is young (rules.Rule.Waits) is done with: no other rule sees it, and it is not set aside.
// Once it is older that rule does not match any more, so the next run sorts it like any other. Only where mails arrive: in the other
// folders sorted again nobody waits for them, and a mail moved back would leave again soon. The same goes for mails that wait to be read.
//
// A mail whose rule only suggests (rules.Rule.Suggest) stays as well, where mails arrive. In the other folders the owner sorts again on purpose,
// so there such a rule counts like any other.
func PlanAccount(ctx context.Context, o PlanOptions) (*Plan, error) {
	if o.Now.IsZero() {
		o.Now = time.Now()
	}
	if o.MaxBodyChecks == 0 {
		o.MaxBodyChecks = MaxBodyChecks
	}
	if o.BodyBatchSize == 0 {
		o.BodyBatchSize = 50
	}
	since := o.Since
	if since == "" && o.Folders == nil {
		since = o.Conf.Since
	}
	p := &Plan{Account: o.Account, Limit: o.Limit, Sources: []Source{}, ToCreate: []string{}, Unmatched: []Mail{}, Partial: o.New != nil}
	if since != "" {
		p.Since = &since
	}
	folders, err := o.Client.ListFolders(ctx)
	if err != nil {
		return nil, err
	}
	p.Folders = folders
	sources := o.Conf.Sources
	if sources == nil {
		sources = []string{"INBOX"}
	}
	for _, s := range sources {
		if !sameFolder(s, inbox) && !hasFolder(folders, s) {
			return nil, &NoFolderError{s}
		}
	}
	arriving := sources
	// again: a folder that is sorted once more, not one where mails arrive
	again := func(source string) bool {
		return o.Folders != nil && !(o.Offer && slices.ContainsFunc(arriving, func(s string) bool { return sameFolder(s, source) }))
	}
	targets := rules.FoldersOf(o.Rules)
	setAside := o.Senders != nil && o.Unconfirmed.Path != nil && (o.Folders == nil || o.Offer) // only where mails arrive
	if setAside {
		targets = append(targets, o.Unconfirmed)
	}
	res, err := ResolveFolders(folders, targets, o.Conf)
	if err != nil {
		return nil, err
	}
	p.Delimiter, p.Layout = res.Delimiter, LayoutOf(folders)
	at, err := newPlaces(folders, o.Rules, o.Conf, cmp.Or(res.Resolved[rules.UnconfirmedKey], res.Missing[rules.UnconfirmedKey]))
	if err != nil {
		return nil, err
	}
	to := func(r *rules.Rule) (string, bool) {
		if gone := res.Gone[r.Folder]; gone != "" {
			return gone, true
		}
		return cmp.Or(res.Resolved[r.Folder], res.Missing[r.Folder]), false
	}
	for _, t := range targets {
		if path := res.Gone[t.Key]; path != "" && !slices.Contains(p.GoneFolders, path) {
			p.GoneFolders = append(p.GoneFolders, path)
		}
	}
	for _, path := range o.Conf.NewFolders {
		if hasFolder(folders, path) {
			p.Found = append(p.Found, path)
		}
	}
	create := func(dest string) {
		if !slices.Contains(p.ToCreate, dest) {
			p.ToCreate = append(p.ToCreate, dest)
		}
	}
	add := func(items *[]Item, it Item) { // offers count as moved until the end, for the limit
		*items = append(*items, it)
		p.Moved++
	}
	planMove := func(items *[]Item, m Mail, ruleID, dest string, byContent, isFiled bool) {
		add(items, Item{UID: m.UID, RuleID: ruleID, Dest: dest, MessageID: m.MessageID, From: m.From, Subject: m.Subject, ByContent: byContent, Date: m.Date, Filed: isFiled,
			Offered: o.Offer && isFiled})
	}
	filed := func(m Mail, source string) bool { return again(source) && !SortedInto(o.Origins, m, source) }
	// cameFrom, with Folders: where the mail was before a run moved it to source; empty if none did
	cameFrom := func(m Mail, source string) string {
		if !again(source) || m.MessageID == nil {
			return ""
		}
		if from := o.Origins[*m.MessageID]; from.Last == source && from.First != source {
			return from.First
		}
		return ""
	}
	// stay: a rule for the inbox matches. The mail stays; one that a run moved away goes back.
	stay := func(items *[]Item, m Mail, r *rules.Rule, source string, byContent bool) {
		from := cameFrom(m, source)
		if from == "" {
			p.Stay = append(p.Stay, StayMail{Mail: m, RuleID: r.ID})
		} else if p.Moved < o.Limit {
			planMove(items, m, r.ID, from, byContent, false)
		}
	}
	var walking []*walker // mails of the folder in turn whose rule puts them into one with rules of its own
	planItem := func(items *[]Item, m Mail, ruleID, folder, source string, byContent bool) {
		if gone := res.Gone[folder]; gone != "" {
			p.Gone = append(p.Gone, StayMail{Mail: m, RuleID: ruleID, Folder: gone})
			return
		}
		dest, ok := res.Resolved[folder]
		if !ok {
			dest = res.Missing[folder]
		}
		further := at.rulesAt(dest)
		been := []string{source}
		if again(source) {
			if sameFolder(dest, source) && len(further) == 0 {
				return // already there
			}
			if m.MessageID == nil {
				p.NoID++
				return
			}
			been = []string{arriving[0]}
		} else if been = append(been, leftFolders(o.Origins, m, source)...); slices.ContainsFunc(been, func(f string) bool { return sameFolder(f, dest) }) {
			p.Stay = append(p.Stay, StayMail{Mail: m, RuleID: ruleID}) // no rule puts it back where a rule took it out
			return
		}
		if len(further) > 0 {
			isFiled := filed(m, source)
			w := &walker{Mail: m, rules: further, been: been, item: Item{Filed: isFiled, Offered: o.Offer && isFiled}}
			w.step(dest, ruleID, byContent)
			walking = append(walking, w)
			return
		}
		if !ok {
			create(dest)
		}
		planMove(items, m, ruleID, dest, byContent, filed(m, source))
	}
	// arrive enters the mails that went through folders with rules of their own
	arrive := func(items *[]Item, list []*walker, source string) {
		for _, w := range list {
			it, ok := w.moved(source)
			if !ok || p.Moved >= o.Limit {
				continue
			}
			if !hasFolder(folders, it.Dest) {
				create(it.Dest)
			}
			add(items, it)
		}
	}
	// place: the folder of the target on this account, whether it is there, gone or still to come
	place := func(key string) string { return cmp.Or(res.Gone[key], res.Resolved[key], res.Missing[key]) }
	suggest := func(m Mail, r *rules.Rule, source string) {
		if gone := res.Gone[r.Folder]; gone != "" {
			p.Gone = append(p.Gone, StayMail{Mail: m, RuleID: r.ID, Folder: gone})
			return
		}
		p.Suggest = append(p.Suggest, StayMail{Mail: m, RuleID: r.ID, Folder: place(r.Folder), Key: r.Folder, Source: source})
	}
	// rescued: a mail out of spam or trash goes where its rule says, else to the inbox
	rescued := func(items *[]Item, x judged, source string) {
		it := Item{UID: x.UID, RuleID: NoSpamRule, Dest: inbox, MessageID: x.MessageID, From: x.From, Subject: x.Subject, Date: x.Date, Filed: true,
			Offered: x.why != WhyGenuine, Why: x.why, WhyRule: x.whyRule}
		if r := x.to; r != nil {
			dest, ok := res.Resolved[r.Folder]
			if !ok {
				dest = res.Missing[r.Folder]
			}
			switch {
			case r.Stays():
				it.RuleID, it.ByContent = r.ID, x.byText
			case dest != "" && dest != source && res.Gone[r.Folder] == "" && !junk(folders, dest):
				it.RuleID, it.Dest, it.ByContent = r.ID, dest, x.byText
				if !ok {
					create(dest)
				}
			}
		}
		add(items, it)
	}
	// waiting: r keeps the mail for now, or is nil if no rule matches it; then false says that none will later. later: AfterWait of the mail as r saw it
	waiting := func(m Mail, r *rules.Rule, later search.Wait, source string) (w StayMail, ok bool) {
		then := later.Then
		if r == nil && (then == nil || then.Off || then.Stays()) {
			return w, false
		}
		w = StayMail{Mail: m, Until: later.Until, Read: later.Read, Source: source}
		if r != nil {
			w.RuleID = r.ID
		}
		switch {
		case then == nil:
		case then.Off:
			w.Then, w.Group = then.ID, then.Group
		case !then.Stays():
			w.Then, w.Folder, w.Key = then.ID, place(then.Folder), then.Folder
		}
		return w, true
	}
	wait := func(m Mail, r *rules.Rule, later search.Wait, source string) bool {
		w, ok := waiting(m, r, later, source)
		if ok {
			p.Waiting = append(p.Waiting, w)
		}
		return ok
	}
	if o.Folders != nil {
		sources = make([]string, len(o.Folders))
		for i, f := range o.Folders {
			if sources[i], err = FindFolder(folders, f); err != nil {
				return nil, err
			}
		}
	}
	if p.Partial {
		sources = slices.DeleteFunc(slices.Clone(sources), func(s string) bool { return o.newIn(s) == 0 })
	}
	senders := newOriginReader(o)
	for _, source := range sources {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		uidValidity, err := o.Client.UIDValidity(ctx, source)
		if err != nil {
			return nil, err
		}
		from := since
		if from == "" && !again(source) {
			from = o.Conf.Since
		}
		var messages []Mail
		if p.Partial {
			messages, _, err = o.readNew(ctx, source, from)
		} else {
			messages, err = o.Client.ReadMessages(ctx, source, from)
		}
		if err != nil {
			return nil, err
		}
		if o.OnRead != nil {
			o.OnRead(source, messages)
		}
		var watch *folderWatch
		waited := map[uint32]bool{} // mails that waited at the last run
		if o.Watch != nil && !again(source) {
			if watch, err = senders.standard(ctx, source, uidValidity); err != nil {
				return nil, err
			}
			if p.Partial {
				messages = slices.DeleteFunc(messages, func(m Mail) bool { return m.UID < watch.From })
			} else if messages, err = senders.alsoWaiting(ctx, source, from, watch, messages, waited); err != nil {
				return nil, err
			}
		}
		settled := p.settled()
		for i := range messages {
			messages[i].now = o.Now
		}
		o := o                // its Rules are those for this folder
		const ruleSource = "" // they need not ask again where they apply
		walking = nil
		all := messages
		if p.Partial {
			all = nil // a few new ones do not stand for the mailbox
		}
		var outside []Mail      // in spam or trash, and no run put them there
		var elsewhere []*walker // sorted again, and the rules of another folder than the default one meet them first
		if !again(source) {
			o.Rules = at.rulesAt(source)
		} else {
			o.Rules = at.rulesAt(arriving[0])
			if at.anyOwn() {
				messages = slices.DeleteFunc(slices.Clone(messages), func(m Mail) bool {
					if m.Flagged() || m.MessageID == nil {
						return false
					}
					start := source
					if o := o.Origins[*m.MessageID]; sameFolder(o.Last, source) {
						start = o.Start // none if the owner put it here, then it stays
					}
					if start == "" || !at.own(start) {
						return false
					}
					isFiled := filed(m, source)
					elsewhere = append(elsewhere, &walker{Mail: m, at: start, rules: at.rulesAt(start), been: []string{start}, item: Item{Filed: isFiled, Offered: o.Offer && isFiled}})
					return true
				})
			}
			if !slices.ContainsFunc(arriving, func(s string) bool { return sameFolder(s, source) }) {
				o.Rules = rules.WithoutWaiting(o.Rules)
				for i := range messages {
					messages[i].settled = true
				}
			}
			if o.Offer && junk(folders, source) {
				messages = slices.DeleteFunc(slices.Clone(messages), func(m Mail) bool {
					if m.Flagged() || !filed(m, source) {
						return false
					}
					outside = append(outside, m)
					return true
				})
			}
		}
		inhalt := rules.HasContentRules(o.Rules)
		items := []Item{}
		if len(outside) > 0 {
			list, err := senders.rescue(ctx, folders, o.Rules, source, ruleSource, outside)
			if err != nil {
				return nil, err
			}
			for _, x := range list {
				if x.MessageID == nil {
					p.NoID++
				} else if p.Moved < o.Limit {
					rescued(&items, x, source)
				}
			}
		}
		var offen []Mail
		kept := func(m Mail) bool {
			if m.MessageID == nil {
				return false
			}
			at := o.Origins[*m.MessageID]
			return at.ByHand && sameFolder(at.Last, source)
		}
		if !senders.sentRead && slices.ContainsFunc(messages, func(m Mail) bool {
			return !m.Flagged() && !kept(m) && o.Senders.WantsSent(o.Rules, m.message(nil), ruleSource)
		}) {
			if err := senders.readSent(ctx, folders); err != nil {
				return nil, err
			}
		}
		if err := senders.read(ctx, source, messages, all, func(m Mail) bool {
			return !m.Flagged() && !kept(m) && o.Senders.AsksOrigin(o.Rules, m.message(nil), ruleSource)
		}); err != nil {
			return nil, err
		}
		var aside map[uint32]string // the rule by which new senders are set aside
		if setAside && !again(source) && !sameFolder(source, res.Resolved[rules.UnconfirmedKey]) {
			if aside, err = asideRules(ctx, senders, folders, source, messages, func(m Mail) bool {
				if m.MessageID == nil || kept(m) || o.Origins[*m.MessageID].Aside {
					return false // without an ID it could not be undone; set aside before: the owner took it out again
				}
				r := rules.ClassifyFirstPass(o.Rules, m.message(nil), ruleSource)
				return r == nil || !r.Own && !r.Waits() && !search.IsSpamFolder(strings.Join(r.Path, "/"))
			}); err != nil {
				return nil, err
			}
		}
		spared := map[uint32]*rules.Rule{} // the spam rule that would have sorted the mail if the owner did not know its sender
		// 1. Durchgang: ohne Mailtext
		for _, m := range messages {
			if m.Flagged() {
				p.Starred = append(p.Starred, m)
				continue // Markierte Mails nie anfassen
			}
			if kept(m) {
				p.Kept = append(p.Kept, m)
				continue
			}
			if aside[m.UID] == FailedRule {
				if p.Moved < o.Limit {
					planItem(&items, m, FailedRule, rules.UnconfirmedKey, source, false)
				}
				continue
			}
			r, passed := o.Senders.FirstPass(o.Rules, m.message(nil), ruleSource)
			if r == nil {
				if passed != nil {
					spared[m.UID] = passed
				}
				offen = append(offen, m)
				continue
			}
			if r.Waits() {
				wait(m, r, o.Senders.AfterWait(o.Rules, m.message(nil), ruleSource, r), source)
				continue
			}
			if r.Off { // with Folders too: switching a group off takes nothing back
				p.Off = append(p.Off, StayMail{Mail: m, RuleID: r.ID, Group: r.Group, Source: source})
				continue
			}
			if r.Stays() {
				stay(&items, m, r, source, false)
				continue
			}
			if r.Suggest && !again(source) {
				suggest(m, r, source)
				continue
			}
			if p.Moved >= o.Limit {
				continue
			}
			planItem(&items, m, r.ID, r.Folder, source, false)
		}
		// 2. Durchgang: Inhaltsregeln nur fuer im 1. Durchgang ungematchte Mails
		matched := map[uint32]bool{}
		checked := map[uint32]bool{}
		textLater := map[uint32]search.Wait{} // what becomes of a mail no rule matches now, asked while its text was there
		if inhalt && len(offen) > 0 && p.Moved < o.Limit {
			budget := max(0, o.MaxBodyChecks-p.BodyChecked-p.BodyErrors)
			kandidaten := append([]Mail{}, offen...)
			sort.SliceStable(kandidaten, func(i, j int) bool { return kandidaten[i].UID > kandidaten[j].UID })
			if len(kandidaten) > budget {
				kandidaten = kandidaten[:budget]
				p.BodySkipped += len(offen) - budget
				p.BodyLimited = true
			}
			if len(kandidaten) > 0 {
				progress := func(done, total int) {
					if o.OnProgress != nil {
						o.OnProgress(Progress{o.Account, source, "text", done, total})
					}
				}
				progress(0, len(kandidaten))
				byText := func(m Mail, body *mailparse.Body) {
					// Text nur fuer die Pruefung, nicht im Plan aufbewahren (Speicher)
					r, passed := o.Senders.SecondPass(o.Rules, m.message(body), ruleSource)
					if passed != nil && spared[m.UID] == nil {
						spared[m.UID] = passed
					}
					if r != nil && r.Waits() {
						wait(m, r, o.Senders.AfterWait(o.Rules, m.message(body), ruleSource, r), source)
						matched[m.UID] = true
						return
					}
					if r == nil && !again(source) {
						textLater[m.UID] = o.Senders.AfterWait(o.Rules, m.message(body), ruleSource, nil)
					}
					if r != nil && r.Off {
						p.Off = append(p.Off, StayMail{Mail: m, RuleID: r.ID, Group: r.Group, Source: source})
						matched[m.UID] = true
						return
					}
					if r != nil && r.Stays() {
						stay(&items, m, r, source, true)
						matched[m.UID] = true
						return
					}
					if r != nil && r.Suggest && !again(source) {
						suggest(m, r, source)
						matched[m.UID] = true
						return
					}
					if r == nil || p.Moved >= o.Limit {
						return
					}
					planItem(&items, m, r.ID, r.Folder, source, true)
					matched[m.UID] = true
				}
				errs, err := senders.texts(ctx, source, ruleSource, kandidaten, all, func(Mail) []*rules.Rule { return o.Rules }, func(uid uint32) {
					p.BodyChecked++
					checked[uid] = true
				}, byText, progress)
				if err != nil {
					return nil, err
				}
				p.BodyErrors += errs
			}
		} else if inhalt {
			p.BodySkipped += len(offen)
		}
		for _, m := range offen {
			if matched[m.UID] {
				continue
			}
			// only with every rule checked: an unread text might still have matched
			if (checked[m.UID] || !inhalt) && p.Moved < o.Limit {
				if aside[m.UID] == UnconfirmedRule {
					planItem(&items, m, UnconfirmedRule, rules.UnconfirmedKey, source, false)
					continue
				}
				// set aside because no rule matches, so that is no reason to go back
				if from := cameFrom(m, source); from != "" && !o.Origins[*m.MessageID].Aside {
					planMove(&items, m, BackRule, from, false, false)
					continue
				}
			}
			if r := spared[m.UID]; r != nil {
				p.Spared = append(p.Spared, StayMail{Mail: m, RuleID: r.ID})
				continue
			}
			if !again(source) {
				later, ok := textLater[m.UID]
				if !ok { // its text was not read, so only a rule without one can be named
					later = o.Senders.AfterWait(o.Rules, m.message(nil), ruleSource, nil)
				}
				if wait(m, nil, later, source) {
					continue
				}
			}
			p.Unmatched = append(p.Unmatched, m)
		}
		walking = append(walking, elsewhere...)
		if err := senders.walk(ctx, p, at, to, source, again(source), walking); err != nil {
			return nil, err
		}
		arrive(&items, walking, source)
		for _, w := range elsewhere { // as with BackRule above: a rule took it out of its folder, and no rule does so any more
			if len(w.steps) == 0 && !sameFolder(w.at, source) && w.last.rule == nil && !w.last.open && p.Moved < o.Limit {
				planMove(&items, w.Mail, BackRule, w.at, false, false)
			}
		}
		if watch != nil {
			now, waiting := settled(), p.waitsIn(source)
			if !p.Partial {
				watch.Open = nil
			}
			for _, m := range messages {
				unread := inhalt && !checked[m.UID] && slices.ContainsFunc(offen, func(x Mail) bool { return x.UID == m.UID })
				if (waiting[m.UID] || waited[m.UID] && (!now[m.UID] || unread)) && !slices.Contains(watch.Open, m.UID) {
					watch.Open = append(watch.Open, m.UID)
				}
			}
		}
		p.Sources = append(p.Sources, Source{Source: source, UIDValidity: uidValidity, Items: items})
	}
	if o.Folders == nil && o.Watch != nil && !o.Arriving {
		there, missing := at.folders()
		o.Watch.only(append(slices.Concat(arriving, there), missing...))
		for _, path := range missing {
			o.Watch.expect(path, at.rulesAt(path))
		}
		for _, source := range there {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if p.Moved >= o.Limit {
				break
			}
			if p.Partial && o.newIn(source) == 0 {
				continue
			}
			list, uidValidity, err := senders.ruleFolder(ctx, p, at, to, source)
			if err != nil {
				return nil, err
			}
			for _, x := range list {
				if len(x.steps) > 0 || x.last.rule != nil || x.last.open {
					continue
				}
				w, ok := waiting(x.Mail, nil, x.wait, source)
				if ok && !slices.ContainsFunc(x.been, func(f string) bool { return sameFolder(f, w.Folder) }) { // no rule puts it back where a rule took it out
					p.Later = append(p.Later, w)
				}
			}
			items := []Item{}
			arrive(&items, list, source)
			if len(items) > 0 {
				p.Sources = append(p.Sources, Source{Source: source, UIDValidity: uidValidity, Items: items, Own: true})
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	p.Limited = p.Moved >= o.Limit
	p.Moved = 0
	for _, s := range p.Sources {
		for _, it := range s.Items {
			if it.Offered {
				p.Offered++
				continue
			}
			p.Summary.Add(it.RuleID, 1)
			p.Moved++
		}
	}
	return p, nil
}

// Result ist das Ergebnis von Apply.
type Result struct {
	RunID          string   `json:"runId"`
	Applied        bool     `json:"applied"`
	Planned        int      `json:"planned"`
	Moved          int      `json:"moved"`
	Skipped        int      `json:"skipped"`
	SkippedSources []string `json:"skippedSources"`
	Summary        Counts   `json:"summary"`
	CreatedFolders []string `json:"createdFolders"`
}

// Apply fuehrt einen Plan aus: legt fehlende Ordner an und verschiebt GENAU die geplanten UIDs. Ist die
// UIDValidity eines Quellordners anders als im Plan, wird dort nichts verschoben. Nicht mehr vorhandene oder
// inzwischen markierte Mails werden uebersprungen. Jede Verschiebung landet in <stateDir>/moves.jsonl (mit
// runId), wie in Node. A folder the server does not create holds up only its own mails: all others move, then Apply ends with a
// RefusedFolderError that names every such folder.
func Apply(ctx context.Context, plan *Plan, c Client, stateDir, runID string) (*Result, error) {
	r := &Result{RunID: runID, Applied: true, Planned: plan.Moved, SkippedSources: []string{}, CreatedFolders: []string{}}
	created := map[string]bool{}
	toCreate := map[string]bool{}
	for _, d := range plan.ToCreate {
		toCreate[d] = true
	}
	var refused *RefusedFolderError
	for _, s := range plan.Sources {
		if len(s.Items) == 0 {
			continue
		}
		uids := make([]uint32, len(s.Items))
		for i, it := range s.Items {
			uids[i] = it.UID
		}
		if err := ctx.Err(); err != nil {
			return r, err
		}
		uidValidity, present, err := c.Present(ctx, s.Source, uids)
		if err != nil {
			return r, err
		}
		if uidValidity != s.UIDValidity {
			r.SkippedSources = append(r.SkippedSources, s.Source)
			r.Skipped += len(s.Items)
			continue
		}
		var dests []string
		byDest := map[string][]Item{}
		for _, it := range s.Items {
			if !present[it.UID] {
				r.Skipped++
				continue
			}
			if _, ok := byDest[it.Dest]; !ok {
				dests = append(dests, it.Dest)
			}
			byDest[it.Dest] = append(byDest[it.Dest], it)
		}
		for _, dest := range dests {
			list := byDest[dest]
			if refused != nil && slices.Contains(refused.Paths, dest) {
				continue
			}
			if toCreate[dest] && !created[dest] {
				if err := ctx.Err(); err != nil {
					return r, err
				}
				if err := c.CreateFolder(ctx, dest, plan.Delimiter); err != nil {
					var no *RefusedFolderError
					if !errors.As(err, &no) {
						return r, err
					}
					if refused == nil {
						refused = &RefusedFolderError{Reason: no.Reason}
					}
					refused.Paths = append(refused.Paths, dest)
					continue
				}
				created[dest] = true
				r.CreatedFolders = append(r.CreatedFolders, dest)
			}
			// In Paketen verschieben und jedes gleich protokollieren: ein Abbruch wirkt zwischen zwei Paketen
			for i := 0; i < len(list); i += moveBatch {
				if err := ctx.Err(); err != nil {
					return r, err
				}
				batch := list[i:min(i+moveBatch, len(list))]
				moving := make([]uint32, len(batch))
				for i, it := range batch {
					moving[i] = it.UID
				}
				if err := c.Move(ctx, s.Source, moving, dest); err != nil {
					return r, err
				}
				var lines []*jsonx.Object
				for _, it := range batch {
					var mid any
					if it.MessageID != nil {
						mid = *it.MessageID
					}
					line := jsonx.NewObject().Set("runId", runID).Set("account", plan.Account).Set("source", s.Source).Set("dest", dest).
						Set("rule", it.RuleID).Set("messageId", mid).Set("from", it.From).Set("subject", it.Subject)
					if len(it.Via) > 0 {
						via := make([]any, len(it.Via))
						for i, h := range it.Via {
							via[i] = jsonx.NewObject().Set("folder", h.Folder).Set("rule", h.Rule)
						}
						line.Set("via", via)
					}
					if s.Own {
						line.Set("onward", true)
					}
					if plan.Partial {
						line.Set("between", true)
					}
					lines = append(lines, line)
					r.Summary.Add(it.RuleID, 1)
				}
				r.Moved += len(batch)
				if err := appendLines(stateDir, movesFile, lines); err != nil {
					return r, err
				}
			}
		}
	}
	if refused != nil {
		return r, refused
	}
	return r, nil
}
