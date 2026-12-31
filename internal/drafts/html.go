package drafts

import (
	"html"
	"regexp"
	"strings"
)

// The formatted version of a draft: the same text, a line of its own for each line, as mail programs write it themselves. Nothing in the
// text is markup, everything is escaped.

var reLink = regexp.MustCompile(`https?://[^\s<>"„“”]+`)

const (
	emptyLine  = "<div><br></div>\n"
	quoteStyle = `margin:0 0 0 0.8ex;border-left:1px solid #ccc;padding-left:1ex`
)

func (d Draft) html() string {
	var b strings.Builder
	b.WriteString("<!DOCTYPE html>\n<html><head><meta charset=\"utf-8\"></head><body>\n")
	for l := range strings.SplitSeq(d.Text, "\n") {
		b.WriteString(htmlLine(l))
	}
	if d.Quote != "" {
		b.WriteString(emptyLine)
		depth := 0
		for l := range strings.SplitSeq(d.Quote, "\n") {
			n := 0
			for strings.HasPrefix(l, ">") {
				l = strings.TrimPrefix(l[1:], " ")
				n++
			}
			n = min(n, quoteDepth)
			for ; depth < n; depth++ {
				b.WriteString(`<blockquote type="cite" style="` + quoteStyle + "\">\n")
			}
			for ; depth > n; depth-- {
				b.WriteString("</blockquote>\n")
			}
			b.WriteString(htmlLine(l))
		}
		b.WriteString(strings.Repeat("</blockquote>\n", depth))
	}
	b.WriteString("</body></html>")
	return b.String()
}

const quoteDepth = 20 // levels; a line of a mail may begin with any number of “>”

func htmlLine(l string) string {
	if strings.TrimSpace(l) == "" {
		return emptyLine
	}
	var b strings.Builder
	last := 0
	for _, at := range reLink.FindAllStringIndex(l, -1) {
		end := at[0] + len(strings.TrimRight(l[at[0]:at[1]], ".,;:!?)'*_"))
		b.WriteString(htmlText(l[last:at[0]]))
		link := html.EscapeString(l[at[0]:end])
		b.WriteString(`<a href="` + link + `">` + link + "</a>")
		last = end
	}
	b.WriteString(htmlText(l[last:]))
	text := b.String()
	if strings.HasPrefix(text, " ") { // HTML drops one at the beginning
		text = "&nbsp;" + text[1:]
	}
	return "<div>" + text + "</div>\n"
}

// htmlText keeps several spaces in a row, which HTML would make one of.
func htmlText(s string) string {
	s = strings.ReplaceAll(html.EscapeString(s), "\t", "    ")
	return strings.ReplaceAll(s, "  ", " &nbsp;")
}
