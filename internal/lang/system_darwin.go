package lang

import (
	"os/exec"
	"strings"
)

// system: the first of the preferred languages. The answer is a list in lines: ( "de-DE", "en-DE" )
func system() string {
	out, err := exec.Command("/usr/bin/defaults", "read", "-g", "AppleLanguages").Output()
	if err != nil {
		return ""
	}
	first, _, _ := strings.Cut(strings.TrimLeft(string(out), "( \n\t"), "\n")
	return strings.Trim(first, `", `)
}
