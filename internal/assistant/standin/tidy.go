package standin

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// „Regeln optimieren“ by the script: a rule that never gets a mail goes, one without hits only if it names a year that is over, and before one that was often
// corrected comes a rule for the word the moved mails share, with the folder the user moved them to.

const tidyPrompt = "„Regeln optimieren“"

var (
	foundRule    = regexp.MustCompile(`^- (\S+) · (\S+) · (\S+) · (.*)$`)
	foundLog     = regexp.MustCompile(`reaches back (\d+) days`)
	foundMoved   = regexp.MustCompile(`sorted (\d+), moved again (\d+): \d+ to „([^“]+)“`)
	foundQuiet   = regexp.MustCompile(`AGAINST SPAM OR FRAUD, without hits: (\d+)`)
	foundSorted  = regexp.MustCompile(`sorted (\d+)`)
	foundExample = regexp.MustCompile(`^    (.+?) <([^>\s]+)>: „(.*)“ → „([^“]+)“$`)
	year         = regexp.MustCompile(`\b20\d\d\b`)
	word         = regexp.MustCompile(`\pL{4,}`)
	quoted       = regexp.MustCompile(`„([^“]+)“`)
)

type found struct {
	id, file, says string
	lines          []string // what the findings tell of it
}

// findings reads the lists out of the answer of rule_findings, by the first words of their headings.
func findings(text string) map[string][]found {
	out, list := map[string][]found{}, ""
	for _, line := range strings.Split(text, "\n") {
		if head, ok := strings.CutPrefix(line, "== "); ok {
			list = head
			continue
		}
		if line == "" {
			list = ""
		}
		if list == "" {
			continue
		}
		if m := foundRule.FindStringSubmatch(line); m != nil {
			out[list] = append(out[list], found{id: m[1], file: m[2], says: m[4]})
		} else if n := len(out[list]); n > 0 {
			out[list][n-1].lines = append(out[list][n-1].lines, line)
		}
	}
	return out
}

// about: what a rule is about, for the user.
func about(f found) string {
	if m := quoted.FindStringSubmatch(f.says); m != nil {
		return m[1]
	}
	return strings.TrimPrefix(f.id, "eigene:")
}

func (r *run) tidy() error {
	if err := r.say(t("Ich sehe mir an, was deine Regeln bisher getan haben.",
		"I’m looking at what your rules have done so far.")); err != nil {
		return err
	}
	text, err := r.call("rule_findings", map[string]any{})
	if err != nil {
		return err
	}
	since := t("Das Protokoll sagt dazu nichts",
		"The log says nothing about it")
	if m := foundLog.FindStringSubmatch(text); m != nil {
		since = fmt.Sprintf(t("Das Protokoll reicht %s Tage zurück", "The log goes back %s days"), m[1])
	}
	var said []string
	lists := findings(text)
	for _, head := range slices.Sorted(maps.Keys(lists)) {
		for _, f := range lists[head] {
			all := strings.Join(f.lines, "\n")
			n := "0"
			if m := foundSorted.FindStringSubmatch(all); m != nil {
				n = m[1]
			}
			switch {
			case strings.HasPrefix(head, "OFTEN CORRECTED"):
				s, err := r.correct(f, all)
				if err != nil {
					return err
				}
				if s != "" {
					said = append(said, s)
				}
			case strings.HasPrefix(head, "NEVER GETS A MAIL"):
				if _, err := r.call("delete_rule", map[string]any{"id": f.id, "file": f.file}); err != nil {
					return err
				}
				said = append(said, fmt.Sprintf(t("- **Doppelt:** Die Regel für „%s“ hat %s Mails sortiert, weil eine andere vor ihr alle nimmt. Sie kommt weg, für dich ändert sich nichts.",
					"- **Doubled:** The rule for “%s” sorted %s mails, because another one before it takes them all. It goes, and nothing changes for you."), about(f), n))
			case strings.HasPrefix(head, "WITHOUT HITS for"):
				y := year.FindString(f.says)
				if was, _ := strconv.Atoi(y); was == 0 || was >= time.Now().Year() {
					continue // no hits alone prove nothing
				}
				if _, err := r.call("delete_rule", map[string]any{"id": f.id, "file": f.file}); err != nil {
					return err
				}
				said = append(said, fmt.Sprintf(t("- **Ohne Treffer:** Die Regel für „%s“ hat %s Mails sortiert, und %s ist vorbei. Sie kommt weg.",
					"- **No hits:** The rule for “%s” sorted %s mails, and %s is over. It goes."), about(f), n, y))
			}
		}
	}
	if len(said) == 0 {
		return r.say(t("Deine Regeln sind aufgeräumt: keine ist doppelt, und keine wurde oft korrigiert. Ich habe nichts geändert. ",
			"Your rules are tidy: none is doubled, and none was corrected often. I have changed nothing. ") + since + ".")
	}
	if err := r.try(); err != nil {
		return err
	}
	if m := foundQuiet.FindStringSubmatch(text); m != nil {
		since += ". " + m[1] + t(" Regeln gegen Spam und Betrug hatten keine Treffer. Die habe ich gelassen: Dass sie still sind, ist gut",
			" rules against spam and fraud had no hits. I left them: it is good that they are quiet")
	}
	return r.say(t("Das schlage ich vor:\n",
		"This is what I suggest:\n") + strings.Join(said, "\n") + "\n\n" + since + ".\n\n" +
		t("Unter „Regel-Entwurf“ siehst du alles mit Zahlen und entscheidest.",
			"Under “Rule draft” you see it all with numbers, and decide."))
}

// correct puts a rule before f. It says nothing if the moved mails have no word in common.
func (r *run) correct(f found, all string) (string, error) {
	n := foundMoved.FindStringSubmatch(all)
	shared, address, name := "", "", ""
	var words []string
	for _, l := range f.lines {
		m := foundExample.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		has := word.FindAllString(m[3], -1)
		if address == "" {
			words, name, address = has, strings.Trim(m[1], `'" `), m[2]
		} else {
			words = slices.DeleteFunc(words, func(w string) bool { return !slices.Contains(has, w) })
		}
	}
	if n == nil || len(words) == 0 {
		return "", nil
	}
	shared = words[0]
	folders, err := r.call("folders", map[string]any{})
	if err != nil {
		return "", err
	}
	key := ""
	for _, l := range strings.Split(folders, "\n") {
		if part := strings.Split(l, " · "); len(part) > 1 && part[1] == n[3] {
			key = part[0]
			break
		}
	}
	if key == "" {
		return "", errors.New("no target is called " + n[3])
	}
	b, err := os.ReadFile(filepath.Join(r.job.Dir, filepath.FromSlash(f.file)))
	if err != nil {
		return "", err
	}
	var file map[string]json.RawMessage // so that the other rules stay as they are written
	var rules []json.RawMessage
	if err := json.Unmarshal(b, &file); err != nil {
		return "", err
	}
	if err := json.Unmarshal(file["rules"], &rules); err != nil {
		return "", err
	}
	type entry struct {
		ID     string                     `json:"id"`
		Folder string                     `json:"folder"`
		When   map[string]json.RawMessage `json:"when"`
	}
	var old entry
	i := slices.IndexFunc(rules, func(x json.RawMessage) bool {
		old = entry{}
		return json.Unmarshal(x, &old) == nil && old.ID == f.id
	})
	if i < 0 {
		return "", errors.New(f.file + " has no rule " + f.id)
	}
	if old.When["subject"] != nil {
		return "", errors.New("the script cannot narrow down this rule")
	}
	left := old.Folder
	old.When["subject"], _ = json.Marshal(shared)
	before, err := json.Marshal(entry{f.id + "-" + slug(shared, "-"), key, old.When})
	if err != nil {
		return "", err
	}
	if file["rules"], err = json.Marshal(slices.Insert(rules, i, json.RawMessage(before))); err != nil {
		return "", err
	}
	if err := r.file(f.file, file); err != nil {
		return "", err
	}
	if !strings.HasPrefix(f.id, "eigene:") { // the cases leave out the own rules
		if _, err := r.call("add_cases", map[string]any{"cases": []map[string]any{
			{"from": name + " <" + address + ">", "subject": "Erfunden: " + shared + " im Mai", "expect": key},
			{"note": "Das Übrige bleibt bei der Regel danach", "from": name + " <" + address + ">", "subject": "Erfunden: Neues im Mai", "expect": left},
		}}); err != nil {
			return "", err
		}
	}
	return fmt.Sprintf(t("- **Oft korrigiert:** Die Regel für „%s“ hat %s Mails sortiert, %s davon hast du danach verschoben, alle mit „%s“ im Betreff. Die kommen künftig gleich nach „%s“.",
		"- **Often corrected:** The rule for “%s” sorted %s mails, and you moved %s of them afterwards, all with “%s” in the subject. From now on these go straight to “%s”."),
		about(f), n[1], n[2], shared, n[3]), nil
}
