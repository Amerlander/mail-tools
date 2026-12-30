package main

import (
	"crypto/ed25519"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"mail-tools/internal/update"
)

func newKey(t *testing.T) ed25519.PrivateKey {
	t.Helper()
	_, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func TestWrittenKey(t *testing.T) {
	key := newKey(t)
	text := written(key)
	if !regexp.MustCompile(`^([A-Z2-7]{4}-){13}[A-Z2-7]{4}$`).MatchString(text) {
		t.Fatal("not 14 groups of 4")
	}
	mistaken := strings.NewReplacer("O", "0", "I", "1", "B", "8").Replace(text)
	for _, same := range []string{text, strings.ToLower(text), strings.ReplaceAll(text, "-", ""), " " + strings.ReplaceAll(text, "-", " ") + "\r\n", mistaken} {
		if got, err := readKey(same); err != nil || !got.Equal(key) {
			t.Error("not read back:", err)
		}
	}
	for i := range text { // a slip of the pen never makes another key of it, and the message does not repeat what was typed
		if text[i] == '-' {
			continue
		}
		c := byte('A')
		if text[i] == c {
			c = 'C'
		}
		wrong := text[:i] + string(c) + text[i+1:]
		if _, err := readKey(wrong); err == nil {
			t.Errorf("place %d: accepted", i)
		} else if strings.Contains(err.Error(), wrong[:4]) {
			t.Error("the message shows the key")
		}
	}
	if _, err := readKey(text[:60]); err == nil {
		t.Error("half of it: accepted")
	}
}

func TestNextKeys(t *testing.T) {
	a, b := public(newKey(t)), public(newKey(t))
	have := []update.Key{{Name: update.MainKey, Public: a}, {Name: update.SpareKey, Public: b}}
	if stay, names, err := nextKeys(nil, ""); err != nil || len(stay) != 0 || len(names) != 2 {
		t.Error(stay, names, err)
	}
	// main gone: the spare one, which every installation knows, signs from now on
	if stay, names, err := nextKeys(have, update.MainKey); err != nil || len(stay) != 1 || stay[0].Name != update.MainKey || !stay[0].Public.Equal(b) || len(names) != 1 || names[0] != update.SpareKey {
		t.Error(stay, names, err)
	}
	if stay, names, err := nextKeys(have, update.SpareKey); err != nil || len(stay) != 1 || !stay[0].Public.Equal(a) || len(names) != 1 || names[0] != update.SpareKey {
		t.Error(stay, names, err)
	}
	for _, c := range []struct {
		have []update.Key
		lost string
	}{{have, ""}, {nil, update.MainKey}, {have, "other"}, {have[:1], update.MainKey}} {
		if _, _, err := nextKeys(c.have, c.lost); err == nil {
			t.Errorf("%v %q: accepted", c.have, c.lost)
		}
	}
}

// In a test, as with an agent, there is no terminal: no key is shown, and nothing is written.
func TestKeysNeedATerminal(t *testing.T) {
	t.Chdir(t.TempDir())
	os.MkdirAll(filepath.Dir(update.KeyFile), 0o755)
	const remarks = "# one\n# two\n"
	if err := os.WriteFile(update.KeyFile, []byte(remarks), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := newKeys(""); err == nil || !strings.Contains(err.Error(), "Terminal") {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(update.KeyFile); string(b) != remarks {
		t.Fatalf("%s", b)
	}
	if _, err := secretKey(""); err == nil {
		t.Error("asked for a key without a terminal")
	}
	main, spare := newKey(t), newKey(t)
	if err := writeKeys([]update.Key{{Name: update.MainKey, Public: public(main)}, {Name: update.SpareKey, Public: public(spare)}}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(update.KeyFile)
	if keys, err := keysInFile(); err != nil || nameOf(main, keys) != update.MainKey || nameOf(spare, keys) != update.SpareKey || !strings.HasPrefix(string(b), remarks) {
		t.Errorf("%v %s", err, b)
	}
	if err := whichKey(written(spare)); err != nil {
		t.Error(err)
	}
	if whichKey(written(newKey(t))) == nil {
		t.Error("a strange key was recognised")
	}
}
