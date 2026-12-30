package htmltext

import (
	"encoding/base64"
	"encoding/binary"
)

// Entitaeten wie der EntityDecoder aus entities (in der Version, die htmlparser2 nutzt): derselbe Baum, dieselben
// Regeln fuer Text (Legacy, Entitaeten ohne Semikolon erlaubt) und Attribute.

var decodeTree = func() []uint16 {
	b, err := base64.StdEncoding.DecodeString(htmlDecodeTreeB64)
	if err != nil {
		panic(err)
	}
	out := make([]uint16, len(b)/2)
	for i := range out {
		out[i] = binary.LittleEndian.Uint16(b[2*i:])
	}
	return out
}()

const (
	flagValueLength  = 0xC000
	flagFlag13       = 0x2000
	flagBranchLength = 0x1F80
	flagJumpTable    = 0x7F
)

type decodeMode int

const (
	modeLegacy decodeMode = iota
	modeStrict
	modeAttribute
)

type entityState int

const (
	esEntityStart entityState = iota
	esNumericStart
	esNumericDecimal
	esNumericHex
	esNamedEntity
)

func isNumber(c byte) bool { return c >= '0' && c <= '9' }
func isHex(c byte) bool    { return (c >= 'A' && c <= 'F') || (c >= 'a' && c <= 'f') }
func isAlnum(c byte) bool {
	return (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || isNumber(c)
}

// entityDecoder: write liefert die Zahl der verbrauchten Zeichen (ab dem "&"), 0 fuer "keine Entitaet" oder -1,
// wenn die Eingabe zu Ende ist, bevor die Entitaet entschieden ist.
type entityDecoder struct {
	emit       func(cp rune, consumed int)
	state      entityState
	consumed   int
	result     int
	treeIndex  int
	excess     int
	mode       decodeMode
	runConsumd int
	numeric    int64
}

func (d *entityDecoder) start(mode decodeMode) {
	d.mode = mode
	d.state = esEntityStart
	d.result = 0
	d.numeric = 0
	d.treeIndex = 0
	d.excess = 1
	d.consumed = 1
	d.runConsumd = 0
}

func (d *entityDecoder) write(input string, offset int) int {
	switch d.state {
	case esEntityStart:
		if offset < len(input) && input[offset] == '#' {
			d.state = esNumericStart
			d.consumed++
			return d.numericStart(input, offset+1)
		}
		d.state = esNamedEntity
		return d.named(input, offset)
	case esNumericStart:
		return d.numericStart(input, offset)
	case esNumericDecimal:
		return d.decimal(input, offset)
	case esNumericHex:
		return d.hex(input, offset)
	}
	return d.named(input, offset)
}

func (d *entityDecoder) numericStart(input string, offset int) int {
	if offset >= len(input) {
		return -1
	}
	if input[offset]|0x20 == 'x' {
		d.state = esNumericHex
		d.consumed++
		return d.hex(input, offset+1)
	}
	d.state = esNumericDecimal
	return d.decimal(input, offset)
}

// Grosse Zahlen: JavaScript rechnet mit Gleitkomma, alles ueber 0x10FFFF wird ohnehin zu U+FFFD
func (d *entityDecoder) addDigit(base, digit int64) {
	if d.numeric <= 0x10FFFF {
		d.numeric = d.numeric*base + digit
	}
}

func (d *entityDecoder) hex(input string, offset int) int {
	for offset < len(input) {
		c := input[offset]
		if isNumber(c) || isHex(c) {
			var digit int64
			if c <= '9' {
				digit = int64(c - '0')
			} else {
				digit = int64(c|0x20) - 'a' + 10
			}
			d.addDigit(16, digit)
			d.consumed++
			offset++
		} else {
			return d.emitNumeric(c, 3)
		}
	}
	return -1
}

func (d *entityDecoder) decimal(input string, offset int) int {
	for offset < len(input) {
		c := input[offset]
		if isNumber(c) {
			d.addDigit(10, int64(c-'0'))
			d.consumed++
			offset++
		} else {
			return d.emitNumeric(c, 2)
		}
	}
	return -1
}

func (d *entityDecoder) emitNumeric(last byte, expected int) int {
	if d.consumed <= expected {
		return 0
	}
	if last == ';' {
		d.consumed++
	} else if d.mode == modeStrict {
		return 0
	}
	d.emit(replaceCodePoint(d.numeric), d.consumed)
	return d.consumed
}

func (d *entityDecoder) named(input string, offset int) int {
	tree := decodeTree
	current := tree[d.treeIndex]
	valueLength := int(current&flagValueLength) >> 14
	for offset < len(input) {
		if valueLength == 0 && current&flagFlag13 != 0 {
			runLength := int(current&flagBranchLength) >> 7
			if d.runConsumd == 0 {
				first := byte(current & flagJumpTable)
				if input[offset] != first {
					if d.result == 0 {
						return 0
					}
					return d.emitNotTerminated()
				}
				offset++
				d.excess++
				d.runConsumd++
			}
			for d.runConsumd < runLength {
				if offset >= len(input) {
					return -1
				}
				idx := d.runConsumd - 1
				packed := tree[d.treeIndex+1+(idx>>1)]
				var expected byte
				if idx%2 == 0 {
					expected = byte(packed & 0xff)
				} else {
					expected = byte(packed >> 8)
				}
				if input[offset] != expected {
					d.runConsumd = 0
					if d.result == 0 {
						return 0
					}
					return d.emitNotTerminated()
				}
				offset++
				d.excess++
				d.runConsumd++
			}
			d.runConsumd = 0
			d.treeIndex += 1 + (runLength >> 1)
			current = tree[d.treeIndex]
			valueLength = int(current&flagValueLength) >> 14
		}
		if offset >= len(input) {
			break
		}
		c := input[offset]
		if c == ';' && valueLength != 0 && current&flagFlag13 != 0 {
			return d.emitNamedData(d.treeIndex, valueLength, d.consumed+d.excess)
		}
		d.treeIndex = determineBranch(tree, current, d.treeIndex+max(1, valueLength), c)
		if d.treeIndex < 0 {
			if d.result == 0 || (d.mode == modeAttribute && (valueLength == 0 || c == '=' || isAlnum(c))) {
				return 0
			}
			return d.emitNotTerminated()
		}
		current = tree[d.treeIndex]
		valueLength = int(current&flagValueLength) >> 14
		if valueLength != 0 {
			if c == ';' {
				return d.emitNamedData(d.treeIndex, valueLength, d.consumed+d.excess)
			}
			if d.mode != modeStrict && current&flagFlag13 == 0 {
				d.result = d.treeIndex
				d.consumed += d.excess
				d.excess = 0
			}
		}
		offset++
		d.excess++
	}
	return -1
}

func (d *entityDecoder) emitNotTerminated() int {
	valueLength := int(decodeTree[d.result]&flagValueLength) >> 14
	d.emitNamedData(d.result, valueLength, d.consumed)
	return d.consumed
}

func (d *entityDecoder) emitNamedData(result, valueLength, consumed int) int {
	tree := decodeTree
	if valueLength == 1 {
		d.emit(rune(tree[result]&^(flagValueLength|flagFlag13)), consumed)
	} else {
		d.emit(rune(tree[result+1]), consumed)
	}
	if valueLength == 3 {
		d.emit(rune(tree[result+2]), consumed)
	}
	return consumed
}

// end am Ende der Eingabe
func (d *entityDecoder) end() int {
	switch d.state {
	case esNamedEntity:
		if d.result != 0 && (d.mode != modeAttribute || d.result == d.treeIndex) {
			return d.emitNotTerminated()
		}
		return 0
	case esNumericDecimal:
		return d.emitNumeric(0, 2)
	case esNumericHex:
		return d.emitNumeric(0, 3)
	}
	return 0
}

func determineBranch(tree []uint16, current uint16, nodeIndex int, c byte) int {
	branchCount := int(current&flagBranchLength) >> 7
	jumpOffset := int(current & flagJumpTable)
	if branchCount == 0 {
		if jumpOffset != 0 && int(c) == jumpOffset {
			return nodeIndex
		}
		return -1
	}
	if jumpOffset != 0 {
		v := int(c) - jumpOffset
		if v < 0 || v >= branchCount {
			return -1
		}
		return int(tree[nodeIndex+v]) - 1
	}
	slots := (branchCount + 1) >> 1
	lo, hi := 0, branchCount-1
	for lo <= hi {
		mid := (lo + hi) >> 1
		packed := tree[nodeIndex+(mid>>1)]
		key := int(packed>>((mid&1)*8)) & 0xff
		switch {
		case key < int(c):
			lo = mid + 1
		case key > int(c):
			hi = mid - 1
		default:
			return int(tree[nodeIndex+slots+mid])
		}
	}
	return -1
}

var c1Replacements = map[int64]rune{
	0: 0xFFFD, 128: 8364, 130: 8218, 131: 402, 132: 8222, 133: 8230, 134: 8224, 135: 8225, 136: 710, 137: 8240,
	138: 352, 139: 8249, 140: 338, 142: 381, 145: 8216, 146: 8217, 147: 8220, 148: 8221, 149: 8226, 150: 8211,
	151: 8212, 152: 732, 153: 8482, 154: 353, 155: 8250, 156: 339, 158: 382, 159: 376,
}

func replaceCodePoint(cp int64) rune {
	if (cp >= 0xD800 && cp <= 0xDFFF) || cp > 0x10FFFF {
		return 0xFFFD
	}
	if r, ok := c1Replacements[cp]; ok {
		return r
	}
	return rune(cp)
}
