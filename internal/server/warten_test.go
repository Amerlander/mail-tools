package server

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"mail-tools/internal/assistant"
)

// Waiting in the tests: a computer with other work may take many times as long, so no wait has a fixed end. One ends when nothing new was to be
// seen for geduld, far longer than any single step takes even then.
const geduld = 2 * time.Minute

// warteBis asks sieh again and again until it says done. stand is what can be seen of the progress; it is named if that stands still.
func warteBis(t *testing.T, was string, sieh func() (stand any, done bool)) {
	t.Helper()
	if err := stockt(geduld, sieh); err != nil {
		t.Fatalf("%s %v", was, err)
	}
}

// stockt is nil once sieh says done, else an error: there was nothing new for that long.
func stockt(frist time.Duration, sieh func() (stand any, done bool)) error {
	var zuletzt any
	neu, start := time.Now(), time.Now()
	for first := true; ; first = false {
		stand, done := sieh()
		if done {
			return nil
		}
		if first || !reflect.DeepEqual(stand, zuletzt) {
			zuletzt, neu = stand, time.Now()
		} else if time.Since(neu) > frist {
			return fmt.Errorf("hangs: nothing new for %v, %v after the start of waiting. Last seen: %+v", frist, time.Since(start).Round(time.Second), zuletzt)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// A run that goes on is waited for however long it takes, one that hangs is named as such, with what was seen of it last.
func TestWarten(t *testing.T) {
	const frist = 400 * time.Millisecond
	begin, n := time.Now(), 0
	if err := stockt(frist, func() (any, bool) { n++; return n, time.Since(begin) > 3*frist }); err != nil {
		t.Errorf("slow, but going on: %v", err)
	}

	a := mitAssistent(t, programm(func(ctx context.Context, _ assistant.Job, on func(assistant.Event)) error {
		on(assistant.Event{Text: "Ich fange an."})
		<-ctx.Done()
		return ctx.Err()
	}))
	a.beginne(`"info"`, false)
	warteBis(t, "the first words", func() (any, bool) { g := a.stand().Talk; return g, len(g.Messages) > 1 })
	if err := stockt(frist, a.gelaufen); err == nil || !strings.Contains(err.Error(), "hangs: nothing new for 400ms") || !strings.Contains(err.Error(), "Ich fange an.") {
		t.Errorf("a run that hangs: %v", err)
	}
}
