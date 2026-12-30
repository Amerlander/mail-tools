package main

import (
	"os"
	"os/exec"
	"syscall"

	"golang.org/x/term"

	"mail-tools/internal/desktop"
	"mail-tools/internal/home"
	"mail-tools/internal/lang"
	"mail-tools/internal/macapp"
)

// Opened in the Finder, the app has no terminal: questions and errors come as dialogs (internal/desktop).

func ohneKonsoleGestartet() bool {
	_, ok := macapp.Root(programFile())
	return ok && !term.IsTerminal(int(os.Stdin.Fd()))
}

func programFile() string {
	exe, _ := os.Executable()
	return exe
}

func stdNachNul()     {}
func befehlsKonsole() {}

func fehlerFenster(text string) { desktop.Ask("Mail-Tools", text, "OK") }

// neustartAttr: start the new version in a session of its own, independent of this one.
func neustartAttr() *syscall.SysProcAttr { return &syscall.SysProcAttr{Setsid: true} }

func konsolenAbfrage(question string) (string, error) { return desktop.AskPassword(question) }

func passwortFenster(string) error { return lang.Error("nur unter Windows") }

const backgroundPrompt = "Master-Passwort: im Hintergrund keine Abfrage möglich. Mail-Tools beenden und im Ordner „Programme“ öffnen (oder den Tresor mit Touch ID oder Schlüsselbund anlegen)."

// settle: an app that was just downloaded offers to move into the folder „Programme“, before anything else. moved: it runs
// there now, and this one has to end.
func settle(h home.Home, background bool) (moved bool, err error) {
	app, ok := macapp.Root(programFile())
	if !ok || background || h.FromEnv || os.Getenv("MAIL_UI_NO_OPEN") != "" {
		return false, nil
	}
	user, err := os.UserHomeDir()
	if err != nil {
		return false, nil
	}
	m := macapp.Mover{App: app, Home: user, Data: h.Dir, System: "/Applications", Ask: desktop.Ask,
		Open: func(app string) error { return exec.Command("open", "-n", app).Run() }} // -n: not this one, which has the same name
	moved, err = m.Settle()
	if err != nil { // it can do its work from here too
		desktop.Ask(lang.T("Mail-Tools ließ sich nicht in den Ordner „Programme“ bewegen."), err.Error()+lang.T("\n\nEs läuft jetzt von hier aus weiter."), "OK")
		return false, nil
	}
	return moved, nil
}
