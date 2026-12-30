package assistant

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// problemKind of an error; empty: it is none.
func problemKind(err error) string {
	var p *Problem
	if errors.As(err, &p) {
		return p.Kind
	}
	return ""
}

// fakeCodex is the Codex of the tests (TestMain). In the proof it asks its model like the real one, with the tools FAKE_CODEX says.
func fakeCodexMain(as string) {
	args := strings.Join(os.Args[1:], " ")
	switch {
	case args == "debug models":
		if as == "nomodels" {
			os.Exit(2)
		}
		fmt.Println(`{"models":[{"slug":"m","tool_mode":"code_mode_only","shell_type":"unified_exec","other":7}]}`)
		os.Exit(0)
	case args == "login status":
		if as == "signedout" {
			fmt.Fprintln(os.Stderr, "Not logged in")
			os.Exit(1)
		}
		os.Exit(0)
	}
	prompt, _ := io.ReadAll(os.Stdin)
	fmt.Println(`{"type":"thread.started","thread_id":"t-1"}`)
	if m := regexp.MustCompile(`base_url="([^"]+)"`).FindStringSubmatch(args); m != nil {
		if as == "unknown" {
			fmt.Fprintln(os.Stderr, "Error loading config.toml: unknown configuration field `web_search`")
			os.Exit(1)
		}
		more := map[string]string{"web": `,{"type":"web_search"}`, "shell": `,{"type":"namespace","name":"functions","tools":[{"type":"function","name":"exec"}]}`}[as]
		body := `{"input":[{"type":"message"},{"type":"additional_tools","tools":[{"type":"namespace","name":"mcp__mail_tools","tools":[{"type":"function","name":"senders"}]}` + more + `]}]}`
		if as == "lonely" {
			body = `{"tools":[],"input":[]}`
		}
		if _, err := http.Post(m[1]+"/responses", "application/json", strings.NewReader(body)); err != nil {
			os.Exit(1)
		}
		fmt.Println(`{"type":"turn.completed","usage":{}}`)
		os.Exit(0)
	}
	item := func(s string) { fmt.Println(`{"type":"item.completed","item":` + s + `}`) }
	switch as {
	case "fine":
		dir, _ := os.Getwd()
		list, _ := os.ReadDir(dir)
		item(`{"type":"reasoning","text":"hm"}`)
		item(`{"type":"mcp_tool_call","server":"mail-tools","tool":"senders"}`)
		item(fmt.Sprintf(`{"type":"agent_message","text":%q}`, fmt.Sprint(string(prompt), " ", os.Getenv(tokenEnv), " ", os.Getenv("MAIL_SORTER_MASTER"), " ", len(list))))
		fmt.Println(`{"type":"turn.completed","usage":{"input_tokens":33,"cached_input_tokens":30,"output_tokens":4}}`)
	case "runs", "searches", "foreign":
		fmt.Println(`{"type":"item.started","item":` + map[string]string{"runs": `{"type":"command_execution"}`, "searches": `{"type":"web_search"}`,
			"foreign": `{"type":"mcp_tool_call","server":"codex_apps","tool":"gmail"}`}[as] + `}`)
		time.Sleep(time.Minute)
	case "limit":
		fmt.Println(`{"type":"turn.failed","error":{"message":"You've hit your usage limit. Try again later."}}`)
	case "expired":
		fmt.Println(`{"type":"turn.failed","error":{"message":"unexpected status 401 Unauthorized"}}`)
	case "session":
		fmt.Fprintln(os.Stderr, "Error: thread/resume failed: no rollout found for thread id x")
		os.Exit(1)
	case "crash":
		fmt.Fprintln(os.Stderr, "boom")
		os.Exit(3)
	}
	os.Exit(0)
}

func fakeCodex(t *testing.T, as string) *Codex {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return &Codex{find: func() (place, bool) { return place{exe: exe}, true }, env: []string{"FAKE_CODEX=" + as}}
}

func TestCodexRun(t *testing.T) {
	t.Setenv("MAIL_SORTER_MASTER", "MASTER")
	var got []Event
	if err := fakeCodex(t, "fine").Run(t.Context(), testJob(t), func(e Event) { got = append(got, e) }); err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0].Session != "t-1" || got[1].Text != "Hallo ä geheim  0" || got[2].Usage == nil || *got[2].Usage != (Usage{Input: 3, CacheRead: 30, Output: 4, Turns: 2}) {
		t.Errorf("%+v", got)
	}
}

func TestCodexProblems(t *testing.T) {
	for as, kind := range map[string]string{"nomodels": TooOld, "unknown": TooOld, "lonely": TooOld, "web": NotClosed, "shell": NotClosed, "runs": NotClosed, "searches": NotClosed, "foreign": NotClosed,
		"limit": Limit, "expired": SignedOut, "session": NoSession, "crash": Failed} {
		t.Run(as, func(t *testing.T) {
			t.Parallel()
			start := time.Now()
			err := fakeCodex(t, as).Run(t.Context(), testJob(t), func(e Event) {
				if e.Text != "" {
					t.Errorf("it said %q", e.Text)
				}
			})
			if problemKind(err) != kind {
				t.Fatalf("%v", err)
			}
			if time.Since(start) > 30*time.Second {
				t.Error("it was not ended at once")
			}
		})
	}
}

func TestCodexReady(t *testing.T) {
	t.Setenv("CODEX_API_KEY", "")
	t.Setenv("CODEX_ACCESS_TOKEN", "")
	for as, want := range map[string]string{"fine": "", "web": NotClosed, "shell": NotClosed, "signedout": SignedOut} {
		if got := problemKind(fakeCodex(t, as).Ready(t.Context())); got != want {
			t.Errorf("%s: %q", as, got)
		}
	}
	gone := &Codex{find: func() (place, bool) { return place{}, false }}
	if got := problemKind(gone.Ready(t.Context())); got != Missing || gone.Installed() {
		t.Errorf("not installed: %q", got)
	}
}

func TestCodexClosed(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	c, job := &Codex{}, testJob(t)
	job.System = "Er sagt „ja“ und \"nein\"\nmit \\ und <tag>"
	args := c.closed(job, "dir", `C:\x\models.json`)
	all := strings.Join(args, "\n")
	for _, s := range []string{"--ignore-user-config", "--ignore-rules", "--strict-config", "--sandbox\nread-only", "--disable\nshell_tool", "--disable\napps", `web_search="disabled"`,
		`mcp_servers.mail-tools.enabled_tools=["senders"]`, `model_catalog_json="C:\\x\\models.json"`, `instructions="Er sagt „ja“ und \"nein\"\nmit \\ und \u003ctag\u003e`} {
		if !strings.Contains(all, s) {
			t.Errorf("%s is missing in\n%s", s, all)
		}
	}
	if strings.Contains(all, job.Token) {
		t.Error("the access is in the arguments")
	}
	if strings.Contains(all, "cli_auth_credentials_store") || args[len(args)-1] != "-" {
		t.Errorf("%s", all)
	}
	job.Resume = true
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte("model = \"x\"\ncli_auth_credentials_store = \"keyring\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	args = c.closed(job, "dir", "x")
	if !slices.Equal(args[len(args)-3:], []string{"resume", job.Session, "-"}) || !slices.Contains(args, `cli_auth_credentials_store="keyring"`) {
		t.Errorf("%q", args)
	}
}

func TestCodexCatalog(t *testing.T) {
	b, err := catalogFor([]byte(`{"models":[{"slug":"m","tool_mode":"code_mode_only","apply_patch_tool_type":"freeform","context_window":272000}]}`))
	if s := string(b); err != nil || !strings.Contains(s, `"tool_mode":"direct"`) || !strings.Contains(s, `"apply_patch_tool_type":null`) || !strings.Contains(s, `"context_window":272000`) || !strings.Contains(s, `"shell_type":"disabled"`) {
		t.Errorf("%v %s", err, b)
	}
	for _, s := range []string{"", "{}", `{"models":[]}`, "Error"} {
		if _, err := catalogFor([]byte(s)); err == nil {
			t.Errorf("%q is a catalog", s)
		}
	}
}

func TestCodexEnvironment(t *testing.T) {
	got := environmentCodex([]string{"PATH=a", "MAIL_UI_TOKEN=x", "CODEX_HOME=h", "CODEX_SANDBOX=x", "OPENAI_API_KEY=k"}, filepath.Join("bin", "codex"))
	if want := []string{"CODEX_HOME=h", "OPENAI_API_KEY=k", "PATH=bin" + string(os.PathListSeparator) + "a"}; !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
}
