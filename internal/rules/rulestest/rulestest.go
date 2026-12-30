// Package rulestest gives tests a second set of folder names: the general rules, but with a subfolder for each kind of
// notification, order and spam and with characters that are awkward in names. The tests of sorting and backup are written
// for these names, and so hold for a set with names of one's own.
package rulestest

import (
	"io"
	"io/fs"
	"strings"
	"time"

	mailtools "mail-tools"
	"mail-tools/internal/rules"
)

const foldersJSON = `{
  "folders": [
    { "key": "geld", "path": ["3 Geld und Verträge"], "icon": "euro", "color": "gruen" },
    { "key": "lesen", "path": ["5 Lesen"], "icon": "buch", "color": "tuerkis" },
    { "key": "dev", "path": ["6 Benachrichtigungen", "Dev & Code"], "icon": "code", "color": "blau" },
    { "key": "server", "path": ["6 Benachrichtigungen", "Server & Monitoring"], "icon": "server", "color": "blau" },
    { "key": "konten", "path": ["6 Benachrichtigungen", "Konten & Dienste"], "icon": "schluessel", "color": "blau" },
    { "key": "bestellungen", "path": ["7 Bestellungen & Belege"], "icon": "paket", "color": "braun" },
    { "key": "rechnungen", "path": ["7 Bestellungen & Belege", "Rechnungen"], "icon": "beleg", "color": "braun" },
    { "key": "spamPhishing", "path": ["Spam", "Phishing & Betrug"], "icon": "schild", "color": "grau" },
    { "key": "spamGesund", "path": ["Spam", "Gesundheits-Müll"], "icon": "pille", "color": "grau" },
    { "key": "spamWerbung", "path": ["Spam", "Werbung & Gewinnspiele"], "icon": "megafon", "color": "grau" }
  ]
}
`

// Folders are these folders.
var Folders = func() rules.Folders {
	f, err := rules.ParseFolders([]byte(foldersJSON))
	if err != nil {
		panic(err)
	}
	return f
}()

// FS are the general rules with these folders, FoldersFile alone for a test that writes its own rules.
var (
	FS          fs.FS = overlay{mailtools.Rules}
	FoldersFile       = []byte(foldersJSON)
)

type overlay struct{ fs.FS }

func (o overlay) Open(name string) (fs.File, error) {
	if name == rules.FoldersFile {
		return &file{strings.NewReader(foldersJSON)}, nil
	}
	return o.FS.Open(name)
}

type file struct{ *strings.Reader }

func (f *file) Close() error               { return nil }
func (f *file) Stat() (fs.FileInfo, error) { return f, nil }
func (f *file) Name() string               { return rules.FoldersFile }
func (f *file) Mode() fs.FileMode          { return 0o444 }
func (f *file) ModTime() time.Time         { return time.Time{} }
func (f *file) IsDir() bool                { return false }
func (f *file) Sys() any                   { return nil }

var _ io.ReaderAt = (*file)(nil)
