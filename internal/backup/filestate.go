package backup

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// State of the files: what every file of a backed-up mail looked like when it was saved (size and checksum), in
// <dataDir>/<account>_files.jsonl. The file check (check.go) compares with it, and the second copy (copy.go) keeps the
// same file for itself. Only appended to, one line per event, later lines win:
//
//	{path, id, files, at}  a mail folder with all its files (recorded when saved, or once for older ones)
//	{path, from, at}       the folder was moved (re-sorting and its undo)
//	{path, gone, at}       the folder is no longer expected
//	{path, cold, at}       the mail is only in the second copy now (true), or here again (false; cold.go); with files,
//	                       it is recorded anew at the same time
//
// path is relative to the account folder with "/" (as in the duplicate index), id its key there. The first line may also say of the text of the mail (.md)
// that it has the present form ("form", texts.go), which folder it names ("in") and that the owner changed it ("own"); "since" is the first "at" of a mail
// that was recorded anew only because of its text.

// FileState is one file of a mail folder. Name is relative to the folder ("assets/1.png").
type FileState struct {
	Name string `json:"n"`
	Size int64  `json:"s"`
	Sum  string `json:"h"` // the first half of the SHA-256 in hex
	Mod  int64  `json:"m"` // modification time, Unix milliseconds
}

// MailState is one mail folder.
type MailState struct {
	Path  string      `json:"path"`
	ID    string      `json:"id,omitempty"`
	Files []FileState `json:"files,omitempty"`
	At    string      `json:"at"`

	Form  int    `json:"form,omitempty"`
	In    string `json:"in,omitempty"`
	Own   bool   `json:"own,omitempty"`
	Since string `json:"since,omitempty"`

	movedAt string // when it last got another path
	cold    bool   // only in the second copy (cold.go); its folder is not expected here
}

type stateLine struct {
	MailState
	From string `json:"from,omitempty"`
	Gone bool   `json:"gone,omitempty"`
	Cold *bool  `json:"cold,omitempty"`
}

// StatesFileFor: <dataDir>/<account>_files.jsonl
func StatesFileFor(dataDir, name string) string { return filepath.Join(dataDir, name+"_files.jsonl") }

func checksum(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:16])
}

// StateLog appends to such a file without reading it.
type StateLog struct {
	File string

	mu sync.Mutex
	f  *os.File
}

func (l *StateLog) write(z stateLine) error {
	z.At = isoNow()
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(z); err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	line := b.Bytes()
	if l.f == nil {
		if err := os.MkdirAll(filepath.Dir(l.File), 0o755); err != nil {
			return err
		}
		f, err := os.OpenFile(l.File, os.O_APPEND|os.O_CREATE|os.O_RDWR, 0o644)
		if err != nil {
			return err
		}
		l.f = f
		if fi, err := f.Stat(); err == nil && fi.Size() > 0 { // a line cut off by a crash must not swallow this one
			last := make([]byte, 1)
			if _, err := f.ReadAt(last, fi.Size()-1); err == nil && last[0] != '\n' {
				line = append([]byte("\n"), line...)
			}
		}
	}
	_, err := l.f.Write(line)
	return err
}

// Saved records a mail folder.
func (l *StateLog) Saved(m MailState) error { return l.write(stateLine{MailState: m}) }

// Moved records that a mail folder has another path now.
func (l *StateLog) Moved(from, to string) error {
	return l.write(stateLine{MailState: MailState{Path: to}, From: from})
}

// Gone records that a mail folder is no longer expected.
func (l *StateLog) Gone(path string) error {
	return l.write(stateLine{MailState: MailState{Path: path}, Gone: true})
}

func (l *StateLog) sync() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f == nil {
		return nil
	}
	return l.f.Sync()
}

// Close ends writing; the next line opens the file again.
func (l *StateLog) Close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f != nil {
		l.f.Close()
		l.f = nil
	}
}

// States is such a file, read. Changes go into the file and here. Safe for several goroutines.
type States struct {
	log StateLog
	mu  sync.Mutex
	m   map[string]MailState // by pfadSchluessel(path)
	to  map[string]string    // where the folder that was at a path went, by pfadSchluessel; no entry once another takes its place
}

// LoadStates reads the file; if there is none, nothing is recorded yet.
func LoadStates(file string) (*States, error) {
	b, err := os.ReadFile(file)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return parseStates(file, b), nil
}

func parseStates(file string, b []byte) *States {
	s := &States{log: StateLog{File: file}, m: map[string]MailState{}, to: map[string]string{}}
	// Tens of thousands of lines: decoded in parallel, applied in order
	lines := bytes.Split(b, []byte("\n"))
	const block = 1000
	parts := make([][]stateLine, (len(lines)+block-1)/block)
	nr := make([]int, len(parts))
	for i := range nr {
		nr[i] = i
	}
	inParallel(context.Background(), 4, nr, func(i int) {
		for _, line := range lines[i*block : min((i+1)*block, len(lines))] {
			var z stateLine
			if len(line) > 0 && json.Unmarshal(line, &z) == nil && z.Path != "" { // else cut off by a crash: not recorded
				parts[i] = append(parts[i], z)
			}
		}
	})
	for _, p := range parts {
		for _, z := range p {
			s.apply(z)
		}
	}
	return s
}

func (s *States) apply(z stateLine) {
	k := pfadSchluessel(z.Path)
	if z.Cold != nil && len(z.Files) == 0 { // At stays: nothing about the mail itself has changed
		if m, ok := s.m[k]; ok {
			m.cold = *z.Cold
			s.m[k] = m
		}
		return
	}
	delete(s.to, k)
	switch {
	case z.Gone:
		delete(s.m, k)
	case z.From != "":
		old := pfadSchluessel(z.From)
		s.to[old] = z.Path // also of a folder that was never recorded
		if m, ok := s.m[old]; ok {
			delete(s.m, old)
			m.Path, m.movedAt = z.Path, z.At
			s.m[k] = m
		}
	default:
		m := z.MailState
		m.cold = z.Cold != nil && *z.Cold
		s.m[k] = m
	}
}

func (s *States) add(z stateLine) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.log.write(z); err != nil {
		return err
	}
	z.At = isoNow()
	s.apply(z)
	return nil
}

func (s *States) Saved(m MailState) error { return s.add(stateLine{MailState: m}) }
func (s *States) Moved(from, to string) error {
	return s.add(stateLine{MailState: MailState{Path: to}, From: from})
}
func (s *States) Gone(path string) error {
	return s.add(stateLine{MailState: MailState{Path: path}, Gone: true})
}

// setCold records where the mail is and returns once the line is on the drive: the folder goes right after.
func (s *States) setCold(path string, cold bool) error {
	if err := s.add(stateLine{MailState: MailState{Path: path}, Cold: &cold}); err != nil {
		return err
	}
	return s.log.sync()
}
func (s *States) Close() { s.log.Close() }

// Get: the recorded state of a mail folder.
func (s *States) Get(path string) (MailState, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, ok := s.m[pfadSchluessel(path)]
	return m, ok
}

// Now: the present path of the mail folder that was at path, however often it was moved since.
func (s *States) Now(path string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	for { // ends: each step is a later move than the one before
		to, ok := s.to[pfadSchluessel(path)]
		if !ok {
			return path
		}
		path = to
	}
}

// All: every recorded mail folder, by path.
func (s *States) All() []MailState {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]MailState, 0, len(s.m))
	for _, m := range s.m {
		out = append(out, m)
	}
	slices.SortFunc(out, func(a, b MailState) int { return strings.Compare(a.Path, b.Path) })
	return out
}

// Size: how many mail folders are recorded.
func (s *States) Size() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.m)
}

func (m MailState) file(name string) (FileState, bool) {
	for _, f := range m.Files {
		if f.Name == name {
			return f, true
		}
	}
	return FileState{}, false
}

// eml: name of the mail itself among the files.
func (m MailState) eml() string {
	for _, f := range m.Files {
		if isEml(f.Name) {
			return f.Name
		}
	}
	return ""
}

// isEml: the mail itself, not one that was attached to it (attachments/….eml).
func isEml(name string) bool {
	return strings.HasSuffix(strings.ToLower(name), ".eml") && !strings.Contains(name, "/")
}

// isText: the text of the mail (.md), not one that was attached to it.
func isText(name string) bool {
	return strings.HasSuffix(strings.ToLower(name), ".md") && !strings.Contains(name, "/")
}

// text: name of the text of the mail among the files.
func (m MailState) text() string {
	for _, f := range m.Files {
		if isText(f.Name) {
			return f.Name
		}
	}
	return ""
}

// since: when the mail was first recorded, whatever became of its text afterwards.
func (m MailState) since() string {
	if m.Since != "" {
		return m.Since
	}
	return m.At
}

// with is the same mail with this state of one of its files.
func (m MailState) with(f FileState) MailState {
	m = m.without(f.Name)
	i, _ := slices.BinarySearchFunc(m.Files, f, func(a, b FileState) int { return strings.Compare(a.Name, b.Name) })
	m.Files = slices.Insert(m.Files, i, f)
	return m
}

func (m MailState) without(name string) MailState {
	m.Files = slices.DeleteFunc(slices.Clone(m.Files), func(f FileState) bool { return f.Name == name })
	return m
}

// ownText: somebody wrote into the text of a mail after it was saved. The owner may do that; everything in it that is not from them is also in the .eml, which is
// checked strictly. Other content with the time of before is damage, and so are zeros, as after a crash of the system. b: what is in it now.
func ownText(was, is FileState, b []byte) bool {
	apart := is.Mod - was.Mod
	return is.Sum != was.Sum && (apart > modSlack || apart < -modSlack) && (len(b) == 0 || len(bytes.Trim(b, "\x00")) > 0)
}

const modSlack = 2000 // ms; some drives know the time of a file no better

// readState reads one file and what it looks like now.
func readState(folder, name string) ([]byte, FileState, error) {
	file := filepath.Join(folder, filepath.FromSlash(name))
	b, err := os.ReadFile(file)
	if err != nil {
		return nil, FileState{}, err
	}
	fi, err := os.Stat(file)
	if err != nil {
		return nil, FileState{}, err
	}
	return b, FileState{Name: name, Size: int64(len(b)), Sum: checksum(b), Mod: fi.ModTime().UnixMilli()}, nil
}

// sumState is readState without keeping the content.
func sumState(folder, name string) (FileState, error) {
	f, err := os.Open(filepath.Join(folder, filepath.FromSlash(name)))
	if err != nil {
		return FileState{}, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return FileState{}, err
	}
	fi, err := f.Stat()
	if err != nil {
		return FileState{}, err
	}
	return FileState{Name: name, Size: n, Sum: hex.EncodeToString(h.Sum(nil)[:16]), Mod: fi.ModTime().UnixMilli()}, nil
}

// Files the system puts into folders are none of ours.
func isSystemFile(name string) bool {
	switch strings.ToLower(name) {
	case "thumbs.db", "desktop.ini", ".ds_store":
		return true
	}
	return false
}

// mailStateOf reads every file of a mail folder. path and id are what it is recorded under.
func mailStateOf(folder, path, id string) (MailState, error) {
	m := MailState{Path: path, ID: id}
	err := filepath.WalkDir(folder, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() || isSystemFile(d.Name()) {
			return err
		}
		f, err := sumState(folder, relVon(folder, p))
		if err == nil {
			m.Files = append(m.Files, f)
		}
		return err
	})
	return m, err
}

// recordSaved records a mail just written. The checksum of the mail itself comes from what the server sent, not from
// the disk: if the disk wrote something else, the next check finds it.
func recordSaved(l *StateLog, x *Index, key, folder, emlName string, source []byte) error {
	m, err := mailStateOf(folder, x.Rel(folder), key)
	if err != nil {
		return err
	}
	for i, f := range m.Files {
		if f.Name == emlName {
			m.Files[i].Size, m.Files[i].Sum = int64(len(source)), checksum(source)
		}
	}
	m.Form, m.In = textForm, path.Dir(m.Path)
	return l.Saved(m)
}

// writeJSON replaces a small JSON file in one step.
func writeJSON(file string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(file+".tmp", append(b, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(file+".tmp", file)
}

// inParallel runs fn for every item in n goroutines, until ctx ends.
func inParallel[T any](ctx context.Context, n int, items []T, fn func(T)) {
	jobs := make(chan T)
	var wg sync.WaitGroup
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for x := range jobs {
				fn(x)
			}
		}()
	}
	for _, x := range items {
		if ctx.Err() != nil {
			break
		}
		jobs <- x
	}
	close(jobs)
	wg.Wait()
}

func sinceISO(s string, now time.Time) time.Duration {
	t, ok := parseISO(s)
	if !ok {
		return 1 << 62
	}
	return now.Sub(t)
}
