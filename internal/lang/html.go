package lang

import (
	"regexp"
	"strings"
)

// Tags that stand within a sentence. A run of text and such tags is one text, so that a translation can put a link elsewhere in it.
var inline = map[string]bool{"a": true, "span": true, "strong": true, "em": true, "code": true, "kbd": true, "br": true}

var (
	reToken = regexp.MustCompile(`(?s)<!--.*?-->|<script.*?</script>|<style.*?</style>|<[^>]*>|[^<]+`)
	reTag   = regexp.MustCompile(`^</?([a-z0-9]+)`)
	// attributes somebody reads or hears
	reAttr   = regexp.MustCompile(`\b(aria-label|title|placeholder|alt|data-mac|data-mac-placeholder)="([^"]*)"`)
	reSpace  = regexp.MustCompile(`\s+`)
	reLetter = regexp.MustCompile(`\p{L}`)
	reSeen   = regexp.MustCompile(`\S`)
)

type token struct{ start, end int }

func (t token) of(src string) string { return src[t.start:t.end] }

// tag is the name of a tag, and whether it closes one; "" for text and comments
func (t token) tag(src string) (name string, closes bool) {
	m := reTag.FindStringSubmatch(t.of(src))
	if m == nil {
		return "", false
	}
	return m[1], src[t.start+1] == '/'
}

// htmlSpots finds what is said in one of our pages
func htmlSpots(src string) (out []spot) {
	var run []token
	flush := func() {
		if run = trim(src, run); len(run) > 0 {
			start, end := run[0].start, run[len(run)-1].end
			text := src[start:end]
			lead := len(text) - len(strings.TrimLeft(text, " \n\t\r"))
			trail := len(text) - len(strings.TrimRight(text, " \n\t\r"))
			out = append(out, spot{start: start + lead, end: end - trail, key: reSpace.ReplaceAllString(strings.TrimSpace(text), " "), text: true})
		}
		run = nil
	}
	attrs := func(t token) {
		for _, m := range reAttr.FindAllStringSubmatchIndex(t.of(src), -1) {
			if s := src[t.start+m[4] : t.start+m[5]]; reLetter.MatchString(s) {
				out = append(out, spot{start: t.start + m[4], end: t.start + m[5], key: s, text: true, attr: true})
			}
		}
	}
	for _, m := range reToken.FindAllStringIndex(src, -1) {
		t := token{m[0], m[1]}
		name, _ := t.tag(src)
		switch {
		case name == "script" || name == "style" || name == "" && src[t.start] == '<': // comments and <!doctype> end a text too
			flush()
		case name != "" && !inline[name]:
			flush()
			attrs(t)
		default:
			run = append(run, t)
			if name != "" {
				attrs(t)
			}
		}
	}
	flush()
	return out
}

// trim leaves away what stands around the words of a run: an icon before them, a link around them. A full stop after them belongs to them.
func trim(src string, run []token) []token {
	has := func(ts []token, re *regexp.Regexp) bool {
		for _, t := range ts {
			if name, _ := t.tag(src); name == "" && re.MatchString(t.of(src)) {
				return true
			}
		}
		return false
	}
	words := func(ts []token) bool { return has(ts, reSeen) }
	if !has(run, reLetter) {
		return nil
	}
	for {
		name, closes := run[0].tag(src)
		if name == "" && words(run[:1]) {
			break
		}
		if name == "" || closes || name == "br" {
			run = run[1:]
			continue
		}
		end := partner(src, run, 0, 1)
		if words(run[1:end]) {
			if end < len(run)-1 && words(run[end+1:]) {
				break
			}
			run = run[1:end]
			continue
		}
		run = run[end+1:]
	}
	for {
		last := len(run) - 1
		name, closes := run[last].tag(src)
		if name == "" && words(run[last:]) {
			return run
		}
		if name == "" || !closes {
			run = run[:last]
			continue
		}
		start := partner(src, run, last, -1)
		if words(run[start:]) {
			return run
		}
		run = run[:start]
	}
}

// partner is where the tag at i is closed (step 1) or opened (step -1)
func partner(src string, run []token, i, step int) int {
	name, _ := run[i].tag(src)
	depth := 0
	for at := i; at >= 0 && at < len(run); at += step {
		n, closes := run[at].tag(src)
		if n != name {
			continue
		}
		if closes == (step > 0) {
			depth--
		} else {
			depth++
		}
		if depth == 0 {
			return at
		}
	}
	return i
}
