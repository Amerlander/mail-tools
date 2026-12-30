package assistant

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The proof that Codex is closed off: it is started like for a run, with the same switches, but its model and its Mail-Tools are both this program. The
// model is told with every request which tools it has, so here one can read what the real one would be told. Nothing leaves the computer, nothing of the
// user is in it, and it uses no subscription.

// proofTool: what the Mail-Tools of the proof offers.
const proofTool = "senders"

// harmless: what there is no switch for. A question to the user works only in its plan mode, and a run is never in that. The others read what MCP servers
// offer beside their tools; the only server is Mail-Tools, which offers nothing there.
var harmless = []string{"request_user_input", "list_mcp_resources", "list_mcp_resource_templates", "read_mcp_resource"}

type codexTool struct {
	Type, Name string
	Tools      []codexTool // of a namespace
}

// names of the tools, those in a namespace with its name in front.
func names(list []codexTool, in string) (out []string) {
	for _, t := range list {
		if t.Type == "namespace" {
			at := t.Name
			if at == "functions" { // where its own ones are
				at = ""
			}
			out = append(out, names(t.Tools, at)...)
			continue
		}
		name := cmp.Or(t.Name, t.Type) // one that OpenAI runs, such as web_search, has only a type
		if in != "" {
			name = in + "." + name
		}
		out = append(out, name)
	}
	return out
}

// toolsOf a request to the model. They stand beside the messages or, with newer models, among them.
func toolsOf(body []byte) ([]string, error) {
	var req struct {
		Tools []codexTool
		Input []struct {
			Type  string
			Tools []codexTool
		}
	}
	if err := json.Unmarshal(body, &req); err != nil {
		return nil, err
	}
	out := names(req.Tools, "")
	for _, x := range req.Input {
		if x.Type != "message" && x.Type != "additional_tools" {
			return nil, errors.New("a request with " + x.Type)
		}
		out = append(out, names(x.Tools, "")...)
	}
	return out, nil
}

// proofModel answers every request with a word and keeps what was in it.
type proofModel struct {
	mu    sync.Mutex
	asked bool
	tools []string
	body  []byte // of the first request, for the tests
	err   error
}

func (m *proofModel) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.NotFound(w, r)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 8<<20))
	var tools []string
	if err == nil {
		tools, err = toolsOf(body)
	}
	m.mu.Lock()
	m.asked, m.tools, m.err = true, append(m.tools, tools...), errors.Join(m.err, err)
	if m.body == nil {
		m.body = body
	}
	m.mu.Unlock()
	w.Header().Set("Content-Type", "text/event-stream")
	for _, data := range []string{`{"type":"response.created","response":{"id":"r"}}`,
		`{"type":"response.output_item.done","item":{"type":"message","role":"assistant","id":"m","content":[{"type":"output_text","text":"ok"}]}}`,
		`{"type":"response.completed","response":{"id":"r","usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}}`} {
		io.WriteString(w, "data: "+data+"\n\n")
	}
}

// ownTool: how Codex names a tool of Mail-Tools for the model.
func ownTool(name string) bool {
	name = strings.ReplaceAll(name, "-", "_")
	server := "mcp__" + strings.ReplaceAll(ServerName, "-", "_")
	return name == server+"__"+proofTool || name == server+"."+proofTool || name == server+"__."+proofTool
}

// prove: nil if the model gets the tools of Mail-Tools and nothing else.
func (c *Codex) prove(ctx context.Context, p place, catalog []byte) error {
	_, err := c.proof(ctx, p, catalog)
	return err
}

func (c *Codex) proof(ctx context.Context, p place, catalog []byte) (*proofModel, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, noStart(c.Name(), err)
	}
	srv := mcp.NewServer(&mcp.Implementation{Name: ServerName, Version: "1"}, nil)
	mcp.AddTool(srv, &mcp.Tool{Name: proofTool, Description: "Nothing"}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
		return &mcp.CallToolResult{}, nil, nil
	})
	model := &proofModel{}
	mux := http.NewServeMux()
	mux.Handle("/mcp", mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv }, &mcp.StreamableHTTPOptions{Stateless: true}))
	mux.Handle("/v1/", model)
	web := &http.Server{Handler: mux}
	go web.Serve(l)
	defer web.Close()

	base, dir, file, err := workspace(catalog)
	if err != nil {
		return nil, noStart(c.Name(), err)
	}
	defer os.RemoveAll(base)
	here := "http://" + l.Addr().String()
	job := Job{System: "Proof", Prompt: "Proof", URL: here + "/mcp", Tools: []string{proofTool}}
	cmd := c.command(ctx, p, c.closed(job, dir, file, "model_provider="+quoted("proof"),
		`model_providers.proof={name="proof",base_url=`+quoted(here+"/v1")+`,wire_api="responses",requires_openai_auth=false,supports_websockets=false}`)...)
	cmd.Args = slices.Insert(cmd.Args, slices.Index(cmd.Args, "exec")+1, "--ephemeral") // no conversation of it stays
	cmd.Dir = dir
	cmd.Env = append(cmd.Env, tokenEnv+"=proof")
	said, done, err := launch(ctx, cmd, c.Name(), job.Prompt, func(out io.Reader, end func()) (error, bool) { return readCodex(out, func(Event) {}, end) })
	if err != nil {
		return model, err
	}
	model.mu.Lock()
	defer model.mu.Unlock()
	if !done || !model.asked || model.err != nil {
		if pr := codexProblem(said); pr.Kind != Failed {
			return model, pr
		}
		return model, errCodexOld
	}
	own := false
	for _, t := range model.tools {
		switch {
		case ownTool(t):
			own = true
		case !slices.Contains(harmless, t):
			return model, openedWith(c.Name(), t)
		}
	}
	if !own {
		return model, errCodexOld
	}
	return model, nil
}
