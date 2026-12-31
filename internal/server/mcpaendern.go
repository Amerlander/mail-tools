package server

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"mail-tools/internal/agents"
	"mail-tools/internal/lang"
	"mail-tools/internal/rules"
	"mail-tools/internal/sorter"
)

// --- The tools of the toolsets “rules” (Regeln) and “sort” (Sortieren). The check of each finds out what exactly would
// change (an Antrag below). The approval page shows that (agentenlog.go), and then that is done or nothing: a rule changed
// since, a dry run that has run out or a run undone already refuse it. What was done goes into the log with its way back.

// regelAntrag: a rule to save, change or delete. auchDa: one for a folder is also for the mails that lie there already.
type regelAntrag struct {
	change rules.OwnChange
	auchDa bool
}

// verschiebeAntrag: a dry run to apply.
type verschiebeAntrag struct{ agent, id string }

// zurueckAntrag: a run to undo.
type zurueckAntrag struct{ lauf sorter.RunKey }

func (s *server) changeTools(a *agentSitzung) {
	gib(a, werkzeug[newRuleIn]{name: "create_rule", titel: "Create a rule", gruppe: "rules", aendert: true,
		beschreibung: "Saves a new sorting rule of the user's own. It comes before all other rules and applies from the next sync on, in every account by its method: on the server, only to new mails in the backup, or not at all while the account is only backed up. Nothing is moved now. Try it out with preview_rule first. " +
			"A rule by kind alone or by sender_check alone is refused; the two together, or one of them with from, sender_domain, to or subject, are fine. " +
			"read_status comes on top of these: with read a mail waits in the inbox until the user has read it, even if another rule would sort it at once; that takes no second rule. " +
			"So does older_than_days, but it keeps nothing back: rules without it still sort a mail when it arrives, and this one gets what stays where it is. " +
			"A rule applies in the inbox, or with applies_in in one other folder and only there. That makes a chain: for “everything from X into a folder, the invoices on from there” save two rules, " +
			"one from X to that folder, and one with applies_in that folder and a condition for the invoices. A mail takes the whole way in one run. " +
			"With applies_in a rule may also take all_mails, for a folder the user drags mails into, and one weak condition is enough. It is for the mails that come into the folder from now on. " +
			"If no target folder fits, new_target_folder makes one together with the rule: the user approves both at once, and without that neither is made. For a chain into a new folder save the rule that makes it first, then the others can name it. " +
			"Only the user can change or delete a target folder.",
		pruefen: newRulePruefen, tun: toolNewRule})
	gib(a, werkzeug[changeRuleIn]{name: "change_rule", titel: "Change a rule", gruppe: "rules", aendert: true,
		beschreibung: "Changes one of the user's own rules (id from list_rules). What you leave out stays as it is; conditions, if given, replace all the present ones. What create_rule refuses is refused here too.",
		pruefen:      changeRulePruefen, tun: toolChangeRule})
	gib(a, werkzeug[deleteRuleIn]{name: "delete_rule", titel: "Delete a rule", gruppe: "rules", aendert: true,
		beschreibung: "Deletes one of the user's own rules (id from list_rules). Mails it has moved stay where they are.",
		pruefen:      deleteRulePruefen, tun: toolDeleteRule})
	gib(a, werkzeug[applyIn]{name: "apply_dry_run", titel: "Move the mails of a dry run", gruppe: "sort", aendert: true,
		beschreibung: "Moves the mails of one of your dry runs on the mail server, exactly those that dry_run_mails lists. It is refused for accounts whose method moves nothing on the server. Each dry run can be applied once. The answer has a run_id per account, to undo it with undo_run. Mails that are in the backup move there too (in_backup); those still_to_follow do so by themselves later.",
		pruefen:      applyPruefen, tun: toolApply, job: func(in applyIn) string { return "apply|" + strings.TrimSpace(in.DryRunID) }})
	gib(a, werkzeug[undoIn]{name: "undo_run", titel: "Undo a sorting run", gruppe: "sort", aendert: true,
		beschreibung: "Moves the mails of an earlier sorting run back to where they were (account and run_id from apply_dry_run or list_runs). Mails that have been moved elsewhere since stay there. The backup follows (in_backup).",
		pruefen:      undoPruefen, tun: toolUndo, job: func(in undoIn) string { return undoKey(in) }})
}

// --- Rules

// conditionIn is a rules.Condition as agents write it: { field: subject, contains: … }, { field: sender_domain, is: … }, { field: kind, is: … }
// or { …, is_not: … }, { field: sender_check, is: confirmed }, { field: mail_date, is: ahead }, { field: older_than_days, is: 30 },
// { field: read_status, is: read }.
type conditionIn struct {
	Field    string `json:"field" jsonschema:"from, sender_domain (everything from this domain), to, subject, kind (what sort of mail it is), sender_check (whether the sender's address is confirmed as genuine), mail_date (whether the date the sender wrote fits the delivery), older_than_days (how long it has been on the mail server) or read_status (whether the user has read it)"`
	Contains string `json:"contains,omitempty" jsonschema:"with from, to and subject: the text it contains; upper and lower case do not matter"`
	Is       string `json:"is,omitempty" jsonschema:"with sender_domain: the domain alone, such as hof.example, which includes its subdomains. With kind: one of kinds from list_rules. With sender_check: confirmed or unconfirmed. With mail_date: ahead (dated more than 24 hours after the delivery) or back (more than 7 days before it), both rare and nearly always spam. With older_than_days: the number of days, such as 30. With read_status: read or unread"`
	IsNot    string `json:"is_not,omitempty" jsonschema:"with kind, instead of is: the mail is not of this kind"`
}

// The fields of rules.Condition that agents know by another name.
const (
	fieldSenderDomain = "sender_domain"   // rules.FieldDomain
	fieldSenderCheck  = "sender_check"    // rules.FieldOrigin
	fieldMailDate     = "mail_date"       // rules.FieldDated
	fieldOlderThan    = "older_than_days" // rules.FieldOlder
	fieldReadStatus   = "read_status"     // rules.FieldRead
)

// feldName: a field of rules.Condition as agents know it.
func feldName(field string) string {
	switch field {
	case rules.FieldDomain:
		return fieldSenderDomain
	case rules.FieldOrigin:
		return fieldSenderCheck
	case rules.FieldDated:
		return fieldMailDate
	case rules.FieldOlder:
		return fieldOlderThan
	case rules.FieldRead:
		return fieldReadStatus
	}
	return field
}

func feldNamen() string {
	var out []string
	for _, f := range rules.Fields {
		out = append(out, feldName(f))
	}
	return strings.Join(out, ", ")
}

type newRuleIn struct {
	Conditions []conditionIn `json:"conditions,omitempty" jsonschema:"all of them have to hold, at most 10. Needed, except with all_mails"`
	Folder     string        `json:"target_folder,omitempty" jsonschema:"one of target_folders from list_rules, or inbox to keep the mails in the inbox (not with applies_in). Needed, except with new_target_folder"`
	NewFolder  *newFolderIn  `json:"new_target_folder,omitempty" jsonschema:"instead of target_folder: one that is not there yet and is made together with the rule"`
	Account    string        `json:"account,omitempty" jsonschema:"only mails of this account (name from list_accounts). Left out: all accounts of the user, which needs all of them to be open to you"`
	Suggest    bool          `json:"suggest_only,omitempty" jsonschema:"true for mails the user wants to notice although nothing is to be done: they stay in the inbox and stand on the start page, where the user sorts them away with one click. Not with inbox, nor with applies_in"`
	In         string        `json:"applies_in,omitempty" jsonschema:"the one folder the rule applies in, and only there: one of rule_folders or of target_folders from list_rules. Left out: the inbox, or what the user has chosen instead of it"`
	AllMails   bool          `json:"all_mails,omitempty" jsonschema:"with applies_in, instead of conditions: every mail in that folder"`
	AlsoThere  bool          `json:"also_mails_already_there,omitempty" jsonschema:"with applies_in: the next run also sorts the mails that lie in the folder already. Only if the user has asked for that; otherwise they stay"`
}

// newFolderIn: a target folder as an agent asks for it. Icon and colour are those the dialog begins with, the user can change them there.
type newFolderIn struct {
	Name  string `json:"name" jsonschema:"what to call it. A / separates levels: Customers / Smith is the folder Smith in Customers"`
	Group string `json:"rule_group,omitempty" jsonschema:"the group of rules it belongs to: one of rule_groups from list_rules, the one that fits best. The user switches the rules that come with Mail-Tools on and off by group; their own always apply"`
}

const neuerOrdnerIcon, neuerOrdnerFarbe = "ordner", "blau" // as in zielordner.js

type changeRuleIn struct {
	ID          string        `json:"id" jsonschema:"id from list_rules, eigene:…"`
	Conditions  []conditionIn `json:"conditions,omitempty" jsonschema:"all conditions of the rule from now on, those that stay as well"`
	Folder      string        `json:"target_folder,omitempty" jsonschema:"one of target_folders from list_rules, or inbox"`
	NewFolder   *newFolderIn  `json:"new_target_folder,omitempty" jsonschema:"instead of target_folder: one that is not there yet and is made together with the change, as in create_rule"`
	Account     string        `json:"account,omitempty" jsonschema:"apply it to this account only"`
	AllAccounts bool          `json:"all_accounts,omitempty" jsonschema:"apply it to all accounts of the user"`
	Suggest     *bool         `json:"suggest_only,omitempty" jsonschema:"true: its mails stay in the inbox until the user sorts them away on the start page. false: every run moves them"`
	In          string        `json:"applies_in,omitempty" jsonschema:"apply it in this folder only, as in create_rule"`
	InDefault   bool          `json:"applies_in_inbox,omitempty" jsonschema:"for a rule with applies_in: apply it in the inbox again, or in what the user has chosen instead of it"`
	AllMails    bool          `json:"all_mails,omitempty" jsonschema:"for a rule with applies_in: no conditions any more, every mail in that folder"`
	AlsoThere   bool          `json:"also_mails_already_there,omitempty" jsonschema:"as in create_rule; it can be the only change. Only if the user has asked for that"`
}

type deleteRuleIn struct {
	ID string `json:"id" jsonschema:"id from list_rules, eigene:…"`
}

// zielOrdner: the folders a rule can lead to, by name.
func (s *server) zielOrdner() ([]string, func(name string) (key string, ok bool), error) {
	folders, err := s.Rules().Folders()
	if err != nil {
		return nil, nil, err
	}
	falte := func(name string) string {
		var out []string
		for _, x := range strings.Split(name, "/") {
			out = append(out, rules.FoldText(strings.TrimSpace(x)))
		}
		return strings.Join(out, "/")
	}
	names, keys := []string{lang.Word("Posteingang")}, map[string]string{"posteingang": rules.InboxKey, "inbox": rules.InboxKey}
	for _, p := range folders.Places() {
		names = append(names, p.Name())
		keys[falte(p.Name())] = p.Keys[0]
	}
	return names, func(name string) (string, bool) { k, ok := keys[falte(name)]; return k, ok }, nil
}

func (c *aufruf) ordnerKey(name string) (string, error) {
	names, find, err := c.s.zielOrdner()
	if err != nil {
		return "", err
	}
	if k, ok := find(name); ok {
		return k, nil
	}
	return "", fmt.Errorf("There is no target folder %q. Choose one of: %s. Or make one with new_target_folder.", name, strings.Join(names, "; "))
}

// ziel puts the target of a rule into it: one that is there by its name, or a new one. With neither it stays as it is.
func (c *aufruf) ziel(o *rules.OwnRule, name string, neu *newFolderIn) (err error) {
	name = strings.TrimSpace(name)
	switch {
	case neu != nil && name != "":
		return errors.New("Either target_folder or new_target_folder, not both.")
	case neu != nil:
		o.Folder = ""
		o.New, err = c.neuerOrdner(*neu)
	case name != "":
		o.Folder, err = c.ordnerKey(name)
	}
	return err
}

// neuerOrdner checks a folder an agent wants to make with a rule, as the page „Ordner“ does.
func (c *aufruf) neuerOrdner(in newFolderIn) (*rules.FolderEdit, error) {
	_, find, err := c.s.zielOrdner()
	if err != nil {
		return nil, err
	}
	if _, da := find(in.Name); da {
		return nil, fmt.Errorf("There is a target folder %q already. Name it as target_folder.", strings.TrimSpace(in.Name))
	}
	if _, _, err := sorter.NewFolder(nil, in.Name); err != nil { // what no mail server takes
		return nil, err
	}
	src := c.s.Rules()
	if !src.Editable() {
		return nil, errors.New("No target folder can be made in this installation, because its rules have no folder of their own. Choose one of target_folders from list_rules.")
	}
	groups, err := src.Groups()
	if err != nil {
		return nil, err
	}
	e := &rules.FolderEdit{Do: rules.NewFolder, Name: in.Name, Icon: neuerOrdnerIcon, Color: neuerOrdnerFarbe}
	namen := []string{}
	for _, g := range groups {
		if name := rules.FoldText(strings.TrimSpace(in.Group)); name == rules.FoldText(g.Key) || name == rules.FoldText(g.Name) {
			e.Group = g.Key
		}
		namen = append(namen, g.Key)
	}
	if e.Group == "" && len(groups) > 0 {
		return nil, fmt.Errorf("A new target folder needs a rule_group. Choose one of: %s. list_rules says what each is about.", strings.Join(namen, ", "))
	}
	return e, nil
}

// regelOrt: the folder an agent means with applies_in, as a rule names it, for a rule of this account (empty: of all of the agent's). The inbox where it is the
// default folder anyway is empty, too.
func (c *aufruf) regelOrt(name, account string) (string, error) {
	if name = strings.TrimSpace(name); name == "" {
		return "", nil
	}
	orte, err := c.s.regelOrte()
	if err != nil {
		return "", err
	}
	key := rules.PlaceKey(name)
	if key == rules.PlaceKey(rules.PlaceName(rules.Inbox)) {
		key = rules.PlaceKey(rules.Inbox)
	}
	konten := c.gewaehlt(account)
	for _, f := range orte.Folders {
		if (rules.PlaceKey(f.Name) == key || rules.PlaceKey(f.Label) == key) && slices.ContainsFunc(f.Accounts, func(a string) bool { return slices.Contains(konten, a) }) {
			return f.Name, nil
		}
	}
	sortiert, unbekannt := false, []string{}
	for _, k := range orte.Accounts {
		if !slices.Contains(konten, k.Account) {
			continue
		}
		sortiert = true
		if k.Inbox && key == rules.PlaceKey(rules.Inbox) {
			return "", nil
		}
		if rules.PlaceKey(k.Label) == key {
			return "", fmt.Errorf("%q is the default folder of the account %s: a rule without applies_in applies there anyway.", name, k.Account)
		}
		if !k.Known {
			unbekannt = append(unbekannt, k.Account)
		}
	}
	if !sortiert {
		return "", errors.New(lang.Prompt("A rule can only apply in a folder of an account that is sorted on the server, and none of yours is. The user can change the method in Mail-Tools on the page „Postfächer“."))
	}
	folders, err := c.s.Rules().Folders() // the first step of a chain may be saved after the second
	if err != nil {
		return "", err
	}
	for _, f := range folders {
		if in := strings.Join(f.Path, "/"); in != "" && (rules.PlaceKey(in) == key || rules.PlaceKey(f.Name()) == key) && c.s.ortErlaubt(in, folders) {
			return in, nil
		}
	}
	if len(unbekannt) > 0 {
		return "", fmt.Errorf("Mail-Tools has not looked at the folders of %s on the mail server yet. Make a dry_run there, then try this again.", strings.Join(unbekannt, ", "))
	}
	return "", fmt.Errorf("No rule can apply in a folder %q. rule_folders from list_rules names those where one can. Spam, trash, sent mail, drafts and the folder for unknown senders are never among them.", name)
}

// ortGrenzen: what a rule can only do with a folder of its own, or only without one. The rest of the limits is the same as in the dialog (ortPruefen).
func ortGrenzen(o rules.OwnRule, auchDa bool) error {
	switch {
	case o.In == "" && len(o.Conditions) == 0:
		return errors.New("A rule needs conditions. Only one for a folder (applies_in) can do without, with all_mails.")
	case o.In == "" && auchDa:
		return errors.New("also_mails_already_there goes only with applies_in. A rule without it sorts all mails of the inbox anyway.")
	case gleicherOrt(o.In) != "" && o.Folder == rules.InboxKey:
		return errors.New("A rule for a folder cannot leave its mails in the inbox. Name another target_folder.")
	case gleicherOrt(o.In) != "" && o.Suggest:
		return errors.New("suggest_only does not go with applies_in: such a rule always moves its mails.")
	}
	return nil
}

// ortGilt: whether the rule can apply where this change puts it.
func (c *aufruf) ortGilt(plan rules.OwnChange) (*rules.Rule, error) {
	src, err := c.s.Rules().WithFolder(plan)
	if err != nil {
		return nil, err
	}
	r, err := src.OwnVersion(plan.After)
	if err != nil {
		return nil, err
	}
	return r, c.s.ortPruefenIn(r, src)
}

var errAlleMails = errors.New("Either conditions or all_mails, not both.")

// regelKonto: may the agent have a rule for this account (empty: for all of them)?
func (c *aufruf) regelKonto(account string) error {
	if account != "" {
		return c.konto(&anfrage{}, &account)
	}
	list, err := c.s.Accounts.List()
	if err != nil {
		return err
	}
	for _, k := range list {
		if !c.scope.Account(k.Name) {
			return fmt.Errorf("A rule for all accounts would also apply to accounts that are not open to you. Name one of yours: %s.", strings.Join(c.scope.Accounts(), ", "))
		}
	}
	return nil
}

// regelKonten: the mailboxes a change of a rule is about, by the account it is for, before and after (empty: every one).
func (c *aufruf) regelKonten(accounts ...string) []string {
	if slices.Contains(accounts, "") {
		return c.scope.Accounts()
	}
	return slices.Compact(accounts)
}

func (c *aufruf) bedingungen(in []conditionIn) ([]rules.Condition, error) {
	var out []rules.Condition
	for _, x := range in {
		field, is, not, text := strings.ToLower(strings.TrimSpace(x.Field)), strings.TrimSpace(x.Is), strings.TrimSpace(x.IsNot), strings.TrimSpace(x.Contains)
		switch field {
		case rules.FieldKind:
			if text != "" || (is == "") == (not == "") {
				return nil, errors.New("A condition on kind has either is or is_not, with one of kinds from list_rules.")
			}
			kinds, err := c.s.Rules().Kinds()
			if err != nil {
				return nil, err
			}
			keys := []string{}
			for _, k := range kinds {
				keys = append(keys, k.Key)
			}
			if !slices.Contains(keys, is+not) {
				return nil, fmt.Errorf("There is no kind of mail %q. Choose one of: %s.", is+not, strings.Join(keys, ", "))
			}
			out = append(out, rules.Condition{Field: field, Value: is + not, Not: not != ""})
		case fieldSenderDomain:
			if text+not != "" || is == "" {
				return nil, errors.New("A condition on sender_domain has is: a domain, such as hof.example.")
			}
			out = append(out, rules.Condition{Field: rules.FieldDomain, Value: is})
		case fieldSenderCheck:
			if text != "" || not != "" || is != rules.OriginConfirmed && is != rules.OriginUnconfirmed {
				return nil, errors.New("A condition on sender_check has is: confirmed or unconfirmed.")
			}
			out = append(out, rules.Condition{Field: rules.FieldOrigin, Value: is})
		case fieldMailDate:
			if text != "" || not != "" || is != rules.DatedAhead && is != rules.DatedBack {
				return nil, errors.New("A condition on mail_date has is: ahead or back.")
			}
			out = append(out, rules.Condition{Field: rules.FieldDated, Value: is})
		case fieldOlderThan:
			if text+not != "" || is == "" {
				return nil, errors.New("A condition on older_than_days has is: the number of days, such as 30.")
			}
			out = append(out, rules.Condition{Field: rules.FieldOlder, Value: is})
		case fieldReadStatus:
			if text != "" || not != "" || is != rules.Read && is != rules.Unread {
				return nil, errors.New("A condition on read_status has is: read or unread.")
			}
			out = append(out, rules.Condition{Field: rules.FieldRead, Value: is})
		case "from", "to", "subject":
			if is+not != "" {
				return nil, fmt.Errorf("A condition on %s has contains.", field)
			}
			out = append(out, rules.Condition{Field: field, Value: text})
		default:
			return nil, fmt.Errorf("There is no field %q. Choose one of: %s.", x.Field, feldNamen())
		}
	}
	return out, nil
}

// bedingungAus: the way back.
func bedingungAus(c rules.Condition) conditionIn {
	switch field := feldName(c.Field); {
	case c.Not:
		return conditionIn{Field: field, IsNot: c.Value}
	case c.Field == "from" || c.Field == "to" || c.Field == "subject":
		return conditionIn{Field: field, Contains: c.Value}
	default:
		return conditionIn{Field: field, Is: c.Value}
	}
}

// schwach: why a rule with these conditions says too little, and what would help; empty if it does not.
func schwach(conditions []rules.Condition) string {
	switch rules.Weak(conditions) {
	case rules.WeakKind:
		return "It goes by the kind of mail alone, and that is only what a mail claims to be. The user's own rules come before the spam protection, so forgeries would be sorted alike. " +
			"Add a condition on from, sender_domain, to, subject or sender_check."
	case rules.WeakNotKind:
		return "Nearly every mail is not of a certain kind, so it would catch almost everything. Add a condition on from, sender_domain, to, subject or sender_check."
	case rules.WeakConfirmed:
		return "A confirmed sender only means that the address is genuine, which is true of much advertising as well. Add a condition on from, sender_domain, to, subject or kind."
	case rules.WeakUnconfirmed:
		return "Genuine mail from museums, authorities and small firms is often not confirmed either. Add a condition on from, sender_domain, to, subject or kind."
	case rules.WeakOlder:
		return "It goes only by how long a mail has been there, so it would move every mail that stays in the inbox, important ones too. Add a condition on from, sender_domain, to or subject."
	case rules.WeakRead:
		return "It goes only by whether the user has read a mail, so it would catch every mail sooner or later. Add a condition on from, sender_domain, to or subject."
	}
	return ""
}

// zuSchwach: an agent saves no rule that rests on one weak sign alone; refused before the owner is asked.
func zuSchwach(o rules.OwnRule) error {
	if gleicherOrt(o.In) != "" {
		return nil // the folder is about something, and the spam protection had its turn before: the dialog warns of nothing there either
	}
	if why := schwach(o.Conditions); why != "" {
		return errors.New("This rule rests on one weak sign, so it was not saved. " + why +
			lang.Prompt(" Only the user can save a rule like this, in Mail-Tools under Regeln > Neue Regel."))
	}
	return nil
}

// regelText: a rule in words, for the owner.
func (s *server) regelText(r *rules.Rule) string {
	text := ruleText(r.Sentence())
	if r.Stays() {
		text += lang.T(", bleibt im Posteingang")
	} else {
		text += " → " + r.FolderName()
	}
	if r.Suggest {
		text += lang.T(", nur als Vorschlag")
	}
	if r.Account != "" {
		text += lang.T(" (nur %s)", s.kontoName(r.Account))
	}
	return text
}

// fassungText: a version of a rule in words; one that can no longer be read is no reason to refuse anything.
func (s *server) fassungText(raw []byte) string {
	r, err := s.Rules().OwnVersion(raw)
	if err != nil {
		return ""
	}
	return s.regelText(r)
}

// zusatz: regelText goes on with it, if the target folder is made with the rule, and if the rule is also for the mails that lie in its folder already.
func zusatz(ordner *rules.FolderEdit, auchDa bool) (text string) {
	if ordner != nil {
		text = lang.T(", neuer Ordner")
	}
	if auchDa {
		text += lang.T(", auch für die Mails, die schon darin liegen")
	}
	return text
}

// konkretAuchDa: two requests for the same rule differ in whether it is for the mails that are there as well.
func konkretAuchDa(konkret any, auchDa bool) any {
	if auchDa {
		return []any{konkret, "also_mails_already_there"}
	}
	return konkret
}

func newRulePruefen(c *aufruf, in *newRuleIn) (*anfrage, error) {
	in.Account = strings.TrimSpace(in.Account)
	if err := c.regelKonto(in.Account); err != nil {
		return nil, err
	}
	o, err := in.rule(c)
	if err != nil {
		return nil, err
	}
	plan, err := c.s.Rules().PlanOwn("", o)
	if err != nil {
		return nil, err
	}
	if err := zuSchwach(o); err != nil {
		return nil, err
	}
	r, err := c.ortGilt(plan)
	if err != nil {
		return nil, err
	}
	c.antrag = &regelAntrag{plan, in.AlsoThere}
	titel, konkret := lang.T("Neue Regel speichern?"), any(o)
	if o.New != nil {
		titel, konkret = lang.T("Neue Regel mit neuem Ordner speichern?"), []any{o, *o.New}
	}
	return &anfrage{Titel: titel, Kurz: lang.T("Neue Regel: ") + c.s.regelText(r) + zusatz(plan.Folder, in.AlsoThere),
		Tresor: ortNeu(nil, r, in.AlsoThere), konkret: konkretAuchDa(konkret, in.AlsoThere), konten: c.regelKonten(in.Account)}, nil
}

func (in newRuleIn) rule(c *aufruf) (rules.OwnRule, error) {
	o, err := in.auswahl(c)
	if err != nil {
		return o, err
	}
	if err := c.ziel(&o, in.Folder, in.NewFolder); err != nil {
		return o, err
	}
	if o.Folder == "" && o.New == nil {
		return o, errors.New("Name target_folder, or new_target_folder for one that is not there yet.")
	}
	return o, ortGrenzen(o, in.AlsoThere)
}

// auswahl: the rule without its target: which mails it is for.
func (in newRuleIn) auswahl(c *aufruf) (o rules.OwnRule, err error) {
	o = rules.OwnRule{Account: in.Account, Suggest: in.Suggest}
	if o.In, err = c.regelOrt(in.In, in.Account); err != nil {
		return o, err
	}
	if in.AllMails && len(in.Conditions) > 0 {
		return o, errAlleMails
	}
	if o.In != "" && !in.AllMails && len(in.Conditions) == 0 {
		return o, errors.New("Name conditions, or say all_mails if the rule is for every mail in that folder.")
	}
	o.Conditions, err = c.bedingungen(in.Conditions)
	return o, err
}

// regeln: the rules, with the agent named in the history of what it changes.
func (c *aufruf) regeln() rules.Source {
	return c.s.Rules().Titled(func(t string) string { return t + " (" + c.agent.Name + ")" })
}

const abNaechstemLauf = "It applies from the next sync on, and to new mails as they come in, in every account by its method (list_accounts). Nothing was moved; make a dry_run to see what it would do."

// gespeichert: the answer to a call that saved a rule. For one with a folder it is written down now for which mails there it is meant. vorher: as it was. ordner: made with it.
func (c *aufruf) gespeichert(ctx context.Context, vorher, r *rules.Rule, ordner *rules.FolderEdit, auchDa bool) (map[string]any, error) {
	note := abNaechstemLauf
	if ordner != nil {
		note += fmt.Sprintf(" The target folder %q is there now, other rules can name it too, also as applies_in. On the mail server it comes with the first mail.", ordner.Name)
	}
	if ortNeu(vorher, r, auchDa) {
		if err := c.s.ortMerken(ctx, vorher, r, auchDa); err != nil {
			return nil, fmt.Errorf("The rule is saved, but not for which mails of its folder it is meant: %w", err)
		}
		if auchDa {
			note += " It is also for the mails that lie in its folder already."
		} else {
			note += " It is for the mails that come into its folder from now on, those that lie there already stay."
		}
	}
	return map[string]any{"rule": ruleAus(rules.View([]*rules.Rule{r})[0]), "note": note}, nil
}

func toolNewRule(ctx context.Context, c *aufruf, in newRuleIn) (any, error) {
	o, err := in.rule(c)
	if err != nil {
		return nil, err
	}
	rule, done, err := c.regeln().CreateOwn(o)
	if err != nil {
		return nil, err
	}
	text := c.s.regelText(rule) + zusatz(done.Folder, in.AlsoThere)
	c.aenderung(lang.T("Regel gespeichert: ")+text, agents.Effect{Rule: &done}, false, lang.T("hat eine Regel gespeichert"), kuerze(text, meldungMax))
	return c.gespeichert(ctx, nil, rule, done.Folder, in.AlsoThere)
}

const meldungMax = 160 // characters of a rule in a notification; Windows takes 255 for all of it

// eigeneRegel finds an own rule the agent may change.
func (c *aufruf) eigeneRegel(id *string) (*rules.Rule, error) {
	*id = strings.TrimSpace(*id)
	rs, err := c.s.Rules().AllOwn()
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(rs, func(r *rules.Rule) bool { return r.ID == *id })
	if i < 0 || rs[i].Account != "" && !c.scope.Account(rs[i].Account) { // which of the two is nothing an agent should learn
		return nil, fmt.Errorf("There is no own rule %q. list_rules shows them; the rules that come with Mail-Tools cannot be changed.", *id)
	}
	if rs[i].Account == "" && c.regelKonto("") != nil {
		return nil, errors.New("This rule applies to all accounts of the user, also to those that are not open to you. You can only change rules of your accounts.")
	}
	return rs[i], nil
}

// konkreteRegel: what makes two requests to change a rule the same. Not its place, which another new rule moves.
func konkreteRegel(p rules.OwnChange) any { p.Behind = 0; return p }

func changeRulePruefen(c *aufruf, in *changeRuleIn) (*anfrage, error) {
	r, err := c.eigeneRegel(&in.ID)
	if err != nil {
		return nil, err
	}
	o := rules.OwnRule{Folder: r.Folder, Account: r.Account, In: r.In(), Conditions: r.Simple(), Suggest: r.Suggest}
	if in.Suggest != nil {
		o.Suggest = *in.Suggest
	}
	if o.Conditions == nil {
		return nil, errors.New("The user wrote this rule by hand and it says more than this tool can. Only they can change it; you can delete it, or create another one.")
	}
	if in.AllMails && len(in.Conditions) > 0 {
		return nil, errAlleMails
	} else if in.AllMails {
		o.Conditions = []rules.Condition{}
	} else if len(in.Conditions) > 0 {
		if o.Conditions, err = c.bedingungen(in.Conditions); err != nil {
			return nil, err
		}
	}
	if err := c.ziel(&o, in.Folder, in.NewFolder); err != nil {
		return nil, err
	}
	if in.Account = strings.TrimSpace(in.Account); in.Account != "" && in.AllAccounts {
		return nil, errors.New("Either account or all_accounts, not both.")
	} else if in.Account != "" || in.AllAccounts {
		o.Account = in.Account
	}
	if err := c.regelKonto(o.Account); err != nil {
		return nil, err
	}
	switch ort := strings.TrimSpace(in.In); {
	case ort != "" && in.InDefault:
		return nil, errors.New("Either applies_in or applies_in_inbox, not both.")
	case in.InDefault:
		o.In = ""
	case ort != "":
		if o.In, err = c.regelOrt(ort, o.Account); err != nil {
			return nil, err
		}
	case o.In != "" && o.Account != r.Account: // which may have no such folder
		if _, err := c.regelOrt(o.In, o.Account); err != nil {
			return nil, err
		}
	}
	if err := ortGrenzen(o, in.AlsoThere); err != nil {
		return nil, err
	}
	plan, err := c.s.Rules().PlanOwn(in.ID, o)
	if err != nil {
		return nil, err
	}
	if string(plan.Before) == string(plan.After) && !in.AlsoThere {
		return nil, errors.New("The rule is like that already.")
	}
	if err := zuSchwach(o); err != nil { // also if it was the user who made it so
		return nil, err
	}
	neu, err := c.ortGilt(plan)
	if err != nil {
		return nil, err
	}
	c.antrag = &regelAntrag{plan, in.AlsoThere}
	titel := lang.T("Regel ändern?")
	if plan.Folder != nil {
		titel = lang.T("Regel ändern und neuen Ordner anlegen?")
	}
	return &anfrage{Titel: titel, Kurz: lang.T("Regel ändern: ") + c.s.regelText(neu) + zusatz(plan.Folder, in.AlsoThere),
		Tresor: ortNeu(r, neu, in.AlsoThere), konkret: konkretAuchDa(konkreteRegel(plan), in.AlsoThere), konten: c.regelKonten(r.Account, o.Account)}, nil
}

var errRegelAnders = errors.New("The user changed or deleted this rule in the meantime, so nothing was done. Look at it with list_rules and make a new call if it is still needed.")

var errOrdnerDa = errors.New("There is a target folder of this name by now, so nothing was done. Name it as target_folder in a new call.")

func toolChangeRule(ctx context.Context, c *aufruf, _ changeRuleIn) (any, error) {
	antrag := c.antrag.(*regelAntrag)
	plan := antrag.change
	was := c.s.fassungText(plan.Before)
	vorher, err := c.s.Rules().OwnVersion(plan.Before)
	if err != nil {
		return nil, err
	}
	if err := c.regeln().ApplyOwn(plan); err != nil {
		if errors.Is(err, rules.ErrOwnChanged) {
			return nil, errRegelAnders
		}
		if errors.Is(err, rules.ErrFolderThere) {
			return nil, errOrdnerDa
		}
		return nil, err
	}
	rule, err := c.s.Rules().OwnVersion(plan.After)
	if err != nil {
		return nil, err
	}
	if string(plan.Before) == string(plan.After) { // only the mails that are there were wanted as well
		was = ""
	}
	text := c.s.regelText(rule) + zusatz(plan.Folder, antrag.auchDa)
	c.aenderung(lang.T("Regel geändert: ")+text, agents.Effect{Rule: &plan, Was: was}, false, lang.T("hat eine Regel geändert"), kuerze(text, meldungMax))
	return c.gespeichert(ctx, vorher, rule, plan.Folder, antrag.auchDa)
}

func deleteRulePruefen(c *aufruf, in *deleteRuleIn) (*anfrage, error) {
	r, err := c.eigeneRegel(&in.ID)
	if err != nil {
		return nil, err
	}
	plan, err := c.s.Rules().PlanDelete(in.ID)
	if err != nil {
		return nil, err
	}
	c.antrag = &regelAntrag{change: plan}
	return &anfrage{Titel: lang.T("Regel löschen?"), Kurz: lang.T("Regel löschen: ") + c.s.fassungText(plan.Before), konkret: konkreteRegel(plan), konten: c.regelKonten(r.Account)}, nil
}

func toolDeleteRule(_ context.Context, c *aufruf, in deleteRuleIn) (any, error) {
	plan := c.antrag.(*regelAntrag).change
	was := c.s.fassungText(plan.Before)
	if err := c.regeln().ApplyOwn(plan); err != nil {
		if errors.Is(err, rules.ErrOwnChanged) {
			return nil, errRegelAnders
		}
		return nil, err
	}
	c.aenderung(lang.T("Regel gelöscht: ")+was, agents.Effect{Rule: &plan}, false, lang.T("hat eine Regel gelöscht"), kuerze(was, meldungMax))
	return map[string]any{"deleted": in.ID, "note": "Mails it has moved stay where they are."}, nil
}

// --- Moving the mails of a dry run

type applyIn struct {
	DryRunID string `json:"dry_run_id" jsonschema:"from dry_run"`
}

func applyPruefen(c *aufruf, in *applyIn) (*anfrage, error) {
	in.DryRunID = strings.TrimSpace(in.DryRunID)
	d := c.s.agentProbelauf(c.agent.ID, in.DryRunID)
	if d == nil {
		return nil, errProbelauf
	}
	q := &anfrage{Tresor: true}
	n, konten := 0, []string{}
	for _, name := range d.names {
		if !c.scope.Account(name) {
			return nil, errors.New("This dry run includes an account that is no longer open to you. Make a new one.")
		}
		if m := d.plans[name].Moved; m > 0 {
			n += m
			q.konten = append(q.konten, name)
			konten = append(konten, fmt.Sprintf("%s (%s)", c.s.kontoName(name), zahl(m)))
		}
	}
	if n == 0 {
		return nil, errors.New("This dry run would move nothing, so there is nothing to apply.")
	}
	if err := c.s.pruefeKonten(d.names); err != nil {
		return nil, fuerAgenten(err)
	}
	c.antrag = &verschiebeAntrag{c.agent.ID, d.id}
	q.Titel, q.Kurz = lang.T("%s verschieben?", mailsZahl(n)), lang.T("%s verschieben", mailsZahl(n))
	q.postfaecher(konten, len(c.scope.Accounts()))
	q.zeile(lang.T("Probelauf"), d.expiresAt.Local().Format(lang.T("gültig bis 15:04 Uhr")))
	return q, nil
}

func wort(n int, eins, viele string) string {
	if n == 1 {
		return eins
	}
	return viele
}

// zahl with its thousands set apart: „1.234“, in English 1,234.
func zahl(n int) string {
	return lang.Number(n)
}

func mailsZahl(n int) string { return zahl(n) + " " + wort(n, lang.T("Mail"), lang.T("Mails")) }

// verschoben: what an apply job has moved, by account. Under s.mu.
func verschoben(j *job) (runs []agents.Run, n int) {
	for _, r := range j.Results {
		m, _ := r.(map[string]any)
		id, _ := m["runId"].(string)
		moved, _ := m["moved"].(int)
		if account, _ := m["account"].(string); id != "" && moved > 0 {
			runs = append(runs, agents.Run{Account: account, RunID: id, Mails: moved})
			n += moved
		}
	}
	return runs, n
}

// jobErgebnis says how a job ended. Under s.mu.
func (j *job) jobErgebnis() (status string, fehler bool) {
	switch j.Status {
	case "done":
		return "done", false
	case "cancelled":
		return "The user cancelled it before it was finished.", true
	}
	return "It stopped with an error: " + j.Error, true
}

func toolApply(ctx context.Context, c *aufruf, in applyIn) (any, error) {
	s := c.s
	c.zeige("Moving the mails")
	v, fertig, err := c.lauf(ctx, "apply|"+strings.TrimSpace(in.DryRunID), func() (func() (any, error), error) {
		j, _, err := s.startApply(anwenden{dryRunID: strings.TrimSpace(in.DryRunID), eigenerLauf: true, agent: c.agent.ID, wer: c.agent.Name, danach: func(j *job) {
			runs, n := verschoben(j)
			if n == 0 {
				return // the call says why
			}
			_, fehler := j.jobErgebnis()
			c.aenderung(lang.T("%s verschoben", mailsZahl(n)), agents.Effect{Runs: runs}, fehler, lang.T("hat %s verschoben", mailsZahl(n)), wort(len(runs), lang.T("Postfach "), lang.T("Postfächer "))+s.laufKonten(runs)+".")
		}})
		if errors.Is(err, errVorschauWeg) {
			return nil, errProbelauf
		}
		if err != nil {
			return nil, err
		}
		return func() (any, error) {
			<-j.done
			s.mu.Lock()
			defer s.mu.Unlock()
			type account struct {
				Account string `json:"account"`
				RunID   string `json:"run_id,omitempty"`
				Moved   int    `json:"moved"`
				Skipped int    `json:"skipped,omitempty"` // no longer in the inbox, or starred since
				Backup  any    `json:"in_backup,omitempty"`
			}
			out := []account{}
			for _, r := range j.Results {
				m := r.(map[string]any)
				a := account{Account: m["account"].(string), Moved: m["moved"].(int), Skipped: m["skipped"].(int), Backup: imBackupFuerAgent(m)}
				if a.Moved > 0 {
					a.RunID, _ = m["runId"].(string)
				}
				out = append(out, a)
			}
			status, fehler := j.jobErgebnis()
			if _, n := verschoben(j); fehler && n == 0 {
				return nil, errors.New(status + " Nothing was moved.")
			}
			return map[string]any{"status": status, "accounts": out}, nil
		}, nil
	})
	if err != nil {
		return nil, err
	}
	if !fertig {
		return map[string]any{"status": nochDabei}, nil
	}
	return v, nil
}

// imBackupFuerAgent: what became of the mails of a run in the backup, which search_mails goes by; nil if none was there.
func imBackupFuerAgent(result map[string]any) any {
	b, _ := result["backup"].(*backupErgebnis)
	if b == nil || *b == (backupErgebnis{}) {
		return nil
	}
	return struct {
		Moved int    `json:"moved"`
		Cold  int    `json:"only_in_second_copy,omitempty"` // they keep their folder
		Open  int    `json:"still_to_follow,omitempty"`     // that happens by itself
		Left  int    `json:"not_moved,omitempty"`
		Error string `json:"error,omitempty"`
	}{b.Moved, b.Cold, b.Open, b.Left, b.Error}
}

func (s *server) laufKonten(runs []agents.Run) string {
	names := []string{}
	for _, r := range runs {
		names = append(names, r.Account)
	}
	return s.kontoNamen(names)
}

// --- Earlier runs

type runsIn struct {
	Account string `json:"account,omitempty" jsonschema:"only this account (name from list_accounts). Left out: all of yours, and the user has to approve each"`
	Offset  int    `json:"offset,omitempty" jsonschema:"skip this many, for the next page"`
}

func runsPruefen(c *aufruf, in *runsIn) (*anfrage, error) {
	q := &anfrage{Titel: lang.T("Frühere Läufe ansehen?"), Kurz: lang.T("Läufe angesehen")}
	return q, c.konto(q, &in.Account)
}

// laufStarter: who started the runs of the sorter, as far as the run history goes back.
func (s *server) laufStarter() map[sorter.RunKey]Lauf {
	out := map[sorter.RunKey]Lauf{}
	for _, l := range s.laeufeListe() {
		for _, x := range l.Sort {
			if x.RunID != "" {
				out[sorter.RunKey{Account: x.Account, RunID: x.RunID}] = l
			}
		}
	}
	return out
}

func toolRuns(_ context.Context, c *aufruf, in runsIn) (any, error) {
	all, err := sorter.ListRuns(c.s.StateDir, 1<<30)
	if err != nil {
		return nil, err
	}
	type run struct {
		Account string `json:"account"`
		RunID   string `json:"run_id"` // the time it began
		Mails   int    `json:"mails"`
		By      string `json:"started_by,omitempty"`
		Undone  string `json:"undone_at,omitempty"`
	}
	out, starter := []run{}, c.s.laufStarter()
	konten := c.gewaehlt(in.Account)
	for _, r := range all {
		if !slices.Contains(konten, r.Account) || r.ByOwner > 0 { // the owner's own moves are nobody else's to undo
			continue
		}
		x := run{Account: r.Account, RunID: r.RunID, Mails: r.Count}
		switch l := starter[sorter.RunKey{Account: r.Account, RunID: r.RunID}]; l.Trigger {
		case "":
			if r.Between {
				x.By = "new mail"
			}
		case VonAgent:
			x.By = "agent " + l.Agent
		case VonZeitplan:
			x.By = "schedule"
		default:
			x.By = "user"
		}
		if r.Undone != nil {
			x.Undone = r.Undone.At
		}
		out = append(out, x)
	}
	page, next := seite(out, in.Offset)
	return mitNext(map[string]any{"total": len(out), "runs": page}, next), nil
}

type undoIn struct {
	Account string `json:"account" jsonschema:"account of the run"`
	RunID   string `json:"run_id" jsonschema:"run_id from apply_dry_run or list_runs"`
}

func undoKey(in undoIn) string {
	return "undo|" + strings.TrimSpace(in.Account) + "|" + strings.TrimSpace(in.RunID)
}

var errLaufZurueck = errors.New("This run has been undone already.")

// zurueckLauf: a run that can still be undone.
func (s *server) zurueckLauf(k sorter.RunKey) (*sorter.RunMails, error) {
	l, err := sorter.MailsOf(s.StateDir, []sorter.RunKey{k})
	if err != nil {
		return nil, err
	}
	switch {
	case len(l[0].Mails) == 0:
		return nil, errors.New("There is no such run in this account. list_runs shows them.")
	case l[0].Undone:
		return nil, errLaufZurueck
	}
	return l[0], nil
}

func undoPruefen(c *aufruf, in *undoIn) (*anfrage, error) {
	in.RunID = strings.TrimSpace(in.RunID)
	if strings.TrimSpace(in.Account) == "" || in.RunID == "" {
		return nil, errors.New("Name account and run_id. list_runs shows them.")
	}
	q := &anfrage{Tresor: true}
	if err := c.konto(q, &in.Account); err != nil {
		return nil, err
	}
	k := sorter.RunKey{Account: in.Account, RunID: in.RunID}
	l, err := c.s.zurueckLauf(k)
	if err != nil {
		return nil, err
	}
	if slices.ContainsFunc(l.Mails, sorter.MovedMail.ByOwner) {
		return nil, errors.New("The user moved this mail by hand. Only they take that back.")
	}
	if err := c.s.pruefeKonten([]string{in.Account}); err != nil {
		return nil, fuerAgenten(err)
	}
	wann := in.RunID
	if t, err := time.Parse(time.RFC3339Nano, in.RunID); err == nil {
		wann = t.Local().Format(lang.T("02.01.2006, 15:04"))
	}
	q.Titel = lang.T("Lauf vom %s rückgängig machen (%s)?", wann, mailsZahl(len(l.Mails)))
	q.Kurz = lang.T("Lauf vom %s rückgängig machen", wann)
	switch x := c.s.laufStarter()[k]; x.Trigger {
	case "":
	case VonAgent:
		q.zeile(lang.T("Gestartet von"), x.Agent)
	case VonZeitplan:
		q.zeile(lang.T("Gestartet"), lang.T("nach Zeitplan"))
	default:
		q.zeile(lang.T("Gestartet von"), lang.T("dir"))
	}
	c.antrag = &zurueckAntrag{k}
	return q, nil
}

func toolUndo(ctx context.Context, c *aufruf, in undoIn) (any, error) {
	s, k := c.s, sorter.RunKey{Account: strings.TrimSpace(in.Account), RunID: strings.TrimSpace(in.RunID)}
	c.zeige("Moving the mails back")
	v, fertig, err := c.lauf(ctx, undoKey(in), func() (func() (any, error), error) {
		l, err := s.zurueckLauf(k)
		if err != nil { // by the owner, while this waited
			return nil, err
		}
		n := len(l.Mails)
		var res sorter.UndoResult // written by the job before it ends
		j, _, err := s.startUndo(zuruecknehmen{laeufe: []sorter.RunKey{k}, wer: c.agent.Name,
			konto: func(_ sorter.RunKey, r sorter.UndoResult) { res = r },
			danach: func(j *job) {
				_, fehler := j.jobErgebnis()
				if fehler && res.Restored == 0 {
					return
				}
				satz := lang.T("%s: %s von %s zurückgeschoben.", s.kontoName(k.Account), zahl(res.Restored), mailsZahl(n))
				if l := len(res.Inbox); l > 0 {
					satz += lang.T(" Im Posteingang, weil es ihren ursprünglichen Ordner nicht mehr gibt: %s.", mailsZahl(l))
				}
				c.aenderung(lang.T("%s: %s von %s zurückgeschoben", c.eintrag.What, zahl(res.Restored), mailsZahl(n)),
					agents.Effect{Undone: true, Runs: []agents.Run{{Account: k.Account, RunID: k.RunID, Mails: res.Restored}}}, fehler,
					lang.T("hat einen Lauf rückgängig gemacht"), satz)
			}})
		if err != nil {
			return nil, err
		}
		return func() (any, error) {
			<-j.done
			s.mu.Lock()
			defer s.mu.Unlock()
			status, fehler := j.jobErgebnis()
			if fehler && res.Restored == 0 {
				return nil, errors.New(status + " Nothing was moved back.")
			}
			out := map[string]any{"status": status, "mails": n, "moved_back": res.Restored}
			if l := len(res.Inbox); l > 0 {
				out["moved_to_inbox"] = l
				out["inbox_note"] = "These are part of moved_back, but went into the inbox because the folder they came from no longer exists."
			}
			for _, r := range j.Results {
				if b := imBackupFuerAgent(r.(map[string]any)); b != nil {
					out["in_backup"] = b
				}
			}
			if res.Restored < n && !fehler {
				out["note"] = "The others have been moved elsewhere since, or have no Message-ID to find them by, and stay where they are."
			}
			return out, nil
		}, nil
	})
	if err != nil {
		return nil, err
	}
	if !fertig {
		return map[string]any{"status": nochDabei}, nil
	}
	return v, nil
}
