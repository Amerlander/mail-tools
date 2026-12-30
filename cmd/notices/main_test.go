package main

import (
	"bytes"
	"os"
	"testing"
)

// Whoever adds a module has to hand on its licence with the program.
func TestNoticesAreCurrent(t *testing.T) {
	want, err := notices("../..")
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile("../../" + file)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(bytes.ReplaceAll(got, []byte("\r\n"), []byte("\n")), want) {
		t.Errorf("%s is not that of today's modules: go run ./cmd/notices", file)
	}
}
