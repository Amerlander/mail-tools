// Package oldrules has the supplied rules as they were at the end of December 2026, for the demo and for tests: what a rule folder began with
// that is older than the program.
package oldrules

import (
	"archive/zip"
	"io/fs"
	"path/filepath"
	"testing/fstest"
)

// Open reads them from internal/rules/testdata of the repository, whose folder is root. today are the rules built in: a folder is set up with
// the instructions of the program that does it, and these rules are older than the English ones.
func Open(root string, today fs.FS) (fs.FS, error) {
	z, err := zip.OpenReader(filepath.Join(root, "internal", "rules", "testdata", "folder-2026-12-27.zip"))
	if err != nil {
		return nil, err
	}
	defer z.Close()
	out := fstest.MapFS{}
	add := func(from fs.FS, p string) error {
		b, err := fs.ReadFile(from, p)
		if err == nil {
			out[p] = &fstest.MapFile{Data: b}
		}
		return err
	}
	err = fs.WalkDir(z, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		return add(z, p)
	})
	for _, p := range []string{"ANLEITUNG.md", "GUIDE.md"} {
		if err == nil {
			err = add(today, p)
		}
	}
	if err != nil {
		return nil, err
	}
	return out, nil
}
