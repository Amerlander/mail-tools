// Package standin is what stands in for the AI program in tests and in the demo: it goes the way of „Posteingang ansehen“ with the real tools of
// Mail-Tools over their real address, and writes a real draft, but it follows a script. It uses nobody's subscription and gives the same every time.
//
// The script: it looks for the most frequent sender without a rule and asks where their mails should go; on the answer it writes a rule, a folder if
// need be and two cases, checks the draft and tries it. „Ordner vorschlagen“ goes straight to the folder, and the setup makes one for each of the two
// most frequent senders of all accounts without asking. „Regeln optimieren“ follows the findings of Mail-Tools (tidy.go). Of sentences it understands two: that mails with a „word“ in the subject are to stay in the
// inbox, and that everything from a sender goes into a folder and the invoices from there on. Asked for a page about the draft, it fills in one (page.go). Like the real program it is started once for every message and keeps nothing in between.
package standin

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"mail-tools/internal/assistant"
	"mail-tools/internal/lang"
)

// Program is the stand-in.
type Program struct {
	Pace   time.Duration     // so long it seems to think before every step
	Client http.RoundTripper // tests: how to reach Mail-Tools
	Traps  bool              // its page also has a script, a picture from outside, a form and a link, which all must do nothing
}

func (*Program) Name() string {
	return t("Stellvertreter",
		"Stand-in")
}
func (*Program) Vendor() string              { return "" }
func (*Program) OwnFiles() bool              { return true }
func (*Program) Installed() bool             { return true }
func (*Program) Ready(context.Context) error { return nil }

// t: what it says, in the language of the interface. The catalogs of internal/lang are for the program itself.
func t(german, english string) string {
	if lang.Current() == lang.English {
		return english
	}
	return german
}

// english: the answers it offers, in English
var english = map[string]string{OwnFolder: "Into a folder of its own", ReadLater: "With the newsletters", Stay: "Leave them in the inbox"}

func chosen(answer, option string) bool {
	return strings.Contains(answer, option) || strings.Contains(answer, english[option])
}

// The answers it offers.
const (
	OwnFolder = "In einen eigenen Ordner"
	ReadLater = "Zu den Newslettern"
	Stay      = "Im Posteingang lassen"
)

type bearer struct {
	token string
	next  http.RoundTripper
}

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return b.next.RoundTrip(r)
}

type run struct {
	ctx  context.Context
	job  assistant.Job
	on   func(assistant.Event)
	pace time.Duration
	s    *mcp.ClientSession
}

func (p *Program) Run(ctx context.Context, job assistant.Job, on func(assistant.Event)) error {
	next := p.Client
	if next == nil {
		next = http.DefaultTransport
	}
	c := mcp.NewClient(&mcp.Implementation{Name: "standin", Version: "1"}, nil)
	s, err := c.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: job.URL, MaxRetries: -1, HTTPClient: &http.Client{Transport: bearer{job.Token, next}}}, nil)
	if err != nil {
		return failed(ctx, err)
	}
	defer s.Close()
	r := &run{ctx, job, on, p.Pace, s}
	_, answer, answered := strings.Cut(job.Prompt, "The user answers:")
	_, wish, _ := strings.Cut(job.Prompt, "The user writes:")
	switch stays := staysWish.FindStringSubmatch(wish); {
	case slices.Contains(job.Tools, pageTool):
		err = r.page(p.Traps)
	case answered:
		err = r.write(answer)
	case chainWish.MatchString(wish):
		err = r.chain(chainWish.FindStringSubmatch(wish)[1])
	case stays != nil:
		err = r.except(stays[1])
	case strings.Contains(job.Prompt, "all their accounts set up at once") || lastSetup.MatchString(job.Prompt):
		err = r.setUp()
	case strings.Contains(job.Prompt, lang.Prompt(tidyPrompt)) || lastTidy.MatchString(job.Prompt):
		err = r.tidy()
	case strings.Contains(job.Prompt, lang.Prompt("„Ordner vorschlagen“")):
		err = r.write(OwnFolder)
	case strings.Contains(job.Prompt, lang.Prompt("„Posteingang ansehen“")) || strings.Contains(job.Prompt, "Your last run was cut off"):
		err = r.look()
	default:
		err = r.say(t("Ich springe hier nur für die richtige KI ein und verstehe wenig: **Posteingang ansehen**, **Regeln optimieren**, **Ordner vorschlagen** und Sätze wie „Mails mit „Termin“ im Betreff sollen im Posteingang bleiben“ oder „Alles von Töpferhof in einen Ordner, die Rechnungen davon weiter“.",
			"I only stand in for the real AI here and understand little: **Look at the inbox**, **Tidy up rules**, **Suggest folders** and sentences like “Mails with “appointment” in the subject should stay in the inbox” or “Everything from Töpferhof into a folder, the invoices further on”."))
	}
	if err != nil {
		return failed(ctx, err)
	}
	on(assistant.Event{Usage: &assistant.Usage{Output: 1, Turns: 1}})
	return nil
}

func failed(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return &assistant.Problem{Kind: assistant.Failed, Text: "Der Stellvertreter ist abgebrochen: " + err.Error()}
}

func (r *run) wait() error {
	select {
	case <-time.After(r.pace):
	case <-r.ctx.Done():
	}
	return r.ctx.Err()
}

func (r *run) say(text string) error {
	err := r.wait()
	if err == nil {
		r.on(assistant.Event{Text: text})
	}
	return err
}

// stillRunning is how a tool begins that has not waited for the end of its job: the same call again joins in.
const stillRunning = "It is still running."

func (r *run) call(tool string, args any) (string, error) {
	for {
		if err := r.wait(); err != nil {
			return "", err
		}
		res, err := r.s.CallTool(r.ctx, &mcp.CallToolParams{Name: tool, Arguments: args})
		if err != nil {
			return "", err
		}
		var b strings.Builder
		for _, c := range res.Content {
			if t, ok := c.(*mcp.TextContent); ok {
				b.WriteString(t.Text)
			}
		}
		switch text := b.String(); {
		case strings.HasPrefix(text, stillRunning):
		case res.IsError:
			return "", errors.New(text)
		default:
			return text, nil
		}
	}
}

type sender struct {
	n             int
	name, address string
}

var (
	senderLine = regexp.MustCompile(`(?m)^(\d+) · ([^<\n]*?) ?<([^>\s]+)>`)
	staysWish  = regexp.MustCompile(`[„“"]([^“”"]+)[“”"].*(?:Posteingang|inbox)`)
	chainWish  = regexp.MustCompile(`(?i)(?:alles vo[nm]|everything from) (.+?) (?:in einen (?:eigenen )?ordner|(?:in)?to a folder).*(?:rechnung|invoice)`)
	lastSetup  = regexp.MustCompile(`(?s)Your last run was cut off.*\nuser: (?:Alles einrichten|Neu einrichten|Set everything up|Set up anew)`)
	lastTidy   = regexp.MustCompile(`(?s)Your last run was cut off.*\nuser: (?:Regeln optimieren|Tidy up rules)`)
	offGroup   = regexp.MustCompile(`(\d+) for the group „`)
)

const (
	setUpMost = 2              // so many folders the setup makes
	people    = "@example.org" // from there people write in the demo, and in the cases that come with the rules, which a rule for it would break
)

// setUp goes over all accounts: a folder for each of the most frequent senders without a rule. Those that share a domain are people at a provider.
func (r *run) setUp() error {
	if err := r.say(t("Ich sehe mir alle deine Postfächer an.",
		"I’m looking at all your mailboxes.")); err != nil {
		return err
	}
	text, err := r.call("senders", map[string]any{})
	if err != nil {
		return err
	}
	all, order := map[string]*sender{}, []*sender{}
	for _, line := range strings.Split(text, "\n") {
		m := senderLine.FindStringSubmatch(line)
		if m == nil || strings.Count(strings.SplitN(line, " · ", 3)[1], "<") > 1 {
			continue
		}
		if strings.HasSuffix(m[3], people) {
			continue
		}
		n, _ := strconv.Atoi(m[1])
		if all[m[3]] == nil {
			all[m[3]] = &sender{0, cmp.Or(m[2], m[3]), m[3]}
			order = append(order, all[m[3]])
		}
		all[m[3]].n += n
	}
	slices.SortStableFunc(order, func(a, b *sender) int { return b.n - a.n })
	var said []string
	for _, s := range order {
		if s.n < 3 || len(said) == setUpMost {
			break
		}
		id, key := slug(s.name, "-"), "a"+slug(s.name, "")
		if _, err := os.Stat(filepath.Join(r.job.Dir, "common", "85-"+id+".json")); err != nil { // else a run before this one did
			if err := r.folder(key, s.name); err != nil {
				return err
			}
			if err := r.rule(*s, id, key); err != nil {
				return err
			}
		}
		said = append(said, fmt.Sprintf(t("- **%s**: ein eigener Ordner für %d Mails", "- **%s**: a folder of its own for %d mails"), s.name, s.n))
	}
	if err := r.try(); err != nil {
		return err
	}
	spam := 0
	for _, m := range offGroup.FindAllStringSubmatch(text, -1) {
		n, _ := strconv.Atoi(m[1])
		spam += n
	}
	out := t("Fertig. Die mitgelieferten Regeln sortieren schon viel, etwa Bestellungen und Newsletter.",
		"Done. The rules that come with Mail-Tools sort a lot already, such as orders and newsletters.")
	if len(said) > 0 {
		out += t("\n\nDazu schlage ich vor:\n", "\n\nI also suggest:\n") + strings.Join(said, "\n")
	}
	out += t("\n\nMails von Menschen bleiben im Posteingang.", "\n\nMails from people stay in the inbox.")
	if spam > 0 {
		out += fmt.Sprintf(t(" %d Mails sehen nach Spam aus. Diese Gruppe ist ausgeschaltet, sieh sie dir im Entwurf an.",
			" %d mails look like spam. This group is switched off, have a look at it in the draft."), spam)
	}
	return r.say(out + t("\n\nUnter „Regel-Entwurf“ siehst du alles, kannst es ändern und entscheidest.",
		"\n\nUnder “Rule draft” you see it all, can change it, and decide."))
}

// frequent: the sender with the most mails of those no rule sorts, over all accounts.
func (r *run) frequent() (best sender, err error) {
	text, err := r.call("senders", map[string]any{})
	if err != nil {
		return best, err
	}
	all := map[string]int{}
	for _, m := range senderLine.FindAllStringSubmatch(text, -1) {
		if strings.HasSuffix(m[3], people) {
			continue
		}
		n, _ := strconv.Atoi(m[1])
		all[m[3]] += n
		if all[m[3]] > best.n {
			best = sender{all[m[3]], m[2], m[3]}
		}
	}
	if best.name == "" {
		best.name = best.address
	}
	return best, nil
}

func (r *run) look() error {
	if err := r.say(t("Ich sehe mir an, was in deinem Posteingang liegen bleibt.",
		"I’m looking at what stays in your inbox.")); err != nil {
		return err
	}
	s, err := r.frequent()
	if err != nil {
		return err
	}
	if s.n < 3 {
		return r.say(t("In deinem Posteingang schreibt niemand so oft, dass sich eine Regel lohnt. Ich habe nichts geändert.",
			"Nobody writes to your inbox so often that a rule is worth it. I have changed nothing."))
	}
	_, err = r.call("ask_user", map[string]any{"questions": []map[string]any{{
		"question": fmt.Sprintf(t("**%s** schreibt dir oft: %d Mails liegen im Posteingang, und keine Regel ist dafür zuständig. Wohin sollen sie?",
			"**%s** writes to you often: %d mails are in the inbox, and no rule is for them. Where should they go?"), s.name, s.n),
		"options": []string{t(OwnFolder, english[OwnFolder]), t(ReadLater, english[ReadLater]), t(Stay, english[Stay])},
	}}})
	return err
}

func (r *run) write(answer string) error {
	if chosen(answer, Stay) {
		return r.say(t("Gut, die Mails bleiben im Posteingang. Ich habe nichts geändert.",
			"All right, the mails stay in the inbox. I have changed nothing."))
	}
	s, err := r.frequent()
	if err != nil {
		return err
	}
	if s.n < 3 {
		return r.say(t("Dafür gibt es inzwischen eine Regel. Ich habe nichts geändert.",
			"There is a rule for that by now. I have changed nothing."))
	}
	id, key, where := slug(s.name, "-"), "lesen", t("zu den Newslettern",
		"with the newsletters")
	if !chosen(answer, ReadLater) {
		key, where = "a"+slug(s.name, ""), t("in den neuen Ordner **", "into the new folder **")+s.name+"**"
		if err := r.folder(key, s.name); err != nil {
			return err
		}
	}
	if err := r.rule(s, id, key); err != nil {
		return err
	}
	if err := r.try(); err != nil {
		return err
	}
	return r.say(fmt.Sprintf(t("Fertig. Mails von **%s** kommen künftig %s, im Probelauf sind das %d Mails.\n\nAlle anderen Mails bleiben, wo sie heute auch sind. "+
		"Unter „Regel-Entwurf“ siehst du jede Mail und entscheidest, ob du es übernimmst.",
		"Done. Mails from **%s** go %s from now on, in the dry run that is %d mails.\n\nAll other mails stay where they are today. "+
			"Under “Rule draft” you see every mail and decide whether to apply it."), s.name, where, s.n))
}

// chain: everything from this sender into a folder of its own, and the invoices from there to the others.
func (r *run) chain(name string) error {
	text, err := r.call("senders", map[string]any{"contains": name, "all": true})
	if err != nil {
		return err
	}
	m := senderLine.FindStringSubmatch(text)
	if m == nil {
		return r.say(fmt.Sprintf(t("Von **%s** liegt keine Mail im Posteingang. Ich habe nichts geändert.",
			"There is no mail from **%s** in the inbox. I have changed nothing."), name))
	}
	s := sender{name: cmp.Or(m[2], m[3]), address: m[3]}
	id, key := slug(s.name, "-"), "a"+slug(s.name, "")
	if _, err := os.Stat(filepath.Join(r.job.Dir, "common", "85-"+id+".json")); err != nil { // else the folder is there from before
		if err := r.folder(key, s.name); err != nil {
			return err
		}
	}
	if err := r.rule(s, id, key, map[string]any{"id": id + "-rechnungen", "folder": "rechnungen", "sources": []string{s.name},
		"note": t("Rechnungen liegen bei den anderen Rechnungen", "Invoices are with the other invoices"), "when": map[string]any{"kind": "invoice"}}); err != nil {
		return err
	}
	if err := r.try(); err != nil {
		return err
	}
	return r.say(fmt.Sprintf(t("Fertig, das sind zwei Regeln:\n- Alles von **%s** kommt in den neuen Ordner **%[1]s**.\n- Was darin eine Rechnung ist, geht von dort weiter zu den **Rechnungen**.\n\n"+
		"Unter „Regel-Entwurf“ siehst du jede Mail und entscheidest, ob du es übernimmst.",
		"Done, that is two rules:\n- Everything from **%s** goes into the new folder **%[1]s**.\n- What is an invoice in there goes on to the **invoices**.\n\n"+
			"Under “Rule draft” you see every mail and decide whether to apply it."), s.name))
}

// rule: the mails of this sender into this folder, with two cases. more: further rules for the same file.
func (r *run) rule(s sender, id, key string, more ...map[string]any) error {
	_, domain, _ := strings.Cut(s.address, "@")
	rule := map[string]any{"$schema": "../rules.schema.json", "rules": append([]map[string]any{{
		"id": id, "folder": key, "note": t("Schreibt oft, nichts davon ist eilig",
			"Writes often, nothing of it is urgent"), "when": map[string]any{"from": `/@([^>]*\.)?` + regexp.QuoteMeta(domain) + `>/i`}}}, more...)}
	if err := r.file("common/85-"+id+".json", rule); err != nil {
		return err
	}
	subject := "Erfunden: Neues im Mai"
	_, err := r.call("add_cases", map[string]any{"cases": []map[string]any{
		{"from": s.name + " <" + s.address + ">", "subject": subject, "expect": key},
		{"note": "Ein anderer Absender mit ähnlichem Namen", "from": s.name + " <post@anderswo.example>", "subject": subject, "expect": nil},
	}})
	return err
}

// try checks the draft and lets Mail-Tools sort with it.
func (r *run) try() error {
	check, err := r.call("check_draft", map[string]any{})
	if err != nil {
		return err
	}
	if !strings.Contains(check, "The draft passes") {
		return errors.New(check)
	}
	_, err = r.call("dry_run", map[string]any{})
	return err
}

// except: mails with this word in the subject stay in the inbox, whatever the rule of the stand-in says.
func (r *run) except(word string) error {
	if err := r.wait(); err != nil {
		return err
	}
	r.on(assistant.Event{Tool: "Read"})
	files, _ := filepath.Glob(filepath.Join(r.job.Dir, "common", "85-*.json"))
	if len(files) == 0 {
		return r.say(t("Dafür müsste es erst eine Regel von mir geben. Ich habe nichts geändert.",
			"For that there would have to be a rule of mine first. I have changed nothing."))
	}
	b, err := os.ReadFile(files[0])
	if err != nil {
		return err
	}
	var file struct {
		Schema string           `json:"$schema"`
		Rules  []map[string]any `json:"rules"`
	}
	if err := json.Unmarshal(b, &file); err != nil {
		return err
	}
	if len(file.Rules) == 0 {
		return errors.New("the file has no rule")
	}
	when, _ := file.Rules[0]["when"].(map[string]any)
	from, _ := when["from"].(string)
	domain := strings.ReplaceAll(strings.TrimSuffix(strings.TrimPrefix(from, `/@([^>]*\.)?`), ">/i"), `\`, "")
	when["not"] = map[string]any{"subject": word}
	if err := r.file("common/"+filepath.Base(files[0]), file); err != nil {
		return err
	}
	if _, err := r.call("add_cases", map[string]any{"cases": []map[string]any{
		{"note": "Bleibt auf Wunsch im Posteingang", "from": "Jemand <post@" + domain + ">", "subject": "Erfunden: " + word + " im Mai", "expect": nil},
	}}); err != nil {
		return err
	}
	if err := r.try(); err != nil {
		return err
	}
	return r.say(fmt.Sprintf(t("Gut, Mails mit **%s** im Betreff bleiben im Posteingang. Alles andere ist wie vorher.",
		"All right, mails with **%s** in the subject stay in the inbox. Everything else is as before."), word))
}

func (r *run) file(name string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	if err := r.wait(); err != nil {
		return err
	}
	r.on(assistant.Event{Tool: "Write", File: name})
	file := filepath.Join(r.job.Dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	return os.WriteFile(file, append(b, '\n'), 0o644)
}

// folder adds a target and puts it into the first group.
func (r *run) folder(key, name string) error {
	file := filepath.Join(r.job.Dir, "folders.json")
	b, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	text := string(b)
	entry, _ := json.Marshal(map[string]any{"key": key, "path": []string{name}, "icon": "ordner", "color": "tuerkis"})
	folders := strings.Index(text, `"folders": [`)
	groups := strings.Index(text, `"groups": [`)
	if folders < 0 || groups < folders || strings.Contains(text, `"`+key+`"`) {
		return errors.New("folders.json looks different from what the script expects")
	}
	const list = `"folders": [`
	first := strings.Index(text[groups:], list)
	if first < 0 {
		return errors.New("folders.json has no group with folders")
	}
	at := groups + first + len(list)
	text = text[:at] + `"` + key + `", ` + text[at:]
	at = folders + len(list)
	text = text[:at] + "\n    " + string(entry) + "," + text[at:]
	if err := r.wait(); err != nil {
		return err
	}
	r.on(assistant.Event{Tool: "Edit", File: "folders.json"})
	return os.WriteFile(file, []byte(text), 0o644)
}

// slug: a name for a key or an id. Umlauts are written out, everything else that is no letter or digit becomes sep.
func slug(name, sep string) string {
	name = strings.NewReplacer("ä", "ae", "ö", "oe", "ü", "ue", "ß", "ss").Replace(strings.ToLower(name))
	words := strings.FieldsFunc(name, func(c rune) bool { return c > unicode.MaxASCII || !unicode.IsLetter(c) && !unicode.IsDigit(c) })
	if len(words) == 0 {
		return "absender"
	}
	return strings.Join(words, sep)
}
