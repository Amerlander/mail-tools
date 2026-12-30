package standin

import (
	"context"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// A dry run may take longer than a tool of Mail-Tools waits for it (a busy computer): then the stand-in asks again, as the real program does. Any other
// error ends it.
func TestCallAsksAgain(t *testing.T) {
	srv, asked := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1"}, nil), 0
	mcp.AddTool(srv, &mcp.Tool{Name: "dry_run"}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
		asked++
		text := map[int]string{1: "It is still running. Make the same call again in a minute to get the result.", 2: "12 mails"}[asked]
		if text == "" {
			text = "The draft is gone"
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}, IsError: asked != 2}, nil, nil
	})
	here, there := mcp.NewInMemoryTransports()
	if _, err := srv.Connect(t.Context(), there, nil); err != nil {
		t.Fatal(err)
	}
	s, err := mcp.NewClient(&mcp.Implementation{Name: "standin", Version: "1"}, nil).Connect(t.Context(), here, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	r := &run{ctx: t.Context(), s: s}
	if text, err := r.call("dry_run", map[string]any{}); text != "12 mails" || err != nil || asked != 2 {
		t.Errorf("still running: %q, %v after %d calls", text, err, asked)
	}
	if _, err := r.call("dry_run", map[string]any{}); err == nil || err.Error() != "The draft is gone" || asked != 3 {
		t.Errorf("an error: %v after %d calls", err, asked)
	}
}
