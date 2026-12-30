//go:build !windows

package filetext

import "syscall"

// limiter: elsewhere only the memory limit of the WebAssembly runtime holds (wasmPages), and the child ends by itself
// when its input ends.
type limiter struct{}

func procAttr() *syscall.SysProcAttr { return nil }

func limit(int) (limiter, error) { return limiter{}, nil }

func (limiter) release() {}
