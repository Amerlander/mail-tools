package server

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"mail-tools/internal/lang"
	"mail-tools/internal/rules"
)

// --- „Regeln optimieren“: what the assistant gets to know about the rules that apply (regelbefund.go), and how it takes one out of the draft.

const (
	befundListe     = 40 // rules under one heading
	befundBeispiele = 4  // mails of a corrected rule
	befundSatz      = 220
)

type befundIn struct {
	Offset int `json:"offset,omitempty" jsonschema:"skip this many of every list, for the next page"`
}

// toolBefund tells the findings, those that lead somewhere first. Rules without hits that say nothing are only counted.
func toolBefund(ctx context.Context, c *laufAufruf, in befundIn) (string, error) {
	c.l.schritt(lang.T("Zählt, was deine Regeln sortiert haben und was du danach verschoben hast"))
	x, err := c.s.regelBefunde(ctx, c.scope.Accounts(), nil)
	if err != nil {
		return "", err
	}
	var oft, einmal, doppelt, still, neu, spam, mit, ohne, anders, stumm []*regelBefund
	for _, b := range x.regeln {
		if b.hand > 1 {
			oft = append(oft, b)
		} else if b.hand == 1 {
			einmal = append(einmal, b)
		}
		switch {
		case b.verdeckt():
			doppelt = append(doppelt, b)
		case !b.log:
			stumm = append(stumm, b)
		case b.anderswo && b.n == 0:
			anders = append(anders, b)
		case !b.still():
		case b.spam:
			spam = append(spam, b)
		case b.neu:
			neu = append(neu, b)
		case b.quelle == rules.Supplied:
			mit = append(mit, b)
		default:
			still = append(still, b)
		}
		if b.n == 0 {
			ohne = append(ohne, b)
		}
	}
	slices.SortStableFunc(oft, func(a, b *regelBefund) int { return b.hand - a.hand })
	ziele := c.s.zielNamen()

	var b strings.Builder
	fmt.Fprintf(&b, "%d rules apply, %d of them have sorted nothing so far.\n", len(x.regeln), len(ohne))
	if x.since.IsZero() {
		b.WriteString("THE LOG has no sorted mails of these accounts. So nothing can be said about hits.\n")
	} else {
		fmt.Fprintf(&b, "THE LOG reaches back %d days, to %s. It knows what Mail-Tools sorted and what the user moved again inside Mail-Tools, not what they moved in their mail program.\n", x.tage(), tag(x.since))
		if time.Since(x.since) < befundRuhe {
			b.WriteString("That is short: no hits in this time proves hardly anything.\n")
		}
	}
	if x.ohneBackup {
		b.WriteString("THE BACKUP could not be asked, there is no search index. So whether mails would fit a rule without hits is not known.\n")
	} else if x.gesichert > 0 {
		fmt.Fprintf(&b, "THE BACKUP: the newest %d mails were looked through for the rules without hits.\n", x.gesichert)
	}
	b.WriteString("A rule: id · file · target · what it says\n")

	liste := func(kopf string, list []*regelBefund, zeile func(*regelBefund) string) {
		if len(list) == 0 {
			return
		}
		fmt.Fprintf(&b, "\n== %s: %d\n", kopf, len(list))
		from := min(max(in.Offset, 0), len(list))
		to := min(from+befundListe, len(list))
		for _, r := range list[from:to] {
			fmt.Fprintf(&b, "- %s · %s · %s · %s\n    %s\n", r.rule.ID, r.rule.At, r.rule.Folder, kuerze(satzText(r.rule.Sentence()), befundSatz), zeile(r))
			if r.rule.Note != "" {
				fmt.Fprintf(&b, "    note: %s\n", kuerze(r.rule.Note, befundSatz))
			}
		}
		if to < len(list) {
			fmt.Fprintf(&b, "… %d more, offset %d\n", len(list)-to, to)
		}
	}
	liste("OFTEN CORRECTED, the user has moved mails of the rule again", oft, func(r *regelBefund) string {
		var nach []string
		for _, dest := range nachZahl(r.handNach) {
			nach = append(nach, fmt.Sprintf("%d to „%s“", r.handNach.Get(dest), zeileText(ziele.wort(dest), 120)))
		}
		text := fmt.Sprintf("sorted %d, moved again %d: %s", r.n, r.hand, strings.Join(nach, ", "))
		n, leute := 0, 0
		for _, m := range slices.Backward(r.beispiele) {
			if !c.scope.Folder(m.Account, m.ByHand.Dest) { // what the user put into spam or trash is none of its business
				continue
			}
			_, address := absenderAdresse(m.From)
			if _, domain, _ := strings.Cut(address, "@"); rules.Freemail(domain) { // who they are stays here, as in senders
				leute++
				continue
			}
			if n++; n > befundBeispiele {
				break
			}
			if n == 1 {
				text += "\n    " + assistentFremd
			}
			text += fmt.Sprintf("\n    %s: „%s“ → „%s“", zeileText(m.From, 90), zeileText(m.Subject, themaMax), zeileText(ziele.wort(m.ByHand.Dest), 120))
		}
		if leute > 0 {
			text += fmt.Sprintf("\n    (%d from private addresses, not shown)", leute)
		}
		return text
	})
	liste("NEVER GETS A MAIL, an earlier rule takes them all", doppelt, func(r *regelBefund) string {
		text := sortiertText(r) + ". "
		if g := r.gleich; g != nil {
			return text + fmt.Sprintf("Says the same as the earlier rule %s (%s), which sorts to %s", g.ID, g.At, g.Folder)
		}
		var wer []string
		for _, id := range nachZahl(r.genommen) {
			wer = append(wer, fmt.Sprintf("%s takes %d", id, r.genommen.Get(id)))
		}
		return text + backupText(r) + ": " + strings.Join(wer, ", ")
	})
	liste("WITHOUT HITS for two months or more", still, func(r *regelBefund) string { return sortiertText(r) + ". " + backupText(r) })
	liste("WITHOUT HITS, but new or changed within two months: too early to tell", neu, func(r *regelBefund) string { return sortiertText(r) })
	if len(einmal) > 0 {
		var ids []string
		for _, r := range einmal {
			ids = append(ids, r.rule.ID)
		}
		fmt.Fprintf(&b, "\nCorrected a single time, which means nothing: %s\n", strings.Join(ids, ", "))
	}
	if len(spam) > 0 {
		fmt.Fprintf(&b, "\nAGAINST SPAM OR FRAUD, without hits: %d. Quiet is how they should be. That is no reason to take one out.\n", len(spam))
	}
	if len(mit) > 0 {
		fmt.Fprintf(&b, "\nSUPPLIED with Mail-Tools and without hits: %d. They are for senders this user does not have (yet), and do no harm. Leave them.\n", len(mit))
	}
	if len(anders) > 0 {
		fmt.Fprintf(&b, "\nUsed in an account you may not see: %d. Leave them.\n", len(anders))
	}
	if len(stumm) > 0 {
		fmt.Fprintf(&b, "\nNot in the log, so nothing is known of their hits: %d that keep mails in the inbox or belong to a group that is switched off.\n", len(stumm))
	}
	if len(oft)+len(doppelt)+len(still) == 0 {
		b.WriteString("\nThere is nothing to tidy up.\n")
	}
	return b.String(), nil
}

func tag(t time.Time) string { return t.Local().Format("2006-01-02") }

func sortiertText(r *regelBefund) string {
	if r.n == 0 {
		return "sorted 0"
	}
	return fmt.Sprintf("sorted %d, the last on %s", r.n, tag(r.last))
}

func backupText(r *regelBefund) string {
	switch {
	case r.rule.UsesBody():
		return "Goes by the text of mails, so the backup was not asked"
	case !r.geprueft:
		return "The backup was not asked"
	case r.passt == 0 && !r.mehr:
		return "In the backup no mail fits"
	case r.mehr:
		return fmt.Sprintf("In the backup more than %d mails may fit; of the newest, %d do and it would take %d of them", befundProbe, r.passt, r.siegt)
	}
	return fmt.Sprintf("In the backup %d mails fit, of which it would take %d", r.passt, r.siegt)
}

type regelWegIn struct {
	ID    string `json:"id"`
	File  string `json:"file,omitempty" jsonschema:"only if there are several with this id"`
	Asked bool   `json:"asked,omitempty" jsonschema:"the user has asked in their own words that this very rule goes"`
}

// toolRegelWeg takes a rule out of the draft, with the cases only it was there for.
func toolRegelWeg(ctx context.Context, c *laufAufruf, in regelWegIn) (string, error) {
	d, err := c.entwurf()
	if err != nil {
		return "", err
	}
	t, err := d.Try(nil)
	if err != nil {
		return "", err
	}
	if t.Problems != nil {
		return "", fmt.Errorf("The draft does not load, correct that first: %w", t.Problems[0])
	}
	alle, err := t.Source.Every()
	if err != nil {
		return "", err
	}
	var rule *rules.Rule
	for _, r := range alle {
		if r.ID != in.ID || in.File != "" && r.At != in.File {
			continue
		}
		if rule != nil {
			return "", fmt.Errorf("There are several rules %q. Say which file: %s or %s.", in.ID, rule.At, r.At)
		}
		rule = r
	}
	if rule == nil {
		return "", fmt.Errorf("The draft has no rule %q.", in.ID)
	}
	spam, err := gegenSpam(t.Source)
	if err != nil {
		return "", err
	}
	if spam(rule.Folder) && !in.Asked {
		x, err := c.s.regelBefunde(ctx, c.scope.Accounts(), func(r *rules.Rule) bool { return r.ID == rule.ID && r.At == rule.At })
		if err != nil {
			return "", err
		}
		if len(x.regeln) > 0 && x.regeln[0].gleich == nil { // not one of the draft itself, and no other says the same
			return "", errors.New("This rule is against spam or fraud. That it sorts nothing is no reason to take it out: it may be right and quiet. Leave it, or correct it if it catches the wrong mails.")
		}
	}
	faelle := 0
	if err := c.s.entwurf.box.Edit(func(t *rules.Tried, dir string) (string, error) {
		p, err := t.EditRule(dir, rules.RuleEdit{Do: rules.DeleteRule, At: rule.At, ID: rule.ID})
		if p.Gone {
			faelle = len(p.Cases)
		}
		return "", err
	}); err != nil {
		return "", err
	}
	c.l.schritt(lang.T("Nimmt eine Regel aus dem Entwurf"))
	return fmt.Sprintf("The rule %s is out of the draft, and %d cases that were there for it. Now check_draft.", rule.ID, faelle), nil
}

// spamRegelnWeg: rules against spam or fraud that apply today and are gone or switched off in the draft, though no other says the same.
func (s *server) spamRegelnWeg(neu rules.Source) ([]string, error) {
	heute := s.Rules()
	spam, err := gegenSpam(heute)
	if err != nil {
		return nil, err
	}
	vorher, err := heute.Every()
	if err != nil {
		return nil, err
	}
	nachher, err := neu.Every()
	if err != nil {
		return nil, err
	}
	da := map[string]bool{}
	for _, r := range nachher {
		if !r.Disabled {
			da[r.ID], da["\x00"+r.Condition()] = true, true
		}
	}
	var out []string
	for _, r := range vorher {
		if spam(r.Folder) && !r.Disabled && !da[r.ID] && !da["\x00"+r.Condition()] {
			out = append(out, r.ID)
		}
	}
	return out, nil
}

// auftragOptimieren is for „Regeln optimieren“.
const auftragOptimieren = `The user has clicked „Regeln optimieren“: go through the rules that apply and tidy up. Begin with rule_findings, not with senders. Mail-Tools has counted everything there is to count; you judge what it means and what to do.
- OFTEN CORRECTED: the rule does something the user does not want. Look at which mails they moved and where to, and correct the rule so that those go there from now on: leave them out of it by their subject, change its target, or put a rule before it. Do not take it out if most of its mails were right. If you do not see what the moved mails have in common, ask.
- NEVER GETS A MAIL: it says the same as an earlier rule or less. Take it out (delete_rule). If the two sort to different folders, the earlier one is what happens today: keep that, and say so.
- WITHOUT HITS: this proves little. Take a rule out only if you can also say why it will not be needed again, for example an event or a year that is over, or a sender that has not written for very long; the shorter the log, the less counts. Otherwise leave it, or ask the user about it in one question.
- Rules against spam and fraud: never take one out because it is quiet. Supplied rules without hits stay, too.
- Change nothing else: no new rules for other senders and no new folders, that is what the other buttons are for.
Corrected rules get cases (add_cases) that show the difference; not those in eigene-regeln.json, which the cases leave out: look at dry_run_mails for them. Change only the lines that have to change, the rest of a file stays as it is. Take rules out with delete_rule, not in the files: their cases go with them. Then check_draft and dry_run.
In your last message name every rule you changed or took out, by what it is about and not by its id, each with its numbers from rule_findings: how many mails it sorted, how many of them the user moved again, how far back the log goes. Then what you left alone on purpose, in one sentence. If there is nothing to tidy up, say so and change nothing.`
