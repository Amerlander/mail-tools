package backup

import "testing"

func TestMacVolume(t *testing.T) {
	for p, want := range map[string]string{
		"/Users/anna/Library/Application Support/Mail-Tools/MAIL": "", "/Volumes/Platte": "Platte", "/Volumes/Platte/Mail/2026": "Platte", "/Volumes": "",
	} {
		if got := macVolume(p); got != want {
			t.Errorf("%s: %q, want %q", p, got, want)
		}
	}
}
