// Package update looks for a newer release of Mail-Tools on GitHub, downloads it, checks it and puts it in the place of the
// running program file. The restart is not its business: the program notices a replaced file by itself, whoever replaced it
// (cmd/mail-tools/fassung.go), and changes over once nothing runs.
//
// What GitHub says about a release, whoever has the account there can make up. So only a file that is signed is unpacked or started (sign.go).
//
// Only a release looks (the tag is built in, go run ./cmd/build -version v1.2.3), under Windows and as an app on the Mac. A build of one's
// own never does, so an installation that follows a checkout is not replaced by a release.
package update

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"mail-tools/internal/lang"
)

// LatestURL is GitHub's answer to what the newest release is: neither a draft nor a pre-release.
const LatestURL = "https://api.github.com/repos/Amerlander/mail-tools/releases/latest"

// Every is how often a running program looks.
const Every = 24 * time.Hour

var holdTick = 2 * time.Second

const sizeMax = 500 << 20 // a program file is about 25 MB

// Asset is the name of the Windows program for a processor (GOARCH), in dist and at every release.
func Asset(goarch string) string {
	if goarch == "amd64" {
		return "mail-tools.exe"
	}
	return "mail-tools-windows-" + goarch + ".exe"
}

// MacAsset is the app for the Mac, for both processors, at every release.
const MacAsset = "mail-tools-macos.zip"

// The states of Status.State.
const (
	Unknown     = ""            // not looked yet
	Current     = "current"     // this is the newest release
	Available   = "available"   // Latest is newer and can be installed
	Downloading = "downloading" // on its way (Progress)
	Installed   = "installed"   // in place; the program changes over once it restarts
	Failed      = "failed"      // could not be installed (Error)
)

// Status is what the interface shows.
type Status struct {
	Version  string  `json:"version,omitempty"` // of this program, v1.2.3; empty for a build of one's own
	Build    string  `json:"build,omitempty"`   // the commit of a build of one's own
	Checks   bool    `json:"checks"`            // does this program look for releases at all?
	Auto     bool    `json:"auto"`              // install by itself what is found
	State    string  `json:"state"`
	ByHand   bool    `json:"byHand,omitempty"` // the owner asked for this installation
	Latest   string  `json:"latest,omitempty"` // the newest release
	Page     string  `json:"page,omitempty"`   // its page, with what is new
	Progress float64 `json:"progress,omitempty"`
	Error    string  `json:"error,omitempty"`   // why installing failed, or looking when the owner asked for it
	Checked  string  `json:"checked,omitempty"` // when it last looked with success (RFC 3339)
}

type release struct {
	version, page, url string
	signature          string // where its SignatureAsset is; empty: it has none
	size               int64
	sum                string // the SHA-256 of the program that was signed for this version
	refused            error  // why there is no such sum: it is neither downloaded nor is its page shown, both may be forged
}

// Updater keeps the state for the running program. All but Version may be left out.
type Updater struct {
	Version string // built in, see IsRelease
	Off     bool   // never look (other systems than Windows and the Mac)
	Exe     string // what is replaced: the running program file, on the Mac the app
	Asset   string // what to take from a release (Asset)
	API     string // LatestURL, except in tests and the demo
	File    string // update.json in the data folder: the choice of the owner; empty: not kept
	Keys    []Key  // one of them has to have signed the release (Keys); without any nothing is installed
	Client  *http.Client

	// Unpack turns the downloaded archive at path into the program at path; nil: the download is the program.
	Unpack func(path string) error
	// Verify starts the downloaded program and sees that it is the version it should be, before it takes the place.
	Verify func(path, version string) error
	// Replaced: was the program file replaced since the start, by whomever? Then nothing is installed over it.
	Replaced func() bool
	// Hold: not now, look again in a moment (a program that still offers to move out of the downloads folder).
	Hold func() bool
	// OnInstalled is called once a release the owner asked for is in place.
	OnInstalled func()

	mu      sync.Mutex
	loaded  bool
	auto    bool
	st      Status
	rel     *release
	running bool
}

type settings struct {
	Auto *bool `json:"auto,omitempty"`
}

// load under u.mu. Without a file, and with one that cannot be read, updates install themselves.
func (u *Updater) load() {
	if u.loaded {
		return
	}
	u.loaded, u.auto = true, true
	if u.File == "" {
		return
	}
	var s settings
	if b, err := os.ReadFile(u.File); err == nil && json.Unmarshal(b, &s) == nil && s.Auto != nil {
		u.auto = *s.Auto
	}
}

// SetAuto keeps the choice whether updates install themselves. One that waits already is installed now.
func (u *Updater) SetAuto(on bool) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.load()
	if u.File != "" {
		b, _ := json.MarshalIndent(settings{Auto: &on}, "", "  ")
		tmp := u.File + ".tmp"
		if err := os.WriteFile(tmp, append(b, '\n'), 0o644); err != nil {
			return err
		}
		if err := os.Rename(tmp, u.File); err != nil {
			os.Remove(tmp)
			return err
		}
	}
	u.auto = on
	if on && u.st.State == Available {
		u.start(false)
	}
	return nil
}

func (u *Updater) checks() bool { return IsRelease(u.Version) && !u.Off }

// Status for the interface.
func (u *Updater) Status() Status {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.load()
	st := u.st
	st.Checks, st.Auto = u.checks(), u.auto
	if IsRelease(u.Version) {
		st.Version = u.Version
	} else {
		st.Build = Build()
	}
	return st
}

// Run looks at once and then every Every until ctx ends, and installs what it finds unless the owner wants to be asked.
func (u *Updater) Run(ctx context.Context) {
	if !u.checks() {
		return
	}
	for u.Hold != nil && u.Hold() {
		select {
		case <-ctx.Done():
			return
		case <-time.After(holdTick):
		}
	}
	t := time.NewTicker(Every)
	defer t.Stop()
	for {
		u.Check(ctx) // offline or GitHub does not answer: nothing to tell, the next time will do
		u.mu.Lock()
		u.load()
		if u.auto && (u.st.State == Available || u.st.State == Failed) {
			u.start(false)
		}
		u.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Check asks for the newest release. If that fails, the state stays as it was.
func (u *Updater) Check(ctx context.Context) error {
	if !u.checks() {
		return lang.Error("Diese Fassung sucht nicht nach Updates.")
	}
	rel, err := u.latest(ctx)
	if err == nil && rel != nil && Compare(rel.version, u.Version) > 0 {
		err = u.readSignature(ctx, rel)
	}
	if err != nil {
		return lang.Errorf("GitHub ist gerade nicht erreichbar (%w).", err)
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	u.st.Checked = time.Now().Format(time.RFC3339)
	if u.running || u.st.State == Installed {
		return nil
	}
	failed := u.st.State == Failed && rel != nil && u.rel != nil && rel.version == u.rel.version && u.rel.refused == nil
	u.rel, u.st.Latest, u.st.Page = nil, "", ""
	if rel != nil {
		u.st.Latest, u.st.Page = rel.version, rel.page
	}
	switch {
	case rel == nil || Compare(rel.version, u.Version) <= 0:
		u.st.State, u.st.Error = Current, ""
	case rel.refused != nil:
		u.rel, u.st.State, u.st.Error, u.st.Page = rel, Failed, u.explain(rel.refused), ""
	case failed: // still the same one: what went wrong stays in sight until it works
		u.rel = rel
	default:
		u.rel, u.st.State, u.st.Error = rel, Available, ""
	}
	return nil
}

// CheckNow is Check for a click: it also installs, unless the owner wants to be asked.
func (u *Updater) CheckNow(ctx context.Context) error {
	if err := u.Check(ctx); err != nil {
		return err
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	u.load()
	if u.auto && u.st.State == Available {
		u.start(true)
	}
	return nil
}

func (u *Updater) get(ctx context.Context, url, accept string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", accept)
	req.Header.Set("User-Agent", "mail-tools/"+u.Version)
	c := u.Client
	if c == nil {
		c = http.DefaultClient
	}
	return c.Do(req)
}

// latest: nil if there is no release (yet) with a program for this processor.
func (u *Updater) latest(ctx context.Context) (*release, error) {
	api := u.API
	if api == "" {
		api = LatestURL
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	r, err := u.get(ctx, api, "application/vnd.github+json")
	if err != nil {
		return nil, reason(err)
	}
	defer r.Body.Close()
	if r.StatusCode == http.StatusNotFound {
		return nil, nil
	}
	if r.StatusCode != http.StatusOK {
		return nil, errors.New(r.Status)
	}
	var got struct {
		Tag        string `json:"tag_name"`
		Page       string `json:"html_url"`
		Draft      bool   `json:"draft"`
		Prerelease bool   `json:"prerelease"`
		Assets     []struct {
			Name string `json:"name"`
			URL  string `json:"browser_download_url"`
			Size int64  `json:"size"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(&got); err != nil {
		return nil, lang.Error("unverständliche Antwort")
	}
	if got.Draft || got.Prerelease || !IsRelease(got.Tag) {
		return nil, nil
	}
	if !strings.HasPrefix(got.Page, "https://") { // it becomes a link on the page
		got.Page = ""
	}
	rel := &release{version: got.Tag, page: got.Page}
	for _, a := range got.Assets {
		switch a.Name {
		case u.Asset:
			rel.url, rel.size = a.URL, a.Size
		case SignatureAsset:
			rel.signature = a.URL
		}
	}
	if rel.url == "" {
		return nil, nil
	}
	return rel, nil
}

// readSignature sets rel.sum or, if the signature is missing or wrong, rel.refused. An error: it could not be asked for.
func (u *Updater) readSignature(ctx context.Context, rel *release) error {
	var signed []byte
	if rel.signature != "" {
		ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		r, err := u.get(ctx, rel.signature, "application/octet-stream")
		if err != nil {
			return reason(err)
		}
		defer r.Body.Close()
		switch r.StatusCode {
		case http.StatusOK:
			if signed, err = io.ReadAll(io.LimitReader(r.Body, signatureMax)); err != nil {
				return reason(err)
			}
		case http.StatusNotFound:
		default:
			return errors.New(r.Status)
		}
	}
	rel.sum, rel.refused = SignedSum(signed, u.Keys, rel.version, u.Asset)
	return nil
}

// Install downloads the newer release and puts it in place because the owner asked for it. It returns at once.
func (u *Updater) Install() error {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.running || u.st.State == Installed {
		return nil
	}
	if u.rel == nil {
		return lang.Error("Es gibt keine neuere Version.")
	}
	if u.rel.refused != nil {
		return errors.New(u.st.Error)
	}
	u.start(true)
	return nil
}

// start under u.mu.
func (u *Updater) start(byHand bool) {
	if u.running || u.rel == nil || u.rel.refused != nil || u.Replaced != nil && u.Replaced() {
		return
	}
	u.running = true
	u.st.State, u.st.Progress, u.st.Error, u.st.ByHand = Downloading, 0, "", byHand
	go u.install(*u.rel, byHand)
}

func (u *Updater) install(rel release, byHand bool) {
	next := nextPath(u.Exe)
	err := u.fetch(rel, next) // compares it with the signed sum, before anything looks into the download or even starts it
	if err == nil && u.Unpack != nil {
		err = u.Unpack(next)
	}
	if err == nil && u.Verify != nil {
		err = u.Verify(next, rel.version)
	}
	if err == nil && u.Replaced != nil && u.Replaced() {
		err = lang.Error("inzwischen wurde schon eine andere Fassung installiert")
	}
	if err == nil {
		_, err = Replace(u.Exe, next)
	}
	u.mu.Lock()
	u.running = false
	if err != nil {
		os.RemoveAll(next)
		u.st.State, u.st.Progress, u.st.Error = Failed, 0, u.explain(err)
		u.mu.Unlock()
		return
	}
	u.st.State, u.st.Progress = Installed, 1
	u.mu.Unlock()
	if byHand && u.OnInstalled != nil {
		u.OnInstalled()
	}
}

// fetch downloads the program to path. Without an error it is the one that was signed.
func (u *Updater) fetch(rel release, path string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	r, err := u.get(ctx, rel.url, "application/octet-stream")
	if err != nil {
		return reason(err)
	}
	defer r.Body.Close()
	if r.StatusCode != http.StatusOK {
		return errors.New(r.Status)
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	sum := sha256.New()
	p := &progress{u: u, size: rel.size}
	n, err := io.Copy(io.MultiWriter(f, sum, p), io.LimitReader(r.Body, sizeMax))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	switch {
	case err != nil:
		return reason(err)
	case rel.size > 0 && n != rel.size:
		return lang.Error("der Download brach ab")
	case !strings.EqualFold(rel.sum, hex.EncodeToString(sum.Sum(nil))):
		return lang.Error("der Download passt nicht zur Unterschrift, er könnte gefälscht sein")
	case u.Unpack == nil && !bytes.Equal(p.head, []byte("MZ")):
		return lang.Error("der Download ist kein Windows-Programm")
	}
	return nil
}

// progress counts the bytes into the status and keeps the first two, with which every Windows program starts.
type progress struct {
	u       *Updater
	size, n int64
	head    []byte
}

func (p *progress) Write(b []byte) (int, error) {
	if k := 2 - len(p.head); k > 0 {
		p.head = append(p.head, b[:min(k, len(b))]...)
	}
	p.n += int64(len(b))
	if p.size > 0 {
		p.u.mu.Lock()
		p.u.st.Progress = min(float64(p.n)/float64(p.size), 1)
		p.u.mu.Unlock()
	}
	return len(b), nil
}

// reason leaves out the address, which is long and says nothing to the owner.
func reason(err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return lang.Error("es hat zu lange gedauert")
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

func (u *Updater) explain(err error) string {
	if errors.Is(err, os.ErrPermission) || errors.Is(err, syscall.EROFS) { // read-only: a downloaded app that was never moved
		return lang.T("Mail-Tools darf seinen Programmordner nicht ändern (") + filepath.Dir(u.Exe) + ")."
	}
	return lang.T("Das Update ließ sich nicht installieren: ") + err.Error() + "."
}
