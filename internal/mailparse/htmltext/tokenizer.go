package htmltext

// Tokenizer von htmlparser2 (HTML-Modus, Entitaeten dekodieren), Zustand fuer Zustand uebertragen. Die Eingabe
// ist eine Zeichenkette in einem Stueck; die Zustaende vergleichen nur ASCII, deshalb reicht es, ueber die Bytes
// von UTF-8 zu laufen statt ueber UTF-16-Einheiten.

type tokState int

const (
	sText tokState = iota + 1
	sBeforeTagName
	sInTagName
	sInSelfClosingTag
	sBeforeClosingTagName
	sInClosingTagName
	sAfterClosingTagName
	sBeforeAttributeName
	sInAttributeName
	sAfterAttributeName
	sBeforeAttributeValue
	sInAttributeValueDq
	sInAttributeValueSq
	sInAttributeValueNq
	sBeforeDeclaration
	sInDeclaration
	sInProcessingInstruction
	sBeforeComment
	sCDATASequence
	sInSpecialComment
	sInCommentLike
	sBeforeSpecialS
	sBeforeSpecialT
	sSpecialStartSequence
	sInSpecialTag
	sInEntity
)

type quoteType int

const (
	quoteNoValue quoteType = iota
	quoteUnquoted
	quoteSingle
	quoteDouble
)

var (
	seqCdata       = []byte("CDATA[")
	seqCdataEnd    = []byte("]]>")
	seqCommentEnd  = []byte("-->")
	seqScriptEnd   = []byte("</script")
	seqStyleEnd    = []byte("</style")
	seqTitleEnd    = []byte("</title")
	seqTextareaEnd = []byte("</textarea")
	seqXmpEnd      = []byte("</xmp")
)

func isWS(c byte) bool {
	return c == ' ' || c == '\n' || c == '\t' || c == '\f' || c == '\r'
}

func isEndOfTagSection(c byte) bool { return c == '/' || c == '>' || isWS(c) }

func isASCIIAlpha(c byte) bool { return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') }

// tokenizerCallbacks: die Ereignisse, die der Parser bekommt (Positionen in der Eingabe)
type tokenizerCallbacks interface {
	ontext(start, end int)
	ontextentity(cp rune, end int)
	onattribdata(start, end int)
	onattribentity(cp rune)
	onattribend(q quoteType, end int)
	onattribname(start, end int)
	oncdata(start, end, offset int)
	onclosetag(start, end int)
	oncomment(start, end, offset int)
	ondeclaration(start, end int)
	onend()
	onopentagend(end int)
	onopentagname(start, end int)
	onprocessinginstruction(start, end int)
	onselfclosingtag(end int)
}

type tokenizer struct {
	cbs           tokenizerCallbacks
	state         tokState
	buffer        string
	sectionStart  int
	index         int
	entityStart   int
	baseState     tokState
	isSpecial     bool
	currentSeq    []byte
	sequenceIndex int
	decoder       entityDecoder
}

func newTokenizer(cbs tokenizerCallbacks) *tokenizer {
	t := &tokenizer{cbs: cbs, state: sText, baseState: sText}
	t.decoder.emit = t.emitCodePoint
	return t
}

func (t *tokenizer) run(s string) {
	t.buffer = s
	t.parse()
	t.finish()
}

func (t *tokenizer) stateText(c byte) {
	if c == '<' {
		if t.index > t.sectionStart {
			t.cbs.ontext(t.sectionStart, t.index)
		}
		t.state = sBeforeTagName
		t.sectionStart = t.index
	} else if c == '&' {
		t.startEntity()
	}
}

func (t *tokenizer) stateSpecialStartSequence(c byte) {
	isEnd := t.sequenceIndex == len(t.currentSeq)
	var isMatch bool
	if isEnd {
		isMatch = isEndOfTagSection(c)
	} else {
		isMatch = c|0x20 == t.currentSeq[t.sequenceIndex]
	}
	if !isMatch {
		t.isSpecial = false
	} else if !isEnd {
		t.sequenceIndex++
		return
	}
	t.sequenceIndex = 0
	t.state = sInTagName
	t.stateInTagName(c)
}

func sameSeq(a, b []byte) bool { return len(a) == len(b) && len(a) > 0 && &a[0] == &b[0] }

func (t *tokenizer) stateInSpecialTag(c byte) {
	if t.sequenceIndex == len(t.currentSeq) {
		if c == '>' || isWS(c) {
			endOfText := t.index - len(t.currentSeq)
			if t.sectionStart < endOfText {
				actual := t.index
				t.index = endOfText
				t.cbs.ontext(t.sectionStart, endOfText)
				t.index = actual
			}
			t.isSpecial = false
			t.sectionStart = endOfText + 2
			t.stateInClosingTagName(c)
			return
		}
		t.sequenceIndex = 0
	}
	if c|0x20 == t.currentSeq[t.sequenceIndex] {
		t.sequenceIndex++
	} else if t.sequenceIndex == 0 {
		if sameSeq(t.currentSeq, seqTitleEnd) {
			if c == '&' {
				t.startEntity()
			}
		} else if t.fastForwardTo('<') {
			t.sequenceIndex = 1
		}
	} else {
		if c == '<' {
			t.sequenceIndex = 1
		} else {
			t.sequenceIndex = 0
		}
	}
}

func (t *tokenizer) stateCDATASequence(c byte) {
	if c == seqCdata[t.sequenceIndex] {
		t.sequenceIndex++
		if t.sequenceIndex == len(seqCdata) {
			t.state = sInCommentLike
			t.currentSeq = seqCdataEnd
			t.sequenceIndex = 0
			t.sectionStart = t.index + 1
		}
	} else {
		t.sequenceIndex = 0
		t.state = sInDeclaration
		t.stateInDeclaration(c)
	}
}

func (t *tokenizer) fastForwardTo(c byte) bool {
	for {
		t.index++
		if t.index >= len(t.buffer) {
			break
		}
		if t.buffer[t.index] == c {
			return true
		}
	}
	t.index = len(t.buffer) - 1
	return false
}

func (t *tokenizer) stateInCommentLike(c byte) {
	if c == t.currentSeq[t.sequenceIndex] {
		t.sequenceIndex++
		if t.sequenceIndex == len(t.currentSeq) {
			if sameSeq(t.currentSeq, seqCdataEnd) {
				t.cbs.oncdata(t.sectionStart, t.index, 2)
			} else {
				t.cbs.oncomment(t.sectionStart, t.index, 2)
			}
			t.sequenceIndex = 0
			t.sectionStart = t.index + 1
			t.state = sText
		}
	} else if t.sequenceIndex == 0 {
		if t.fastForwardTo(t.currentSeq[0]) {
			t.sequenceIndex = 1
		}
	} else if c != t.currentSeq[t.sequenceIndex-1] {
		t.sequenceIndex = 0
	}
}

func (t *tokenizer) startSpecial(seq []byte, offset int) {
	t.isSpecial = true
	t.currentSeq = seq
	t.sequenceIndex = offset
	t.state = sSpecialStartSequence
}

func (t *tokenizer) stateBeforeTagName(c byte) {
	switch {
	case c == '!':
		t.state = sBeforeDeclaration
		t.sectionStart = t.index + 1
	case c == '?':
		t.state = sInProcessingInstruction
		t.sectionStart = t.index + 1
	case isASCIIAlpha(c):
		lower := c | 0x20
		t.sectionStart = t.index
		if lower == seqScriptEnd[2] {
			t.state = sBeforeSpecialS
		} else if lower == seqTitleEnd[2] || lower == seqXmpEnd[2] {
			t.state = sBeforeSpecialT
		} else {
			t.state = sInTagName
		}
	case c == '/':
		t.state = sBeforeClosingTagName
	default:
		t.state = sText
		t.stateText(c)
	}
}

func (t *tokenizer) stateInTagName(c byte) {
	if isEndOfTagSection(c) {
		t.cbs.onopentagname(t.sectionStart, t.index)
		t.sectionStart = -1
		t.state = sBeforeAttributeName
		t.stateBeforeAttributeName(c)
	}
}

func (t *tokenizer) stateBeforeClosingTagName(c byte) {
	if isWS(c) {
		return
	}
	if c == '>' {
		t.state = sText
	} else {
		if isASCIIAlpha(c) {
			t.state = sInClosingTagName
		} else {
			t.state = sInSpecialComment
		}
		t.sectionStart = t.index
	}
}

func (t *tokenizer) stateInClosingTagName(c byte) {
	if c == '>' || isWS(c) {
		t.cbs.onclosetag(t.sectionStart, t.index)
		t.sectionStart = -1
		t.state = sAfterClosingTagName
		t.stateAfterClosingTagName(c)
	}
}

func (t *tokenizer) stateAfterClosingTagName(c byte) {
	if c == '>' || t.fastForwardTo('>') {
		t.state = sText
		t.sectionStart = t.index + 1
	}
}

func (t *tokenizer) stateBeforeAttributeName(c byte) {
	if c == '>' {
		t.cbs.onopentagend(t.index)
		if t.isSpecial {
			t.state = sInSpecialTag
			t.sequenceIndex = 0
		} else {
			t.state = sText
		}
		t.sectionStart = t.index + 1
	} else if c == '/' {
		t.state = sInSelfClosingTag
	} else if !isWS(c) {
		t.state = sInAttributeName
		t.sectionStart = t.index
	}
}

func (t *tokenizer) stateInSelfClosingTag(c byte) {
	if c == '>' {
		t.cbs.onselfclosingtag(t.index)
		t.state = sText
		t.sectionStart = t.index + 1
		t.isSpecial = false
	} else if !isWS(c) {
		t.state = sBeforeAttributeName
		t.stateBeforeAttributeName(c)
	}
}

func (t *tokenizer) stateInAttributeName(c byte) {
	if c == '=' || isEndOfTagSection(c) {
		t.cbs.onattribname(t.sectionStart, t.index)
		t.sectionStart = t.index
		t.state = sAfterAttributeName
		t.stateAfterAttributeName(c)
	}
}

func (t *tokenizer) stateAfterAttributeName(c byte) {
	if c == '=' {
		t.state = sBeforeAttributeValue
	} else if c == '/' || c == '>' {
		t.cbs.onattribend(quoteNoValue, t.sectionStart)
		t.sectionStart = -1
		t.state = sBeforeAttributeName
		t.stateBeforeAttributeName(c)
	} else if !isWS(c) {
		t.cbs.onattribend(quoteNoValue, t.sectionStart)
		t.state = sInAttributeName
		t.sectionStart = t.index
	}
}

func (t *tokenizer) stateBeforeAttributeValue(c byte) {
	if c == '"' {
		t.state = sInAttributeValueDq
		t.sectionStart = t.index + 1
	} else if c == '\'' {
		t.state = sInAttributeValueSq
		t.sectionStart = t.index + 1
	} else if !isWS(c) {
		t.sectionStart = t.index
		t.state = sInAttributeValueNq
		t.stateInAttributeValueNoQuotes(c)
	}
}

func (t *tokenizer) handleInAttributeValue(c, quote byte) {
	if c == quote {
		t.cbs.onattribdata(t.sectionStart, t.index)
		t.sectionStart = -1
		q := quoteSingle
		if quote == '"' {
			q = quoteDouble
		}
		t.cbs.onattribend(q, t.index+1)
		t.state = sBeforeAttributeName
	} else if c == '&' {
		t.startEntity()
	}
}

func (t *tokenizer) stateInAttributeValueNoQuotes(c byte) {
	if isWS(c) || c == '>' {
		t.cbs.onattribdata(t.sectionStart, t.index)
		t.sectionStart = -1
		t.cbs.onattribend(quoteUnquoted, t.index)
		t.state = sBeforeAttributeName
		t.stateBeforeAttributeName(c)
	} else if c == '&' {
		t.startEntity()
	}
}

func (t *tokenizer) stateBeforeDeclaration(c byte) {
	if c == '[' {
		t.state = sCDATASequence
		t.sequenceIndex = 0
	} else if c == '-' {
		t.state = sBeforeComment
	} else {
		t.state = sInDeclaration
	}
}

func (t *tokenizer) stateInDeclaration(c byte) {
	if c == '>' || t.fastForwardTo('>') {
		t.cbs.ondeclaration(t.sectionStart, t.index)
		t.state = sText
		t.sectionStart = t.index + 1
	}
}

func (t *tokenizer) stateInProcessingInstruction(c byte) {
	if c == '>' || t.fastForwardTo('>') {
		t.cbs.onprocessinginstruction(t.sectionStart, t.index)
		t.state = sText
		t.sectionStart = t.index + 1
	}
}

func (t *tokenizer) stateBeforeComment(c byte) {
	if c == '-' {
		t.state = sInCommentLike
		t.currentSeq = seqCommentEnd
		t.sequenceIndex = 2
		t.sectionStart = t.index + 1
	} else {
		t.state = sInDeclaration
	}
}

func (t *tokenizer) stateInSpecialComment(c byte) {
	if c == '>' || t.fastForwardTo('>') {
		t.cbs.oncomment(t.sectionStart, t.index, 0)
		t.state = sText
		t.sectionStart = t.index + 1
	}
}

func (t *tokenizer) stateBeforeSpecialS(c byte) {
	lower := c | 0x20
	if lower == seqScriptEnd[3] {
		t.startSpecial(seqScriptEnd, 4)
	} else if lower == seqStyleEnd[3] {
		t.startSpecial(seqStyleEnd, 4)
	} else {
		t.state = sInTagName
		t.stateInTagName(c)
	}
}

func (t *tokenizer) stateBeforeSpecialT(c byte) {
	switch c | 0x20 {
	case seqTitleEnd[3]:
		t.startSpecial(seqTitleEnd, 4)
	case seqTextareaEnd[3]:
		t.startSpecial(seqTextareaEnd, 4)
	case seqXmpEnd[3]:
		t.startSpecial(seqXmpEnd, 4)
	default:
		t.state = sInTagName
		t.stateInTagName(c)
	}
}

func (t *tokenizer) startEntity() {
	t.baseState = t.state
	t.state = sInEntity
	t.entityStart = t.index
	mode := modeAttribute
	if t.baseState == sText || t.baseState == sInSpecialTag {
		mode = modeLegacy
	}
	t.decoder.start(mode)
}

func (t *tokenizer) stateInEntity() {
	length := t.decoder.write(t.buffer, t.index)
	if length >= 0 {
		t.state = t.baseState
		if length == 0 {
			t.index--
		}
	} else {
		if t.index < len(t.buffer) && t.buffer[t.index] == '&' {
			t.state = t.baseState
			t.index--
			return
		}
		t.index = len(t.buffer) - 1
	}
}

func (t *tokenizer) cleanup() {
	if t.sectionStart != t.index {
		if t.state == sText || (t.state == sInSpecialTag && t.sequenceIndex == 0) {
			t.cbs.ontext(t.sectionStart, t.index)
			t.sectionStart = t.index
		} else if t.state == sInAttributeValueDq || t.state == sInAttributeValueSq || t.state == sInAttributeValueNq {
			t.cbs.onattribdata(t.sectionStart, t.index)
			t.sectionStart = t.index
		}
	}
}

func (t *tokenizer) parse() {
	for t.index < len(t.buffer) {
		c := t.buffer[t.index]
		switch t.state {
		case sText:
			t.stateText(c)
		case sSpecialStartSequence:
			t.stateSpecialStartSequence(c)
		case sInSpecialTag:
			t.stateInSpecialTag(c)
		case sCDATASequence:
			t.stateCDATASequence(c)
		case sInAttributeValueDq:
			t.handleInAttributeValue(c, '"')
		case sInAttributeName:
			t.stateInAttributeName(c)
		case sInCommentLike:
			t.stateInCommentLike(c)
		case sInSpecialComment:
			t.stateInSpecialComment(c)
		case sBeforeAttributeName:
			t.stateBeforeAttributeName(c)
		case sInTagName:
			t.stateInTagName(c)
		case sInClosingTagName:
			t.stateInClosingTagName(c)
		case sBeforeTagName:
			t.stateBeforeTagName(c)
		case sAfterAttributeName:
			t.stateAfterAttributeName(c)
		case sInAttributeValueSq:
			t.handleInAttributeValue(c, '\'')
		case sBeforeAttributeValue:
			t.stateBeforeAttributeValue(c)
		case sBeforeClosingTagName:
			t.stateBeforeClosingTagName(c)
		case sAfterClosingTagName:
			t.stateAfterClosingTagName(c)
		case sBeforeSpecialS:
			t.stateBeforeSpecialS(c)
		case sBeforeSpecialT:
			t.stateBeforeSpecialT(c)
		case sInAttributeValueNq:
			t.stateInAttributeValueNoQuotes(c)
		case sInSelfClosingTag:
			t.stateInSelfClosingTag(c)
		case sInDeclaration:
			t.stateInDeclaration(c)
		case sBeforeDeclaration:
			t.stateBeforeDeclaration(c)
		case sBeforeComment:
			t.stateBeforeComment(c)
		case sInProcessingInstruction:
			t.stateInProcessingInstruction(c)
		case sInEntity:
			t.stateInEntity()
		}
		t.index++
	}
	t.cleanup()
}

func (t *tokenizer) finish() {
	if t.state == sInEntity {
		t.decoder.end()
		t.state = t.baseState
	}
	t.handleTrailingData()
	t.cbs.onend()
}

func (t *tokenizer) handleTrailingData() {
	end := len(t.buffer)
	if t.sectionStart >= end {
		return
	}
	switch t.state {
	case sInCommentLike:
		if sameSeq(t.currentSeq, seqCdataEnd) {
			t.cbs.oncdata(t.sectionStart, end, 0)
		} else {
			t.cbs.oncomment(t.sectionStart, end, 0)
		}
	case sInTagName, sBeforeAttributeName, sBeforeAttributeValue, sAfterAttributeName, sInAttributeName,
		sInAttributeValueSq, sInAttributeValueDq, sInAttributeValueNq, sInClosingTagName:
		// angefangenes Tag am Ende: wird verworfen
	default:
		t.cbs.ontext(t.sectionStart, end)
	}
}

func (t *tokenizer) emitCodePoint(cp rune, consumed int) {
	if t.baseState != sText && t.baseState != sInSpecialTag {
		if t.sectionStart < t.entityStart {
			t.cbs.onattribdata(t.sectionStart, t.entityStart)
		}
		t.sectionStart = t.entityStart + consumed
		t.index = t.sectionStart - 1
		t.cbs.onattribentity(cp)
	} else {
		if t.sectionStart < t.entityStart {
			t.cbs.ontext(t.sectionStart, t.entityStart)
		}
		t.sectionStart = t.entityStart + consumed
		t.index = t.sectionStart - 1
		t.cbs.ontextentity(cp, t.sectionStart)
	}
}
