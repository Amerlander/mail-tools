// Package guide reads the guides for new users (docs/guide). Each language has one page for Windows and the Mac, because most of what they say is the
// same. Where the two differ, both stand side by side:
//
//	<!--windows-->on your PC<!--mac on your Mac-->
//
// The words for the Mac are inside the comment, so the page as it lies in the repository is the guide for Windows.
package guide

import "regexp"

// System is what a guide is for.
type System string

const (
	Windows System = "windows"
	Mac     System = "mac"
)

var Systems = []System{Windows, Mac}

var different = regexp.MustCompile(`(?s)<!--windows-->(.*?)<!--mac(?:\s(.*?))?-->`)

// For is the page with only the words for this system.
func For(page string, s System) string {
	if s == Mac {
		return different.ReplaceAllString(page, "$2")
	}
	return different.ReplaceAllString(page, "$1")
}
