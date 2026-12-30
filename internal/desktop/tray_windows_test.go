//go:build windows

package desktop

import (
	"encoding/xml"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// What agents ask for is foreign text: in the notification it stays text.
func TestToastXML(t *testing.T) {
	var x struct {
		Scenario string   `xml:"scenario,attr"`
		Launch   string   `xml:"launch,attr"`
		Text     []string `xml:"visual>binding>text"`
		Actions  []struct {
			Arguments string `xml:"arguments,attr"`
		} `xml:"actions>action"`
	}
	title, text, url := `A & "B" <text> fragt`, "In deinen Mails suchen?\n</text>", "http://localhost:4780/?token=ab&tab=freigabe"
	if err := xml.Unmarshal([]byte(toastXML(title, text, url)), &x); err != nil {
		t.Fatal(err)
	}
	if x.Scenario != "reminder" || x.Launch != url || len(x.Text) != 2 || x.Text[0] != title || x.Text[1] != text || len(x.Actions) != 2 || x.Actions[0].Arguments != url {
		t.Errorf("%+v", x)
	}
}

// Shows a real one for some seconds, only when asked: MAIL_TOOLS_TOAST=1 go test -run TestToastOnScreen ./internal/desktop
func TestToastOnScreen(t *testing.T) {
	if os.Getenv("MAIL_TOOLS_TOAST") == "" {
		t.Skip("MAIL_TOOLS_TOAST")
	}
	if err := registerToasts(filepath.Join(t.TempDir(), "state", "notification.png")); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"4", "11"} { // the second right after the first is taken back, as MeldeOffen does it
		if err := clearToasts(); err != nil {
			t.Fatal(err)
		}
		if err := showToast("Claude Code fragt", n+" Anfragen warten auf dich.\nHier klicken zum Freigeben.", "http://localhost:4780/"); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(12 * time.Second) // longer than one of the tray symbol stays
	if err := clearToasts(); err != nil {
		t.Error(err)
	}
}

// A click on a notification opens the page it is about, one on the symbol the start page.
func TestKlickZiel(t *testing.T) {
	ziele := make(chan string, 1)
	tr := &Tray{Oeffnen: func(tab string) { ziele <- tab }}
	aktiv = tr
	defer func() { aktiv = nil }()
	klick := func(was uintptr, want string) {
		t.Helper()
		tr.letzterKlick = time.Time{}
		wndProc(0, msgTray, 0, was)
		select {
		case got := <-ziele:
			if got != want {
				t.Errorf("opened %q, want %q", got, want)
			}
		case <-time.After(5 * time.Second):
			t.Error("nothing opened")
		}
	}
	klick(ninBalloonClick, "")
	tr.ziel = "freigabe" // what melden notes once the notification is shown
	klick(ninBalloonClick, "freigabe")
	klick(wmLButtonUp, "")
}
