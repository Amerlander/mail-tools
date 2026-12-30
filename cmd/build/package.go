package main

import (
	"archive/zip"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"mail-tools/internal/guide"
)

// What is handed on to somebody who has never seen Mail-Tools (-package): a ZIP with the program and a short guide in German and in English. All lie at
// its top, because Explorer and Finder unpack into a folder of the name of the ZIP. A guide is one file, its look and its pictures are inside, so that it
// opens straight out of the ZIP and stays whole wherever it is put. The updates do not take these packages but the bare program (internal/update).

const exeInside = "mail-tools.exe" // for ARM too: the guide knows one name

var guides = []struct{ source, name string }{{"docs/guide/anleitung.html", "Anleitung.html"}, {"docs/guide/guide.html", "Guide.html"}}

// packageName of a target, empty if there is no package for it.
func packageName(t target) string {
	switch t.goos + "/" + t.goarch {
	case "windows/amd64":
		return "Mail-Tools.zip"
	case "windows/arm64":
		return "Mail-Tools-arm64.zip"
	case "darwin/":
		return "Mail-Tools-Mac.zip" // „macos“ would differ from update.MacAsset in nothing but capital letters
	}
	return ""
}

// buildPackage puts the program, on the Mac the app, and the guides for its system into the ZIP.
func buildPackage(program string, t target, archive string) error {
	files, system := []packed{{exeInside, 0o755, time.Now(), opens(program)}}, guide.Windows
	if t.goos == "darwin" {
		app, err := appFiles(program)
		if err != nil {
			return err
		}
		files, system = app, guide.Mac
	}
	for _, g := range guides {
		page, err := guidePage(g.source, system)
		if err != nil {
			return err
		}
		files = append(files, packed{g.name, 0o644, time.Now(), func() (io.ReadCloser, error) { return io.NopCloser(strings.NewReader(page)), nil }})
	}
	return writeZip(archive, files)
}

// packed is a file in a ZIP. Its permissions are set here, since Windows knows no executable files.
type packed struct {
	name string
	mode fs.FileMode
	made time.Time
	open func() (io.ReadCloser, error)
}

func opens(file string) func() (io.ReadCloser, error) {
	return func() (io.ReadCloser, error) { return os.Open(file) }
}

func writeZip(archive string, files []packed) (err error) {
	f, err := os.Create(archive)
	if err != nil {
		return err
	}
	defer func() {
		if err = errors.Join(err, f.Close()); err != nil {
			os.Remove(archive)
		}
	}()
	z := zip.NewWriter(f)
	for _, p := range files {
		if err := p.write(z); err != nil {
			return err
		}
	}
	return z.Close()
}

func (p packed) write(z *zip.Writer) error {
	h := &zip.FileHeader{Name: p.name, Method: zip.Deflate, Modified: p.made}
	h.SetMode(p.mode)
	w, err := z.CreateHeader(h)
	if err != nil {
		return err
	}
	r, err := p.open()
	if err != nil {
		return err
	}
	defer r.Close()
	_, err = io.Copy(w, r)
	return err
}

var guideLook = regexp.MustCompile(`<link rel="stylesheet" href="([^"]+)">`)

var guideFile = regexp.MustCompile(`(src="|url\()([^")]+)`)

var guideTypes = map[string]string{".png": "image/png", ".svg": "image/svg+xml", ".woff2": "font/woff2"}

// guidePage reads the page for this system and puts every file it loads into it.
func guidePage(source string, system guide.System) (string, error) {
	b, err := os.ReadFile(source)
	if err != nil {
		return "", err
	}
	page := guideLook.ReplaceAllStringFunc(guide.For(string(b), system), func(m string) string { // it lies beside the page, so what it loads is found from there too
		css, cerr := os.ReadFile(filepath.Join(filepath.Dir(source), guideLook.FindStringSubmatch(m)[1]))
		if cerr != nil {
			err = cerr
		}
		return "<style>\n" + string(css) + "</style>"
	})
	page = guideFile.ReplaceAllStringFunc(page, func(m string) string {
		p := guideFile.FindStringSubmatch(m)
		mime, ok := guideTypes[filepath.Ext(p[2])]
		if !ok {
			err = fmt.Errorf("%s: %s is no picture or font", source, p[2])
			return m
		}
		file, ferr := os.ReadFile(filepath.Join(filepath.Dir(source), filepath.FromSlash(p[2])))
		if ferr != nil {
			err = ferr
			return m
		}
		return p[1] + "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(file)
	})
	return page, err
}
