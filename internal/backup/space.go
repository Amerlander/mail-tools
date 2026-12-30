package backup

import (
	"os"
	"path/filepath"
)

const tenth = 1 << 30 / 10 // of a gigabyte

// FreeSpace says how much is free where the folder is or will be, in bytes and rounded down to what people read (tenths of a gigabyte,
// whole ones from 10 on), so that it does not change all the time. 0: unknown.
func FreeSpace(dir string) int64 {
	for { // before the first backup the folder does not exist yet: ask the one above it
		if fi, err := os.Stat(dir); err == nil && fi.IsDir() {
			break
		}
		up := filepath.Dir(dir)
		if up == dir {
			return 0
		}
		dir = up
	}
	n, err := freeBytes(dir)
	if err != nil {
		return 0
	}
	step := uint64(tenth)
	if n >= 10<<30 {
		step = 1 << 30
	}
	return int64(max(n/step*step, 1)) // 1: known, and nothing left
}
