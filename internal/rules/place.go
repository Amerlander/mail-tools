package rules

import (
	"slices"
	"strconv"
	"strings"

	"mail-tools/internal/lang"
)

// Where a rule applies. Without "sources" that is the default folder of the account ("sorter.sources" in accounts.json, the inbox to begin
// with). With it the rule applies only in the folders named there, and in no other: "sources": ["Zur Buchhaltung"]. So everything from
// one customer can go into a folder where rules of that folder sort it finer, and a mail the owner drags there goes on by itself.
//
// A folder is named as people see it, its levels with „/“, like in folders.json: the mail servers each write it in their own way. "INBOX" is the
// inbox. Which folder of an account it is says internal/sorter (folderrules.go).
//
// For a folder of its own a rule may take all mails: "when": {}.

// Inbox names the inbox in "sources".
const Inbox = "INBOX"

// PlaceKey: folder names with the same key mean the same folder, whether or not a server puts all folders below the inbox.
func PlaceKey(name string) string {
	levels := strings.Split(name, "/")
	for i, l := range levels {
		levels[i] = lc(strings.TrimSpace(l))
	}
	if len(levels) > 1 && levels[0] == lc(Inbox) {
		levels = levels[1:]
	}
	return strings.Join(levels, "/")
}

// In is the folder the rule applies in, as the dialog edits it; empty: the default folder, or several, which only a file can say.
func (r *Rule) In() string {
	if len(r.Sources) == 1 {
		return r.Sources[0]
	}
	return ""
}

// AllMails: the rule asks for nothing but the folder.
func (r *Rule) AllMails() bool { return len(r.When.Clauses) == 0 }

// AtPlace: the rules that apply in one folder; for these the source to classify with is empty. standard: it is the default folder. is: whether
// a name in "sources" means this folder. A rule for all mails never empties the default folder.
func AtPlace(rules []*Rule, standard bool, is func(name string) bool) []*Rule {
	var out []*Rule
	for _, r := range rules {
		if r.Sources == nil && standard || r.Sources != nil && slices.ContainsFunc(r.Sources, is) && !(standard && r.AllMails()) {
			out = append(out, r)
		}
	}
	return out
}

// Places: every folder these rules name, as the first of them writes it.
func Places(rules []*Rule) (out []string) {
	for _, r := range rules {
		for _, s := range r.Sources {
			if !slices.ContainsFunc(out, func(x string) bool { return PlaceKey(x) == PlaceKey(s) }) {
				out = append(out, s)
			}
		}
	}
	return out
}

// PlaceName is how the interface names such a folder: „Kunden / Muster“, „Posteingang“.
func PlaceName(name string) string {
	if PlaceKey(name) == lc(Inbox) {
		return lang.Word(inboxName)
	}
	levels := strings.Split(name, "/")
	for i := range levels {
		levels[i] = strings.TrimSpace(levels[i])
	}
	return strings.Join(levels, " / ")
}

// places: the folders of the rule in words, with their quotation marks: „Kunde“ oder „Ablage“.
func (r *Rule) places() string {
	out := make([]string, len(r.Sources))
	for i, s := range r.Sources {
		out[i] = lang.T("„%s“", PlaceName(s))
	}
	return strings.Join(out, lang.T(" oder "))
}

func (r *Rule) onlyInbox() bool { return len(r.Sources) == 1 && PlaceKey(r.Sources[0]) == lc(Inbox) }

// elsewhere: the rule names a folder other than the inbox. There nothing is suggested, and nothing waits for the inbox.
func (r *Rule) elsewhere() bool {
	return slices.ContainsFunc(r.Sources, func(s string) bool { return PlaceKey(s) != lc(Inbox) })
}

// checkPlace: what is wrong with the folder an own rule is for. target: where its mails go.
func (o OwnRule) checkPlace(folders Folders) error {
	key := PlaceKey(o.In)
	target, _ := folders.Get(o.Folder)
	switch {
	case o.In == "" || key == lc(Inbox):
		return nil
	case slices.Contains(strings.Split(key, "/"), ""):
		return &InputError{"in", lang.T("Bitte einen Ordner wählen.")}
	case key == PlaceKey(strings.Join(folders.Unconfirmed().Path, "/")) || strings.HasPrefix(key, "spam"):
		return &InputError{"in", lang.T("Für diesen Ordner gibt es keine eigenen Regeln.")}
	case o.Folder == InboxKey:
		return &InputError{"folder", lang.T("Eine Regel für einen Ordner kann Mails nicht im Posteingang lassen.")}
	case key == PlaceKey(strings.Join(target.Path, "/")):
		return &InputError{"folder", lang.T("Dort liegen die Mails schon.")}
	case o.Suggest:
		return &InputError{"", lang.T("„Nur vorschlagen“ gibt es bei Regeln für einen Ordner nicht.")}
	}
	return nil
}

// placeTargets: the target folders these names mean. An account may have chosen a folder of its own for them.
func placeTargets(names []string, folders Folders) (out Folders) {
	for _, s := range names {
		i := slices.IndexFunc(folders, func(f Folder) bool { return PlaceKey(strings.Join(f.Path, "/")) == PlaceKey(s) })
		if i >= 0 {
			out = append(out, folders[i])
		}
	}
	return out
}

// PlaceTarget: the target folder that a name in "sources" of these rules means; false if it is only a folder of the mailbox.
func PlaceTarget(rules []*Rule, name string) (Folder, bool) {
	for _, r := range rules {
		for _, f := range r.placeTargets {
			if PlaceKey(strings.Join(f.Path, "/")) == PlaceKey(name) {
				return f, true
			}
		}
	}
	return Folder{}, false
}

// Terms: what the rule says about mails, as text: another one once its conditions, its folder or its target changed.
func (r *Rule) Terms() string { return r.Condition() + "\x01" + r.Folder }

// Effect is Terms with what the kinds of mail in it mean and whether it is on: with another one the rule may take other mails.
func (r *Rule) Effect() string {
	parts := []string{r.ID, r.Terms(), strconv.FormatBool(r.Off)}
	for _, k := range r.When.kinds() {
		parts = append(parts, inOrder(k.When.JSON()))
	}
	return strings.Join(parts, "\x02")
}
