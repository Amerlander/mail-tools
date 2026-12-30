package lang

import "strings"

// literal is a string or template literal in JavaScript source: src[start:end], with its quotes.
type literal struct {
	start, end int
	inner      []literal // the literals within the ${…} of a template
	holes      [][2]int  // the ${…} of a template, with their braces
}

func (l literal) quote(src string) byte { return src[l.start] }

// raw is what stands between the quotes, as it is written
func (l literal) raw(src string) string { return src[l.start+1 : l.end-1] }

// words is the text of the literal without its ${…}
func (l literal) words(src string) string {
	var b strings.Builder
	at := l.start + 1
	for _, h := range l.holes {
		b.WriteString(src[at:h[0]])
		b.WriteString("\x00")
		at = h[1]
	}
	b.WriteString(src[at : l.end-1])
	return b.String()
}

// literals finds the strings and templates in JavaScript source, passing over comments and regular expressions. It knows as much of the
// language as our own pages use.
func literals(src string) []literal {
	out, _ := scan(src, 0, false)
	return out
}

// scan reads from i to the end, or in a hole to the brace that closes it
func scan(src string, i int, hole bool) (out []literal, end int) {
	depth := 0
	value := false // what stands before ends a value, so that a slash divides
	for i < len(src) {
		c := src[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			i++
		case strings.HasPrefix(src[i:], "//"):
			i = until(src, i, "\n")
		case strings.HasPrefix(src[i:], "/*"):
			i = until(src, i+2, "*/")
		case c == '\'' || c == '"':
			l := literal{start: i}
			for i++; src[i] != c; i++ {
				if src[i] == '\\' {
					i++
				}
			}
			i++
			l.end = i
			out = append(out, l)
			value = true
		case c == '`':
			l := literal{start: i}
			for i++; src[i] != '`'; {
				switch {
				case src[i] == '\\':
					i += 2
				case strings.HasPrefix(src[i:], "${"):
					inner, after := scan(src, i+2, true)
					l.inner = append(l.inner, inner...)
					l.holes = append(l.holes, [2]int{i, after})
					i = after
				default:
					i++
				}
			}
			i++
			l.end = i
			out = append(out, l)
			value = true
		case c == '/' && !value:
			class := false
			for i++; src[i] != '/' || class; i++ {
				switch src[i] {
				case '\\':
					i++
				case '[':
					class = true
				case ']':
					class = false
				}
			}
			i++
			value = true
		case wordByte(c):
			from := i
			for i < len(src) && wordByte(src[i]) {
				i++
			}
			switch src[from:i] {
			case "return", "typeof", "case", "in", "of", "await", "new", "delete", "void", "else", "do", "yield":
				value = false
			default:
				value = true
			}
		default:
			if c == '{' {
				depth++
			}
			if c == '}' {
				if hole && depth == 0 {
					return out, i + 1
				}
				depth--
			}
			value = c == ')' || c == ']' || c == '}'
			i++
		}
	}
	return out, i
}

func until(src string, i int, end string) int {
	if n := strings.Index(src[i:], end); n >= 0 {
		return i + n + len(end)
	}
	return len(src)
}

func wordByte(c byte) bool {
	return c == '_' || c == '$' || c >= 0x80 || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}
