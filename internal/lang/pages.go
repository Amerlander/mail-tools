package lang

import (
	"bytes"
	"encoding/json"
	"io"
	"io/fs"
	"path"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Pages is the catalog of the pages, packages/ui/en.json. A key is the German text as it stands in the source, with the ${…} of a
// template; so is the English one, which may order and choose its ${…} as it needs them, for „1 mail“ and „2 mails“ above all.
type Pages struct {
	Texts map[string]string `json:"texts"`
	// In: what is said differently in one file than elsewhere
	In map[string]map[string]string `json:"in"`
	// Code looks like a text to Spots, but nobody reads it
	Code []string `json:"code"`
}

// ReadPages reads the catalog.
func ReadPages(b []byte) (p Pages, err error) {
	err = json.Unmarshal(b, &p)
	return p, err
}

func (p Pages) english(file, key string) string {
	if en := p.In[file][key]; en != "" {
		return en
	}
	return p.Texts[key]
}

// spot is a place in a file where something may be said
type spot struct {
	start, end int
	key        string
	text       bool // it looks like something to read
	attr       bool // the value of an attribute in HTML
	quote      byte // in JavaScript
	inner      []spot
}

// What looks like a text in a script: a letter only German has, a small German word, a capital at the start of a word, the end of a sentence.
// Names of classes, elements and events have none of it. The last list are words that also stand alone as a state or a class.
var reText = regexp.MustCompile(`[äöüßÄÖÜ„“…]|(?:^|[ (])[A-Z][a-z]|\p{L}[.:?] ?$|` +
	`(?:^| )(?:der|die|das|den|dem|ein|eine|einen|kein|keine|und|oder|nicht|noch|ist|sind|hat|haben|wird|werden|mit|von|vom|aus|auf|bei|nach|zu|zum|zur|im|in|an|am|seit|bis|heute|morgen|gestern|alle|nur)(?: |$)|` +
	`(?:^| )(?:nichts|jetzt|schon|nie|mehr|ausgeschaltet|eingeschaltet|dann|also|wieder|hier|dort|da|sie|es|ihm|ihr|davon|wie|als|so|gilt|bleibt|fehlt|fehlen|weitere|frei|fertig|offen|neu|weiter|verschoben|indexiert|begonnen|fragt|angelegt|entfernt|gesichert|sortiert|leer|wartet|unbekannt|abgebrochen) | (?:nichts|jetzt|schon|nie|mehr|ausgeschaltet|eingeschaltet|dann|also|wieder|hier|dort|da|sie|es|ihm|ihr|davon|wie|als|so|gilt|bleibt|fehlt|fehlen|weitere|frei|fertig|offen|neu|weiter|verschoben|indexiert|begonnen|fragt|angelegt|entfernt|gesichert|sortiert|leer|wartet|unbekannt|abgebrochen)$`)

// What a script compares with, looks up, keeps as a state or names a class with is no text, whatever it looks like: z.what === 'gelöscht',
// classList.add('an'), status: 'unbekannt'.
var (
	reCodeBefore = regexp.MustCompile(`(?:[!=]==?\s*|\bcase\s+|\b(?:classList\.\w+|get|set|has|startsWith|endsWith|closest|matches|querySelector|querySelectorAll|getElementById|addEventListener|setAttribute|import|from|\$)\s*\(\s*|\bfrom\s+)$`)
	// what may stand between a state and one of its names: status: laeuft ? 'wartet' : 'unbekannt'
	reState     = regexp.MustCompile(`(?:\b(?:status|art|className)\s*(?::|=[^=])\s*(?:[^,{};\n]|\$\{)*|\bart = \{[^}\n]*)$`)
	reOneWord   = regexp.MustCompile(`^.[a-zäöüß-]*.$`)
	reCodeAfter = regexp.MustCompile(`^(?:\s*[!=]==|(?:\s*,\s*'[^']*')*\s*\]\.includes\()`)
)

func isCode(src string, l literal) bool {
	before := src[max(0, l.start-120):l.start]
	return reCodeBefore.MatchString(before) || reOneWord.MatchString(src[l.start:l.end]) && reState.MatchString(before) || reCodeAfter.MatchString(src[l.end:min(len(src), l.end+200)])
}

// Addresses, fonts, shaders, and names before a colon: 'flex-grow:${…}'
var reNoText = regexp.MustCompile(`^(?:/api/|https?://|[a-z-]+:(?:$|\$\{|\x00)|[^\p{L}\x00]*$|\nlayout\()|\dpx "`)

func jsSpots(src string) []spot {
	var from func(ls []literal) []spot
	from = func(ls []literal) (out []spot) {
		for _, l := range ls {
			if isCode(src, l) {
				continue
			}
			s := spot{start: l.start, end: l.end, key: l.raw(src), quote: l.quote(src), inner: from(l.inner)}
			if s.quote != '`' {
				s.key = strings.ReplaceAll(s.key, `\`+string(s.quote), string(s.quote))
			}
			words := l.words(src)
			s.text = reText.MatchString(strings.ReplaceAll(words, "\x00", " ")) && !reNoText.MatchString(words)
			out = append(out, s)
		}
		return out
	}
	return from(literals(src))
}

func spots(name, src string) []spot {
	switch path.Ext(name) {
	case ".js":
		return jsSpots(src)
	case ".html":
		return htmlSpots(src)
	}
	return nil
}

var reLang = regexp.MustCompile(`<html lang="de">`)

// Translate exchanges the texts of one file.
func (p Pages) Translate(name, src string) string {
	var b strings.Builder
	at := 0
	put := func(start, end int, s string) {
		b.WriteString(src[at:start])
		b.WriteString(s)
		at = end
	}
	var walk func(ss []spot)
	walk = func(ss []spot) {
		for _, s := range ss {
			en := p.english(name, s.key)
			switch {
			case s.start < at: // in a text that was exchanged as a whole
			case en == "":
				walk(s.inner)
			case s.quote != 0:
				q := string(s.quote)
				if s.quote != '`' {
					en = strings.ReplaceAll(en, q, `\`+q)
				}
				put(s.start, s.end, q+en+q)
			default:
				put(s.start, s.end, en)
			}
		}
	}
	walk(inOrder(spots(name, src)))
	b.WriteString(src[at:])
	if path.Ext(name) == ".html" {
		return reLang.ReplaceAllString(b.String(), `<html lang="en">`)
	}
	return b.String()
}

// inOrder: the attributes of a tag within a sentence come after the sentence, which has them in it
func inOrder(ss []spot) []spot {
	out := append([]spot{}, ss...)
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && (out[j].start < out[j-1].start || out[j].start == out[j-1].start && out[j].end > out[j-1].end); j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

// Said is a text that a file says, for cmd/texts and the test.
type Said struct {
	Key    string
	Sure   bool // looks like a text; else only the catalog may know that it is one
	Quoted bool // in '…', which has no ${…}
}

// Spoken lists what a file says. What stands within the ${…} of a text belongs to it and is not listed for itself.
func (p Pages) Spoken(name, src string) (out []Said) {
	var walk func(ss []spot)
	end := 0
	walk = func(ss []spot) {
		for _, s := range ss {
			if s.start < end {
				continue
			}
			known := p.english(name, s.key) != ""
			if s.text || known {
				out = append(out, Said{s.key, s.text, s.quote != 0 && s.quote != '`'})
				end = s.end
				continue
			}
			walk(s.inner)
		}
	}
	walk(inOrder(spots(name, src)))
	return out
}

// FS is ui with its texts in the chosen language.
func FS(ui fs.FS, p Pages) fs.FS { return &pagesFS{ui: ui, pages: p, done: map[string][]byte{}} }

type pagesFS struct {
	ui    fs.FS
	pages Pages
	mu    sync.Mutex
	done  map[string][]byte // in English, as the files do not change
}

func (f *pagesFS) Open(name string) (fs.File, error) {
	ext := path.Ext(name)
	if Current() == German || ext != ".js" && ext != ".html" {
		return f.ui.Open(name)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	b, ok := f.done[name]
	if !ok {
		src, err := fs.ReadFile(f.ui, name)
		if err != nil {
			return nil, err
		}
		b = []byte(f.pages.Translate(name, string(src)))
		f.done[name] = b
	}
	return &file{Reader: bytes.NewReader(b), name: path.Base(name)}, nil
}

// file is a translated one, with what http.FileServerFS asks of it
type file struct {
	*bytes.Reader
	name string
}

var _ io.ReadSeeker = (*file)(nil)

func (f *file) Close() error               { return nil }
func (f *file) Stat() (fs.FileInfo, error) { return f, nil }
func (f *file) Name() string               { return f.name }
func (f *file) Size() int64                { return f.Reader.Size() }
func (f *file) Mode() fs.FileMode          { return 0o444 }
func (f *file) ModTime() time.Time         { return time.Time{} }
func (f *file) IsDir() bool                { return false }
func (f *file) Sys() any                   { return nil }

// Holes are the ${…} of a text, in their order.
func Holes(text string) (out []string) {
	src := "`" + text + "`"
	ls := literals(src)
	if len(ls) != 1 {
		return nil
	}
	for _, h := range ls[0].holes {
		out = append(out, src[h[0]:h[1]])
	}
	return out
}
