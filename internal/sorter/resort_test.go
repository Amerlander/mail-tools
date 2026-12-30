package sorter

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/emersion/go-imap/v2"

	"mail-tools/internal/imapx/imaptest"
	"mail-tools/internal/jsonx"
)

const konten = "6 Benachrichtigungen/Konten & Dienste"

// resortServer: folders sorted by old rules. moves.jsonl knows all mails moved by a run (log).
func resortServer(t *testing.T) (s *imaptest.Server, state string) {
	t.Helper()
	s, state = imaptest.Start(t, imaptest.Options{}), t.TempDir()
	for _, f := range []string{"5 Lesen", "6 Benachrichtigungen", konten, "Spam", "Spam/Werbung & Gewinnspiele"} {
		s.Create(t, f)
	}
	var lines []*jsonx.Object
	add := func(folder, id, from, subject, head string, log bool, flags ...imap.Flag) {
		raw := "Date: Mon, 01 Jun 2026 10:00:00 +0200\r\nFrom: " + from + "\r\nTo: info@toepferei-holt.example\r\nSubject: " + subject + "\r\n" + head
		if id != "" {
			raw = "Message-ID: <" + id + "@test.example>\r\n" + raw
		}
		s.Add(t, folder, raw+"\r\nHallo, bis morgen!\r\n", flags...)
		if log {
			lines = append(lines, jsonx.NewObject().Set("runId", "2026-10-18T10:00:00.000Z").Set("account", beispielKonto).
				Set("source", "INBOX").Set("dest", folder).Set("rule", "alt").Set("messageId", "<"+id+"@test.example>"))
		}
	}
	const spam = "List-Unsubscribe: <https://muster.example/u>\r\nX-Spamd-Result: default: False [11.41 / 15.00]; DMARC_NA(0.00)[]\r\n"
	const news = "List-Unsubscribe: <https://muster.example/u>\r\n"
	add(konten, "person", "Erika Muster <erika.muster@googlemail.com>", "Treffen am Samstag", "", true)
	add(konten, "stern", "Erika Muster <erika.muster@googlemail.com>", "Wichtig", "", true, imap.FlagFlagged)
	add(konten, "vonhand", "Max Muster <max.muster@googlemail.com>", "Von Hand abgelegt", "", false)
	add(konten, "google", "Google <no-reply@accounts.google.com>", "Neue Anmeldung", "", true)
	add("5 Lesen", "news", "Verein <news@verein.example>", "Rundbrief Juni", news, true)
	add("5 Lesen", "spam", "Ratgeber Haushalt <support@muster-haus.example>", "Was viele nicht wissen", spam, true)
	add("5 Lesen", "", "Ratgeber Haushalt <support@muster-haus.example>", "Was viele nicht wissen", spam, false)
	if err := appendLines(state, movesFile, lines); err != nil {
		t.Fatal(err)
	}
	return s, state
}

func resortPlan(t *testing.T, s *imaptest.Server, state string, folders ...string) (*Plan, error) {
	t.Helper()
	origins, err := ReadOrigins(state, beispielKonto)
	if err != nil {
		t.Fatal(err)
	}
	// Since in accounts.json is for the inbox, a re-sort takes all mails
	return PlanAccount(context.Background(), PlanOptions{Account: beispielKonto, Conf: Conf{Sources: []string{"INBOX"}, Since: "2030-01-01"},
		Limit: 100, Client: goConnect(t, s), Rules: repoRules(t), Folders: folders, Origins: origins})
}

func planned(p *Plan) []string {
	var out []string
	for _, src := range p.Sources {
		for _, it := range src.Items {
			out = append(out, fmt.Sprintf("%s %s -> %s", *it.MessageID, src.Source, it.Dest))
		}
	}
	return out
}

func TestResortFolders(t *testing.T) {
	s, state := resortServer(t)
	before := ordnerZahlen(t, s, goConnect(t, s))
	p, err := resortPlan(t, s, state, "6 benachrichtigungen/Konten und Dienste", "5 Lesen")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"<person@test.example> " + konten + " -> INBOX", "<spam@test.example> 5 Lesen -> Spam/Werbung & Gewinnspiele"}
	if got := planned(p); !reflect.DeepEqual(got, want) || p.NoID != 1 || p.Summary.Get(BackRule) != 1 || len(p.ToCreate) != 0 {
		t.Fatalf("plan: %q, no ID %d, create %v", got, p.NoID, p.ToCreate)
	}

	const runID = "2026-12-25T23:00:00.000Z"
	r, err := Apply(context.Background(), p, goConnect(t, s), state, runID)
	if err != nil || r.Moved != 2 || s.Count(t, "INBOX") != 1 {
		t.Fatalf("apply: %+v %v, INBOX %d", r, err, s.Count(t, "INBOX"))
	}
	if p, err := resortPlan(t, s, state, konten, "5 Lesen"); err != nil || p.Moved != 0 {
		t.Errorf("second re-sort: %q %v", planned(p), err)
	}

	// undo puts everything back, and the undone run no longer counts as origin
	u, err := UndoRun(context.Background(), goConnect(t, s), state, beispielKonto, runID, nil)
	if err != nil || u.Restored != 2 {
		t.Fatalf("undo: %+v %v", u, err)
	}
	if after := ordnerZahlen(t, s, goConnect(t, s)); !reflect.DeepEqual(after, before) {
		t.Errorf("folders after undo: %v, before %v", after, before)
	}
	if p, err := resortPlan(t, s, state, konten, "5 Lesen"); err != nil || !reflect.DeepEqual(planned(p), want) {
		t.Errorf("re-sort after undo: %q %v", planned(p), err)
	}
}

func TestSortedFolders(t *testing.T) {
	s, state := resortServer(t)
	origins, err := ReadOrigins(state, beispielKonto)
	if err != nil {
		t.Fatal(err)
	}
	list, err := goConnect(t, s).ListFolders(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got := SortedFolders(list, origins); !reflect.DeepEqual(got, []string{"5 Lesen", konten}) {
		t.Errorf("folders runs moved mails into: %q", got)
	}
}

func TestResortUnknownFolder(t *testing.T) {
	s, state := resortServer(t)
	var missing *NoFolderError
	if _, err := resortPlan(t, s, state, "8 Fehlt"); !errors.As(err, &missing) {
		t.Errorf("unknown folder: %v", err)
	}
}
