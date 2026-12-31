// shots takes the pictures of the program anew: those of the product page (site/img/*.webp) and of the guide
// (docs/guide/*.png), each in German and, with -en at the end of the name, in English.
//
// It builds the demo (cmd/demo), starts it with a fresh data folder for the views it needs, and drives an installed Chrome or Edge without a window
// over the DevTools protocol (browser.go). Which picture shows what, at which size, and how to get there is the table in table.go. Browser, demos
// and what they start end with the command, nothing else does (internal/proctree).
//
//	go run ./cmd/shots                  all pictures
//	go run ./cmd/shots overview rules   only these, in both languages
//	go run ./cmd/shots -lang en         only those in English; de for those in German
//	go run ./cmd/shots -list            their names
//	go run ./cmd/shots -out <folder>    into another folder
//
// The film of the product page is no view of the program and needs no demo; -film is for it (film.go):
//
//	go run ./cmd/shots -film            the pictures that stand for it where it cannot be drawn (site/img/*.jpg)
//	go run ./cmd/shots -film copy find  only these
//	go run ./cmd/shots -film -check     swipes through it and says whether each swipe is one step
//
// If a view does not come up, its old picture stays, the others are still taken, and the command ends with an error.
package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"image/png"
	"os"
	"os/exec"
	"os/signal"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"mail-tools/internal/lang"
)

const atOnce = 5 // demos running side by side

func main() {
	list := flag.Bool("list", false, "only show the names")
	in := flag.String("lang", "", "only the pictures in this language: de or en")
	out := flag.String("out", "", "write the pictures into this folder instead of replacing those in the repository")
	film := flag.Bool("film", false, "the film of the product page: take the pictures that stand for it, those with these names or all")
	check := flag.Bool("check", false, "with -film: swipe through it instead, in Chrome or Edge (not in Safari), and check that each swipe is one step")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "go run ./cmd/shots [-lang de|en] [-out <folder>] [<name> ...]\ngo run ./cmd/shots -list\n"+
			"go run ./cmd/shots -film [-out <folder>] [<name> ...]\ngo run ./cmd/shots -film -list\ngo run ./cmd/shots -film -check")
		flag.PrintDefaults()
	}
	flag.Parse()
	if *list && !*film {
		for _, s := range shots {
			fmt.Printf("%-12s %-27s go run ./cmd/demo %s\n", s.name(), s.file, s.demo)
		}
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	work := func() error { return run(ctx, *in, *out, flag.Args()) }
	if *film || *check {
		work = func() error { return runFilm(ctx, filmTask{*film, *check, *list, *in, *out, flag.Args()}) }
	}
	if err := work(); err != nil {
		stop()
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, in, out string, names []string) error {
	if _, err := os.Stat("cmd/demo/main.go"); err != nil {
		return errors.New("start it in the root folder of the repository (go run ./cmd/shots)")
	}
	chosen, err := choose(in, names)
	if err != nil {
		return err
	}
	exe, err := findBrowser()
	if err != nil {
		return err
	}
	if out != "" {
		if err := os.MkdirAll(out, 0o755); err != nil {
			return err
		}
	}
	tmp, err := os.MkdirTemp("", "mt-shots-")
	if err != nil {
		return err
	}
	defer remove(tmp)

	demo := filepath.Join(tmp, "demo.exe") // built, not „go run“: that one would leave the demo behind when it is ended
	build := exec.CommandContext(ctx, "go", "build", "-o", demo, "./cmd/demo")
	build.Stdout, build.Stderr = os.Stderr, os.Stderr
	if err := build.Run(); err != nil {
		return fmt.Errorf("go build ./cmd/demo: %w", err)
	}
	browsers := map[bool]*browser{} // one for the pictures in English, one for those in German
	for _, s := range chosen {
		if browsers[s.english] != nil {
			continue
		}
		l := lang.German
		if s.english {
			l = lang.English
		}
		b, err := startBrowser(ctx, exe, filepath.Join(tmp, "browser-"+string(l)), l)
		if err != nil {
			return err
		}
		defer b.end()
		browsers[s.english] = b
	}

	var (
		wg     sync.WaitGroup
		mu     sync.Mutex
		failed []string
		places = make(chan struct{}, atOnce)
	)
	for i, group := range groups(chosen) {
		wg.Go(func() {
			places <- struct{}{}
			defer func() { <-places }()
			takeGroup(ctx, browsers[group[0].english], demo, filepath.Join(tmp, fmt.Sprint("data-", i)), group, func(s shot, picture []byte, err error) {
				mu.Lock()
				defer mu.Unlock()
				target := filepath.FromSlash(s.file)
				if out != "" {
					target = filepath.Join(out, filepath.Base(target))
				}
				if err == nil {
					err = os.WriteFile(target, picture, 0o644)
				}
				if err != nil {
					failed = append(failed, path.Base(s.file))
					fmt.Fprintf(os.Stderr, "%s: %v. %s stays as it is.\n", s.name(), err, target)
					return
				}
				fmt.Println(target, otherSize(s, picture))
			})
		})
	}
	wg.Wait()
	if len(failed) > 0 {
		slices.Sort(failed)
		return fmt.Errorf("%d of %d pictures not taken: %s", len(failed), len(chosen), strings.Join(failed, ", "))
	}
	return nil
}

// choose: the shots with these names, without any all of them, and of those the ones in this language, without one both.
func choose(in string, names []string) ([]shot, error) {
	if in != "" && !lang.Valid(lang.Language(in)) {
		return nil, fmt.Errorf("-lang %s: de or en", in)
	}
	for _, n := range names {
		if !slices.ContainsFunc(shots, func(s shot) bool { return s.name() == n }) {
			return nil, fmt.Errorf("there is no picture %q, -list shows their names", n)
		}
	}
	var chosen []shot
	for _, s := range shots {
		if (len(names) == 0 || slices.Contains(names, s.name())) && (in == "" || s.english == (in == string(lang.English))) {
			chosen = append(chosen, s)
		}
	}
	return chosen, nil
}

// groups: shots that share a demo. Those that change it get one each.
func groups(chosen []shot) (out [][]shot) {
	shared := map[string]int{}
	for _, s := range chosen {
		if i, ok := shared[s.demo]; ok && !s.alone {
			out[i] = append(out[i], s)
			continue
		}
		if !s.alone {
			shared[s.demo] = len(out)
		}
		out = append(out, []shot{s})
	}
	return out
}

// takeGroup takes the pictures of one demo and hands over each, or why there is none.
func takeGroup(ctx context.Context, b *browser, exe, dir string, group []shot, done func(shot, []byte, error)) {
	d, err := startDemo(ctx, exe, dir, strings.Fields(group[0].demo))
	if err != nil {
		for _, s := range group {
			done(s, nil, err)
		}
		return
	}
	defer d.end()
	for _, s := range group {
		if s.before != nil {
			if err := s.before(ctx, dir); err != nil {
				done(s, nil, err)
				continue
			}
		}
		picture, err := take(ctx, b, d.url, s)
		done(s, picture, err)
	}
}

func take(ctx context.Context, b *browser, url string, s shot) ([]byte, error) {
	p, err := b.open(ctx, url+s.hash, view{window: s.window, mac: s.mac})
	if err != nil {
		return nil, err
	}
	defer p.close()
	for _, step := range s.steps {
		if err := p.until(step); err != nil {
			return nil, err
		}
	}
	return p.picture(s)
}

// otherSize: a remark if the picture in the repository has another size, which the page that shows it names. Only the guide's can change: the others show the whole window.
func otherSize(s shot, picture []byte) string {
	old, err := os.ReadFile(filepath.FromSlash(s.file))
	if err != nil || filepath.Ext(s.file) != ".png" {
		return ""
	}
	was, err1 := png.DecodeConfig(bytes.NewReader(old))
	is, err2 := png.DecodeConfig(bytes.NewReader(picture))
	if err1 != nil || err2 != nil || was.Width == is.Width && was.Height == is.Height {
		return ""
	}
	page := "anleitung.html"
	if s.english {
		page = "guide.html"
	}
	return fmt.Sprintf("(now %d×%d instead of %d×%d: change width and height in docs/guide/%s)", is.Width, is.Height, was.Width, was.Height, page)
}

// remove deletes the folder of this run. Windows lets go of the files of an ended program only after a moment.
func remove(dir string) {
	var err error
	for range 50 {
		if err = os.RemoveAll(dir); err == nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	fmt.Fprintln(os.Stderr, "Left behind:", err)
}
