// texts: which texts of Mail-Tools have no English one yet, and what the catalogs hold for nothing (internal/lang).
//
//	go run ./cmd/texts
//
// lists them, in the folder of the repository, and fails if there are any.
package main

import (
	"fmt"
	"os"

	mailtools "mail-tools"
	"mail-tools/internal/lang/langcheck"
)

func main() {
	pages, err := mailtools.CheckTexts()
	if err != nil {
		fail(err)
	}
	source, err := langcheck.Go(".")
	if err != nil {
		fail(err)
	}
	bad := false
	for _, p := range []struct {
		title string
		list  []string
	}{
		{"packages/ui/en.json lacks", pages.Missing}, {"packages/ui/en.json has for nothing", pages.Unused}, {"packages/ui/en.json has wrong", pages.Wrong},
		{"internal/lang/en.json lacks", source.Missing}, {"internal/lang/en.json has for nothing", source.Unused}, {"internal/lang/en.json has wrong", source.Wrong},
	} {
		if len(p.list) > 0 {
			bad = true
			fmt.Printf("%s (%d):\n", p.title, len(p.list))
			for _, t := range p.list {
				fmt.Println("  " + t)
			}
		}
	}
	if bad {
		os.Exit(1)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}
