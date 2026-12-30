package rules

import (
	"slices"
	"strings"
	"time"

	"mail-tools/internal/jsonx"
	"mail-tools/internal/versions"
)

// What helps to judge rules that have been there for a while.

// beginning: what a rule folder gets in its first hour counts as there from its beginning. The rules somebody had before come in with it.
const beginning = time.Hour

// EveryAt: all rules as they were at this time, or in the first version if the folder has none that old. nil without versions, or if that version cannot be
// read any more.
func (s Source) EveryAt(t time.Time) ([]*Rule, error) {
	if s.folder == nil || s.err != nil {
		return nil, s.err
	}
	repo, err := versions.Open(s.folder.dir)
	if err != nil {
		return nil, err
	}
	log, err := repo.Log(s.version, 1<<20)
	if err != nil || len(log) == 0 {
		return nil, err
	}
	if first := log[len(log)-1].At.Add(beginning); t.Before(first) {
		t = first
	}
	i := slices.IndexFunc(log, func(v versions.Version) bool { return !v.At.After(t) })
	if i < 0 { // the clock went back in between
		i = len(log) - 1
	}
	files, err := s.folder.version(repo, log[i].ID)
	if err != nil {
		return nil, err
	}
	out, err := s.folder.sourceOf(files).Every()
	if err != nil {
		return nil, nil // of a time when the format was another one
	}
	return out, nil
}

// Condition is when the rule applies, as text: two rules with the same one say the same, in whatever order.
func (r *Rule) Condition() string {
	return inOrder(r.When.JSON()) + "\x01" + strings.Join(slices.Sorted(slices.Values(r.Sources)), "\x00")
}

// inOrder: no order in a condition means anything, neither that of the keys nor that of a list.
func inOrder(v any) string {
	var parts []string
	switch t := v.(type) {
	case *jsonx.Object:
		for _, k := range t.Keys() {
			x, _ := t.Get(k)
			parts = append(parts, jsonx.Quote(k)+":"+inOrder(x))
		}
	case []any:
		for _, x := range t {
			parts = append(parts, inOrder(x))
		}
	default:
		return flat(v)
	}
	slices.Sort(parts)
	return "[" + strings.Join(parts, ",") + "]"
}

// Takes: mails from this folder of the account come to the rule.
func (r *Rule) Takes(source string) bool { return r.sourceAllowed(source) }
