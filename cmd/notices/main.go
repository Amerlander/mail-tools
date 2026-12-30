// notices: the licences of everything from others that is in the program file, as one text the program shows
// („Einstellungen › Programm“).
//
//	go run ./cmd/notices
//
// writes packages/ui/public/lizenzen.txt, in the folder of the repository. Run it after a change of go.mod; the test here says when it is due.
// The texts of the Go modules come from the module cache. What is in the program by another way is in the list below, its texts in texts/.
package main

import (
	"bytes"
	"cmp"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
)

const file = "packages/ui/public/lizenzen.txt"

// A release is built for these (cmd/build)
var systems = []string{"windows/amd64", "windows/arm64", "darwin/amd64", "darwin/arm64"}

type part struct{ name, text string }

func main() {
	b, err := notices(".")
	if err == nil {
		err = os.WriteFile(filepath.FromSlash(file), b, 0o644)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println(file, len(b), "bytes")
}

// notices composes the text; root is the folder of the repository.
func notices(root string) ([]byte, error) {
	parts, err := modules(root)
	if err != nil {
		return nil, err
	}
	goroot, err := exec.Command("go", "env", "GOROOT").Output()
	if err != nil {
		return nil, err
	}
	texts := func(name string, files ...string) error {
		var all []string
		for _, f := range files {
			b, err := os.ReadFile(f)
			if err != nil {
				return err
			}
			all = append(all, clean(b))
		}
		parts = append(parts, part{name, strings.Join(all, "\n\n")})
		return nil
	}
	if err := texts("Go (standard library and runtime)", filepath.Join(strings.TrimSpace(string(goroot)), "LICENSE")); err != nil {
		return nil, err
	}
	if err := texts("Fonts: Atkinson Hyperlegible Next and Mono", filepath.Join(root, "packages/ui/public/schrift/OFL.txt")); err != nil {
		return nil, err
	}
	extra, err := filepath.Glob(filepath.Join(root, "cmd/notices/texts/*.txt"))
	if err != nil {
		return nil, err
	}
	for _, f := range extra {
		from, name, _ := strings.Cut(strings.TrimSuffix(filepath.Base(f), ".txt"), "-")
		// Parts of these npm packages were written anew in Go or their tables taken over; PDFium brings the others along
		if from == "node" {
			name += " (npm; parts ported to Go)"
		} else if name != "pdfium" {
			name += " (in PDFium)"
		} else {
			name = "PDFium"
		}
		if err := texts(name, f); err != nil {
			return nil, err
		}
	}

	// many have the same text word for word
	names := map[string][]string{}
	for _, p := range parts {
		names[p.text] = append(names[p.text], p.name)
	}
	type group struct {
		names []string
		text  string
	}
	var groups []group
	for text, n := range names {
		slices.SortFunc(n, func(a, b string) int { return cmp.Compare(strings.ToLower(a), strings.ToLower(b)) })
		groups = append(groups, group{n, text})
	}
	slices.SortFunc(groups, func(a, b group) int { return cmp.Compare(strings.ToLower(a.names[0]), strings.ToLower(b.names[0])) })

	var out bytes.Buffer
	out.WriteString("Mail-Tools is free software under the Mozilla Public License 2.0. Its source code is at\n" +
		"https://github.com/Amerlander/mail-tools, the text of the licence at https://mozilla.org/MPL/2.0/.\n\n" +
		"It contains the following parts from others, under their own licences.\n")
	for _, g := range groups {
		out.WriteString("\n" + strings.Repeat("=", 80) + "\n" + strings.Join(g.names, "\n") + "\n" + strings.Repeat("-", 80) + "\n\n" + g.text + "\n")
	}
	return out.Bytes(), nil
}

var licence = regexp.MustCompile(`(?i)^(licen[cs]e|copying|notice|patents)`)

// modules: every Go module with a package in the program, on any of the systems.
func modules(root string) ([]part, error) {
	lists := make([]string, len(systems))
	errs := make([]error, len(systems))
	var wg sync.WaitGroup
	for i, s := range systems {
		wg.Go(func() {
			goos, arch, _ := strings.Cut(s, "/")
			cmd := exec.Command("go", "list", "-deps", "-f", "{{with .Module}}{{if .Version}}{{.Path}}\t{{.Version}}\t{{.Dir}}{{end}}{{end}}", "./cmd/mail-tools")
			cmd.Dir = root
			cmd.Env = append(os.Environ(), "GOOS="+goos, "GOARCH="+arch, "CGO_ENABLED=0")
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			b, err := cmd.Output()
			if err != nil {
				errs[i] = fmt.Errorf("%s: %v\n%s", s, err, stderr.String())
			}
			lists[i] = string(b)
		})
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return nil, err
		}
	}
	lines := strings.Split(strings.ReplaceAll(strings.Join(lists, "\n"), "\r", ""), "\n")
	slices.Sort(lines)
	var out []part
	for _, l := range slices.Compact(lines) {
		f := strings.Split(l, "\t")
		if len(f) != 3 {
			continue
		}
		entries, err := os.ReadDir(f[2])
		if err != nil {
			return nil, err
		}
		var all []string
		for _, e := range entries {
			if e.IsDir() || !licence.MatchString(e.Name()) {
				continue
			}
			b, err := os.ReadFile(filepath.Join(f[2], e.Name()))
			if err != nil {
				return nil, err
			}
			all = append(all, clean(b))
		}
		if len(all) == 0 {
			return nil, fmt.Errorf("%s %s: no file with a licence", f[0], f[1])
		}
		out = append(out, part{f[0] + " " + f[1], strings.Join(all, "\n\n")})
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("go list names no modules")
	}
	return out, nil
}

func clean(b []byte) string {
	s := strings.ReplaceAll(string(bytes.ToValidUTF8(b, nil)), "\r\n", "\n")
	return strings.Trim(strings.TrimPrefix(s, "\ufeff"), "\n")
}
