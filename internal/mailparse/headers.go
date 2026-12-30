package mailparse

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/dlclark/regexp2"
)

// Headers wie mail.headers (processHeaders in mailparser): je Schluessel die Werte, bei den Einzel-Schluesseln nur
// der erste. Werte sind Text, Datum, Adressen, strukturierte Werte (Content-Type) oder Message-IDs.
type Headers struct {
	m     map[string][]HeaderValue
	order []string
}

// HeaderValue: ein Wert; welches Feld gilt, haengt vom Schluessel ab
type HeaderValue struct {
	Str         string       // Text (Standard, subject, message-id, priority)
	Date        time.Time    // date
	DateInvalid bool         // date: ungueltig, mailparser nimmt dann die aktuelle Zeit
	Addr        *AddressList // from, to, cc, bcc, sender, reply-to, delivered-to, return-path, ...
	Value       string       // content-type, content-disposition, dkim-signature: Wert ohne Parameter
	Params      map[string]string
	Refs        []string // references
	kind        int
}

const (
	hvStr = iota
	hvDate
	hvAddr
	hvStruct
	hvRefs
)

// Get liefert die Werte eines Schluessels (klein geschrieben)
func (h *Headers) Get(key string) []HeaderValue {
	if h == nil {
		return nil
	}
	return h.m[key]
}

// Has wie headers.has(key)
func (h *Headers) Has(key string) bool { return len(h.Get(key)) > 0 }

func (h *Headers) first(key string) *HeaderValue {
	v := h.Get(key)
	if len(v) == 0 {
		return nil
	}
	return &v[0]
}

// String eines Werts wie `${headers.get(key)}` in JavaScript (mehrere Werte mit Komma)
func (h *Headers) String(key string) string {
	var parts []string
	for _, v := range h.Get(key) {
		parts = append(parts, v.Str)
	}
	return strings.Join(parts, ",")
}

// Keys in der Reihenfolge des ersten Auftretens
func (h *Headers) Keys() []string { return append([]string(nil), h.order...) }

func (h *Headers) add(key string, v HeaderValue) {
	if h.m == nil {
		h.m = map[string][]HeaderValue{}
	}
	if _, ok := h.m[key]; !ok {
		h.order = append(h.order, key)
	}
	h.m[key] = append(h.m[key], v)
}

var singleKeys = map[string]bool{
	"message-id": true, "content-id": true, "from": true, "sender": true, "in-reply-to": true, "reply-to": true,
	"subject": true, "date": true, "content-disposition": true, "content-type": true, "content-transfer-encoding": true,
	"priority": true, "mime-version": true, "content-description": true, "precedence": true, "errors-to": true,
	"disposition-notification-to": true,
}

var addressKeys = map[string]bool{
	"from": true, "to": true, "cc": true, "bcc": true, "sender": true, "reply-to": true, "delivered-to": true,
	"return-path": true, "disposition-notification-to": true,
}

var reJSSpaces = mustRe2(jsS + `+`)

// processHeaders wie MailParser#processHeaders
func (p *parser) processHeaders(lines []headerLine) *Headers {
	h := &Headers{}
	for _, l := range lines {
		key := l.key
		_, value := headerValueUTF8(l.line)
		var hv HeaderValue
		keep := true
		switch key {
		case "content-type", "content-disposition", "dkim-signature":
			names := rfc2231ParamNames(value)
			st := parseHeaderValue(value)
			hv = HeaderValue{kind: hvStruct, Value: st.value, Params: st.params}
			if st.value != "" {
				hv.Value = decodeWords(st.value)
			}
			for k, v := range st.params {
				if !names[k] {
					st.params[k] = decodeWords(v)
				}
			}
		case "date":
			t, ok := parseJSDate(value, p.opt.Location)
			if !ok {
				t = p.opt.Now().UTC().Truncate(time.Millisecond)
			}
			hv = HeaderValue{kind: hvDate, Date: t, DateInvalid: !ok}
		case "subject":
			hv = HeaderValue{Str: decodeWords(value)}
			keep = hv.Str != ""
		case "references":
			v := decodeWords(value)
			var refs []string
			out, err := reJSSpaces.Replace(v, "\x00", -1, -1)
			if err != nil {
				out = v
			}
			for _, r := range strings.Split(out, "\x00") {
				if id, ok := ensureMessageIDFormat(r); ok {
					refs = append(refs, id)
				}
			}
			hv = HeaderValue{kind: hvRefs, Refs: refs}
		case "message-id", "in-reply-to":
			id, ok := ensureMessageIDFormat(decodeWords(value))
			hv = HeaderValue{Str: id}
			keep = ok
		case "priority", "x-priority", "x-msmail-priority", "importance":
			key = "priority"
			hv = HeaderValue{Str: parsePriority(value)}
		default:
			if addressKeys[key] {
				list := parseAddressList(value)
				decodeAddresses(list)
				if list == nil {
					list = []*Address{}
				}
				hv = HeaderValue{kind: hvAddr, Addr: &AddressList{Value: list, Text: addressesText(list)}}
			} else {
				hv = HeaderValue{Str: value}
				keep = value != ""
			}
		}
		if strings.HasPrefix(key, "list-") {
			// List-*-Kopfzeilen fasst mailparser unter "list" zusammen; die Aufrufer lesen sie roh
			continue
		}
		if !keep {
			continue
		}
		if hv.kind == hvRefs {
			if _, ok := h.m[key]; !ok {
				h.add(key, HeaderValue{kind: hvRefs})
				h.m[key] = h.m[key][:0]
			}
			for _, r := range hv.Refs {
				h.m[key] = append(h.m[key], HeaderValue{Str: r})
			}
			continue
		}
		h.add(key, hv)
	}
	for k, v := range h.m {
		if singleKeys[k] && len(v) > 1 {
			h.m[k] = v[:1]
		}
	}
	return h
}

func ensureMessageIDFormat(v string) (string, bool) {
	if v == "" {
		return "", false
	}
	if !strings.HasPrefix(v, "<") {
		v = "<" + v
	}
	if !strings.HasSuffix(v, ">") {
		v += ">"
	}
	return v, true
}

func parsePriority(v string) string {
	v = jsTrim(strings.ToLower(v))
	if n, ok := jsParseInt(v); ok {
		switch {
		case n == 3:
			return "normal"
		case n > 3:
			return "low"
		}
		return "high"
	}
	switch v {
	case "non-urgent", "low":
		return "low"
	case "urgent", "high":
		return "high"
	}
	return "normal"
}

// jsParseInt wie parseInt(v, 10) (fuehrender Leerraum, Vorzeichen, Ziffern bis zum ersten Fremdzeichen)
func jsParseInt(v string) (int, bool) {
	v = strings.TrimLeftFunc(v, isJSSpace)
	neg := false
	if strings.HasPrefix(v, "-") || strings.HasPrefix(v, "+") {
		neg = v[0] == '-'
		v = v[1:]
	}
	n, digits := 0, 0
	for _, c := range v {
		if c < '0' || c > '9' {
			break
		}
		if n < 1e9 {
			n = n*10 + int(c-'0')
		}
		digits++
	}
	if digits == 0 {
		return 0, false
	}
	if neg {
		n = -n
	}
	return n, true
}

var (
	reEncodedWordInAddr = mustRe2(`[=]\?[^?]+\?[BbQq]\?[^?]*\?[=]`)
	reSimpleAddr        = jsRe(`^[^\s@]+@[^\s@]+$`)
	reEncodedStart      = mustRe2(`[=]\?`)
)

func decodeAddresses(list []*Address) {
	for _, a := range list {
		a.Name = jsTrim(a.Name)
		if a.Name != "" {
			a.Name = decodeWords(a.Name)
		}
		if a.Address != "" && reTest(reEncodedWordInAddr, a.Address) {
			d := decodeWords(a.Address)
			if reTest(reSimpleAddr, d) && !reTest(reEncodedStart, d) {
				a.Address = d
			} else {
				a.Address = ""
			}
		}
		if strings.Contains(a.Address, "@xn--") {
			at := strings.LastIndexByte(a.Address, '@')
			if dom, ok := punycodeToUnicode(a.Address[at+1:]); ok {
				a.Address = a.Address[:at+1] + dom
			}
		}
		if a.isGroup {
			decodeAddresses(a.Group)
		}
	}
}

// addressesText wie getAddressesText
func addressesText(list []*Address) string {
	parts := make([]string, 0, len(list))
	for _, a := range list {
		var s string
		if a.Name != "" {
			s = `"` + strings.NewReplacer(`"`, `\"`, `\`, `\\`).Replace(a.Name) + `"`
			if a.isGroup {
				s += ": "
			}
		}
		if a.Address != "" {
			if a.Name != "" {
				s += " <" + a.Address + ">"
			} else {
				s += a.Address
			}
		}
		if a.isGroup {
			s += addressesText(a.Group) + ";"
		}
		parts = append(parts, s)
	}
	return strings.Join(parts, ", ")
}

// MarshalJSON wie in mail.from.value: {address, name} bzw. bei Gruppen {name, group}
func (a *Address) MarshalJSON() ([]byte, error) {
	if a.isGroup {
		g := a.Group
		if g == nil {
			g = []*Address{}
		}
		return json.Marshal(struct {
			Name  string     `json:"name"`
			Group []*Address `json:"group"`
		}{a.Name, g})
	}
	return json.Marshal(struct {
		Address string `json:"address"`
		Name    string `json:"name"`
	}{a.Address, a.Name})
}

// IsGroup: Eintrag ist eine Gruppe (Name: Mitglieder;)
func (a *Address) IsGroup() bool { return a.isGroup }

var _ = regexp2.ECMAScript

func (p *parser) fillHeaders(m *Mail) {
	h := m.Headers
	if v := h.first("subject"); v != nil {
		m.Subject, m.HasSubject = v.Str, true
	}
	if vals := h.Get("references"); len(vals) > 0 || h.m["references"] != nil {
		for _, v := range vals {
			m.References = append(m.References, v.Str)
		}
	}
	if v := h.first("date"); v != nil {
		m.Date, m.HasDate, m.DateInvalid = v.Date, true, v.DateInvalid
	}
	addr := func(k string) *AddressList {
		if v := h.first(k); v != nil {
			return v.Addr
		}
		return nil
	}
	m.From, m.To, m.Cc, m.Bcc, m.ReplyTo = addr("from"), addr("to"), addr("cc"), addr("bcc"), addr("reply-to")
	if vals := h.Get("to"); len(vals) > 1 {
		m.To = mergeAddressLists(vals)
	}
	if vals := h.Get("cc"); len(vals) > 1 {
		m.Cc = mergeAddressLists(vals)
	}
	if vals := h.Get("bcc"); len(vals) > 1 {
		m.Bcc = mergeAddressLists(vals)
	}
	if v := h.first("message-id"); v != nil {
		m.MessageID = v.Str
	}
	if v := h.first("in-reply-to"); v != nil {
		m.InReplyTo = v.Str
	}
}

// mergeAddressLists: Bei mehrfachen To-/Cc-Kopfzeilen ist mail.to in mailparser eine Liste von Adresslisten.
// Hier werden sie zu einer zusammengelegt; MultiTo sagt, dass es mehrere waren.
func mergeAddressLists(vals []HeaderValue) *AddressList {
	out := &AddressList{multi: true}
	var texts []string
	for _, v := range vals {
		if v.Addr == nil {
			continue
		}
		out.Value = append(out.Value, v.Addr.Value...)
		out.Lists = append(out.Lists, v.Addr)
		texts = append(texts, v.Addr.Text)
	}
	out.Text = strings.Join(texts, ", ")
	return out
}
