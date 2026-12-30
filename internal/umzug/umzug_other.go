//go:build !windows

package umzug

import "mail-tools/internal/lang"

// FindPlaces: the move exists only on Windows so far; without folders there is no offer.
func FindPlaces() Places { return Places{} }

func AddShortcut(menu, exe string) error { return lang.Error("nur unter Windows") }

func ShortcutTarget(menu string) string { return "" }
