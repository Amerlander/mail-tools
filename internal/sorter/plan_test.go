package sorter

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"mail-tools/internal/jsonx"
	"mail-tools/internal/mailparse"
	"mail-tools/internal/rules"
	"mail-tools/internal/rules/rulestest"
)

// Portiert aus packages/sorter/test/plan.test.js und dem planAccount-Teil von content.test.js: Plan und
// Ausfuehren ohne IMAP, mit einem Fake-Client, Protokoll in einen Temp-Ordner.

type fakeMail struct {
	uid     uint32
	from    string
	subject string
	body    string
	flagged bool
	read    bool
	arrived time.Time
}

type box struct {
	uidValidity string
	msgs        []fakeMail
}

type fakeClient struct {
	boxes         map[string]*box
	moves         []string
	created       []string
	sourceFetches []uint32
}

func (c *fakeClient) ListFolders(ctx context.Context) ([]FolderInfo, error) {
	out := []FolderInfo{{Path: "INBOX", Delimiter: "/"}, {Path: "5 Lesen", Delimiter: "/"}}
	for _, p := range c.created {
		out = append(out, FolderInfo{Path: p, Delimiter: "/"})
	}
	return out, nil
}

func (c *fakeClient) box(name string) *box {
	if b := c.boxes[name]; b != nil {
		return b
	}
	return &box{uidValidity: "1"}
}

func (c *fakeClient) UIDValidity(ctx context.Context, mailbox string) (string, error) {
	return c.box(mailbox).uidValidity, nil
}

func (c *fakeClient) ReadMessages(ctx context.Context, mailbox, since string) ([]Mail, error) {
	var out []Mail
	for _, m := range c.box(mailbox).msgs {
		id := "<" + string(rune('0'+m.uid)) + "@x>"
		mail := Mail{UID: m.uid, MessageID: &id, From: m.from, Subject: m.subject, Headers: map[string]string{}, Arrived: m.arrived}
		if m.flagged {
			mail.Flags = []string{`\Flagged`}
		}
		if m.read {
			mail.Flags = append(mail.Flags, `\Seen`)
		}
		out = append(out, mail)
	}
	return out, nil
}

func (c *fakeClient) FetchBodies(ctx context.Context, mailbox string, uids []uint32, size, batchSize int, onBody func(uint32, mailparse.Body, []byte), onProgress func(int, int)) (int, error) {
	for i := 0; i < len(uids); i += batchSize {
		batch := uids[i:min(i+batchSize, len(uids))]
		c.sourceFetches = append(c.sourceFetches, batch...)
		for _, uid := range batch {
			for _, m := range c.box(mailbox).msgs {
				if m.uid == uid {
					onBody(uid, mailparse.Body{Text: m.body}, nil)
				}
			}
		}
		if onProgress != nil {
			onProgress(min(i+batchSize, len(uids)), len(uids))
		}
	}
	return 0, nil
}

func (c *fakeClient) FetchHeads(ctx context.Context, mailbox string, uids []uint32, onHead func(uint32, []byte)) error {
	return errors.New("no headers here")
}

func (c *fakeClient) FetchWhole(ctx context.Context, mailbox string, uids []uint32, maxSize int64, onMails func([][]byte) bool) error {
	return errors.New("no mails here")
}

func (c *fakeClient) Present(ctx context.Context, mailbox string, uids []uint32) (string, map[uint32]bool, error) {
	b := c.box(mailbox)
	present := map[uint32]bool{}
	lo, hi := uids[0], uids[0]
	for _, u := range uids {
		lo, hi = min(lo, u), max(hi, u)
	}
	for _, m := range b.msgs {
		if m.uid >= lo && m.uid <= hi && !m.flagged {
			present[m.uid] = true
		}
	}
	return b.uidValidity, present, nil
}

func (c *fakeClient) CreateFolder(ctx context.Context, path, delimiter string) error {
	c.created = append(c.created, path)
	return nil
}

func (c *fakeClient) Move(ctx context.Context, mailbox string, uids []uint32, dest string) error {
	b := c.box(mailbox)
	gone := map[uint32]bool{}
	for _, u := range uids {
		gone[u] = true
	}
	var rest []fakeMail
	for _, m := range b.msgs {
		if !gone[m.uid] {
			rest = append(rest, m)
		}
	}
	b.msgs = rest
	c.moves = append(c.moves, jsonString(uids)+" -> "+dest)
	return nil
}

func (c *fakeClient) MarkRead(ctx context.Context, mailbox string, uids []uint32) ([]uint32, error) {
	return nil, errors.New("nothing to mark here")
}

func (c *fakeClient) MarkUnread(ctx context.Context, mailbox string, uids []uint32) error {
	return errors.New("nothing to mark here")
}

func (c *fakeClient) FindIDs(ctx context.Context, mailbox string, messageIDs []string) (map[string][]uint32, error) {
	return nil, nil
}

func (c *fakeClient) MoveBack(ctx context.Context, from, messageID, to string) (bool, error) {
	return false, nil
}

func jsonString(v any) string {
	b, _ := jsonx.Marshal(v, "")
	return string(b)
}

func compile(t *testing.T, src string) []*rules.Rule {
	t.Helper()
	v, err := jsonx.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	rs, err := rules.CompileFile(v, "common/test.json", rulestest.Folders)
	if err != nil {
		t.Fatal(err)
	}
	return rs
}

var planRules = `{ "rules": [
	{ "id": "shop", "folder": "bestellungen", "when": { "from": "shop@" } },
	{ "id": "news", "folder": "lesen", "when": { "subject": "Newsletter" } }
] }`

func items(p *Plan) string {
	var out []string
	for _, it := range p.Sources[0].Items {
		s := jsonString([]any{float64(it.UID), it.RuleID, it.Dest})
		if it.ByContent {
			s += "*"
		}
		out = append(out, s)
	}
	return strings.Join(out, " ")
}

func unmatched(p *Plan) []uint32 {
	var out []uint32
	for _, m := range p.Unmatched {
		out = append(out, m.UID)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

func TestPlanUndApply(t *testing.T) {
	ctx := context.Background()
	state := t.TempDir()
	rs := compile(t, planRules)

	// Plan enthaelt UIDs, Ziel und UIDValidity; markierte Mails fehlen
	c := &fakeClient{boxes: map[string]*box{"INBOX": {uidValidity: "7", msgs: []fakeMail{
		{uid: 1, from: "shop@a.de", subject: "Bestellung"}, {uid: 2, from: "x@y", subject: "Newsletter Mai"},
		{uid: 3, from: "x@y", subject: "Hallo"}, {uid: 4, from: "shop@a.de", subject: "x", flagged: true},
	}}}}
	p, err := PlanAccount(ctx, PlanOptions{Account: "k", Limit: 100, Client: c, Rules: rs})
	if err != nil {
		t.Fatal(err)
	}
	if p.Sources[0].UIDValidity != "7" || items(p) != `[1,"shop","7 Bestellungen & Belege"] [2,"news","5 Lesen"]` ||
		jsonString(p.ToCreate) != `["7 Bestellungen & Belege"]` || len(p.Unmatched) != 1 || p.Moved != 2 {
		t.Errorf("Plan: %s", jsonString(p))
	}

	// Apply verschiebt genau die geplanten UIDs, ueberspringt verschwundene und markierte
	c = &fakeClient{boxes: map[string]*box{"INBOX": {uidValidity: "7", msgs: []fakeMail{
		{uid: 1, from: "shop@a.de", subject: "B"}, {uid: 2, from: "x@y", subject: "Newsletter"}, {uid: 5, from: "shop@a.de", subject: "C"},
	}}}}
	p, err = PlanAccount(ctx, PlanOptions{Account: "k", Limit: 100, Client: c, Rules: rs})
	if err != nil {
		t.Fatal(err)
	}
	// zwischen Vorschau und Anwenden: Mail 2 weg, Mail 5 markiert, neue Mail 9 kommt dazu
	c.boxes["INBOX"].msgs = []fakeMail{{uid: 1, from: "shop@a.de", subject: "B"}, {uid: 5, from: "shop@a.de", subject: "C", flagged: true}, {uid: 9, from: "shop@a.de", subject: "neu"}}
	r, err := Apply(ctx, p, c, state, "2026-01-01T00:00:00.000Z")
	if err != nil {
		t.Fatal(err)
	}
	if r.Planned != 3 || r.Moved != 1 || r.Skipped != 2 || jsonString(c.moves) != `["[1] -> 7 Bestellungen & Belege"]` ||
		jsonString(c.created) != `["7 Bestellungen & Belege"]` || len(c.boxes["INBOX"].msgs) != 2 {
		t.Errorf("Apply: %s, moves %v, created %v", jsonString(r), c.moves, c.created)
	}
	log, _ := os.ReadFile(filepath.Join(state, "moves.jsonl"))
	if string(log) != `{"runId":"2026-01-01T00:00:00.000Z","account":"k","source":"INBOX","dest":"7 Bestellungen & Belege","rule":"shop","messageId":"<1@x>","from":"shop@a.de","subject":"B"}`+"\n" {
		t.Errorf("Protokoll: %s", log)
	}

	// Apply verschiebt nichts, wenn sich die UIDValidity geaendert hat
	c = &fakeClient{boxes: map[string]*box{"INBOX": {uidValidity: "7", msgs: []fakeMail{{uid: 1, from: "shop@a.de", subject: "B"}}}}}
	p, _ = PlanAccount(ctx, PlanOptions{Account: "k2", Limit: 100, Client: c, Rules: rs})
	c.boxes["INBOX"].uidValidity = "8"
	r, err = Apply(ctx, p, c, state, "2026-01-02T00:00:00.000Z")
	if err != nil {
		t.Fatal(err)
	}
	if r.Moved != 0 || jsonString(r.SkippedSources) != `["INBOX"]` || len(c.moves) != 0 {
		t.Errorf("UIDValidity: %s", jsonString(r))
	}

	// ListRuns liest das Protokoll
	runs, err := ListRuns(state, 30)
	if err != nil {
		t.Fatal(err)
	}
	if jsonString(runs) != `[{"account":"k","runId":"2026-01-01T00:00:00.000Z","count":1,"rules":{"shop":1}}]` {
		t.Errorf("ListRuns: %s", jsonString(runs))
	}
	if _, err := os.Stat(filepath.Join(state, "undone.jsonl")); err == nil {
		t.Error("undone.jsonl angelegt")
	}
	os.WriteFile(filepath.Join(state, "undone.jsonl"), []byte(`{"account":"k","runId":"2026-01-01T00:00:00.000Z","at":"2026-01-03T00:00:00.000Z","total":1,"restored":1}`+"\n"), 0o644)
	if runs, _ := ListRuns(state, 30); runs[0].Undone == nil || runs[0].Undone.Restored != 1 {
		t.Errorf("ListRuns mit undone: %s", jsonString(runs))
	}
}

var contentRules = `{ "rules": [
	{ "id": "shop", "folder": "bestellungen", "when": { "from": "shop@" } },
	{ "id": "adv", "folder": "spamWerbung", "when": { "body": "werbeanzeige" } }
] }`

func contentMsgs() *fakeClient {
	return &fakeClient{boxes: map[string]*box{"INBOX": {uidValidity: "3", msgs: []fakeMail{
		{uid: 1, from: "shop@a.example", subject: "Hallo", body: "Diese E-Mail ist eine Werbeanzeige"}, // 1. Durchgang trifft: kein Nachladen
		{uid: 2, from: "x@spam.example", subject: "Hallo", body: "Diese E-Mail ist eine Werbeanzeige"},
		{uid: 3, from: "freundin@privat.example", subject: "Hallo", body: "Hallo, wie geht es dir?"},
		{uid: 4, from: "y@spam.example", subject: "Hallo", body: "Diese E-Mail ist eine Werbeanzeige", flagged: true}, // markiert: nie anfassen, nie laden
	}}}}
}

func TestPlanMitInhaltsregeln(t *testing.T) {
	ctx := context.Background()
	rs := compile(t, contentRules)

	// laedt Text nur fuer im 1. Durchgang ungematchte, nicht markierte Mails; Treffer mit Regel-ID
	c := contentMsgs()
	var progress []Progress
	p, err := PlanAccount(ctx, PlanOptions{Account: "k", Limit: 100, Client: c, Rules: rs, OnProgress: func(x Progress) { progress = append(progress, x) }})
	if err != nil {
		t.Fatal(err)
	}
	sort.Slice(c.sourceFetches, func(i, j int) bool { return c.sourceFetches[i] < c.sourceFetches[j] })
	if !reflect.DeepEqual(c.sourceFetches, []uint32{2, 3}) {
		t.Errorf("Texte geladen fuer %v", c.sourceFetches)
	}
	if items(p) != `[1,"shop","7 Bestellungen & Belege"] [2,"adv","Spam/Werbung & Gewinnspiele"]*` ||
		jsonString(p.ToCreate) != `["7 Bestellungen & Belege","Spam/Werbung & Gewinnspiele"]` ||
		p.BodyChecked != 2 || p.BodyLimited || !reflect.DeepEqual(unmatched(p), []uint32{3}) ||
		jsonString(p.Summary) != `{"shop":1,"adv":1}` || p.Moved != 2 {
		t.Errorf("Plan: %s", jsonString(p))
	}
	if last := progress[len(progress)-1]; last != (Progress{"k", "INBOX", "text", 2, 2}) {
		t.Errorf("Fortschritt: %+v", progress)
	}

	// Obergrenze pro Lauf: neueste zuerst, Rest bleibt ungeprueft liegen
	c = contentMsgs()
	p, _ = PlanAccount(ctx, PlanOptions{Account: "k", Limit: 100, Client: c, Rules: rs, MaxBodyChecks: 1})
	if !reflect.DeepEqual(c.sourceFetches, []uint32{3}) || p.BodyChecked != 1 || !p.BodyLimited || p.BodySkipped != 1 ||
		!reflect.DeepEqual(unmatched(p), []uint32{2, 3}) {
		t.Errorf("Obergrenze: %v %s", c.sourceFetches, jsonString(p))
	}

	// ohne Inhaltsregeln oder bei erreichtem Limit wird kein Text geladen
	c = contentMsgs()
	p, _ = PlanAccount(ctx, PlanOptions{Account: "k", Limit: 100, Client: c, Rules: rs[:1]})
	if len(c.sourceFetches) != 0 || p.BodyChecked != 0 {
		t.Errorf("ohne Inhaltsregeln: %v", c.sourceFetches)
	}
	c = contentMsgs()
	p, _ = PlanAccount(ctx, PlanOptions{Account: "k", Limit: 1, Client: c, Rules: rs})
	if len(c.sourceFetches) != 0 || p.Moved != 1 || !p.Limited {
		t.Errorf("Limit: %v %s", c.sourceFetches, jsonString(p))
	}

	// abgebrochen: kein Plan, keine Texte (in Node lief der Plan ohne Texte weiter; Go bricht den Probelauf ab)
	c = contentMsgs()
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	p, err = PlanAccount(cctx, PlanOptions{Account: "k", Limit: 100, Client: c, Rules: rs})
	if len(c.sourceFetches) != 0 || p != nil || !errors.Is(err, context.Canceled) {
		t.Errorf("Abbruch: %v %v", c.sourceFetches, err)
	}
}

// The provider's own spam folder is no target where the rules name another one for that case.
func TestResolveFoldersJunk(t *testing.T) {
	targets := rules.Folders{{Key: "a", Path: []string{"Spam"}, NotJunk: []string{"Spam-Verdacht"}}, {Key: "b", Path: []string{"Spam"}}}
	for _, c := range []struct {
		list               []FolderInfo
		a, aMissing, b, bM string
	}{
		{[]FolderInfo{{Path: "Spam", SpecialUse: `\Junk`}}, "", "Spam-Verdacht", "Spam", ""},
		{[]FolderInfo{{Path: "Spam", SpecialUse: `\Junk`}, {Path: "Spam-Verdacht"}}, "Spam-Verdacht", "", "Spam", ""},
		{[]FolderInfo{{Path: "Spam"}, {Path: "Junk", SpecialUse: `\Junk`}}, "Spam", "", "Spam", ""},
		{[]FolderInfo{{Path: "INBOX"}, {Path: "Junk", SpecialUse: `\Junk`}}, "", "Spam", "", "Spam"},
	} {
		r, err := ResolveFolders(c.list, targets, Conf{})
		if err != nil || r.Resolved["a"] != c.a || r.Missing["a"] != c.aMissing || r.Resolved["b"] != c.b || r.Missing["b"] != c.bM {
			t.Errorf("%+v: %+v %v", c.list, r, err)
		}
	}
}

func TestResolveFolders(t *testing.T) {
	list := []FolderInfo{{Path: "INBOX", Delimiter: "."}, {Path: "INBOX.5 Lesen", Delimiter: "."}, {Path: "INBOX.6 Benachrichtigungen.Dev und Code", Delimiter: "."}}
	r, err := ResolveFolders(list, rulestest.Folders, Conf{})
	if err != nil {
		t.Fatal(err)
	}
	if r.Resolved["lesen"] != "INBOX.5 Lesen" || r.Resolved["dev"] != "INBOX.6 Benachrichtigungen.Dev und Code" ||
		r.Missing["bestellungen"] != "INBOX.7 Bestellungen & Belege" || r.Delimiter != "." {
		t.Errorf("%+v", r)
	}
	chosen := func(path string, neu ...string) Conf {
		return Conf{FolderPaths: jsonx.NewObject().Set("lesen", path), NewFolders: neu}
	}
	if r, _ := ResolveFolders(list, rulestest.Folders, chosen("INBOX")); r.Resolved["lesen"] != "INBOX" {
		t.Errorf("chosen: %+v", r)
	}
	if r, err := ResolveFolders(list, rulestest.Folders, chosen("INBOX.Weg")); err != nil || r.Gone["lesen"] != "INBOX.Weg" || r.Resolved["lesen"]+r.Missing["lesen"] != "" {
		t.Errorf("gone: %+v %v", r, err)
	}
	if r, err := ResolveFolders(list, rulestest.Folders, chosen("INBOX.Neu", "INBOX.Neu")); err != nil || r.Missing["lesen"] != "INBOX.Neu" || r.Gone["lesen"] != "" {
		t.Errorf("new: %+v %v", r, err)
	}
	doppelt := append(list, FolderInfo{Path: "5 lesen", Delimiter: "."})
	if _, err := ResolveFolders(doppelt, rulestest.Folders, Conf{}); err == nil || !strings.Contains(err.Error(), `Den Ordner „5 Lesen“ gibt es mehrfach: "INBOX.5 Lesen", "5 lesen"`) {
		t.Errorf("mehrdeutig: %v", err)
	}
	if r, err := ResolveFolders(doppelt, rulestest.Folders, chosen("5 lesen")); err != nil || r.Resolved["lesen"] != "5 lesen" {
		t.Errorf("several, one chosen: %+v %v", r, err)
	}
}
