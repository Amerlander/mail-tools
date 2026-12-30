//go:build !windows && !darwin

package desktop

import (
	"context"

	"mail-tools/internal/lang"
)

type plattform struct{}

// Supported: gibt es ein Tray-Symbol?
func Supported() bool { return false }

// Run tut nichts und kehrt zurueck, wenn ctx endet.
func (t *Tray) Run(ctx context.Context) error {
	<-ctx.Done()
	return nil
}

func (t *Tray) Melde(titel, text string, warnung bool) {}

func (t *Tray) MeldeZu(tab, titel, text string) {}

func (t *Tray) MeldeOffen(tab, titel, text string) {}

func (t *Tray) MeldeErledigt() {}

// Main runs the program; only the Mac needs more for that (cocoa_darwin.go).
func Main(f func() error) error { return f() }

const AutostartName = "Bei der Anmeldung starten"

// Autostart gibt es nur unter Windows und auf dem Mac.
type Autostart struct{}

func NeuerAutostart(home string, fromEnv bool) (*Autostart, bool) { return nil, false }

func (a *Autostart) Status() (bool, string, error) {
	return false, "", lang.Error("Nur unter Windows und auf dem Mac.")
}

func (a *Autostart) Move(exe string) error { return nil }

func (a *Autostart) Set(on bool) error { return lang.Error("Nur unter Windows und auf dem Mac.") }
