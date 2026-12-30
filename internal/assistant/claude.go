package assistant

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"mail-tools/internal/lang"
	"mail-tools/internal/proctree"
)

// Claude is Claude Code, closed off: it reads and changes files in the folder of the draft and uses the tools of Mail-Tools. No shell, no other files, no
// web, no other MCP server, none of the user's settings, plugins and instructions.
//
// What closes it off are its own switches (closed). Three things make sure of them: a version that does not know one of them is not started (check); what
// it says it has at the start is compared with what it was given, before it reads anything (opened); and a test tries to get out (claude_real_test.go).
type Claude struct {
	Model string // empty: Model

	find func() (place, bool) // tests
	env  []string             // tests: added to the environment

	mu      sync.Mutex
	checked string // the file that knows all switches, with its date and size
}

// Model does this work well and uses much less of a subscription than the largest one (docs/plan/assistant-plan.md, W4).
const Model = "sonnet"

// fileTools: what it has of its own.
var fileTools = []string{"Read", "Edit", "Write", "Glob", "Grep"}

func ownTools(job Job) []string {
	if job.NoFiles {
		return nil
	}
	return fileTools
}

// needed: the switches it is closed off with, as its help names them.
var needed = []string{"--restricted", "--tools", "--strict-mcp-config", "--mcp-config", "--setting-sources", "--permission-mode", "--allowedTools", "--session-id", "--resume"}

// tokenEnv has the access for the run. It is not in the arguments, which other programs can read.
const tokenEnv = "MAIL_TOOLS_RUN_TOKEN"

func (c *Claude) Name() string   { return "Claude Code" }
func (c *Claude) Vendor() string { return "Anthropic" }
func (c *Claude) OwnFiles() bool { return true }

func (c *Claude) Installed() bool {
	_, err := c.place()
	return err == nil
}

// closed: the arguments of a run.
func (c *Claude) closed(job Job) []string {
	model := c.Model
	if model == "" {
		model = Model
	}
	servers, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{ServerName: map[string]any{"type": "http", "url": job.URL,
		"headers": map[string]string{"Authorization": "Bearer ${" + tokenEnv + "}"}}}})
	own := ownTools(job)
	allowed := slices.Clone(own)
	for _, t := range job.Tools {
		allowed = append(allowed, toolName(t))
	}
	args := []string{"--print", "--output-format", "stream-json", "--verbose", "--model", model,
		"--restricted", "--tools", strings.Join(own, ","), "--strict-mcp-config", "--mcp-config", string(servers), "--setting-sources", "",
		"--permission-mode", "dontAsk", "--allowedTools", strings.Join(allowed, ","), "--system-prompt", job.System}
	if job.Resume {
		return append(args, "--resume", job.Session)
	}
	return append(args, "--session-id", job.Session)
}

func toolName(tool string) string { return "mcp__" + ServerName + "__" + tool }

// environment of the program, without the traces of a Claude Code that Mail-Tools itself may have been started from. How the user signs in stays.
func environment(all []string, exe string) []string {
	keep := []string{"CLAUDE_CODE_OAUTH_TOKEN", "CLAUDE_CODE_GIT_BASH_PATH", "CLAUDE_CODE_CLIENT_CERT", "CLAUDE_CODE_CLIENT_KEY", "CLAUDE_CODE_CLIENT_KEY_PASSPHRASE", "CLAUDE_CODE_SKIP_BEDROCK_AUTH",
		"CLAUDE_CODE_SKIP_VERTEX_AUTH", "CLAUDE_CONFIG_DIR"}
	out := cleanEnvironment(all, exe, []string{"CLAUDE", "AI_AGENT", "MCP_"}, func(name string) bool {
		return slices.Contains(keep, name) || strings.HasPrefix(name, "CLAUDE_CODE_USE_")
	})
	return append(out, "DISABLE_AUTOUPDATER=1", "MCP_TOOL_TIMEOUT=900000") // a dry run over full mailboxes takes minutes
}

func (c *Claude) command(ctx context.Context, p place, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, p.exe, append(slices.Clone(p.before), args...)...)
	cmd.Env = append(environment(os.Environ(), p.exe), c.env...)
	cmd.WaitDelay = 5 * time.Second
	proctree.Prepare(cmd)
	return cmd
}

func (c *Claude) place() (place, error) {
	find := c.find
	if find == nil {
		find = func() (place, bool) { return findClaude(searchDirs()) }
	}
	p, ok := find()
	if !ok {
		return p, ErrMissing
	}
	return p, nil
}

// ErrMissing: there is no Claude Code.
var ErrMissing = &Problem{Kind: Missing, Text: "Claude Code ist auf diesem Computer nicht installiert, oder Mail-Tools findet es nicht."}

var errOld = &Problem{Kind: TooOld, Text: "Dieses Claude Code ist zu alt: Es lässt sich nicht so abschotten, wie Mail-Tools es verlangt."}

// check: does this version know all the switches? Its help is asked once for every version.
func (c *Claude) check(ctx context.Context, p place) error {
	file := p.exe
	if len(p.before) > 0 {
		file = p.before[0]
	}
	f, err := os.Stat(file)
	if err != nil {
		return noStart(c.Name(), err)
	}
	mark := fmt.Sprint(file, f.ModTime().UnixNano(), f.Size())
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.checked == mark {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := c.command(ctx, p, "--help")
	cmd.Dir = os.TempDir()
	help, err := cmd.Output()
	if err != nil {
		if ctx.Err() == context.Canceled {
			return ctx.Err()
		}
		return noStart(c.Name(), err)
	}
	words := strings.FieldsFunc(string(help), func(r rune) bool { return strings.ContainsRune(" ,\r\n\t[=", r) })
	for _, s := range needed {
		if !slices.Contains(words, s) {
			return errOld
		}
	}
	c.checked = mark
	return nil
}

// Ready costs a second: it starts the program once or twice, which asks nobody anything.
func (c *Claude) Ready(ctx context.Context) error {
	p, err := c.place()
	if err != nil {
		return err
	}
	if err := c.check(ctx, p); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := c.command(ctx, p, "auth", "status")
	cmd.Dir = os.TempDir()
	out, _ := cmd.Output() // signed out, it ends with 1
	var st struct{ LoggedIn *bool }
	if json.Unmarshal(out, &st) == nil && st.LoggedIn != nil && !*st.LoggedIn {
		return errSignedOut
	}
	return nil // whatever else it says shows when it runs
}

var errSignedOut = &Problem{Kind: SignedOut, Text: "Claude Code ist nicht angemeldet, oder die Anmeldung ist abgelaufen."}

// line of its output; only what matters here.
type line struct {
	Type    string
	Subtype string

	// system/init
	Tools      []string
	McpServers []struct{ Name, Status string } `json:"mcp_servers"`

	// assistant
	Message struct {
		Content []struct {
			Type  string
			Text  string
			Name  string
			Input struct {
				FilePath string `json:"file_path"`
				Path     string `json:"path"`
			}
		}
	}
	Error  json.RawMessage
	Parent string `json:"parent_tool_use_id"`

	// rate_limit_event
	Limit struct {
		Status   string
		ResetsAt int64
		Windows  map[string]struct{ Utilization float64 } `json:"unifiedWindows"`
	} `json:"rate_limit_info"`

	// result
	IsError bool `json:"is_error"`
	Result  string
	Errors  []string
	Startup string  `json:"startup_failure_reason"`
	Turns   int     `json:"num_turns"`
	USD     float64 `json:"total_cost_usd"`
	Usage   struct {
		In     int `json:"input_tokens"`
		New    int `json:"cache_creation_input_tokens"`
		Cached int `json:"cache_read_input_tokens"`
		Out    int `json:"output_tokens"`
	}
}

// opened: it has more than it was given, or lacks the tools of Mail-Tools.
func opened(l line, job Job) *Problem {
	for _, t := range l.Tools {
		mine := slices.Contains(ownTools(job), t)
		for _, x := range job.Tools {
			mine = mine || t == toolName(x)
		}
		if !mine {
			return openedWith("Claude Code", t)
		}
	}
	there := false
	for _, m := range l.McpServers {
		if m.Name != ServerName {
			return &Problem{Kind: NotClosed, Text: lang.T("Claude Code hat sich mit etwas anderem als Mail-Tools verbunden („%s“). Mail-Tools hat es sofort beendet.", m.Name)}
		}
		there = m.Status == "connected" || m.Status == "pending"
	}
	if !there {
		return unreachable("Claude Code")
	}
	return nil
}

func (c *Claude) Run(ctx context.Context, job Job, on func(Event)) error {
	p, err := c.place()
	if err != nil {
		return err
	}
	if err := c.check(ctx, p); err != nil {
		return err
	}
	if s, err := os.Stat(job.Dir); err != nil || !s.IsDir() {
		return &Problem{Kind: Failed, Text: lang.T("Der Ordner des Entwurfs ist nicht da.")}
	}
	cmd := c.command(ctx, p, c.closed(job)...)
	cmd.Dir = job.Dir
	cmd.Env = append(cmd.Env, tokenEnv+"="+job.Token, "PWD="+job.Dir)
	said, done, err := launch(ctx, cmd, c.Name(), job.Prompt, func(out io.Reader, end func()) (error, bool) { return read(out, job, on, end) })
	if done || err != nil {
		return err
	}
	if strings.Contains(said, "unknown option") {
		c.mu.Lock()
		c.checked = ""
		c.mu.Unlock()
		return errOld
	}
	return brokeOff(c.Name(), said)
}

// read follows the output. done: it came to an end of its own.
func read(out io.Reader, job Job, on func(Event), end func()) (why error, done bool) {
	r := bufio.NewReaderSize(out, 64<<10)
	var limit float64
	var until time.Time
	started, fault := false, ""
	for {
		raw, err := r.ReadBytes('\n')
		var l line
		if len(bytes.TrimSpace(raw)) > 0 && json.Unmarshal(raw, &l) == nil {
			switch l.Type {
			case "system":
				if l.Subtype == "init" {
					started = true
					if p := opened(l, job); p != nil {
						end()
						return p, false
					}
				}
			case "rate_limit_event":
				if l.Limit.Status == "rejected" && l.Limit.ResetsAt > 0 {
					until = time.Unix(l.Limit.ResetsAt, 0)
				}
				if w, ok := l.Limit.Windows["five_hour"]; ok {
					limit = w.Utilization
				}
			case "assistant":
				if json.Unmarshal(l.Error, &fault); fault != "" {
					break // what it says then comes with the result
				}
				if !started { // it has to say first what it has
					end()
					return &Problem{Kind: NotClosed, Text: lang.T("Claude Code sagt beim Start nicht, was es darf. Mail-Tools hat es sofort beendet.")}, false
				}
				for _, x := range l.Message.Content {
					switch {
					case x.Type == "text" && strings.TrimSpace(x.Text) != "":
						on(Event{Text: strings.TrimSpace(x.Text)})
					case x.Type == "tool_use" && slices.Contains(fileTools, x.Name):
						file := x.Input.FilePath
						if file == "" {
							file = x.Input.Path
						}
						if rel, err := filepath.Rel(job.Dir, file); err == nil && filepath.IsAbs(file) {
							file = rel
						}
						on(Event{Tool: x.Name, File: filepath.ToSlash(file)})
					}
				}
			case "result":
				on(Event{Usage: &Usage{Input: l.Usage.In + l.Usage.New, CacheRead: l.Usage.Cached, Output: l.Usage.Out, Turns: l.Turns, USD: l.USD, Limit: limit}})
				if l.IsError {
					return resultProblem(l, fault, until), false
				}
				return nil, true
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, fs.ErrClosed) {
				return nil, false
			}
			return brokeOff("Claude Code", err.Error()), false
		}
	}
}

func resultProblem(l line, fault string, until time.Time) *Problem {
	text := l.Result
	if text == "" {
		text = strings.Join(l.Errors, " ")
	}
	switch {
	case l.Startup == "resume_target_not_found" || strings.Contains(text, "No conversation found"):
		return &Problem{Kind: NoSession, Text: lang.T("%s kennt das Gespräch nicht mehr.", "Claude Code")}
	case fault == "authentication_failed" || fault == "oauth_org_not_allowed":
		return errSignedOut
	case fault == "rate_limit" || fault == "billing_error":
		return &Problem{Kind: Limit, Text: lang.T("Dein Kontingent bei %s ist aufgebraucht.", "Claude Code"), Until: until}
	case fault == "overloaded" || fault == "server_error":
		return &Problem{Kind: Failed, Text: lang.T("%s ist gerade überlastet. Versuche es in ein paar Minuten noch einmal.", "Anthropic")}
	}
	return brokeOff("Claude Code", text)
}
