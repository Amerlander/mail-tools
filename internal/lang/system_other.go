//go:build !windows && !darwin

package lang

import (
	"cmp"
	"os"
)

func system() string {
	return cmp.Or(os.Getenv("LC_ALL"), os.Getenv("LC_MESSAGES"), os.Getenv("LANG"))
}
