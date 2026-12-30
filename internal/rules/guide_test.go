package rules

import (
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"mail-tools/internal/jsonx"
)

// The user's agents copy from the guide: every example in it passes the check, on top of the supplied rules.
func TestGuide(t *testing.T) {
	for _, n := range []string{GuideFile, EnglishGuideFile} {
		t.Run(n, func(t *testing.T) { testGuide(t, n) })
	}
}

// Who changes one guide has to change the other: both have the same parts in the same order, and name the same keys and values.
func TestGuidesAlike(t *testing.T) {
	named := func(name string) (out []string) {
		b, err := fs.ReadFile(repoRules, name)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range regexp.MustCompile("`([a-zA-Z]+)`").FindAllStringSubmatch(string(b), -1) {
			out = append(out, m[1])
		}
		slices.Sort(out)
		return slices.Compact(out)
	}
	if g, e := named(GuideFile), named(EnglishGuideFile); !slices.Equal(g, e) {
		t.Errorf("%s names %v\n%s names %v", GuideFile, g, EnglishGuideFile, e)
	}

	part := regexp.MustCompile("^(#+ |```\\w*|\\| `[^`]+`|\\| ?|- |\\d+\\. )")
	placeholder := regexp.MustCompile("<[^>]+>|\"[^\"`]+\"") // „<Konto>“ and “<account>”, "laden" and "shop"
	parts := func(name string) (out []string) {
		b, err := fs.ReadFile(repoRules, name)
		if err != nil {
			t.Fatal(err)
		}
		for _, l := range strings.Split(string(clean(b)), "\n") {
			if p := part.FindString(l); p != "" {
				out = append(out, placeholder.ReplaceAllString(p, "<>"))
			}
		}
		return out
	}
	german, english := parts(GuideFile), parts(EnglishGuideFile)
	if len(german) < 50 {
		t.Fatalf("only %d parts", len(german))
	}
	for i := range min(len(german), len(english)) {
		if german[i] != english[i] {
			t.Fatalf("part %d: %q in %s, %q in %s", i+1, german[i], GuideFile, english[i], EnglishGuideFile)
		}
	}
	if len(german) != len(english) {
		t.Errorf("%d parts and %d", len(german), len(english))
	}
}

func testGuide(t *testing.T, name string) {
	repo := os.DirFS("../../rules")
	files, err := readFolder(repo)
	if err != nil {
		t.Fatal(err)
	}
	b, err := fs.ReadFile(repo, name)
	if err != nil {
		t.Fatal(err)
	}
	guide := string(clean(b))

	add := func(file, list string, x any) {
		o := mustParse(string(files[file])).(*jsonx.Object)
		o.Set(list, append(get(o, list).([]any), x))
		files[file] = Format(o)
	}
	rule := mustParse(`{ "rules": [] }`).(*jsonx.Object)
	seen := map[string]bool{}
	for _, m := range regexp.MustCompile("(?s)```json\n(.*?)```").FindAllStringSubmatch(guide, -1) {
		if strings.Contains(m[1], `"expect"`) {
			seen["cases"] = true
			cases := mustParse(string(files[CasesFile])).([]any)
			files[CasesFile] = Format(append(cases, mustParse("["+m[1]+"]").([]any)...))
			continue
		}
		o := mustParse(m[1]).(*jsonx.Object)
		switch {
		case get(o, "rules") != nil:
			seen["file"] = true
			files[fmt.Sprintf("common/06-guide-%d.json", len(files))] = Format(o)
		case get(o, "id") != nil:
			seen["rule"] = true
			rule.Set("rules", []any{o})
			files["common/98-guide.json"] = Format(rule)
		case get(o, "path") != nil:
			seen["folder"] = true
			add(FoldersFile, "folders", o)
			add(FoldersFile, "groups", mustParse(`{ "key": "guide", "name": "x", "text": "x", "folders": ["`+get(o, "key").(string)+`"] }`))
		case get(o, "name") != nil:
			seen["kind"] = true
			add(KindsFile, "kinds", o)
		default:
			t.Errorf("an example of nothing known: %s", m[1])
		}
	}
	if len(seen) != 5 {
		t.Errorf("examples: %v", seen)
	}
	ui := os.DirFS("../../packages/ui/public")
	if r := Inspect(files, repo, ui); r.Problems != nil || r.Failed != nil {
		t.Errorf("%v %v", r.Problems, r.Failed)
	}

	// The icons and colours it offers
	for prefix, sample := range map[string]string{"- `icon`: ": "icon", "- `color`: ": "color"} {
		_, rest, _ := strings.Cut(guide, prefix)
		rest, _, _ = strings.Cut(rest, ".")
		names := regexp.MustCompile("`([a-z]+)`").FindAllStringSubmatch(rest, -1)
		if len(names) < 9 {
			t.Errorf("%s: %v", sample, names)
		}
		for _, n := range names {
			f := Folder{Key: "x", Path: []string{"X"}, Icon: "ordner", Color: "blau"}
			if sample == "icon" {
				f.Icon = n[1]
			} else {
				f.Color = n[1]
			}
			if err := (Folders{f}).checkLook(ui); err != nil {
				t.Error(err)
			}
		}
	}
}
