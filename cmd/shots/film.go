package main

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"mail-tools/internal/lang"
)

// The film of the product page (site/, docs/program.md „Product page“): the pictures that stand for it where it cannot be drawn, and whether a swipe
// is one step. The page is served from here, without a demo.

//go:embed film.js
var filmHelpers string

var chapterID = regexp.MustCompile(`<section class="chapter[^"]*" id="([^"]+)"`)

// chapters: the ids of the scenes in site/index.html, in their order. Each has a picture for wide windows and one for tall ones.
func chapters(site string) ([]string, error) {
	page, err := os.ReadFile(filepath.Join(site, "index.html"))
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, m := range chapterID.FindAllStringSubmatch(string(page), -1) {
		ids = append(ids, m[1])
	}
	if len(ids) == 0 {
		return nil, errors.New("site/index.html has no chapters")
	}
	return ids, nil
}

// chooseChapters: those with these names, without any all of them, in the order of the page.
func chooseChapters(all, names []string) ([]string, error) {
	for _, n := range names {
		if !slices.Contains(all, n) {
			return nil, fmt.Errorf("the film has no picture %q, only %s", n, strings.Join(all, " "))
		}
	}
	if len(names) == 0 {
		return all, nil
	}
	return slices.DeleteFunc(slices.Clone(all), func(id string) bool { return !slices.Contains(names, id) }), nil
}

// filmTask: what the command line asks for.
type filmTask struct {
	film, check, list bool
	lang, out         string
	names             []string
}

func (t filmTask) valid() error {
	switch {
	case !t.film:
		return errors.New("-check belongs to -film: go run ./cmd/shots -film -check")
	case t.lang != "":
		return errors.New("-film knows no -lang, its pictures have no texts and the letters in them are English")
	case t.check && (t.out != "" || len(t.names) > 0 || t.list):
		return errors.New("-check takes no pictures: neither names nor -out nor -list go with it")
	}
	return nil
}

func runFilm(ctx context.Context, t filmTask) error {
	if err := t.valid(); err != nil {
		return err
	}
	all, err := chapters("site")
	if err != nil {
		return fmt.Errorf("start it in the root folder of the repository (go run ./cmd/shots -film): %w", err)
	}
	if t.list {
		fmt.Println(strings.Join(all, "\n"))
		return nil
	}
	chosen, err := chooseChapters(all, t.names)
	if err != nil {
		return err
	}
	exe, err := findBrowser()
	if err != nil {
		return err
	}
	if t.out != "" {
		if err := os.MkdirAll(t.out, 0o755); err != nil {
			return err
		}
	}
	tmp, err := os.MkdirTemp("", "mt-shots-")
	if err != nil {
		return err
	}
	defer remove(tmp)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	server := &http.Server{Handler: http.FileServer(http.Dir("site"))}
	go server.Serve(ln)
	defer server.Close()
	// without a graphics card the processor may draw, which is slow but looks the same
	b, err := startBrowser(ctx, exe, filepath.Join(tmp, "browser"), lang.English, "--enable-unsafe-swiftshader")
	if err != nil {
		return err
	}
	defer b.quit()
	url := "http://" + ln.Addr().String() + "/?lang=en&film=1&level="
	if t.check {
		return checkFilm(ctx, b, url+"3") // the simplest picture: the steps are the same, and it is the fastest
	}
	return takeFilm(ctx, b, url+"0", t.out, chosen)
}

// openFilm opens the page and waits until the film is drawn. Without it there would be only the pictures to see that are to be taken.
func openFilm(ctx context.Context, b *browser, url string, l view) (*page, error) {
	l.script = filmHelpers + l.script
	p, err := b.open(ctx, url, l)
	if err != nil {
		return nil, err
	}
	if err = p.until(step{"the film", `film.ready() !== ''`}); err == nil {
		err = p.filmed()
	}
	if err != nil {
		p.close()
		return nil, err
	}
	return p, nil
}

// filmed: an error if the page shows its pictures instead of the film, from the beginning or because the browser took the drawing away from it.
func (p *page) filmed() error {
	var is struct{ Ready, Reason string }
	if err := p.eval(`({ ready: film.ready(), reason: film.reason })`, &is); err != nil {
		return err
	}
	if is.Ready != "film" {
		return fmt.Errorf("the page shows its pictures instead of the film, this browser has no suitable WebGL2 here (%s)", strings.TrimSpace(is.Reason))
	}
	return nil
}

// --- the pictures

var filmSizes = []struct {
	end string // of the name of the file
	window
}{
	{"", window{1600, 1000, 1}},
	{"-tall", window{360, 705, 2}}, // a phone: 720×1410
}

func takeFilm(ctx context.Context, b *browser, url, out string, ids []string) error {
	folder := filepath.Join("site", "img")
	if out != "" {
		folder = out
	}
	pages := make([]*page, len(filmSizes)) // both first: what keeps the film from being drawn keeps every picture from being taken
	for i, size := range filmSizes {
		p, err := openFilm(ctx, b, url, view{window: size.window, script: "film.texts = false\n"})
		if err != nil {
			return fmt.Errorf("no picture taken, those there stay: %w", err)
		}
		defer p.close()
		if err := p.eval(`film.bare()`, nil); err != nil {
			return err
		}
		pages[i] = p
	}
	var (
		wg     sync.WaitGroup
		mu     sync.Mutex
		failed []string
	)
	for i, size := range filmSizes {
		wg.Go(func() {
			for _, id := range ids {
				target := filepath.Join(folder, id+size.end+".jpg")
				picture, err := pages[i].still(id)
				if err == nil {
					err = os.WriteFile(target, picture, 0o644)
				}
				mu.Lock()
				if err != nil {
					failed = append(failed, filepath.Base(target))
					fmt.Fprintf(os.Stderr, "%s: %v. %s stays as it is.\n", id, err, target)
				} else {
					fmt.Println(target)
				}
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if len(failed) > 0 {
		slices.Sort(failed)
		return fmt.Errorf("%d of %d pictures not taken: %s", len(failed), len(ids)*len(filmSizes), strings.Join(failed, ", "))
	}
	return nil
}

func (p *page) still(id string) ([]byte, error) {
	if err := p.eval(fmt.Sprintf("film.go(%q)", id), nil); err != nil {
		return nil, err
	}
	// The page draws a still a second time shortly after the first, which can be the one from before.
	if err := p.pause(500 * time.Millisecond); err != nil {
		return nil, err
	}
	if err := p.until(step{"the scene " + id, fmt.Sprintf("film.drawn(%q)", id)}); err != nil {
		return nil, err
	}
	picture, err := p.capture(".jpg", map[string]any{})
	if err != nil {
		return nil, err
	}
	return picture, p.filmed()
}

// --- the swipes

type device struct {
	name string
	view
}

var devices = []device{
	{"desktop", view{window: window{1440, 900, 1}, motion: true}},
	{"phone", view{window: window{390, 844, 2}, motion: true, phone: true}},
}

// place is where the page is (film.js, at).
type place struct {
	Step           int
	Name, Headline string
	Rest           bool
}

// gesture: by is 1 forwards, -1 back; twice is a second swipe while the film is still on its way.
type gesture struct {
	by    int
	twice bool
}

// swipes: once forwards from the first of the steps to the page below them, once back, and two swipes in a hurry, which are one step.
func swipes(steps int) []gesture {
	return slices.Concat(slices.Repeat([]gesture{{by: 1}}, steps), slices.Repeat([]gesture{{by: -1}}, steps), []gesture{{by: 1, twice: true}})
}

func (g gesture) name(phone bool) string {
	what, way := "wheel", "down"
	if g.by < 0 {
		way = "up"
	}
	if phone { // the finger goes the other way than the page
		what, way = "swipe", map[string]string{"down": "up", "up": "down"}[way]
	}
	if g.twice {
		way += " twice"
	}
	return what + " " + way
}

func checkFilm(ctx context.Context, b *browser, url string) error {
	errs := make([]error, len(devices))
	var wg sync.WaitGroup
	for i, d := range devices {
		wg.Go(func() {
			if err := d.check(ctx, b, url); err != nil {
				errs[i] = fmt.Errorf("%s: %w", d.name, err)
			}
		})
	}
	wg.Wait()
	return errors.Join(errs...)
}

// check swipes through the film and ends at the first swipe that leads elsewhere than one step on.
func (d device) check(ctx context.Context, b *browser, url string) error {
	p, err := openFilm(ctx, b, url, d.view)
	if err != nil {
		return err
	}
	defer p.close()
	var steps int
	if err := p.eval(`film.steps().length`, &steps); err != nil {
		return err
	}
	at, err := p.rest()
	if err != nil {
		return err
	}
	if at.Step != 1 {
		return fmt.Errorf("the page begins at step %d (%s), not at the first", at.Step, at.Name)
	}
	for _, g := range swipes(steps) {
		want := at.Step + g.by
		if err := p.swipe(d, g); err != nil {
			return err
		}
		if at, err = p.rest(); err != nil {
			return fmt.Errorf("after %s: %w", g.name(d.phone), err)
		}
		line := fmt.Sprintf("%-7s %4d×%-4d %-16s step %d  %-6s %s", d.name, d.width, d.height, g.name(d.phone), at.Step, at.Name, at.Headline)
		if at.Step != want {
			fmt.Printf("%s   <- should be step %d\n", line, want)
			return fmt.Errorf("%s led to step %d (%s) instead of %d", g.name(d.phone), at.Step, at.Name, want)
		}
		fmt.Println(line)
	}
	return nil
}

// rest waits until the page and the film have come to rest, and says where.
func (p *page) rest() (at place, err error) {
	var since time.Time // it has been resting there
	for began := time.Now(); time.Since(began) < stepTimeout; {
		var now place
		if err := p.eval(`film.at()`, &now); err != nil {
			return now, err
		}
		if err := p.filmed(); err != nil {
			return now, err
		}
		if !now.Rest || now != at {
			since = time.Now()
		} else if time.Since(since) > 300*time.Millisecond {
			return now, nil
		}
		at = now
		if err := p.pause(50 * time.Millisecond); err != nil {
			return now, err
		}
	}
	return at, fmt.Errorf("the film did not come to rest within %v, last at step %d (%s)", stepTimeout, at.Step, at.Name)
}

func (p *page) swipe(d device, g gesture) error {
	one := p.wheel
	if d.phone {
		one = p.finger
	}
	if err := one(d.window, g.by); err != nil || !g.twice {
		return err
	}
	// longer than the page takes two flicks of the wheel for one, and far shorter than the film takes for a step
	if err := p.pause(300 * time.Millisecond); err != nil {
		return err
	}
	return one(d.window, g.by)
}

// wheel: a flick of five notches. They carry their times and do not wait for the page: on a busy computer it would answer so late that the page took
// one flick for two.
func (p *page) wheel(w window, by int) error {
	const notches, apart = 5, 30 * time.Millisecond
	began := time.Now()
	for i := range notches {
		at := began.Add(time.Duration(i) * apart)
		notch := map[string]any{"type": "mouseWheel", "x": w.width / 2, "y": w.height / 2, "deltaX": 0, "deltaY": 100 * by, "timestamp": float64(at.UnixMicro()) / 1e6}
		if i == notches-1 {
			return p.call("Input.dispatchMouseEvent", notch, nil)
		}
		if err := p.send("Input.dispatchMouseEvent", notch); err != nil {
			return err
		}
		if err := p.pause(apart); err != nil {
			return err
		}
	}
	return nil
}

// finger: a quick swipe over not quite half of the screen.
func (p *page) finger(w window, by int) error {
	const moves = 8
	from, way := float64(w.height)*(.5+.22*float64(by)), -float64(w.height)*.44*float64(by)
	touch := func(kind string, points ...any) error {
		if points == nil {
			points = []any{}
		}
		return p.call("Input.dispatchTouchEvent", map[string]any{"type": kind, "touchPoints": points}, nil)
	}
	at := func(i int) map[string]any { return map[string]any{"x": w.width / 2, "y": from + way*float64(i)/moves} }
	if err := touch("touchStart", at(0)); err != nil {
		return err
	}
	for i := 1; i <= moves; i++ {
		if err := p.pause(16 * time.Millisecond); err != nil {
			return err
		}
		if err := touch("touchMove", at(i)); err != nil {
			return err
		}
	}
	return touch("touchEnd")
}

// pause waits, unless the command is ended.
func (p *page) pause(d time.Duration) error {
	select {
	case <-p.ctx.Done():
		return p.ctx.Err()
	case <-time.After(d):
		return nil
	}
}
