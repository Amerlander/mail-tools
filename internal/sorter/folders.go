package sorter

import (
	"cmp"
	"slices"
	"strings"
	"unicode"

	"mail-tools/internal/jsonx"
	"mail-tools/internal/lang"
	"mail-tools/internal/rules"
	"mail-tools/internal/search"
)

// FolderInfo ist ein Ordner auf dem Server.
type FolderInfo struct {
	Path       string `json:"path"`
	Delimiter  string `json:"delimiter"`
	SpecialUse string `json:"specialUse,omitempty"`
	NoMails    bool   `json:"-"` // only a level above other folders, as which many servers keep a deleted one in the list
}

// Resolved: logische Ordner-Schluessel auf echte Pfade. Missing: Schluessel ohne Ordner auf dem Server, mit dem
// Pfad, unter dem er angelegt wuerde. Gone: keys whose folder the owner chose and that is not there any more, with its path;
// nothing may be sorted there until another one is chosen.
type Resolved struct {
	Resolved  map[string]string
	Missing   map[string]string
	Gone      map[string]string
	Delimiter string
}

// GoneTargetError: the folder chosen for a target does not exist any more (Resolved.Gone).
type GoneTargetError struct{ Path string }

func (e *GoneTargetError) Error() string {
	return lang.T("Der Ordner „%s“, den du dafür gewählt hast, ist nicht mehr da. Unter „Postfächer“ einen anderen wählen.", e.Path)
}

// RefusedFolderError: the mail server does not create these folders, for the reason it gave for the first one.
type RefusedFolderError struct {
	Paths  []string
	Reason string
}

func (e *RefusedFolderError) Error() string {
	which := lang.T("den Ordner")
	if len(e.Paths) > 1 {
		which = lang.T("diese Ordner")
	}
	return lang.T("Der Mailserver legt %s „%s“ nicht an, seine Antwort: „%s“. Die Mails dafür bleiben, wo sie sind. Den Ordner im Mailprogramm anlegen oder unter „Postfächer“ einen anderen wählen.",
		which, strings.Join(e.Paths, "“, „"), e.Reason)
}

// norm wie in packages/sorter/src/imap.js: klein, & = und, nur Buchstaben, Ziffern, Umlaute.
func norm(s string) string {
	s = strings.ReplaceAll(strings.ToLower(s), "&", "und")
	return strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || strings.ContainsRune("äöüß", r) {
			return r
		}
		return -1
	}, s)
}

// Namespace: what separates the levels of a folder path on this server, and the prefix new folders need. If the folders
// of the user lie below "INBOX.", new ones have to be created there too.
func Namespace(list []FolderInfo) (delimiter, prefix string) {
	delimiter = "/"
	for _, f := range list {
		if f.Delimiter != "" {
			delimiter = f.Delimiter
			break
		}
	}
	for _, f := range list {
		if strings.HasPrefix(f.Path, "INBOX"+delimiter) {
			return delimiter, "INBOX" + delimiter
		}
	}
	return delimiter, ""
}

// Layout: how a mail server writes the folder paths of an account.
type Layout struct {
	Delimiter  string `json:"delimiter"`            // "": not known, taken for "/"
	BelowInbox bool   `json:"belowInbox,omitempty"` // all folders lie below the inbox („INBOX.“ as a namespace), so that level says nothing
}

// LayoutOf the folders of an account. A real subfolder of the inbox has others beside the inbox, and keeps that level.
func LayoutOf(list []FolderInfo) Layout {
	var l Layout
	l.Delimiter, _ = Namespace(list)
	for _, f := range list {
		if strings.EqualFold(f.Path, inbox) {
			continue
		}
		first, _, below := strings.Cut(f.Path, l.Delimiter)
		if l.BelowInbox = below && strings.EqualFold(first, inbox); !l.BelowInbox {
			break
		}
	}
	return l
}

// Levels of a folder path on this server, without the one that says nothing.
func (l Layout) Levels(path string) []string {
	levels := strings.Split(path, cmp.Or(l.Delimiter, "/"))
	if l.BelowInbox && len(levels) > 1 && strings.EqualFold(levels[0], inbox) {
		levels = levels[1:]
	}
	return levels
}

// newPath: where a folder with this path is created. A deleted one that the server still lists comes back where it was, however it
// was spelled: the folders below it are there.
func newPath(list []FolderInfo, path []string) string {
	if _, deleted := matching(list, path); len(deleted) > 0 {
		return deleted[0]
	}
	delimiter, prefix := Namespace(list)
	return prefix + strings.Join(path, delimiter)
}

// matching: the folders of the list with this path, compared by norm. Those that hold no mails (FolderInfo.NoMails) do not count
// as there, they are in deleted.
func matching(list []FolderInfo, path []string) (found, deleted []string) {
	wanted := make([]string, len(path))
	for i, s := range path {
		wanted[i] = norm(s)
	}
	for _, f := range list {
		delim := f.Delimiter
		if delim == "" {
			delim = "/"
		}
		parts := strings.Split(f.Path, delim)
		for i := range parts {
			parts[i] = norm(parts[i])
		}
		// optionales INBOX-Praefix (Courier/Dovecot-Namespace) ignorieren
		if parts[0] == "inbox" && wanted[0] != "inbox" {
			parts = parts[1:]
		}
		switch {
		case !slices.Equal(parts, wanted):
		case f.NoMails:
			deleted = append(deleted, f.Path)
		default:
			found = append(found, f.Path)
		}
	}
	return found, deleted
}

// ResolveFolders loest die Zielordner targets auf echte Pfade auf, wie resolveFolders in packages/sorter/src/imap.js.
// Bricht bei mehrdeutigen Ordnern ab, damit nie in den falschen Ordner verschoben wird. conf.FolderPaths, the folders chosen for the
// account, come before the names of the rules.
func ResolveFolders(list []FolderInfo, targets rules.Folders, conf Conf) (Resolved, error) {
	r := Resolved{Resolved: map[string]string{}, Missing: map[string]string{}, Gone: map[string]string{}}
	r.Delimiter, _ = Namespace(list)
	for _, folder := range targets {
		if o := conf.FolderPaths.Str(folder.Key); o != "" {
			switch {
			case hasFolder(list, o):
				r.Resolved[folder.Key] = o
			case slices.Contains(conf.NewFolders, o):
				r.Missing[folder.Key] = o
			default:
				r.Gone[folder.Key] = o
			}
			continue
		}
		path, candidates := byName(list, folder)
		switch len(candidates) {
		case 0:
			r.Missing[folder.Key] = newPath(list, path)
		case 1:
			r.Resolved[folder.Key] = candidates[0]
		default:
			q := make([]string, len(candidates))
			for i, c := range candidates {
				q[i] = jsonx.Quote(c)
			}
			return r, lang.Errorf("Den Ordner „%s“ gibt es mehrfach: %s. Unter „Postfächer“ festlegen, welcher gemeint ist.",
				strings.Join(path, " / "), strings.Join(q, ", "))
		}
	}
	return r, nil
}

// resolveOne: ResolveFolders for a single target. create: the folder is not there yet.
func resolveOne(list []FolderInfo, target rules.Folder, conf Conf) (dest string, create bool, delimiter string, err error) {
	r, err := ResolveFolders(list, rules.Folders{target}, conf)
	if err != nil {
		return "", false, "", err
	}
	if gone := r.Gone[target.Key]; gone != "" {
		return "", false, "", &GoneTargetError{gone}
	}
	if dest = r.Resolved[target.Key]; dest == "" {
		return r.Missing[target.Key], true, r.Delimiter, nil
	}
	return dest, false, r.Delimiter, nil
}

// byName: the path the rules give the target on this account (Folder.NotJunk where Path is the provider's own spam folder), and
// the folders that have it.
func byName(list []FolderInfo, target rules.Folder) (path []string, found []string) {
	found, deleted := matching(list, target.Path)
	if target.NotJunk != nil && slices.ContainsFunc(list, func(f FolderInfo) bool {
		return strings.EqualFold(f.SpecialUse, `\Junk`) && (slices.Contains(found, f.Path) || slices.Contains(deleted, f.Path))
	}) {
		found, _ = matching(list, target.NotJunk)
		return target.NotJunk, found
	}
	return target.Path, found
}

// Default: where the target goes on this account without a choice. ok: the folder is there already, and there is only one.
func Default(list []FolderInfo, target rules.Folder) (path string, ok bool) {
	names, found := byName(list, target)
	if len(found) > 0 {
		return found[0], len(found) == 1
	}
	return newPath(list, names), false
}

// levels of a path without the namespace: „INBOX.Firma.Rechnungen“ -> Firma, Rechnungen
func (f FolderInfo) levels() []string {
	delim := f.Delimiter
	if delim == "" {
		delim = "/"
	}
	parts := strings.Split(f.Path, delim)
	if len(parts) > 1 && strings.EqualFold(parts[0], "INBOX") {
		parts = parts[1:]
	}
	return parts
}

// Keys of search.CanonSegment: folders with a purpose of their own, by the names the mail programs give them
var ownPurpose = []string{"posteingang", "gesendet", "entwuerfe", "papierkorb", "spam", "archiv"}

// purpose: which of ownPurpose the folder or one above it is; "" for an ordinary folder. Not every server marks them (SpecialUse),
// so the name counts too.
func purpose(list []FolderInfo, f FolderInfo) string {
	marked := map[string]string{`\sent`: "gesendet", `\drafts`: "entwuerfe", `\trash`: "papierkorb", `\junk`: "spam", `\archive`: "archiv", `\all`: "archiv", `\flagged`: "archiv"}
	for _, x := range list { // the folder itself and those above it
		if x.SpecialUse != "" && (x.Path == f.Path || strings.HasPrefix(f.Path, x.Path+x.Delimiter) && x.Delimiter != "") {
			return marked[strings.ToLower(x.SpecialUse)]
		}
	}
	for _, s := range f.levels() {
		if k := search.CanonSegment(s).Key; slices.Contains(ownPurpose, k) {
			return k
		}
		switch {
		case search.IsSpamFolder(s):
			return "spam"
		case search.IsTrashFolder(s):
			return "papierkorb"
		}
	}
	return ""
}

// Choosable: the folders the owner can sort into. Not the inbox, and nothing that mail programs and providers fill or empty
// themselves: sent, drafts, trash, and the spam folder of the provider.
func Choosable(list []FolderInfo) []FolderInfo {
	var out []FolderInfo
	for _, f := range list {
		p := purpose(list, f)
		if f.NoMails || p == "posteingang" || p == "gesendet" || p == "entwuerfe" || p == "papierkorb" ||
			strings.EqualFold(f.SpecialUse, `\Junk`) || strings.EqualFold(f.SpecialUse, `\All`) || strings.EqualFold(f.SpecialUse, `\Flagged`) {
			continue
		}
		out = append(out, f)
	}
	return out
}

// Choice is a folder for a target on one account: one that is there, or a new one.
type Choice struct {
	Key  string
	Path string
	New  bool
}

// Fitting: the one folder of the account that looks as if it were for this target, by its last level (Folder.Usual); "" for none
// and also for several, because then nobody can tell. Folders with a purpose of their own never fit, nor what lies below them.
func Fitting(list []FolderInfo, usual []string) string {
	fit := ""
	for _, f := range list {
		l := f.levels()
		if f.NoMails || purpose(list, f) != "" || !slices.ContainsFunc(usual, func(u string) bool { return norm(u) == norm(l[len(l)-1]) }) {
			continue
		}
		if fit != "" {
			return ""
		}
		fit = f.Path
	}
	return fit
}

// Similar: the one folder of the account whose name says nearly the same as that of the target: one of its usual names, the same word with a letter
// more or less, or one name begins or ends like the other („Töpferhof“ and „Töpferhof Lindenau“). "" for none and for several, as with Fitting.
func Similar(list []FolderInfo, target rules.Place) string {
	if fit := Fitting(list, append(slices.Clip(target.Usual), target.Path[len(target.Path)-1])); fit != "" {
		return fit
	}
	name, found := norm(target.Path[len(target.Path)-1]), ""
	for _, f := range list {
		l := f.levels()
		if f.NoMails || purpose(list, f) != "" || !similar(norm(l[len(l)-1]), name) {
			continue
		}
		if found != "" {
			return ""
		}
		found = f.Path
	}
	return found
}

// similar compares names after norm. Short ones have to be the same, or every other word would be like them.
func similar(a, b string) bool {
	if len(a) > len(b) {
		a, b = b, a
	}
	if len([]rune(a)) < 5 {
		return a == b
	}
	return strings.HasPrefix(b, a) || strings.HasSuffix(b, a) || search.EditDistance(a, b, 1) <= 1
}

// Suggest: the folders of a new account for targets that have none chosen yet, only where they differ from what the names of the
// rules give. Those are folders that fit; a new folder below another target moves along with that one („Bestellungen / Rechnungen“
// where the rules say „Bestellungen und Belege / Rechnungen“); and the folder used instead of the provider's own „Spam“, so that
// the backup, which does not know whose folder it is, sorts there too.
func Suggest(list []FolderInfo, targets rules.Folders, conf Conf) []Choice {
	delimiter, _ := Namespace(list)
	var out []Choice
	places := targets.Places()
	at := map[string]string{} // path in the rules -> the folder instead
	for _, p := range places {
		if o := conf.FolderPaths.Str(p.Keys[0]); o != "" {
			at[strings.Join(p.Path, "/")] = o
		}
	}
	suggest := func(p rules.Place, path string, neu bool) {
		at[strings.Join(p.Path, "/")] = path
		for _, key := range p.Keys {
			if conf.FolderPaths.Str(key) == "" {
				out = append(out, Choice{key, path, neu})
			}
		}
	}
	var open []rules.Place
	for _, p := range places {
		if at[strings.Join(p.Path, "/")] != "" {
			continue
		}
		names, found := byName(list, p.Folder)
		switch fit := Fitting(list, p.Usual); {
		case len(found) > 1, len(found) == 1 && !slices.Equal(names, p.Path):
			suggest(p, found[0], false)
		case len(found) == 1:
		case fit != "":
			suggest(p, fit, false)
		case !slices.Equal(names, p.Path):
			path, _ := Default(list, p.Folder)
			suggest(p, path, true)
		default:
			open = append(open, p)
		}
	}
	for _, p := range open {
		if n := len(p.Path); n > 1 {
			if above := at[strings.Join(p.Path[:n-1], "/")]; above != "" {
				suggest(p, above+delimiter+p.Path[n-1], true)
			}
		}
	}
	return out
}

// ErrFolderName: a name no folder can get. The message is for the owner.
type ErrFolderName struct{ Msg string }

func (e *ErrFolderName) Error() string { return e.Msg }

// NewFolder: the path of a folder with this name, its levels separated by "/". One that is there already is no new one.
func NewFolder(list []FolderInfo, name string) (path string, neu bool, err error) {
	fail := func(format string, args ...any) (string, bool, error) {
		return "", false, &ErrFolderName{lang.T(format, args...)}
	}
	delimiter, _ := Namespace(list)
	var levels []string
	for _, s := range strings.Split(name, "/") {
		s = strings.TrimSpace(s)
		switch {
		case s == "":
			return fail("Bitte einen Namen für den Ordner eingeben. Ein „/“ trennt die Ebenen, zum Beispiel „Belege / 2026“.")
		case len([]rune(s)) > 60:
			return fail("Der Name ist zu lang, höchstens 60 Zeichen je Ebene.")
		case strings.ContainsAny(s, `\<>:"|?*%`) || strings.ContainsFunc(s, unicode.IsControl):
			return fail(`Diese Zeichen gehen in einem Ordnernamen nicht: \ < > : " | ? * %%`)
		case strings.Contains(s, delimiter):
			return fail("Auf diesem Mailserver geht „%s“ in einem Ordnernamen nicht, weil es dort die Ebenen trennt.", delimiter)
		case strings.HasSuffix(s, "."):
			return fail("Ein Ordnername darf nicht mit einem Punkt enden.")
		}
		levels = append(levels, s)
	}
	f := FolderInfo{Path: newPath(list, levels), Delimiter: delimiter}
	if found, _ := matching(list, levels); len(found) > 0 {
		if !slices.ContainsFunc(Choosable(list), func(c FolderInfo) bool { return c.Path == found[0] }) {
			return fail("In „%s“ kann Mail-Tools nicht sortieren, der Ordner hat schon eine eigene Aufgabe.", strings.Join(levels, " / "))
		}
		return found[0], false, nil
	}
	if p := purpose(list, f); p != "" && p != "archiv" && p != "spam" {
		return fail("„%s“ klingt nach einem Ordner, den das Mailprogramm selbst füllt oder leert. Bitte einen anderen Namen nehmen.", strings.Join(levels, " / "))
	}
	return f.Path, true, nil
}
