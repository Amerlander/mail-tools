//go:build !windows && !darwin

package main

import (
	"syscall"

	"mail-tools/internal/home"
	"mail-tools/internal/lang"
)

// Ohne Konsole startet die Datei nur unter Windows (siehe konsole_windows.go).

func ohneKonsoleGestartet() bool { return false }
func stdNachNul()                {}
func befehlsKonsole()            {}
func fehlerFenster(string)       {}

const backgroundPrompt = "Master-Passwort: im Hintergrund keine Abfrage möglich. Mail-Tools beenden und von Hand starten."

func settle(home.Home, bool) (bool, error) { return false, nil }

// neustartAttr: die neue Fassung in eigener Sitzung starten, unabhaengig von dieser Instanz.
func neustartAttr() *syscall.SysProcAttr { return &syscall.SysProcAttr{Setsid: true} }

func konsolenAbfrage(string) (string, error) {
	return "", lang.Error("Master-Passwort: keine Konsole für die Eingabe (MAIL_SORTER_MASTER setzen)")
}

func passwortFenster(string) error { return lang.Error("nur unter Windows") }
