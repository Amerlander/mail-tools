package main

import (
	"os"

	"golang.org/x/sys/windows"
)

// enableScreens: a Windows console only understands the switch to another screen once it is asked to.
func enableScreens() (restore func(), err error) {
	out := windows.Handle(os.Stdout.Fd())
	var mode uint32
	if err := windows.GetConsoleMode(out, &mode); err != nil {
		return nil, err
	}
	if err := windows.SetConsoleMode(out, mode|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING); err != nil {
		return nil, err
	}
	return func() { windows.SetConsoleMode(out, mode) }, nil
}
