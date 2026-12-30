package vault

import (
	"reflect"
	"sync"
	"testing"
	"time"
)

// waiting: a vault of Windows Hello with the password of „a“, freshly started, whose window stays open until answer is closed. asked hears of each window.
func waiting(t *testing.T) (v *Vault, asked chan struct{}, answer chan error) {
	first := newVault(t)
	_, err := first.Init("hello")
	must(t, err)
	must(t, first.Set("a", "pw-a"))
	asked, answer = make(chan struct{}, 10), make(chan error)
	return &Vault{File: first.File, HelloSign: func(c string, create bool, k string) (string, error) {
		asked <- struct{}{}
		if err := <-answer; err != nil {
			return "", err
		}
		return fakeHello(c, create, k)
	}}, asked, answer
}

// at once: fn must not wait for the owner.
func atOnce(t *testing.T, what string, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); fn() }()
	select {
	case <-done:
	case <-time.After(2 * time.Minute): // long, for a busy computer; it would wait for good
		t.Fatalf("%s waits for the open question", what)
	}
}

func TestOpenQuestionHoldsNobodyUp(t *testing.T) {
	v, asked, answer := waiting(t)
	if v.Question() != nil || v.ToFront() || v.WillAsk() != "Windows Hello" {
		t.Error("something is asked before anybody wants a password")
	}
	var wg sync.WaitGroup
	for range 3 {
		wg.Go(func() {
			if pw, ok, err := v.Get("a"); pw != "pw-a" || !ok || err != nil {
				t.Errorf("Get = %q %v %v", pw, ok, err)
			}
		})
	}
	<-asked
	atOnce(t, "List", func() {
		if info, err := v.List(); err != nil || !reflect.DeepEqual(info, &Info{Mode: "hello", Accounts: []string{"a"}}) {
			t.Errorf("List = %+v %v", info, err)
		}
	})
	atOnce(t, "Missing", func() { v.Missing([]string{"a", "b"}) })
	atOnce(t, "WillAsk", func() {
		if q := v.WillAsk(); q != "" {
			t.Errorf("WillAsk = %q although the question is open", q)
		}
	})
	atOnce(t, "Locked", func() {
		if !v.Locked() {
			t.Error("not locked although nobody has answered")
		}
	})
	atOnce(t, "Question", func() {
		if q := v.Question(); q == nil || q.Mode != "hello" || time.Since(q.Since) < 0 {
			t.Errorf("Question = %+v", q)
		}
	})
	v.Front = func() bool { return true }
	atOnce(t, "ToFront", func() {
		if !v.ToFront() {
			t.Error("the window stays behind")
		}
	})
	close(answer)
	wg.Wait()
	if len(asked) != 0 {
		t.Error("asked again although the vault is open")
	}
	if v.Question() != nil || v.Locked() || v.ToFront() {
		t.Error("the question is still there after the answer")
	}
}

func TestQuestionGoesWhenCanceled(t *testing.T) {
	v, asked, answer := waiting(t)
	got := make(chan error)
	go func() { _, _, err := v.Get("a"); got <- err }()
	<-asked
	answer <- ErrHelloCanceled
	if err := <-got; err != ErrHelloCanceled {
		t.Errorf("Get = %v", err)
	}
	if v.Question() != nil || v.WillAsk() != "Windows Hello" {
		t.Error("after cancelling, the next one is to be asked again")
	}
}

// Two passwords saved while the question is open: neither is lost.
func TestSetWhileAsked(t *testing.T) {
	v, asked, answer := waiting(t)
	var wg sync.WaitGroup
	for _, name := range []string{"b", "c"} {
		wg.Go(func() {
			if err := v.Set(name, "pw-"+name); err != nil {
				t.Error(err)
			}
		})
	}
	<-asked
	close(answer)
	wg.Wait()
	for _, name := range []string{"a", "b", "c"} {
		if pw, _, err := v.Get(name); err != nil || pw != "pw-"+name {
			t.Errorf("Get %s = %q %v", name, pw, err)
		}
	}
}
