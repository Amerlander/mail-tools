package search

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"mail-tools/internal/rules"
)

// The mails a rule applies to: all folders but the owner's own mails, newest first, with the files of the newest.
func TestMailsMatching(t *testing.T) {
	fx := newFixture(t)
	from := func(s string) func(*rules.Message) bool {
		return func(m *rules.Message) bool { return strings.Contains(m.From, s) }
	}
	var e *Error
	if _, err := fx.s.MailsMatching(context.Background(), "", from(""), 1); !errors.As(err, &e) || e.Status != 409 {
		t.Errorf("without an index: %v", err)
	}
	fx.run(IndexOptions{})

	all, err := fx.s.MailsMatching(context.Background(), "", from(""), 2)
	if err != nil || len(all) != 10 { // 11 mails, one of them sent
		t.Fatalf("all: %d %v", len(all), err)
	}
	newest, err := filepath.EvalSymlinks(fx.files["zebraBody"]) // on a Mac the folder for temporary files is behind a link
	if err != nil {
		t.Fatal(err)
	}
	if all[0].Msg.Subject != "Wochenrückblick" || all[0].File != newest || all[1].File == "" || all[2].File != "" || !strings.HasPrefix(all[0].Date, "2024-08-15T08:00") {
		t.Errorf("newest first: %+v", all[:3])
	}
	one, err := fx.s.MailsMatching(context.Background(), kontoA, from("Jürgen Müller <juergen@example.de>"), 5)
	if err != nil || len(one) != 1 || one[0].Account != kontoA || one[0].Folder != "INBOX" || !strings.Contains(one[0].Msg.To, "e@example.de") {
		t.Errorf("one account: %+v %v", one, err)
	}
	if none, _ := fx.s.MailsMatching(context.Background(), kontoB, from("juergen@"), 5); len(none) != 0 {
		t.Errorf("other account: %+v", none)
	}
}
