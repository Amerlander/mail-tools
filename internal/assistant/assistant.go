// Package assistant starts the AI program on this computer that adapts the rules (internal/server/assistent.go): the user's own installation with
// their own sign-in, closed off. It gets the draft of the rules as its folder and the tools of Mail-Tools for this one run, and nothing else.
//
// Program is what a start looks like, whichever program it is: Claude (claude.go) or Codex (codex.go), both by way of launch (launch.go). The stand-in for
// tests and the demo is in standin.
package assistant

import (
	"context"
	"time"
)

// Program is an AI program on this computer.
type Program interface {
	Name() string   // „Claude Code“
	Vendor() string // who gets what it reads: „Anthropic“; empty: nobody
	OwnFiles() bool // it reads and changes the files in Job.Dir itself; else Mail-Tools has to offer them among its tools
	// Installed looks only for its file.
	Installed() bool
	// Ready says why it cannot be started, as a *Problem; nil: it can.
	Ready(ctx context.Context) error
	// Run answers one message of the user and returns when the program has ended, with everything it started. An error is a *Problem, or that of ctx.
	Run(ctx context.Context, job Job, on func(Event)) error
}

// Job is one start.
type Job struct {
	Dir     string // the only folder whose files it may read and change, if it has files of its own
	NoFiles bool   // not even those: it has only Tools
	System  string // what it is here for
	Prompt  string // this message
	Session string // names the conversation, a UUID; the program may give it another name (Event.Session)
	Resume  bool   // the conversation goes on; else it begins

	URL, Token string   // the MCP server of Mail-Tools, and the access for this run
	Tools      []string // what it finds there
}

// ServerName is what the program calls the MCP server of Mail-Tools.
const ServerName = "mail-tools"

// Event is something the program does while it runs.
type Event struct {
	Text  string // it says this
	Tool  string // or it uses one of its own tools: Read, Edit, Write, Glob, Grep
	File  string // on this file
	Usage *Usage // or it reports what the run has used, at the end

	Session string // or it says what it calls the conversation, right at the start: that is Job.Session from the next run on
}

// Usage of a run.
type Usage struct {
	Input     int     `json:"input"` // tokens that were new
	CacheRead int     `json:"cacheRead"`
	Output    int     `json:"output"`
	Turns     int     `json:"turns"`
	USD       float64 `json:"usd"`             // what it would cost through the API
	Limit     float64 `json:"limit,omitempty"` // how much of the limit for some hours is used now, 0 to 1
}

// What can be in the way.
const (
	Missing   = "missing"   // not installed
	TooOld    = "old"       // it does not know how to be closed off
	SignedOut = "signedout" //
	Limit     = "limit"     // of the subscription, used up
	NotClosed = "open"      // it came up with more than it was given, and was ended at once
	NoSession = "session"   // it does not know the conversation (any more)
	Failed    = "failed"
)

// Problem says in a sentence or two what is in the way and what to do about it.
type Problem struct {
	Kind  string
	Text  string
	Until time.Time // Limit: when it goes on; zero: not known
}

func (p *Problem) Error() string { return p.Text }
