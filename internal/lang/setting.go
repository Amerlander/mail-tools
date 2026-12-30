package lang

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// FileName is the file of the data folder that holds the chosen language: {"language":"en"}. Without it, it is that of the system.
const FileName = "language.json"

type setting struct {
	Language Language `json:"language"`
}

// Load sets the language chosen in this data folder, or that of the system if none was chosen.
func Load(dir string) {
	var s setting
	if b, err := os.ReadFile(filepath.Join(dir, FileName)); err != nil || json.Unmarshal(b, &s) != nil || !Valid(s.Language) {
		s.Language = System()
	}
	Set(s.Language)
}

// Choose keeps the language in this data folder and sets it.
func Choose(dir string, l Language) error {
	b, _ := json.Marshal(setting{l})
	if err := os.WriteFile(filepath.Join(dir, FileName), append(b, '\n'), 0o644); err != nil {
		return err
	}
	Set(l)
	return nil
}

// System is the language of the operating system, English if it is one there are no texts for.
func System() Language { return nearest(system()) }

// nearest: name is like „de-AT“, „de_DE.UTF-8“ or „en“
func nearest(name string) Language {
	name = strings.ToLower(name)
	if rest, ok := strings.CutPrefix(name, "de"); ok && (rest == "" || strings.ContainsAny(rest[:1], "-_.@")) {
		return German
	}
	return English
}
