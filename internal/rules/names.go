package rules

import (
	"bytes"
	"regexp"
	"slices"
	"strings"
	"sync"

	"mail-tools/internal/lang"
	"mail-tools/internal/versions"
)

// Rules by their ID, in words: a run and a title in the history know no more of a rule than that, and the rule may have been deleted since.

// Named is a rule by its ID.
type Named struct {
	Label string
	Gone  bool   // there is no such rule any more: this is what it was called last
	Says  string // about a mail it matches (Rule.Says), empty if it says nothing
}

// Names says what these rules are called: as they are in s, else in others (a draft), else in the last version that had them. An ID nobody
// knows is left out.
func (s Source) Names(ids []string, others ...Source) map[string]Named {
	out := map[string]Named{}
	missing := slices.Clone(ids)
	for _, src := range append([]Source{s}, others...) {
		if len(missing) == 0 {
			break
		}
		all, err := src.Every()
		if err != nil {
			continue
		}
		for _, r := range all {
			if slices.Contains(missing, r.ID) {
				out[r.ID] = Named{Label: r.Label(), Says: r.Says.String()}
				missing = slices.DeleteFunc(missing, func(id string) bool { return id == r.ID })
			}
		}
	}
	if len(missing) == 0 || s.folder == nil {
		return out
	}
	for id, r := range s.folder.gone(missing) {
		out[id] = Named{Label: r.Label(), Gone: true, Says: r.Says.String()}
	}
	return out
}

// seen keeps what was looked up in older versions: they never change.
var seen = struct {
	sync.Mutex
	rules  map[[3]string]*Rule // folder, tip, ID; nil: no version has it
	titles map[[3]string]string
}{rules: map[[3]string]*Rule{}, titles: map[[3]string]string{}}

// gone finds rules in the versions, each in the newest one that has it.
func (f *folder) gone(ids []string) map[string]*Rule {
	out := map[string]*Rule{}
	repo, err := versions.Open(f.dir)
	if err != nil {
		return out
	}
	tip, err := repo.Tip()
	if err != nil {
		return out
	}
	seen.Lock()
	defer seen.Unlock()
	var left []string
	for _, id := range ids {
		if r, ok := seen.rules[[3]string{f.dir, string(tip), id}]; !ok {
			left = append(left, id)
		} else if r != nil {
			out[id] = r
		}
	}
	if left == nil {
		return out
	}
	log, _ := repo.Log(tip, historyMax)
	for _, v := range log {
		files, err := f.version(repo, v.ID)
		if err != nil {
			break
		}
		left = slices.DeleteFunc(left, func(id string) bool {
			r := f.ruleIn(files, id)
			if r != nil {
				out[id], seen.rules[[3]string{f.dir, string(tip), id}] = r, r
			}
			return r != nil
		})
		if len(left) == 0 {
			break
		}
	}
	for _, id := range left {
		seen.rules[[3]string{f.dir, string(tip), id}] = nil
	}
	return out
}

// ruleIn finds a rule in a version, nil if it is not there or cannot be read. Only a file with that ID in it is compiled.
func (f *folder) ruleIn(files memFS, id string) *Rule {
	names := []string{}
	for n, b := range files {
		if (n == OwnFileName || strings.Contains(n, "/")) && bytes.Contains(b, []byte(`"`+id+`"`)) {
			names = append(names, n)
		}
	}
	slices.Sort(names)
	for _, n := range names {
		if r := f.ruleAt(files, n, id); r != nil {
			return r
		}
	}
	return nil
}

func (f *folder) ruleAt(files memFS, file, id string) *Rule {
	x, err := f.sourceOf(files).readRules(file, files[file])
	if err != nil {
		return nil
	}
	if i := x.index(id); i >= 0 {
		return x.rules[i]
	}
	return nil
}

// --- Titles of versions from before there were labels, in both languages: „Regel ausgeschaltet: server-proxmox“, also in brackets behind
// „Zurückgeholt: Stand vom …“, and „Entwurf: Regel „server-proxmox“ gelöscht“. An own rule was called by what it looks for if it had that.
var (
	reTitleOne = regexp.MustCompile(`((?:Regel (?:ausgeschaltet|eingeschaltet|gelöscht|geändert)|Neue Regel|Rule (?:switched off|switched on|deleted|changed)|New rule): )` +
		`([\pL\pN_:-]+)($| \(|\))`)
	reTitleDraft = regexp.MustCompile(`(Regel|Rule) [„“]([^“”]+)[“”]( (?:neu|gelöscht|ausgeschaltet|eingeschaltet|new|deleted|switched off|switched on)\b)?`)
)

// titlesInWords puts the label of the rule where a title of log has its ID. The rule is as that version has it, or the one before if it was deleted.
func (f *folder) titlesInWords(repo *versions.Repo, log []versions.Version) {
	files := map[versions.ID]memFS{}
	at := func(i int) memFS {
		if i >= len(log) {
			return nil
		}
		if files[log[i].ID] == nil {
			files[log[i].ID], _ = f.version(repo, log[i].ID)
		}
		return files[log[i].ID]
	}
	for i := range log {
		title := log[i].Title
		if !reTitleOne.MatchString(title) && !reTitleDraft.MatchString(title) {
			continue
		}
		key := [3]string{f.dir, string(log[i].ID), lang.T("Regel")}
		seen.Lock()
		words, ok := seen.titles[key]
		seen.Unlock()
		if !ok {
			words = inWords(title, func(id string, nested bool) *Rule {
				for _, id := range []string{id, OwnPrefix + id} {
					for _, j := range []int{i, i + 1} {
						if r := f.ruleIn(at(j), id); r != nil {
							return r
						}
					}
				}
				if nested { // about a version further back
					return f.gone([]string{id})[id]
				}
				return nil
			})
			seen.Lock()
			seen.titles[key] = words
			seen.Unlock()
			delete(files, log[i].ID) // only the one before is needed again
		}
		log[i].Title = words
	}
}

func inWords(title string, find func(id string, nested bool) *Rule) string {
	var b strings.Builder
	end := 0
	for _, m := range reTitleOne.FindAllStringSubmatchIndex(title, -1) {
		if r := find(title[m[4]:m[5]], m[0] > 0); r != nil {
			what := lang.Word(strings.TrimSuffix(title[m[2]:m[3]], ": ")) // in the language of the label
			b.WriteString(title[end:m[2]] + what + ": " + r.about())
			end = m[5]
		}
	}
	title, end = b.String()+title[end:], 0
	b.Reset()
	for _, m := range reTitleDraft.FindAllStringSubmatchIndex(title, -1) {
		if r := find(title[m[4]:m[5]], !strings.HasPrefix(title[:m[0]], "Entwurf: ") && !strings.HasPrefix(title[:m[0]], "Draft: ")); r != nil {
			how := "geändert" // the title says nothing about it then
			if m[6] >= 0 {
				how = title[m[6]+1 : m[7]]
			} else if title[m[2]:m[3]] == "Rule" {
				how = "changed"
			}
			b.WriteString(title[end:m[3]] + " " + how + " (" + r.about() + ")")
			end = m[1]
		}
	}
	return b.String() + title[end:]
}
