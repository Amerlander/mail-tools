package update

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"os"
	"strings"
	"testing"
)

// Whoever has taken over the account on GitHub can put any file and any text there, also what was signed once. None of it is installed, unpacked
// or started, the page says why, and nothing leads to what they wrote there. A right one is installed afterwards.
func TestForgedReleaseIsNotInstalled(t *testing.T) {
	const evil = "MZ evil program"
	for name, c := range map[string]struct {
		forge     func(*fakeGitHub)
		downloads int32 // what is refused by its signature alone is not even downloaded
		text      string
	}{
		"no signature":    {func(g *fakeGitHub) { g.signature = nil }, 0, "nicht unterschrieben"},
		"empty signature": {func(g *fakeGitHub) { g.signature = func([]byte) []byte { return nil } }, 0, "nicht unterschrieben"},
		"not a signature": {func(g *fakeGitHub) { g.signature = func([]byte) []byte { return []byte("<html>") } }, 0, "Unterschrift stimmt nicht"},
		"key of somebody else": {func(g *fakeGitHub) {
			g.file = evil
			g.signature = func([]byte) []byte { return Sign(g.manifest(g.tag), stranger) }
		}, 0, "Unterschrift stimmt nicht"},
		"sum changed after signing": {func(g *fakeGitHub) {
			g.swapped = evil
			g.signature = func(signed []byte) []byte {
				return bytes.Replace(signed, []byte(sumOf(g.file)), []byte(sumOf(evil)), 1)
			}
		}, 0, "Unterschrift stimmt nicht"},
		"line added after signing": {func(g *fakeGitHub) {
			g.swapped = evil
			g.signature = func(signed []byte) []byte { return append([]byte(sumOf(evil)+"  "+g.asset+"\n"), signed...) }
		}, 0, "Unterschrift stimmt nicht"},
		"file swapped": {func(g *fakeGitHub) { g.swapped = evil }, 1, "passt nicht zur Unterschrift"},
		"an older version as a new one": {func(g *fakeGitHub) {
			g.signature = func([]byte) []byte { return Sign(g.manifest("v1.0.5"), testKey) }
		}, 0, "anderen Version"},
		"for another system": {func(g *fakeGitHub) {
			g.signature = func([]byte) []byte {
				return Sign(Manifest(g.tag, map[string]string{"mail-tools-windows-arm64.exe": sumOf(g.file)}), testKey)
			}
		}, 0, "nicht für diese Datei"},
	} {
		t.Run(name, func(t *testing.T) {
			g := newGitHub(t)
			c.forge(g)
			u := newUpdater(t, g)
			u.Unpack = func(string) error { t.Error("unpacked"); return nil }
			u.Verify = func(string, string) error { t.Error("started"); return nil }
			if err := u.CheckNow(context.Background()); err != nil {
				t.Fatal(err)
			}
			st := waitFor(t, u, Failed)
			if !strings.Contains(st.Error, c.text) || !strings.HasPrefix(st.Error, "Das Update ließ sich nicht installieren: ") || st.Latest != g.tag {
				t.Errorf("%+v", st)
			}
			if c.downloads == 0 && (st.Page != "" || u.Install() == nil) {
				t.Errorf("still offered: %+v", st)
			}
			if content(t, u) != "MZ old program" || g.downloads.Load() != c.downloads {
				t.Errorf("%q, %d downloads", content(t, u), g.downloads.Load())
			}
			onlyFiles(t, u, "mail-tools.exe")

			g.swapped, g.file, g.signature = "", "MZ new program", func(signed []byte) []byte { return signed }
			u.Unpack, u.Verify = nil, nil
			u.Check(context.Background())
			if err := u.Install(); err != nil {
				t.Fatal(err)
			}
			if st := waitFor(t, u, Installed); st.Page == "" || content(t, u) != "MZ new program" {
				t.Fatalf("%+v", st)
			}
		})
	}
}

// A program without keys installs nothing: a mistake there must not open the door.
func TestNoKeysNoUpdate(t *testing.T) {
	u := newUpdater(t, newGitHub(t))
	u.Keys = nil
	u.CheckNow(context.Background())
	waitFor(t, u, Failed)
	if content(t, u) != "MZ old program" {
		t.Fatal("installed")
	}
}

// With the main key lost or stolen, a release signed with the spare one still arrives.
func TestSpareKey(t *testing.T) {
	g := newGitHub(t)
	g.signature = func([]byte) []byte { return Sign(g.manifest(g.tag), stranger) }
	u := newUpdater(t, g)
	u.Keys = append([]Key{}, testKeys[0], Key{SpareKey, stranger.Public().(ed25519.PublicKey)})
	u.CheckNow(context.Background())
	waitFor(t, u, Installed)
}

// The version of a release must be exactly that of the signature, and what is signed is the text to its last byte.
func TestSignedSum(t *testing.T) {
	sum := strings.Repeat("ab", 32)
	signed := Sign(Manifest("v1.2.3", map[string]string{"b.zip": sum, "a.exe": sum}), testKey)
	if !strings.HasPrefix(string(signed), "Mail-Tools release v1.2.3\n"+sum+"  a.exe\n"+sum+"  b.zip\nsignature ") {
		t.Fatalf("%s", signed)
	}
	if got, err := SignedSum(signed, testKeys, "v1.2.3", "a.exe"); err != nil || got != sum {
		t.Fatal(got, err)
	}
	for _, c := range [][2]string{{"v1.2.30", "a.exe"}, {"v1.2", "a.exe"}, {"v1.2.3", "a"}, {"v1.2.3", ""}} {
		if got, err := SignedSum(signed, testKeys, c[0], c[1]); err == nil {
			t.Errorf("%v: %s", c, got)
		}
	}
	for i := range len(signed) - 1 { // the line end after the signature may be missing
		spoiled := bytes.Clone(signed)
		spoiled[i] ^= 1
		if _, err := SignedSum(spoiled, testKeys, "v1.2.3", "a.exe"); err == nil && !sameSignature(spoiled, signed) {
			t.Fatalf("byte %d", i)
		}
	}
}

// Base64 has unused bits at its end, so two spellings may be the same signature.
func sameSignature(a, b []byte) bool {
	of := func(s []byte) string {
		_, text, _ := strings.Cut(strings.TrimSpace(string(s)), "signature ")
		raw, _ := base64.StdEncoding.DecodeString(text)
		return string(raw)
	}
	return of(a) == of(b)
}

func TestKeyFile(t *testing.T) {
	if _, err := ParseKeys(keyText); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile("release-keys.txt")
	if err != nil || string(b) != keyText {
		t.Fatal("KeyFile", err)
	}
	good := base64.StdEncoding.EncodeToString(testKeys[0].Public)
	for _, text := range []string{"main", "main x", "main " + good[:20], "other " + good, "main " + good + "\nspare " + good, "main " + good + "\nmain " + good} {
		if keys, err := ParseKeys(text); err == nil {
			t.Errorf("%q: %v", text, keys)
		}
	}
	if keys, err := ParseKeys("# remark\n\nmain " + good + "\n"); err != nil || len(keys) != 1 || !keys[0].Public.Equal(testKeys[0].Public) {
		t.Error(keys, err)
	}
}
