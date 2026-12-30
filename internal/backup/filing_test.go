package backup

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"mail-tools/internal/accounts"
	"mail-tools/internal/imapx/imaptest"
	"mail-tools/internal/search"
	"mail-tools/internal/sendercheck"
	"mail-tools/internal/sorter"
)

// Which mails the rules may move: everywhere in the backup, except what is on the server of a sorted mailbox, what the owner filed, what was set aside for them,
// and what lies among the sent mails, the drafts, in spam or trash without a rule having put it there.
func TestPlanLeavesAlone(t *testing.T) {
	e, state := newResort(t), t.TempDir()
	var sortmap strings.Builder
	moved := func(folder, id, rule string) {
		e.lege(t, folder, id, gh(id+"@t"))
		fmt.Fprintf(&sortmap, `{"key":"%s@t","origin":"INBOX","current":"%s/%[1]s","prev":"INBOX/%[1]s","rule":"%[3]s","runId":"r"}`+"\n", id, folder, rule)
	}
	e.lege(t, "INBOX", "aufserver", gh("aufserver@t"))
	e.lege(t, "INBOX", "nurhier", gh("nurhier@t"))
	e.lege(t, "Kunden", "eigen", gh("eigen@t"))
	e.lege(t, "Spam", "fremd", gh("fremd@t"))
	e.lege(t, "Papierkorb", "weg", gh("weg@t"))
	e.lege(t, "Gesendet", "ich", gh("ich@t"))
	e.lege(t, "Entwürfe", "entwurf", gh("entwurf@t"))
	moved("Lesen", "sortiert", "r")
	moved("Spam", "regel", "r")
	moved("Kunden", "korrigiert", sorter.ManualRule)
	moved("Unbestätigt", "beiseite", sorter.UnconfirmedRule)
	moved("Kunden", "abgelegt", LookRule)
	moved("INBOX", "zurueck", LookRule)
	write(t, SortmapFileFor(e.dataDir, "konto"), sortmap.String())
	e.lege(t, "Kunden", "imlog", gh("imlog@t"))
	write(t, filepath.Join(state, "moves.jsonl"), `{"runId":"r","account":"konto","source":"INBOX","dest":"Kunden","rule":"`+sorter.ManualRule+`","messageId":"<imlog@t>"}`+"\n")

	for _, c := range []struct {
		name string
		o    PlanOptions
		want string
	}{
		{"backup sorted", PlanOptions{}, "INBOX/aufserver,INBOX/nurhier,INBOX/zurueck,Kunden/eigen,Lesen/sortiert,Spam/regel; 0 offered; 3 known"},
		{"mailbox sorted", PlanOptions{Sorted: true, OnServer: map[string]bool{"aufserver@t": true}},
			"INBOX/nurhier,INBOX/zurueck,Kunden/eigen,Lesen/sortiert,Spam/regel; 1 offered; 3 known"},
		{"chosen folders", PlanOptions{Folders: []string{"Kunden", "Spam"}}, "Kunden/abgelegt,Kunden/eigen,Kunden/imlog,Kunden/korrigiert,Spam/fremd,Spam/regel; 4 offered; 0 known"},
		{"what rules did", PlanOptions{Moved: true}, "Lesen/sortiert,Spam/regel; 0 offered; 0 known"},
		{"these", PlanOptions{Keys: map[string]bool{"nurhier@t": true, "fremd@t": true}}, "INBOX/nurhier; 0 offered; 0 known"},
	} {
		o := c.o
		o.DataDir, o.StateDir, o.Account, o.Rules = e.dataDir, state, "konto", compile(t, testRegeln)
		p := must(PlanAccount(t.Context(), o))
		if got := fmt.Sprintf("%s; %d offered; %d known", strings.Join(rels(p), ","), p.Offered, p.Known); got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.name, got, c.want)
		}
	}
}

// The rules of a folder: a mail goes on from there, one without a rule of the folder stays, and a folder without rules of its own has those of the inbox.
func TestPlanGoesOnFromFolderToFolder(t *testing.T) {
	e := newResort(t)
	rs := compile(t, `{"rules": [
		{"id": "alle", "folder": "lesen", "when": {"from": "notifications@github.com"}},
		{"id": "weiter", "folder": "dev", "sources": ["5 Lesen"], "when": {"subject": "Code"}}
	]}`)
	e.lege(t, "INBOX", "code", gh("code@t", "Code"))
	e.lege(t, "INBOX", "text", gh("text@t", "Text"))
	e.lege(t, "5 Lesen", "code2", gh("code2@t", "Code"))
	e.lege(t, "5 Lesen", "text2", gh("text2@t", "Text"))
	e.lege(t, "Kunden", "text3", gh("text3@t", "Text"))
	p := e.plan(t, rs)
	got := []string{}
	for _, it := range p.Items {
		got = append(got, it.Rel+" "+it.ToMailbox)
	}
	eq(t, strings.Join(got, ", "), "5 Lesen/code2 "+dev+", INBOX/code "+dev+", INBOX/text 5 Lesen, Kunden/text3 5 Lesen")
	e.apply(t, p, "")
	eq(t, len(e.plan(t, rs).Items), 0)
}

const filingRules = `{"rules": [
	{"id": "code", "folder": "dev", "when": {"subject": "Code", "origin": "unsigned"}},
	{"id": "anna", "folder": "lesen", "when": {"subject": ["Mail a", "Mail b", "Mail c"]}}
]}`

// files makes the account one whose backup is sorted by these rules.
func (e *restoreEnv) files(rules string, fill func(*PlanOptions, sorter.Dealings)) {
	e.method = accounts.SortBackup
	e.filing = func(_ string, dealings func(bool) sorter.Dealings) (PlanOptions, error) {
		o := PlanOptions{Rules: compile(e.T, rules)}
		if fill != nil {
			fill(&o, dealings(true))
		}
		return o, nil
	}
}

func (e *restoreEnv) again2() *ResortPlan {
	e.Helper()
	o := must(e.filing(restoreAccount, func(bool) sorter.Dealings { return sorter.Dealings{} }))
	o.DataDir, o.StateDir, o.Account = e.dir, e.state, restoreAccount
	return must(PlanAccount(context.Background(), o))
}

// Every new mail is filed once, when it is saved. What becomes of it in the mailbox afterwards changes nothing, and the mailbox stays as it is.
func TestBackupFilesNewMails(t *testing.T) {
	e := newDraftEnv(t, "Kunden", "Papierkorb", "Spam", "Gesendet", "*Entwürfe")
	e.state = t.TempDir()
	e.files(filingRules, nil)
	e.srv.Add(t, "INBOX", mailOf("a@x"))
	e.srv.Add(t, "INBOX", mailOf("z@x"))
	e.srv.Add(t, "Kunden", mailOf("b@x"))
	e.srv.Add(t, "Kunden", mailOf("y@x"))
	e.srv.Add(t, "Spam", mailOf("c@x"))
	e.srv.Add(t, "Gesendet", mailOf("a-ich@x"))
	r := e.backup("")
	eq(t, r.Filed, 2)
	want := map[string]string{"a@x": "5 Lesen", "z@x": "INBOX", "b@x": "5 Lesen", "y@x": "Kunden", "c@x": "Spam", "a-ich@x": "Gesendet"}
	e.lies(want)
	if exists(UnfiledFileFor(e.dir, restoreAccount)) {
		t.Error("something is still to be filed")
	}
	if runs := must(ListResortRuns(e.dir, []string{restoreAccount}, 0)); len(runs) != 0 {
		t.Errorf("runs: %+v", runs)
	}
	eq(t, len(e.again2().Items), 0)

	// Moved, deleted and marked as spam in the mail program
	e.byHand("INBOX", "Kunden", "a@x")
	e.byHand("INBOX", "Spam", "z@x")
	e.byHand("Kunden", "Papierkorb", "b@x")
	e.deleteOnServer("Kunden", "y@x")
	for range 2 {
		eq(t, e.follows(0).Filed, 0)
		e.lies(want)
	}
	e.run(t.Context(), AccountOptions{Mode: "voll"}) // there is nothing to match either
	e.lies(want)

	e.srv.Add(t, "INBOX", mailOf("b2@x"))
	eq(t, e.follows(0).Filed, 1)
	eq(t, e.where("b2@x"), "5 Lesen")
}

// Rules that cannot be read keep no mail from being saved, and the next run files it.
func TestFilingWaitsForTheRules(t *testing.T) {
	e := newDraftEnv(t)
	e.state = t.TempDir()
	e.files(filingRules, nil)
	filing := e.filing
	e.filing = func(string, func(bool) sorter.Dealings) (PlanOptions, error) {
		return PlanOptions{}, errors.New("rules.json is broken")
	}
	e.srv.Add(t, "INBOX", mailOf("a@x"))
	r := e.backup("")
	eq(t, [2]int{r.Saved, r.Filed}, [2]int{1, 0})
	eq(t, e.where("a@x"), "INBOX")
	e.filing = filing
	eq(t, e.backup("").Filed, 1)
	eq(t, e.where("a@x"), "5 Lesen")

	// Without „Backup sortieren“ nothing waits any more
	write(t, UnfiledFileFor(e.dir, restoreAccount), `{"key":"a@x"}`+"\n")
	e.method = accounts.BackupOnly
	e.backup("")
	if exists(UnfiledFileFor(e.dir, restoreAccount)) {
		t.Error("the list is still there")
	}
}

// What a run on the server moved before the account changed to „Backup sortieren“ is followed first.
func TestFilingFollowsWhatWasOpen(t *testing.T) {
	e := newLookEnv(t, []string{"Kunden"}, "z@x")
	e.byHand("INBOX", "Kunden", "z@x")
	serverLog{t, e.state, restoreAccount}.moved(run1, "INBOX", "Kunden", "z@x")
	e.files(filingRules, nil)
	e.backup("")
	eq(t, e.where("z@x"), "Kunden")
	e.byHand("Kunden", "INBOX", "z@x")
	e.follows(0)
	eq(t, e.where("z@x"), "Kunden")
}

// As long as it is not known where a mail comes from, a rule that asks for it may still move it.
func TestFilingWaitsForTheSender(t *testing.T) {
	e := newDraftEnv(t)
	e.state = t.TempDir()
	checks := sendercheck.Open(filepath.Join(t.TempDir(), "checks.jsonl"))
	s := search.New(search.Options{SenderChecks: checks, KeyLookup: func(context.Context, string) ([]string, error) { return nil, os.ErrDeadlineExceeded },
		Hosts: func() (map[string]string, error) { return map[string]string{restoreAccount: "imap.example.org"}, nil }})
	e.files(filingRules, func(o *PlanOptions, _ sorter.Dealings) { o.Judge = s.Judge(restoreAccount) })
	raw := func(id, subject string) string {
		return "Received: from out.example (out.example [192.0.2.7]) by mx.example.org with ESMTPS id A; " + time.Now().Add(-time.Hour).Format(time.RFC1123Z) + "\r\n" +
			rawMail(id, "Anna <anna@a.de>", subject, time.Now().Add(-time.Hour).Format(time.RFC1123Z))
	}
	e.srv.Add(t, "INBOX", raw("code@x", "Code"))
	e.srv.Add(t, "INBOX", raw("a@x", "Mail a"))
	eq(t, e.backup("").Filed, 1)
	e.lies(map[string]string{"code@x": "INBOX", "a@x": "5 Lesen"})
	eq(t, strings.TrimSpace(string(must(os.ReadFile(UnfiledFileFor(e.dir, restoreAccount))))), `{"key":"code@x"}`)
	if err := checks.PutTest(restoreAccount, 20, 0); err != nil { // this mailbox gets its mails as they were sent
		t.Fatal(err)
	}
	eq(t, e.backup("").Filed, 1)
	eq(t, e.where("code@x"), dev)
	if exists(UnfiledFileFor(e.dir, restoreAccount)) {
		t.Error("something is still to be filed")
	}
}

// A first backup: the search index knows nothing of the account yet, so the mails themselves say whom the owner knows. What is filed on the way counts as well.
func TestFilingKnowsThePeople(t *testing.T) {
	e := newDraftEnv(t, "Gesendet", "Kunden")
	e.state = t.TempDir()
	var asked []sorter.Dealings
	e.files(`{"rules": [
		{"id": "brand", "folder": "spamPhishing", "when": {"subject": "Paket"}},
		{"id": "news", "folder": "lesen", "when": {"subject": "Brief"}}
	]}`, func(o *PlanOptions, d sorter.Dealings) {
		asked = append(asked, d)
		o.Senders = search.Knowing(slices.Concat(d.To, d.Filed)...)
	})
	const old, date = "Mon, 5 Jan 2026 10:00:00 +0100", "Mon, 5 Oct 2026 10:00:00 +0200"
	e.srv.Add(t, "Gesendet", rawMail("ich@x", "Ich <ich@a.de>", "Hallo", date))
	e.srv.Add(t, "Kunden", rawMail("kunde@x", "Kim <kim@kunde.example>", "Hallo", old))
	e.srv.Add(t, "INBOX", rawMail("kim@x", "Kim <kim@kunde.example>", "Paket", date))
	e.srv.Add(t, "INBOX", rawMail("brief@x", "Lou <lou@brief.example>", "Brief", old))
	e.srv.Add(t, "INBOX", rawMail("lou@x", "Lou <lou@brief.example>", "Paket", date))
	e.srv.Add(t, "INBOX", rawMail("fremd@x", "Post <a@fremd.example>", "Paket", date))
	eq(t, e.backup("").Filed, 2)
	e.lies(map[string]string{"kim@x": "INBOX", "lou@x": "INBOX", "brief@x": "5 Lesen"})
	if got := e.where("fremd@x"); got == "INBOX" {
		t.Error("spam of a stranger stays in the inbox")
	}
	if len(asked) != 2 || !asked[0].Sent || len(asked[0].To) != 1 || fmt.Sprint(asked[0].Filed) != "[Kim <kim@kunde.example>]" {
		t.Errorf("asked: %+v", asked)
	}
}

// A run that is cancelled files the rest the next time.
func TestFilingAfterACancelledRun(t *testing.T) {
	e := newDraftEnv(t)
	e.state = t.TempDir()
	e.files(filingRules, nil)
	filing := e.filing
	ctx, cancel := context.WithCancel(context.Background())
	e.filing = func(a string, d func(bool) sorter.Dealings) (PlanOptions, error) { cancel(); return filing(a, d) }
	e.srv.Add(t, "INBOX", mailOf("a@x"))
	eq(t, e.run(ctx, AccountOptions{Password: imaptest.Password}).Status, "abgebrochen")
	eq(t, e.where("a@x"), "INBOX")
	e.filing = filing
	eq(t, e.backup("").Filed, 1)
	eq(t, e.where("a@x"), "5 Lesen")
}
