package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"mail-tools/internal/assistant"
	"mail-tools/internal/lang"
	"mail-tools/internal/ruledraft"
	"mail-tools/internal/rules"
)

// --- API: the assistant (page „Assistent“, assistent.js). An AI program on this computer (internal/assistant) works on the draft of the rules
// (entwurf.go) and talks with the user about it. It moves no mail and makes no rule apply: that is done on the page of the draft, by the user.
//
// There is one conversation at a time, in assistant.json. Every message of the user starts the program once more, which goes on in its own conversation
// and ends when it has said what it has to say or asked something. So nothing waits in memory for an answer: a restart, a broken-off run or a limit that is
// used up lose nothing, the draft least of all.
//
// The accounts it may see and whether it may read texts are chosen at the beginning and hold for the whole conversation (assistentwerkzeuge.go).

type assistentZustand struct {
	mu   sync.Mutex
	g    *gespraech // nil: not read yet, or there is none
	da   bool       // read
	lauf *assistentLauf
}

// What a conversation stands at.
const (
	gesprLaeuft = "running"
	gesprFragt  = "asks"
	gesprFertig = "done"
	gesprHalt   = "stopped" // by the user, by a restart or by a problem: it can go on
)

// gespraech is assistant.json.
type gespraech struct {
	Session   string            `json:"session"`
	Begun     bool              `json:"begun"` // the program knows this session
	Program   string            `json:"program"`
	StartedAt time.Time         `json:"startedAt"`
	Accounts  []string          `json:"accounts"`
	Texts     bool              `json:"texts"`
	State     string            `json:"state"`
	Problem   *assistentProblem `json:"problem,omitempty"` // why it stopped
	Messages  []nachricht       `json:"messages"`
	Draft     time.Time         `json:"draft"` // CreatedAt of the draft it worked on
	Seen      map[string]bool   `json:"seen,omitempty"`
	Usage     []assistant.Usage `json:"usage,omitempty"` // of every run
	Open      []assistentFrage  `json:"open,omitempty"`  // the questions that wait for an answer
	Setup     bool              `json:"setup,omitempty"` // begun by the assistant for a new installation (einrichtung.go)
	Inbox     bool              `json:"inbox,omitempty"` // begun with „Posteingang ansehen“, a step of „Nächste Schritte“ (schritte.go)
}

type assistentProblem struct {
	Kind  string `json:"kind"`
	Text  string `json:"text"`
	Until string `json:"until,omitempty"`
}

// nachricht: what the page shows. From is user, assistant, steps or note (from Mail-Tools).
type nachricht struct {
	At    time.Time `json:"at"`
	From  string    `json:"from"`
	Text  string    `json:"text,omitempty"`
	Steps []string  `json:"steps,omitempty"`
}

type assistentFrage struct {
	Text     string   `json:"text"`
	Options  []string `json:"options"`
	Multiple bool     `json:"multiple,omitempty"`
}

// assistentLauf is a run of the program, and its access.
type assistentLauf struct {
	id, token string
	programm  assistant.Program
	konten    []string
	texte     bool
	ctx       context.Context
	cancel    context.CancelFunc
	started   time.Time
	schritt   func(text string)
	fertig    chan struct{}
	dateien   sync.Mutex // changing a file of the draft (assistentdateien.go)

	mu   sync.Mutex
	text []string // of mails that were read, so that no case copies them
	hat  bool     // it has asked: this run is over
}

func (l *assistentLauf) merkeText(t string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.text = append(l.text, falteBetreff(t))
}

func (l *assistentLauf) gelesen() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.text)
}

const laufPrefix = "mtr_" // Mail-Tools run

func (s *server) laufMit(token string) *assistentLauf {
	a := &s.assistent
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.lauf == nil || !safeEqual(token, a.lauf.token) || a.lauf.ctx.Err() != nil {
		return nil
	}
	return a.lauf
}

// laufGilt: may this run go on using the tools?
func (s *server) laufGilt(l *assistentLauf) error {
	if s.laufMit(l.token) != l {
		return errLaufVorbei
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.hat {
		return errors.New("You have asked the user something. End your turn now; the answer comes as the next message.")
	}
	return nil
}

// assistentArbeitet: a run is under way.
func (s *server) assistentArbeitet() bool {
	a := &s.assistent
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.lauf != nil
}

// programmLaeuft: the AI program works, on the draft or on a page about it (entwurfseite.go).
func (s *server) programmLaeuft() bool { return s.assistentArbeitet() || s.seiteLaeuft().Since != "" }

const belegtAssistent = "Der Assistent arbeitet gerade am Entwurf. Warte, bis er fertig ist, oder brich ihn auf der Seite „Assistent“ ab."

// gespraechLesen under a.mu. A file that cannot be read counts as none: it holds nothing that is not in the draft.
func (s *server) gespraechLesen() *gespraech {
	a := &s.assistent
	if a.da {
		return a.g
	}
	a.da = true
	raw, err := os.ReadFile(s.AssistentFile)
	if err != nil {
		return nil
	}
	var g gespraech
	if json.Unmarshal(raw, &g) != nil || g.Session == "" {
		return nil
	}
	if g.State == gesprLaeuft { // Mail-Tools ended in the middle of it
		g.State = gesprHalt
		g.Problem = &assistentProblem{Kind: "restart", Text: lang.T("Mail-Tools wurde beendet, während der Assistent gearbeitet hat.")}
	}
	a.g = &g
	return a.g
}

// gespraechSichern under a.mu.
func (s *server) gespraechSichern() {
	b, err := json.MarshalIndent(s.assistent.g, "", " ")
	if err == nil {
		tmp := s.AssistentFile + ".tmp"
		if err = os.WriteFile(tmp, append(b, '\n'), 0o600); err == nil {
			err = os.Rename(tmp, s.AssistentFile)
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "assistant.json:", err)
	}
}

// sage adds to the conversation, under a.mu. Steps one after the other are one message.
func (g *gespraech) sage(from, text string) {
	now := time.Now().UTC()
	if from == "steps" {
		if n := len(g.Messages); n > 0 && g.Messages[n-1].From == "steps" {
			m := &g.Messages[n-1]
			if m.Steps[len(m.Steps)-1] != text {
				m.Steps = append(slices.Clip(m.Steps), text) // somebody may be reading the slice
			}
			return
		}
		g.Messages = append(g.Messages, nachricht{At: now, From: from, Steps: []string{text}})
		return
	}
	g.Messages = append(g.Messages, nachricht{At: now, From: from, Text: text})
}

// --- What the page gets

type assistentAus struct {
	Possible bool          `json:"possible"`          // there is a program, and the rules can have a draft
	Program  string        `json:"program,omitempty"` // „Claude Code“: that of the conversation, or else the one to begin with
	Vendor   string        `json:"vendor,omitempty"`
	Programs []programmAus `json:"programs"` // to choose from
	Draft    bool          `json:"draft"`    // there is a draft already
	Supplied bool          `json:"supplied"` // the rules began with the supplied ones, so „Neu einrichten“ can begin there again
	Talk     *gesprAus     `json:"talk,omitempty"`
}

type programmAus struct {
	Name      string `json:"name"`
	Vendor    string `json:"vendor,omitempty"`
	Installed bool   `json:"installed"`
}

// programm by its name. Without one it is the first that is installed, or else the first. Not called where there is none.
func (s *server) programm(name string) (p assistant.Program, ok bool) {
	for _, x := range s.Assistenten {
		if x.Name() == name {
			return x, true
		}
	}
	for _, x := range s.Assistenten {
		if x.Installed() {
			return x, name == ""
		}
	}
	return s.Assistenten[0], name == ""
}

type gesprAus struct {
	Accounts  []string          `json:"accounts"`
	Texts     bool              `json:"texts"`
	State     string            `json:"state"`
	Problem   *assistentProblem `json:"problem,omitempty"`
	Messages  []nachricht       `json:"messages"`
	Open      []assistentFrage  `json:"open"`
	RunningAt string            `json:"runningAt,omitempty"`
	DraftGone bool              `json:"draftGone,omitempty"` // the draft it worked on was taken over or thrown away
}

func (s *server) assistentMoeglich() bool {
	return len(s.Assistenten) > 0 && s.entwurf.box != nil && s.Rules().Versioned()
}

func (s *server) assistentStand() assistentAus {
	out := assistentAus{Possible: s.assistentMoeglich(), Programs: []programmAus{}}
	if len(s.Assistenten) == 0 {
		return out
	}
	var d *ruledraft.Draft
	if s.entwurf.box != nil {
		d, _ = s.entwurf.box.Open()
	}
	out.Draft = d != nil
	a := &s.assistent
	a.mu.Lock()
	defer a.mu.Unlock()
	g := s.gespraechLesen()
	name := ""
	if g != nil {
		name = g.Program
	}
	p, _ := s.programm(name)
	out.Program, out.Vendor = p.Name(), p.Vendor()
	if a.lauf == nil { // while it works the page asks again and again, and there is nothing to choose
		out.Supplied = out.Possible && s.Rules().BeganSupplied()
		for _, x := range s.Assistenten {
			out.Programs = append(out.Programs, programmAus{x.Name(), x.Vendor(), x.Installed()})
		}
	}
	if g == nil {
		return out
	}
	x := gesprAus{Accounts: g.Accounts, Texts: g.Texts, State: g.State, Problem: g.Problem, Messages: slices.Clone(g.Messages), Open: append([]assistentFrage{}, g.Open...),
		DraftGone: !g.Draft.IsZero() && (d == nil || !d.CreatedAt.Equal(g.Draft))}
	if a.lauf != nil {
		x.RunningAt = a.lauf.started.UTC().Format(time.RFC3339)
	}
	out.Talk = &x
	return out
}

func (s *server) assistentGet(w http.ResponseWriter, r *http.Request) {
	sendJSON(w, 200, s.assistentStand())
}

const keinProgramm = "Dieses Programm gibt es hier nicht. Seite neu laden."

// assistentBereit: can the program be started? ?program= names it. { ok: true } or { ok: false, kind, text }.
func (s *server) assistentBereit(w http.ResponseWriter, r *http.Request) {
	x, ok := s.programm(r.URL.Query().Get("program"))
	if !ok {
		sendJSON(w, 400, apiError{Error: lang.Word(keinProgramm)})
		return
	}
	p := problemVon(x.Ready(r.Context()))
	if p == nil {
		sendJSON(w, 200, map[string]any{"ok": true})
		return
	}
	sendJSON(w, 200, map[string]any{"ok": false, "kind": p.Kind, "text": p.Text})
}

func problemVon(err error) *assistentProblem {
	if err == nil {
		return nil
	}
	var p *assistant.Problem
	if !errors.As(err, &p) {
		return &assistentProblem{Kind: assistant.Failed, Text: fehlertext(err)}
	}
	out := &assistentProblem{Kind: p.Kind, Text: p.Text}
	if !p.Until.IsZero() {
		out.Until = p.Until.UTC().Format(time.RFC3339)
	}
	return out
}

// --- Beginning, answering, going on, stopping

// assistentNeu begins a conversation: { action: "inbox" | "folders" | "rules" | "setup" } or { text }, with { program, accounts, texts }. setup is for whole mailboxes: those
// of a new installation (first: true, then its accounts are the ones in setup.json) or all again („Neu einrichten“), with supplied: true from the
// supplied rules on.
func (s *server) assistentNeu(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Action, Text, Program  string
		Accounts               []string
		Texts, First, Supplied bool
	}
	if err := body(r, &b); err != nil {
		sendJSON(w, 400, apiError{Error: lang.T("Ungültige Anfrage: ") + err.Error()})
		return
	}
	p, ok := s.programm(b.Program)
	if !ok { // another one would send the mails to somebody the user did not choose
		sendJSON(w, 400, apiError{Error: lang.Word(keinProgramm)})
		return
	}
	text, auftrag := strings.TrimSpace(b.Text), ""
	switch {
	case b.Action == "inbox":
		text, auftrag = lang.T("Posteingang ansehen"), lang.Prompt(auftragPosteingang)
	case b.Action == "folders":
		text, auftrag = lang.T("Ordner vorschlagen"), lang.Prompt(auftragOrdner)
	case b.Action == "rules":
		text, auftrag = lang.T("Regeln optimieren"), lang.Prompt(auftragOptimieren)
	case b.Action == "setup" && b.First:
		text, auftrag = lang.T("Alles einrichten"), auftragEinrichten+auftragErste
		stand, err := s.setupStand()
		if err != nil {
			sendJSON(w, 500, apiError{Error: fehlertext(err)})
			return
		}
		if b.Accounts = nil; len(stand.Accounts) == 0 {
			sendJSON(w, 409, apiError{Error: lang.T("Hier ist nichts mehr einzurichten. Seite neu laden.")})
			return
		}
		for _, k := range stand.Accounts {
			b.Accounts = append(b.Accounts, k.Name)
		}
	case b.Action == "setup":
		text, auftrag = lang.T("Neu einrichten"), auftragEinrichten+auftragNochmal
		if b.Supplied {
			text, auftrag = lang.T("Neu einrichten, von den mitgelieferten Regeln aus"), auftragEinrichten+auftragMitgeliefert
		}
	case b.Action != "" || text == "":
		sendJSON(w, 400, apiError{Error: lang.T("Was soll der Assistent tun?"), Field: "text"})
		return
	default:
		auftrag = "The user writes:\n" + text
	}
	if len(b.Accounts) == 0 {
		sendJSON(w, 400, apiError{Error: lang.T("Wähle mindestens ein Postfach."), Field: "accounts"})
		return
	}
	if err := s.pruefeRegelKonten(b.Accounts); err != nil {
		sendJSON(w, 400, apiError{Error: fehlertext(err)})
		return
	}
	slices.Sort(b.Accounts)
	g := &gespraech{Session: newID(), Program: p.Name(), StartedAt: time.Now().UTC(), Accounts: slices.Compact(b.Accounts), Texts: b.Texts, Messages: []nachricht{},
		Setup: b.Action == "setup" && b.First, Inbox: b.Action == "inbox"}
	g.sage("user", text)
	s.assistentStarten(w, p, g, nil, auftrag, b.Action == "setup" && !b.First && b.Supplied)
}

// assistentNachricht: { text } or { answers: [ ["…"], … ] }, one list for every open question.
func (s *server) assistentNachricht(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Text    string
		Answers [][]string
	}
	if err := body(r, &b); err != nil {
		sendJSON(w, 400, apiError{Error: lang.T("Ungültige Anfrage: ") + err.Error()})
		return
	}
	s.assistentWeiter(w, func(g *gespraech) (zeigen, prompt string, err error) {
		text := strings.TrimSpace(b.Text)
		if len(g.Open) == 0 || len(b.Answers) == 0 {
			if text == "" {
				return "", "", lang.Error("Schreib erst etwas.")
			}
			if len(g.Open) > 0 {
				return text, "Instead of choosing an answer the user writes:\n" + text, nil
			}
			return text, "The user writes:\n" + text, nil
		}
		if len(b.Answers) != len(g.Open) {
			return "", "", lang.Error("Die Fragen haben sich geändert. Seite neu laden.")
		}
		var kurz []string
		antwort := "The user answers:\n"
		for i, q := range g.Open {
			var gesagt []string
			for _, a := range b.Answers[i] {
				if a = zeilenlos(a, 1000); a != "" {
					gesagt = append(gesagt, a)
				}
			}
			if gesagt == nil {
				return "", "", lang.Error("Beantworte erst jede Frage.")
			}
			a := strings.Join(gesagt, ", ")
			kurz = append(kurz, a)
			antwort += "- " + zeilenlos(q.Text, 600) + "\n  → " + a + "\n"
		}
		return strings.Join(kurz, "\n"), antwort, nil
	})
}

// assistentFortsetzen goes on after a stop.
func (s *server) assistentFortsetzen(w http.ResponseWriter, r *http.Request) {
	s.assistentWeiter(w, func(g *gespraech) (string, string, error) {
		if g.State != gesprHalt {
			return "", "", lang.Error("Der Assistent ist nicht unterbrochen.")
		}
		return "", auftragWeiter + auftragZuletzt(g.Messages), nil
	})
}

// assistentWeiter starts the next run of the conversation. fn says what the user said, for the page and for the program.
func (s *server) assistentWeiter(w http.ResponseWriter, fn func(g *gespraech) (zeigen, prompt string, err error)) {
	a := &s.assistent
	a.mu.Lock()
	alt := s.gespraechLesen()
	if alt == nil || a.lauf != nil {
		a.mu.Unlock()
		sendJSON(w, 409, apiError{Error: map[bool]string{true: lang.T("Das Gespräch gibt es nicht mehr. Seite neu laden."), false: lang.T("Der Assistent arbeitet noch.")}[alt == nil]})
		return
	}
	g := *alt
	a.mu.Unlock()
	p, ok := s.programm(g.Program)
	if !ok && p.Vendor() != "" { // the user agreed to one that is not here any more, not to this one
		sendJSON(w, 409, apiError{Error: lang.T("%s gibt es hier nicht mehr. Beginne ein neues Gespräch, der Entwurf bleibt.", g.Program)})
		return
	}
	g.Messages = slices.Clone(g.Messages)
	zeigen, prompt, err := fn(&g)
	if err != nil {
		sendJSON(w, 400, apiError{Error: err.Error()})
		return
	}
	if len(g.Open) > 0 { // so that the conversation still tells what was answered
		for _, q := range g.Open {
			g.sage("assistant", q.Text)
		}
	}
	bisher := slices.Clone(g.Messages)
	if zeigen != "" {
		g.sage("user", zeigen)
	}
	if err := s.pruefeRegelKonten(g.Accounts); err != nil {
		sendJSON(w, 400, apiError{Error: lang.T("Die Postfächer dieses Gesprächs haben sich geändert, beginne ein neues. ") + fehlertext(err)})
		return
	}
	s.assistentStarten(w, p, &g, bisher, prompt, false)
}

// assistentStarten makes g the conversation and starts a run of p in it with this message. bisher: what was said before it. supplied: the draft is to begin with
// the supplied rules, so there must not be one yet.
func (s *server) assistentStarten(w http.ResponseWriter, programm assistant.Program, g *gespraech, bisher []nachricht, prompt string, supplied bool) {
	if s.entwurf.box == nil || !s.Rules().Versioned() {
		sendJSON(w, 400, apiError{Error: lang.T("Der Assistent braucht einen eigenen Regelordner. Diese Regeln haben keinen.")})
		return
	}
	if p := problemVon(programm.Ready(context.Background())); p != nil {
		sendJSON(w, 400, map[string]any{"error": p.Text, "kind": p.Kind})
		return
	}
	a := &s.assistent
	a.mu.Lock()
	if a.lauf != nil {
		a.mu.Unlock()
		sendJSON(w, 409, apiError{Error: lang.T("Der Assistent arbeitet noch.")})
		return
	}
	if s.neustartStand() == neustartLaeuft {
		a.mu.Unlock()
		sendJSON(w, 409, apiError{Error: lang.Word(belegtNeustart)})
		return
	}
	d, err := s.entwurf.box.Open()
	neu := err == nil && d == nil
	if supplied && err == nil && !neu {
		a.mu.Unlock()
		sendJSON(w, 409, apiError{Error: lang.T("Es gibt schon einen Regel-Entwurf. Von den mitgelieferten Regeln aus geht es erst, wenn du ihn übernommen oder verworfen hast.")})
		return
	}
	if neu {
		start := s.entwurf.box.Start
		if supplied {
			start = s.entwurf.box.StartSupplied
		}
		if err = start(); err == nil {
			d, err = s.entwurf.box.Open()
		}
	}
	if err == nil && d == nil {
		err = ruledraft.ErrNone
	}
	if err != nil {
		a.mu.Unlock()
		regelFehler(w, err)
		return
	}
	if g.Setup && len(bisher) == 0 { // under a.mu like the conversation, so that both tell the same
		if err := s.setupAendern(func(z *setupState) { z.Way, z.Taken, z.Left = wayAI, false, false }); err != nil {
			a.mu.Unlock()
			sendJSON(w, 500, apiError{Error: fehlertext(err)})
			return
		}
	}
	if neu {
		s.entwurfVergessen(true)
	}
	if !g.Draft.IsZero() && !g.Draft.Equal(d.CreatedAt) {
		prompt = auftragNeuerEntwurf + prompt
	}
	if !neu && g.Draft.IsZero() {
		prompt += "\n\nThe draft was there before you: the user or somebody else has begun it, perhaps with changes in it (check_draft). Leave them as they are and add to it."
	}
	prompt = auftragVonHand(d.ByHand) + prompt
	vonVorn := s.auftragKopf(g) + auftragBisher(bisher) + prompt // for a program that knows nothing of the conversation
	if !g.Begun {
		g.Session, prompt = newID(), vonVorn // a new name: the program may have written down the old one before it was ended
	}
	g.Draft, g.State, g.Problem, g.Open = d.CreatedAt, gesprLaeuft, nil, nil
	a.g, a.da = g, true
	roh := make([]byte, 32)
	rand.Read(roh)
	l := &assistentLauf{id: newID(), token: laufPrefix + hex.EncodeToString(roh), programm: programm, konten: g.Accounts, texte: g.Texts, started: time.Now(), fertig: make(chan struct{})}
	l.ctx, l.cancel = context.WithCancel(context.Background())
	l.schritt = func(text string) {
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.lauf == l {
			g.Begun = true
			g.sage("steps", text)
			s.gespraechSichern()
		}
	}
	a.lauf = l
	if n := len(g.Messages); n > len(bisher) && g.Messages[n-1].From == "user" { // going on after a stop is still about the message before
		s.entwurfMerken("message", g.Messages[n-1].Text)
	}
	s.gespraechSichern()
	job := assistant.Job{Dir: d.Dir, System: auftragFuer(programm), Prompt: prompt, Session: g.Session, Resume: g.Begun, URL: fmt.Sprintf("http://127.0.0.1:%d/mcp", s.Port), Token: l.token,
		Tools: laufTools(l.texte, !programm.OwnFiles())}
	a.mu.Unlock()
	go s.assistentLaufen(l, g, d, job, vonVorn)
	sendJSON(w, 200, s.assistentStand())
}

// dateiSchritt: what one of its own tools does, in plain words.
func dateiSchritt(tool string) string {
	switch tool {
	case "Edit", "Write":
		return lang.T("Schreibt Regeln in den Entwurf")
	}
	return lang.T("Liest die Regeln")
}

// assistentLaufen: vonVorn is the message for the case that the program does not know the conversation any more.
func (s *server) assistentLaufen(l *assistentLauf, g *gespraech, d *ruledraft.Draft, job assistant.Job, vonVorn string) {
	a := &s.assistent
	on := func(e assistant.Event) {
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.lauf != l || l.ctx.Err() != nil {
			return
		}
		if e.Session != "" { // its own name for the conversation
			g.Session = e.Session
			s.gespraechSichern()
			return
		}
		if e.Usage != nil && e.Usage.Output == 0 { // it has not even begun
			return
		}
		g.Begun = true
		switch {
		case e.Text != "" && len(g.Open) == 0: // after a question the question stands last
			g.sage("assistant", e.Text)
		case e.Tool != "":
			g.sage("steps", dateiSchritt(e.Tool))
		case e.Usage != nil:
			g.Usage = append(g.Usage, *e.Usage)
			fmt.Fprintf(os.Stderr, "Assistent: %d Runden, %d neue, %d zwischengespeicherte und %d geschriebene Tokens\n", e.Usage.Turns, e.Usage.Input, e.Usage.CacheRead, e.Usage.Output)
		}
		s.gespraechSichern()
	}
	err := l.programm.Run(l.ctx, job, on)
	var p *assistant.Problem
	if errors.As(err, &p) && p.Kind == assistant.NoSession && l.ctx.Err() == nil {
		// It has forgotten the conversation (cleaned up, another computer, another sign-in): a new one, which hears what was said
		a.mu.Lock()
		g.Session, g.Begun = newID(), false
		job.Session, job.Resume, job.Prompt = g.Session, false, vonVorn
		a.mu.Unlock()
		err = l.programm.Run(l.ctx, job, on)
	}
	weg := s.echteFaelleWeg(l, d)
	if err == nil && l.ctx.Err() == nil && len(d.ByHand) > 0 {
		s.entwurf.box.NotesRead(len(d.ByHand)) // if not, it hears them once more
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	defer close(l.fertig)
	abgebrochen := l.ctx.Err() != nil
	l.cancel()
	a.lauf = nil
	if a.g != g {
		return
	}
	if weg > 0 {
		g.sage("note", lang.T("Mail-Tools hat %s aus dem Entwurf genommen: Es waren echte Mails, dort stehen nur erfundene.", zahlWort(weg, lang.T("Testfall"), lang.T("Testfälle"))))
	}
	switch {
	case len(g.Open) > 0:
		g.State = gesprFragt
	case abgebrochen:
		g.State = gesprHalt
		g.Problem = &assistentProblem{Kind: "cancelled", Text: lang.T("Abgebrochen. Was im Entwurf steht, bleibt.")}
	case err != nil:
		g.State, g.Problem = gesprHalt, problemVon(err)
	default:
		g.State = gesprFertig
		if g.Inbox {
			s.blickMerken()
		}
	}
	s.gespraechSichern()
}

// echteFaelleWeg takes cases out of the draft that are mails of the inbox. add_cases refuses them, but it can also write into the file.
func (s *server) echteFaelleWeg(l *assistentLauf, d *ruledraft.Draft) int {
	echt := echte{map[string]bool{}, l.gelesen()}
	s.mu.Lock()
	if run := s.entwurfDryRun(); run != nil && run.entwurf.assistent {
		echt.aus(run.entwurf)
	}
	s.mu.Unlock()
	n, err := s.Rules().DropCases(d.Dir, d.Base, func(c rules.Case) bool { return echt.kopiert(c.Subject, c.Body) })
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		fmt.Fprintln(os.Stderr, "Testfälle des Assistenten:", err)
	}
	return n
}

// assistentFragt: the run has asked something and is over with that.
func (s *server) assistentFragt(l *assistentLauf, list []assistentFrage) error {
	a := &s.assistent
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.lauf != l || a.g == nil {
		return errLaufVorbei
	}
	l.mu.Lock()
	l.hat = true
	l.mu.Unlock()
	a.g.Open = list
	s.gespraechSichern()
	return nil
}

// assistentAbbrechen ends the program with everything it started, and waits for that.
func (s *server) assistentAbbrechen() {
	a := &s.assistent
	a.mu.Lock()
	l := a.lauf
	a.mu.Unlock()
	if l == nil {
		return
	}
	l.cancel()
	select {
	case <-l.fertig:
	case <-time.After(15 * time.Second):
	}
}

func (s *server) assistentCancel(w http.ResponseWriter, r *http.Request) {
	s.assistentAbbrechen()
	s.assistentGet(w, r)
}

// assistentWeg ends the conversation. The draft stays.
func (s *server) assistentWeg(w http.ResponseWriter, r *http.Request) {
	s.assistentAbbrechen()
	a := &s.assistent
	a.mu.Lock()
	if a.lauf != nil {
		a.mu.Unlock()
		sendJSON(w, 409, apiError{Error: lang.T("Der Assistent lässt sich gerade nicht beenden. Versuche es gleich noch einmal.")})
		return
	}
	err := os.Remove(s.AssistentFile)
	if err == nil || errors.Is(err, fs.ErrNotExist) {
		a.g, a.da, err = nil, true, nil
	}
	a.mu.Unlock()
	if err != nil {
		sendJSON(w, 500, apiError{Error: fehlertext(err)})
		return
	}
	s.assistentGet(w, r)
}

// EndAssistant ends the runs that are under way; Mail-Tools is about to end.
func (S *Server) EndAssistant() {
	S.s.assistentAbbrechen()
	S.s.seiteAbbrechen()
}
