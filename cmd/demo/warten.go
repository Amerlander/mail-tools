package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os/exec"
	"strings"
	"time"
)

// Waiting for a job as the tests of internal/server do (warten_test.go): a computer with other work may take many times as long, so no wait has a
// fixed end. One ends when nothing new was to be seen for geduld, far longer than any single step takes even then.
const geduld = 2 * time.Minute

// stockt asks sieh again and again until it says done or fails. stand is what can be seen of the progress; if there is nothing new in it for
// frist, that is an error that names it.
func stockt(frist time.Duration, sieh func() (stand []seenJob, done bool, err error)) error {
	var last string
	start := time.Now()
	since := start
	for first := true; ; first = false {
		stand, done, err := sieh()
		if done || err != nil {
			return err
		}
		if raw, _ := json.Marshal(stand); first || string(raw) != last {
			last, since = string(raw), time.Now()
		} else if time.Since(since) > frist {
			return fmt.Errorf("seit %v nichts Neues, %v nach Beginn des Wartens. Zuletzt: %v", frist, time.Since(start).Round(time.Second), stand)
		}
		time.Sleep(min(200*time.Millisecond, frist/10))
	}
}

// seenJob is a job as the server shows it. raw has all of it: whatever changes in there is progress.
type seenJob struct {
	path string
	raw  json.RawMessage

	ID, Status, Error, Message string
	Problem                    bool
	DryRunID                   string
	Step, Phase                string
	Log                        []string
	Progress                   *struct{ Done, Total int }
	Stats                      json.RawMessage // of the search index
}

func (j seenJob) MarshalJSON() ([]byte, error) { return json.Marshal(j.raw) }

func (j *seenJob) UnmarshalJSON(b []byte) error {
	type plain seenJob
	*j = seenJob{path: j.path, raw: append(json.RawMessage{}, b...)}
	return json.Unmarshal(b, (*plain)(j))
}

// String says briefly how far it is, for the message that it does not go on.
func (j seenJob) String() string {
	parts := []string{cmp.Or(j.Status, "noch nicht begonnen")}
	for _, s := range []string{j.Step, j.Phase} {
		if s != "" {
			parts = append(parts, s)
		}
	}
	if j.Progress != nil {
		parts = append(parts, fmt.Sprintf("%d von %d", j.Progress.Done, j.Progress.Total))
	}
	if len(j.Log) > 0 {
		parts = append(parts, "„"+j.Log[len(j.Log)-1]+"“")
	}
	if len(j.Stats) > 0 && string(j.Stats) != "null" {
		parts = append(parts, string(j.Stats))
	}
	return j.path + ": " + strings.Join(parts, ", ")
}

func (a *demoAPI) job(path string) (seenJob, error) {
	j := seenJob{path: path}
	err := a.frage("GET", path, nil, &j)
	return j, err
}

// index is the job of the search index, empty while there was none.
func (a *demoAPI) index() (seenJob, error) {
	const path = "/api/suche/status"
	st := struct{ Job seenJob }{seenJob{path: path}}
	err := a.frage("GET", path, nil, &st)
	return st.Job, err
}

// jobDone waits until the job at path has ended, and fails if it did so with an error. Its progress may show in the jobs at steps instead.
func (a *demoAPI) jobDone(path string, steps ...string) (seenJob, error) {
	var job seenJob
	err := stockt(geduld, func() (stand []seenJob, done bool, err error) {
		if job, err = a.job(path); err != nil || job.Status != "running" {
			return nil, true, err
		}
		stand = append(stand, job)
		for _, p := range steps {
			j, err := a.job(p)
			if err != nil {
				return nil, false, err
			}
			stand = append(stand, j)
		}
		return stand, false, nil
	})
	if err == nil && job.Status != "done" {
		err = errors.New(cmp.Or(job.Message, job.Error, job.Status))
	}
	return job, err
}

// indexDone waits for the search index, which the program updates by itself after a backup. before: the one there was before that.
func (a *demoAPI) indexDone(before seenJob) error {
	var job seenJob
	err := stockt(geduld, func() (stand []seenJob, done bool, err error) {
		job, err = a.index()
		// It starts a moment after the backup or the run has ended; until then there may be the one that the run stopped
		return []seenJob{job}, job.ID != before.ID && job.Status != "running" && job.Status != "cancelled", err
	})
	switch {
	case err != nil:
		return fmt.Errorf("der Suchindex wird nicht fertig: %w", err)
	case job.Status != "done":
		return fmt.Errorf("der Suchindex wurde nicht fertig (%s)", cmp.Or(job.Error, job.Status))
	}
	return nil
}

// startAndAnswer starts a program and waits until it answers at url. There is no progress to see of that, so it gets frist; one that ends before is an
// error at once. After an error it does not run on.
func startAndAnswer(ctx context.Context, cmd *exec.Cmd, url string, frist time.Duration) error {
	if err := cmd.Start(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeoutCause(ctx, frist, fmt.Errorf("die gebaute Datei antwortet seit %v nicht", frist))
	defer cancel()
	ended, answered := make(chan error, 1), make(chan struct{})
	go func() { ended <- cmd.Wait() }()
	go func() {
		for ctx.Err() == nil {
			req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
			if err != nil {
				return
			}
			if res, err := http.DefaultClient.Do(req); err == nil {
				res.Body.Close()
				close(answered)
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
	}()
	select {
	case <-answered:
		return nil
	case <-ended:
		return fmt.Errorf("die gebaute Datei hat sich beendet, statt zu antworten (%v)", cmd.ProcessState)
	case <-ctx.Done():
		cmd.Process.Kill()
		return context.Cause(ctx)
	}
}
