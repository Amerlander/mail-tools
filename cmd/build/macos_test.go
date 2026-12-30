package main

import (
	"archive/zip"
	"bytes"
	"debug/macho"
	"encoding/binary"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"testing"

	"mail-tools/internal/macapp"
)

// The table of the universal file, read by the reader of the standard library. Two heads are enough for it, real programs would
// take a minute to build.
func TestUniversal(t *testing.T) {
	dir := t.TempDir()
	head := func(cpu uint32, extra int) []byte { // 64 bit, no load commands
		b := []byte{0xcf, 0xfa, 0xed, 0xfe, byte(cpu), 0, 0, byte(cpu >> 24), 0, 0, 0, 0, 2, 0, 0, 0}
		return append(append(b, make([]byte, 16)...), bytes.Repeat([]byte{7}, extra)...)
	}
	intel, arm, out := filepath.Join(dir, "x"), filepath.Join(dir, "a"), filepath.Join(dir, "out")
	os.WriteFile(intel, head(uint32(macho.CpuAmd64), 20000), 0o644)
	os.WriteFile(arm, head(uint32(macho.CpuArm64), 5), 0o644)
	if err := universal(out, intel, arm); err != nil {
		t.Fatal(err)
	}
	f, err := macho.OpenFat(out)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if len(f.Arches) != 2 || f.Arches[0].Cpu != macho.CpuAmd64 || f.Arches[1].Cpu != macho.CpuArm64 {
		t.Fatalf("%+v", f.Arches)
	}
	b, _ := os.ReadFile(out)
	for i, src := range []string{intel, arm} {
		a := f.Arches[i]
		want, _ := os.ReadFile(src)
		if a.Offset%(1<<14) != 0 || !bytes.Equal(b[a.Offset:a.Offset+a.Size], want) {
			t.Errorf("part %d at %d", i, a.Offset)
		}
	}
}

func TestIcns(t *testing.T) {
	b, err := icns()
	if err != nil || string(b[:4]) != "icns" {
		t.Fatal(err)
	}
	at := bytes.Index(b, []byte("ic10"))
	img, err := png.Decode(bytes.NewReader(b[at+8:]))
	if err != nil || img.Bounds().Dx() != 1024 {
		t.Fatal(err)
	}
	small := b[bytes.Index(b, []byte("ic04")):]
	if n := binary.BigEndian.Uint32(small[4:]); n != 8+4+4*(256+2) || string(small[8:12]) != "ARGB" || string(small[n:n+4]) != "ic05" {
		t.Error("16 pixels:", n)
	}
}

// Packed here and unpacked as an update does: the program can be started again.
func TestPack(t *testing.T) {
	dir := t.TempDir()
	app := filepath.Join(dir, macapp.Name)
	os.MkdirAll(filepath.Dir(macapp.Exe(app)), 0o755)
	os.WriteFile(macapp.Exe(app), []byte("program"), 0o755)
	os.WriteFile(filepath.Join(app, "Contents", "Info.plist"), infoPlist("v1.2.3"), 0o644)
	archive := filepath.Join(dir, "download")
	if err := pack(app, archive); err != nil {
		t.Fatal(err)
	}
	z, err := zip.OpenReader(archive)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range z.File {
		if want := map[bool]os.FileMode{true: 0o755, false: 0o644}[filepath.Base(f.Name) == "mail-tools"]; f.Mode() != want {
			t.Errorf("%s: %v", f.Name, f.Mode())
		}
	}
	z.Close()
	if err := macapp.Unpack(archive); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(macapp.Exe(archive))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if b, _ := io.ReadAll(f); string(b) != "program" {
		t.Errorf("%q", b)
	}
}
