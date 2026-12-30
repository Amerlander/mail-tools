package assistant

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestMain: this test program is also the Claude Code of the tests, which behaves as FAKE_CLAUDE says, and their Codex (codex_test.go).
func TestMain(m *testing.M) {
	if as := os.Getenv("FAKE_CODEX"); as != "" {
		fakeCodexMain(as)
	}
	if as := os.Getenv("FAKE_CLAUDE"); as != "" {
		fake(as)
	}
	os.Exit(m.Run())
}

const (
	fakeInit = `{"type":"system","subtype":"init","tools":["Read","Edit","Write","Glob","Grep"%s],"mcp_servers":[{"name":"mail-tools","status":"connected"}%s]}` + "\n"
	fakeEnd  = `{"type":"result","is_error":%v,"result":%q,"num_turns":3,"usage":{"input_tokens":1,"cache_creation_input_tokens":2,"cache_read_input_tokens":30,"output_tokens":4}%s}` + "\n"
	fakeText = `{"type":"assistant","message":{"content":[{"type":"text","text":%q}]}}` + "\n"
)

func fake(as string) {
	switch {
	case as == "child":
		time.Sleep(time.Minute)
		os.Exit(0)
	case slices.Contains(os.Args, "--help"):
		if as == "old" {
			fmt.Println("  --print\n  --tools <x>")
		} else {
			fmt.Println("  -p, --print\n  --restricted\n  --tools <tools...>\n  --strict-mcp-config\n  --mcp-config <x>\n  --setting-sources <x>\n  --permission-mode <x>\n  --allowedTools, --allowed-tools <x>\n  --session-id <x>\n  -r, --resume [x]")
		}
		os.Exit(0)
	case slices.Contains(os.Args, "auth"):
		fmt.Printf(`{"loggedIn":%v}`, as != "signedout")
		os.Exit(map[bool]int{true: 1}[as == "signedout"])
	}
	prompt, _ := io.ReadAll(os.Stdin)
	switch as {
	case "fine":
		fmt.Printf(fakeInit, `,"mcp__mail-tools__senders"`, "")
		fmt.Println(`{"type":"rate_limit_event","rate_limit_info":{"status":"allowed","unifiedWindows":{"five_hour":{"utilization":0.25}}}}`)
		dir, _ := os.Getwd()
		fmt.Printf(`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Edit","input":{"file_path":%q}},{"type":"tool_use","name":"mcp__mail-tools__senders","input":{}}]}}`+"\n", filepath.Join(dir, "common", "85-x.json"))
		fmt.Printf(fakeText, string(prompt)+" "+os.Getenv(tokenEnv)+" "+os.Getenv("MAIL_SORTER_MASTER"))
		fmt.Printf(fakeEnd, false, "ok", "")
	case "tool":
		fmt.Printf(fakeInit, `,"Bash"`, "")
		time.Sleep(time.Minute)
	case "server":
		fmt.Printf(fakeInit, "", `,{"name":"other","status":"connected"}`)
		time.Sleep(time.Minute)
	case "silent": // begins without saying what it has
		fmt.Printf(fakeText, "Hallo")
		time.Sleep(time.Minute)
	case "limit":
		fmt.Printf(fakeInit, "", "")
		fmt.Println(`{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","resetsAt":1800000000}}`)
		fmt.Println(`{"type":"assistant","error":"rate_limit","message":{"content":[{"type":"text","text":"You've hit your limit"}]}}`)
		fmt.Printf(fakeEnd, true, "You've hit your limit", "")
	case "session":
		fmt.Printf(fakeEnd, true, "", `,"startup_failure_reason":"resume_target_not_found"`)
		os.Exit(1)
	case "crash":
		fmt.Printf(fakeInit, "", "")
		fmt.Fprintln(os.Stderr, "boom")
		os.Exit(3)
	case "tree": // starts another program and tells its id
		cmd := exec.Command(os.Args[0])
		cmd.Env = append(os.Environ(), "FAKE_CLAUDE=child")
		cmd.Start()
		fmt.Printf(fakeInit, "", "")
		fmt.Printf(fakeText, strconv.Itoa(cmd.Process.Pid))
		time.Sleep(time.Minute)
	}
	os.Exit(0)
}

func fakeClaude(t *testing.T, as string) *Claude {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return &Claude{find: func() (place, bool) { return place{exe: exe}, true }, env: []string{"FAKE_CLAUDE=" + as}}
}

func testJob(t *testing.T) Job {
	return Job{Dir: t.TempDir(), System: "s", Prompt: "Hallo ä", Session: "id", URL: "http://127.0.0.1:1/mcp", Token: "geheim", Tools: []string{"senders"}}
}

func TestRun(t *testing.T) {
	t.Setenv("MAIL_SORTER_MASTER", "MASTER")
	var got []Event
	if err := fakeClaude(t, "fine").Run(t.Context(), testJob(t), func(e Event) { got = append(got, e) }); err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0] != (Event{Tool: "Edit", File: "common/85-x.json"}) || got[1].Text != "Hallo ä geheim" || got[2].Usage == nil ||
		*got[2].Usage != (Usage{Input: 3, CacheRead: 30, Output: 4, Turns: 3, Limit: 0.25}) {
		t.Errorf("%+v", got)
	}
}

func TestRunProblems(t *testing.T) {
	for as, kind := range map[string]string{"old": TooOld, "tool": NotClosed, "server": NotClosed, "silent": NotClosed, "limit": Limit, "session": NoSession, "crash": Failed} {
		t.Run(as, func(t *testing.T) {
			t.Parallel()
			start := time.Now()
			err := fakeClaude(t, as).Run(t.Context(), testJob(t), func(e Event) {
				if e.Text != "" {
					t.Errorf("it said %q", e.Text)
				}
			})
			var p *Problem
			if !errors.As(err, &p) || p.Kind != kind {
				t.Fatalf("%v", err)
			}
			if kind == Limit && p.Until.Unix() != 1800000000 {
				t.Errorf("until %v", p.Until)
			}
			if time.Since(start) > 30*time.Second {
				t.Error("it was not ended at once")
			}
		})
	}
}

func TestReady(t *testing.T) {
	kind := func(c *Claude) string {
		var p *Problem
		if errors.As(c.Ready(t.Context()), &p) {
			return p.Kind
		}
		return ""
	}
	for as, want := range map[string]string{"fine": "", "old": TooOld, "signedout": SignedOut} {
		if got := kind(fakeClaude(t, as)); got != want {
			t.Errorf("%s: %q", as, got)
		}
	}
	if got := kind(&Claude{find: func() (place, bool) { return place{}, false }}); got != Missing {
		t.Errorf("not installed: %q", got)
	}
}

// Cancelling ends what the program has started, too.
func TestCancelTree(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	pid := 0
	err := fakeClaude(t, "tree").Run(ctx, testJob(t), func(e Event) {
		if n, err := strconv.Atoi(e.Text); err == nil {
			pid = n
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) || pid == 0 {
		t.Fatalf("%v, child %d", err, pid)
	}
	if runtime.GOOS != "windows" { // a killed child stays as a zombie until somebody asks for it
		return
	}
	for range 50 {
		p, err := os.FindProcess(pid)
		if err != nil {
			return
		}
		p.Release()
		time.Sleep(100 * time.Millisecond)
	}
	t.Error("the child still runs")
}

func TestClosed(t *testing.T) {
	c := &Claude{}
	job := testJob(t)
	args := c.closed(job)
	for _, s := range needed {
		if s != "--resume" && !slices.Contains(args, s) {
			t.Errorf("%s is missing", s)
		}
	}
	if strings.Contains(strings.Join(args, " "), job.Token) {
		t.Error("the access is in the arguments")
	}
	job.Resume = true
	if args = c.closed(job); slices.Contains(args, "--session-id") || !slices.Contains(args, "--resume") {
		t.Errorf("%v", args)
	}

	// Without files it has only the tools of Mail-Tools, and one that comes up with more is ended
	job.NoFiles = true
	args = c.closed(job)
	if args[slices.Index(args, "--tools")+1] != "" || args[slices.Index(args, "--allowedTools")+1] != toolName("senders") {
		t.Errorf("%q", args)
	}
	var p *Problem
	if err := fakeClaude(t, "fine").Run(t.Context(), job, func(Event) {}); !errors.As(err, &p) || p.Kind != NotClosed {
		t.Errorf("with files: %v", err)
	}
}

func TestEnvironment(t *testing.T) {
	got := environment([]string{"Path=C:\\a", "MAIL_UI_TOKEN=x", "IMAP_PASSWORD=x", "CLAUDECODE=1", "CLAUDE_CODE_ENTRYPOINT=x", "MCP_TIMEOUT=1", "CLAUDE_CONFIG_DIR=d", "CLAUDE_CODE_USE_BEDROCK=1", "HOME=h"},
		filepath.Join("bin", "claude"))
	want := []string{"CLAUDE_CONFIG_DIR=d", "CLAUDE_CODE_USE_BEDROCK=1", "HOME=h", "PATH=bin" + string(os.PathListSeparator) + "C:\\a", "DISABLE_AUTOUPDATER=1", "MCP_TOOL_TIMEOUT=900000"}
	if !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
}

func TestFindClaude(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("scripts of npm on Windows")
	}
	write := func(dir, name, text string) string {
		file := filepath.Join(dir, name)
		os.MkdirAll(filepath.Dir(file), 0o755)
		if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		return file
	}
	npm, node, own := t.TempDir(), t.TempDir(), t.TempDir()
	if _, ok := findClaude([]string{npm, "", "relative"}); ok {
		t.Error("found where there is nothing")
	}
	write(npm, "claude.cmd", "x")
	if _, ok := findClaude([]string{npm}); ok {
		t.Error("a script without its package")
	}
	write(npm, filepath.Join(npmPackage, "package.json"), `{"bin":{"claude":"cli.js"}}`)
	js := write(npm, filepath.Join(npmPackage, "cli.js"), "x")
	if _, ok := findClaude([]string{npm}); ok {
		t.Error("without node")
	}
	exe := write(node, "node.exe", "x")
	if p, ok := findClaude([]string{npm, node}); !ok || p.exe != exe || !slices.Equal(p.before, []string{js}) {
		t.Errorf("%+v", p)
	}
	write(npm, filepath.Join(npmPackage, "package.json"), `{"bin":"bin/claude.exe"}`)
	exe = write(npm, filepath.Join(npmPackage, "bin", "claude.exe"), "x")
	if p, ok := findClaude([]string{npm, node}); !ok || p.exe != exe || p.before != nil {
		t.Errorf("%+v", p)
	}
	exe = write(own, "claude.exe", "x")
	if p, _ := findClaude([]string{own, npm}); p.exe != exe {
		t.Errorf("%+v", p)
	}
}
