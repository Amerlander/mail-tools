package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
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
// it, and exactly that is written into the drafts folder of the account (internal/drafts). Nothing here can send a mail.

// entwurfAntrag: a draft to write.
type entwurfAntrag struct {
	account  string
	draft    drafts.Draft
	antwort  bool     // to a mail; its sender and subject are nothing for the log
	hinweise []string // for the owner, about the recipients
	notes    []string // the same for the agent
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
	Hinweise []string         `json:"hinweise"`
}

func (a *entwurfAntrag) inhalt() *entwurfInhalt {
	d := a.draft
	return &entwurfInhalt{Konto: a.account, Von: d.From, An: append([]drafts.Address{}, d.To...), Cc: append([]drafts.Address{}, d.Cc...),
		Betreff: d.Subject, Text: d.Text, Zitat: d.Quote, Antwort: a.antwort, Hinweise: append([]string{}, a.hinweise...)}
}

type newDraftIn struct {
	Account string   `json:"account,omitempty" jsonschema:"the account to write from (name from list_accounts). May be left out if only one is open to you"`
	To      []string `json:"to,omitempty" jsonschema:"recipients, each as anna@example.org or Anna Berger <anna@example.org>. May be left out if you do not know the address: the user fills it in"`
	Cc      []string `json:"cc,omitempty" jsonschema:"recipients of a copy"`
	Subject string   `json:"subject" jsonschema:"the subject, in one line"`
	Text    string   `json:"text" jsonschema:"the whole text as plain text, with greeting and closing"`
}

type replyDraftIn struct {
	ID       string `json:"id" jsonschema:"id of the mail to reply to, from search_mails"`
	Text     string `json:"text" jsonschema:"your reply as plain text, with greeting and closing. The mail is quoted below it by itself"`
	ReplyAll bool   `json:"reply_all,omitempty" jsonschema:"also to the other recipients of the mail. Only if the user wants that"`
}

func (s *server) draftTools(a *agentSitzung) {
	gib(a, werkzeug[newDraftIn]{name: "create_draft", titel: "Write a draft", gruppe: "drafts", aendert: true,
		beschreibung: "Puts a new mail into the drafts folder of an account. It is not sent: the user checks it in their mail program and sends it from there. " +
			"A draft cannot be changed or deleted afterwards, another call makes another draft. Plain text, no attachments. To answer a mail use draft_reply.",
		pruefen: newDraftPruefen, tun: toolNewDraft, job: entwurfKey[newDraftIn]})
	gib(a, werkzeug[replyDraftIn]{name: "draft_reply", titel: "Write a reply as a draft", gruppe: "drafts", aendert: true,
		beschreibung: "Puts a reply to a mail into the drafts folder of the account the mail is in. It is not sent: the user checks it in their mail program and sends it from there. " +
			"Recipient, subject and the quoted mail come by themselves; it goes to the sender of the mail (or the Reply-To it names), and to all only with reply_all.",
		pruefen: replyDraftPruefen, tun: toolReplyDraft, job: entwurfKey[replyDraftIn]})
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
	if !envPassword() {
		missing, err := c.s.Vault.Missing([]string{a.account})
		if err != nil {
			return nil, err
		}
		if len(missing) > 0 {
			return nil, errors.New(lang.Prompt("Mail-Tools has no password for this account. The user sets it on the page „Postfächer“."))
		}
	}
	c.antrag = a
	q := &anfrage{Titel: lang.T("Neue Mail als Entwurf ablegen?"), Kurz: entwurfText(a), Tresor: true, konkret: []any{a.account, a.draft}}
	if a.antwort {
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
	if a.antwort {
		return lang.T("Antwort als Entwurf")
	}
	text := lang.T("Entwurf „") + kuerze(a.draft.Subject, 100) + lang.T("“")
	if len(a.draft.To) > 0 {
		text += lang.T(" an ") + kuerze(adressen(a.draft.To), 200)
	}
	return text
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
	if len(in.To)+len(in.Cc) > drafts.RecipientsMax {
		return nil, fmt.Errorf("Too many recipients: a draft may have %d.", drafts.RecipientsMax)
	}
	read := func(in []string) (out []drafts.Address, err error) {
		for _, x := range in {
			a, err := drafts.ParseAddress(x)
			if err != nil {
				return nil, err
			}
			out = append(out, a)
		}
		return out, nil
	}
	to, err := read(in.To)
	if err != nil {
		return nil, err
	}
	cc, err := read(in.Cc)
	if err != nil {
		return nil, err
	}
	to, cc = drafts.Recipients(to, cc)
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

func (c *aufruf) schreibe(a *entwurfAntrag) (any, error) {
	s := c.s
	ctx, ende := context.WithTimeout(context.Background(), entwurfZeit)
	defer ende()
	_, cred, err := sorter.LoadAccount(s.Accounts, s.Vault, a.account, nil) // Windows Hello may ask
	if err != nil {
		return nil, err
	}
	o := s.IMAP
	o.Access = imapx.Add // which every method allows
	if o.Timeouts == (imapx.Timeouts{}) {
		o.Timeouts = entwurfTimeouts
	}
	saved, err := s.drafts.Save(ctx, a.account, a.draft, func(ctx context.Context) (*imapx.Conn, error) {
		conn, err := imapx.Dial(ctx, cred, o)
		if err != nil && ctx.Err() == nil {
			err = errors.New(imapx.Fehlertext(err, cred.Host, cred.Port))
		}
		return conn, err
	})
	konto := s.kontoName(a.account)
	was := entwurfText(a)
	switch {
	case errors.Is(err, drafts.ErrNoFolder):
		return nil, errors.New("This account has no drafts folder on the mail server, so nothing was written. The user can create one in their mail program, named Drafts or Entwürfe.")
	case errors.Is(err, drafts.ErrUnclear):
		c.aenderung(was+lang.T(" im Postfach ")+konto+lang.T(": unklar, ob er angekommen ist"), agents.Effect{Draft: &agents.Draft{Account: a.account, Folder: saved.Folder}}, true,
			lang.T("wollte einen Entwurf ablegen"), lang.T("Die Verbindung zu ")+konto+lang.T(" brach ab. Ob der Entwurf angekommen ist, ist unklar."))
		return nil, errors.New("The connection to the mail server broke, and it is unclear whether the draft arrived. " +
			"Repeat exactly the same call later, with the same words: Mail-Tools then looks for the draft first and does not write it twice. Or ask the user to look into the drafts folder.")
	case err != nil:
		return nil, fmt.Errorf("Nothing was written: %s", fehlertext(err))
	}
	out := map[string]any{"saved": true, "sent": false, "account": a.account, "folder": saved.Folder, "from": a.draft.From.String(), "to": lesbar(a.draft.To), "subject": a.draft.Subject}
	if len(a.draft.Cc) > 0 {
		out["cc"] = lesbar(a.draft.Cc)
	}
	notes := append([]string{}, a.notes...)
	if saved.Before {
		out["saved"], out["already_there"] = false, true
		notes = append(notes, "Nothing new was written: the same draft was there already. Tell the user so.")
	} else {
		text := lang.T("„") + kuerze(a.draft.Subject, 60) + lang.T("“")
		if len(a.draft.To) > 0 {
			text += lang.T(" an ") + kuerze(adressen(a.draft.To), 60)
		}
		c.aenderung(was+lang.T(" in „")+saved.Folder+lang.T("“ (")+konto+")", agents.Effect{Draft: &agents.Draft{Account: a.account, Folder: saved.Folder}}, false,
			lang.T("hat einen Entwurf abgelegt"), text+", "+konto+".")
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
