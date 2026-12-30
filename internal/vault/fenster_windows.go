package vault

import (
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

// ohneFenster: PowerShell (Hello, DPAPI) ohne eigenes Konsolenfenster starten. Ohne Konsole (Start per Doppelklick)
// oeffnete Windows sonst fuer jeden Aufruf kurz ein Fenster.
func ohneFenster(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
}
