//go:build !windows && !darwin

package filetext

import "errors"

// newOCR: only Windows and macOS bring text recognition along.
func newOCR() (recognizer, error) { return nil, errors.New("keine Texterkennung") }
