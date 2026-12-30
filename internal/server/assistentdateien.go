package server

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"regexp"
	"strings"
)

// --- The files of the draft as tools, for a program that has none of its own (Codex, assistant.Program.OwnFiles). Its folder is the draft and nothing
// else: a path that leads out of it, also by way of a link, is refused by os.Root.

const (
	dateiZeilen  = 400       // of a file in one answer
	dateiZeichen = 40_000    // of an answer
	dateiMax     = 400 << 10 // bytes written at once
	dateiTreffer = 60        // lines found
)

// dateiTools: their names. auftragFuer tells them to the program.
var dateiTools = []string{"list_files", "read_file", "write_file", "edit_file", "search_files"}

func dateiWerkzeuge(a laufSitzung) {
	gibLauf(a, "list_files", "The files of the draft, with their size in bytes.", toolDateien)
	gibLauf(a, "read_file", "Reads a file of the draft, a part of a long one.", toolDateiLesen)
	gibLauf(a, "write_file", "Writes a whole .json file of the draft, a new one or over one that is there.", toolDateiSchreiben)
	gibLauf(a, "edit_file", "Replaces a text in a .json file of the draft. The text has to be there exactly once, so take in enough around it.", toolDateiAendern)
	gibLauf(a, "search_files", "Looks for a regular expression in the files of the draft, line by line.", toolDateiSuchen)
}

// dateien opens the folder of the draft.
func (c *laufAufruf) dateien(tool string) (*os.Root, error) {
	d, err := c.entwurf()
	if err != nil {
		return nil, err
	}
	c.l.schritt(dateiSchritt(tool))
	return os.OpenRoot(d.Dir)
}

// dateiPfad: as fs.FS wants it. The program may write it like Windows does, or with ./ in front.
func dateiPfad(name string) (string, error) {
	p := path.Clean(strings.ReplaceAll(strings.TrimSpace(name), `\`, "/"))
	if name == "" || !fs.ValidPath(p) || strings.Contains(p, ":") {
		return "", fmt.Errorf("%q is no file of the draft. Paths are like common/85-topic.json.", name)
	}
	return p, nil
}

func jedeDatei(root *os.Root, fn func(name string, d fs.DirEntry) error) error {
	return fs.WalkDir(root.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		return fn(name, d)
	})
}

func toolDateien(_ context.Context, c *laufAufruf, _ struct{}) (string, error) {
	root, err := c.dateien("Glob")
	if err != nil {
		return "", err
	}
	defer root.Close()
	var b strings.Builder
	err = jedeDatei(root, func(name string, d fs.DirEntry) error {
		info, err := d.Info()
		if err == nil {
			fmt.Fprintf(&b, "%s · %d\n", name, info.Size())
		}
		return err
	})
	return b.String(), err
}

type dateiLesenIn struct {
	Path string `json:"path" jsonschema:"such as folders.json or common/85-topic.json"`
	From int    `json:"from,omitempty" jsonschema:"first line, beginning with 1"`
}

func toolDateiLesen(_ context.Context, c *laufAufruf, in dateiLesenIn) (string, error) {
	name, err := dateiPfad(in.Path)
	if err != nil {
		return "", err
	}
	root, err := c.dateien("Read")
	if err != nil {
		return "", err
	}
	defer root.Close()
	b, err := root.ReadFile(name)
	if err != nil {
		return "", dateiFehler(name, err)
	}
	lines := strings.SplitAfter(string(b), "\n")
	from := max(in.From, 1) - 1
	if from >= len(lines) {
		return "", fmt.Errorf("%s has %d lines.", name, len(lines))
	}
	var out strings.Builder
	to := from
	for to < len(lines) && to-from < dateiZeilen && out.Len()+len(lines[to]) <= dateiZeichen {
		out.WriteString(lines[to])
		to++
	}
	if to == from {
		return "", fmt.Errorf("Line %d of %s is too long to be read.", from+1, name)
	}
	if to < len(lines) {
		fmt.Fprintf(&out, "\n(lines %d to %d of %d; go on with from: %d)", from+1, to, len(lines), to+1)
	}
	return out.String(), nil
}

type dateiSchreibenIn struct {
	Path string `json:"path" jsonschema:"such as common/85-topic.json"`
	Text string `json:"text" jsonschema:"the whole file"`
}

func toolDateiSchreiben(_ context.Context, c *laufAufruf, in dateiSchreibenIn) (string, error) {
	return c.dateiAendern(in.Path, func(string, bool) (string, error) { return in.Text, nil })
}

type dateiAendernIn struct {
	Path string `json:"path"`
	Old  string `json:"old" jsonschema:"the text that is there now"`
	New  string `json:"new" jsonschema:"the text that is to stand there instead"`
}

func toolDateiAendern(_ context.Context, c *laufAufruf, in dateiAendernIn) (string, error) {
	return c.dateiAendern(in.Path, func(text string, da bool) (string, error) {
		switch n := strings.Count(text, in.Old); {
		case !da:
			return "", errors.New("There is no such file (list_files).")
		case in.Old == "" || n == 0:
			return "", errors.New("This text is not in the file. Read it again.")
		case n > 1:
			return "", fmt.Errorf("This text is there %d times. Take in more around it.", n)
		}
		return strings.Replace(text, in.Old, in.New, 1), nil
	})
}

// dateiAendern: neu makes the new text out of the one that is there.
func (c *laufAufruf) dateiAendern(pfad string, neu func(text string, da bool) (string, error)) (string, error) {
	name, err := dateiPfad(pfad)
	if err == nil && path.Ext(name) != ".json" {
		err = errors.New("Only .json files can be written.")
	}
	if err != nil {
		return "", err
	}
	root, err := c.dateien("Write")
	if err != nil {
		return "", err
	}
	defer root.Close()
	c.l.dateien.Lock() // several calls may come at once
	defer c.l.dateien.Unlock()
	b, err := root.ReadFile(name)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", dateiFehler(name, err)
	}
	text, err := neu(string(b), err == nil)
	if err != nil {
		return "", err
	}
	if len(text) > dateiMax {
		return "", errors.New("That is too long for a file.")
	}
	if err := root.MkdirAll(path.Dir(name), 0o755); err != nil {
		return "", dateiFehler(name, err)
	}
	if err := root.WriteFile(name, []byte(text), 0o644); err != nil {
		return "", dateiFehler(name, err)
	}
	return "Written. When you are done with the files, check_draft.", nil
}

type dateiSuchenIn struct {
	Pattern string `json:"pattern" jsonschema:"regular expression; (?i) in front ignores upper and lower case"`
	Path    string `json:"path,omitempty" jsonschema:"only in this file"`
}

func toolDateiSuchen(_ context.Context, c *laufAufruf, in dateiSuchenIn) (string, error) {
	re, err := regexp.Compile(in.Pattern)
	if err != nil || in.Pattern == "" {
		return "", fmt.Errorf("This is no regular expression: %v", err)
	}
	only := ""
	if in.Path != "" {
		if only, err = dateiPfad(in.Path); err != nil {
			return "", err
		}
	}
	root, err := c.dateien("Grep")
	if err != nil {
		return "", err
	}
	defer root.Close()
	var out strings.Builder
	n := 0
	err = jedeDatei(root, func(name string, _ fs.DirEntry) error {
		if only != "" && name != only {
			return nil
		}
		b, err := root.ReadFile(name)
		if err != nil {
			return err
		}
		for i, line := range strings.Split(string(b), "\n") {
			if !re.MatchString(line) {
				continue
			}
			if n++; n > dateiTreffer {
				return fs.SkipAll
			}
			fmt.Fprintf(&out, "%s:%d: %s\n", name, i+1, kuerze(strings.TrimSpace(line), 300))
		}
		return nil
	})
	switch {
	case err != nil:
		return "", err
	case n == 0:
		return "Nothing found.", nil
	case n > dateiTreffer:
		out.WriteString("(and more)")
	}
	return out.String(), nil
}

// dateiFehler without the place of the draft on this computer, which is nothing for the program.
func dateiFehler(name string, err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%s is not there (list_files).", name)
	}
	return fmt.Errorf("%s: not possible.", name)
}
