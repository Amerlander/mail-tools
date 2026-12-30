package umzug

import (
	"os"
	"path/filepath"
	"testing"
)

func TestShortcut(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir()) // Windows may give the temporary folder as C:\Users\RUNNER~1, a shortcut has the long name
	if err != nil {
		t.Fatal(err)
	}
	menu, exe := filepath.Join(dir, "Startmenü"), filepath.Join(dir, "Jürgens Ordner", exeName)
	write(t, exe, "x")
	if to := ShortcutTarget(menu); to != "" {
		t.Fatalf("without an entry: %q", to)
	}
	for range 2 { // the second time it is there already
		if err := AddShortcut(menu, exe); err != nil {
			t.Fatal(err)
		}
	}
	if to := ShortcutTarget(menu); to != exe {
		t.Fatalf("leads to %q", to)
	}

	// another Mail-Tools keeps its entry as long as it exists
	other := filepath.Join(dir, "zwei", exeName)
	write(t, other, "x")
	if err := AddShortcut(menu, other); err != nil {
		t.Fatal(err)
	}
	if to, err := readShortcut(filepath.Join(menu, "Mail-Tools 2.lnk")); err != nil || to != other || ShortcutTarget(menu) != exe {
		t.Fatalf("%q %v", to, err)
	}
	os.Remove(exe)
	third := filepath.Join(dir, "drei", exeName)
	write(t, third, "x")
	if err := AddShortcut(menu, third); err != nil || ShortcutTarget(menu) != third {
		t.Fatalf("a dead entry stays: %v", err)
	}
}
