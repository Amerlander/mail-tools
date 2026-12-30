//go:build !windows

package main

func enableScreens() (restore func(), err error) { return func() {}, nil }
