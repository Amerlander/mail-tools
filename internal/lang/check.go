package lang

import (
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"
)

// Report is what cmd/texts says and the test of the texts fails with.
type Report struct {
	Missing []string // texts without an English one
	Unused  []string // keys nobody says any more
	Wrong   []string // English ones that cannot be right
}

func (r *Report) sort() {
	for _, l := range []*[]string{&r.Missing, &r.Unused, &r.Wrong} {
		slices.Sort(*l)
		*l = slices.Compact(*l)
	}
}

var (
	reGerman = regexp.MustCompile(`[äöüßÄÖÜ„]`)
	reName   = regexp.MustCompile(`[A-Za-z_$][\w$]*`)
)

// CheckPages holds the pages in ui against their catalog.
func CheckPages(ui fs.FS, p Pages) (r Report, err error) {
	code, said := map[string]bool{}, map[string]bool{}
	for _, c := range p.Code {
		code[c] = true
	}
	saidIn := map[string]map[string]bool{}
	quoted := map[string]bool{}
	err = fs.WalkDir(ui, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || path.Ext(name) != ".js" && path.Ext(name) != ".html" {
			return err
		}
		b, err := fs.ReadFile(ui, name)
		if err != nil {
			return err
		}
		saidIn[name] = map[string]bool{}
		for _, s := range p.Spoken(name, string(b)) {
			said[s.Key], saidIn[name][s.Key] = true, true
			quoted[s.Key] = quoted[s.Key] || s.Quoted
			if s.Sure && p.english(name, s.Key) == "" && !code[s.Key] {
				r.Missing = append(r.Missing, name+": "+s.Key)
			}
		}
		return nil
	})
	if err != nil {
		return r, err
	}
	look := func(where, key, en string) {
		if en != key && reGerman.MatchString(en) {
			r.Wrong = append(r.Wrong, fmt.Sprintf("%s%q has something German in it: %q", where, key, en))
		}
		if quoted[key] && strings.Contains(en, "${") {
			r.Wrong = append(r.Wrong, fmt.Sprintf("%s%q stands in '…', where ${…} does nothing", where, key))
		}
		has := map[string]bool{}
		for _, h := range Holes(key) {
			for _, n := range reName.FindAllString(namesOnly(h[2:len(h)-1]), -1) {
				has[n] = true
			}
		}
		words := len(Holes(key))
		for _, h := range Holes(en) {
			for _, n := range reName.FindAllString(namesOnly(h[2:len(h)-1]), -1) {
				if !has[n] {
					r.Wrong = append(r.Wrong, fmt.Sprintf("%s%q uses %s, which the German text does not have", where, key, n))
				}
			}
		}
		if words > 0 && len(Holes(en)) == 0 {
			r.Wrong = append(r.Wrong, fmt.Sprintf("%s%q says none of the values of the German text", where, key))
		}
	}
	for key, en := range p.Texts {
		if !said[key] {
			r.Unused = append(r.Unused, key)
			continue
		}
		look("", key, en)
	}
	for file, texts := range p.In {
		for key, en := range texts {
			if !saidIn[file][key] {
				r.Unused = append(r.Unused, file+": "+key)
				continue
			}
			look(file+": ", key, en)
		}
	}
	for _, c := range p.Code {
		if !said[c] {
			r.Unused = append(r.Unused, "code: "+c)
		}
	}
	r.sort()
	return r, nil
}

// namesOnly is JavaScript without the words in its literals, but with the ${…} of its templates
func namesOnly(code string) string {
	var b strings.Builder
	at := 0
	for _, l := range literals(code) {
		b.WriteString(code[at:l.start] + " ")
		for _, h := range l.holes {
			b.WriteString(namesOnly(code[h[0]+2:h[1]-1]) + " ")
		}
		at = l.end
	}
	return b.String() + code[at:]
}
