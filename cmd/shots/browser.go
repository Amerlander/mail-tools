package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"golang.org/x/net/websocket"

	"mail-tools/internal/lang"
)

// The browser: an installed Chrome or Edge without a window, with a profile of its own, driven over the DevTools protocol
// (https://chromedevtools.github.io/devtools-protocol/).

const origin = "http://shots.example" // the only one the browser lets in, besides programs without one

// findBrowser: Chrome, else Edge or Chromium.
func findBrowser() (string, error) {
	var places []string
	switch runtime.GOOS {
	case "windows":
		for _, p := range []string{`Google\Chrome\Application\chrome.exe`, `Microsoft\Edge\Application\msedge.exe`} {
			for _, root := range []string{"ProgramFiles", "ProgramFiles(x86)", "LocalAppData"} {
				if dir := os.Getenv(root); dir != "" {
					places = append(places, filepath.Join(dir, p))
				}
			}
		}
	case "darwin":
		for _, name := range []string{"Google Chrome", "Microsoft Edge", "Chromium"} {
			places = append(places, "/Applications/"+name+".app/Contents/MacOS/"+name)
		}
	default:
		for _, name := range []string{"google-chrome", "google-chrome-stable", "microsoft-edge", "chromium", "chromium-browser"} {
			if p, err := exec.LookPath(name); err == nil {
				return p, nil
			}
		}
	}
	for _, p := range places {
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	return "", errors.New("neither Chrome nor Edge is installed, one of them is needed to take the pictures")
}

type browser struct {
	*program
	address string // of its WebSocket
}

// startBrowser: in the language of the pictures, for what the browser itself writes into a page (an empty date field). flags: more of its switches.
func startBrowser(ctx context.Context, exe, profile string, l lang.Language, flags ...string) (*browser, error) {
	p, err := start(exec.Command(exe, append(flags, "--headless=new", "--remote-debugging-port=0", "--remote-allow-origins="+origin, "--user-data-dir="+profile,
		"--no-first-run", "--no-default-browser-check", "--disable-extensions", "--disable-sync", "--disable-background-networking", "--disable-component-update",
		"--disable-background-timer-throttling", "--disable-renderer-backgrounding", "--disable-backgrounding-occluded-windows", // several pages at once
		"--hide-scrollbars", "--mute-audio", "--force-color-profile=srgb", "--lang="+string(l), "about:blank")...))
	if err != nil {
		return nil, fmt.Errorf("%s does not start: %w", exe, err)
	}
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end) && ctx.Err() == nil; time.Sleep(50 * time.Millisecond) {
		// Two lines, the port and the path. The browser writes the file in one go, but not at once.
		b, _ := os.ReadFile(filepath.Join(profile, "DevToolsActivePort"))
		if port, path, ok := strings.Cut(strings.TrimSpace(string(b)), "\n"); ok {
			return &browser{p, "ws://127.0.0.1:" + strings.TrimSpace(port) + strings.TrimSpace(path)}, nil
		}
	}
	p.end()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return nil, fmt.Errorf("%s does not answer", exe)
}

// quit asks the browser to close, and ends it if it does not. On a busy computer one that has drawn the film takes up to a minute to vanish when it is ended
// at once, and its folder cannot be deleted until then.
func (b *browser) quit() {
	if ws, err := websocket.Dial(b.address, "", origin); err == nil {
		websocket.JSON.Send(ws, map[string]any{"id": 1, "method": "Browser.close"})
		defer ws.Close()
	}
	gone := make(chan struct{})
	go func() { b.cmd.Wait(); close(gone) }()
	wait := func() {
		select {
		case <-gone:
		case <-time.After(10 * time.Second):
		}
	}
	wait()
	b.tree.End() // also what it has left behind
	wait()
}

// page is a tab with cookies and storage of its own, over a connection of its own: commands go one after the other.
type page struct {
	ctx     context.Context
	ws      *websocket.Conn
	stop    func() bool
	id      int
	session string
	context string
}

// window: the size of the page in CSS pixels, and how many pixels of the picture one of them gets.
type window struct {
	width, height int
	scale         float64
}

// view is how the browser shows a page.
type view struct {
	window
	mac    bool   // it says that it runs on a Mac
	phone  bool   // it is one, with a finger instead of a mouse
	motion bool   // things may move; else the page is asked to keep still
	script string // runs in the page before its own ones, after page.js
}

const cdpTimeout = 30 * time.Second // for one command

func (b *browser) open(ctx context.Context, url string, l view) (p *page, err error) {
	ws, err := websocket.Dial(b.address, "", origin)
	if err != nil {
		return nil, fmt.Errorf("the browser does not answer: %w", err)
	}
	p = &page{ctx: ctx, ws: ws, stop: context.AfterFunc(ctx, func() { ws.Close() })}
	defer func() {
		if err != nil {
			p.close()
		}
	}()
	var r struct{ BrowserContextID, TargetID, SessionID string }
	if err = p.call("Target.createBrowserContext", map[string]any{}, &r); err != nil {
		return nil, err
	}
	p.context = r.BrowserContextID
	if err = p.call("Target.createTarget", map[string]any{"url": "about:blank", "browserContextId": p.context}, &r); err != nil {
		return nil, err
	}
	if err = p.call("Target.attachToTarget", map[string]any{"targetId": r.TargetID, "flatten": true}, &r); err != nil {
		return nil, err
	}
	p.session = r.SessionID
	if l.mac {
		if err = p.call("Emulation.setUserAgentOverride", map[string]any{
			"userAgent": "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Safari/537.36", "platform": "MacIntel",
			"userAgentMetadata": map[string]any{"platform": "macOS", "platformVersion": "15.0.0", "architecture": "arm", "model": "", "mobile": false}}, nil); err != nil {
			return nil, err
		}
	}
	motion := "reduce"
	if l.motion {
		motion = "no-preference"
	}
	for _, c := range []struct {
		method string
		params map[string]any
	}{
		{"Emulation.setDeviceMetricsOverride", map[string]any{"width": l.width, "height": l.height, "screenWidth": l.width, "screenHeight": l.height,
			"deviceScaleFactor": l.scale, "mobile": l.phone}},
		{"Emulation.setTouchEmulationEnabled", map[string]any{"enabled": l.phone}},
		{"Emulation.setEmulatedMedia", map[string]any{"features": []any{
			map[string]any{"name": "prefers-color-scheme", "value": "light"}, map[string]any{"name": "prefers-reduced-motion", "value": motion}}}},
		{"Emulation.setFocusEmulationEnabled", map[string]any{"enabled": true}},
		{"Page.enable", map[string]any{}}, // else the next one does nothing
		{"Page.addScriptToEvaluateOnNewDocument", map[string]any{"source": helpers + l.script}},
		{"Page.navigate", map[string]any{"url": url}},
	} {
		if err = p.call(c.method, c.params, nil); err != nil {
			return nil, err
		}
	}
	return p, nil
}

func (p *page) close() {
	if p.context != "" {
		p.session = ""
		p.call("Target.disposeBrowserContext", map[string]any{"browserContextId": p.context}, nil)
	}
	p.stop()
	p.ws.Close()
}

// call sends one command and waits for its answer. Events in between do not matter here.
func (p *page) call(method string, params map[string]any, result any) error {
	err := p.send(method, params)
	for err == nil {
		var a struct {
			ID     int
			Result json.RawMessage
			Error  *struct{ Message string }
		}
		if err = websocket.JSON.Receive(p.ws, &a); err != nil || a.ID != p.id {
			continue
		}
		if a.Error != nil {
			return fmt.Errorf("%s: %s", method, a.Error.Message)
		}
		if result == nil {
			return nil
		}
		return json.Unmarshal(a.Result, result)
	}
	if p.ctx.Err() != nil {
		return p.ctx.Err()
	}
	return fmt.Errorf("%s: %w", method, err)
}

// send sends one command without waiting for its answer, which the next call passes over.
func (p *page) send(method string, params map[string]any) error {
	p.id++
	p.ws.SetDeadline(time.Now().Add(cdpTimeout))
	msg := map[string]any{"id": p.id, "method": method, "params": params}
	if p.session != "" {
		msg["sessionId"] = p.session
	}
	return websocket.JSON.Send(p.ws, msg)
}

// eval runs an expression in the page, waits for its promise and reads its value.
func (p *page) eval(js string, value any) error {
	var r struct {
		Result           struct{ Value json.RawMessage }
		ExceptionDetails *struct {
			Text      string
			Exception struct{ Description string }
		}
	}
	if err := p.call("Runtime.evaluate", map[string]any{"expression": js, "awaitPromise": true, "returnByValue": true}, &r); err != nil {
		return err
	}
	if e := r.ExceptionDetails; e != nil {
		return fmt.Errorf("%s %s", e.Text, e.Exception.Description)
	}
	if len(r.Result.Value) == 0 {
		return nil
	}
	return json.Unmarshal(r.Result.Value, value)
}

const (
	stepTimeout  = 2 * time.Minute // the stand-in of the AI looks at three mailboxes for most of one
	errorTimeout = 5 * time.Second // while a page loads, a step may fail for a moment
)

// until tries a step until it succeeds.
func (p *page) until(s step) error {
	began := time.Now()
	works := began // when the step last ran without an error
	for time.Since(began) < stepTimeout {
		var ok bool
		if err := p.eval(s.js, &ok); err == nil {
			if ok {
				return nil
			}
			works = time.Now()
		} else if p.ctx.Err() != nil || time.Since(works) > errorTimeout {
			return fmt.Errorf("%s: %w", s.what, err)
		}
		select {
		case <-p.ctx.Done():
			return p.ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
	return fmt.Errorf("%s: did not happen within %v", s.what, stepTimeout)
}

// picture takes it once everything is drawn.
func (p *page) picture(s shot) ([]byte, error) {
	frame, _ := json.Marshal([]any{s.cut.from, s.cut.to, s.cut.above, s.cut.beside, s.cut.below})
	var clip *struct{ X, Y, Width, Height float64 }
	if err := p.eval("shots.ready(..."+string(frame)+")", &clip); err != nil {
		return nil, err
	}
	if clip == nil {
		return nil, fmt.Errorf("the part to cut out, %s to %s, is not there", s.cut.from, s.cut.to)
	}
	return p.capture(s.file, map[string]any{"clip": map[string]any{"x": clip.X, "y": clip.Y, "width": clip.Width, "height": clip.Height, "scale": 1}})
}

// capture: as the ending of the file says, the window or what params cut out of it.
func (p *page) capture(file string, params map[string]any) ([]byte, error) {
	switch path.Ext(file) {
	case ".webp":
		params["format"], params["quality"] = "webp", quality
	case ".jpg":
		params["format"], params["quality"] = "jpeg", quality
	default:
		params["format"] = "png"
	}
	var r struct{ Data []byte }
	err := p.call("Page.captureScreenshot", params, &r)
	return r.Data, err
}
