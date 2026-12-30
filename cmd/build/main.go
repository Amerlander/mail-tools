// build: baut mail-tools (cmd/mail-tools) fuer Windows, Linux und macOS nach dist/.
//
//	go run ./cmd/build                         # fuer dieses System
//	go run ./cmd/build -target all             # alle Ziele
//	go run ./cmd/build -target linux-x64,macos
//	go run ./cmd/build -install <folder>      # bauen, dann die Datei in diesem Programmordner ersetzen
//	go run ./cmd/build -package                # what is handed on: dist/Mail-Tools.zip, the program with a short guide; with -target macos Mail-Tools-Mac.zip (package.go)
//	go run ./cmd/build -version v1.2.3 ...     # a release: it says its version and looks for newer ones (internal/update); go run ./cmd/release publishes it
//	go run ./cmd/build -notes v1.2.3           # only what is new in it: the text of the tag in both languages, dist/notes.md (notes.go)
//
// -install replaces only the program. The rules there belong to the user and have their own versions (internal/rules/folder.go).
//
// Reines Go ohne cgo, daher ohne weitere Werkzeuge fuer jedes Ziel baubar. Only the seal of the Mac app needs a Mac (macos.go).
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"

	"mail-tools/internal/macapp"
	"mail-tools/internal/update"
)

type target struct{ goos, goarch, out string }

var targets = map[string]target{
	"windows-x64":   {"windows", "amd64", update.Asset("amd64")},
	"windows-arm64": {"windows", "arm64", update.Asset("arm64")},
	"linux-x64":     {"linux", "amd64", "mail-tools-linux-x64"},
	"linux-arm64":   {"linux", "arm64", "mail-tools-linux-arm64"},
	"macos":         {"darwin", "", macapp.Name},
}

func main() {
	list := flag.String("target", hostTarget(), "Ziel(e), kommagetrennt, oder all: "+strings.Join(names(), ", "))
	install := flag.String("install", "", "Programmordner: die gebaute Datei dieses Systems dorthin kopieren (Daten dort bleiben unberuehrt)")
	version := flag.String("version", "", "Fassung eines Release, v1.2.3 (leer: eigener Build, der nie nach Updates sucht)")
	pack := flag.Bool("package", false, "dazu das Paket zum Weitergeben: ZIP mit Programm und Anleitung auf Deutsch und Englisch (nur für Windows und den Mac)")
	notes := flag.String("notes", "", "nur die Release-Notizen: den Text dieses Tags, Deutsch und Englisch, prüfen und nach dist/notes.md schreiben")
	flag.Parse()
	if *notes != "" {
		out := filepath.Join("dist", "notes.md")
		if err := releaseNotes(*notes, out); err != nil {
			fmt.Fprintln(os.Stderr, "Fehler:", err)
			os.Exit(1)
		}
		fmt.Printf("%-14s %s\n", "Notizen", out)
		return
	}
	if *version != "" && !update.IsRelease(*version) {
		fmt.Fprintf(os.Stderr, "Fehler: -version %q ist keine Release-Fassung (v1.2.3)\n", *version)
		os.Exit(1)
	}
	if *version != "" && len(update.Keys()) != 2 {
		fmt.Fprintf(os.Stderr, "Fehler: in %s fehlen die Schlüssel (go run ./cmd/release keys). Ein Release ohne sie nähme nie wieder ein Update an.\n", update.KeyFile)
		os.Exit(1)
	}
	if *install != "" && *list != "all" && !strings.Contains(*list, hostTarget()) {
		*list += "," + hostTarget()
	}
	if err := run(*list, *version, *install, *pack); err != nil {
		fmt.Fprintln(os.Stderr, "Fehler:", err)
		os.Exit(1)
	}
}

func run(list, version, install string, pack bool) error {
	if err := build(list, version, pack); err != nil || install == "" {
		return err
	}
	return installieren(filepath.Join("dist", targets[hostTarget()].out), install)
}

// installieren ersetzt <ordner>/<Dateiname> durch die neu gebaute Datei, auch waehrend Mail-Tools laeuft (update.Replace).
// Die laufende Instanz behaelt bis zum Neustart die alte Fassung.
func installieren(src, ordner string) error {
	if fi, err := os.Stat(ordner); err != nil || !fi.IsDir() {
		return fmt.Errorf("Programmordner %s gibt es nicht", ordner)
	}
	ziel := filepath.Join(ordner, filepath.Base(src))
	neu := ziel + ".install" // not the name of a download, which the running program may be busy with
	put := kopieren
	if filepath.Base(src) == macapp.Name {
		os.RemoveAll(neu)
		put = macapp.Copy
	}
	if err := put(src, neu); err != nil {
		return err
	}
	laeuft, err := update.Replace(ziel, neu)
	if err != nil {
		return err
	}
	fmt.Println("installiert   ", ziel)
	if laeuft {
		fmt.Println("Mail-Tools laeuft noch mit der alten Fassung; es wechselt von selbst, sobald nichts laeuft, oder vorher per Tray-Menue oder Oberflaeche › Neue Fassung – neu starten.")
	}
	return nil
}

func kopieren(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(dst)
		return err
	}
	return out.Close()
}

func build(list, version string, pack bool) error {
	if _, err := os.Stat("go.mod"); err != nil {
		return fmt.Errorf("im Wurzelordner starten (go run ./cmd/build)")
	}
	var chosen []string
	for _, n := range strings.Split(list, ",") {
		n = strings.TrimSpace(n)
		if n == "all" {
			chosen = append(chosen, names()...)
			continue
		}
		if _, ok := targets[n]; !ok {
			return fmt.Errorf("unbekanntes Ziel %q (%s)", n, strings.Join(names(), ", "))
		}
		chosen = append(chosen, n)
	}
	if pack && !slices.ContainsFunc(chosen, func(n string) bool { return packageName(targets[n]) != "" }) {
		return fmt.Errorf("ein Paket gibt es nur für Windows und den Mac: -target windows-x64, windows-arm64 oder macos")
	}
	ldflags := "-s -w"
	if version != "" {
		ldflags += " -X main.stamp=" + update.Stamp(version)
	}
	for _, n := range chosen {
		t := targets[n]
		out := filepath.Join("dist", t.out)
		if n == "macos" {
			var err error
			if out, err = buildMac(ldflags, version); err != nil {
				return fmt.Errorf("%s: %w", n, err)
			}
		} else if err := goBuild(t.goos, t.goarch, ldflags, out); err != nil {
			return err
		}
		if err := gebaut(n, out); err != nil {
			return err
		}
		if name := packageName(t); pack && name != "" {
			archive := filepath.Join("dist", name)
			if err := buildPackage(filepath.Join("dist", t.out), t, archive); err != nil {
				return fmt.Errorf("Paket: %w", err)
			}
			if err := gebaut("Paket", archive); err != nil {
				return err
			}
		}
	}
	if fi, err := os.Stat(".git"); pack && version == "" && err == nil && !fi.IsDir() {
		fmt.Println("Hinweis: In einem Git-Worktree fehlt dem Programm sein Datum, es bietet sich dann nicht als Update an. Zum Weitergeben im Hauptcheckout bauen.")
	}
	return nil
}

func gebaut(was, out string) error {
	fi, err := os.Stat(out)
	if err != nil {
		return err
	}
	fmt.Printf("%-14s %s (%.1f MB)\n", was, out, float64(fi.Size())/(1<<20))
	return nil
}

func goBuild(goos, goarch, ldflags, out string) error {
	cmd := exec.Command("go", "build", "-trimpath", "-ldflags", ldflags, "-o", out, "./cmd/mail-tools")
	cmd.Env = append(os.Environ(), "GOOS="+goos, "GOARCH="+goarch, "CGO_ENABLED=0")
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("go build %s/%s: %w", goos, goarch, err)
	}
	return nil
}

func hostTarget() string {
	if runtime.GOOS == "darwin" {
		return "macos"
	}
	arch := map[string]string{"amd64": "x64", "arm64": "arm64"}[runtime.GOARCH]
	return runtime.GOOS + "-" + arch
}

func names() []string {
	var n []string
	for k := range targets {
		n = append(n, k)
	}
	sort.Strings(n)
	return n
}
