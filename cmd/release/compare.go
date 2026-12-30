package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"debug/buildinfo"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"mail-tools/internal/macapp"
)

// Is a file of the release the one that comes out of the source here? A Windows program is, to the last byte, when it is built with the same Go. A ZIP
// holds the time of its making, so its contents are compared, and that nothing else is in it. The app for the Mac was sealed on a Mac, which
// changes the program file and adds a list of check sums (macho.go).

// sealFile is all that codesign adds to the app: check sums of its files. It is not run, and a wrong one only makes macOS refuse the app.
var sealFile = macapp.Name + "/Contents/_CodeSignature/CodeResources"

const sealMax = 64 << 10

func compare(theirs, ours string) error {
	if filepath.Ext(theirs) == ".zip" {
		return compareZip(theirs, ours)
	}
	a, err := os.ReadFile(theirs)
	if err != nil {
		return err
	}
	b, err := os.ReadFile(ours)
	if err != nil {
		return err
	}
	if bytes.Equal(a, b) {
		return nil
	}
	return fmt.Errorf("nicht das Programm, das hier aus dem Quelltext entsteht (GitHub: %s, hier: %s)", madeOf(theirs), madeOf(ours))
}

// madeOf says what a program claims to be built from, to find the reason for a difference.
func madeOf(exe string) string {
	info, err := buildinfo.ReadFile(exe)
	if err != nil {
		return "kein Go-Programm"
	}
	text := info.GoVersion
	for _, s := range info.Settings {
		if s.Key == "vcs.revision" {
			text += ", Commit " + s.Value[:min(7, len(s.Value))]
		}
		if s.Key == "vcs.modified" && s.Value == "true" {
			text += " mit Änderungen"
		}
	}
	return text
}

func compareZip(theirs, ours string) error {
	a, err := zip.OpenReader(theirs)
	if err != nil {
		return err
	}
	defer a.Close()
	b, err := zip.OpenReader(ours)
	if err != nil {
		return err
	}
	defer b.Close()
	files := slices.Clone(a.File)
	if i := slices.IndexFunc(files, func(f *zip.File) bool { return f.Name == sealFile }); i >= 0 {
		if f := files[i]; f.UncompressedSize64 > sealMax || f.Mode() != 0o644 {
			return fmt.Errorf("%s sieht nicht wie ein Siegel aus", f.Name)
		}
		files = slices.Delete(files, i, i+1)
	}
	if got, want := entries(files), entries(b.File); got != want {
		return fmt.Errorf("andere Dateien darin:\n%s\nstatt\n%s", got, want)
	}
	exe := filepath.ToSlash(macapp.Exe(macapp.Name))
	for i, f := range files {
		x, err := content(f)
		if err != nil {
			return err
		}
		y, err := content(b.File[i])
		if err != nil {
			return err
		}
		if f.Name == exe {
			if err := compareSealed(x, y); err != nil {
				return fmt.Errorf("%s: %w", f.Name, err)
			}
		} else if !bytes.Equal(x, y) {
			return fmt.Errorf("%s ist nicht die Datei, die hier aus dem Quelltext entsteht", f.Name)
		}
	}
	return nothingElse(theirs, a.File)
}

func entries(files []*zip.File) string {
	var list []string
	for _, f := range files {
		list = append(list, fmt.Sprintf("  %s %s", f.Mode(), f.Name))
	}
	return strings.Join(list, "\n")
}

func content(f *zip.File) ([]byte, error) {
	r, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	return io.ReadAll(io.LimitReader(r, 500<<20))
}

// nothingElse packs the entries again and gets the same archive. Otherwise there is something in it that another program for ZIPs might read
// differently: a second table of contents, bytes in front, between or behind.
func nothingElse(archive string, files []*zip.File) error {
	again := sha256.New()
	z := zip.NewWriter(again)
	for _, f := range files {
		h := &zip.FileHeader{Name: f.Name, Method: f.Method, Modified: f.Modified}
		h.SetMode(f.Mode())
		w, err := z.CreateHeader(h)
		if err != nil {
			return err
		}
		b, err := content(f)
		if err != nil {
			return err
		}
		if _, err := w.Write(b); err != nil {
			return err
		}
	}
	if err := z.Close(); err != nil {
		return err
	}
	sum, err := sumOf(archive)
	if err == nil && sum != hex.EncodeToString(again.Sum(nil)) {
		err = errors.New("das Archiv ist nicht so gepackt wie hier, es könnte mehr darin stecken als die Dateien")
	}
	return err
}

func sumOf(file string) (string, error) {
	f, err := os.Open(file)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	_, err = io.Copy(h, f)
	return hex.EncodeToString(h.Sum(nil)), err
}

func hash(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// magic: the four bytes at the start of a file, as a number.
func magic(b []byte) uint32 {
	if len(b) < 4 {
		return 0
	}
	return binary.BigEndian.Uint32(b)
}
