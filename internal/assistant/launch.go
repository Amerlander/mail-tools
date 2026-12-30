package assistant

import (
	"context"
	"io"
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

// launch starts cmd with the prompt as its input, lets follow read what it says, and ends it with everything it started, at the latest when ctx ends.
// done: it came to an end of its own; if not and err is nil, said is why, as far as it told.
func launch(ctx context.Context, cmd *exec.Cmd, name, prompt string, follow func(out io.Reader, end func()) (why error, done bool)) (said string, done bool, err error) {
	in, err := cmd.StdinPipe()
	if err != nil {
		return "", false, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return "", false, err
	}
	var last tail
	cmd.Stderr = &last
	if err := cmd.Start(); err != nil {
		return "", false, noStart(name, err)
	}
	// It waits for the message, so whatever it starts belongs to the tree
	t, err := proctree.Hold(cmd.Process.Pid)
	if err != nil {
		cmd.Process.Kill()
		cmd.Wait()
		return "", false, &Problem{Kind: Failed, Text: lang.T("%s lässt sich nicht überwacht starten: ", name) + err.Error()}
	}
	var once sync.Once
	end := func() { once.Do(t.End) }
	defer end()
	defer context.AfterFunc(ctx, end)()
	go func() {
		io.WriteString(in, prompt)
		in.Close()
	}()

	why, done := follow(out, end)
	if done { // it still writes the conversation down
		defer time.AfterFunc(10*time.Second, end).Stop()
	} else {
		time.AfterFunc(2*time.Second, end)
	}
	io.Copy(io.Discard, out)
	werr := cmd.Wait()
	end() // whatever it left behind
	if ctx.Err() != nil {
		return "", false, ctx.Err()
	}
	if why != nil || done {
		return "", done, why
	}
	said = strings.TrimSpace(last.String())
	if said == "" && werr != nil {
		said = werr.Error()
	}
	if said == "" {
		said = lang.T("Es hat sich ohne Ergebnis beendet.")
	}
	return said, false, nil
}

func noStart(name string, err error) *Problem {
	return &Problem{Kind: Failed, Text: lang.T("%s lässt sich nicht starten: ", name) + err.Error()}
}

func brokeOff(name, why string) *Problem {
	return &Problem{Kind: Failed, Text: lang.T("%s ist abgebrochen: ", name) + why}
}

// openedWith: it has or does something it was not given.
func openedWith(name, what string) *Problem {
	return &Problem{Kind: NotClosed, Text: lang.T("%s ist mit etwas gestartet, das es hier nicht haben darf („%s“). Mail-Tools hat es sofort beendet.", name, what)}
}

func unreachable(name string) *Problem {
	return &Problem{Kind: Failed, Text: lang.T("%s erreicht Mail-Tools nicht. Blockiert eine Firewall oder ein Virenscanner Verbindungen auf diesem Computer?", name)}
}

// cleanEnvironment of a program: that of Mail-Tools without what is nobody else's business (passwords, the token of the interface), and without what begins
// with one of drop, unless keep wants it.
func cleanEnvironment(all []string, exe string, drop []string, keep func(name string) bool) []string {
	drop = append([]string{"MAIL_", "IMAP_PASSWORD", "OBEYA_", "NODE_OPTIONS"}, drop...)
	path := filepath.Dir(exe)
	out := []string{}
	for _, kv := range all {
		name, value, _ := strings.Cut(kv, "=")
		up := strings.ToUpper(name)
		if up == "PATH" {
			path += string(os.PathListSeparator) + value
			continue
		}
		if slices.ContainsFunc(drop, func(p string) bool { return strings.HasPrefix(up, p) }) && !keep(up) {
			continue
		}
		out = append(out, kv)
	}
	return append(out, "PATH="+path) // a script from npm needs the node beside it
}

// tail keeps the end of what a program writes.
type tail struct {
	mu sync.Mutex
	b  []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = append(t.b, p...)
	if n := len(t.b) - 600; n > 0 {
		t.b = t.b[n:]
	}
	return len(p), nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.b)
}
