package vault

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type fakeKeys struct {
	keys    map[string][]byte
	asked   int
	refused bool
}

func (f *fakeKeys) Save(name string, key []byte) error { f.keys[name] = key; return nil }
func (f *fakeKeys) Delete(name string) error           { delete(f.keys, name); return nil }
func (f *fakeKeys) Load(name string) ([]byte, error) {
	if k, ok := f.keys[name]; ok {
		return k, nil
	}
	return nil, errors.New("missing")
}
func (f *fakeKeys) Confirm(string) error {
	f.asked++
	if f.refused {
		return errors.New("refused")
	}
	return nil
}

func TestKeychainModes(t *testing.T) {
	for mode, asks := range map[string]int{modeKeychain: 0, modeTouchID: 1} {
		ks := &fakeKeys{keys: map[string][]byte{}}
		file := filepath.Join(t.TempDir(), "vault.json")
		v := &Vault{File: file, Keys: ks}
		if _, err := v.Init(mode); err != nil {
			t.Fatal(err)
		}
		if err := v.Set("info", "geheim-ä"); err != nil {
			t.Fatal(err)
		}
		if b, _ := os.ReadFile(file); strings.Contains(string(b), "geheim") {
			t.Error("password in the file")
		}

		ks.asked = 0
		v = &Vault{File: file, Keys: ks} // the next start
		if got, want := v.WillAsk(), map[string]string{modeTouchID: "Touch ID"}[mode]; got != want {
			t.Errorf("%s: will ask %q, want %q", mode, got, want)
		}
		for range 2 {
			if p, ok, err := v.Get("info"); p != "geheim-ä" || !ok || err != nil {
				t.Fatal(p, ok, err)
			}
		}
		if ks.asked != asks {
			t.Errorf("%s: asked %d times, want %d", mode, ks.asked, asks)
		}

		ks.refused = true
		v = &Vault{File: file, Keys: ks}
		if _, _, err := v.Get("info"); (err != nil) != (mode == modeTouchID) {
			t.Errorf("%s, refused: %v", mode, err)
		}
		ks.refused, ks.keys = false, map[string][]byte{} // the file came to another Mac
		v = &Vault{File: file, Keys: ks}
		if _, _, err := v.Get("info"); err == nil {
			t.Errorf("%s: opened without its key", mode)
		}
	}
}

// Refused at the start: no vault that nobody can open, and no key left behind.
func TestTouchIDRefusedAtInit(t *testing.T) {
	ks := &fakeKeys{keys: map[string][]byte{}, refused: true}
	v := &Vault{File: filepath.Join(t.TempDir(), "vault.json"), Keys: ks}
	if _, err := v.Init(modeTouchID); err == nil || len(ks.keys) > 0 {
		t.Fatal(err, ks.keys)
	}
	if _, err := os.Stat(v.File); err == nil {
		t.Error("vault.json was made")
	}
}
