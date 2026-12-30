// Package langcheck holds the Go source against its English texts, for cmd/texts and the test of the texts. It is a package of its own, so that the
// program does not carry a Go parser.
package langcheck

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"mail-tools/internal/lang"
)

// What nobody reads in the interface: tools for the terminal and for building, tests, the stand-in of the demo
var skip = regexp.MustCompile(`^(?:cmd/(?:build|demo|release|rules|shots|texts)|cmd/mail-tools/(?:check|sort|regeln|rules)\.go|internal/(?:backup/measure|rules/install)\.go|site|` +
	`internal/(?:lang|nodegold|mailparse|jsonx|filetext|assistant/standin|\w+/\w+test))(?:/|$)`)

// Looks German: a letter only German has, or a word that is in most of its sentences
var reGerman = regexp.MustCompile(`[äöüßÄÖÜ„]|(?i)(?:^|\s)(?:der|die|das|nicht|ist|und|oder|mit|wird|kein|keine|ein|eine|zum|zur|auf|aus|bei|noch|nur)(?:\s|$)`)

// What a model reads is English, with „…“ around the names it hears about
var reEnglish = regexp.MustCompile(`(?i)\b(?:the|to|mails for|subject|for)\b`)

var reWord = regexp.MustCompile(`\pL{2}`)

type literal struct {
	file, text string
	line       int
	said       bool // stands in lang.T(…) or its like
	code       bool // compared, looked up or searched for
}

// Go checks the source below root (the repository) against the catalog internal/lang/en.json.
func Go(root string) (r lang.Report, err error) {
	b, err := os.ReadFile(filepath.Join(root, "internal", "lang", "en.json"))
	if err != nil {
		return r, err
	}
	var texts map[string]string
	if err := json.Unmarshal(b, &texts); err != nil {
		return r, err
	}
	ignored := map[string]bool{}
	for _, t := range notSaid {
		ignored[t] = true
	}
	found := map[string]bool{}
	for _, dir := range []string{"cmd", "internal"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(root, p)
			rel = filepath.ToSlash(rel)
			if skip.MatchString(rel) {
				if d.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			if d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
				return nil
			}
			ls, err := literals(p)
			if err != nil {
				return err
			}
			for _, l := range ls {
				found[l.text] = true
				if texts[l.text] == "" && !ignored[l.text] && (l.said && reWord.MatchString(l.text) || !l.code && reGerman.MatchString(l.text) && !reEnglish.MatchString(l.text)) {
					r.Missing = append(r.Missing, fmt.Sprintf("%s:%d: %q", rel, l.line, l.text))
				}
			}
			return nil
		})
		if err != nil {
			return r, err
		}
	}
	// The general rules bring names and texts of groups and kinds of mails along
	for _, name := range []string{"folders.json", "kinds.json"} {
		b, err := os.ReadFile(filepath.Join(root, "rules", name))
		if err != nil {
			return r, err
		}
		var v any
		if err := json.Unmarshal(b, &v); err != nil {
			return r, err
		}
		strs(v, func(s string) { found[s] = true })
		if name == "folders.json" { // a new installation in English takes the English names of the folders (rules/foldernames.go)
			file, _ := v.(map[string]any)
			folders, _ := file["folders"].([]any)
			for _, f := range folders {
				f, _ := f.(map[string]any)
				strs([]any{f["path"], f["notJunk"]}, func(s string) {
					if texts[s] == "" {
						r.Missing = append(r.Missing, fmt.Sprintf("rules/%s: %q", name, s))
					}
				})
			}
		}
	}
	for german, english := range texts {
		if !found[german] {
			r.Unused = append(r.Unused, strconv.Quote(german))
		}
		if a, b := verbs(german), verbs(english); !slices.Equal(a, b) {
			r.Wrong = append(r.Wrong, fmt.Sprintf("%q has %v, its English text %v", german, a, b))
		}
	}
	for _, t := range notSaid {
		if !found[t] {
			r.Unused = append(r.Unused, "notSaid: "+strconv.Quote(t))
		}
	}
	slices.Sort(r.Missing)
	r.Missing = slices.Compact(r.Missing)
	slices.Sort(r.Unused)
	slices.Sort(r.Wrong)
	return r, nil
}

func strs(v any, do func(string)) {
	switch x := v.(type) {
	case string:
		do(x)
	case []any:
		for _, y := range x {
			strs(y, do)
		}
	case map[string]any:
		for _, y := range x {
			strs(y, do)
		}
	}
}

var reVerb = regexp.MustCompile(`%(?:\[(\d+)\])?[-+# 0]*[\d*]*(?:\.[\d*]+)?([a-zA-Z%])`)

// verbs of a format, each with the number of its argument: the English text may name them in another order (%[2]s)
func verbs(s string) (out []string) {
	n := 0
	for _, m := range reVerb.FindAllStringSubmatch(s, -1) {
		if m[2] == "%" {
			continue
		}
		n++
		if m[1] != "" {
			n, _ = strconv.Atoi(m[1])
		}
		out = append(out, fmt.Sprintf("%d%s", n, m[2]))
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func text(e ast.Expr) (string, bool) {
	switch x := e.(type) {
	case *ast.BasicLit:
		if x.Kind == token.STRING {
			s, err := strconv.Unquote(x.Value)
			return s, err == nil
		}
	case *ast.BinaryExpr:
		if x.Op == token.ADD {
			a, ok := text(x.X)
			b, ok2 := text(x.Y)
			return a + b, ok && ok2
		}
	case *ast.ParenExpr:
		return text(x.X)
	}
	return "", false
}

func callee(c *ast.CallExpr) string {
	if f, ok := c.Fun.(*ast.SelectorExpr); ok {
		if x, ok := f.X.(*ast.Ident); ok {
			return x.Name + "." + f.Sel.Name
		}
	}
	return ""
}

func literals(file string) (out []literal, err error) {
	set := token.NewFileSet()
	f, err := parser.ParseFile(set, file, nil, 0)
	if err != nil {
		return nil, err
	}
	var stack []ast.Node
	ast.Inspect(f, func(n ast.Node) bool {
		if n == nil {
			stack = stack[:len(stack)-1]
			return true
		}
		switch x := n.(type) {
		case *ast.ImportSpec:
			return false
		case *ast.Field:
			x.Tag = nil
		}
		if e, ok := n.(ast.Expr); ok {
			if s, ok := text(e); ok {
				l := literal{file: file, text: s, line: set.Position(e.Pos()).Line}
				if len(stack) > 0 {
					switch p := stack[len(stack)-1].(type) {
					case *ast.BinaryExpr:
						l.code = p.Op != token.ADD
					case *ast.CaseClause, *ast.IndexExpr:
						l.code = true
					case *ast.KeyValueExpr:
						l.code = p.Key == e
					case *ast.CallExpr:
						name := callee(p)
						l.said = strings.HasPrefix(name, "lang.") && name != "lang.Prompt" && p.Args[0] == e
						l.code = strings.HasPrefix(name, "strings.") || strings.HasPrefix(name, "regexp.")
					}
				}
				out = append(out, l)
				return false
			}
		}
		stack = append(stack, n)
		return true
	})
	return out, nil
}
