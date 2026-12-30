package server

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"golang.org/x/net/html"

	"mail-tools/internal/assistant"
	"mail-tools/internal/lang"
	"mail-tools/internal/ruledraft"
	"mail-tools/internal/rules"
	"mail-tools/internal/search"
)

// --- API: a free page about the draft, built by the AI program (assistent.go) when the user asks for it, and shown on „Regel-Entwurf“ (entwurfseite.js).
//
// The program gets the numbers of the last dry run with its message, and one tool, which hands over the page. It gets no files, not even those of the
// draft, and nothing it could change or approve anything with. So this is a run of its own beside the conversation, and the draft can be changed
// meanwhile.
//
// Whatever is on the page, it only shows something: it comes with a policy that allows neither scripts nor any address, in a frame with an empty sandbox,
// and what these two do not cover is taken out before (seiteSauber). The page lies beside the draft and goes with it.

type seiteZustand struct {
	mu      sync.Mutex
	lauf    *seiteLauf
	problem *assistentProblem // why the last run came to nothing
}

type seiteLauf struct {
	token   string
	ctx     context.Context
	cancel  context.CancelFunc
	started time.Time
	fertig  chan struct{}
	entwurf time.Time // CreatedAt of the draft it is about
	seite   entwurfSeite

	da bool // under seiteZustand.mu: it has handed over a page
}

// entwurfSeite is page.json: the page, and what it was built from.
type entwurfSeite struct {
	At       time.Time         `json:"at"`
	Accounts []string          `json:"accounts"`
	Rules    string            `json:"rules"`   // entwurfPlan.regeln
	Places   map[string]string `json:"places"`  // entwurfPlan.orte
	Numbers  string            `json:"numbers"` // seiteZahlen
	HTML     string            `json:"html"`
}

// entwurfSeiteAus is what „Regel-Entwurf“ knows of it.
type entwurfSeiteAus struct {
	Accounts []string `json:"accounts"`          // whose numbers a new page gets
	At       string   `json:"at,omitempty"`      // of the page there is
	Changed  bool     `json:"changed,omitempty"` // the proposal is another one since
	seiteStand
}

type seiteStand struct {
	Since   string            `json:"since,omitempty"` // one is being built
	Problem *assistentProblem `json:"problem,omitempty"`
}

const (
	seiteWerkzeug  = "show_page"
	seiteMax       = 400 << 10 // bytes; a request to /mcp may have 1 MB
	seiteBeispiele = 4         // mails of a folder
	seiteWerte     = 6         // of a list in the sentence of a rule
)

// --- What it gets

type seiteDaten struct {
	Accounts  []seiteKonto  `json:"accounts"`
	Total     seiteKonto    `json:"total"`
	Folders   []seiteOrdner `json:"folders"`
	Unchanged []seiteRuhig  `json:"foldersAsToday,omitempty"`
	Stay      *seiteBleibt  `json:"stayInTheInboxNow,omitempty"`
	Groups    []seiteGruppe `json:"ruleGroups,omitempty"`
}

type seiteKonto struct {
	Name   string `json:"name,omitempty"`
	Mails  int    `json:"mailsInTheInbox"`
	Sorted int    `json:"sortedWithTheProposal"`
	Today  int    `json:"sortedToday"`
	New    int    `json:"newlySorted"`
	Other  int    `json:"toAnotherFolderThanToday"`
	Same   int    `json:"asToday"`
	Stay   int    `json:"sortedTodayButStayNow"`
}

type seiteOrdner struct {
	Name     string         `json:"name"`
	New      bool           `json:"new,omitempty"`
	Was      string         `json:"nameToday,omitempty"`
	Mails    int            `json:"mails"`
	Accounts []seiteZiel    `json:"accounts"`
	Rules    []seiteRegel   `json:"rules,omitempty"`
	More     int            `json:"furtherRulesAsToday,omitempty"`
	Examples []seiteTreffer `json:"exampleMails,omitempty"`
}

type seiteZiel struct {
	Account string `json:"account"`
	Folder  string `json:"folder"`
	State   string `json:"state"`
	New     int    `json:"newlySorted"`
	Other   int    `json:"fromAnotherFolderThanToday"`
	Same    int    `json:"asToday"`
}

type seiteRegel struct {
	When   string `json:"when"`
	Reason string `json:"reason,omitempty"`
	Change string `json:"change,omitempty"`
	Off    bool   `json:"switchedOff,omitempty"`
	Mails  *int   `json:"mails,omitempty"`
}

type seiteTreffer struct {
	Account string `json:"account"`
	From    string `json:"from"`
	Subject string `json:"subject"`
	Today   string `json:"folderToday,omitempty"`
}

type seiteRuhig struct {
	Name  string `json:"name"`
	Mails int    `json:"mails"`
}

type seiteBleibt struct {
	Mails    int            `json:"mails"`
	Examples []seiteTreffer `json:"exampleMails"`
}

type seiteGruppe struct {
	Name  string `json:"name"`
	On    bool   `json:"on"`
	Mails *int   `json:"mailsItTakesWhenOn,omitempty"` // of probable spam how many, but not what
}

// seiteDaten: the overview (entwurfsicht.go) for these accounts, as JSON.
func (s *server) seiteDaten(x *entwurfPlan, names []string) (string, error) {
	dabei := func(name string) bool { return slices.Contains(names, name) }
	var out seiteDaten
	for _, k := range x.konten {
		if !dabei(k.Account) {
			continue
		}
		z := seiteKonto{s.kontoName(k.Account), k.Total, k.New + k.Other + k.Same, k.Other + k.Same + k.Stay, k.New, k.Other, k.Same, k.Stay}
		out.Accounts = append(out.Accounts, z)
		t := &out.Total
		t.Mails, t.Sorted, t.Today, t.New, t.Other, t.Same, t.Stay = t.Mails+z.Mails, t.Sorted+z.Sorted, t.Today+z.Today, t.New+z.New, t.Other+z.Other, t.Same+z.Same, t.Stay+z.Stay
	}
	alle := len(names) == len(x.konten) // the numbers of rules and groups are those of all accounts together
	zahl := func(n int) *int {
		if !alle {
			return nil
		}
		return &n
	}
	beispiele := func(passt func(m entwurfMail) bool) []seiteTreffer {
		list := []seiteTreffer{}
		for _, k := range x.mails {
			n := 0
			for _, m := range k.Mails {
				if n < seiteBeispiele && dabei(k.Account) && passt(m) {
					n++
					list = append(list, seiteTreffer{s.kontoName(k.Account), zeileText(m.From, 90), zeileText(m.Subject, themaMax), m.Was})
				}
			}
		}
		return list
	}
	for _, z := range x.zeilen {
		o := seiteOrdner{Name: z.Name, New: z.New, Was: z.Was, More: z.More}
		bewegt := false
		for _, a := range z.Accounts {
			if !dabei(a.Account) {
				continue
			}
			o.Mails += a.alle()
			bewegt = bewegt || a.New+a.Other > 0
			state := map[string]string{platzDa: "exists", platzNeu: "is created with the first mail", platzWeg: "was deleted on the server", platzMehrere: "several fit"}[a.State]
			o.Accounts = append(o.Accounts, seiteZiel{s.kontoName(a.Account), a.Folder, state, a.New, a.Other, a.Same})
		}
		for _, r := range z.Rules {
			if r.Account != "" && !dabei(r.Account) {
				continue
			}
			y := seiteRegel{When: satzText(r.Sentence), Change: map[string]string{"neu": "new", "geändert": "changed", "gelöscht": "deleted"}[r.What], Off: r.Off, Mails: zahl(r.N)}
			if r.What == "neu" || r.What == "geändert" { // the others are for whoever maintains the rules
				y.Reason = r.Note
			}
			o.Rules = append(o.Rules, y)
		}
		if !z.New && z.Was == "" && !bewegt && len(o.Rules) == 0 {
			if o.Mails > 0 {
				out.Unchanged = append(out.Unchanged, seiteRuhig{o.Name, o.Mails})
			}
			continue
		}
		o.Examples = beispiele(func(m entwurfMail) bool { return m.Key == z.Key })
		out.Folders = append(out.Folders, o)
	}
	if out.Total.Stay > 0 {
		out.Stay = &seiteBleibt{out.Total.Stay, beispiele(func(m entwurfMail) bool { return m.ID < 0 })}
	}
	for _, g := range x.gruppen {
		out.Groups = append(out.Groups, seiteGruppe{g.Name, g.On, zahl(g.N)})
	}
	b, err := json.Marshal(out) // it writes < as an escape, so nothing in it can end the block it stands in
	return string(b), err
}

// satzText: the sentence of a rule as the interface says it, with long lists cut.
func satzText(satz []rules.Part) string {
	var b strings.Builder
	for _, t := range satz {
		b.WriteString(t.Text)
		werte := t.Values[:min(len(t.Values), seiteWerte)]
		b.WriteString(strings.Join(werte, ", "))
		if rest := len(t.Values) - len(werte) + t.Patterns; rest > 0 {
			if len(werte) > 0 {
				b.WriteString(lang.T(" oder "))
			}
			b.WriteString(zahlWort(rest, lang.T("weiteres Muster"), lang.T("weitere Muster")))
		}
	}
	return kuerze(b.String(), 600)
}

// seiteZahlen names the numbers of these accounts, to see later whether they are still the same. Not among them is what depends on which other accounts
// the dry run covers. ok false: it leaves out one of them.
func seiteZahlen(x *entwurfPlan, names []string) (_ string, ok bool) {
	var konten []entwurfKonto
	for _, k := range x.konten {
		if slices.Contains(names, k.Account) {
			konten = append(konten, k)
		}
	}
	ordner := map[string][]entwurfZiel{}
	for _, z := range x.zeilen {
		for _, a := range z.Accounts {
			if a.alle() > 0 && slices.Contains(names, a.Account) {
				ordner[z.Key] = append(ordner[z.Key], a)
			}
		}
	}
	b, err := json.Marshal([]any{konten, ordner})
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:]), err == nil && len(konten) == len(names)
}

// seiteKonten: whose numbers it may get. A conversation about this draft may leave out accounts, and then this does, too.
func (s *server) seiteKonten(x *entwurfPlan, entwurf time.Time) []string {
	a := &s.assistent
	a.mu.Lock()
	g := s.gespraechLesen()
	a.mu.Unlock()
	names := []string{}
	for _, k := range x.konten {
		if g == nil || !g.Draft.Equal(entwurf) || slices.Contains(g.Accounts, k.Account) {
			names = append(names, k.Account)
		}
	}
	return names
}

// --- State

func (s *server) seiteLaeuft() seiteStand {
	z := &s.seite
	z.mu.Lock()
	defer z.mu.Unlock()
	if z.lauf != nil {
		return seiteStand{Since: z.lauf.started.UTC().Format(time.RFC3339)}
	}
	return seiteStand{Problem: z.problem}
}

// seiteAus: gilt says whether the rules and folders something was made with are still those of the draft. x: the last dry run, nil if there is none that fits.
func (s *server) seiteAus(d *ruledraft.Draft, x *entwurfPlan, gilt func(regeln string, orte map[string]string) bool) *entwurfSeiteAus {
	if len(s.Assistenten) == 0 {
		return nil
	}
	out := &entwurfSeiteAus{Accounts: []string{}, seiteStand: s.seiteLaeuft()}
	if x != nil {
		out.Accounts = s.seiteKonten(x, d.CreatedAt)
	}
	var p entwurfSeite
	if !s.entwurf.box.Page(&p) {
		return out
	}
	out.At, out.Changed = p.At.UTC().Format(time.RFC3339), !gilt(p.Rules, p.Places)
	if x != nil && !out.Changed { // the rules are the same, but mails have come since
		zahlen, ok := seiteZahlen(x, p.Accounts)
		out.Changed = ok && zahlen != p.Numbers
	}
	return out
}

// entwurfSeiteStand is asked again and again while a page is built.
func (s *server) entwurfSeiteStand(w http.ResponseWriter, r *http.Request) {
	sendJSON(w, 200, s.seiteLaeuft())
}

// entwurfSeiteZeigen: the page itself, for the frame.
func (s *server) entwurfSeiteZeigen(w http.ResponseWriter, r *http.Request) {
	var p entwurfSeite
	if s.entwurf.box == nil || !s.entwurf.box.Page(&p) {
		sendeRahmen(w, search.Frame{}, lang.Error("Diese Seite gibt es nicht mehr."))
		return
	}
	w.Header().Set("X-DNS-Prefetch-Control", "off")
	sendeRahmen(w, search.Frame{Doc: p.HTML, CSP: seiteCSP}, nil)
}

// seiteCSP: like that of a mail without pictures from outside, and sealed off also if somebody opens the address itself.
var seiteCSP = search.FrameCSP(false) + "; sandbox"

// --- Building it

// entwurfSeiteNeu: { program }, the one the page names beside the button.
func (s *server) entwurfSeiteNeu(w http.ResponseWriter, r *http.Request) {
	var b struct{ Program string }
	if err := body(r, &b); err != nil {
		sendJSON(w, 400, apiError{Error: lang.T("Ungültige Anfrage: ") + err.Error()})
		return
	}
	d, ok := s.entwurfOffen(w)
	if !ok {
		return
	}
	if s.assistentArbeitet() {
		sendJSON(w, 409, apiError{Error: lang.Word(belegtAssistent)})
		return
	}
	st, err := s.entwurfStand()
	if err != nil {
		regelFehler(w, err)
		return
	}
	s.mu.Lock()
	run := s.entwurfDryRun()
	s.mu.Unlock()
	if st.Plan == nil || st.Plan.Stale || run == nil || run.id != st.Plan.DryRunID {
		sendJSON(w, 409, apiError{Error: lang.T("Erst braucht es einen Probelauf mit diesem Stand des Entwurfs.")})
		return
	}
	names := s.seiteKonten(run.entwurf, d.CreatedAt)
	zahlen, _ := seiteZahlen(run.entwurf, names)
	daten, err := s.seiteDaten(run.entwurf, names)
	if err != nil {
		sendJSON(w, 500, apiError{Error: fehlertext(err)})
		return
	}
	if len(names) == 0 {
		sendJSON(w, 409, apiError{Error: lang.T("Der Probelauf enthält kein Postfach, das der Assistent sehen darf.")})
		return
	}
	programm, ok := s.programm(b.Program)
	if !ok {
		sendJSON(w, 400, apiError{Error: lang.Word(keinProgramm)})
		return
	}
	if p := problemVon(programm.Ready(r.Context())); p != nil {
		sendJSON(w, 400, map[string]any{"error": p.Text, "kind": p.Kind})
		return
	}
	z := &s.seite
	z.mu.Lock()
	defer z.mu.Unlock()
	if z.lauf != nil {
		sendJSON(w, 409, apiError{Error: lang.T("Der Assistent baut schon eine Seite.")})
		return
	}
	if s.neustartStand() == neustartLaeuft {
		sendJSON(w, 409, apiError{Error: lang.Word(belegtNeustart)})
		return
	}
	roh := make([]byte, 32)
	rand.Read(roh)
	l := &seiteLauf{token: seitePrefix + hex.EncodeToString(roh), started: time.Now(), fertig: make(chan struct{}), entwurf: d.CreatedAt,
		seite: entwurfSeite{Accounts: names, Rules: run.entwurf.regeln, Places: run.entwurf.orte, Numbers: zahlen}}
	l.ctx, l.cancel = context.WithCancel(context.Background())
	z.lauf, z.problem = l, nil
	go s.seiteBauen(programm, l, daten)
	sendJSON(w, 200, seiteStand{Since: l.started.UTC().Format(time.RFC3339)})
}

func (s *server) seiteBauen(programm assistant.Program, l *seiteLauf, daten string) {
	dir, err := os.MkdirTemp("", "mail-tools-page-") // it has to start somewhere, and there is nothing in it
	if err == nil {
		defer os.RemoveAll(dir)
		err = programm.Run(l.ctx, assistant.Job{Dir: dir, NoFiles: true, System: lang.Prompt(auftragSeite), Prompt: auftragSeiteDaten(daten), Session: newID(),
			URL: fmt.Sprintf("http://127.0.0.1:%d/mcp", s.Port), Token: l.token, Tools: []string{seiteWerkzeug}}, func(e assistant.Event) {
			if e.Usage != nil && e.Usage.Output > 0 {
				fmt.Fprintf(os.Stderr, "Seite: %d Runden, %d neue, %d zwischengespeicherte und %d geschriebene Tokens\n", e.Usage.Turns, e.Usage.Input, e.Usage.CacheRead, e.Usage.Output)
			}
		})
	}
	z := &s.seite
	z.mu.Lock()
	defer z.mu.Unlock()
	defer close(l.fertig)
	switch {
	case l.da || l.ctx.Err() != nil:
	case err != nil:
		z.problem = problemVon(err)
	default:
		z.problem = &assistentProblem{Kind: assistant.Failed, Text: lang.T("Der Assistent ist fertig geworden, hat aber keine Seite abgegeben. Versuche es noch einmal.")}
	}
	l.cancel()
	z.lauf = nil
}

// seiteVergessen: the draft is another one now. Call without s.seite.mu.
func (s *server) seiteVergessen() {
	z := &s.seite
	z.mu.Lock()
	defer z.mu.Unlock()
	z.problem = nil
	if z.lauf != nil {
		z.lauf.cancel()
	}
}

// seiteAbbrechen ends the program, and waits for that.
func (s *server) seiteAbbrechen() {
	z := &s.seite
	z.mu.Lock()
	l := z.lauf
	z.mu.Unlock()
	if l == nil {
		return
	}
	l.cancel()
	select {
	case <-l.fertig:
	case <-time.After(15 * time.Second):
	}
}

func (s *server) entwurfSeiteAbbrechen(w http.ResponseWriter, r *http.Request) {
	s.seiteAbbrechen()
	s.entwurfSeiteStand(w, r)
}

// --- Its one tool

const seitePrefix = "mtp_" // Mail-Tools page

type seiteIn struct {
	HTML string `json:"html" jsonschema:"the whole document, from <!doctype html> to </html>"`
}

// seiteMCP answers a request with the access of such a run.
func (s *server) seiteMCP(w http.ResponseWriter, r *http.Request, h http.Handler, token string) {
	z := &s.seite
	z.mu.Lock()
	l := z.lauf
	z.mu.Unlock()
	if l == nil || !safeEqual(token, l.token) || l.ctx.Err() != nil {
		http.Error(w, "This access has ended with its run.", http.StatusForbidden)
		return
	}
	srv := mcp.NewServer(&mcp.Implementation{Name: "mail-tools", Title: "Mail-Tools", Version: "1"},
		&mcp.ServerOptions{SchemaCache: s.agenten.schema, Capabilities: &mcp.ServerCapabilities{Tools: &mcp.ToolCapabilities{}}})
	mcp.AddTool(srv, &mcp.Tool{Name: seiteWerkzeug, Description: "Shows the user this page. Called again, the new page takes the place of the one before."},
		func(_ context.Context, _ *mcp.CallToolRequest, in seiteIn) (*mcp.CallToolResult, any, error) {
			text, err := s.seiteAbgeben(l, in.HTML)
			if err != nil {
				return textErgebnis(fehlertext(err), true), nil, nil
			}
			return textErgebnis(text, false), nil, nil
		})
	h.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), mcpServerKey{}, srv)))
}

func (s *server) seiteAbgeben(l *seiteLauf, src string) (string, error) {
	if len(src) > seiteMax {
		return "", fmt.Errorf("The page has %d KB, at most %d are possible. Make it shorter.", len(src)>>10, seiteMax>>10)
	}
	doc, tot, err := seiteSauber(src)
	if err != nil {
		return "", err
	}
	z := &s.seite
	z.mu.Lock()
	defer z.mu.Unlock()
	if z.lauf != l || l.ctx.Err() != nil {
		return "", errLaufVorbei
	}
	p := l.seite
	p.At, p.HTML = time.Now().UTC(), doc
	if err := s.entwurf.box.PutPage(l.entwurf, p); err != nil {
		if errors.Is(err, ruledraft.ErrNone) {
			return "", errors.New("The draft this page is about is gone. Stop.")
		}
		return "", err
	}
	l.da = true
	if tot != nil {
		return "The user has the page. These do nothing in it: " + strings.Join(tot, ", ") + ". If the page needs one of them, hand over another one that does without.", nil
	}
	return "The user has the page. End your turn.", nil
}

// seiteStil is where a page starts from.
const seiteStil = `html{color-scheme:light}body{margin:0;padding:24px;font:15px/1.5 "Segoe UI",system-ui,sans-serif;color:#1b1c1d;background:#fff;overflow-wrap:anywhere}`

// seiteSauber takes out what neither the policy nor the sandbox keeps from the outside: links (a click would load their address into the frame, and an
// animation in an SVG can write one), hints to a browser to connect somewhere already, and frames in the frame. Everything else that is not allowed stays
// in the page and does nothing. tot names what that is.
func seiteSauber(src string) (doc string, tot []string, err error) {
	// The browser runs no script here, so it reads what is in <noscript>
	root, err := html.ParseWithOptions(strings.NewReader(src), html.ParseOptionEnableScripting(false))
	if err != nil {
		return "", nil, fmt.Errorf("This is no HTML: %w", err)
	}
	merke := func(was string) {
		if !slices.Contains(tot, was) {
			tot = append(tot, was)
		}
	}
	typ, text := false, false
	var head *html.Node
	var geh func(n *html.Node)
	geh = func(n *html.Node) {
		for c := n.FirstChild; c != nil; {
			next := c.NextSibling
			if weg := seiteWeg(c); weg != "" {
				merke(weg)
				n.RemoveChild(c)
				c = next
				continue
			}
			switch c.Type {
			case html.DoctypeNode:
				typ = true
			case html.TextNode:
				text = text || n.Data != "script" && n.Data != "style" && n.Data != "title" && strings.TrimSpace(c.Data) != ""
			case html.ElementNode:
				switch c.Data {
				case "head":
					if head == nil {
						head = c
					}
				case "script":
					merke("scripts")
				case "form", "input", "button", "select", "textarea":
					merke("forms and buttons")
				}
				c.Attr = slices.DeleteFunc(c.Attr, func(a html.Attribute) bool {
					name, wert := strings.TrimPrefix(strings.ToLower(a.Key), "xlink:"), strings.ToLower(strings.TrimSpace(a.Val))
					switch name {
					case "ping", "target":
						return true
					case "href":
						bild := c.Data != "a" && c.Data != "area" && strings.HasPrefix(wert, "data:image/") // in an SVG
						if strings.HasPrefix(wert, "#") || bild {
							return false
						}
						merke("links to other addresses")
						return true
					case "src", "srcset", "poster", "background":
						if !strings.HasPrefix(wert, "data:") {
							merke("pictures and files from other addresses")
						}
					}
					if strings.HasPrefix(name, "on") {
						merke("scripts")
					}
					return false
				})
			}
			geh(c)
			c = next
		}
	}
	geh(root)
	if !text {
		return "", nil, errors.New("The page is empty.")
	}
	if head != nil {
		stil := &html.Node{Type: html.ElementNode, Data: "style"}
		stil.AppendChild(&html.Node{Type: html.TextNode, Data: seiteStil})
		head.InsertBefore(stil, head.FirstChild) // first, so that those of the page win
	}
	var b strings.Builder
	if !typ {
		b.WriteString("<!doctype html>")
	}
	if err := html.Render(&b, root); err != nil {
		return "", nil, err
	}
	return b.String(), tot, nil
}

// seiteWeg: this element goes as a whole; what it is, for the program.
func seiteWeg(n *html.Node) string {
	if n.Type != html.ElementNode {
		return ""
	}
	switch strings.ToLower(n.Data) {
	case "base", "link":
		return "links to other addresses"
	case "iframe", "frame", "frameset", "object", "embed", "portal", "fencedframe":
		return "frames"
	case "noscript", "noembed", "noframes", "xmp", "plaintext": // written out again, their text could become elements
		return "<" + n.Data + ">"
	case "animate", "set": // in an SVG
		return "SVG animations"
	case "meta":
		if slices.ContainsFunc(n.Attr, func(a html.Attribute) bool { return strings.EqualFold(a.Key, "http-equiv") }) {
			return "<meta http-equiv>"
		}
	}
	return ""
}
