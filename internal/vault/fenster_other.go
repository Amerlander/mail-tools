//go:build !windows

package vault

import "os/exec"

func ohneFenster(*exec.Cmd) {}
