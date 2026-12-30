package mailparse

import (
	"bytes"
	"errors"
	"regexp"
	"strings"
)

// Zerlegen in MIME-Teile wie der Splitter von mailsplit (@zone-eu/mailsplit), den mailparser nutzt: zeilenweise,
// Trenner nur fuer den eigenen und den direkten Eltern-Teil, eingebettete Mails (message/rfc822, inline, 7bit/8bit/
// binary) werden mit zerlegt. Der Zeilenumbruch vor einem Trenner gehoert zum Trenner.

const (
	maxHeadSize    = 1 << 20
	maxChildNodes  = 1000
	stateHead      = 1
	stateBody      = 2
	boundaryChild  = 1
	boundaryEnd    = 2
	boundarySib    = 3
	boundaryParent = 4
)

var errMaxLen = errors.New("Max header size for a MIME node exceeded")
var errMaxChild = errors.New("Max allowed child nodes exceeded")

type mimeNode struct {
	parent         *mimeNode
	parentBoundary []byte
	parentOwner    *mimeNode
	headerChunks   [][]byte
	headerLen      int
	headerCost     int // wie MimeNode#headerCost: jede Zeile zaehlt mindestens 64 Bytes
	parsed         bool
	lines          []headerLine

	contentType string // klein, "" = keiner
	charset     string
	hasCharset  bool
	disposition string
	encoding    string
	filename    string
	flowed      bool
	delSp       bool
	multipart   string
	boundary    []byte
	rfc822      bool
	messageNode bool

	// Inhalt: Stuecke so, wie mailsplit sie an den Decoder gibt
	body     [][]byte
	emitted  bool
	children []*mimeNode
}

func (n *mimeNode) root() bool { return n.parent == nil }

func (n *mimeNode) addHeaderChunk(line []byte) {
	n.headerChunks = append(n.headerChunks, line)
	n.headerLen += len(line)
	if string(line) == "\n" || string(line) == "\r\n" {
		n.headerCost += len(line)
	} else {
		n.headerCost += max(len(line), 64)
	}
}

// parseHeaders wie MimeNode#parseHeaders
func (n *mimeNode) parseHeaders() {
	if n.parsed {
		return
	}
	n.parsed = true
	n.lines = parseHeaderBlock(bytes.Join(n.headerChunks, nil))
	dispHeader := getFirstValue(n.lines, "content-disposition")
	disp := parseHeaderValue(dispHeader)
	var contentHeader string
	if hasKey(n.lines, "content-type") {
		contentHeader = getFirstValue(n.lines, "content-type")
	} else {
		if fn := disp.params["filename"]; fn != "" {
			ext := strings.TrimPrefix(nodeExt(pathBase(fn)), ".")
			if ext != "" {
				contentHeader = detectMimeType(ext)
			}
		}
		if contentHeader == "" {
			if strings.EqualFold(disp.value, "attachment") && disp.hasValue {
				contentHeader = "application/octet-stream"
			} else {
				contentHeader = "text/plain"
			}
		}
	}
	ct := parseHeaderValue(contentHeader)
	enc := getFirstValue(n.lines, "content-transfer-encoding")
	enc = reParenComment.ReplaceAllString(enc, "")
	n.encoding = jsTrim(strings.ToLower(enc))
	n.contentType = jsTrim(strings.ToLower(ct.value))
	if v, ok := ct.params["charset"]; ok && v != "" {
		n.charset, n.hasCharset = v, true
	}
	n.disposition = jsTrim(strings.ToLower(disp.value))
	if n.disposition != "" {
		n.disposition = decodeWords(n.disposition)
	}
	n.filename = disp.params["filename"]
	if n.filename == "" {
		n.filename = ct.params["name"]
	}
	if f := ct.params["format"]; f != "" && jsTrim(strings.ToLower(f)) == "flowed" {
		n.flowed = true
		if d := ct.params["delsp"]; d != "" && jsTrim(strings.ToLower(d)) == "yes" {
			n.delSp = true
		}
	}
	if n.filename != "" {
		// in RFC-2231-Form hat libmime den Parameter schon dekodiert
		var decoded bool
		if disp.params["filename"] != "" {
			decoded = rfc2231ParamNames(dispHeader)["filename"]
		} else {
			decoded = rfc2231ParamNames(contentHeader)["name"]
		}
		if !decoded {
			n.filename = decodeWords(n.filename)
		}
	}
	if i := strings.IndexByte(n.contentType, '/'); i >= 0 && n.contentType[:i] == "multipart" {
		n.multipart = n.contentType[i+1:]
	}
	if b := ct.params["boundary"]; b != "" {
		n.boundary = []byte(b)
	}
	n.rfc822 = n.contentType == "message/rfc822"
}

// pathBase wie pathlib.parse(name) unter Windows-Node: der letzte Teil nach / oder \
func pathBase(name string) string {
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		return name[i+1:]
	}
	return name
}

type splitter struct {
	node           *mimeNode
	state          int
	inEpilogue     bool
	nodeCounter    int
	rootNode       *mimeNode
	delimiterOwner *mimeNode
	order          []*mimeNode // Teile in der Reihenfolge, in der mailsplit sie meldet
}

func (s *splitter) newNode(parent *mimeNode) {
	n := &mimeNode{parent: parent}
	if parent != nil {
		n.parentBoundary = parent.boundary
		n.parentOwner = parent
	}
	s.node = n
	s.state = stateHead
	s.nodeCounter++
	s.inEpilogue = false
	if s.rootNode == nil {
		s.rootNode = n
	}
}

func (s *splitter) emit(n *mimeNode) {
	if n.emitted {
		return
	}
	n.emitted = true
	if n.parent != nil {
		n.parent.children = append(n.parent.children, n)
	}
	s.order = append(s.order, n)
}

func compareBoundary(line []byte, start int, boundary []byte) int {
	if len(line) < len(boundary)+3+start || len(line) > len(boundary)+6+start {
		return 0
	}
	if !bytes.Equal(line[start+2:start+2+len(boundary)], boundary) {
		return 0
	}
	pos := 0
	for i := len(boundary) + 2 + start; i < len(line); i++ {
		c := line[i]
		if pos == 0 && (c == '\r' || c == '\n') {
			return boundaryChild
		}
		if pos == 0 && c != '-' {
			return 0
		}
		if pos == 1 && c != '-' {
			return 0
		}
		if pos == 2 && c != '\r' && c != '\n' {
			return 0
		}
		if pos == 3 && c != '\n' {
			return 0
		}
		pos++
	}
	return boundaryEnd
}

func (s *splitter) checkBoundary(line []byte) int {
	start := 0
	if len(line) >= 1 && (line[0] == '\r' || line[0] == '\n') {
		start++
		if len(line) >= 2 && line[0] == '\r' && line[1] == '\n' {
			start++
		}
	}
	if len(line) < 4 || len(line) < start+2 || line[start] != '-' || line[start+1] != '-' {
		return 0
	}
	if !s.inEpilogue && len(s.node.boundary) > 0 {
		if b := compareBoundary(line, start, s.node.boundary); b != 0 {
			return b
		}
	}
	// Ein Trenner jedes offenen umgebenden Mehrteilers beendet alles darunter (mailsplit 5.4.26)
	for owner := s.node.parentOwner; owner != nil; owner = owner.parentOwner {
		if len(owner.boundary) > 0 {
			if b := compareBoundary(line, start, owner.boundary); b != 0 {
				s.delimiterOwner = owner
				return b + 2
			}
		}
	}
	return 0
}

// split zerlegt die ganze Eingabe (ein Stueck, wie simpleParser sie bekommt). Der Inhalt eines Teils kommt in
// denselben Stuecken wie bei mailsplit: alles bis zur letzten vollstaendigen Zeile, dann die angefangene Zeile.
func split(input []byte) (*mimeNode, error) {
	s := &splitter{}
	s.newNode(nil)
	pos := 0
	var group []byte
	var groupNode *mimeNode
	var pending []byte
	for pos < len(input) {
		nl := bytes.IndexByte(input[pos:], '\n')
		if nl < 0 {
			pending = input[pos:]
			break
		}
		line := input[pos : pos+nl+1]
		pos += nl + 1
		kind, flush, err := s.processLine(line, false)
		if err != nil {
			return nil, err
		}
		if kind == lineBody {
			if groupNode != s.node {
				groupNode, group = s.node, nil
			}
			group = append(group, line...)
			continue
		}
		if groupNode == nil {
			continue
		}
		// Ein Trenner beendet den Inhalt; sein Zeilenumbruch davor gehoert zum Trenner. Bleibt dabei nichts uebrig,
		// meldet mailsplit vor einem weiteren Teil die Zeile trotzdem (ungekuerzt), vor einem Ende nichts.
		g := group
		if groupNode.parent != nil {
			g = trimLineEnd(group)
		}
		switch {
		case len(g) > 0:
			groupNode.body = append(groupNode.body, g)
		case flush:
			groupNode.body = append(groupNode.body, group)
		}
		groupNode, group = nil, nil
	}
	if groupNode != nil {
		g := group
		if groupNode.parent != nil {
			t := trimLineEnd(g)
			pending = append(append([]byte(nil), g[len(t):]...), pending...)
			g = t
		}
		if len(g) > 0 {
			groupNode.body = append(groupNode.body, g)
		}
	}
	line := pending
	if line == nil {
		line = []byte{}
	}
	kind, _, err := s.processLine(line, true)
	if err != nil {
		return nil, err
	}
	if kind == lineBody && len(line) > 0 {
		s.node.body = append(s.node.body, line)
	}
	return s.rootNode, nil
}

func trimLineEnd(b []byte) []byte {
	if len(b) > 0 && b[len(b)-1] == '\n' {
		b = b[:len(b)-1]
		if len(b) > 0 && b[len(b)-1] == '\r' {
			b = b[:len(b)-1]
		}
	}
	return b
}

type lineKind int

const (
	lineNone lineKind = iota
	lineBoundary
	lineHeader
	lineBody
	lineData
)

func (s *splitter) processLine(line []byte, final bool) (kind lineKind, flush bool, err error) {
	if s.nodeCounter > maxChildNodes {
		return lineNone, false, errMaxChild
	}
	if b := s.checkBoundary(line); b != 0 {
		switch b {
		case boundaryChild:
			s.newNode(s.node)
		case boundaryEnd:
		case boundarySib:
			s.newNode(s.delimiterOwner)
		case boundaryParent:
			if s.node.headerLen > 0 && !s.node.parsed {
				s.node.parseHeaders()
				s.emit(s.node)
			}
			if p := s.delimiterOwner; p != nil {
				s.node = p
				s.inEpilogue = true
			}
			s.state = stateBody
		}
		return lineBoundary, b == boundaryChild || b == boundarySib, nil
	}
	switch s.state {
	case stateHead:
		s.node.addHeaderChunk(line)
		if s.node.headerCost > maxHeadSize {
			return lineNone, false, errMaxLen
		}
		if final || (len(line) == 1 && line[0] == '\n') || (len(line) == 2 && line[0] == '\r' && line[1] == '\n') {
			cur := s.node
			cur.parseHeaders()
			s.emit(cur)
			if cur.contentType == "message/rfc822" && (cur.encoding == "" || cur.encoding == "7bit" || cur.encoding == "8bit" || cur.encoding == "binary") && cur.disposition == "inline" {
				cur.messageNode = true
				s.newNode(cur)
				if cur.parent != nil {
					s.node.parentBoundary = cur.parent.boundary
					s.node.parentOwner = cur.parent
				}
			} else {
				s.state = stateBody
			}
		}
		return lineHeader, false, nil
	case stateBody:
		if s.node.multipart != "" {
			return lineData, false, nil
		}
		return lineBody, false, nil
	}
	return lineNone, false, nil
}

// detectMimeType wie libmime.detectMimeType
func detectMimeType(ext string) string {
	ext = strings.ToLower(ext)
	ext = strings.Map(func(r rune) rune {
		if isJSSpace(r) {
			return -1
		}
		return r
	}, ext)
	ext = strings.TrimPrefix(ext, ".")
	if i := strings.LastIndexByte(ext, '.'); i >= 0 {
		ext = ext[i+1:]
	}
	if v, ok := mimeTypeOfExt[ext]; ok {
		return v
	}
	return "application/octet-stream"
}

var reParenComment = regexp.MustCompile(`\(.*\)`)

// nodeExt wie path.parse(base).ext: ab dem letzten Punkt, aber nicht fuer einen Punkt nur am Anfang
func nodeExt(base string) string {
	i := strings.LastIndexByte(base, '.')
	if i <= 0 {
		return ""
	}
	return base[i:]
}
