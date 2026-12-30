package guide

import "testing"

func TestFor(t *testing.T) {
	const page = "On your <!--windows-->PC<!--mac Mac-->.<!--windows-->\n<p>More info</p><!--mac-->\n<!--windows--><!--mac\n<p>Done</p>-->"
	for s, want := range map[System]string{Windows: "On your PC.\n<p>More info</p>\n", Mac: "On your Mac.\n<p>Done</p>"} {
		if got := For(page, s); got != want {
			t.Errorf("%s: %q", s, got)
		}
	}
}
