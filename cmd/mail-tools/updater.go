package main

import (
	"context"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"mail-tools/internal/lang"
	"mail-tools/internal/macapp"
	"mail-tools/internal/update"
)

// stamp is set when building a release: go run ./cmd/build -version v1.2.3 (update.Stamp).
var stamp string

// version is the tag of a release (v1.2.3). Empty in a build of one's own, above all the one a landing installs: that never
// looks for updates.
var version = update.Unstamp(stamp)

// updateURLEnv: ask here for the newest release instead of at GitHub. For the demo (go run ./cmd/demo --update).
const updateURLEnv = "MAIL_TOOLS_UPDATE_URL"

// demoKeys takes the place of the keys that may sign releases (update.ParseKeys). Only the demo sets it, when it builds its programs: it signs
// with a key of its own. Deliberately no environment variable, with which anybody could slip a release its own key.
var demoKeys string

func updateKeys() []update.Key {
	if keys, err := update.ParseKeys(demoKeys); err == nil && len(keys) > 0 {
		return keys
	}
	return update.Keys()
}

func newUpdater(f *fassung, file string) *update.Updater {
	u := &update.Updater{Version: version, Off: runtime.GOOS != "windows" || f.start == nil, Exe: f.pfad,
		Asset: update.Asset(runtime.GOARCH), API: os.Getenv(updateURLEnv), File: file, Keys: updateKeys(), Verify: verifyVersion, Replaced: f.Neu}
	if app, ok := macapp.Root(f.pfad); ok && runtime.GOOS == "darwin" { // the app is replaced as a whole
		u.Off, u.Exe, u.Asset, u.Unpack = f.start == nil, app, update.MacAsset, macapp.Unpack
		u.Verify = func(app, want string) error { return verifyVersion(macapp.Exe(app), want) }
	}
	return u
}

// verifyVersion: the downloaded program must start and say the version that was announced.
func verifyVersion(path, want string) error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute) // a virus scanner may look at it first
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "--version")
	cmd.SysProcAttr = neustartAttr() // without a window
	out, err := cmd.Output()
	if err != nil {
		return lang.Errorf("die neue Fassung startet nicht (%w)", err)
	}
	if got := strings.TrimSpace(string(out)); got != want {
		return lang.Errorf("der Download ist %q statt %s", got, want)
	}
	return nil
}
