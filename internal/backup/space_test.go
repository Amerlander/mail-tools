package backup

import (
	"path/filepath"
	"testing"
)

func TestFreeSpace(t *testing.T) {
	dir := t.TempDir()
	free := FreeSpace(dir)
	if free <= 0 {
		t.Skipf("free space of %s unknown", dir)
	}
	// The folder of the backup does not exist before the first one
	if n := FreeSpace(filepath.Join(dir, "MAIL", "konto")); n <= 0 {
		t.Errorf("a folder that does not exist yet: %d", n)
	}
}
