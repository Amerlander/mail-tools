package search

import (
	"os/exec"
	"syscall"
)

// startDetached startet ein Programm mit genau dieser Befehlszeile (wie windowsVerbatimArguments) und wartet nicht.
func startDetached(exe, cmdline string) error {
	cmd := exec.Command(exe)
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: cmdline}
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}
