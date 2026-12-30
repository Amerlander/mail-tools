// Package desktop: Tray-Symbol und Start mit der Anmeldung, unter Windows (reines Go ueber user32/shell32) und auf dem
// Mac (AppKit ueber purego, cocoa_darwin.go), beides ohne cgo; unter Linux tun die Funktionen nichts.
//
// Das Tray-Symbol oeffnet die Oberflaeche (Klick), startet „Jetzt synchronisieren“, zeigt Zeitplan und letzten Lauf
// und meldet das Ergebnis als Windows-Benachrichtigung. Ist die Programmdatei ersetzt worden, bietet es den Neustart an. Im Hintergrund (--hintergrund, so startet der Autostart)
// ist es das einzige Fenster von Mail-Tools.
package desktop

import "mail-tools/internal/lang"

// SyncName: the entry that starts a run, called as the button on the page. What it does in a mailbox its method says, so there is nothing more to name.
const SyncName = "Jetzt synchronisieren"

// Zustand: was das Menue des Tray-Symbols zeigt (bei jedem Oeffnen und alle paar Sekunden neu geholt).
type Zustand struct {
	Laeuft            bool   // it synchronises
	Schritt           string // where it is: „Sichere Mails …“
	Belegt            bool   // irgendein Vorgang laeuft (dann kein neuer Start)
	Zeitplan          string // z. B. „Zeitplan: alle 6 Std., nächster Lauf heute 14:00“
	Letzter           string // z. B. „Zuletzt: heute 08:00, fertig“
	Autostart         bool   // startet mit der Anmeldung
	AutostartMoeglich bool
	NeueFassung       bool   // Programmdatei seit dem Start ersetzt: Neustart anbieten
	Neustart          string // "", "wartet" (auf den laufenden Vorgang), "laeuft"
	Agenten           bool   // the access for agents is on
	Anfragen          int    // requests of agents that wait for an answer
}

// tip is what the symbol says when the pointer rests on it.
func (z Zustand) tip() string {
	tip := "Mail-Tools\n" + z.Zeitplan
	switch {
	case z.Anfragen == 1:
		tip = lang.T("Mail-Tools\nEin Agent wartet auf deine Antwort")
	case z.Anfragen > 1:
		tip = lang.T("Mail-Tools\n%d Anfragen von Agenten warten auf dich", z.Anfragen)
	case z.Laeuft:
		tip = "Mail-Tools\n" + z.Schritt
	}
	if z.NeueFassung {
		tip += lang.T("\nNeue Fassung installiert")
	}
	return tip
}

// dot at the symbol: somebody waiting comes before something running.
func (z Zustand) dot() Dot {
	switch {
	case z.Anfragen > 0:
		return AskingDot
	case z.Laeuft || z.Belegt:
		return BusyDot
	}
	return NoDot
}

// Tray ist das Symbol im Infobereich der Taskleiste.
type Tray struct {
	Zustand func() Zustand

	Adresse      func(tab string) string // what Oeffnen opens
	MeldungsBild string                  // Windows: where the picture of notifications that stay is kept (MeldeOffen); empty: there are none

	Oeffnen   func(tab string) // Oberflaeche im Browser, tab z. B. "zeitplan" (leer: Startseite)
	Kurz      func()           // „Jetzt synchronisieren“
	Abbrechen func()
	Autostart func(on bool)
	Agenten   func(on bool)
	Neustart  func() // auf die neue Fassung, sobald nichts mehr laeuft
	Beenden   func()

	plattform
}
