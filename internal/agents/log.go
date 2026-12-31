package agents

import (
	"bytes"
	"encoding/json"
	"os"
	"slices"
	"sync"
	"time"

	"mail-tools/internal/rules"
)

// --- agents-log.jsonl: every call, one line each, newest last. No mail text in it, neither senders nor subjects. What a
// call changed stands with it and is enough to take it back, so changes are kept apart: reading a lot never pushes them out.

const (
	logMax    = 1000 // calls, and as many changes
	logExcess = 200  // rewrite the file only once it holds this many more
)

// Entry is a call in the log.
type Entry struct {
	At      string `json:"at"`
	AgentID string `json:"agentId"`
	Agent   string `json:"agent"` // the name it had then
	Tool    string `json:"tool"`
	What    string `json:"what,omitempty"` // in words, with what the agent itself asked for
	How     string `json:"how"`            // HowNoPasskey, …
	Failed  bool   `json:"failed,omitempty"`

	ID     string  `json:"id,omitempty"` // with Change, to name it
	Change *Effect `json:"change,omitempty"`
}

// Effect is what a call changed.
type Effect struct {
	Rule   *rules.OwnChange `json:"rule,omitempty"`
	Was    string           `json:"was,omitempty"`    // the rule before, in words
	Runs   []Run            `json:"runs,omitempty"`   // mails that were moved, by account
	Undone bool             `json:"undone,omitempty"` // the runs were undone, not made
	Draft  *Draft           `json:"draft,omitempty"`
}

// Draft that was written. Only the owner can delete it again, in the mail program.
type Draft struct {
	Account string `json:"account"`
	Folder  string `json:"folder,omitempty"` // as it is shown; empty: unknown
	Key     string `json:"key,omitempty"`    // names it in drafts.json; empty: written by an earlier Mail-Tools
}

// Run of the sorter in one account.
type Run struct {
	Account string `json:"account"`
	RunID   string `json:"runId"`
	Mails   int    `json:"mails"`
}

// trim leaves out the oldest calls and the oldest changes beyond logMax.
func trim(list []Entry) []Entry {
	n := map[bool]int{}
	for _, e := range list {
		n[e.Change != nil]++
	}
	if n[true] <= logMax && n[false] <= logMax {
		return list
	}
	out := make([]Entry, 0, 2*logMax)
	for _, e := range list {
		if k := e.Change != nil; n[k] > logMax {
			n[k]--
			continue
		}
		out = append(out, e)
	}
	return out
}

type callLog struct {
	file   string
	mu     sync.Mutex
	loaded bool
	list   []Entry // oldest first
	lines  int     // in the file
}

func (l *callLog) load() {
	if l.loaded {
		return
	}
	l.loaded = true
	b, err := os.ReadFile(l.file)
	if err != nil {
		return
	}
	for line := range bytes.Lines(b) {
		l.lines++
		var e Entry
		if json.Unmarshal(line, &e) == nil && e.At != "" { // one cut off by a crash is skipped
			l.list = append(l.list, e)
		}
	}
	l.list = trim(l.list)
}

func logLine(e Entry) []byte {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.Encode(e)
	return b.Bytes()
}

func (l *callLog) add(e Entry) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.load()
	l.list = trim(append(l.list, e))
	if l.lines >= len(l.list)+logExcess {
		var b bytes.Buffer
		for _, x := range l.list {
			b.Write(logLine(x))
		}
		tmp := l.file + ".tmp"
		if os.WriteFile(tmp, b.Bytes(), 0o600) == nil && os.Rename(tmp, l.file) == nil {
			l.lines = len(l.list)
		}
		return
	}
	f, err := os.OpenFile(l.file, os.O_APPEND|os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return // still in the list until the program ends
	}
	defer f.Close()
	line := logLine(e)
	if fi, err := f.Stat(); err == nil && fi.Size() > 0 { // a line cut off by a crash must not swallow this one
		last := make([]byte, 1)
		if _, err := f.ReadAt(last, fi.Size()-1); err == nil && last[0] != '\n' {
			line = append([]byte("\n"), line...)
		}
	}
	if _, err := f.Write(line); err == nil {
		l.lines++
	}
}

// last: when each agent called last.
func (l *callLog) last() map[string]string {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.load()
	out := map[string]string{}
	for _, e := range l.list {
		out[e.AgentID] = e.At
	}
	return out
}

// Record enters a call.
func (s *Service) Record(e Entry) {
	if e.At == "" {
		e.At = s.c.Now().UTC().Format(time.RFC3339)
	}
	if e.Change != nil && e.ID == "" {
		e.ID = newID()
	}
	s.log.add(e)
}

// Log: the calls, or only those that changed something, newest first, from an offset on.
func (s *Service) Log(changes bool, offset, limit int) (list []Entry, total int) {
	l := &s.log
	l.mu.Lock()
	defer l.mu.Unlock()
	l.load()
	list = []Entry{}
	for _, e := range slices.Backward(l.list) {
		if changes && e.Change == nil {
			continue
		}
		if total++; total > offset && len(list) < limit {
			list = append(list, e)
		}
	}
	return list, total
}

// Entry: the change with this ID.
func (s *Service) Entry(id string) (Entry, bool) {
	l := &s.log
	l.mu.Lock()
	defer l.mu.Unlock()
	l.load()
	i := slices.IndexFunc(l.list, func(e Entry) bool { return e.Change != nil && e.ID == id })
	if i < 0 {
		return Entry{}, false
	}
	return l.list[i], true
}
