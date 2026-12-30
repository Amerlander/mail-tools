package sorter

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"mail-tools/internal/mailparse"
	"mail-tools/internal/rules"
	"mail-tools/internal/search"
)

// Genuine mails among spam and trash. The provider or another program put them there, not a run of Mail-Tools, whose own spam is sorted again
// like any other folder. A wrong guess would put phishing among the genuine mails, where it is believed. So a mail counts as genuine only if
// everything speaks for it: no spam rule matches, the owner knows the sender, and the sender is confirmed. For all others the check says what
// is missing, and they stay unless the owner picks them. In the trash only unread mails count: what was read was deleted on purpose.

// NoSpamRule is the rule ID in plan and log for mails that go from spam or trash to the inbox because no rule files them. They stay there like
// those the owner moved (ManualRule): the owner has seen them in the dry run.
const NoSpamRule = "kein-spam"

// What the check found (Item.Why)
const (
	WhyGenuine     = "genuine"     // nothing speaks against the mail
	WhyRule        = "rule"        // a spam rule matches
	WhyFailed      = "failed"      // the sender check failed
	WhyOwn         = "own"         // one of the owner's own addresses, which spam likes to use
	WhyNetwork     = "network"     // a machine in the owner's own network, which nobody can confirm
	WhyUnknown     = "unknown"     // the owner has had nothing to do with the sender
	WhyUnconfirmed = "unconfirmed" // the sender is known, but nothing confirms that the mail is from there
	WhyText        = "text"        // the text could not be read, so no rule could look at it
	WhyRead        = "read"        // trash only: the owner has read the mail
)

// judged is a mail in spam or trash and what the check says. to: the rule that files it once it is out; nil: none.
type judged struct {
	Mail
	why, whyRule string
	to           *rules.Rule
	byText       bool // that rule matched by the text
}

// junk: the folder is spam or trash, or lies in one of them.
func junk(folders []FolderInfo, path string) bool {
	return IsSpam(folders, path) || IsTrash(folders, path)
}

// IsSpam: the folder is one for spam, whether of the provider or of the rules.
func IsSpam(folders []FolderInfo, path string) bool { return purposeOf(folders, path) == "spam" }

// IsTrash: the folder is the trash or lies in it.
func IsTrash(folders []FolderInfo, path string) bool { return purposeOf(folders, path) == "papierkorb" }

func purposeOf(folders []FolderInfo, path string) string {
	for _, f := range folders {
		if f.Path == path {
			return purpose(folders, f)
		}
	}
	return ""
}

// Sortable: the folders whose mails can be sorted again, with the inbox, spam and trash. Not what holds the owner's own mails, nor folders
// that only show mails of others.
func Sortable(list []FolderInfo) []FolderInfo {
	return slices.DeleteFunc(slices.Clone(list), func(f FolderInfo) bool {
		p := purpose(list, f)
		return f.NoMails || p == "gesendet" || p == "entwuerfe" || strings.EqualFold(f.SpecialUse, `\All`) || strings.EqualFold(f.SpecialUse, `\Flagged`)
	})
}

// rescue checks mails of a spam or trash folder no run put there. rs, as: the rules, and the folder they are to see the mails in.
func (r *originReader) rescue(ctx context.Context, folders []FolderInfo, rs []*rules.Rule, source, as string, mails []Mail) ([]judged, error) {
	if len(mails) == 0 {
		return nil, nil
	}
	if r.Senders != nil {
		if err := r.readSent(ctx, folders); err != nil {
			return nil, err
		}
	}
	var spam, genuine []*rules.Rule // a rule of a group that is off sorts nothing
	for _, x := range rs {
		switch {
		case x.Off:
		case search.ToSpam(x):
			spam = append(spam, x)
		default:
			genuine = append(genuine, x)
		}
	}
	// vouched: a rule of the owner's own files the mails of just this sender, and no spam rule of theirs comes before it
	vouched := func(m Mail) bool {
		x := rules.ClassifyFirstPass(rs, m.message(nil), as)
		return x != nil && x.Own && !x.Off && !search.ToSpam(x) && x.NamesSender(m.message(nil))
	}
	known := func(m Mail) bool {
		return r.Senders != nil && !r.Senders.Own(m.From) && (r.Senders.Known(m.From) || vouched(m))
	}
	mails = slices.Clone(mails)
	// The mails of spam say nothing about the mailbox as a whole, so none are given to learn from
	if err := r.read(ctx, source, mails, nil, func(m Mail) bool {
		return known(m) || search.OwnNetwork(m.From) || rules.AsksOrigin(rs, m.message(nil), as)
	}); err != nil {
		return nil, err
	}
	trash := IsTrash(folders, source)
	out := make([]judged, len(mails))
	var texts []uint32 // of the mails for which the rules by the text matter
	at := map[uint32]int{}
	for i, m := range mails {
		x := judged{Mail: m, to: rules.ClassifyFirstPass(genuine, m.message(nil), as)}
		bySpam := rules.ClassifyFirstPass(spam, m.message(nil), as)
		switch {
		case r.Senders != nil && r.Senders.Own(m.From):
			x.why = WhyOwn
		case bySpam != nil && !vouched(m):
			x.why, x.whyRule = WhyRule, bySpam.ID
		case m.Origin == rules.OriginFailed:
			x.why = WhyFailed
		case search.OwnNetwork(m.From):
			x.why = WhyNetwork
		case !known(m):
			x.why = WhyUnknown
		case m.Origin != rules.OriginConfirmed:
			x.why = WhyUnconfirmed
		case trash && m.Seen():
			x.why = WhyRead
		default:
			x.why = WhyGenuine
		}
		if at[m.UID] = i; x.why == WhyGenuine || x.why == WhyNetwork || x.why == WhyRead {
			texts = append(texts, m.UID)
		}
		out[i] = x
	}
	if !rules.HasContentRules(rs) || len(texts) == 0 {
		return out, nil
	}
	byText := func(x *judged, body *mailparse.Body) {
		m := x.message(body)
		if s := rules.ClassifySecondPass(spam, m, as); s != nil && !vouched(x.Mail) {
			x.why, x.whyRule = WhyRule, s.ID
		}
		if x.to == nil {
			x.to = rules.ClassifySecondPass(genuine, m, as)
			x.byText = x.to != nil
		}
	}
	done, cut := map[uint32]bool{}, map[uint32]*mailparse.Body{} // cut: a rule asks for links further down in the mail
	slices.SortFunc(texts, func(a, b uint32) int { return cmp.Compare(b, a) })
	texts = texts[:min(len(texts), r.MaxBodyChecks)]
	if _, err := r.Client.FetchBodies(ctx, source, texts, mailparse.BodyFetchBytes, r.BodyBatchSize, func(uid uint32, body mailparse.Body, _ []byte) {
		i, ok := at[uid]
		if !ok {
			return
		}
		done[uid] = true
		if rules.AsksLinks(rs, mails[i].message(&body), as) {
			cut[uid] = &body
			return
		}
		byText(&out[i], &body)
	}, nil); err != nil {
		return nil, err
	}
	if len(cut) > 0 {
		var uids []uint32
		for uid := range cut {
			uids = append(uids, uid)
		}
		slices.Sort(uids)
		if _, err := r.Client.FetchBodies(ctx, source, uids, mailparse.LinkFetchBytes, r.BodyBatchSize, func(uid uint32, body mailparse.Body, _ []byte) {
			if b := cut[uid]; b != nil {
				b.Links, b.LinksCut = body.Links, false
			}
		}, nil); err != nil {
			return nil, err
		}
		for _, uid := range uids {
			byText(&out[at[uid]], cut[uid])
		}
	}
	for i := range out {
		if x := &out[i]; x.why == WhyGenuine && !done[x.UID] {
			x.why = WhyText
		}
	}
	return out, nil
}

// --- Looking through new spam (internal/server/keinspam.go)

// SpamMark is up to where a spam folder has been looked through. Open: mails before that whose sender could not be checked in time.
type SpamMark struct {
	UIDValidity string   `json:"uidValidity"`
	UID         uint32   `json:"uid"`
	Open        []uint32 `json:"open,omitempty"`
}

// openFor: so long a known sender that could not be checked is tried again, for a DNS that did not answer.
const openFor = 3 * 24 * time.Hour

// MaybeGenuine is a mail in spam that may be genuine: WhyGenuine or WhyNetwork.
type MaybeGenuine struct {
	Mail
	Folder string // where it lies
	Why    string
	To     string // key of the folder its rule files it in, rules.InboxKey without one
}

// LookThroughSpam reads what is new in the spam folders of the account since the marks (none: since o.Since) and says which mails may be
// genuine. It moves nothing. marks gets the new places.
func LookThroughSpam(ctx context.Context, o PlanOptions, marks map[string]SpamMark) ([]MaybeGenuine, error) {
	o.MaxBodyChecks, o.BodyBatchSize = cmp.Or(o.MaxBodyChecks, MaxBodyChecks), cmp.Or(o.BodyBatchSize, 50)
	if o.Now.IsZero() {
		o.Now = time.Now()
	}
	folders, err := o.Client.ListFolders(ctx)
	if err != nil {
		return nil, err
	}
	const as = "" // the rules are those of the default folder
	var out []MaybeGenuine
	r := newOriginReader(o)
	o.Rules = rules.WithoutWaiting(StandardRules(o.Rules, o.Conf))
	for _, f := range Sortable(folders) {
		if !IsSpam(folders, f.Path) {
			continue
		}
		validity, err := o.Client.UIDValidity(ctx, f.Path)
		if err != nil {
			return out, err
		}
		mark := marks[f.Path]
		if mark.UIDValidity != validity {
			mark = SpamMark{UIDValidity: validity}
		}
		mails, err := o.Client.ReadMessages(ctx, f.Path, o.Since)
		if err != nil {
			return out, err
		}
		upTo := mark.UID
		mails = slices.DeleteFunc(mails, func(m Mail) bool {
			upTo = max(upTo, m.UID)
			return m.UID <= mark.UID && !slices.Contains(mark.Open, m.UID) || m.MessageID == nil || m.Flagged() || SortedInto(o.Origins, m, f.Path)
		})
		for i := range mails {
			mails[i].now, mails[i].settled = o.Now, true
		}
		list, err := r.rescue(ctx, folders, o.Rules, f.Path, as, mails)
		if err != nil {
			return out, err
		}
		mark.UID, mark.Open = upTo, nil
		for _, x := range list {
			switch {
			case x.why == WhyGenuine, x.why == WhyNetwork:
				to := rules.InboxKey
				if x.to != nil {
					to = x.to.Folder
				}
				out = append(out, MaybeGenuine{x.Mail, f.Path, x.why, to})
			case x.why == WhyUnconfirmed && x.Origin == rules.OriginUnchecked && o.Now.Sub(x.Arrived) < openFor, x.why == WhyText && o.Now.Sub(x.Arrived) < openFor:
				mark.Open = append(mark.Open, x.UID)
			}
		}
		marks[f.Path] = mark
	}
	return out, nil
}
