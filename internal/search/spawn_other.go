//go:build !windows

package search

import "os/exec"

// startDetached shows a file in the Finder of the Mac; on other systems Reveal answers 501 before.
func startDetached(exe, path string) error {
	cmd := exec.Command(exe, "-R", path)
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}
