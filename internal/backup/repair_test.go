package backup

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// tree: every file under dir with content and modification time (milliseconds, as recorded).
func tree(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			fi, _ := d.Info()
			out[relVon(dir, p)] = fi.ModTime().Truncate(time.Millisecond).UTC().Format(time.RFC3339Nano) + "\n" + read(t, p)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func sameTree(t *testing.T, what string, got, want map[string]string) {
	t.Helper()
	for p, c := range want {
		if got[p] != c {
			t.Errorf("%s: %s is %.80q, want %.80q", what, p, got[p], c)
		}
	}
	for p := range got {
		if _, ok := want[p]; !ok {
			t.Errorf("%s: %s is too much", what, p)
		}
	}
}

func (e *upkeepEnv) repair(p string) error {
	r, err := e.PrepareRepair("a", p)
	if err != nil {
		return err
	}
	return r.Apply()
}

func TestRepairFromCopy(t *testing.T) {
	e := newUpkeep(t)
	p := e.save("INBOX", "eins@x", "Eins", true)
	other := e.save("INBOX", "zwei@x", "Zwei", true)
	e.SetCopyDir(e.dir)
	e.Idle()
	src := e.eml(e.root, p)
	folder := filepath.Dir(src)
	md := strings.TrimSuffix(src, ".eml") + ".md"
	backup, second := tree(t, e.root), tree(t, filepath.Join(e.dir, "a"))
	for _, c := range []struct {
		name, kind string
		harm       func()
	}{
		{"damaged", KindDamaged, func() { damage(t, src) }},
		{"changed", KindChanged, func() {
			os.WriteFile(src, []byte(read(t, src)+"von Hand\r\n"), 0o644)
			later := time.Now().Add(time.Hour)
			os.Chtimes(src, later, later)
		}},
		{"one file missing", KindMissing, func() { os.Remove(md) }},
		{"two files", KindDamaged, func() { damage(t, src); os.Remove(md) }},
		{"folder missing", KindMissing, func() { os.RemoveAll(folder) }},
	} {
		c.harm()
		if f := one(t, e.runNow(true)); f.Kind != c.kind || f.Copy == "" {
			t.Fatalf("%s: %+v", c.name, f)
		}
		if err := e.repair(p); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if st := e.status(); len(st.Check.Findings) != 0 { // at once, without another check
			t.Errorf("%s: still on the list: %+v", c.name, st.Check.Findings)
		}
		e.Idle()
		sameTree(t, c.name, tree(t, e.root), backup)
		sameTree(t, c.name+", second copy", tree(t, filepath.Join(e.dir, "a")), second)
		if st := e.runNow(true); len(st.Check.Findings) != 0 || st.Copy.Pending != 0 || st.Copy.Held != 0 {
			t.Errorf("%s: next check: %+v", c.name, st)
		}
	}
	if err := e.repair(other); err == nil {
		t.Error("repaired a mail that is not on the list")
	}
}

// Nothing is written unless everything needed is intact in the copy.
func TestRepairRefused(t *testing.T) {
	e := newUpkeep(t)
	p := e.save("INBOX", "eins@x", "Eins", true)
	e.SetCopyDir(e.dir)
	e.Idle()
	src := e.eml(e.root, p)
	md := strings.TrimSuffix(src, ".eml") + ".md"
	damage(t, src)
	os.Remove(md)
	one(t, e.runNow(true))
	before := tree(t, e.root)
	refused := func(what, text string) {
		t.Helper()
		if err := e.repair(p); err == nil || !strings.Contains(err.Error(), text) {
			t.Errorf("%s: %v", what, err)
		}
		e.Idle()
		sameTree(t, what, tree(t, e.root), before)
		one(t, e.status())
	}

	away := e.dir + "-weg"
	if err := os.Rename(e.dir, away); err != nil {
		t.Fatal(err)
	}
	refused("copy out of reach", "nicht erreichbar")
	if err := os.Rename(away, e.dir); err != nil {
		t.Fatal(err)
	}

	// The copy went bad since the check: one of the two files is intact, the other is not
	dst := e.eml(filepath.Join(e.dir, "a"), p)
	intact := read(t, dst)
	damage(t, dst)
	refused("copy damaged", "keine unversehrte Fassung")
	os.WriteFile(dst, []byte(intact), 0o644)

	// Writing fails for the second file: the first is not replaced either, and nothing is left behind
	if err := os.Mkdir(md+".mt-tmp", 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(md+".mt-tmp", "x"), "x")
	before = tree(t, e.root)
	refused("cannot write", "noch wie zuvor")
	os.RemoveAll(md + ".mt-tmp")

	if err := e.repair(p); err != nil || read(t, src) != intact {
		t.Errorf("in the end: %v", err)
	}
}
