package main

import (
	"archive/zip"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"mail-tools/internal/macapp"
	"mail-tools/internal/update"
)

// The package holds the program under the name the guides speak of, and a guide in German and one in English that need no other file.
func TestPackage(t *testing.T) {
	t.Chdir(filepath.Join("..", ".."))
	exe, archive := filepath.Join(t.TempDir(), "mail-tools-windows-arm64.exe"), filepath.Join(t.TempDir(), "Mail-Tools.zip")
	if err := os.WriteFile(exe, []byte("MZ"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := buildPackage(exe, targets["windows-arm64"], archive); err != nil {
		t.Fatal(err)
	}
	files, _ := unzipped(t, archive)
	if len(files) != 3 || files[exeInside] != "MZ" {
		t.Fatalf("%d files", len(files))
	}
	for name, language := range map[string]string{"Anleitung.html": "de", "Guide.html": "en"} {
		t.Run(name, func(t *testing.T) { selfContained(t, files[name], language, exeInside, "macOS") })
	}
}

// That for the Mac holds the app, which can still be started, and the guides for the Mac.
func TestPackageMac(t *testing.T) {
	t.Chdir(filepath.Join("..", ".."))
	app, archive := filepath.Join(t.TempDir(), macapp.Name), filepath.Join(t.TempDir(), "download")
	if err := os.MkdirAll(filepath.Dir(macapp.Exe(app)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(macapp.Exe(app), []byte("program"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := buildPackage(app, targets["macos"], archive); err != nil {
		t.Fatal(err)
	}
	files, modes := unzipped(t, archive)
	program := filepath.ToSlash(macapp.Exe(macapp.Name))
	if len(files) != 3 || files[program] != "program" || modes[program] != 0o755 || modes["Guide.html"] != 0o644 {
		t.Fatalf("%v", modes)
	}
	for name, language := range map[string]string{"Anleitung.html": "de", "Guide.html": "en"} {
		t.Run(name, func(t *testing.T) { selfContained(t, files[name], language, "macOS", exeInside) })
	}
	// No update takes it, but one that did would find the app in it
	if err := macapp.Unpack(archive); err != nil {
		t.Error(err)
	}
}

func unzipped(t *testing.T, archive string) (files map[string]string, modes map[string]os.FileMode) {
	t.Helper()
	z, err := zip.OpenReader(archive)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	files, modes = map[string]string{}, map[string]os.FileMode{}
	for _, f := range z.File {
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(r)
		if err != nil {
			t.Fatal(err)
		}
		files[f.Name], modes[f.Name] = string(b), f.Mode()
	}
	return files, modes
}

// says and not: words that only the guide for this system has, and only the one for the other.
func selfContained(t *testing.T, page, language, says, not string) {
	if !strings.Contains(page, `<html lang="`+language+`">`) || !strings.Contains(page, says) || strings.Contains(page, not) || !strings.Contains(page, "@font-face") {
		t.Error("not the guide for this system, or without its look")
	}
	if strings.Contains(page, "<link") {
		t.Error("loads its look")
	}
	for _, m := range regexp.MustCompile(`(?:src="|url\()([^")]{0,40})`).FindAllStringSubmatch(page, -1) {
		if !strings.HasPrefix(m[1], "data:") {
			t.Errorf("still outside: %s", m[1])
		}
	}
	// Every link inside the page leads somewhere
	for _, m := range regexp.MustCompile(`href="#([^"]+)"`).FindAllStringSubmatch(page, -1) {
		if !strings.Contains(page, `id="`+m[1]+`"`) {
			t.Errorf("no #%s", m[1])
		}
	}
}

func TestPackageOnlyWithGuide(t *testing.T) {
	t.Chdir(filepath.Join("..", ".."))
	if err := build("linux-x64", "", true); err == nil || !strings.Contains(err.Error(), "nur für Windows und den Mac") {
		t.Errorf("%v", err)
	}
}

// The release workflow publishes every package and every file that the updates ask for by name, and the product page links to packages only.
func TestReleaseFiles(t *testing.T) {
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(name)))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	packages := []string{packageName(targets["windows-x64"]), packageName(targets["windows-arm64"]), packageName(targets["macos"])}
	want := append([]string{update.Asset("amd64"), update.Asset("arm64"), update.MacAsset}, packages...)
	var published []string
	for _, m := range regexp.MustCompile(`"dist/([^"#]+)#`).FindAllStringSubmatch(read(".github/workflows/release.yml"), -1) {
		published = append(published, m[1])
	}
	slices.Sort(want)
	slices.Sort(published)
	if !slices.Equal(published, want) {
		t.Errorf("the workflow publishes %q instead of %q", published, want)
	}
	var linked []string
	for _, m := range regexp.MustCompile(`releases/latest/download/[^"$]+`).FindAllString(read("site/index.html"), -1) {
		linked = append(linked, path.Base(m))
	}
	if !slices.Equal(linked, packages) {
		t.Errorf("site/index.html links to %q instead of %q", linked, packages)
	}
	if files := "{ mac: '" + packages[2] + "', windows: '" + packages[0] + "' }"; !strings.Contains(read("site/js/page.js"), files) {
		t.Errorf("site/js/page.js does not lead to %s", files)
	}
}
