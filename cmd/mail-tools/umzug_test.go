package main

import (
	"fmt"
	"net"
	"net/http"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"mail-tools/internal/server"
)

// A running Mail-Tools whose file was replaced: asked to restart, it ends, and the wait lasts until the new one answers.
func TestNeuStartenLassen(t *testing.T) {
	const token = "0123456789abcdef"
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	url := fmt.Sprintf("http://127.0.0.1:%d/?token=%s", port, token)
	var mu sync.Mutex
	newRuns := false
	cfg := server.Config{Port: port, Token: token, UI: fstest.MapFS{}}
	next := &http.Server{Handler: server.New(cfg)}
	defer next.Close()
	var old *http.Server
	cfg.NeueFassung = func() bool { return true }
	cfg.Neustart = func() error {
		go func() {
			old.Close()
			time.Sleep(600 * time.Millisecond) // nobody answers for a while
			ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
			if err != nil {
				t.Error(err)
				return
			}
			mu.Lock()
			newRuns = true
			mu.Unlock()
			next.Serve(ln)
		}()
		return nil
	}
	old = &http.Server{Handler: server.New(cfg)}
	go old.Serve(ln)

	if err := neuStartenLassen(url); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if !newRuns {
		t.Fatal("ended before the new one answered")
	}

	neuStartenFrist = 500 * time.Millisecond
	if err := neuStartenLassen(laufend(t)); err != nil { // knows of no new version: its page can be opened as it is
		t.Fatal(err)
	}
}
