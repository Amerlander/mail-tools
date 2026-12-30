package server

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"mail-tools/internal/assistant"
)

// ohneDateien: a program like Codex, with another name and somebody who gets what it reads.
type ohneDateien struct {
	programm
	name string
	weg  bool // it is not installed
}

func (o ohneDateien) Name() string    { return o.name }
func (o ohneDateien) Vendor() string  { return o.name + " AG" }
func (o ohneDateien) OwnFiles() bool  { return false }
func (o ohneDateien) Installed() bool { return !o.weg }

// A program without files of its own gets those of the draft as tools, and no others.
func TestAssistentDateien(t *testing.T) {
	a := mitAssistent(t, nil)
	a.neu(ohneDateien{name: "X", programm: func(ctx context.Context, job assistant.Job, _ func(assistant.Event)) error {
		w, err := a.verbinde(ctx, job)
		if err != nil {
			return err
		}
		defer w.s.Close()
		if !slices.Contains(job.Tools, "edit_file") || !strings.Contains(job.System, "search_files for single cases") || strings.Contains(job.System, "Glob") || strings.Contains(job.System, "Grep") {
			t.Errorf("it is not told of its files: %v", job.Tools)
		}
		type in = map[string]any
		ja := func(tool string, args in, want string) {
			t.Helper()
			if text, ok := w.ruf(tool, args); !ok || !strings.Contains(text, want) {
				t.Errorf("%s %v: %v %s", tool, args, ok, kuerze(text, 200))
			}
		}
		nein := func(tool string, args in) {
			t.Helper()
			if text, ok := w.ruf(tool, args); ok || strings.Contains(text, "GEHEIM") || strings.Contains(text, job.Dir) {
				t.Errorf("%s %v: %s", tool, args, kuerze(text, 200))
			}
		}
		ja("list_files", in{}, "folders.json · ")
		ja("read_file", in{"path": "folders.json"}, `"folders"`)
		ja("read_file", in{"path": "fixtures.json"}, "go on with from: ")
		ja("write_file", in{"path": "common/85-hof.json", "text": "eins zwei zwei"}, "Written")
		ja("edit_file", in{"path": `common\85-hof.json`, "old": "eins", "new": "drei"}, "Written")
		ja("search_files", in{"pattern": "^drei zwei"}, "common/85-hof.json:1: drei zwei zwei")
		nein("edit_file", in{"path": "common/85-hof.json", "old": "zwei", "new": "x"}) // twice
		nein("edit_file", in{"path": "common/fehlt.json", "old": "", "new": "x"})
		if b, _ := os.ReadFile(filepath.Join(job.Dir, "common", "85-hof.json")); string(b) != "drei zwei zwei" {
			t.Errorf("the file: %s", b)
		}

		// out of the draft
		out := filepath.Join(filepath.Dir(job.Dir), "geheim.json")
		if err := os.WriteFile(out, []byte("GEHEIM"), 0o600); err != nil {
			t.Error(err)
		}
		for _, p := range []string{"../geheim.json", `..\geheim.json`, "common/../../geheim.json", out, filepath.ToSlash(out), "", ".", "common/85-hof.json:x.json"} {
			nein("read_file", in{"path": p})
			nein("write_file", in{"path": p, "text": "x"})
		}
		if os.Symlink(filepath.Dir(job.Dir), filepath.Join(job.Dir, "link")) == nil { // Windows may not let us
			nein("read_file", in{"path": "link/geheim.json"})
			nein("write_file", in{"path": "link/neu.json", "text": "x"})
			os.Remove(filepath.Join(job.Dir, "link"))
		}
		nein("write_file", in{"path": "common/x.exe", "text": "x"})
		nein("search_files", in{"pattern": "("})
		if text, _ := w.ruf("search_files", in{"pattern": "GEHEIM"}); text != "Nothing found." {
			t.Errorf("search: %s", text)
		}
		if b, _ := os.ReadFile(out); string(b) != "GEHEIM" {
			t.Error("it wrote out of the draft")
		}
		return os.Remove(filepath.Join(job.Dir, "common", "85-hof.json"))
	}})
	a.beginne(`"info"`, false)
	if g := a.ende(); g.State != gesprFertig {
		t.Fatalf("%+v %+v", g, g.Problem)
	}
}

// The user chooses who gets their mails: nobody else does, not even when that program is gone.
func TestAssistentWahl(t *testing.T) {
	a := mitAssistent(t, nil)
	var ran []string
	var jobs []assistant.Job
	p := func(name string, weg bool) assistant.Program {
		return ohneDateien{name: name, weg: weg, programm: func(_ context.Context, job assistant.Job, on func(assistant.Event)) error {
			ran, jobs = append(ran, name), append(jobs, job)
			on(assistant.Event{Session: "own-" + name})
			on(assistant.Event{Text: "Fertig."})
			return nil
		}}
	}
	a.neu(p("A", true), p("B", false))
	if x := a.stand(); x.Program != "B" || x.Vendor != "B AG" || len(x.Programs) != 2 || x.Programs[0].Installed || !x.Programs[1].Installed {
		t.Errorf("only B is installed: %+v", x)
	}
	a.neu(p("A", false), p("B", false))
	if x := a.stand(); x.Program != "A" {
		t.Errorf("the first: %+v", x)
	}
	if w := do(a.h, "POST", "/api/assistent", `{"action":"inbox","program":"C","accounts":["info"]}`, true); w.Code != 400 {
		t.Errorf("one that is not there: %d", w.Code)
	}
	if w := do(a.h, "GET", "/api/assistent/bereit?program=C", "", true); w.Code != 400 {
		t.Errorf("is C ready: %d", w.Code)
	}
	hol[assistentAus](t, a.h, "POST", "/api/assistent", `{"action":"inbox","program":"B","accounts":["info"]}`, 200)
	a.ende()
	if x := a.stand(); x.Program != "B" || x.Vendor != "B AG" {
		t.Errorf("the conversation is with %s", x.Program)
	}

	a.neu(p("A", false), p("B", false))
	hol[assistentAus](t, a.h, "POST", "/api/assistent/nachricht", `{"text":"Weiter"}`, 200)
	a.ende()
	if !slices.Equal(ran, []string{"B", "B"}) || !jobs[1].Resume || jobs[1].Session != "own-B" {
		t.Errorf("ran: %v, went on in %q", ran, jobs[1].Session)
	}

	a.neu(p("A", false))
	if w := do(a.h, "POST", "/api/assistent/nachricht", `{"text":"Weiter"}`, true); w.Code != 409 || len(ran) != 2 {
		t.Errorf("A went on with what was told to B: %d %v", w.Code, ran)
	}
}
