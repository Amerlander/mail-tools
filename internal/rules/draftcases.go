package rules

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"mail-tools/internal/versions"
)

// The cases of a draft, for the assistant (internal/server/assistentwerkzeuge.go): the file is long, so it adds to it without reading it.

// NewCase is a case to add.
type NewCase struct {
	Note    string            `json:"note,omitempty" jsonschema:"German, only if it is not obvious why"`
	From    string            `json:"from" jsonschema:"Name <address>"`
	To      string            `json:"to,omitempty"`
	Subject string            `json:"subject" jsonschema:"invented, not the subject of a mail you have seen"`
	Account string            `json:"account,omitempty" jsonschema:"only for rules of one account"`
	Headers map[string]string `json:"headers,omitempty"`
	Origin  string            `json:"origin,omitempty"`
	Dated   string            `json:"dated,omitempty" jsonschema:"for rules with datedAhead or datedBack: +3d, dated that long after its delivery, or -30d, before it"`
	Body    *string           `json:"body,omitempty" jsonschema:"invented, only for rules about the text"`
	Expect  *string           `json:"expect" jsonschema:"key of the target folder; null: the mail stays in the inbox"`
}

// AddCases puts them at the end of the cases of the draft in dir, a line each. All the others keep their text.
func AddCases(dir string, list []NewCase) error {
	file := filepath.Join(dir, CasesFile)
	raw, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		raw, err = []byte("[]\n"), nil
	}
	if err != nil {
		return err
	}
	raw = clean(raw)
	var there []json.RawMessage
	if err := json.Unmarshal(raw, &there); err != nil {
		return fmt.Errorf("%s: %w", CasesFile, err)
	}
	end := bytes.LastIndexByte(raw, ']')
	var out bytes.Buffer
	out.Write(bytes.TrimRight(raw[:end], " \n\t"))
	for i, c := range list {
		if i > 0 || len(there) > 0 {
			out.WriteByte(',')
		}
		var line bytes.Buffer
		enc := json.NewEncoder(&line)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(c); err != nil {
			return err
		}
		out.WriteString("\n  " + strings.TrimSpace(line.String()))
	}
	out.WriteString("\n]\n")
	return os.WriteFile(file, out.Bytes(), 0o644)
}

// DropCases takes the cases out of the draft in dir that were added since the version base and that bad says no to. A file that cannot be read stays as
// it is: such a draft cannot be taken over anyway.
func (s Source) DropCases(dir string, base versions.ID, bad func(Case) bool) (n int, err error) {
	if s.folder == nil {
		return 0, errNoVersions
	}
	file := filepath.Join(dir, CasesFile)
	raw, err := os.ReadFile(file)
	if err != nil {
		return 0, err
	}
	var now, began []Case
	if json.Unmarshal(clean(raw), &now) != nil {
		return 0, nil
	}
	repo, err := versions.Open(s.folder.dir)
	if err != nil {
		return 0, err
	}
	files, err := s.folder.version(repo, base)
	if err != nil {
		return 0, err
	}
	json.Unmarshal(files[CasesFile], &began)
	drop := map[int]bool{}
	for i, c := range now {
		if bad(c) && !slices.ContainsFunc(began, func(x Case) bool { return reflect.DeepEqual(x, c) }) {
			drop[i] = true
		}
	}
	if len(drop) == 0 {
		return 0, nil
	}
	var kept []FailedCase
	for i := range drop {
		kept = append(kept, FailedCase{Case: now[i]})
	}
	out, err := casesEdit(nil, kept)(clean(raw))
	if err != nil {
		return 0, err
	}
	return len(drop), os.WriteFile(file, out, 0o644)
}
