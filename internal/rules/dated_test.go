package rules

import (
	"testing"
	"time"
)

func TestDated(t *testing.T) {
	const day = 24 * time.Hour
	for _, c := range []struct {
		when        string
		ahead, back time.Duration
		want        bool
	}{
		{`{ "datedAhead": "24h" }`, day, 0, false},
		{`{ "datedAhead": "24h" }`, day + time.Second, 0, true},
		{`{ "datedAhead": "24h" }`, 0, 30 * day, false},
		{`{ "datedBack": "7d" }`, 0, 7 * day, false},
		{`{ "datedBack": "7d" }`, 0, 7*day + time.Second, true},
		{`{ "datedBack": "7d" }`, 30 * day, 0, false},
		{`{ "datedAhead": "24h" }`, 0, 0, false}, // it fits, or nobody knows
		{`{ "datedBack": "7d" }`, 0, 0, false},
		{`{ "any": [{ "datedAhead": "2d" }, { "datedBack": "2d" }] }`, 0, 3 * day, true},
	} {
		if got := when(t, c.when).Matches(&Message{Ahead: c.ahead, Back: c.back}); got != c.want {
			t.Errorf("%s with %s and %s: %v", c.when, c.ahead, c.back, got)
		}
	}
	for s, want := range map[string][2]time.Duration{"+3d": {3 * day, 0}, "-30d": {0, 30 * day}, "+90m": {90 * time.Minute, 0}} {
		if ahead, back, err := ParseDated(s); err != nil || [2]time.Duration{ahead, back} != want {
			t.Errorf("%s: %s %s %v", s, ahead, back, err)
		}
	}
	for _, s := range []string{"", "3d", "+", "-0d", "+-3d", "3d ago"} {
		if _, _, err := ParseDated(s); err == nil {
			t.Errorf("%q is one", s)
		}
	}
	if m := (Case{Dated: "-30d"}).Message(); m.Back != 30*day || m.Ahead != 0 {
		t.Errorf("a case: %s %s", m.Ahead, m.Back)
	}
}
