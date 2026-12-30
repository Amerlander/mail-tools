package sendercheck

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func (w *world) get(s *Store, mail string) (Kept, bool) {
	w.Helper()
	k, ok, err := s.Get([]byte(mail))
	if err != nil {
		w.Fatal(err)
	}
	return k, ok
}

func TestStore(t *testing.T) {
	w := newWorld(t)
	file := filepath.Join(t.TempDir(), "data", FileName)
	mail := w.sign(plain, "s1", "bank.example")
	check := func(m string) Result {
		t.Helper()
		r, err := Open(file).Check(context.Background(), New(w.lookup), []byte(m))
		if err != nil {
			t.Fatal(err)
		}
		return r
	}

	w.fail = errors.New("no network")
	w.want("disturbed", check(mail), Unchecked, NoDNS)
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("a disturbed DNS left something in the file")
	}
	w.fail = nil
	w.want("next run", check(mail), Confirmed, "")

	w.asked = nil
	w.want("kept", check(mail), Confirmed, "")
	if len(w.asked) > 0 {
		t.Errorf("asked again: %v", w.asked)
	}
	head, _, _ := strings.Cut(mail, "\r\n\r\n")
	for what, m := range map[string]string{"head": head + "\r\n\r\n", "head without the empty line": head + "\r\n", "head with \\n": strings.ReplaceAll(head, "\r\n", "\n") + "\n\n"} {
		k, ok := w.get(Open(file), m)
		if !ok || k.State != Confirmed || k.Domain != "bank.example" || len(k.Covers) != 2 || k.Day != time.Now().Format(time.DateOnly) {
			t.Errorf("%s: %+v %v", what, k, ok)
		}
	}
	if _, ok := w.get(Open(file), strings.Replace(mail, "10:00:00", "10:00:01", 1)); ok {
		t.Error("a second delivery has the result of the first")
	}
	b, _ := os.ReadFile(file)
	for _, s := range []string{"@", "info", "erika", "privat", "Kontoauszug", "https"} {
		if strings.Contains(string(b), s) {
			t.Errorf("%q is in the file: %s", s, b)
		}
	}

	// a mail confirmed once stays so, a missing key can still turn into a confirmation
	s := Open(file)
	if err := s.Put([]byte(mail), Result{State: Unchecked, Reason: NoKey}); err != nil {
		t.Fatal(err)
	}
	if k, _ := w.get(s, mail); k.State != Confirmed {
		t.Errorf("confirmed, then without a key: %+v", k)
	}
	other := "X: 1\r\n" + mail
	for _, r := range []Result{{State: Unchecked, Reason: NoKey}, {State: Unchecked, Reason: NoKey}, {State: Confirmed, Domain: "bank.example"}} {
		if err := s.Put([]byte(other), r); err != nil {
			t.Fatal(err)
		}
	}
	if k, _ := w.get(Open(file), other); k.State != Confirmed {
		t.Errorf("without a key, then confirmed: %+v", k)
	}
	b, _ = os.ReadFile(file)
	if n := strings.Count(string(b), "\n"); n != 3 {
		t.Errorf("%d lines:\n%s", n, b)
	}
}

func TestStoreAfterCrash(t *testing.T) {
	w := newWorld(t)
	file := filepath.Join(t.TempDir(), FileName)
	r := Result{State: Confirmed, Domain: "bank.example"}
	mail := func(i int) string { return fmt.Sprintf("X: %d\r\n%s", i, plain) }
	put := func(s *Store, i int) {
		t.Helper()
		if err := s.Put([]byte(mail(i)), r); err != nil {
			t.Fatal(err)
		}
	}
	open := Open(file) // of another run, which goes on
	put(open, 1)
	put(open, 2)
	b, _ := os.ReadFile(file)
	for cut := 1; cut < len(b)/2; cut += 7 { // the second line written only in part
		if err := os.WriteFile(file, b[:len(b)-cut], 0o600); err != nil {
			t.Fatal(err)
		}
		s := Open(file)
		if _, ok := w.get(s, mail(1)); !ok {
			t.Fatalf("cut %d: the first line is lost", cut)
		}
		put(s, 3)
		for _, i := range []int{1, 3} {
			if _, ok := w.get(Open(file), mail(i)); !ok {
				t.Errorf("cut %d: line %d is lost", cut, i)
			}
		}
	}
	if err := os.WriteFile(file, append(append([]byte("\x00\x00\x00\nnull\n{}\n[1]\n"), b...), "{\"hash\":"...), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := w.get(Open(file), mail(2)); !ok {
		t.Error("nothing is read beside damaged lines")
	}
	os.Remove(file)
	if _, ok := w.get(open, mail(1)); ok {
		t.Error("the file is gone, its results are not")
	}
}

func TestTwoRunsAtOnce(t *testing.T) {
	w := newWorld(t)
	file := filepath.Join(t.TempDir(), FileName)
	mail := func(run, i int) []byte { return fmt.Appendf(nil, "X: %d-%d\r\n%s", run, i, plain) }
	stores := []*Store{Open(file), Open(file), Open(file)}
	const each = 100
	var wg sync.WaitGroup
	for run, s := range stores {
		wg.Go(func() {
			for i := range each {
				if err := s.Put(mail(run, i), Result{State: Unconfirmed, Reason: Broken}); err != nil {
					t.Error(err)
				}
			}
		})
	}
	wg.Wait()
	for at, s := range append(stores, Open(file)) {
		for run := range stores {
			for i := range each {
				if k, ok := w.get(s, string(mail(run, i))); !ok || k.Reason != Broken {
					t.Fatalf("store %d misses mail %d-%d: %+v", at, run, i, k)
				}
			}
		}
	}
}
