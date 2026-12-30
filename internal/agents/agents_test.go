package agents

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"mail-tools/internal/agents/agentstest"
	"mail-tools/internal/rules"
)

const origin = "http://localhost:4780"

type fixture struct {
	*testing.T
	s   *Service
	key *agentstest.Key

	mu      sync.Mutex
	now     time.Time
	notices []Notice
}

func (f *fixture) clock() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.now
}

func (f *fixture) later(d time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.now = f.now.Add(d)
}

// start: switched on, without a passkey.
func start(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{T: t, now: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC), key: agentstest.New(t, origin)}
	f.s = New(Config{Dir: t.TempDir(), Origin: origin, Now: f.clock, Wait: 5 * time.Second, Settle: time.Millisecond,
		Notify: func(n Notice) { f.mu.Lock(); defer f.mu.Unlock(); f.notices = append(f.notices, n) }})
	if err := f.s.SetEnabled(true); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *fixture) passkey() {
	f.Helper()
	o, err := f.s.AddPasskey()
	if err != nil || o.Signature == nil || !o.Signature.Create {
		f.Fatalf("AddPasskey: %+v, %v", o, err)
	}
	if _, err := f.s.Complete(o.Signature.ID, f.key.Create(f, o.Signature.PublicKey)); err != nil {
		f.Fatal(err)
	}
}

// signed carries out what may need a signature.
func (f *fixture) signed(o Outcome, err error) any {
	f.Helper()
	if err != nil {
		f.Fatal(err)
	}
	if o.Signature != nil {
		if o, err = f.s.Complete(o.Signature.ID, f.key.Sign(f, o.Signature.PublicKey)); err != nil {
			f.Fatal(err)
		}
	}
	return o.Value
}

func ptr[T any](v T) *T { return &v }

func (f *fixture) agent(name string, level Level) Agent {
	f.Helper()
	n := f.signed(f.s.Add(Change{Name: &name, Accounts: &[]string{"info"}, Levels: map[string]Level{"read": level, "drafts": Hour, "rules": Hour, "sort": Hour}})).(NewAgent)
	a, ok := f.s.Authenticate(n.Token)
	if !ok || a.ID != n.ID {
		f.Fatal("the new token does not open")
	}
	return a
}

type answer struct {
	g   *Grant
	err error
}

func call(a Agent, args string) Call {
	return Call{Agent: a, Toolset: "read", Tool: "search_mails", Args: args, Title: "In deinen Mails suchen?"}
}

func (f *fixture) ask(c Call) chan answer {
	ch := make(chan answer, 1)
	go func() { g, err := f.s.Ask(context.Background(), c); ch <- answer{g, err} }()
	return ch
}

// request waits until so many are open.
func (f *fixture) open(n int) []RequestState {
	f.Helper()
	for range 500 {
		if r := f.s.Requests(); len(r) == n {
			return r
		}
		time.Sleep(2 * time.Millisecond)
	}
	f.Fatalf("not %d open requests but %+v", n, f.s.Requests())
	return nil
}

// noticed waits until so many notices were sent: each comes from a goroutine of its own, so it can be later than its request.
func (f *fixture) noticed(n int) []Notice {
	f.Helper()
	var got []Notice
	for range 500 {
		f.mu.Lock()
		got = append([]Notice(nil), f.notices...)
		f.mu.Unlock()
		if len(got) == n {
			return got
		}
		time.Sleep(2 * time.Millisecond)
	}
	f.Fatalf("not %d notices but %+v", n, got)
	return nil
}

func (f *fixture) how(c Call) string {
	f.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	g, err := f.s.Ask(ctx, c)
	if err != nil {
		return HowOf(err)
	}
	return g.How
}

func TestUnlock(t *testing.T) {
	f := start(t)
	f.passkey()
	a, b := f.agent("Claude Code", Hour), f.agent("Codex", Hour)

	ch := f.ask(call(a, "1"))
	r := f.open(1)[0]
	if r.Agent != "Claude Code" || !r.Waiting || len(r.Opens) != 2 || r.Opens[0] != (Opens{"read", "Suchen und lesen", Hour}) || r.Opens[1] != (Opens{"drafts", "Entwürfe", Hour}) {
		t.Fatalf("request: %+v", r)
	}
	if n := f.noticed(1); n[0].Title != "Claude Code fragt" {
		t.Errorf("notices: %+v", n)
	}
	f.signed(f.s.Answer(r.ID, AnswerFree))
	if x := <-ch; x.err != nil || x.g.How != HowUnlock {
		t.Fatalf("after the approval: %+v", x)
	}
	if h := f.how(call(a, "2")); h != HowUnlocked {
		t.Errorf("another call within the hour: %s", h)
	}
	if h := f.how(call(b, "2")); h != HowTimeout {
		t.Errorf("another agent is let through: %s", h)
	}
	f.later(59 * time.Minute)
	if h := f.how(call(a, "3")); h != HowUnlocked {
		t.Errorf("after 59 minutes: %s", h)
	}
	f.later(2 * time.Minute)
	if h := f.how(call(a, "3")); h != HowTimeout {
		t.Errorf("after 61 minutes: %s", h)
	}
}

func TestLockOffRemove(t *testing.T) {
	f := start(t)
	f.passkey()
	name, accounts := "Claude Code", []string{"info"}
	n := f.signed(f.s.Add(Change{Name: &name, Accounts: &accounts, Levels: map[string]Level{"read": UntilExit}})).(NewAgent)
	a, _ := f.s.Authenticate(n.Token)
	unlock := func() {
		t.Helper()
		ch := f.ask(call(a, "x"))
		f.signed(f.s.Answer(f.open(1)[0].ID, AnswerFree))
		if x := <-ch; x.err != nil {
			t.Fatal(x.err)
		}
		f.later(48 * time.Hour)
		if h := f.how(call(a, "y")); h != HowUnlocked {
			t.Fatalf("until Mail-Tools closes: %s", h)
		}
	}
	unlock()
	f.s.Lock(a.ID)
	if h := f.how(call(a, "x")); h != HowTimeout {
		t.Errorf("after locking: %s", h)
	}
	f.s.SetEnabled(false)
	if len(f.s.Requests()) != 0 {
		t.Error("switching off leaves requests open")
	}
	f.s.SetEnabled(true)

	unlock()
	ch := f.ask(Call{Agent: a, Toolset: "read", Tool: "t", Args: "z"})
	if x := <-ch; x.err != nil {
		t.Fatal(x.err)
	}
	f.s.SetEnabled(false)
	if _, err := f.s.Ask(context.Background(), call(a, "x")); err != errOff {
		t.Errorf("switched off: %v", err)
	}
	f.s.SetEnabled(true)
	ch = f.ask(call(a, "x")) // the unlock is gone, too
	f.open(1)
	if err := f.s.Remove(a.ID); err != nil {
		t.Fatal(err)
	}
	if x := <-ch; x.err != errRemoved {
		t.Errorf("waiting while removed: %v", x.err)
	}
	if _, ok := f.s.Authenticate(n.Token); ok {
		t.Error("the token of a removed agent still opens")
	}
	if err := f.s.Allowed(a.ID, "read"); err != errRemoved {
		t.Errorf("a result after the removal: %v", err)
	}
	b, _ := os.ReadFile(filepath.Join(f.s.c.Dir, "agents.json"))
	if strings.Contains(string(b), n.Token) {
		t.Error("the token is in the file")
	}
}

func TestOnce(t *testing.T) {
	f := start(t)
	f.passkey()
	a := f.agent("Claude Code", Always)

	first, joined := f.ask(call(a, "1")), f.ask(call(a, "1"))
	f.open(1)
	time.Sleep(20 * time.Millisecond) // both wait
	r := f.open(1)[0]
	if len(r.Opens) != 0 {
		t.Errorf("a passkey every time opens something: %+v", r.Opens)
	}
	if _, err := f.s.Answer(r.ID, AnswerFree); err == nil {
		t.Error("a free time for a toolset that asks every time")
	}
	f.signed(f.s.Answer(r.ID, AnswerOnce))
	runs := 0
	for _, ch := range []chan answer{first, joined} {
		x := <-ch
		if x.err != nil || x.g.How != HowOnce {
			t.Fatalf("%+v", x)
		}
		if x.g.Do(func() any { runs++; return runs }) != 1 {
			t.Error("one approval, two runs")
		}
	}
	if h := f.how(call(a, "1")); h != HowTimeout { // leaves the request open, nobody waits
		t.Errorf("the same again: %s", h)
	}

	// approved after the call had given up: kept for exactly this request, once, for 15 minutes
	f.signed(f.s.Answer(f.open(1)[0].ID, AnswerOnce))
	if h := f.how(call(a, "2")); h != HowTimeout {
		t.Errorf("another request: %s", h)
	}
	if h := f.how(call(a, "1")); h != HowOnce {
		t.Errorf("the approved one: %s", h)
	}
	if h := f.how(call(a, "1")); h != HowTimeout {
		t.Errorf("the approved one again: %s", h)
	}
	f.s.Answer(f.open(2)[0].ID, AnswerDeny)
	f.signed(f.s.Answer(f.open(1)[0].ID, AnswerOnce))
	f.later(16 * time.Minute)
	if h := f.how(call(a, "1")); h != HowTimeout {
		t.Errorf("after 16 minutes: %s", h)
	}
}

func TestDeny(t *testing.T) {
	f := start(t)
	f.passkey()
	a := f.agent("Claude Code", Hour)
	ch := f.ask(call(a, "1"))
	if o, err := f.s.Answer(f.open(1)[0].ID, AnswerDeny); err != nil || o.Signature != nil {
		t.Fatalf("saying no needs nothing: %+v %v", o, err)
	}
	if x := <-ch; x.err != errDenied {
		t.Errorf("%v", x.err)
	}
}

// What the owner says when declining reaches the agent, also one that no longer waits, and with „all“ in every request of it.
func TestDenyWithNote(t *testing.T) {
	f := start(t)
	f.passkey()
	a, b := f.agent("Claude Code", Hour), f.agent("Codex", Hour)
	const why = "Der Verein hat ein eigenes Postfach."
	told := func(what string, err error) {
		t.Helper()
		var e *Error
		if !errors.As(err, &e) || e.Note != why || HowOf(err) != HowDenied {
			t.Errorf("%s: %+v", what, err)
		}
	}
	f.how(call(a, "late")) // gave up waiting
	waiting, other := f.ask(call(a, "1")), f.ask(call(b, "1"))
	rs := f.open(3)
	if err := f.s.Deny(rs[0].ID, strings.Repeat("ü", noteMax+1), true); err == nil {
		t.Error("a note without end")
	}
	if err := f.s.Deny(rs[0].ID, " "+why+"\r\n", true); err != nil {
		t.Fatal(err)
	}
	told("waiting", (<-waiting).err)
	_, err := f.s.Ask(context.Background(), call(a, "late"))
	told("the next try", err)
	if h := f.how(call(a, "late")); h != HowTimeout {
		t.Errorf("heard once, and asked for again: %s", h)
	}
	for _, r := range f.open(2) {
		f.s.Answer(r.ID, AnswerDeny)
	}
	if x := <-other; x.err != errDenied {
		t.Errorf("the other agent: %v", x.err)
	}
	if err := f.s.Deny(rs[0].ID, why, false); err != errAnswered {
		t.Errorf("answered twice: %v", err)
	}
}

// Several requests at once are one notice that says how many, and it is taken back once none is left.
func TestNotices(t *testing.T) {
	f := start(t)
	f.passkey()
	f.s.c.Settle = 100 * time.Millisecond
	a := f.agent("Claude Code", Hour)
	for _, x := range []string{"1", "2", "3"} {
		f.ask(call(a, x))
	}
	rs := f.open(3)
	if n := f.noticed(1)[0]; n.Title != "Claude Code fragt" || n.Open != 3 || !strings.HasPrefix(n.Text, "3 Anfragen warten auf dich.") {
		t.Errorf("%+v", n)
	}
	f.s.Deny(rs[0].ID, "", false)
	f.s.Deny(rs[1].ID, "", false)
	time.Sleep(20 * time.Millisecond)
	f.noticed(1) // one is left
	f.s.Deny(rs[2].ID, "", false)
	if n := f.noticed(2)[1]; n != (Notice{}) {
		t.Errorf("not taken back: %+v", n)
	}
	f.later(time.Minute)
	f.ask(call(a, "4"))
	f.ask(call(f.agent("Codex", Hour), "4"))
	if n := f.noticed(3)[2]; n.Title != "Agenten fragen" || n.Open != 2 {
		t.Errorf("%+v", n)
	}
}

func TestNote(t *testing.T) {
	f := start(t)
	text := " Nur meine eigenen Konten.\n"
	if err := f.s.SetNotes(&text, map[string]string{"a": " meine\nArbeit ", "b": "privat"}); err != nil {
		t.Fatal(err)
	}
	if err := f.s.SetNotes(nil, map[string]string{"b": " "}); err != nil {
		t.Fatal(err)
	}
	if n, k, on := f.s.Notes(); n != "Nur meine eigenen Konten." || len(k) != 1 || k["a"] != "meine Arbeit" || !on {
		t.Errorf("%q %v %v", n, k, on)
	}
	long := strings.Repeat("x", noteMax+1)
	if err := f.s.SetNotes(&long, nil); err == nil {
		t.Error("too long")
	}
	if err, ok := f.s.SetNotes(nil, map[string]string{"a": long}).(*Error); !ok || err.Field != AccountField("a") {
		t.Errorf("too long: %v", err)
	}
	f.s.SetEnabled(false)
	if n, k, on := f.s.Notes(); n != "" || len(k) > 0 || on {
		t.Errorf("switched off: %q %v", n, k)
	}
	if st, _ := f.s.State(); st.Note == "" || st.AccountNotes["a"] == "" {
		t.Error("forgotten when switched off")
	}
}

// A signature that is wrong, used, late or for something else opens nothing.
func TestSignatures(t *testing.T) {
	f := start(t)
	f.passkey()
	a := f.agent("Claude Code", Hour)
	f.how(call(a, "1"))
	f.how(call(a, "2"))
	rs := f.open(2)
	ask := func(i int, answer string) *Signature {
		t.Helper()
		o, err := f.s.Answer(rs[i].ID, answer)
		if err != nil {
			t.Fatal(err)
		}
		return o.Signature
	}
	refuse := func(what, id string, signed json.RawMessage) {
		t.Helper()
		_, err := f.s.Complete(id, signed)
		var e *Error
		if !errors.As(err, &e) {
			t.Errorf("%s: %v", what, err)
		}
		if h := f.how(call(a, "1")); h != HowTimeout {
			t.Fatalf("%s opened: %s", what, h)
		}
	}

	stranger := agentstest.New(t, origin)
	sig := ask(0, AnswerFree)
	refuse("another passkey", sig.ID, stranger.Sign(t, sig.PublicKey))
	refuse("the challenge once more after a wrong try", sig.ID, f.key.Sign(t, sig.PublicKey))

	for _, o := range []string{"http://localhost:5173", "http://localhost", "http://127.0.0.1:4780", "https://localhost:4780", "http://localhost.evil.example:4780"} {
		k := *f.key
		k.Origin = o
		sig = ask(0, AnswerFree)
		refuse("signed at "+o, sig.ID, k.Sign(t, sig.PublicKey))
	}

	k := *f.key
	k.Unverified = true
	sig = ask(0, AnswerFree)
	refuse("without fingerprint or PIN", sig.ID, k.Sign(t, sig.PublicKey))

	one, two := ask(0, AnswerFree), ask(1, AnswerOnce)
	refuse("the signature of another request", one.ID, f.key.Sign(t, two.PublicKey))
	refuse("nonsense", two.ID, json.RawMessage(`{"id":"x"}`))
	refuse("an unknown one", "0000", f.key.Sign(t, one.PublicKey))

	sig = ask(0, AnswerFree)
	f.later(3 * time.Minute)
	refuse("too late", sig.ID, f.key.Sign(t, sig.PublicKey))

	sig = ask(1, AnswerOnce)
	signed := f.key.Sign(t, sig.PublicKey)
	if _, err := f.s.Complete(sig.ID, signed); err != nil {
		t.Fatal(err)
	}
	refuse("used", sig.ID, signed)
	next := ask(0, AnswerFree)
	refuse("used, for the next request", next.ID, signed)

	// what was asked for has changed in the meantime
	sig = ask(0, AnswerFree)
	f.signed(f.s.Update(a.ID, Change{Levels: map[string]Level{"read": Minutes15}}))
	refuse("for another time than shown", sig.ID, f.key.Sign(t, sig.PublicKey))
}

// Loosening needs the passkey once there is one, tightening never does.
func TestLoosening(t *testing.T) {
	f := start(t)
	a := f.agent("Claude Code", Hour) // without a passkey nothing asks for one
	if h := f.how(call(a, "1")); h != HowRefused {
		t.Errorf("a passkey level without a passkey: %s", h)
	}
	if st, _ := f.s.State(); !st.Agents[0].Blocked {
		t.Error("the page does not learn that a passkey is missing")
	}
	f.passkey()
	for _, x := range []struct {
		what   string
		c      Change
		needed bool
	}{
		{"name", Change{Name: ptr("Claude")}, false},
		{"stricter", Change{Levels: map[string]Level{"read": Always}}, false},
		{"looser", Change{Levels: map[string]Level{"read": Minutes15}}, true},
		{"off", Change{Levels: map[string]Level{"read": Off}}, false},
		{"on again", Change{Levels: map[string]Level{"read": Always}}, true},
		{"free", Change{Levels: map[string]Level{"read": Free}}, true},
		{"another account", Change{Accounts: &[]string{"info", "privat"}}, true},
		{"one account less", Change{Accounts: &[]string{"privat"}}, false},
		{"instead of it another", Change{Accounts: &[]string{"info"}}, true},
		{"no passkey", Change{NoPasskey: ptr(true)}, true},
		{"passkey again", Change{NoPasskey: ptr(false)}, false},
	} {
		o, err := f.s.Update(a.ID, x.c)
		if err != nil {
			t.Fatal(x.what, err)
		}
		if got := o.Signature != nil; got != x.needed {
			t.Errorf("%s: signature %v", x.what, got)
		}
		if o.Signature != nil {
			before, _ := os.ReadFile(f.s.agentsPath())
			if _, err := f.s.Complete(o.Signature.ID, agentstest.New(t, origin).Sign(t, o.Signature.PublicKey)); err == nil {
				t.Errorf("%s: signed by a stranger", x.what)
			}
			if now, _ := os.ReadFile(f.s.agentsPath()); string(now) != string(before) {
				t.Errorf("%s: changed without a signature", x.what)
			}
			f.signed(f.s.Update(a.ID, x.c))
		}
	}
	for what, f := range map[string]func() (Outcome, error){
		"another agent":   func() (Outcome, error) { return f.s.Add(Change{Name: ptr("Codex"), Accounts: &[]string{"info"}}) },
		"another passkey": f.s.AddPasskey,
		"one passkey less": func() (Outcome, error) {
			st, _ := f.s.State()
			return f.s.RemovePasskey(st.Passkeys[0].ID)
		},
	} {
		if o, err := f(); err != nil || o.Signature == nil || o.Signature.Create {
			t.Errorf("%s without a signature: %+v %v", what, o, err)
		}
	}
	if err := f.s.Remove(a.ID); err != nil {
		t.Error(err)
	}
}

// A command that was lost: the agent gets a new token, the former one is dead.
func TestRenew(t *testing.T) {
	f := start(t)
	first := f.signed(f.s.Add(Change{Name: ptr("Claude Code"), Accounts: &[]string{"info"}})).(NewAgent)
	connected := func() bool { st, _ := f.s.State(); return st.Agents[0].Connected }
	if connected() {
		t.Error("connected before it was ever used")
	}
	second := f.signed(f.s.Renew(first.ID)).(NewAgent)
	if _, ok := f.s.Authenticate(first.Token); ok || connected() {
		t.Error("the former token still works")
	}
	if a, ok := f.s.Authenticate(second.Token); !ok || a.ID != first.ID || a.Name != "Claude Code" || !connected() {
		t.Errorf("the new token: %+v %v", a, ok)
	}
	f.passkey()
	if o, err := f.s.Renew(first.ID); err != nil || o.Signature == nil {
		t.Errorf("without the passkey: %+v %v", o, err)
	}
	if _, ok := f.s.Authenticate(second.Token); !ok {
		t.Error("changed without a signature")
	}
	if _, err := f.s.Renew("weg"); err != errGone {
		t.Errorf("no such agent: %v", err)
	}
}

func TestPasskeys(t *testing.T) {
	f := start(t)
	first, err := f.s.AddPasskey()
	if err != nil {
		t.Fatal(err)
	}
	f.passkey()
	// begun while there was none: must not become a second one without a signature
	if _, err := f.s.Complete(first.Signature.ID, agentstest.New(t, origin).Create(t, first.Signature.PublicKey)); err == nil {
		t.Error("a second passkey without the first")
	}

	o, err := f.s.AddPasskey()
	if err != nil {
		t.Fatal(err)
	}
	o, err = f.s.Complete(o.Signature.ID, f.key.Sign(t, o.Signature.PublicKey))
	if err != nil || o.Signature == nil || !o.Signature.Create {
		t.Fatalf("%+v %v", o, err)
	}
	second := agentstest.New(t, origin)
	if _, err := f.s.Complete(o.Signature.ID, second.Create(t, o.Signature.PublicKey)); err != nil {
		t.Fatal(err)
	}
	st, _ := f.s.State()
	if len(st.Passkeys) != 2 {
		t.Fatalf("%+v", st.Passkeys)
	}
	f.key = second
	f.signed(f.s.RemovePasskey(st.Passkeys[0].ID))

	// The user number is random per data folder and stays with it
	user := func(f *fixture) string { k, _ := f.s.readKeys(); return string(k.User) }
	other := start(t)
	other.passkey()
	if len(user(f)) != 32 || user(f) == user(other) {
		t.Error("user number")
	}

	// A file that cannot be read is no reset
	a := f.agent("Claude Code", Hour)
	os.WriteFile(f.s.keysPath(), []byte("{"), 0o600)
	if o, err := f.s.Update(a.ID, Change{NoPasskey: ptr(true)}); err == nil {
		t.Errorf("loosened with a broken file: %+v", o)
	}
	if _, err := f.s.Ask(context.Background(), call(a, "1")); err == nil {
		t.Error("let in with a broken file")
	}
	// Deleting it is one
	os.Remove(f.s.keysPath())
	if o, err := f.s.AddPasskey(); err != nil || !o.Signature.Create {
		t.Errorf("after deleting passkeys.json: %+v %v", o, err)
	}
}

func TestLog(t *testing.T) {
	f := start(t)
	var b []byte
	for range logMax + logExcess - 2 {
		b = append(b, logLine(Entry{At: "2026-11-30T09:00:00Z", AgentID: "a", Tool: "t", How: HowUnlocked})...)
	}
	os.WriteFile(f.s.log.file, append(b, `{"at":"2026-1`...), 0o600) // the last line cut off by a crash
	for i := range 5 {
		f.s.Record(Entry{AgentID: "a", Tool: "t", What: string(rune('a' + i)), How: HowUnlocked})
	}
	list, total := f.s.Log(false, 0, 50)
	if total != logMax || len(list) != 50 || list[0].What != "e" {
		t.Fatalf("%d of %d, newest %+v", len(list), total, list[0])
	}
	if b, _ := os.ReadFile(f.s.log.file); strings.Count(string(b), "\n") > logMax+logExcess {
		t.Error("the file keeps growing")
	}
	again := New(Config{Dir: f.s.c.Dir})
	list2, total2 := again.Log(false, 0, 50)
	if total2 != logMax || list2[0] != list[0] {
		t.Errorf("after a restart: %d, %+v", total2, list2[0])
	}

	// A change stays, however much is read after it, and comes back as it was, so that it can be taken back
	c := &Effect{Rule: &rules.OwnChange{ID: "eigene:x", Before: json.RawMessage(`{"id":"eigene:x","note":"<a> & b"}`)}, Was: "x"}
	f.s.Record(Entry{AgentID: "a", Tool: "delete_rule", What: "gone", How: HowOnce, Change: c})
	full, _ := os.ReadFile(f.s.log.file)
	os.WriteFile(f.s.log.file, append(full, b...), 0o600)
	later := New(Config{Dir: f.s.c.Dir})
	for range logExcess / 10 {
		later.Record(Entry{AgentID: "a", Tool: "t", How: HowUnlocked})
	}
	if _, n := later.Log(false, 0, 1); n != logMax+1 {
		t.Errorf("calls and changes: %d", n)
	}
	for name, s := range map[string]*Service{"now": later, "after a restart": New(Config{Dir: f.s.c.Dir})} {
		l, n := s.Log(true, 0, 50)
		if n != 1 || l[0].What != "gone" || l[0].ID == "" || string(l[0].Change.Rule.Before) != string(c.Rule.Before) || l[0].Change.Rule.After != nil {
			t.Fatalf("%s: %d %+v", name, n, l)
		}
		if e, ok := s.Entry(l[0].ID); !ok || e.What != "gone" {
			t.Errorf("%s: by its ID: %+v", name, e)
		}
		if _, ok := s.Entry(""); ok {
			t.Errorf("%s: an entry without an ID", name)
		}
	}
}

// One „Mit Passkey freigeben“ opens both toolsets of changes, never reading along with them.
func TestUnlockChanges(t *testing.T) {
	f := start(t)
	f.passkey()
	name := "x"
	n := f.signed(f.s.Add(Change{Name: &name, Accounts: &[]string{"info"}, Levels: map[string]Level{"read": Hour, "rules": Hour, "sort": Hour}})).(NewAgent)
	a, _ := f.s.Authenticate(n.Token)
	c := call(a, "1")
	c.Toolset, c.Subject = "rules", "what"
	ch := f.ask(c)
	r := f.open(1)[0]
	if x, ok := f.s.Subject(r.ID); !r.Subject || !ok || x != "what" {
		t.Errorf("subject: %+v %v", r, x)
	}
	f.signed(f.s.Answer(r.ID, AnswerFree))
	if a := <-ch; a.err != nil {
		t.Fatal(a.err)
	}
	c.Toolset = "sort"
	if h := f.how(c); h != HowUnlocked {
		t.Errorf("sort: %s", h)
	}
	if h := f.how(call(a, "1")); h != HowTimeout {
		t.Errorf("reading: %s", h)
	}

	// Withdrawn: the agent hears why
	c.Args = "2"
	f.s.Lock(a.ID)
	ch = f.ask(c)
	f.s.Withdraw(f.open(2)[1].ID, &Error{Text: "weg", Agent: "gone"})
	var e *Error
	if a := <-ch; !errors.As(a.err, &e) || e.Agent != "gone" {
		t.Errorf("withdrawn: %v", a.err)
	}
}
