package main

import (
	"fmt"
	"net"
	"net/http"
	"os"
	"testing"
	"testing/fstest"

	"mail-tools/internal/lang"
	"mail-tools/internal/server"
)

// laufend: ein Server wie der von run (Token, Weiterleitung mit Cookie), auf einem freien Port.
func laufend(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	token := "0123456789abcdef"
	srv := &http.Server{Handler: server.New(server.Config{Port: port, Token: token, UI: fstest.MapFS{}})}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	return fmt.Sprintf("http://127.0.0.1:%d/?token=%s", port, token)
}

// verwaist: Adresse eines Ports, auf dem niemand mehr lauscht (wie nach einem Absturz).
func verwaist(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	return fmt.Sprintf("http://127.0.0.1:%d/?token=0123456789abcdef", port)
}

// Ein zweiter Start fuer denselben Datenordner oeffnet nur die Oberflaeche der laufenden Instanz und endet.
func TestZweiterStartOeffnetLaufendeInstanz(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("MAIL_TOOLS_HOME", dir)
	t.Setenv("MAIL_UI_NO_OPEN", "")
	if err := lang.Choose(dir, lang.German); err != nil { // whatever the system speaks
		t.Fatal(err)
	}
	url := laufend(t)
	if err := instanzSpeichern(instanzDatei(dir), instanz{URL: url, PID: 1}); err != nil {
		t.Fatal(err)
	}
	var geoeffnet []string
	alt := openBrowser
	openBrowser = func(u string) { geoeffnet = append(geoeffnet, u) }
	t.Cleanup(func() { openBrowser = alt })

	if err := run(nil); err != nil {
		t.Fatal(err)
	}
	if len(geoeffnet) != 1 || geoeffnet[0] != url {
		t.Fatalf("Browser geoeffnet mit %q, erwartet %q", geoeffnet, url)
	}

	// im Hintergrund (Autostart): kein Browser
	geoeffnet = nil
	if err := run([]string{"--hintergrund"}); err != nil {
		t.Fatal(err)
	}
	if len(geoeffnet) != 0 {
		t.Fatalf("im Hintergrund Browser geoeffnet: %q", geoeffnet)
	}
}

// Nach einem Absturz liegt die Datei noch da: sie zaehlt nicht, ebenso wenig ein fremdes Programm auf dem Port.
func TestVeralteteInstanzDatei(t *testing.T) {
	dir := t.TempDir()
	datei := instanzDatei(dir)
	if _, ok := laufendeInstanz(datei); ok {
		t.Fatal("ohne Datei laufend")
	}
	os.MkdirAll(dir+"/state", 0o755)
	os.WriteFile(datei, []byte("kaputt"), 0o600)
	if _, ok := laufendeInstanz(datei); ok {
		t.Fatal("kaputte Datei laufend")
	}

	instanzSpeichern(datei, instanz{URL: verwaist(t), PID: 1})
	if _, ok := laufendeInstanz(datei); ok {
		t.Fatal("verwaiste Instanz laufend")
	}

	// ein anderes Programm hat den Port inzwischen und leitet alles weiter, aber ohne unser Token
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	fremd := &http.Server{Handler: http.RedirectHandler("/anderswo", http.StatusFound)}
	go fremd.Serve(ln)
	defer fremd.Close()
	instanzSpeichern(datei, instanz{URL: fmt.Sprintf("http://%s/?token=0123456789abcdef", ln.Addr()), PID: 1})
	if _, ok := laufendeInstanz(datei); ok {
		t.Fatal("fremder Server als Instanz erkannt")
	}

	// mit laufendem Server: erkannt; Entfernen nur, wenn die Datei noch diese Instanz nennt
	url := laufend(t)
	instanzSpeichern(datei, instanz{URL: url, PID: 1})
	if inst, ok := laufendeInstanz(datei); !ok || inst.URL != url {
		t.Fatalf("laufende Instanz nicht erkannt: %+v %v", inst, ok)
	}
	instanzEntfernen(datei, instanz{URL: verwaist(t)})
	if _, err := os.Stat(datei); err != nil {
		t.Fatal("Datei einer anderen Instanz entfernt")
	}
	instanzEntfernen(datei, instanz{URL: url})
	if _, err := os.Stat(datei); !os.IsNotExist(err) {
		t.Fatal("eigene Datei nicht entfernt")
	}
}
