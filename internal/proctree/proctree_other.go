//go:build !windows

// Package proctree holds a program that was started together with everything it starts itself, so that they can be ended together, and nothing else.
package proctree

import (
	"os/exec"
	"syscall"
)

// Tree: the process group of the program, with everything it starts.
type Tree struct{ pid int }

// Prepare is for a program that is to be held, before it starts.
func Prepare(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }

// Hold takes hold of a program that has just started.
func Hold(pid int) (*Tree, error) { return &Tree{pid}, nil }

// End ends all of them. Once.
func (t *Tree) End() { syscall.Kill(-t.pid, syscall.SIGKILL) }
