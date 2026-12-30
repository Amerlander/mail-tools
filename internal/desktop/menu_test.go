package desktop

import (
	"slices"
	"testing"
)

func TestMenuEntries(t *testing.T) {
	texts := func(z Zustand) (out []string) {
		for _, e := range menuEntries(z) {
			switch {
			case e.separator:
				out = append(out, "-")
			case e.greyed:
				out = append(out, "("+e.text+")")
			case e.checked:
				out = append(out, "✓ "+e.text)
			default:
				out = append(out, e.text)
			}
		}
		return out
	}
	for name, c := range map[string]struct {
		z    Zustand
		want []string
	}{
		"idle": {Zustand{Zeitplan: "Zeitplan: aus", AutostartMoeglich: true, Autostart: true},
			[]string{"Mail-Tools öffnen", SyncName, "-", "(Zeitplan: aus)", "Zeitplan einstellen …", "✓ " + AutostartName, "Zugang für Agenten", "-", "Mail-Tools beenden"}},
		"running": {Zustand{Zeitplan: "Zeitplan: aus", Laeuft: true, Belegt: true, Schritt: "Sichere Mails …", Letzter: "Zuletzt: heute 08:00, fertig"},
			[]string{"Mail-Tools öffnen", "(Sichere Mails …)", "Abbrechen", "-", "(Zeitplan: aus)", "(Zuletzt: heute 08:00, fertig)", "Zeitplan einstellen …",
				"(" + AutostartName + ")", "Zugang für Agenten", "-", "Mail-Tools beenden"}},
		"new version, something else runs": {Zustand{Zeitplan: "Zeitplan: aus", Belegt: true, NeueFassung: true, Neustart: "wartet", AutostartMoeglich: true},
			[]string{"(Neustart nach dem laufenden Vorgang …)", "-", "Mail-Tools öffnen", "(" + SyncName + ")", "-", "(Zeitplan: aus)", "Zeitplan einstellen …",
				AutostartName, "Zugang für Agenten", "-", "Mail-Tools beenden"}},
		"agents ask": {Zustand{Zeitplan: "Zeitplan: aus", AutostartMoeglich: true, Agenten: true, Anfragen: 2},
			[]string{"Mail-Tools öffnen", "2 Anfragen von Agenten ansehen …", SyncName, "-", "(Zeitplan: aus)", "Zeitplan einstellen …",
				AutostartName, "✓ Zugang für Agenten", "-", "Mail-Tools beenden"}},
	} {
		if got := texts(c.z); !slices.Equal(got, c.want) {
			t.Errorf("%s:\n%q\nwant\n%q", name, got, c.want)
		}
	}
}

func TestMenuDo(t *testing.T) {
	var got string
	tr := &Tray{Oeffnen: func(tab string) { got = "open " + tab }, Beenden: func() { got = "quit" },
		Autostart: func(on bool) { got = map[bool]string{true: "on", false: "off"}[on] },
		Agenten:   func(on bool) { got = map[bool]string{true: "agents on", false: "agents off"}[on] }}
	do := func(c command, z Zustand, yes bool, want string) {
		t.Helper()
		got = ""
		tr.do(c, z, func(string, string, string) bool { got = "asked"; return yes })
		if got != want {
			t.Errorf("%d: %q, want %q", c, got, want)
		}
	}
	do(cmdSchedule, Zustand{}, false, "open zeitplan")
	do(cmdAutostart, Zustand{Autostart: true}, false, "off")
	do(cmdAgents, Zustand{}, false, "agents on")
	do(cmdRequests, Zustand{Anfragen: 1}, false, "open freigabe")
	do(cmdQuit, Zustand{}, false, "quit")
	do(cmdQuit, Zustand{Belegt: true}, false, "asked") // no: it runs on
	do(cmdQuit, Zustand{Belegt: true}, true, "quit")
	do(cmdNone, Zustand{}, false, "")
}

// An agent that waits comes before a job that runs, at the symbol and in its text.
func TestSymbolSays(t *testing.T) {
	for _, c := range []struct {
		z    Zustand
		tip  string
		dot  Dot
		pick string
	}{
		{Zustand{Zeitplan: "Zeitplan: aus"}, "Mail-Tools\nZeitplan: aus", NoDot, "idle"},
		{Zustand{Laeuft: true, Schritt: "Sichere Mails …", NeueFassung: true}, "Mail-Tools\nSichere Mails …\nNeue Fassung installiert", BusyDot, "running"},
		{Zustand{Laeuft: true, Anfragen: 1}, "Mail-Tools\nEin Agent wartet auf deine Antwort", AskingDot, "one request"},
		{Zustand{Anfragen: 11}, "Mail-Tools\n11 Anfragen von Agenten warten auf dich", AskingDot, "several"},
	} {
		if c.z.tip() != c.tip || c.z.dot() != c.dot {
			t.Errorf("%s: %q %d", c.pick, c.z.tip(), c.z.dot())
		}
	}
	if c := Symbol(32, AskingDot).NRGBAAt(23, 23); c.R < 0xe0 || c.B > 0x80 {
		t.Errorf("no amber: %+v", c)
	}
}

// The template has ink in both states, and the dot of the busy one makes a difference.
func TestTemplate(t *testing.T) {
	idle, busy := Template(36, false), Template(36, true)
	if idle.NRGBAAt(18, 27).A != 255 || idle.NRGBAAt(0, 0).A != 0 || busy.NRGBAAt(29, 27).A != 255 || slices.Equal(idle.Pix, busy.Pix) {
		t.Error("drawing")
	}
}
