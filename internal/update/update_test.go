package update

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type fakeGitHub struct {
	*httptest.Server
	downloads  atomic.Int32
	tag, asset string
	status     int
	short      bool // the download breaks off
	file       string
	swapped    string                     // what is there instead of the file that was signed
	signature  func(signed []byte) []byte // what is there instead of the signature; nil: there is none
}

// testKeys: what the program trusts in these tests, and the key for it. stranger is the key of somebody else.
var testKeys, testKey, stranger = func() ([]Key, ed25519.PrivateKey, ed25519.PrivateKey) {
	public, key, _ := ed25519.GenerateKey(nil)
	_, other, _ := ed25519.GenerateKey(nil)
	return []Key{{MainKey, public}}, key, other
}()

func sumOf(file string) string {
	sum := sha256.Sum256([]byte(file))
	return hex.EncodeToString(sum[:])
}

func (g *fakeGitHub) manifest(version string) []byte {
	return Manifest(version, map[string]string{g.asset: sumOf(g.file), "Mail-Tools-Mac.zip": sumOf("package")})
}

func newGitHub(t *testing.T) *fakeGitHub {
	g := &fakeGitHub{tag: "v1.1.0", asset: "mail-tools.exe", status: 200, file: "MZ new program", signature: func(signed []byte) []byte { return signed }}
	mux := http.NewServeMux()
	mux.HandleFunc("/latest", func(w http.ResponseWriter, r *http.Request) {
		if g.status != 200 {
			w.WriteHeader(g.status)
			return
		}
		assets := []any{ // also the packages for whoever is new, which no update may take
			map[string]any{"name": "Mail-Tools-Mac.zip", "size": 7, "browser_download_url": g.URL + "/package"},
			map[string]any{"name": g.asset, "size": len(g.content()), "digest": "sha256:" + sumOf(g.content()), "browser_download_url": g.URL + "/file"}}
		if g.signature != nil {
			assets = append(assets, map[string]any{"name": SignatureAsset, "browser_download_url": g.URL + "/signature"})
		}
		json.NewEncoder(w).Encode(map[string]any{"tag_name": g.tag, "html_url": "https://github.com/x/releases/" + g.tag, "assets": assets})
	})
	mux.HandleFunc("/signature", func(w http.ResponseWriter, r *http.Request) {
		w.Write(g.signature(Sign(g.manifest(g.tag), testKey)))
	})
	mux.HandleFunc("/file", func(w http.ResponseWriter, r *http.Request) {
		g.downloads.Add(1)
		if g.short {
			w.Write([]byte(g.file[:5]))
			return
		}
		w.Write([]byte(g.content()))
	})
	g.Server = httptest.NewServer(mux)
	t.Cleanup(g.Close)
	return g
}

func (g *fakeGitHub) content() string {
	if g.swapped != "" {
		return g.swapped
	}
	return g.file
}

func newUpdater(t *testing.T, g *fakeGitHub) *Updater {
	dir := t.TempDir()
	exe := filepath.Join(dir, "mail-tools.exe")
	if err := os.WriteFile(exe, []byte("MZ old program"), 0o755); err != nil {
		t.Fatal(err)
	}
	return &Updater{Version: "v1.0.9", Exe: exe, Asset: "mail-tools.exe", API: g.URL + "/latest", File: filepath.Join(dir, "update.json"), Keys: testKeys}
}

func waitFor(t *testing.T, u *Updater, state string) Status {
	t.Helper()
	for range 300 {
		if st := u.Status(); st.State == state {
			return st
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("not %q: %+v", state, u.Status())
	return Status{}
}

func content(t *testing.T, u *Updater) string {
	t.Helper()
	b, err := os.ReadFile(u.Exe)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func onlyFiles(t *testing.T, u *Updater, want ...string) {
	t.Helper()
	list, _ := os.ReadDir(filepath.Dir(u.Exe))
	var got []string
	for _, f := range list {
		got = append(got, f.Name())
	}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("files: %q, want %q", got, want)
	}
}

func TestInstallsByItself(t *testing.T) {
	g := newGitHub(t)
	u := newUpdater(t, g)
	u.Verify = func(path, version string) error {
		if version != "v1.1.0" || filepath.Dir(path) != filepath.Dir(u.Exe) {
			t.Errorf("verify %s %s", path, version)
		}
		return nil
	}
	u.OnInstalled = func() { t.Error("nobody asked for it: the restart waits until the program is idle") }
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go u.Run(ctx)
	st := waitFor(t, u, Installed)
	if st.Latest != "v1.1.0" || st.ByHand || !st.Auto || st.Checked == "" || content(t, u) != "MZ new program" {
		t.Fatalf("%+v %q", st, content(t, u))
	}
	onlyFiles(t, u, "mail-tools.exe")
}

func TestAsksFirst(t *testing.T) {
	g := newGitHub(t)
	u := newUpdater(t, g)
	if err := u.SetAuto(false); err != nil {
		t.Fatal(err)
	}
	u = &Updater{Version: u.Version, Exe: u.Exe, Asset: u.Asset, API: u.API, File: u.File, Keys: u.Keys} // the choice outlasts a restart
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go u.Run(ctx)
	if st := waitFor(t, u, Available); st.Auto || st.Page == "" || content(t, u) != "MZ old program" {
		t.Fatalf("%+v", st)
	}
	asked := make(chan struct{}, 1)
	u.OnInstalled = func() { asked <- struct{}{} }
	if err := u.Install(); err != nil {
		t.Fatal(err)
	}
	if st := waitFor(t, u, Installed); !st.ByHand || content(t, u) != "MZ new program" {
		t.Fatalf("%+v", st)
	}
	<-asked
}

func TestSwitchingOnInstallsWhatWaits(t *testing.T) {
	u := newUpdater(t, newGitHub(t))
	u.SetAuto(false)
	if err := u.CheckNow(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, u, Available)
	u.SetAuto(true)
	waitFor(t, u, Installed)
}

// Whatever goes wrong: the old program stays in place, nothing else stays behind, and trying again works.
func TestFailureKeepsTheOldProgram(t *testing.T) {
	for name, c := range map[string]struct {
		spoil func(*fakeGitHub, *Updater)
		text  string
	}{
		"broken off": {func(g *fakeGitHub, u *Updater) { g.short = true }, "brach ab"},
		"no program": {func(g *fakeGitHub, u *Updater) { g.file = "<html>" }, "kein Windows-Programm"},
		"wrong version": {func(g *fakeGitHub, u *Updater) {
			u.Verify = func(string, string) error { return errors.New("startet nicht") }
		}, "startet nicht"},
	} {
		t.Run(name, func(t *testing.T) {
			g := newGitHub(t)
			u := newUpdater(t, g)
			u.loaded, u.auto = true, false
			c.spoil(g, u)
			if err := u.CheckNow(context.Background()); err != nil {
				t.Fatal(err)
			}
			u.Install()
			if st := waitFor(t, u, Failed); !strings.Contains(st.Error, c.text) {
				t.Fatalf("%+v", st)
			}
			if content(t, u) != "MZ old program" {
				t.Fatal("the old program is gone")
			}
			onlyFiles(t, u, "mail-tools.exe")
			// looking again does not wipe out what went wrong
			u.Check(context.Background())
			waitFor(t, u, Failed)
			g.short, g.file, u.Verify = false, "MZ new program", nil
			u.Check(context.Background())
			u.Install()
			waitFor(t, u, Installed)
		})
	}
}

func TestNothingToInstall(t *testing.T) {
	for name, spoil := range map[string]func(*fakeGitHub){
		"same":              func(g *fakeGitHub) { g.tag = "v1.0.9" },
		"older":             func(g *fakeGitHub) { g.tag = "v1.0.8" },
		"no release":        func(g *fakeGitHub) { g.status = 404 },
		"other processor":   func(g *fakeGitHub) { g.asset = "mail-tools-windows-arm64.exe" },
		"not a version tag": func(g *fakeGitHub) { g.tag = "nightly" },
	} {
		t.Run(name, func(t *testing.T) {
			g := newGitHub(t)
			spoil(g)
			u := newUpdater(t, g)
			if err := u.CheckNow(context.Background()); err != nil {
				t.Fatal(err)
			}
			if st := u.Status(); st.State != Current || u.Install() == nil {
				t.Fatalf("%+v", st)
			}
		})
	}
	g := newGitHub(t)
	g.status = 403 // GitHub's limit
	u := newUpdater(t, g)
	if err := u.CheckNow(context.Background()); err == nil || u.Status().Checked != "" {
		t.Fatalf("%v %+v", err, u.Status())
	}
}

// A build of one's own (every landing installs one) never looks, and a program that was replaced meanwhile stays as it is.
func TestLeavesOwnBuildsAlone(t *testing.T) {
	g := newGitHub(t)
	u := newUpdater(t, g)
	u.Version = ""
	u.Run(context.Background()) // returns at once
	if st := u.Status(); st.Checks || st.State != Unknown || u.Check(context.Background()) == nil {
		t.Fatalf("%+v", st)
	}
	u = newUpdater(t, g)
	u.Replaced = func() bool { return true }
	u.CheckNow(context.Background())
	time.Sleep(50 * time.Millisecond)
	if st := u.Status(); st.State != Available || content(t, u) != "MZ old program" {
		t.Fatalf("%+v", st)
	}
}

// While the program offers to move, it neither looks nor writes anything beside itself.
func TestHoldsWhileMoving(t *testing.T) {
	holdTick = 10 * time.Millisecond
	u := newUpdater(t, newGitHub(t))
	var free atomic.Bool
	u.Hold = func() bool { return !free.Load() }
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go u.Run(ctx)
	time.Sleep(100 * time.Millisecond)
	if st := u.Status(); st.State != Unknown || st.Checked != "" {
		t.Fatalf("%+v", st)
	}
	onlyFiles(t, u, "mail-tools.exe")
	free.Store(true)
	waitFor(t, u, Installed)
}

func TestVersions(t *testing.T) {
	if Compare("v1.10.0", "v1.9.9") <= 0 || Compare("v1.0.0", "v2.0.0") >= 0 || Compare("v1.2.3", "v1.2.3") != 0 {
		t.Error("Compare")
	}
	for _, v := range []string{"", "1.2.3", "v1.2", "v1.2.3-rc1", "dev-abc"} {
		if IsRelease(v) {
			t.Errorf("%q is no release", v)
		}
	}
}
