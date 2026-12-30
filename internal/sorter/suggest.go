package sorter

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"mail-tools/internal/jsonx"
	"mail-tools/internal/lang"
	"mail-tools/internal/rules"
)

// Mails to go through: those a run leaves in the inbox although it knows the folder, because the owner is to notice them first. Either
// their rule only suggests (rules.Rule.Suggest), then no run ever moves them, or a rule keeps them until they are read (rules.Rule.Waits). The
// overview shows them, and one click marks them as read and moves them (MoveSuggested).
//
// Only a run knows them, so each one writes them down here, in suggestions.json beside the logs, and the overview needs no mail server. An
// entry stays after the owner's word on it, until the next run: with Run if the mail was moved, so that it comes back when that is undone, with
// Kept if it is to stay in the inbox. Those with Kept stay for as long as the mail is there: no run moves it (ReadOrigins).

const suggestFile = "suggestions.json"

// ErrSuggestions: without that file nobody knows which mails the owner wants to keep in the inbox, so nothing is sorted either.
var ErrSuggestions = lang.Error("Die Liste der Mails zum Durchgehen (state/sorter/suggestions.json im Datenordner) ist nicht lesbar. Die Datei reparieren oder löschen, dann erneut versuchen.")

// Suggestion is a mail to go through.
type Suggestion struct {
	MessageID string `json:"messageId"`
	From      string `json:"from"`
	Subject   string `json:"subject"`
	At        string `json:"at"`              // when it arrived
	Source    string `json:"source"`          // where it lies
	Rule      string `json:"rule"`            // sorts it
	Key       string `json:"key"`             // the target of that rule
	Dest      string `json:"dest"`            // its folder on the server as the run saw it
	Read      bool   `json:"read,omitempty"`  // the rule moves it by itself once it is read
	Until     string `json:"until,omitempty"` // and not before that
	Kept      bool   `json:"kept,omitempty"`
	Run       string `json:"run,omitempty"`
}

type suggestions map[string][]Suggestion // by account

var suggestMu sync.Mutex

// readSuggestions: no file is an empty list. Call under suggestMu.
func readSuggestions(stateDir string) (suggestions, error) {
	b, err := os.ReadFile(filepath.Join(stateDir, suggestFile))
	if errors.Is(err, fs.ErrNotExist) {
		return suggestions{}, nil
	}
	var d struct{ Accounts suggestions }
	if err != nil || json.Unmarshal(b, &d) != nil {
		return nil, ErrSuggestions
	}
	if d.Accounts == nil {
		d.Accounts = suggestions{}
	}
	return d.Accounts, nil
}

// changeSuggestions never writes over a file it cannot read.
func changeSuggestions(stateDir, account string, change func([]Suggestion) []Suggestion) error {
	suggestMu.Lock()
	defer suggestMu.Unlock()
	all, err := readSuggestions(stateDir)
	if err != nil {
		return err
	}
	was := all[account]
	list := change(slices.Clone(was))
	if slices.Equal(was, list) {
		return nil
	}
	all[account] = list
	if len(list) == 0 {
		delete(all, account)
	}
	b, err := json.MarshalIndent(map[string]any{"accounts": all}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		return err
	}
	file := filepath.Join(stateDir, suggestFile)
	if err := os.WriteFile(file+".tmp", append(b, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(file+".tmp", file)
}

// RecordSuggestions writes down what the plan leaves for the owner to go through. A plan that did not read every folder where mails arrive
// changes nothing, one that looked only at new mails (PlanOptions.New) adds these.
func RecordSuggestions(stateDir string, p *Plan, conf Conf) error {
	sources := conf.Sources
	if sources == nil {
		sources = []string{inbox}
	}
	for _, s := range sources {
		if !p.Partial && !slices.ContainsFunc(p.Sources, func(x Source) bool { return sameFolder(x.Source, s) }) {
			return nil
		}
	}
	kept := map[string]bool{}
	for _, m := range p.Kept {
		if m.MessageID != nil {
			kept[*m.MessageID] = true
		}
	}
	fresh := map[string]bool{} // of a partial plan: the mails it adds. The others stay in the list, it has not looked at them
	for _, m := range slices.Concat(p.Suggest, p.Waiting) {
		if m.MessageID != nil {
			fresh[*m.MessageID] = true
		}
	}
	return changeSuggestions(stateDir, p.Account, func(was []Suggestion) []Suggestion {
		out, seen := []Suggestion{}, map[string]bool{}
		for _, x := range was {
			if x.Kept && kept[x.MessageID] || p.Partial && !fresh[x.MessageID] {
				out, seen[x.MessageID] = append(out, x), true
			}
		}
		add := func(m StayMail, rule string) {
			if m.MessageID == nil || m.Folder == "" || m.Key == "" || seen[*m.MessageID] {
				return // without an ID nobody finds it again
			}
			x := Suggestion{MessageID: *m.MessageID, From: m.From, Subject: m.Subject, Source: m.Source, Rule: rule, Key: m.Key, Dest: m.Folder, Read: m.Read}
			at := m.Arrived // after a move from another provider that is the day of the move, so the date in the mail counts if it is earlier
			if m.Date != nil && (at.IsZero() || m.Date.Before(at)) {
				at = *m.Date
			}
			if !at.IsZero() {
				x.At = at.UTC().Format(time.RFC3339)
			}
			if !m.Until.IsZero() {
				x.Until = m.Until.UTC().Format(time.RFC3339)
			}
			for _, o := range was { // said while the run was under way
				x.Kept = x.Kept || o.MessageID == x.MessageID && o.Kept
			}
			out, seen[x.MessageID] = append(out, x), true
		}
		for _, m := range p.Suggest {
			add(m, m.RuleID)
		}
		for _, m := range p.Waiting {
			if m.Read && m.Group == "" && !slices.Contains(p.GoneFolders, m.Folder) {
				add(m, m.Then)
			}
		}
		slices.SortStableFunc(out, func(a, b Suggestion) int { return cmp.Compare(b.At, a.At) })
		return out
	})
}

// Suggestions: the mails to go through now, by account, the newest first.
func Suggestions(stateDir string, now time.Time) (map[string][]Suggestion, error) {
	suggestMu.Lock()
	all, err := readSuggestions(stateDir)
	suggestMu.Unlock()
	if err != nil || len(all) == 0 {
		return nil, err
	}
	undone, err := UndoneRuns(stateDir)
	if err != nil {
		return nil, err
	}
	for account, list := range all {
		all[account] = slices.DeleteFunc(list, func(x Suggestion) bool {
			until, _ := time.Parse(time.RFC3339, x.Until)
			return x.Kept || x.Run != "" && !undone[account+"|"+x.Run] || until.After(now)
		})
	}
	return all, nil
}

// KeepSuggested: the owner wants these mails to stay in the inbox, or not any more.
func KeepSuggested(stateDir, account string, messageIDs []string, keep bool) error {
	return changeSuggestions(stateDir, account, func(list []Suggestion) []Suggestion {
		for i := range list {
			if slices.Contains(messageIDs, list[i].MessageID) {
				list[i].Kept = keep
			}
		}
		return list
	})
}

// keptSuggestions: the mails of KeepSuggested, with the folder they lie in.
func keptSuggestions(stateDir, account string) (map[string]string, error) {
	suggestMu.Lock()
	defer suggestMu.Unlock()
	all, err := readSuggestions(stateDir)
	out := map[string]string{}
	for _, x := range all[account] {
		if x.Kept {
			out[x.MessageID] = x.Source
		}
	}
	return out, err
}

// SortedAway is what MoveSuggested did: one run in the log.
type SortedAway struct {
	RunID   string
	Moved   []Suggestion
	Gone    int      // not in the inbox any more
	Starred int      // have a star by now, so they stay
	Dests   []string // on the server, each once
	Created []string // of these the new ones
	Layout  Layout
}

// MoveSuggested marks these mails as read and moves them where their rule wants them. It is one run in the log, under the IDs of these rules, so
// it is undone as a whole, and then those that were unread are so again. Mails that are not suggested (any more) are left out. After an
// error the result holds what was moved until then.
func MoveSuggested(ctx context.Context, c Client, stateDir, account string, conf Conf, messageIDs []string, targets rules.Folders) (r *SortedAway, err error) {
	open, err := Suggestions(stateDir, time.Now())
	if err != nil {
		return nil, err
	}
	mails := slices.DeleteFunc(open[account], func(x Suggestion) bool { return !slices.Contains(messageIDs, x.MessageID) })
	r = &SortedAway{Gone: len(messageIDs) - len(mails)}
	if len(mails) == 0 {
		return r, nil
	}
	folders, err := c.ListFolders(ctx)
	if err != nil {
		return r, err
	}
	r.RunID, r.Layout = NewRunID(), LayoutOf(folders)
	dests, create, delimiter := map[string]string{}, map[string]bool{}, ""
	for _, m := range mails { // all of them first: with one missing nothing moves
		if dests[m.Key] != "" {
			continue
		}
		target, ok := targets.Get(m.Key)
		if !ok {
			return r, ErrNoTarget
		}
		if dests[m.Key], create[m.Key], delimiter, err = resolveOne(folders, target, conf); err != nil {
			return r, err
		}
	}
	type group struct{ source, key string }
	var order []group
	by := map[group][]Suggestion{}
	for _, m := range mails {
		g := group{m.Source, m.Key}
		if by[g] == nil {
			order = append(order, g)
		}
		by[g] = append(by[g], m)
	}
	done := map[string]bool{} // no longer in the list, whatever became of them
	defer func() {
		moved := map[string]bool{}
		for _, m := range r.Moved {
			moved[m.MessageID] = true
		}
		noted := changeSuggestions(stateDir, account, func(list []Suggestion) []Suggestion {
			for i, x := range list {
				if moved[x.MessageID] {
					list[i].Run = r.RunID
				}
			}
			return slices.DeleteFunc(list, func(x Suggestion) bool { return done[x.MessageID] && !moved[x.MessageID] })
		})
		err = cmp.Or(err, noted)
	}()
	for _, g := range order {
		dest := dests[g.key]
		if sameFolder(g.source, dest) || !hasFolder(folders, g.source) {
			r.Gone += len(by[g])
			for _, m := range by[g] {
				done[m.MessageID] = true
			}
			continue
		}
		for batch := range slices.Chunk(by[g], moveBatch) {
			if err := ctx.Err(); err != nil {
				return r, err
			}
			ids := make([]string, len(batch))
			for i, m := range batch {
				ids[i] = m.MessageID
			}
			found, err := c.FindIDs(ctx, g.source, ids)
			if err != nil {
				return r, err
			}
			var all []uint32
			for _, uids := range found {
				all = append(all, uids...)
			}
			present := map[uint32]bool{}
			if len(all) > 0 {
				if _, present, err = c.Present(ctx, g.source, all); err != nil {
					return r, err
				}
			}
			var uids []uint32
			var moving []Suggestion
			at := map[string][]uint32{}
			for _, m := range batch {
				done[m.MessageID] = true
				switch at[m.MessageID] = slices.DeleteFunc(slices.Clone(found[m.MessageID]), func(u uint32) bool { return !present[u] || slices.Contains(uids, u) }); {
				case len(found[m.MessageID]) == 0:
					r.Gone++
				case len(at[m.MessageID]) == 0:
					r.Starred++
				default:
					uids, moving = append(uids, at[m.MessageID]...), append(moving, m)
				}
			}
			if len(moving) == 0 {
				continue
			}
			if create[g.key] {
				if err := c.CreateFolder(ctx, dest, delimiter); err != nil {
					return r, err
				}
				create[g.key], r.Created = false, append(r.Created, dest)
			}
			marked, err := c.MarkRead(ctx, g.source, uids)
			if err == nil {
				err = c.Move(ctx, g.source, uids, dest)
			}
			if err != nil {
				if len(marked) > 0 {
					c.MarkUnread(context.WithoutCancel(ctx), g.source, marked) // or a run would take them for seen
				}
				for _, m := range moving {
					delete(done, m.MessageID)
				}
				return r, err
			}
			var lines []*jsonx.Object
			for _, m := range moving {
				line := jsonx.NewObject().Set("runId", r.RunID).Set("account", account).Set("source", g.source).Set("dest", dest).
					Set("rule", m.Rule).Set("messageId", m.MessageID).Set("from", m.From).Set("subject", m.Subject).Set("suggested", true)
				if slices.ContainsFunc(at[m.MessageID], func(u uint32) bool { return slices.Contains(marked, u) }) {
					line.Set("markedRead", true)
				}
				lines = append(lines, line)
			}
			r.Moved = append(r.Moved, moving...)
			if !slices.Contains(r.Dests, dest) {
				r.Dests = append(r.Dests, dest)
			}
			if err := appendLines(stateDir, movesFile, lines); err != nil {
				return r, lang.Errorf("Die Mails sind verschoben, das Protokoll ließ sich aber nicht schreiben: %w", err)
			}
		}
	}
	return r, nil
}
