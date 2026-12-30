package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Eine Instanz je Datenordner: die laufende steht in <Datenordner>/state/mail-tools.json (Adresse samt Token und PID,
// wie beim frueheren Starter bis Commit 8d819cf). Ein zweiter Start findet sie dort, prueft, ob sie antwortet, oeffnet
// nur ihre Oberflaeche und endet. Nach einem Absturz bleibt die Datei liegen; dann antwortet niemand und der Start
// laeuft normal weiter (und ueberschreibt sie).
type instanz struct {
	URL string `json:"url"`
	PID int    `json:"pid"`
}

func instanzDatei(dir string) string { return filepath.Join(dir, "state", "mail-tools.json") }

// laufendeInstanz: die Instanz aus der Datei, wenn sie antwortet.
func laufendeInstanz(datei string) (instanz, bool) {
	var inst instanz
	b, err := os.ReadFile(datei)
	if err != nil || json.Unmarshal(b, &inst) != nil || inst.URL == "" {
		return inst, false
	}
	return inst, antwortet(inst.URL)
}

// antwortet: mit gueltigem Token leitet der Server weiter (302) und setzt ein Cookie mit dem Token (sein Name haengt von Port
// und Fassung ab, server.Cookie); ein anderes
// Programm, das den Port inzwischen belegt, tut das nicht. Das Zeitlimit deckt auch eine Instanz, die gerade
// startet: sie lauscht schon, bedient aber erst ein paar Millisekunden spaeter.
func antwortet(url string) bool {
	_, rest, ok := strings.Cut(url, "token=")
	if !ok {
		return false
	}
	token, _, _ := strings.Cut(rest, "&")
	c := http.Client{
		Timeout:       3 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := c.Get(url)
	if err != nil {
		return false
	}
	resp.Body.Close()
	for _, ck := range resp.Cookies() {
		if ck.Value == token {
			return resp.StatusCode == http.StatusFound
		}
	}
	return false
}

func instanzSpeichern(datei string, inst instanz) error {
	if err := os.MkdirAll(filepath.Dir(datei), 0o755); err != nil {
		return err
	}
	b, _ := json.Marshal(inst)
	return os.WriteFile(datei, b, 0o600) // enthaelt das Token: nur fuer den Benutzer lesbar
}

// instanzEntfernen beim Beenden, aber nur, wenn die Datei noch diese Instanz nennt.
func instanzEntfernen(datei string, inst instanz) {
	var d instanz
	if b, err := os.ReadFile(datei); err == nil && json.Unmarshal(b, &d) == nil && d.URL == inst.URL {
		os.Remove(datei)
	}
}
