package rules

import (
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"slices"
	"strings"

	"mail-tools/internal/jsonx"
	"mail-tools/internal/lang"
)

// The target folders are data and come with the rules (folders.json in the rule folder), because the names are a matter of
// taste: the general rules sort all notifications into one folder, another set into five. A rule names a key, and several
// keys may lead to one folder.
//
//	{ "folders": [{ "key": "dev", "path": ["Benachrichtigungen"], "icon": "glocke", "color": "blau" }, …] }
//
// An account can have a folder of its own for a key: "folderPaths": { "<key>": "<exact IMAP path>" } in accounts.json, chosen in
// the interface (sorter.ResolveFolders).

// FoldersFile lies in the rule folder, next to common/.
const FoldersFile = "folders.json"

// SpamKey is the folder „Als Spam markieren“ and the page for newsletters sort into; every set of rules has it.
const SpamKey = "spamWerbung"

// UnconfirmedKey is the folder for mails of new senders whose origin nothing confirms (sorter/unconfirmed.go). A set of rules
// need not have it: ParseFolders adds unconfirmedFolder then, named in the language of the set (foldernames.go).
const UnconfirmedKey = "unbestaetigt"

var unconfirmedFolder = Folder{Key: UnconfirmedKey, Path: []string{"Unbestätigt"}, Icon: "schild", Color: "gelb"}

// Folder ist ein logischer Ordner-Schluessel mit seinem Pfad (Namen pro Ebene, wie im Mailprogramm sichtbar).
//
// Icon and Color are how the interface shows the folder, on every page and for every account the same. Icon is a name in
// packages/ui/public/symbole.js, Color one of the colours „--f-<color>“ in style.css. There are more folders than colours
// one can tell apart, so subfolders share the colour of their top folder. Neither is part of JS, so changing them leaves
// the fingerprint of the rules alone.
type Folder struct {
	Key   string
	Path  []string
	Icon  string
	Color string

	// NotJunk is the path to use on an account where Path is the mail provider's own spam folder (\Junk): many providers empty
	// that after some weeks, and Mail-Tools never deletes. Nil: Path is used there too.
	NotJunk []string

	// Usual are the names people give a folder of this kind („Newsletter“, „Invoices“). A new account is offered the one it has
	// already instead of a new folder (sorter.Suggest). Not part of JS either.
	Usual []string
}

// Name is how the interface names the folder: „Spam / Phishing & Betrug“.
func (f Folder) Name() string { return strings.Join(f.Path, " / ") }

// Folders are the target folders of a set of rules, in the order of the file.
type Folders []Folder

// Get finds the folder of a key.
func (f Folders) Get(key string) (Folder, bool) {
	i := slices.IndexFunc(f, func(x Folder) bool { return x.Key == key })
	if i < 0 {
		return Folder{}, false
	}
	return f[i], true
}

// Unconfirmed is the folder with UnconfirmedKey.
func (f Folders) Unconfirmed() Folder {
	if x, ok := f.Get(UnconfirmedKey); ok {
		return x
	}
	return unconfirmedFolder
}

// Place is a folder with all the keys that lead to it.
type Place struct {
	Folder
	Keys []string
}

// Places: every folder once, where its first key stands, with the usual names of all its keys.
func (f Folders) Places() []Place {
	var out []Place
	for _, x := range f {
		if i := slices.IndexFunc(out, func(p Place) bool { return slices.Equal(p.Path, x.Path) }); i >= 0 {
			out[i].Keys = append(out[i].Keys, x.Key)
			out[i].Usual = append(slices.Clip(out[i].Usual), x.Usual...)
			continue
		}
		out = append(out, Place{x, []string{x.Key}})
	}
	return out
}

// InboxKey stands where otherwise the key of a target folder does, in an own rule (own.go) and for a mail the owner moves
// back: the mail stays in the inbox. It is no key of Folders, because nothing is ever sorted there.
const InboxKey = "posteingang"

const inboxName = "Posteingang"

var folderKey = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9]*$`)

// ParseFolders reads folders.json. Like in the rule files, anything it does not know is an error.
func ParseFolders(raw []byte) (Folders, error) {
	f, _, err := parseFolders(raw)
	return f, err
}

// parseFolders: with the groups of the rules (groups.go), which stand in the same file; nil without any.
func parseFolders(raw []byte) (Folders, []Group, error) {
	fail := func(format string, args ...any) (Folders, []Group, error) {
		return nil, nil, fmt.Errorf(FoldersFile+": "+lang.Word(format), args...)
	}
	data, err := jsonx.Parse(raw)
	if err != nil {
		return fail("kein gueltiges JSON (%v)", err)
	}
	o, ok := data.(*jsonx.Object)
	if !ok || o == nil {
		return fail(`erwartet ein Objekt { "folders": [...] }`)
	}
	for _, k := range o.Keys() {
		if k != "about" && k != languageKey && k != "folders" && k != "groups" {
			return fail("unbekannter Schluessel \"%s\" (erlaubt: about, language, folders, groups)", k)
		}
	}
	if v, has := o.Get(languageKey); has && !lang.Valid(lang.Language(o.Str(languageKey))) {
		return fail(`"language" ist "de" oder "en", nicht %s`, flat(v))
	}
	list, ok := get(o, "folders").([]any)
	if !ok || len(list) == 0 {
		return fail(`"folders" fehlt oder ist keine nicht leere Liste`)
	}
	var out Folders
	for i, x := range list {
		e, ok := x.(*jsonx.Object)
		if !ok || e == nil {
			return fail("Ordner Nr. %d muss ein Objekt sein", i+1)
		}
		f := Folder{Key: e.Str("key"), Icon: e.Str("icon"), Color: e.Str("color")}
		at := lang.T("Ordner Nr. %d", i+1)
		if f.Key != "" {
			at = lang.T("Ordner \"%s\"", f.Key)
		}
		for _, k := range e.Keys() {
			if !contains([]string{"key", "path", "notJunk", "usual", "icon", "color"}, k) {
				return fail("%s: unbekannter Schluessel \"%s\" (erlaubt: key, path, notJunk, usual, icon, color)", at, k)
			}
		}
		if !folderKey.MatchString(f.Key) || f.Key == InboxKey {
			return fail("%s: \"key\" aus Buchstaben und Ziffern, nicht \"%s\"", at, InboxKey)
		}
		if f.Icon == "" || f.Color == "" {
			return fail(`%s: "icon" und "color" fehlen`, at)
		}
		for key, into := range map[string]*[]string{"path": &f.Path, "notJunk": &f.NotJunk} {
			path, _ := get(e, key).([]any)
			for _, p := range path {
				s, _ := p.(string)
				if s == "" || s != strings.TrimSpace(s) || strings.ContainsAny(s, "/\\") {
					return fail(`%s: "%s" ist die Liste der Ordnernamen, je Ebene einer, ohne / und \`, at, key)
				}
				*into = append(*into, s)
			}
			if _, has := e.Get(key); *into == nil && (has || key == "path") {
				return fail(`%s: "%s" fehlt`, at, key)
			}
		}
		if v, has := e.Get("usual"); has {
			names, _ := v.([]any)
			for _, n := range names {
				s, _ := n.(string)
				if strings.TrimSpace(s) == "" {
					names = nil
					break
				}
				f.Usual = append(f.Usual, s)
			}
			if len(names) == 0 {
				return fail(`%s: "usual" ist die Liste ueblicher Namen fuer diesen Ordner`, at)
			}
		}
		if _, ok := out.Get(f.Key); ok {
			return fail("%s gibt es doppelt", at)
		}
		for _, x := range out {
			if slices.Equal(x.Path, f.Path) && (x.Icon != f.Icon || x.Color != f.Color) {
				return fail("%s und \"%s\" sind derselbe Ordner, brauchen also auch dasselbe Symbol und dieselbe Farbe", at, x.Key)
			}
		}
		out = append(out, f)
	}
	if _, ok := out.Get(SpamKey); !ok {
		return fail("Ordner \"%s\" fehlt, das Programm braucht ihn", SpamKey)
	}
	var groups []Group
	if v, ok := o.Get("groups"); ok {
		if groups, err = parseGroups(v, out); err != nil {
			return fail("%v", err)
		}
	}
	if _, ok := out.Get(UnconfirmedKey); !ok {
		f := unconfirmedFolder
		f.Path = []string{lang.In(lang.Language(o.Str(languageKey)), f.Path[0])}
		out = append(out, f)
	}
	return out, groups, nil
}

// readFolders reads the folders and groups of a rule folder.
func readFolders(fsys fs.FS) (Folders, []Group, error) {
	raw, err := fs.ReadFile(fsys, FoldersFile)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, lang.Errorf("%s mit den Zielordnern fehlt", FoldersFile)
	}
	if err != nil {
		return nil, nil, err
	}
	return parseFolders(raw)
}

// foldersJSHead ist der Kopf der frueheren folders.js.
const foldersJSHead = "// Logische Ordner-Schluessel -> Pfad (Namen pro Ebene, wie in Mailbird sichtbar).\n" +
	"// Regeln verweisen NUR auf die Schluessel. Pfade koennen pro Konto in accounts.json\n" +
	"// unter \"folderPaths\": { \"<key>\": \"<exakter IMAP-Pfad>\" } ueberschrieben werden\n" +
	"// (siehe `npm run folders` fuer die echten IMAP-Pfade).\n" +
	"export const FOLDERS = {\n"

// JS sind die Ordner als Text der frueheren folders.js, Byte fuer Byte wie im Git (Zeilenenden LF). Der
// Fingerabdruck der Regeln beim Nachsortieren schliesst ihn ein: So bleibt er fuer die mit Node gemachten Laeufe
// gleich und aendert sich, sobald sich ein Ordner aendert. The folder that ParseFolders adds is left out: no rule leads there.
func (f Folders) JS() []byte {
	var b strings.Builder
	b.WriteString(foldersJSHead)
	for _, x := range f {
		if x.Key == UnconfirmedKey {
			continue
		}
		b.WriteString("  " + x.Key + ": [")
		for i, p := range x.Path {
			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteString("'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(p) + "'")
		}
		b.WriteString("],\n")
	}
	b.WriteString("}\n")
	return []byte(b.String())
}
