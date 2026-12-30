package update

import (
	"os"
	"path/filepath"
	"time"

	"mail-tools/internal/lang"
)

// Swap puts the program file next (on the Mac the app, a folder) in the place of exe. Windows does not let a running program be overwritten, but it can be
// renamed: the old file becomes <exe>.alt-<time> ("" if there was none) and goes with Cleanup or the next Replace, once it no
// longer runs. If it fails, the old file is back.
func Swap(exe, next string) (old string, err error) {
	if _, err := os.Stat(exe); err == nil {
		old = exe + ".alt-" + time.Now().Format("20060102-150405.000")
		if err := os.Rename(exe, old); err != nil {
			os.RemoveAll(next)
			return "", lang.Errorf("alte Datei nicht umbenennbar: %w", err)
		}
	}
	if err := os.Rename(next, exe); err != nil {
		if old != "" {
			if back := os.Rename(old, exe); back != nil {
				return "", lang.Errorf("%w; die bisherige Datei heißt jetzt %s", err, filepath.Base(old))
			}
		}
		os.RemoveAll(next)
		return "", err
	}
	return old, nil
}

// Replace is Swap for good. A running program keeps the old version until it restarts; running says whether one does.
func Replace(exe, next string) (running bool, err error) {
	old, err := Swap(exe, next)
	if err != nil {
		return false, err
	}
	if old != "" {
		running = os.RemoveAll(old) != nil
	}
	removeOld(exe)
	return running, nil
}

// removeOld: what earlier replacements left behind. One that still runs stays; false then.
func removeOld(exe string) bool {
	left, _ := filepath.Glob(filepath.Join(filepath.Dir(exe), "*.alt-*"))
	all := true
	for _, f := range left {
		if name := filepath.Base(exe) + ".alt-"; len(filepath.Base(f)) > len(name) && filepath.Base(f)[:len(name)] == name {
			all = os.RemoveAll(f) == nil && all
		}
	}
	return all
}

// Cleanup after a start, before Run: a download that broke off, and in the background the replaced file, once the program
// that ran from it has ended.
func Cleanup(exe string) {
	os.RemoveAll(nextPath(exe))
	go func() {
		for range 30 {
			if removeOld(exe) {
				return
			}
			time.Sleep(time.Second)
		}
	}()
}

// nextPath is where the new file waits beside the program: the same drive, so that taking its place is a mere renaming.
func nextPath(exe string) string { return exe + ".neu" }
