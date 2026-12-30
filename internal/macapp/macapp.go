// Package macapp knows the program as an app of the Mac: a folder Mail-Tools.app with the program file in it. The data cannot
// lie beside the program there, as it does under Windows, because an app is sealed and replaced as a whole; it lies in
// ~/Library/Application Support/Mail-Tools (internal/home).
package macapp

import (
	"archive/zip"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"mail-tools/internal/lang"
)

const (
	Name = "Mail-Tools.app"
	ID   = "io.github.amerlander.mail-tools" // macOS keeps permissions and settings under it, so it never changes
	exe  = "mail-tools"
)

// Exe is the program file in the app.
func Exe(app string) string { return filepath.Join(app, "Contents", "MacOS", exe) }

// Root is the app that this program file belongs to; ok is false for a bare program file.
func Root(file string) (app string, ok bool) {
	app = filepath.Dir(filepath.Dir(filepath.Dir(file)))
	return app, strings.HasSuffix(app, ".app") && filepath.Dir(file) == filepath.Dir(Exe(app))
}

// Translocated: macOS runs a downloaded app from a hidden, read-only place until somebody moves it. Its path is a different
// one at every start.
func Translocated(path string) bool { return strings.Contains(path, "/AppTranslocation/") }

// Unpack turns the downloaded archive at path into the app at the same path.
func Unpack(path string) error {
	dir := path + ".unpack"
	os.RemoveAll(dir)
	defer os.RemoveAll(dir)
	if err := unzip(path, dir); err != nil {
		return err
	}
	app := filepath.Join(dir, Name)
	if fi, err := os.Stat(Exe(app)); err != nil || !fi.Mode().IsRegular() {
		return lang.Error("im Download ist kein Mail-Tools")
	}
	if err := os.Remove(path); err != nil {
		return err
	}
	return os.Rename(app, path)
}

func unzip(file, dir string) error {
	z, err := zip.OpenReader(file)
	if err != nil {
		return err
	}
	defer z.Close()
	for _, f := range z.File {
		name := strings.TrimSuffix(f.Name, "/")
		if !filepath.IsLocal(name) || !f.Mode().IsRegular() && !f.Mode().IsDir() {
			return errors.New(lang.T("unerwarteter Eintrag im Download: ") + f.Name)
		}
		to := filepath.Join(dir, filepath.FromSlash(name))
		if f.Mode().IsDir() {
			if err := os.MkdirAll(to, 0o755); err != nil {
				return err
			}
			continue
		}
		in, err := f.Open()
		if err != nil {
			return err
		}
		err = write(to, in, f.Mode().Perm())
		in.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

// Copy copies the app. Only names, contents and permissions come along, not the mark „downloaded from the internet“ with which
// macOS would ask about the copy again.
func Copy(from, to string) error {
	return filepath.WalkDir(from, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(from, p)
		if err != nil {
			return err
		}
		if d.IsDir() {
			return os.MkdirAll(filepath.Join(to, rel), 0o755)
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		if !fi.Mode().IsRegular() {
			return errors.New(lang.T("unerwarteter Eintrag in der App: ") + rel)
		}
		in, err := os.Open(p)
		if err != nil {
			return err
		}
		defer in.Close()
		return write(filepath.Join(to, rel), in, fi.Mode().Perm())
	})
}

func write(path string, in io.Reader, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	out, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	return errors.Join(err, out.Close())
}
