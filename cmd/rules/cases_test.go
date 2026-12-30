package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

func TestCompareCases(t *testing.T) {
	other, own := t.TempDir(), t.TempDir()
	put(t, filepath.Join(other, "fixtures.json"), `[
  { "from": "Laden <post@laden.example>", "subject": "Dein Konto wurde gesperrt", "expect": null },
  { "from": "Laden <post@laden.example>", "subject": "20 % Rabatt", "expect": "lesen" },
  { "from": "Laden <post@laden.example>", "subject": "Neue Anmeldung", "expect": "konten" },
  { "from": "Laden <post@laden.example>", "to": "<mira@toepferei-holt.example>", "subject": "Umfrage", "expect": null },
  { "from": "Betrug <x@betrug.example>", "subject": "Gewinn", "expect": "spamPhishing" },
  { "from": "Karla Muster <karla@muster.example>", "subject": "Vase", "expect": null },
  { "from": "Verein <info@verein.example>", "subject": "Rundbrief", "expect": null }
]`)
	put(t, filepath.Join(own, "folders.json"), `{ "folders": [
  { "key": "lesen", "path": ["Lesen"], "icon": "buch", "color": "tuerkis" },
  { "key": "spamWerbung", "path": ["Spam"], "icon": "gesperrt", "color": "grau" }
] }`)
	put(t, filepath.Join(own, "common", "10-werbung.json"), `{ "rules": [
  { "id": "laden", "folder": "spamWerbung", "when": { "from": ["laden.example", "betrug.example"] } },
  { "id": "verein", "folder": "lesen", "when": { "from": "verein.example" } }
] }`)
	// Decided in the own set, whoever the mail goes to there
	put(t, filepath.Join(own, "fixtures.json"), `[{ "from": "Laden <post@laden.example>", "subject": "Umfrage", "expect": "spamWerbung" }]`)

	var out bytes.Buffer
	if err := compareCases(own, other, false, &out); err == nil {
		t.Error("genuine mails in the spam are no error")
	}
	got := strings.Split(strings.TrimSpace(out.String()), "\n")
	want := []string{
		"posteingang -> spamWerbung (laden): Laden <post@laden.example> | Dein Konto wurde gesperrt",
		"konten -> spamWerbung (laden): Laden <post@laden.example> | Neue Anmeldung",
	}
	if len(got) != 3 || got[0] != want[0] || got[1] != want[1] || !strings.HasPrefix(got[2], "2 von 7 ") {
		t.Errorf("got\n%s", out.String())
	}

	out.Reset()
	if err := compareCases(own, other, true, &out); err != nil {
		t.Error(err)
	}
	for _, s := range []string{"20 % Rabatt", "Gewinn", "Rundbrief", "5 von 7 "} {
		if !strings.Contains(out.String(), s) {
			t.Errorf("-all without %q:\n%s", s, out.String())
		}
	}

	put(t, filepath.Join(own, "common", "10-werbung.json"), `{ "rules": [{ "id": "betrug", "folder": "spamWerbung", "when": { "from": "betrug.example" } }] }`)
	out.Reset()
	if err := compareCases(own, other, false, &out); err != nil {
		t.Errorf("%v\n%s", err, out.String())
	}
}
