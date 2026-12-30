package main

import (
	"os"
	"os/exec"
	"strconv"
	"sync"
	"time"

	"mail-tools/internal/lang"
	"mail-tools/internal/server"
)

// Neue Fassung: nach jeder Landung ersetzt go run ./cmd/build -install die Datei im Programmordner, waehrend
// Mail-Tools oft weiterlaeuft (die laufende Datei wird nur umbenannt). Erkannt an Groesse oder Aenderungszeit der
// Datei unter dem Pfad, mit dem Mail-Tools gestartet wurde. Der Neustart (Tray-Menue, Oberflaeche) startet sie mit
// denselben Angaben, Port und Token neu, damit offene Seiten weiterarbeiten; die neue Instanz wartet, bis diese beendet ist.
type fassung struct {
	pfad  string
	start os.FileInfo // nil: Datei unbekannt, keine Erkennung

	mu  sync.Mutex
	neu bool
}

func fassungBeimStart() *fassung {
	p, err := os.Executable()
	if err != nil {
		return &fassung{}
	}
	fi, err := os.Stat(p)
	if err != nil {
		return &fassung{}
	}
	return &fassung{pfad: p, start: fi}
}

// Neu: ist die Datei seit dem Start ersetzt worden? Fehlt sie gerade (mitten im Ersetzen), noch nicht.
func (f *fassung) Neu() bool {
	if f.start == nil {
		return false
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.neu {
		fi, err := os.Stat(f.pfad)
		f.neu = err == nil && (fi.Size() != f.start.Size() || !fi.ModTime().Equal(f.start.ModTime()))
	}
	return f.neu
}

// neustartEnv: beim Neustart gesetzt (PID der alten Instanz); die neue wartet, bis die alte nicht mehr antwortet, und
// laeuft ohne Konsole (konsole_windows.go).
const neustartEnv = "MAIL_TOOLS_NEUSTART"

// starten: die neue Fassung als eigenen Prozess starten (ohne Konsole, ohne Browser); danach beendet sich diese Instanz.
func (f *fassung) starten(port int, token string) error {
	if f.start == nil {
		return lang.Errorf("Programmdatei unbekannt")
	}
	cmd := nachfolger(f.pfad, port, token)
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

// nachfolger: the program at this path, started to take over port and token once this one ends (nachNeustart).
func nachfolger(pfad string, port int, token string) *exec.Cmd {
	cmd := exec.Command(pfad, os.Args[1:]...)
	cmd.Env = append(os.Environ(), neustartEnv+"="+strconv.Itoa(os.Getpid()), "MAIL_UI_PORT="+strconv.Itoa(port), "MAIL_UI_TOKEN="+token, "MAIL_UI_NO_OPEN=1")
	cmd.SysProcAttr = neustartAttr()
	return cmd
}

// nachNeustart: in der neuen Instanz warten, bis die alte nicht mehr antwortet (sie beendet sich gleich nach dem Start
// der neuen), dann den alten Port nehmen, sobald er frei ist (offene Seiten finden den Server so wieder).
func nachNeustart(datei string, port int) server.Listeners {
	ende := time.Now().Add(30 * time.Second)
	for time.Now().Before(ende) {
		if _, ok := laufendeInstanz(datei); !ok {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	for time.Now().Before(ende) {
		if ln, err := server.Listen(port); err == nil {
			return ln
		}
		time.Sleep(200 * time.Millisecond)
	}
	return nil
}
