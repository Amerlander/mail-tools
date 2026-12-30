package rules

import (
	"io/fs"
	"slices"

	"mail-tools/internal/jsonx"
	"mail-tools/internal/lang"
	"mail-tools/internal/versions"
)

// The names of the target folders in the general rules are German, and their English ones stand in the catalog beside all other texts
// (internal/lang/en.json; cmd/texts names what is missing). Whoever sets Mail-Tools up in English gets a folders.json with those instead, and
// "language": "en" in it. Everything else is the same set, because rules, groups and cases name keys.
//
// It is decided once, before anything is sorted (CreateFor, Source.NameFolders). From then on the names are the user's like the rest of the file,
// and another language of the interface changes none of them. The mark stays, for what Mail-Tools names itself later: the folder of
// UnconfirmedKey, which the file need not have, and the supplied rules when a draft begins with them again (ForDraftSupplied).

const languageKey = "language"

// Titles of the versions NameFolders makes
const (
	germanTitle  = "Ordnernamen auf Deutsch"
	englishTitle = "Ordnernamen auf Englisch"
)

// namesOf: the language the target folders of this folders.json got their names in.
func namesOf(raw []byte) lang.Language {
	v, _ := jsonx.Parse(raw)
	if o, _ := v.(*jsonx.Object); lang.Language(o.Str(languageKey)) == lang.English {
		return lang.English
	}
	return lang.German
}

// named gives the folders in raw, a folders.json, the names that general, that of the general rules, has for them in this language. A folder
// with a name of the user's keeps it.
func named(raw, general []byte, to lang.Language) ([]byte, error) {
	if namesOf(raw) == to {
		return raw, nil
	}
	f, err := readFolderFile(raw)
	if err != nil {
		return nil, err
	}
	g, err := readFolderFile(general)
	if err != nil {
		return nil, err
	}
	from := namesOf(raw)
	for _, x := range f.list {
		supplied := g.entry(x.Str("key"))
		if supplied == nil || !slices.Equal(texts(get(x, "path")), said(supplied, "path", from)) {
			continue
		}
		for _, k := range []string{"path", "notJunk", "usual"} {
			if names := said(supplied, k, to); names != nil {
				x.Set(k, values(names))
			}
		}
	}
	out := jsonx.NewObject()
	if about, ok := f.data.Get("about"); ok {
		out.Set("about", about)
	}
	if to != lang.German {
		out.Set(languageKey, string(to))
	}
	for _, k := range f.data.Keys() {
		if k != "about" && k != languageKey {
			out.Set(k, get(f.data, k))
		}
	}
	return Format(out), nil
}

// said: the names a folder of the general rules has under this key, in this language. The German name is a usual one in English too: an account
// may have the folder from another installation.
func said(folder *jsonx.Object, key string, l lang.Language) []string {
	names := texts(get(folder, key))
	if l == lang.German || names == nil {
		return names
	}
	if key == "usual" {
		path := texts(get(folder, "path"))
		if name := path[len(path)-1]; !slices.Contains(names, name) {
			names = append(names, name)
		}
		return names
	}
	for i, n := range names {
		names[i] = lang.In(l, n)
	}
	return names
}

// NameFolders gives the target folders their names in this language, and the rule folder its instructions, as long as the rules are as they
// came with Mail-Tools. Only for an installation that has not sorted anything yet: no folder on a mail server is renamed.
func (s Source) NameFolders(l lang.Language) error {
	return s.edit(func(s Source) error {
		if s.folder == nil || s.err != nil {
			return nil // CreateFor takes the language then, or nothing is sorted before the folder can be read again
		}
		repo, err := versions.Open(s.folder.dir)
		if err != nil {
			return err
		}
		log, err := repo.Log(s.version, historyMax)
		if err != nil {
			return err
		}
		if slices.ContainsFunc(log, func(v versions.Version) bool {
			return v.Title != firstTitle && v.Title != germanTitle && v.Title != englishTitle
		}) {
			return nil
		}
		general, err := fs.ReadFile(s.folder.general, FoldersFile)
		if err != nil {
			return err
		}
		title := germanTitle
		if l == lang.English {
			title = englishTitle
		}
		beside, err := s.folder.instructionsTo(l)
		if err != nil {
			return err
		}
		return s.folder.change(s, map[string]fileEdit{FoldersFile: func(raw []byte) ([]byte, error) { return named(raw, general, l) }}, beside, title)
	})
}
