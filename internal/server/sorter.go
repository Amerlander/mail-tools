package server

import (
	"net/http"
	"slices"
	"strings"
	"time"

	"mail-tools/internal/jsonx"
	"mail-tools/internal/lang"
	"mail-tools/internal/rules"
	"mail-tools/internal/sorter"
)

// --- API: Regeln anzeigen und eine Mail pruefen (Sorter). Sortieren selbst kommt mit dem IMAP-Teil (W6).

// erstesSortierKonto wie Object.keys(await readAccounts())[0]: das erste Konto mit sorter.enabled ("" ohne).
func (s *server) erstesSortierKonto() (string, error) {
	list, err := s.Accounts.List()
	if err != nil {
		return "", err
	}
	for _, k := range list {
		if k.Sorter.Enabled {
			return k.Name, nil
		}
	}
	return "", nil
}

func (s *server) sorterRules(w http.ResponseWriter, r *http.Request) {
	account := r.URL.Query().Get("account")
	if account == "" {
		var err error
		if account, err = s.erstesSortierKonto(); err != nil {
			sendJSON(w, 500, apiError{Error: fehlertext(err)})
			return
		}
	}
	rs, err := s.Rules().Load(account)
	if err != nil {
		sendJSON(w, 500, apiError{Error: fehlertext(err)})
		return
	}
	sendJSON(w, 200, s.regelAnsicht(rs, account))
}

func (s *server) sorterCheck(w http.ResponseWriter, r *http.Request) {
	var b map[string]any
	if err := body(r, &b); err != nil {
		sendJSON(w, 400, apiError{Error: lang.T("Ungültige Anfrage: ") + err.Error()})
		return
	}
	// const { account, from = '', to = '', subject = '', body = '' } = req.body; String(...)
	feld := func(k string) string {
		v, ok := b[k]
		if !ok {
			return ""
		}
		return jsonx.String(v)
	}
	account := ""
	if jsonx.Truthy(b["account"]) {
		account = feld("account")
	} else {
		var err error
		if account, err = s.erstesSortierKonto(); err != nil {
			sendJSON(w, 400, apiError{Error: fehlertext(err)})
			return
		}
	}
	rs, err := s.Rules().Load(account)
	if err != nil {
		sendJSON(w, 400, apiError{Error: fehlertext(err)})
		return
	}
	origin := feld("origin")
	if origin != "" && !slices.Contains(rules.Origins, origin) {
		sendJSON(w, 400, apiError{Error: lang.T("Unbekannte Herkunft: ") + origin})
		return
	}
	now := time.Now() // the mail has just arrived, so nobody has read it
	msg := &rules.Message{From: rules.SenderText(feld("from")), To: feld("to"), Subject: feld("subject"), Date: now, Arrived: now, Now: now,
		Headers: map[string]string{"reply-to": feld("replyTo")}, Origin: origin, Unread: true}
	// Textauszug (optional): mit Text laufen beide Durchgaenge, ohne Text nur die Regeln ohne Inhalt
	text := ""
	if b["body"] != nil {
		text = rules.Cut(feld("body"))
	}
	if strings.TrimSpace(text) != "" {
		msg.Excerpt(text)
	}
	senders, err := s.bekannte(account)
	if err != nil {
		sendJSON(w, 500, apiError{Error: fehlertext(err)})
		return
	}
	if k, err := s.Accounts.Get(account); err == nil { // the mail arrives in the default folder, and only the rules there count
		rs = sorter.StandardRules(rs, sorter.ConfOf(k))
	}
	rule, spared := senders.Classify(rs, msg, "")
	later := senders.AfterWait(rs, msg, "", rule)
	then := later.Then
	wait := func(res map[string]any) {
		res["waits"], res["waitsRead"] = "", later.Read
		if !later.Until.IsZero() {
			res["waits"] = rules.AgeText(later.Until.Sub(now))
		}
	}
	if rule == nil {
		res := map[string]any{"id": nil, "bodyGiven": msg.Body != nil}
		if spared != nil {
			res["spared"] = spared.ID // a spam rule, but the owner knows the sender
		} else if then != nil && !then.Off && !then.Stays() { // one matches once the mail is read
			wait(res)
			res["then"], res["thenPath"] = then.ID, s.ordnerName(account)(then)
		}
		sendJSON(w, 200, res)
		return
	}
	res := map[string]any{"id": rule.ID, "file": rule.File, "folderPath": s.ordnerName(account)(rule), "content": rule.UsesBody()}
	if rule.Off {
		res["off"], res["group"] = true, rule.Group
	} else if rule.Suggest {
		res["suggest"] = true // the mail stays until the owner has gone through it
	}
	if rule.Waits() {
		wait(res)
		if then != nil && then.Off {
			res["then"], res["thenGroup"] = then.ID, then.Group
		} else if then != nil && !then.Stays() {
			res["then"], res["thenPath"] = then.ID, s.ordnerName(account)(then)
		}
	}
	sendJSON(w, 200, res)
}
