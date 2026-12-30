package desktop

import (
	"errors"
	"testing"

	"golang.org/x/sys/windows/registry"
)

// After a move the start with Windows names the new place, but only if it named the old one. Under a name of its own in the
// registry, so that the real entry stays untouched.
func TestAutostartMove(t *testing.T) {
	runWert = "Mail-Tools-Test"
	entry := func() string {
		k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE)
		if errors.Is(err, registry.ErrNotExist) {
			return "" // an account in which nothing has ever started with Windows
		}
		if err != nil {
			t.Fatal(err)
		}
		defer k.Close()
		v, _, _ := k.GetStringValue(runWert)
		return v
	}
	old, other := &Autostart{exe: `C:\Downloads\mail-tools.exe`}, &Autostart{exe: `C:\Anderes\mail-tools.exe`}
	t.Cleanup(func() { old.Set(false) })

	const exe = `C:\Mail-Tools\mail-tools.exe`
	if err := old.Move(exe); err != nil || entry() != "" {
		t.Fatalf("off, now %q %v", entry(), err)
	}
	other.Set(true)
	if err := old.Move(exe); err != nil || entry() != other.Befehl() {
		t.Fatalf("another program's entry, now %q %v", entry(), err)
	}
	old.Set(true)
	if err := old.Move(exe); err != nil || entry() != (&Autostart{exe: exe}).Befehl() {
		t.Fatalf("on, now %q %v", entry(), err)
	}
}
