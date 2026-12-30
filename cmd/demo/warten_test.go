package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// A job that goes on is waited for however long it takes, one that hangs is named with what was seen of it last, and an error ends the waiting at once.
func TestStockt(t *testing.T) {
	const frist = 400 * time.Millisecond
	see := func(s string) []seenJob {
		j := seenJob{path: "/job"}
		if err := json.Unmarshal([]byte(s), &j); err != nil {
			t.Fatal(err)
		}
		return []seenJob{j}
	}

	begin, n := time.Now(), 0
	if err := stockt(frist, func() ([]seenJob, bool, error) {
		n++
		return see(fmt.Sprintf(`{"status":"running","accounts":[{"saved":%d}]}`, n)), time.Since(begin) > 3*frist, nil
	}); err != nil {
		t.Errorf("slow, but going on: %v", err)
	}

	err := stockt(frist, func() ([]seenJob, bool, error) {
		return see(`{"status":"running","phase":"read","log":["one","two"],"progress":{"done":3,"total":20}}`), false, nil
	})
	if err == nil || !strings.Contains(err.Error(), "/job: running, read, 3 von 20, „two“") {
		t.Errorf("a job that hangs: %v", err)
	}

	broken := errors.New("broken")
	begin = time.Now()
	if err := stockt(time.Hour, func() ([]seenJob, bool, error) { return nil, false, broken }); err != broken || time.Since(begin) > time.Minute {
		t.Errorf("an error: %v after %v", err, time.Since(begin))
	}
}

const stayEnv = "DEMO_TEST_STAY"

// TestStay is no test but the program that TestStartAndAnswer starts: it stays, and never answers.
func TestStay(t *testing.T) {
	if os.Getenv(stayEnv) == "" {
		t.Skip("only for TestStartAndAnswer")
	}
	time.Sleep(time.Hour)
}

// A program that has ended is not waited for, one that stays silent is ended after a while, and one that answers runs on.
func TestStartAndAnswer(t *testing.T) {
	program := func(stay string) *exec.Cmd {
		cmd := exec.Command(os.Args[0], "-test.run=^TestStay$")
		cmd.Env = append(os.Environ(), stayEnv+"="+stay)
		return cmd
	}
	const nobody = "http://127.0.0.1:9/"

	begin := time.Now()
	if err := startAndAnswer(t.Context(), program(""), nobody, time.Hour); err == nil || !strings.Contains(err.Error(), "beendet") {
		t.Errorf("a program that ends: %v after %v", err, time.Since(begin))
	}

	silent := program("1")
	if err := startAndAnswer(t.Context(), silent, nobody, 300*time.Millisecond); err == nil || !strings.Contains(err.Error(), "antwortet seit 300ms nicht") {
		t.Errorf("a program that stays silent: %v", err)
	}

	stopped, stop := context.WithCancel(t.Context())
	time.AfterFunc(300*time.Millisecond, stop)
	if err := startAndAnswer(stopped, program("1"), nobody, time.Hour); !errors.Is(err, context.Canceled) {
		t.Errorf("Ctrl+C: %v", err)
	}

	page := httptest.NewServer(http.NotFoundHandler())
	defer page.Close()
	runs := program("1")
	if err := startAndAnswer(t.Context(), runs, page.URL, time.Hour); err != nil {
		t.Errorf("a program that answers: %v", err)
	}
	if err := runs.Process.Kill(); err != nil {
		t.Errorf("it does not run on: %v", err)
	}
}
