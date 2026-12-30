package desktop

import "mail-tools/internal/lang"

// The menu in the menu bar of the Mac, as data: what it says is decided here and tested everywhere, how it is shown in
// tray_darwin.go. It says the same as the menu under Windows (tray_windows.go).

type command int

const (
	cmdNone command = iota // text only
	cmdOpen
	cmdRun
	cmdCancel
	cmdSchedule
	cmdAutostart
	cmdAgents
	cmdRequests
	cmdRestart
	cmdQuit
)

type entry struct {
	text      string // empty: a separator
	cmd       command
	checked   bool
	greyed    bool
	separator bool
}

func menuEntries(z Zustand) []entry {
	line := entry{separator: true}
	var m []entry
	if z.NeueFassung {
		switch z.Neustart {
		case "":
			m = append(m, entry{text: lang.T("Neue Fassung – neu starten"), cmd: cmdRestart})
		case "wartet":
			m = append(m, entry{text: lang.T("Neustart nach dem laufenden Vorgang …"), greyed: true})
		default:
			m = append(m, entry{text: lang.T("Startet neu …"), greyed: true})
		}
		m = append(m, line)
	}
	m = append(m, entry{text: lang.T("Mail-Tools öffnen"), cmd: cmdOpen})
	switch {
	case z.Anfragen == 1:
		m = append(m, entry{text: lang.T("Anfrage eines Agenten ansehen …"), cmd: cmdRequests})
	case z.Anfragen > 1:
		m = append(m, entry{text: lang.T("%d Anfragen von Agenten ansehen …", z.Anfragen), cmd: cmdRequests})
	}
	if z.Laeuft {
		m = append(m, entry{text: z.Schritt, greyed: true}, entry{text: lang.T("Abbrechen"), cmd: cmdCancel})
	} else {
		m = append(m, entry{text: lang.Word(SyncName), cmd: cmdRun, greyed: z.Belegt})
	}
	m = append(m, line, entry{text: z.Zeitplan, greyed: true})
	if z.Letzter != "" {
		m = append(m, entry{text: z.Letzter, greyed: true})
	}
	return append(m,
		entry{text: lang.T("Zeitplan einstellen …"), cmd: cmdSchedule},
		entry{text: lang.Word(AutostartName), cmd: cmdAutostart, checked: z.Autostart, greyed: !z.AutostartMoeglich},
		entry{text: lang.T("Zugang für Agenten"), cmd: cmdAgents, checked: z.Agenten},
		line,
		entry{text: lang.T("Mail-Tools beenden"), cmd: cmdQuit})
}

// do carries out what was chosen; ask is the question before the program ends while something runs.
func (t *Tray) do(c command, z Zustand, ask func(title, text, yes string) bool) {
	switch c {
	case cmdOpen:
		t.Oeffnen("")
	case cmdRun:
		t.Kurz()
	case cmdCancel:
		t.Abbrechen()
	case cmdSchedule:
		t.Oeffnen("zeitplan")
	case cmdAutostart:
		t.Autostart(!z.Autostart)
	case cmdAgents:
		t.Agenten(!z.Agenten)
	case cmdRequests:
		t.Oeffnen("freigabe")
	case cmdRestart:
		t.Neustart()
	case cmdQuit:
		if z.Belegt && !ask(lang.T("Mail-Tools beenden?"), lang.T("Gerade läuft ein Vorgang. Beim Beenden bricht er mittendrin ab (bereits Verschobenes lässt sich rückgängig machen)."), lang.T("Trotzdem beenden")) {
			return
		}
		t.Beenden()
	}
}
