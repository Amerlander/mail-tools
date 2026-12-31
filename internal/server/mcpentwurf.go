package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"mail-tools/internal/agents"
	"mail-tools/internal/drafts"
	"mail-tools/internal/imapx"
	"mail-tools/internal/lang"
	"mail-tools/internal/sorter"
)

// --- The tools of the toolset “drafts” (Entwürfe). The check composes the whole mail (entwurfAntrag). The approval page shows
// it, and exactly that is written into the drafts folder of the account (internal/drafts). Nothing here can send a mail. An agent can change
// what it has written itself, as long as the owner has not; the owner can bring a draft into another mailbox (entwurfPostfach).

// entwurfAntrag: a draft to write.
type entwurfAntrag struct {
	account  string
	draft    drafts.Draft
	bisher   *drafts.Known // the draft it is to replace; nil: a new one
	antwort  bool          // to a mail; its sender and subject are nothing for the log
	hinweise []string      // for the owner, about the recipients
	notes    []string      // the same for the agent
}

// entwurfInhalt is the draft on the approval page.
type entwurfInhalt struct {
	Konto    string           `json:"konto"`
	Von      drafts.Address   `json:"von"`
	An       []drafts.Address `json:"an"`
	Cc       []drafts.Address `json:"cc"`
	Betreff  string           `json:"betreff"`
	Text     string           `json:"text"`
	Zitat    string           `json:"zitat,omitempty"`
	Antwort  bool             `json:"antwort"`
	Ersetzt  string           `json:"ersetzt,omitempty"` // when the draft was written that it replaces
	Aus      string           `json:"aus,omitempty"`     // the account that one lies in, if it is another
	Hinweise []string         `json:"hinweise"`
}

func (a *entwurfAntrag) inhalt() *entwurfInhalt {
	d := a.draft
	out := &entwurfInhalt{Konto: a.account, Von: d.From, An: append([]drafts.Address{}, d.To...), Cc: append([]drafts.Address{}, d.Cc...),
		Betreff: d.Subject, Text: d.Text, Zitat: d.Quote, Antwort: a.antwort, Hinweise: append([]string{}, a.hinweise...)}
	if a.bisher != nil {
		out.Ersetzt = a.bisher.At.UTC().Format(time.RFC3339)
		if a.bisher.Account != a.account {
			out.Aus = a.bisher.Account
		}
	}
	return out
}

type newDraftIn struct {
	Account string   `json:"account,omitempty" jsonschema:"the account to write from (name from list_accounts). May be left out if only one is open to you"`
	To      []string `json:"to,omitempty" jsonschema:"recipients, each as anna@example.org or Anna Berger <anna@example.org>. May be left out if you do not know the address: the user fills it in"`
	Cc      []string `json:"cc,omitempty" jsonschema:"recipients of a copy"`
	Subject string   `json:"subject" jsonschema:"the subject, in one line"`
	Text    string   `json:"text" jsonschema:"the whole text as plain text, with greeting and closing. An empty line between paragraphs, no line breaks within one"`
}

type replyDraftIn struct {
	ID       string `json:"id" jsonschema:"id of the mail to reply to, from search_mails"`
	Text     string `json:"text" jsonschema:"your reply as plain text, with greeting and closing. An empty line between paragraphs, no line breaks within one. The mail is quoted below it by itself"`
	ReplyAll bool   `json:"reply_all,omitempty" jsonschema:"also to the other recipients of the mail. Only if the user wants that"`
}

type changeDraftIn struct {
	ID      string    `json:"id" jsonschema:"the draft: draft_id from create_draft, draft_reply or change_draft, or the id search_mails gives it"`
	Text    *string   `json:"text,omitempty" jsonschema:"the whole new text as plain text, an empty line between paragraphs. Without the quoted mail, which stays below a reply. Leave out to keep the text"`
	Subject *string   `json:"subject,omitempty" jsonschema:"the new subject. Leave out to keep it"`
	To      *[]string `json:"to,omitempty" jsonschema:"all recipients from now on, each as anna@example.org or Anna Berger <anna@example.org>. Leave out to keep them"`
	Cc      *[]string `json:"cc,omitempty" jsonschema:"all recipients of a copy from now on; an empty list removes them. Leave out to keep them"`
	Account string    `json:"account,omitempty" jsonschema:"moves the draft into this account, to be sent from there. Leave out to keep it where it is"`
}

func (s *server) draftTools(a *agentSitzung) {
	gib(a, werkzeug[newDraftIn]{name: "create_draft", titel: "Write a draft", gruppe: "drafts", aendert: true,
		beschreibung: "Puts a new mail into the drafts folder of an account. It is not sent: the user checks it in their mail program and sends it from there. " +
			"To correct it afterwards use change_draft, another call makes another draft. Plain text, no attachments. To answer a mail use draft_reply.",
		pruefen: newDraftPruefen, tun: toolNewDraft, job: entwurfKey[newDraftIn]})
	gib(a, werkzeug[replyDraftIn]{name: "draft_reply", titel: "Write a reply as a draft", gruppe: "drafts", aendert: true,
		beschreibung: "Puts a reply to a mail into the drafts folder of the account the mail is in. It is not sent: the user checks it in their mail program and sends it from there. " +
			"Recipient, subject and the quoted mail come by themselves; it goes to the sender of the mail (or the Reply-To it names), and to all only with reply_all.",
		pruefen: replyDraftPruefen, tun: toolReplyDraft, job: entwurfKey[replyDraftIn]})
	gib(a, werkzeug[changeDraftIn]{name: "change_draft", titel: "Change a draft", gruppe: "drafts", aendert: true,
		beschreibung: "Changes a draft you wrote yourself in the last 30 days: text, subject, recipients, or the account it lies in. Use it instead of writing another draft. " +
			"Give only what is to change. Once the user has edited the draft, it is theirs and stays as it is. The former version goes to the trash.",
		pruefen: changeDraftPruefen, tun: toolChangeDraft, job: entwurfKey[changeDraftIn]})
}

// entwurfKey: the same arguments are the same job.
func entwurfKey[In any](in In) string {
	raw, _ := json.Marshal(in)
	sum := sha256.Sum256(raw)
	return fmt.Sprintf("draft|%T|%s", in, hex.EncodeToString(sum[:]))
}

func pruefeText(text string) error {
	if drafts.CleanText(text) == "" {
		return errors.New("The text is empty.")
	}
	if n := utf8.RuneCountInString(text); n > drafts.TextMax {
		return fmt.Errorf("The text has %d characters, a draft may have %d.", n, drafts.TextMax)
	}
	return nil
}

// absender: the address of the account, with the name that its newest sent mail carries.
func (s *server) absender(account string) (drafts.Address, error) {
	k, err := s.Accounts.Get(account)
	if err != nil {
		return drafts.Address{}, err
	}
	address, err := drafts.CleanAddress(k.Imap.User)
	if err != nil { // some providers have a user name for the login
		address = ""
	}
	name, from, err := s.Search.SentAs(account, address)
	if err != nil {
		return drafts.Address{}, err
	}
	if address == "" {
		address = from
	}
	a, err := drafts.MakeAddress(name, address)
	if err != nil {
		return a, errors.New("Mail-Tools does not know the e-mail address of this account: its login is none, and no sent mail is in the backup.")
	}
	return a, nil
}

// entwurfAnfrage: the request for a draft that is composed already.
func (c *aufruf) entwurfAnfrage(a *entwurfAntrag) (*anfrage, error) {
	if c.s.drafts.File == "" {
		return nil, errors.New("This Mail-Tools cannot write drafts.")
	}
	konten := []string{a.account}
	if a.bisher != nil && a.bisher.Account != a.account {
		konten = append(konten, a.bisher.Account)
	}
	if !envPassword() {
		missing, err := c.s.Vault.Missing(konten)
		if err != nil {
			return nil, err
		}
		if len(missing) > 0 {
			return nil, errors.New(lang.Prompt("Mail-Tools has no password for this account. The user sets it on the page „Postfächer“."))
		}
	}
	c.antrag = a
	q := &anfrage{Titel: lang.T("Neue Mail als Entwurf ablegen?"), Kurz: entwurfText(a), Tresor: true, konkret: []any{a.account, a.draft}, konten: konten}
	switch {
	case a.bisher != nil:
		q.Titel, q.konkret = lang.T("Entwurf ändern?"), []any{a.account, a.draft, a.bisher.Key, a.bisher.Version}
	case a.antwort:
		q.Titel = lang.T("Antwort als Entwurf ablegen?")
	}
	return q, nil
}

func adressen(list []drafts.Address) string {
	out := []string{}
	for _, a := range list {
		out = append(out, a.Address)
	}
	return strings.Join(out, ", ")
}

// entwurfText for the log: what the agent wrote itself, but nothing of the mail it replies to.
func entwurfText(a *entwurfAntrag) string {
	if a.antwort && a.bisher != nil {
		return lang.T("Antwort im Entwurf geändert")
	}
	if a.antwort {
		return lang.T("Antwort als Entwurf")
	}
	text := lang.T("Entwurf „")
	if a.bisher != nil {
		text = lang.T("Entwurf geändert: „")
	}
	text += kuerze(a.draft.Subject, 100) + lang.T("“")
	if len(a.draft.To) > 0 {
		text += lang.T(" an ") + kuerze(adressen(a.draft.To), 200)
	}
	return text
}

// empfaenger reads the recipients an agent names.
func empfaenger(to, cc []string) (outTo, outCc []drafts.Address, err error) {
	if len(to)+len(cc) > drafts.RecipientsMax {
		return nil, nil, fmt.Errorf("Too many recipients: a draft may have %d.", drafts.RecipientsMax)
	}
	read := func(in []string) (out []drafts.Address) {
		for _, x := range in {
			a, e := drafts.ParseAddress(x)
			if e != nil && err == nil {
				err = e
			}
			out = append(out, a)
		}
		return out
	}
	outTo, outCc = drafts.Recipients(read(to), read(cc))
	return outTo, outCc, err
}

func newDraftPruefen(c *aufruf, in *newDraftIn) (*anfrage, error) {
	account := in.Account // in stays as it came: it is the key of the job
	if err := c.konto(&anfrage{}, &account); err != nil {
		return nil, err
	}
	if account == "" {
		if own := c.scope.Accounts(); len(own) > 1 {
			return nil, fmt.Errorf("Name the account to write from: %s.", strings.Join(own, ", "))
		} else {
			account = own[0]
		}
	}
	if err := pruefeText(in.Text); err != nil {
		return nil, err
	}
	subject := drafts.CleanSubject(in.Subject)
	if subject == "" {
		return nil, errors.New("The subject is empty.")
	}
	to, cc, err := empfaenger(in.To, in.Cc)
	if err != nil {
		return nil, err
	}
	from, err := c.s.absender(account)
	if err != nil {
		return nil, err
	}
	return c.entwurfAnfrage(&entwurfAntrag{account: account,
		draft: drafts.Draft{From: from, To: to, Cc: cc, Subject: subject, Text: drafts.CleanText(in.Text)}})
}

func replyDraftPruefen(c *aufruf, in *replyDraftIn) (*anfrage, error) {
	account, m, err := c.s.Search.ScopedMail(c.scope, strings.TrimSpace(in.ID))
	if err != nil {
		return nil, err
	}
	if err := pruefeText(in.Text); err != nil {
		return nil, err
	}
	from, err := c.s.absender(account)
	if err != nil {
		return nil, err
	}
	r, err := drafts.MakeReply(m, from, in.Text, in.ReplyAll)
	if err != nil {
		return nil, err
	}
	a := &entwurfAntrag{account: account, draft: r.Draft, antwort: true}
	if r.Elsewhere != "" {
		a.hinweise = append(a.hinweise, lang.T("Die Mail kam von ")+r.Elsewhere+lang.T(", will die Antwort aber an eine andere Adresse. Dorthin geht der Entwurf."))
		a.notes = append(a.notes, "The mail came from "+r.Elsewhere+" but asks for replies to another address, which the draft goes to. Tell the user.")
	}
	if len(r.Skipped) > 0 {
		list := kuerze(strings.Join(r.Skipped, ", "), 300)
		a.hinweise = append(a.hinweise, lang.T("Nicht dabei, weil die Adresse nicht stimmt: ")+list)
		a.notes = append(a.notes, "Left out, because the address is not valid: "+list)
	}
	return c.entwurfAnfrage(a)
}

var (
	errEntwurfFremd = errors.New("You did not write this draft, or it is older than 30 days, so you cannot change it. If the user wants another version, write a new draft and tell them which one it replaces.")
	errEntwurfNeuer = errors.New("This draft has been changed since you asked. Call change_draft again.")
)

func changeDraftPruefen(c *aufruf, in *changeDraftIn) (*anfrage, error) {
	id := strings.TrimSpace(in.ID)
	all, err := c.s.drafts.Known()
	if err != nil {
		return nil, err
	}
	k, ok := all[id]
	if !ok && c.s.Search != nil && strings.Contains(id, "-") {
		account, m, err := c.s.Search.ScopedMail(c.scope, id)
		if err != nil {
			return nil, err
		}
		if k, ok, err = c.s.drafts.ByMessageID(account, m.MessageID); err != nil {
			return nil, err
		}
	}
	if !ok || k.Agent != c.agent.ID {
		return nil, errEntwurfFremd
	}
	if !slices.Contains(c.scope.Accounts(), k.Account) {
		return nil, errors.New("This draft now lies in an account you cannot use, so you cannot change it.")
	}
	if in.Text == nil && in.Subject == nil && in.To == nil && in.Cc == nil && in.Account == "" {
		return nil, errors.New("Say what is to change: text, subject, to, cc or account.")
	}
	d, account := k.Content, k.Account
	if in.Account != "" {
		account = in.Account
		if err := c.konto(&anfrage{}, &account); err != nil {
			return nil, err
		}
	}
	if account != k.Account {
		if d.From, err = c.s.absender(account); err != nil {
			return nil, err
		}
	}
	if in.Text != nil {
		if err := pruefeText(*in.Text); err != nil {
			return nil, err
		}
		d.Text = drafts.CleanText(*in.Text)
	}
	if in.Subject != nil {
		if d.Subject = drafts.CleanSubject(*in.Subject); d.Subject == "" {
			return nil, errors.New("The subject is empty.")
		}
	}
	if in.To != nil || in.Cc != nil {
		var to, cc []drafts.Address
		var a, b []string
		if in.To != nil {
			a = *in.To
		}
		if in.Cc != nil {
			b = *in.Cc
		}
		if to, cc, err = empfaenger(a, b); err != nil {
			return nil, err
		}
		if in.To == nil {
			to = d.To
		}
		if in.Cc == nil {
			cc = d.Cc
		}
		d.To, d.Cc = drafts.Recipients(to, cc)
		if len(d.To)+len(d.Cc) > drafts.RecipientsMax {
			return nil, fmt.Errorf("Too many recipients: a draft may have %d.", drafts.RecipientsMax)
		}
	}
	return c.entwurfAnfrage(&entwurfAntrag{account: account, draft: d, bisher: &k, antwort: d.InReplyTo != "" || d.Quote != ""})
}

// entwurfNoch: the draft is still the version the agent wants to change.
func (s *server) entwurfNoch(k *drafts.Known) error {
	all, err := s.drafts.Known()
	if err != nil {
		return err
	}
	if all[k.Key].Version != k.Version {
		return antragFehler(lang.T("Den Entwurf gibt es inzwischen in einer anderen Fassung. Der Agent muss neu fragen."), errEntwurfNeuer.Error())
	}
	return nil
}

func toolChangeDraft(ctx context.Context, c *aufruf, in changeDraftIn) (any, error) {
	return c.legeAb(ctx, entwurfKey(in))
}

func toolNewDraft(ctx context.Context, c *aufruf, in newDraftIn) (any, error) {
	return c.legeAb(ctx, entwurfKey(in))
}

func toolReplyDraft(ctx context.Context, c *aufruf, in replyDraftIn) (any, error) {
	return c.legeAb(ctx, entwurfKey(in))
}

// entwurfZeit: how long one draft may take, with all attempts
const entwurfZeit = 10 * time.Minute

// entwurfTimeouts: an agent waits for this
var entwurfTimeouts = imapx.Timeouts{Connect: 30 * time.Second, Greeting: 15 * time.Second, Socket: time.Minute}

// legeAb writes the approved draft. That goes on when the call stops waiting, and the same call gets the result.
func (c *aufruf) legeAb(ctx context.Context, key string) (any, error) {
	c.zeige("Writing the draft")
	v, fertig, err := c.lauf(ctx, key, func() (func() (any, error), error) {
		a := c.antrag.(*entwurfAntrag)
		c.s.agenten.aktiv.Add(1) // a restart waits until it is written
		return func() (any, error) {
			defer c.s.agenten.aktiv.Add(-1)
			return c.schreibe(a)
		}, nil
	})
	if err != nil {
		return nil, err
	}
	if !fertig {
		return map[string]any{"status": nochDabei}, nil
	}
	return v, nil
}

// entwurfVerbindung connects to the accounts of a draft; which access it gets, drafts asks for: adding and putting a former version away, which every
// method allows.
func (s *server) entwurfVerbindung() drafts.Connect {
	return func(ctx context.Context, account string, access imapx.Access) (*imapx.Conn, error) {
		_, cred, err := sorter.LoadAccount(s.Accounts, s.Vault, account, nil) // Windows Hello may ask
		if err != nil {
			return nil, err
		}
		o := s.IMAP
		o.Access = access
		if o.Timeouts == (imapx.Timeouts{}) {
			o.Timeouts = entwurfTimeouts
		}
		conn, err := imapx.Dial(ctx, cred, o)
		if err != nil && ctx.Err() == nil {
			err = errors.New(imapx.Fehlertext(err, cred.Host, cred.Port))
		}
		return conn, err
	}
}

func (c *aufruf) schreibe(a *entwurfAntrag) (any, error) {
	s := c.s
	ctx, ende := context.WithTimeout(context.Background(), entwurfZeit)
	defer ende()
	var saved drafts.Saved
	var err error
	if a.bisher != nil {
		saved, err = s.drafts.Change(ctx, *a.bisher, a.account, a.draft, s.entwurfVerbindung())
	} else {
		saved, err = s.drafts.Save(ctx, a.account, c.agent.ID, a.draft, s.entwurfVerbindung())
	}
	konto := s.kontoName(a.account)
	was := entwurfText(a)
	effekt := agents.Effect{Draft: &agents.Draft{Account: a.account, Folder: saved.Folder, Key: saved.Key}}
	switch {
	case errors.Is(err, drafts.ErrEdited):
		return nil, errors.New("The user has changed this draft in their mail program, so it is theirs now and stays as it is. Tell them what you would change, or write a new draft if they want one.")
	case errors.Is(err, drafts.ErrGone):
		return nil, errors.New("This draft is no longer in the drafts folder: the user has sent, deleted or saved it anew in their mail program. Nothing was written. Ask them before you write a new one.")
	case errors.Is(err, drafts.ErrOther), errors.Is(err, drafts.ErrUnknown):
		return nil, errEntwurfNeuer
	case errors.Is(err, drafts.ErrNoTrash):
		return nil, errors.New("This account has no trash on the mail server where the former version could go, so nothing was changed.")
	case errors.Is(err, drafts.ErrNoFolder):
		return nil, errors.New("This account has no drafts folder on the mail server, so nothing was written. The user can create one in their mail program, named Drafts or Entwürfe.")
	case errors.Is(err, drafts.ErrUnclear):
		c.aenderung(was+lang.T(" im Postfach ")+konto+lang.T(": unklar, ob er angekommen ist"), effekt, true,
			lang.T("wollte einen Entwurf ablegen"), lang.T("Die Verbindung zu ")+konto+lang.T(" brach ab. Ob der Entwurf angekommen ist, ist unklar."))
		return nil, errors.New("The connection to the mail server broke, and it is unclear whether the draft arrived. " +
			"Repeat exactly the same call later, with the same words: Mail-Tools then looks for the draft first and does not write it twice. Or ask the user to look into the drafts folder.")
	case err != nil:
		return nil, fmt.Errorf("Nothing was written: %s", fehlertext(err))
	}
	out := map[string]any{"draft_id": saved.Key, "saved": true, "sent": false, "account": a.account, "folder": saved.Folder, "from": a.draft.From.String(), "to": lesbar(a.draft.To), "subject": a.draft.Subject}
	if len(a.draft.Cc) > 0 {
		out["cc"] = lesbar(a.draft.Cc)
	}
	notes := append([]string{}, a.notes...)
	if saved.Left {
		notes = append(notes, "The former version still lies in the drafts folder beside the new one, because it could not be moved to the trash. Tell the user so.")
	}
	if saved.Before {
		out["saved"], out["already_there"] = false, true
		notes = append(notes, "Nothing new was written: the same draft was there already. Tell the user so.")
	} else {
		text := lang.T("„") + kuerze(a.draft.Subject, 60) + lang.T("“")
		if len(a.draft.To) > 0 {
			text += lang.T(" an ") + kuerze(adressen(a.draft.To), 60)
		}
		titel := lang.T("hat einen Entwurf abgelegt")
		if a.bisher != nil {
			titel = lang.T("hat einen Entwurf geändert")
		}
		c.aenderung(was+lang.T(" in „")+saved.Folder+lang.T("“ (")+konto+")", effekt, false, titel, text+", "+konto+".")
	}
	out["note"] = strings.Join(append(notes, "Nothing was sent. The user checks the draft in their mail program and sends it from there."), " ")
	return out, nil
}

func lesbar(list []drafts.Address) []string {
	out := []string{}
	for _, a := range list {
		out = append(out, a.String())
	}
	return out
}

// --- The owner brings a draft into another mailbox, from the log of the agents

// entwurfPostfach: POST { konto } for the draft {key}
func (s *server) entwurfPostfach(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Konto string `json:"konto"`
	}
	nein := func(code int, text string) { sendJSON(w, code, apiError{Error: text}) }
	if err := body(r, &in); err != nil {
		nein(400, lang.T("Ungültige Anfrage: ")+err.Error())
		return
	}
	all, err := s.drafts.Known()
	if err != nil {
		nein(500, fehlertext(err))
		return
	}
	k, ok := all[r.PathValue("key")]
	if !ok {
		nein(404, lang.T("Mail-Tools kennt diesen Entwurf nicht mehr. Seite neu laden."))
		return
	}
	if _, err := s.Accounts.Get(in.Konto); err != nil {
		nein(404, lang.T("Dieses Postfach gibt es nicht mehr. Seite neu laden."))
		return
	}
	von, err := s.absender(in.Konto)
	if err != nil {
		nein(409, lang.T("Mail-Tools kennt die Mailadresse dieses Postfachs noch nicht. Sichere es erst einmal."))
		return
	}
	s.agenten.aktiv.Add(1) // a restart waits until it is written
	defer s.agenten.aktiv.Add(-1)
	ctx, ende := context.WithTimeout(context.WithoutCancel(r.Context()), entwurfZeit) // also when the page is closed
	defer ende()
	saved, err := s.drafts.MoveTo(ctx, k, in.Konto, von, s.entwurfVerbindung())
	switch {
	case errors.Is(err, drafts.ErrGone):
		nein(409, lang.T("Der Entwurf liegt nicht mehr so in %s, wie der Agent ihn abgelegt hat: Du hast ihn verschickt, gelöscht oder im Mailprogramm neu gespeichert.", s.kontoName(k.Account)))
	case errors.Is(err, drafts.ErrOther), errors.Is(err, drafts.ErrUnknown):
		nein(409, lang.T("Der Agent hat den Entwurf gerade geändert. Versuche es noch einmal."))
	case errors.Is(err, drafts.ErrNoFolder):
		nein(409, lang.T("%s hat keinen Entwurfsordner. Lege in deinem Mailprogramm einen an, dann geht es.", s.kontoName(in.Konto)))
	case errors.Is(err, drafts.ErrNoTrash):
		nein(409, lang.T("%s hat keinen Papierkorb, in den die bisherige Fassung könnte. Der Entwurf ist geblieben, wo er war.", s.kontoName(k.Account)))
	case errors.Is(err, drafts.ErrUnclear):
		nein(502, lang.T("Die Verbindung brach ab. Ob der Entwurf angekommen ist, ist unklar. Versuche es noch einmal: Mail-Tools sieht dann erst nach."))
	case err != nil:
		nein(502, lang.T("Der Entwurf ist geblieben, wo er war: ")+fehlertext(err))
	default:
		sendJSON(w, 200, map[string]any{"ok": true, "ordner": saved.Folder, "rest": saved.Left})
	}
}
