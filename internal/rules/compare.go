package rules

import (
	"bytes"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"

	"mail-tools/internal/jsonx"
	"mail-tools/internal/lang"
	"mail-tools/internal/versions"
)

// What differs between versions of the rule folder: what one version changed, for the history on the page, and which rules are still as
// the program brought them.

// Where a rule comes from.
const (
	Supplied        = "supplied"        // with the program, and still like that
	SuppliedChanged = "suppliedChanged" // the same, with another condition, folder or note
	Yours           = "yours"
)

type rootRules struct {
	tip      versions.ID
	state    *suppliedState    // nil: the folder did not begin with supplied rules
	supplied map[string]string // ID -> as it is there; nil: there is none that can be read
}

var roots = struct {
	sync.Mutex
	at map[string]rootRules
}{at: map[string]rootRules{}}

// Origins says where rules come from. In a folder that began with somebody's own rules there is nothing to say, so it is empty for all.
func (s Source) Origins() (func(*Rule) string, error) {
	if s.err != nil {
		return nil, s.err
	}
	if s.folder == nil {
		builtIn := s.Path == ""
		return func(r *Rule) string {
			switch {
			case !builtIn:
				return ""
			case r.Own:
				return Yours
			}
			return Supplied
		}, nil
	}
	cur, err := s.folder.now()
	if err != nil {
		return nil, err
	}
	root, err := s.folder.rootOf(cur.tip)
	if err != nil {
		return nil, err
	}
	return func(r *Rule) string {
		was, ok := root.supplied[r.ID]
		switch {
		case root.supplied == nil:
			return ""
		case r.Own || !ok:
			return Yours
		case was != r.meaning():
			return SuppliedChanged
		}
		return Supplied
	}, nil
}

// rootOf keeps what was read last.
func (f *folder) rootOf(tip versions.ID) (rootRules, error) {
	roots.Lock()
	defer roots.Unlock()
	root, ok := roots.at[f.dir]
	if ok && root.tip == tip {
		return root, nil
	}
	root, err := f.root(tip)
	if err == nil {
		roots.at[f.dir] = root
	}
	return root, err
}

func (f *folder) root(tip versions.ID) (rootRules, error) {
	out := rootRules{tip: tip}
	repo, err := versions.Open(f.dir)
	if err != nil {
		return out, err
	}
	last, err := f.suppliedStates(repo, tip, false)
	if errors.Is(err, errNotSupplied) {
		return out, nil
	} else if err != nil {
		return out, err
	}
	out.state = &last[0]
	rules, err := f.sourceOf(out.state.files).Every()
	if err != nil {
		return out, nil // of a time when the format was another one: better no label than a wrong one
	}
	out.supplied = map[string]string{}
	for _, r := range rules {
		out.supplied[r.ID] = r.meaning()
	}
	return out, nil
}

// sourceOf: any version of the folder.
func (f *folder) sourceOf(files memFS) Source {
	return f.source(&current{files: files})
}

// meaning: everything that makes a rule what it is, but whether it is switched on.
func (r *Rule) meaning() string {
	return strings.Join([]string{flat(r.When.JSON()), r.Folder, strconv.FormatBool(r.Suggest), r.Says.de, r.Says.en, r.Note, strings.Join(r.Sources, "\x00")}, "\x01")
}

// Same: both rules do the same with every mail.
func (r *Rule) Same(o *Rule) bool {
	return r.meaning() == o.meaning() && r.Disabled == o.Disabled && r.Account == o.Account
}

// VersionChanges is what a version changed.
type VersionChanges struct {
	First   bool // it is the first one, and has nothing but these rules and folders
	Rules   int
	Folders int
	Changes []VersionChange
}

// VersionChange is one thing it changed.
type VersionChange struct {
	Thing string // ThingRule …
	What  string // „neu“, „geändert“, „gelöscht“, „eingeschaltet“, „ausgeschaltet“, „verschoben“, „umsortiert“
	Name  string
	File  string
	Rule  *Rule  // after the change, or the one that was deleted; nil if it cannot be read any more
	From  string // names of the folders, where a rule sorts elsewhere now, or a folder was renamed
	To    string
	Lines []DiffLine
}

// DiffLine is a line of the text before (-) or after (+), or beside such ones.
type DiffLine struct {
	Op   string `json:"op"` // "-", "+", " "; "…": something was left out
	Text string `json:"text"`
}

const (
	ThingRule   = "rule"
	ThingList   = "list"
	ThingKind   = "kind"
	ThingFolder = "folder"
	ThingGroup  = "group"
	ThingCase   = "case"
	ThingFile   = "file"
)

// ChangesOf says what a version changed in the one before it.
func (s Source) ChangesOf(id versions.ID) (out VersionChanges, err error) {
	if s.folder == nil {
		return out, errNoVersions
	}
	repo, err := versions.Open(s.folder.dir)
	if err != nil {
		return out, err
	}
	log, err := repo.Log(id, 2)
	if err != nil || len(log) == 0 {
		return out, &InputError{"", lang.T("Diese Version gibt es nicht. Seite neu laden.")}
	}
	now, err := s.folder.version(repo, id)
	if err != nil {
		return out, err
	}
	b := newSide(s.folder.sourceOf(now))
	if len(log) == 1 {
		return VersionChanges{First: true, Rules: len(b.rules), Folders: len(b.folders.Places())}, nil
	}
	before, err := s.folder.version(repo, log[1].ID)
	if err != nil {
		return out, err
	}
	out.Changes = compare(newSide(s.folder.sourceOf(before)), b)
	return out, nil
}

// side is a version to compare. What of it cannot be read is missing here, and compared as text only.
type side struct {
	files   memFS
	folders Folders
	groups  []Group
	rules   map[[2]string]*Rule // At, ID
}

func newSide(s Source) side {
	out := side{files: s.FS.(memFS), rules: map[[2]string]*Rule{}}
	out.folders, _ = s.Folders()
	out.groups, _ = s.Switches()
	rules, _ := s.Every()
	for _, r := range rules {
		out.rules[[2]string{r.At, r.ID}] = r
	}
	return out
}

func compare(a, b side) (out []VersionChange) {
	names := map[string]bool{}
	for n := range a.files {
		names[n] = true
	}
	for n := range b.files {
		names[n] = true
	}
	for _, n := range slices.Sorted(maps.Keys(names)) {
		was, had := a.files[n]
		is, has := b.files[n]
		if had == has && bytes.Equal(was, is) {
			continue
		}
		x, errA := parseSide(was, had)
		y, errB := parseSide(is, has)
		if errA != nil || errB != nil {
			out = append(out, VersionChange{Thing: ThingFile, What: "geändert", Name: n, File: n, Lines: diffLines(string(was), string(is))})
			continue
		}
		var found []VersionChange
		switch n {
		case FoldersFile:
			found = append(compareItems(ThingFolder, n, items(x, "folders", "key"), items(y, "folders", "key")),
				compareItems(ThingGroup, n, items(x, "groups", "key"), items(y, "groups", "key"))...)
			for i, c := range found {
				if c.Thing == ThingFolder {
					found[i].name(a.folders, b.folders)
				} else {
					found[i].Name = groupName(c.Name, b.groups, a.groups)
				}
			}
		case ChoiceFileName:
			found = compareChoice(x, y, a, b)
		case CasesFile:
			found = compareCases(x, y)
		case KindsFile:
			found = append(compareItems(ThingKind, n, items(x, "kinds", "key"), items(y, "kinds", "key")),
				compareItems(ThingList, n, items(x, "lists", ""), items(y, "lists", ""))...)
		default:
			found = compareItems(ThingRule, n, items(x, "rules", "id"), items(y, "rules", "id"))
			for i := range found {
				found[i].rule(a, b)
			}
			found = append(found, compareItems(ThingList, n, items(x, "lists", ""), items(y, "lists", ""))...)
		}
		if found == nil {
			found = []VersionChange{{Thing: ThingFile, What: "geändert", Name: n, File: n, Lines: diffLines(string(was), string(is))}}
		}
		out = append(out, found...)
	}
	return moved(out)
}

func parseSide(b []byte, there bool) (any, error) {
	if !there {
		return nil, nil
	}
	return jsonx.Parse(b)
}

// item is something with a name in a file.
type item struct {
	name string
	v    any
}

// items of a list, by the key that names them, or of an object (id "").
func items(data any, key, id string) (out []item) {
	o, _ := data.(*jsonx.Object)
	v := get(o, key)
	if id == "" {
		in, _ := v.(*jsonx.Object)
		if in == nil {
			return nil
		}
		for _, k := range in.Keys() {
			out = append(out, item{k, get(in, k)})
		}
		return out
	}
	list, _ := v.([]any)
	for _, x := range list {
		if o, ok := x.(*jsonx.Object); ok {
			out = append(out, item{o.Str(id), x})
		}
	}
	return out
}

func find(in []item, name string) (item, bool) {
	i := slices.IndexFunc(in, func(x item) bool { return x.name == name })
	if i < 0 {
		return item{}, false
	}
	return in[i], true
}

func compareItems(thing, file string, a, b []item) (out []VersionChange) {
	var orderA, orderB []string
	for _, y := range b {
		c := VersionChange{Thing: thing, What: "neu", Name: y.name, File: file}
		if x, ok := find(a, y.name); ok {
			orderB = append(orderB, y.name)
			if flat(x.v) == flat(y.v) {
				continue
			}
			c.What = "geändert"
			c.Lines = diffLines(lines(x.v), lines(y.v))
		} else if thing == ThingList {
			c.Lines = diffLines("", lines(y.v))
		}
		out = append(out, c)
	}
	for _, x := range a {
		if _, ok := find(b, x.name); ok {
			orderA = append(orderA, x.name)
			continue
		}
		out = append(out, VersionChange{Thing: thing, What: "gelöscht", Name: x.name, File: file})
	}
	if !slices.Equal(orderA, orderB) {
		out = append(out, VersionChange{Thing: thing, What: "umsortiert", File: file})
	}
	return out
}

func lines(v any) string {
	b, _ := jsonx.Marshal(v, "  ")
	return string(b)
}

// rule adds the rule itself, and says it if it was only switched off or on, or sorts elsewhere.
func (c *VersionChange) rule(a, b side) {
	at := [2]string{c.File, c.Name}
	was, is := a.rules[at], b.rules[at]
	if c.Rule = is; is == nil {
		c.Rule = was
	}
	if was == nil || is == nil {
		return
	}
	if was.FolderName() != is.FolderName() {
		c.From, c.To = was.FolderName(), is.FolderName()
	}
	if was.Disabled != is.Disabled && was.meaning() == is.meaning() && was.Account == is.Account {
		c.What, c.Lines = "eingeschaltet", nil
		if is.Disabled {
			c.What = "ausgeschaltet"
		}
	}
}

func (c *VersionChange) name(a, b Folders) {
	was, had := a.Get(c.Name)
	is, has := b.Get(c.Name)
	switch {
	case has:
		c.Name = is.Name()
	case had:
		c.Name = was.Name()
	}
	if had && has && was.Name() != is.Name() {
		c.From, c.To = was.Name(), is.Name()
	}
}

func groupName(key string, in ...[]Group) string {
	for _, groups := range in {
		for _, g := range groups {
			if g.Key == key {
				return g.Name
			}
		}
	}
	return key
}

func compareChoice(x, y any, a, b side) (out []VersionChange) {
	on := func(groups []Group, key string) (on, ok bool) {
		for _, g := range groups {
			if g.Key == key {
				return g.On, true
			}
		}
		return false, false
	}
	for _, i := range items(y, "groups", "") {
		was, ok1 := on(a.groups, i.name)
		is, ok2 := on(b.groups, i.name)
		if !ok1 || !ok2 || was == is {
			continue
		}
		c := VersionChange{Thing: ThingGroup, What: "ausgeschaltet", Name: groupName(i.name, b.groups), File: ChoiceFileName}
		if is {
			c.What = "eingeschaltet"
		}
		out = append(out, c)
	}
	return out
}

// compareCases: cases have no names, so a changed one is the one with the same sender and subject.
func compareCases(x, y any) (out []VersionChange) {
	read := func(v any) (out []item) {
		list, _ := v.([]any)
		for _, c := range list {
			o, _ := c.(*jsonx.Object)
			out = append(out, item{o.Str("from") + " | " + o.Str("subject"), c})
		}
		return out
	}
	a, b := read(x), read(y)
	take := func(from []item, is func(item) bool) ([]item, item, bool) {
		i := slices.IndexFunc(from, is)
		if i < 0 {
			return from, item{}, false
		}
		found := from[i]
		return slices.Delete(from, i, i+1), found, true
	}
	var left []item
	for _, y := range b {
		var same bool
		if a, _, same = take(a, func(x item) bool { return flat(x.v) == flat(y.v) }); !same {
			left = append(left, y)
		}
	}
	for _, y := range left {
		var x item
		var there bool
		c := VersionChange{Thing: ThingCase, What: "neu", Name: y.name, File: CasesFile}
		if a, x, there = take(a, func(x item) bool { return x.name == y.name }); there {
			c.What, c.Lines = "geändert", diffLines(lines(x.v), lines(y.v))
		}
		out = append(out, c)
	}
	for _, x := range a {
		out = append(out, VersionChange{Thing: ThingCase, What: "gelöscht", Name: x.name, File: CasesFile})
	}
	return out
}

// moved: a rule that is gone from one file and new in another one was moved.
func moved(in []VersionChange) (out []VersionChange) {
	for i, c := range in {
		if c.Thing != ThingRule || c.Rule == nil || c.What != "neu" && c.What != "gelöscht" {
			out = append(out, c)
			continue
		}
		j := slices.IndexFunc(in, func(d VersionChange) bool {
			return d.Thing == ThingRule && d.Rule != nil && d.What != c.What && (d.What == "neu" || d.What == "gelöscht") && d.Name == c.Name && d.Rule.meaning() == c.Rule.meaning()
		})
		if j < 0 || i == j {
			out = append(out, c)
			continue
		}
		if c.What == "neu" {
			c.What = "verschoben"
			out = append(out, c)
		}
	}
	return out
}

const (
	diffMax     = 60 // lines
	diffContext = 1
)

// diffLines: the lines that differ, with one beside them.
func diffLines(a, b string) []DiffLine {
	split := func(s string) []string {
		if s = strings.TrimRight(s, "\n"); s == "" {
			return nil
		}
		out := strings.Split(s, "\n")
		for i, l := range out {
			out[i] = strings.TrimSuffix(l, ",") // else the one before a new line at the end would differ, too
		}
		return out
	}
	x, y := split(a), split(b)
	head := 0
	for head < len(x) && head < len(y) && x[head] == y[head] {
		head++
	}
	tail := 0
	for tail < len(x)-head && tail < len(y)-head && x[len(x)-1-tail] == y[len(y)-1-tail] {
		tail++
	}
	mx, my := x[head:len(x)-tail], y[head:len(y)-tail]
	var all []DiffLine
	add := func(op string, ls ...string) {
		for _, l := range ls {
			all = append(all, DiffLine{op, l})
		}
	}
	add(" ", x[:head]...)
	if len(mx)*len(my) > 4_000_000 {
		add("-", mx...)
		add("+", my...)
	} else {
		n := make([][]int32, len(mx)+1) // longest common subsequence from here on
		for i := range n {
			n[i] = make([]int32, len(my)+1)
		}
		for i := len(mx) - 1; i >= 0; i-- {
			for j := len(my) - 1; j >= 0; j-- {
				if mx[i] == my[j] {
					n[i][j] = n[i+1][j+1] + 1
				} else {
					n[i][j] = max(n[i+1][j], n[i][j+1])
				}
			}
		}
		i, j := 0, 0
		for i < len(mx) || j < len(my) {
			switch {
			case i < len(mx) && j < len(my) && mx[i] == my[j]:
				add(" ", mx[i])
				i++
				j++
			case j == len(my) || i < len(mx) && n[i+1][j] >= n[i][j+1]:
				add("-", mx[i])
				i++
			default:
				add("+", my[j])
				j++
			}
		}
	}
	add(" ", x[len(x)-tail:]...)

	var out []DiffLine
	skipped := false
	for i, l := range all {
		near := false
		for k := max(0, i-diffContext); k <= min(len(all)-1, i+diffContext); k++ {
			near = near || all[k].Op != " "
		}
		if !near {
			skipped = true
			continue
		}
		if skipped && len(out) > 0 {
			out = append(out, DiffLine{"…", ""})
		}
		skipped = false
		if len(out) >= diffMax {
			return append(out, DiffLine{"…", ""})
		}
		out = append(out, l)
	}
	return out
}
