package agents

import (
	"os"
	"slices"
	"testing"
)

func (f *fixture) chosen(name, choice string) Agent {
	f.Helper()
	n := f.signed(f.s.Add(Change{Name: &name, Accounts: &[]string{"info"}, Choice: &choice})).(NewAgent)
	a, _ := f.s.Authenticate(n.Token)
	return a
}

func in(a Agent, toolset, args string) Call {
	return Call{Agent: a, Toolset: toolset, Tool: toolset + "_tool", Args: args}
}

// free approves the open request for its time, or once if it opens nothing, and says which toolsets it opened.
func (f *fixture) free() []string {
	f.Helper()
	r := f.open(1)[0]
	opened, answer := []string{}, AnswerOnce
	for _, o := range r.Opens {
		opened, answer = append(opened, o.Toolset), AnswerFree
	}
	f.signed(f.s.Answer(r.ID, answer))
	return opened
}

func (f *fixture) state(id string) AgentState {
	f.Helper()
	st, err := f.s.State()
	if err != nil {
		f.Fatal(err)
	}
	return st.Agents[slices.IndexFunc(st.Agents, func(a AgentState) bool { return a.ID == id })]
}

// What each choice lets an agent do, and how often it asks.
func TestChoices(t *testing.T) {
	changes := []string{"drafts", "rules", "sort"}

	t.Run("read", func(t *testing.T) {
		f := start(t)
		f.passkey()
		a := f.chosen("Claude Code", "read")
		for _, k := range changes {
			if h := f.how(in(a, k, "1")); h != HowRefused {
				t.Errorf("%s: %s", k, h)
			}
		}
		f.how(in(a, "read", "1"))
		if o := f.free(); !slices.Equal(o, []string{"read"}) {
			t.Errorf("opens %v", o)
		}
		if h := f.how(in(a, "read", "2")); h != HowUnlocked {
			t.Errorf("reading again: %s", h)
		}
	})

	t.Run("suggest", func(t *testing.T) {
		f := start(t)
		f.passkey()
		a := f.chosen("Claude Code", "suggest")
		f.how(in(a, "read", "1"))
		if o := f.free(); !slices.Equal(o, []string{"read"}) {
			t.Errorf("reading opens %v", o)
		}
		if h := f.how(in(a, "read", "2")); h != HowUnlocked {
			t.Errorf("reading again: %s", h)
		}
		for _, k := range changes {
			for _, args := range []string{"1", "2"} { // each on its own
				if h := f.how(in(a, k, args)); h != HowTimeout {
					t.Errorf("%s %s without asking: %s", k, args, h)
				}
				if o := f.free(); len(o) != 0 {
					t.Errorf("%s opens %v", k, o)
				}
				if h := f.how(in(a, k, args)); h != HowOnce {
					t.Errorf("%s %s approved: %s", k, args, h)
				}
			}
		}
	})

	t.Run("hour", func(t *testing.T) {
		for _, first := range []string{"read", "sort"} { // whatever it asks for first
			f := start(t)
			f.passkey()
			a := f.chosen("Claude Code", "hour")
			f.how(in(a, first, "1"))
			if o := f.free(); len(o) != len(Toolsets) {
				t.Errorf("%s opens %v", first, o)
			}
			f.later(59 * 60e9)
			for _, x := range Toolsets {
				if h := f.how(in(a, x.Key, "2")); h != HowUnlocked {
					t.Errorf("%s within the hour: %s", x.Key, h)
				}
			}
			f.later(2 * 60e9)
			for _, x := range Toolsets {
				if h := f.how(in(a, x.Key, "3")); h != HowTimeout {
					t.Errorf("%s after the hour: %s", x.Key, h)
				}
			}
		}
	})

	for _, c := range Choices {
		for _, x := range Toolsets {
			if c.Levels[x.Key].rank() < 0 {
				t.Errorf("%s says nothing about %s", c.Key, x.Key)
			}
		}
	}
	f := start(t)
	a := f.signed(f.s.Add(Change{Name: ptr("Codex"), Accounts: &[]string{"info"}})).(NewAgent)
	if c := f.state(a.ID).Choice; c != "suggest" {
		t.Errorf("without a choice: %q", c)
	}
	if _, err := f.s.Update(a.ID, Change{Choice: ptr("all")}); err == nil {
		t.Error("an unknown choice")
	}
}

// Agents from before the choices: the page finds the choice that fits or none, and nothing about their rights changes.
func TestChoiceOfExistingAgents(t *testing.T) {
	f := start(t)
	f.passkey()
	file := func(settings string) string {
		return `{"enabled": true, "agents": [{"id": "a1", "name": "Claude Code", "tokenHash": "` + hashToken(tokenPrefix+"x") +
			`", "createdAt": "2026-11-01T09:00:00Z", "connectedAt": "2026-11-01T09:00:00Z", "accounts": ["info"], ` + settings + `}]}`
	}
	for _, x := range []struct {
		settings, choice string
		levels           []Level // that apply: read, drafts, rules, sort
		apart            bool
	}{
		{`"levels": {"read": "1h"}`, "read", []Level{Hour, Off, Off, Off}, false}, // from before there was more than reading
		{`"levels": {"read": "1h", "drafts": "off", "rules": "off", "sort": "off"}`, "read", []Level{Hour, Off, Off, Off}, false},
		{`"levels": {"read": "1h", "drafts": "always", "rules": "always", "sort": "always"}`, "suggest", []Level{Hour, Always, Always, Always}, false},
		// the default until now asks twice, for reading and for changes, so it is not „Eine Stunde frei arbeiten“
		{`"levels": {"read": "1h", "drafts": "1h", "rules": "1h", "sort": "1h"}`, "", []Level{Hour, Hour, Hour, Hour}, true},
		{`"levels": {"read": "1h", "drafts": "off", "rules": "1h", "sort": "off"}`, "", []Level{Hour, Off, Hour, Off}, true}, // the step of „Nächste Schritte“ until now
		{`"levels": {"read": "always", "drafts": "off", "rules": "off", "sort": "off"}`, "", []Level{Always, Off, Off, Off}, false},
		{`"levels": {"read": "4h", "drafts": "always", "rules": "always", "sort": "always"}`, "", []Level{Hours4, Always, Always, Always}, false},
		{`"levels": {"read": "free", "drafts": "15m", "rules": "open", "sort": "nonsense"}`, "", []Level{Free, Minutes15, UntilExit, Off}, true},
		{`"noPasskey": true, "levels": {"read": "1h", "drafts": "always", "rules": "always", "sort": "always"}`, "", []Level{Free, Free, Free, Free}, false},
		{`"levels": {}`, "", []Level{Off, Off, Off, Off}, false},
	} {
		if err := os.WriteFile(f.s.agentsPath(), []byte(file(x.settings)), 0o600); err != nil {
			t.Fatal(err)
		}
		f.s.Lock("a1")
		if s := f.state("a1"); s.Choice != x.choice || s.Apart != x.apart {
			t.Errorf("%s: %q, apart %v", x.settings, s.Choice, s.Apart)
		}
		check := func(when string) {
			t.Helper()
			a, ok := f.s.Authenticate(tokenPrefix + "x")
			if !ok {
				t.Fatalf("%s: %s it no longer comes in", x.settings, when)
			}
			for i, s := range Toolsets {
				if l := a.Level(s.Key); l != x.levels[i] {
					t.Errorf("%s: %s %s is %s", x.settings, when, s.Key, l)
				}
			}
		}
		check("read")
		if b, _ := os.ReadFile(f.s.agentsPath()); string(b) != file(x.settings) {
			t.Errorf("%s: showing it changed the file", x.settings)
		}
		if o, err := f.s.Update("a1", Change{Name: ptr("Claude")}); err != nil || o.Signature != nil {
			t.Fatalf("%s: %+v %v", x.settings, o, err)
		}
		check("written again")
		if s := f.state("a1"); s.Choice != x.choice || s.Apart != x.apart {
			t.Errorf("%s: written again %q, apart %v", x.settings, s.Choice, s.Apart)
		}
	}

	// All for an hour, as before: an approval for reading still opens no changes, and the other way round
	os.WriteFile(f.s.agentsPath(), []byte(file(`"levels": {"read": "1h", "drafts": "1h", "rules": "1h", "sort": "1h"}`)), 0o600)
	a, _ := f.s.Authenticate(tokenPrefix + "x")
	f.how(in(a, "read", "1"))
	if o := f.free(); !slices.Equal(o, []string{"read", "drafts"}) {
		t.Errorf("reading opens %v", o)
	}
	if h := f.how(in(a, "sort", "1")); h != HowTimeout {
		t.Errorf("moving after an approval for reading: %s", h)
	}
	if o := f.free(); !slices.Equal(o, []string{"rules", "sort"}) {
		t.Errorf("moving opens %v", o)
	}
}

// Whatever a choice loosens needs the passkey.
func TestChoiceLoosens(t *testing.T) {
	hours := map[string]Level{"read": Hour, "drafts": Hour, "rules": Hour, "sort": Hour}
	for _, x := range []struct {
		what   string
		from   Change
		to     string
		needed bool
	}{
		{"read to suggest", Change{Choice: ptr("read")}, "suggest", true},
		{"read to hour", Change{Choice: ptr("read")}, "hour", true},
		{"suggest to hour", Change{Choice: ptr("suggest")}, "hour", true},
		{"hour to suggest", Change{Choice: ptr("hour")}, "suggest", false},
		{"hour to read", Change{Choice: ptr("hour")}, "read", false},
		{"suggest to read", Change{Choice: ptr("suggest")}, "read", false},
		{"the same", Change{Choice: ptr("hour")}, "hour", false},
		{"two approvals to one", Change{Levels: hours}, "hour", true},
		{"two approvals to suggest", Change{Levels: hours}, "suggest", false},
		{"reading asked every time", Change{Choice: ptr("read"), Levels: map[string]Level{"read": Always}}, "read", true},
		{"one looser, the others stricter", Change{Levels: map[string]Level{"read": Always, "drafts": Free, "rules": Free, "sort": Free}}, "suggest", true},
		{"without a passkey to suggest", Change{Choice: ptr("hour"), NoPasskey: ptr(true)}, "suggest", false},
	} {
		f := start(t)
		x.from.Name, x.from.Accounts = ptr("Claude Code"), &[]string{"info"}
		a := f.signed(f.s.Add(x.from)).(NewAgent)
		f.passkey()
		before, _ := os.ReadFile(f.s.agentsPath())
		o, err := f.s.Update(a.ID, Change{Choice: &x.to})
		if err != nil {
			t.Fatal(x.what, err)
		}
		if got := o.Signature != nil; got != x.needed {
			t.Errorf("%s: signature %v", x.what, got)
		}
		if now, _ := os.ReadFile(f.s.agentsPath()); x.needed && string(now) != string(before) {
			t.Errorf("%s: changed without a signature", x.what)
		}
		f.signed(o, nil)
		if s := f.state(a.ID); s.Choice != x.to || s.NoPasskey {
			t.Errorf("%s: %+v", x.what, s)
		}
	}
}

// Stricter while an hour runs: it ends at once for what is to ask every time. A single level changed makes settings of its own.
func TestLeavingAChoice(t *testing.T) {
	f := start(t)
	f.passkey()
	a := f.chosen("Claude Code", "hour")
	f.how(in(a, "read", "1"))
	f.free()
	f.signed(f.s.Update(a.ID, Change{Choice: ptr("suggest")}))
	if h := f.how(in(a, "sort", "1")); h != HowTimeout {
		t.Errorf("sort is still free: %s", h)
	}
	if h := f.how(in(a, "read", "2")); h != HowUnlocked {
		t.Errorf("reading: %s", h)
	}
	b := f.chosen("Codex", "hour")
	f.signed(f.s.Update(b.ID, Change{Levels: map[string]Level{"sort": Always}}))
	if s := f.state(b.ID); s.Choice != "" || !s.Apart {
		t.Errorf("one level changed: %+v", s)
	}
}
