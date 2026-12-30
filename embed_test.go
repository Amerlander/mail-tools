package mailtools

import (
	"bufio"
	"bytes"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"mail-tools/internal/update"
)

// The program file goes to strangers, so nothing in it may name the people of whoever builds it. The names to look for are
// personal themselves and stand outside this repository: personal-words.txt in the rule folder that `git config
// mailtools.rules` names, or beside it, or the file in MAIL_TOOLS_WORDS. Without a list only the rest of this file checks anything.
func TestNoPersonalWordsInProgram(t *testing.T) {
	list := wordList(t)
	exe := filepath.Join(t.TempDir(), "mail-tools")
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	// as cmd/build builds it
	if out, err := exec.Command("go", "build", "-trimpath", "-ldflags", "-s -w", "-o", exe, "./cmd/mail-tools").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	b, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(b, []byte(`"bestellungen-rewe-kassenzettel"`)) {
		t.Fatal("the rules cannot be read in the program file, so searching it proves nothing")
	}
	noPersonalWords(t, "the program file", b, list)
}

// The repository is public, too: every file in Git, and its name.
func TestNoPersonalWordsInFiles(t *testing.T) {
	list := wordList(t)
	out, err := exec.Command("git", "ls-files", "-z").Output()
	if err != nil {
		t.Skipf("no Git repository (%v)", err)
	}
	for _, name := range strings.Split(strings.TrimRight(string(out), "\x00"), "\x00") {
		b, err := os.ReadFile(name)
		if errors.Is(err, fs.ErrNotExist) {
			continue // deleted, not yet committed
		}
		if err != nil {
			t.Fatal(err)
		}
		noPersonalWords(t, name, append([]byte(name+"\n"), b...), list)
	}
}

// Where the program and its product page are on GitHub is public and has to be named; the name of that account must stand nowhere else.
var onGitHub = func() *regexp.Regexp {
	account := strings.Split(strings.ToLower(update.LatestURL), "/")[4]
	return regexp.MustCompile(strings.ReplaceAll(`ACCOUNT/(mail-tools|fuzzysort)|ACCOUNT\.github\.io/mail-tools|io\.github\.ACCOUNT\.mail-tools`, "ACCOUNT", account))
}()

func noPersonalWords(t *testing.T, what string, b []byte, list []string) {
	t.Helper()
	b = onGitHub.ReplaceAll(bytes.ToLower(b), []byte("on-github"))
	for _, w := range list {
		if at := findWord(b, w); at >= 0 {
			t.Errorf("%s contains %q: %q", what, w, b[max(0, at-40):min(len(b), at+len(w)+40)])
		}
	}
}

func wordList(t *testing.T) (out []string) {
	t.Helper()
	file := os.Getenv("MAIL_TOOLS_WORDS")
	if file == "" {
		rules, _ := exec.Command("git", "config", "--type=path", "--get", "mailtools.rules").Output()
		if dir := strings.TrimSpace(string(rules)); dir != "" {
			file = filepath.Join(dir, "personal-words.txt")
			if _, err := os.Stat(file); err != nil {
				file = filepath.Join(filepath.Dir(dir), "personal-words.txt")
			}
		}
	}
	f, err := os.Open(file)
	if err != nil {
		t.Skipf("no list of personal words (%v)", err)
	}
	defer f.Close()
	for s := bufio.NewScanner(f); s.Scan(); {
		if w := strings.TrimSpace(s.Text()); w != "" && !strings.HasPrefix(w, "#") {
			out = append(out, strings.ToLower(w))
		}
	}
	if len(out) == 0 {
		t.Fatalf("%s names nothing", file)
	}
	return out
}

// findWord finds the word where no letter stands beside it, as text or as Windows keeps it in resources (UTF-16). Both in
// lower case. -1: not there.
func findWord(b []byte, word string) int {
	letter := func(i int) bool { return i >= 0 && i < len(b) && b[i] >= 'a' && b[i] <= 'z' }
	wide := make([]byte, 0, 2*len(word))
	for _, c := range []byte(word) {
		wide = append(wide, c, 0)
	}
	for width, w := range map[int][]byte{1: []byte(word), 2: wide} {
		for from := 0; ; {
			i := bytes.Index(b[from:], w)
			if i < 0 {
				break
			}
			if at := from + i; !letter(at-width) && !letter(at+len(w)) {
				return at
			}
			from += i + 1
		}
	}
	return -1
}

func TestFindWord(t *testing.T) {
	for s, want := range map[string]bool{"x@holt.example": true, "info_holt.example": true, "mira holt": true, "holt": true, "abgeholt, holt": true,
		"abgeholt": false, "holte": false, "a\x00h\x00o\x00l\x00t\x00": false, " \x00h\x00o\x00l\x00t\x00": true} {
		if got := findWord([]byte(s), "holt") >= 0; got != want {
			t.Errorf("%q: %v", s, got)
		}
	}
}

// The opening film borrows its stage from the product page and changes some of its shaders. Whoever works on the page would not notice
// that the film is gone, as the program then just starts without it.
func TestOpeningFilm(t *testing.T) {
	read := func(name string) string {
		t.Helper()
		b, err := fs.ReadFile(UI, name)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	imports := regexp.MustCompile(`(?m)^import (?:\* as \w+|\{([^}]*)\}) from '\./([^']+)'`)
	seen := map[string]bool{}
	var check func(name string)
	check = func(name string) {
		if seen[name] {
			return
		}
		seen[name] = true
		for _, m := range imports.FindAllStringSubmatch(read(name), -1) {
			from := path.Join(path.Dir(name), m[2])
			source := read(from)
			for _, what := range strings.Split(m[1], ",") {
				what, _, _ = strings.Cut(strings.TrimSpace(what), " as ")
				if what == "" {
					continue
				}
				if !regexp.MustCompile(`(?m)^export (?:async )?(?:const|function|class) (?:[^\n]*[ ,])?` + regexp.QuoteMeta(what) + `[^\w$]`).MatchString(source) {
					t.Errorf("%s imports %s, which %s does not export", name, what, from)
				}
			}
			check(from)
		}
	}
	check("auftakt.js")
	check("auftaktfilm.js")
	if !seen["welt/world.js"] {
		t.Error("the film does not use the stage of the product page")
	}

	shaders := read("welt/shaders.js")
	anchors := regexp.MustCompile(`(?m)^  \['(.+?)', ['`+"`"+`]`).FindAllStringSubmatch(read("auftaktfilm.js"), -1)
	if len(anchors) < 9 {
		t.Errorf("only %d changes found in auftaktfilm.js", len(anchors))
	}
	for _, a := range anchors {
		if !strings.Contains(shaders, a[1]) {
			t.Errorf("site/js/shaders.js no longer has what the film changes: %s", a[1])
		}
	}
	for _, m := range regexp.MustCompile(`\bS\.([A-Z_]+)`).FindAllStringSubmatch(read("auftaktfilm.js"), -1) {
		if !strings.Contains(shaders, "export const "+m[1]+" ") {
			t.Errorf("site/js/shaders.js does not export %s", m[1])
		}
	}
}

// What is built in becomes the rule folder of every user: the general rules with their cases, the schemas and the instructions for
// users. No rules of single accounts, and not the instructions for this repository.
func TestEmbeddedRules(t *testing.T) {
	want := map[string]bool{"folders.json": true, "kinds.json": true, "lists.json": true, "fixtures.json": true, "rules.schema.json": true, "kinds.schema.json": true, "lists.schema.json": true, "ANLEITUNG.md": true, "GUIDE.md": true}
	fs.WalkDir(Rules, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			t.Fatal(err)
		}
		if !d.IsDir() && !want[p] && !(strings.HasPrefix(p, "common/") && strings.HasSuffix(p, ".json")) {
			t.Errorf("%s is built in", p)
		}
		delete(want, p)
		return nil
	})
	for p := range want {
		t.Errorf("%s is not built in", p)
	}
}
