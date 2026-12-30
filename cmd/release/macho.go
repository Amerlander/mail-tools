package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
)

// codesign writes its seal into the program file: at the end of each of the two programs (for Apple's own processors and Intel's) a block of check sums, and
// at the start the place and size of that block. Go does the same for Apple's processors when it builds. So both files are compared without the
// block and what points to it; everything that runs has to be the same, to the last byte. Of the block itself only what a plain seal has is
// allowed, above all no rights that the app would ask macOS for.

const (
	fatMagic      = 0xcafebabe
	fatAlign      = 14
	machoMagic    = 0xfeedfacf
	loadSegment   = 0x19
	loadSignature = 0x1d
	machoHeader   = 32

	sealMagic  = 0xfade0cc0
	sealSums   = 0       // check sums of the program
	sealNeeds  = 2       // requirements: an empty list
	sealSigner = 0x10000 // who vouches for it: nobody
)

func compareSealed(theirs, ours []byte) error {
	a, err := programs(theirs)
	if err != nil {
		return err
	}
	b, err := programs(ours)
	if err != nil {
		return err
	}
	if len(a) != len(b) {
		return errors.New("nicht für dieselben Prozessoren")
	}
	for i := range a {
		if a[i].cpu != b[i].cpu {
			return errors.New("nicht für dieselben Prozessoren")
		}
		x, seal, err := unsealed(a[i].file)
		if err != nil {
			return err
		}
		y, old, err := unsealed(b[i].file)
		if err != nil {
			return err
		}
		// the block starts at a multiple of 16
		if len(x) > len(y) && len(x) < len(y)+16 && len(bytes.Trim(x[len(y):], "\x00")) == 0 {
			x = x[:len(y)]
		}
		if !bytes.Equal(x, y) {
			return errors.New("nicht das Programm, das hier aus dem Quelltext entsteht")
		}
		if err := plainSeal(seal, old); err != nil {
			return err
		}
	}
	return nil
}

type program struct {
	cpu  [2]uint32
	file []byte
}

// programs of a file that holds one for each processor (universal in cmd/build), with nothing in between.
func programs(b []byte) ([]program, error) {
	bad := errors.New("kein Programm für beide Prozessoren des Mac")
	if magic(b) != fatMagic || len(b) < 8 {
		return nil, bad
	}
	n := binary.BigEndian.Uint32(b[4:])
	if n != 2 || len(b) < 8+20*2 {
		return nil, bad
	}
	var list []program
	end := uint32(8 + 20*n)
	for i := range n {
		var e [5]uint32 // processor, its kind, start, size, alignment
		binary.Read(bytes.NewReader(b[8+20*i:]), binary.BigEndian, &e)
		start := (end + 1<<fatAlign - 1) >> fatAlign << fatAlign
		if e[2] != start || e[4] != fatAlign || uint64(start)+uint64(e[3]) > uint64(len(b)) || len(bytes.Trim(b[end:start], "\x00")) > 0 {
			return nil, bad
		}
		end = start + e[3]
		list = append(list, program{[2]uint32{e[0], e[1]}, b[start:end]})
	}
	if int(end) != len(b) {
		return nil, bad
	}
	return list, nil
}

// unsealed returns the program without its seal, and the seal, empty if it has none.
func unsealed(file []byte) (code, seal []byte, err error) {
	bad := errors.New("das Programm für den Mac ist anders aufgebaut als erwartet")
	b := bytes.Clone(file)
	le := binary.LittleEndian
	if len(b) < machoHeader || le.Uint32(b) != machoMagic {
		return nil, nil, bad
	}
	count, size := le.Uint32(b[16:]), le.Uint32(b[20:])
	if uint64(machoHeader)+uint64(size) > uint64(len(b)) {
		return nil, nil, bad
	}
	commands := b[machoHeader : machoHeader+size]
	end := uint32(len(b)) // of the code
	at := uint32(0)
	var last []byte // the segment that holds the seal
	for i := range count {
		if uint64(at)+16 > uint64(size) {
			return nil, nil, bad
		}
		kind, length := le.Uint32(commands[at:]), le.Uint32(commands[at+4:])
		if length < 16 || uint64(at)+uint64(length) > uint64(size) {
			return nil, nil, bad
		}
		c := commands[at : at+length]
		switch kind {
		case loadSegment:
			if length < 72 {
				return nil, nil, bad
			}
			if string(bytes.TrimRight(c[8:24], "\x00")) == "__LINKEDIT" {
				if last != nil {
					return nil, nil, bad
				}
				last = c
			}
		case loadSignature:
			start, n := le.Uint32(c[8:]), le.Uint32(c[12:])
			if i != count-1 || length != 16 || start < machoHeader+size || uint64(start)+uint64(n) != uint64(len(b)) {
				return nil, nil, bad
			}
			end, seal = start, b[start:]
			le.PutUint32(b[16:], count-1)
			le.PutUint32(b[20:], size-16)
			clear(c)
		}
		at += length
	}
	if at != size || last == nil {
		return nil, nil, bad
	}
	// It reaches to the end of the file, in memory up to the next page. Without the seal it would end with the code
	memory, start, length := le.Uint64(last[32:]), le.Uint64(last[40:]), le.Uint64(last[48:])
	if start > uint64(end) || length != uint64(len(b))-start || memory < length || memory-length >= 1<<fatAlign {
		return nil, nil, bad
	}
	clear(last[32:40])
	clear(last[48:56])
	return b[:end], seal, nil
}

// plainSeal: check sums that nobody vouches for, and nothing more. codesign writes over the seal that Go made and leaves the rest of the block as it was, so
// behind its own part there may be zeros or bytes of the old one.
func plainSeal(seal, old []byte) error {
	bad := errors.New("das Siegel des Mac enthält mehr als Prüfsummen")
	be := binary.BigEndian
	if len(seal) < 12 || be.Uint32(seal) != sealMagic {
		return errors.New("das Programm für den Mac ist nicht versiegelt")
	}
	total, count := be.Uint32(seal[4:]), be.Uint32(seal[8:])
	if uint64(total) > uint64(len(seal)) || count > 3 || uint64(12+8*count) > uint64(total) {
		return bad
	}
	next := 12 + 8*count
	for i := range count {
		kind, at := be.Uint32(seal[12+8*i:]), be.Uint32(seal[16+8*i:])
		if at != next || uint64(at)+8 > uint64(total) {
			return bad
		}
		length := be.Uint32(seal[at+4:])
		if uint64(at)+uint64(length) > uint64(total) || length < 8 {
			return bad
		}
		switch {
		case kind == sealSums, kind == sealNeeds && length == 12, kind == sealSigner && length == 8:
		default:
			return fmt.Errorf("%w (%x)", bad, kind)
		}
		next = at + length
	}
	if next != total {
		return bad
	}
	for i := int(total); i < len(seal); i++ {
		if seal[i] != 0 && (i >= len(old) || seal[i] != old[i]) {
			return bad
		}
	}
	return nil
}
