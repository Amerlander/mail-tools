package htmltext

import "strings"

// Link is a link of an HTML text: where it leads, as it is written there, and the text one sees.
type Link struct {
	Href, Text string
}

// Links are the links of an HTML text in their order (<a>, <area>), with the same parser as Convert. A picture has no text.
func Links(html string) []Link {
	var out []Link
	var text func(b *strings.Builder, n *node, depth int)
	text = func(b *strings.Builder, n *node, depth int) {
		switch {
		case n.typ == nodeText:
			b.WriteString(n.data.String())
		case n.typ == nodeTag && depth < maxDepth:
			for _, c := range n.children {
				text(b, c, depth+1)
			}
			if n.name == "br" || n.name == "td" || n.name == "p" || n.name == "div" {
				b.WriteByte(' ')
			}
		}
	}
	var walk func(list []*node, depth int)
	walk = func(list []*node, depth int) {
		for _, n := range list {
			if n.typ != nodeTag {
				continue
			}
			if n.name == "a" || n.name == "area" {
				if href := strings.TrimFunc(n.attribs["href"], isJSSpace); href != "" {
					var b strings.Builder
					text(&b, n, 0)
					out = append(out, Link{href, strings.Join(strings.Fields(b.String()), " ")})
				}
			}
			if depth < maxDepth {
				walk(n.children, depth+1)
			}
		}
	}
	walk(parseDocument(cutUTF16(html, maxInputLength)).children, 0)
	return out
}
