package server

import (
	"cmp"
	"net/http"
	"os"
	"slices"
	"time"

	"mail-tools/internal/backup"
	"mail-tools/internal/rules"
	"mail-tools/internal/search"
	"mail-tools/internal/sorter"
)

// --- API: the rules and one mail, for an open mail (mailvorschau.js): which rules have moved it, by the log, and which rules for spam match it and
// do not count, because their group is switched off or the owner knows the sender. Those are a hint that a mail is worth a second look although
// nobody took it for spam. What matches is said by the rules, and by whom the owner knows, of today.

// mailRegeln: without anything in it no rule matches the mail.
type mailRegeln struct {
	Own    bool         `json:"own,omitempty"`  // one the owner sent or drafted, no rule ever sees it
	Moves  []mailWeg    `json:"moves"`          // the oldest first
	Fits   *mailTreffer `json:"fits,omitempty"` // the rule that matches; only of a mail no run has moved
	Passed []mailVorbei `json:"passed"`
}

// mailWeg: a move of the log. Text and Gone are those of the rule, if it was one (OHNE_REGEL in bausteine.js).
type mailWeg struct {
	Rule   string `json:"rule"`
	Text   string `json:"text,omitempty"`
	Gone   bool   `json:"gone,omitempty"`
	Folder string `json:"folder"`
	RunID  string `json:"runId"`               // as a time when it was
	Chosen bool   `json:"suggested,omitempty"` // the rule only suggested it, and the owner moved it
}

type mailRegel struct {
	Rule   string `json:"rule"`
	Text   string `json:"text"`
	Folder string `json:"folder"`
}

type mailTreffer struct {
	mailRegel
	Stays   bool   `json:"stays,omitempty"`   // it leaves the mail in the inbox
	Read    bool   `json:"read,omitempty"`    // it moves the mail only once it is read
	Until   string `json:"until,omitempty"`   // and not before that
	Suggest bool   `json:"suggest,omitempty"` // it only suggests to move it
	Group   string `json:"group,omitempty"`   // it moves nothing, this group of it is switched off
}

// mailVorbei: a rule for spam that does not count.
type mailVorbei struct {
	mailRegel
	Note  string `json:"note,omitempty"`  // what its author says about it, of a rule that says nothing about the mail (rules.Says)
	Known bool   `json:"known,omitempty"` // because the owner knows the sender
	Group string `json:"group,omitempty"` // because this group is switched off
}

func (s *server) sucheRegeln(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	file, _, err := s.Search.EmlFile(id)
	if err != nil {
		sucheFehler(w, err)
		return
	}
	account, folder, err := s.Search.MailPlace(id)
	if err != nil {
		sucheFehler(w, err)
		return
	}
	if search.IsOwnFolder(folder) {
		sendJSON(w, 200, mailRegeln{Own: true, Moves: []mailWeg{}, Passed: []mailVorbei{}})
		return
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		sucheFehler(w, err)
		return
	}
	out, err := s.mailRegeln(account, folder, raw)
	if err != nil {
		sendJSON(w, 500, apiError{Error: fehlertext(err)})
		return
	}
	sendJSON(w, 200, out)
}

// mailRegeln: raw is the mail of that account, from the backup or the mail server. folder: where it lies in the backup, empty if that does not matter.
func (s *server) mailRegeln(account, folder string, raw []byte) (*mailRegeln, error) {
	src := s.Rules()
	rs, err := src.Load(account)
	if err != nil {
		return nil, err
	}
	msg, messageID, err := backup.WholeMessage(raw, s.Search.Judge(account))
	if err != nil {
		return nil, err
	}
	out := &mailRegeln{Moves: []mailWeg{}, Passed: []mailVorbei{}}
	if err := s.mailWege(out, src, account, messageID); err != nil {
		return nil, err
	}

	var senders *search.Senders
	rule, _ := senders.Classify(rs, msg, "INBOX")
	if rule != nil && !rule.Own && search.ToSpam(rule) { // only then it matters whom the owner knows, and to ask that goes through the whole index
		if senders, err = s.bekannte(account); err != nil {
			return nil, err
		}
		rule, _ = senders.Classify(rs, msg, "INBOX")
	}
	name := s.ordnerName(account)
	regel := func(r *rules.Rule) mailRegel { return mailRegel{r.ID, r.OnMail(), name(r)} }
	for _, p := range senders.Passed(rs, msg, "INBOX") {
		// The folder as the rules call it, which says what kind of spam it is; an account may keep all of it in one
		v := mailVorbei{mailRegel: mailRegel{p.Rule.ID, p.Rule.OnMail(), p.Rule.FolderName()}, Known: p.Known}
		if p.Rule.Says.String() == "" { // else it is said already, and the note is for whoever maintains the rule
			v.Note = p.Rule.Note
		}
		if !p.Known {
			v.Group = p.Rule.Group
		}
		out.Passed = append(out.Passed, v)
	}
	all := rs
	if there := s.regelnDort(rs, account, folder); there != nil { // in a folder with rules of its own only those count
		rs = there
		rule, _ = senders.Classify(rs, msg, "INBOX")
	}
	if rule == nil || len(out.Moves) > 0 || slices.ContainsFunc(out.Passed, func(v mailVorbei) bool { return v.Rule == rule.ID }) {
		return out, nil
	}
	named := all[slices.IndexFunc(all, func(r *rules.Rule) bool { return r.ID == rule.ID })] // regelnDort has left out the folder, which its label says
	out.Fits = &mailTreffer{mailRegel: regel(named), Stays: rule.Stays(), Suggest: rule.Suggest}
	if rule.Off {
		out.Fits.Group = rule.Group
	}
	// The backup knows neither when the mail arrived nor whether it was read. To say what a rule waits for, its date will do
	fresh := *msg
	fresh.Unread, fresh.Arrived, fresh.Now = true, msg.Date, time.Now()
	first, _ := senders.Classify(rs, &fresh, "INBOX")
	if w := senders.AfterWait(rs, &fresh, "INBOX", first); w.Then != nil && w.Then.ID == rule.ID && !rule.Stays() {
		out.Fits.Read = w.Read
		if !w.Until.IsZero() {
			out.Fits.Until = isoZeit(&w.Until)
		}
	}
	return out, nil
}

// mailWege: what the log says about the mail.
func (s *server) mailWege(out *mailRegeln, src rules.Source, account, messageID string) error {
	moves, err := sorter.MovesOf(s.StateDir, account, messageID)
	if err != nil || len(moves) == 0 {
		return err
	}
	ziele := s.zielNamen()
	var ids []string
	for _, m := range moves {
		out.Moves = append(out.Moves, mailWeg{Rule: m.Rule, Folder: ziele.wort(m.Dest), RunID: m.RunID, Chosen: m.Suggested})
		ids = append(ids, m.Rule)
	}
	names := src.Names(ids)
	for i := range out.Moves {
		n := names[out.Moves[i].Rule]
		out.Moves[i].Text, out.Moves[i].Gone = cmp.Or(n.Says, n.Label), n.Gone
	}
	return nil
}
