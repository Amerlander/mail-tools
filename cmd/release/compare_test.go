package main

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"mail-tools/internal/macapp"
)

// thin is the least that a program for the Mac consists of. seal nil: it has none, as Go leaves the one for Intel's processors.
func thin(code string, seal []byte) []byte {
	le := binary.LittleEndian
	const head = 32 + 72 + 16 + 32 // with some space for one more command
	body := append([]byte(code), make([]byte, (16-len(code)%16)%16)...)
	b := make([]byte, head, head+len(body)+len(seal))
	length := uint64(len(body) + len(seal))
	le.PutUint32(b, machoMagic)
	le.PutUint32(b[16:], 1)
	le.PutUint32(b[20:], 72)
	c := b[32:]
	le.PutUint32(c, loadSegment)
	le.PutUint32(c[4:], 72)
	copy(c[8:], "__LINKEDIT")
	le.PutUint64(c[32:], (length+1<<fatAlign-1)>>fatAlign<<fatAlign)
	le.PutUint64(c[40:], head)
	le.PutUint64(c[48:], length)
	if seal != nil {
		le.PutUint32(b[16:], 2)
		le.PutUint32(b[20:], 72+16)
		s := b[32+72:]
		le.PutUint32(s, loadSignature)
		le.PutUint32(s[4:], 16)
		le.PutUint32(s[8:], uint32(head+len(body)))
		le.PutUint32(s[12:], uint32(len(seal)))
	}
	return append(append(b, body...), seal...)
}

func seal(kinds ...uint32) []byte {
	be := binary.BigEndian
	head, body := make([]byte, 12+8*len(kinds)), []byte{}
	for i, kind := range kinds {
		length := map[uint32]int{sealSums: 100, sealNeeds: 12, sealSigner: 8}[kind]
		if length == 0 {
			length = 40
		}
		be.PutUint32(head[12+8*i:], kind)
		be.PutUint32(head[16+8*i:], uint32(len(head)+len(body)))
		blob := bytes.Repeat([]byte{7}, length)
		be.PutUint32(blob[4:], uint32(length))
		body = append(body, blob...)
	}
	be.PutUint32(head, sealMagic)
	be.PutUint32(head[4:], uint32(len(head)+len(body)))
	be.PutUint32(head[8:], uint32(len(kinds)))
	return append(append(head, body...), make([]byte, 64)...)
}

func fat(intel, arm []byte) []byte {
	const page = 1 << fatAlign
	b := binary.BigEndian.AppendUint32(nil, fatMagic)
	b = binary.BigEndian.AppendUint32(b, 2)
	second := (page + len(intel) + page - 1) / page * page
	for _, v := range []uint32{0x01000007, 3, page, uint32(len(intel)), fatAlign, 0x0100000c, 0, uint32(second), uint32(len(arm)), fatAlign} {
		b = binary.BigEndian.AppendUint32(b, v)
	}
	b = append(append(b, make([]byte, page-len(b))...), intel...)
	return append(append(b, make([]byte, second-len(b))...), arm...)
}

func TestCompareSealed(t *testing.T) {
	plain := seal(sealSums, sealNeeds, sealSigner)
	ours := fat(thin("intel code", nil), thin("arm code", seal(sealSums)))
	if err := compareSealed(fat(thin("intel code", plain), thin("arm code", plain)), ours); err != nil {
		t.Fatal(err)
	}
	const entitlements = 5
	hidden := append(slices.Clone(plain[:len(plain)-1]), 1)
	good := fat(thin("intel code", plain), thin("arm code", plain))
	for name, theirs := range map[string][]byte{
		"other code for Intel":       fat(thin("intel c0de", plain), thin("arm code", plain)),
		"other code for Apple":       fat(thin("intel code", plain), thin("arm c0de", plain)),
		"more code":                  fat(thin("intel code and some more of it", plain), thin("arm code", plain)),
		"a byte in the space":        fat(thin("intel code\x00\x01", plain), thin("arm code", plain)),
		"not sealed":                 fat(thin("intel code", nil), thin("arm code", plain)),
		"rights in the seal":         fat(thin("intel code", seal(sealSums, sealNeeds, entitlements)), thin("arm code", plain)),
		"something behind the seal":  fat(thin("intel code", hidden), thin("arm code", plain)),
		"processors the other way":   fat(thin("arm code", plain), thin("intel code", plain)),
		"something behind the file":  append(slices.Clone(good), 1),
		"something between programs": func() []byte { b := slices.Clone(good); b[100] = 1; return b }(),
		"one program only":           thin("intel code", plain),
		"empty":                      nil,
	} {
		if err := compareSealed(theirs, ours); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	for i := range good[:1<<fatAlign+200] { // no length or place in it may make the reader stumble
		if i == 60 {
			i = 1 << fatAlign // in between are only zeros
		}
		for _, v := range []byte{0xff, 0x80, 0x01} {
			b := slices.Clone(good)
			b[i] ^= v
			compareSealed(b, ours)
			compareSealed(b[:i], ours)
		}
	}
}

// With the real codesign, which only a Mac has.
func TestCompareSealedByCodesign(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("needs codesign")
	}
	dir := t.TempDir()
	source := filepath.Join(dir, "main.go")
	if err := os.WriteFile(source, []byte("package main\n\nfunc main() { println(\"hello\") }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var both [][]byte
	for _, arch := range []string{"amd64", "arm64"} {
		out := filepath.Join(dir, arch)
		cmd := exec.Command("go", "build", "-ldflags", "-s -w", "-o", out, source)
		cmd.Env = append(os.Environ(), "GOARCH="+arch, "CGO_ENABLED=0")
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, b)
		}
		b, err := os.ReadFile(out)
		if err != nil {
			t.Fatal(err)
		}
		both = append(both, b)
	}
	ours, file := fat(both[0], both[1]), filepath.Join(dir, "program")
	if err := os.WriteFile(file, ours, 0o755); err != nil {
		t.Fatal(err)
	}
	if b, err := exec.Command("codesign", "--force", "--sign", "-", file).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, b)
	}
	theirs, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := compareSealed(theirs, ours); err != nil {
		t.Fatal(err)
	}
	theirs[1<<fatAlign+0x5000] ^= 1
	if compareSealed(theirs, ours) == nil {
		t.Error("a changed program was accepted")
	}
}

type entry struct {
	name, content string
	mode          fs.FileMode
}

func pack(t *testing.T, name string, made time.Time, list ...entry) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), name)
	f, err := os.Create(file)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	z := zip.NewWriter(f)
	for _, e := range list {
		h := &zip.FileHeader{Name: e.name, Method: zip.Deflate, Modified: made}
		h.SetMode(e.mode)
		w, err := z.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(e.content))
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return file
}

func TestCompareZip(t *testing.T) {
	exe, guide := entry{"mail-tools.exe", "MZ program", 0o755}, entry{"Guide.html", "<html>", 0o644}
	now := time.Now()
	ours := pack(t, "ours.zip", now, exe, guide)
	theirs := func(list ...entry) string { return pack(t, "theirs.zip", now.Add(-time.Hour), list...) }
	if err := compare(theirs(exe, guide), ours); err != nil {
		t.Fatal(err)
	}
	for name, file := range map[string]string{
		"other program":    theirs(entry{exe.name, "MZ pr0gram", 0o755}, guide),
		"other guide":      theirs(exe, entry{guide.name, "<html><script>", 0o644}),
		"one more":         theirs(exe, guide, entry{"setup.exe", "MZ", 0o755}),
		"one twice":        theirs(exe, guide, exe),
		"one less":         theirs(exe),
		"other permission": theirs(exe, entry{guide.name, guide.content, 0o755}),
		"large seal":       theirs(exe, guide, entry{sealFile, string(make([]byte, sealMax+1)), 0o644}),
	} {
		if compare(file, ours) == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	good := theirs(exe, guide)
	b, err := os.ReadFile(good)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(good, append([]byte("#!/bin/sh\n"), b...), 0o644); err != nil { // the table of contents at the end is still found
		t.Fatal(err)
	}
	if compare(good, ours) == nil {
		t.Error("something in front: accepted")
	}
}

func TestCompareApp(t *testing.T) {
	program := filepath.ToSlash(macapp.Exe(macapp.Name))
	plain := string(seal(sealSums, sealNeeds, sealSigner))
	app := func(code string, more ...entry) []entry {
		return append([]entry{{program, string(fat(thin(code, []byte(plain)), thin("arm", []byte(plain)))), 0o755}}, more...)
	}
	ours := pack(t, "ours.zip", time.Now(), entry{program, string(fat(thin("intel", nil), thin("arm", seal(sealSums)))), 0o755})
	list := entry{sealFile, "<plist>", 0o644}
	if err := compare(pack(t, "theirs.zip", time.Now(), app("intel", list)...), ours); err != nil {
		t.Fatal(err)
	}
	if compare(pack(t, "theirs.zip", time.Now(), app("inte1", list)...), ours) == nil {
		t.Error("other program: accepted")
	}
}
