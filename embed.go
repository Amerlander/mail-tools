// Package mailtools bettet die Dateien ein, die die Go-Datei mitbringt. go:embed kann nur Dateien unter dem
// eigenen Paketordner einbetten (kein ..), deshalb liegt diese Datei im Wurzelordner.
package mailtools

import (
	"embed"
	"io/fs"
	"strings"

	"mail-tools/internal/lang"
)

//go:embed packages/ui/public
var ui embed.FS

// The stage of the product page: letters, shelf and light, for the opening film (auftaktfilm.js)
//
//go:embed site/js/math.js site/js/mails.js site/js/shaders.js site/js/world.js
var stage embed.FS

// The English texts of the pages
//
//go:embed packages/ui/en.json
var catalog []byte

var pages = func() lang.Pages {
	p, err := lang.ReadPages(catalog)
	if err != nil {
		panic("packages/ui/en.json: " + err.Error())
	}
	return p
}()

// UI ist die Browser-Oberflaeche (packages/ui/public), Wurzel = index.html, in the chosen language; welt/ is the stage of the product page.
var UI fs.FS = withStage{lang.FS(sub(ui, "packages/ui/public"), pages), sub(stage, "site/js")}

// CheckTexts holds the pages against their English texts (cmd/texts).
func CheckTexts() (lang.Report, error) { return lang.CheckPages(sub(ui, "packages/ui/public"), pages) }

// withStage opens what is below welt/ from the stage, everything else from the interface
type withStage struct{ ui, stage fs.FS }

func (w withStage) Open(name string) (fs.File, error) {
	if rest, ok := strings.CutPrefix(name, "welt/"); ok {
		return w.stage.Open(rest)
	}
	return w.ui.Open(name)
}

func sub(f fs.FS, dir string) fs.FS { s, _ := fs.Sub(f, dir); return s }

//go:embed rules/folders.json rules/kinds.json rules/lists.json rules/common rules/fixtures.json rules/rules.schema.json rules/kinds.schema.json rules/lists.schema.json rules/ANLEITUNG.md rules/GUIDE.md
var rules embed.FS

// Rules sind die allgemeinen Regeln (rules/) mit Testfaellen, Schemas und Anleitung, Wurzel = Regelordner. Daraus entsteht
// der Regelordner eines Datenordners (rules.Create); sie selbst gelten nur, solange der keinen hat (rules.Locate).
var Rules, _ = fs.Sub(rules, "rules")
