package rules

import (
	"errors"
	"slices"
	"strings"

	"mail-tools/internal/lang"
	"mail-tools/internal/versions"
)

// An own rule together with the target folder it needs (OwnRule.New): both come with one change and one version, or neither does. Taking
// the change back removes both again, unless another rule needs the folder by then.

// ErrFolderThere: a folder of this name, or with its key, has come meanwhile.
var ErrFolderThere = lang.Error("Einen Ordner mit diesem Namen gibt es inzwischen schon.")

// ErrFolderUsed: the folder cannot go, a rule sorts into it or applies in it.
var ErrFolderUsed = lang.Error("Eine Regel nutzt den Ordner noch.")

// planNew: the change that makes this folder, with the key, the name and the colour it gets, and the rules with it.
func (s Source) planNew(e FolderEdit) (FolderEdit, PlannedFolder, error) {
	e.Do, e.To = NewFolder, ""
	p, err := s.PlanFolder(e)
	if err != nil {
		return e, p, err
	}
	folders, err := p.Rules.Folders()
	if err != nil {
		return e, p, err
	}
	f, _ := folders.Get(p.Key)
	e.Key, e.Name, e.Color = p.Key, f.Name(), f.Color // as its neighbours under the same top folder have it
	return e, p, nil
}

// remakes is planNew for a folder that was planned before: it has to become just that one.
func (s Source) remakes(e FolderEdit) (PlannedFolder, error) {
	folders, err := s.Folders()
	if err != nil {
		return PlannedFolder{}, err
	}
	if _, ok := folders.Get(e.Key); ok || slices.ContainsFunc(folders, func(f Folder) bool { return strings.EqualFold(f.Name(), e.Name) }) {
		return PlannedFolder{}, ErrFolderThere
	}
	now, p, err := s.planNew(e)
	if err == nil && now.Key != e.Key {
		err = ErrFolderThere
	}
	return p, err
}

// WithFolder: the rules with the folder this change makes, to look at its rule before it is carried out.
func (s Source) WithFolder(c OwnChange) (Source, error) {
	if c.Folder == nil || c.Folder.Do != NewFolder {
		return s, nil
	}
	p, err := s.remakes(*c.Folder)
	return p.Rules, err
}

// MadeFolders gives a look at the folders that came with a rule, as things are now: whether one is still as it was made, and whether a rule
// needs it, so sorts into it or applies in it. except: the ID of an own rule that does not count.
func (s Source) MadeFolders() (func(e FolderEdit, except string) (there, used bool), error) {
	list, _, err := s.ListFolders()
	if err != nil {
		return nil, err
	}
	every, err := s.Every()
	if err != nil {
		return nil, err
	}
	return func(e FolderEdit, except string) (there, used bool) {
		i := slices.IndexFunc(list, func(f ListedFolder) bool { return slices.Contains(f.Keys, e.Key) })
		if i < 0 {
			return false, false
		}
		f := list[i]
		return f.Name() == e.Name && f.Icon == e.Icon && f.Color == e.Color && slices.Equal(f.Groups, groupOf(e)),
			slices.ContainsFunc(every, func(r *Rule) bool { return !(r.Own && r.ID == except) && f.usedBy(r) })
	}, nil
}

func groupOf(e FolderEdit) []string {
	if e.Group == "" {
		return nil
	}
	return []string{e.Group}
}

func (p Place) usedBy(r *Rule) bool {
	at := PlaceKey(strings.Join(p.Path, "/"))
	return slices.Contains(p.Keys, r.Folder) || slices.ContainsFunc(r.Sources, func(name string) bool { return PlaceKey(name) == at })
}

// planUnused: what deleting a folder does that no rule needs.
func (s Source) planUnused(key string) (PlannedFolder, error) {
	p, err := s.PlanFolder(FolderEdit{Do: DeleteFolder, Key: key})
	if err != nil {
		return p, err
	}
	every, err := s.Every()
	if err != nil {
		return p, err
	}
	folders, err := s.Folders()
	if err != nil {
		return p, err
	}
	for _, x := range folders.Places() {
		if slices.Contains(x.Keys, key) && slices.ContainsFunc(every, x.usedBy) {
			return p, ErrFolderUsed
		}
	}
	if p.Cases != nil { // a case expects a mail there
		return p, ErrFolderUsed
	}
	return p, nil
}

// DropFolder deletes a target folder that no rule needs.
func (s Source) DropFolder(key string) error {
	return s.edit(func(s Source) error {
		p, err := s.planUnused(key)
		if err != nil {
			return err
		}
		return s.carryOut(&p.Planned, "")
	})
}

// applyBoth carries out a change that has a folder with it.
func (s Source) applyBoth(c OwnChange) error {
	rule := func(s Source) fileEdit {
		return func(raw []byte) ([]byte, error) {
			data, err := s.with(OwnFileName, raw).withChange(c)
			if err != nil {
				return nil, err
			}
			return Format(data), nil
		}
	}
	var p PlannedFolder
	var err error
	title := s.changeTitle(c)
	if c.Folder.Do == NewFolder { // first the folder, then the rule that names it
		if p, err = s.remakes(*c.Folder); err != nil {
			return err
		}
		title = p.Rules.changeTitle(c)
		p.edits[OwnFileName] = rule(p.Rules)
	} else { // the other way round
		without, _, err := s.after(map[string]fileEdit{OwnFileName: rule(s)})
		if err != nil {
			return err
		}
		if p, err = without.planUnused(c.Folder.Key); err != nil {
			return err
		}
		p.edits[OwnFileName] = rule(s)
	}
	if _, _, err := s.after(p.edits); err != nil {
		return err // for what is in the files, no failure to write them
	}
	err = s.commit(p.edits, title+" · "+p.Title)
	if err == nil || errors.Is(err, versions.ErrMoved) || errors.Is(err, versions.ErrBusy) {
		return err
	}
	return lang.Errorf("Die Änderung wurde nicht gespeichert: %w", err)
}
