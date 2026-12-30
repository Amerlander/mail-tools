package backup

import (
	"context"
	"fmt"
	"testing"

	"mail-tools/internal/search"
)

// Re-sorting the backup decides by whom the owner knows today: a mail of theirs does not go to the spam, and one that lies there goes back.
func TestResortSpares(t *testing.T) {
	e := newResort(t)
	const anna, fake = "Anna (Spotify) <anna@friend.example>", "Spotify <a@fake.example>"
	e.lege(t, "INBOX", "anna", emlOpts{id: "a@t", from: anna, subject: "Hallo"})
	e.lege(t, "INBOX", "fake", emlOpts{id: "f@t", from: fake, subject: "Hallo"})
	e.lege(t, "INBOX", "text", emlOpts{id: "t@t", from: "Anna <anna@friend.example>", subject: "Hallo", body: "Erbschaft"})
	rs := compile(t, `{"rules": [
		{"id": "brand", "folder": "spamPhishing", "when": {"from": "/^[^<]*spotify/i"}},
		{"id": "text", "folder": "spamPhishing", "when": {"body": "erbschaft"}}
	]}`)
	plan := func(x *search.Senders) *ResortPlan {
		t.Helper()
		p, err := PlanAccount(context.Background(), PlanOptions{DataDir: e.dataDir, Account: "konto", Rules: rs, Senders: x})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	known := search.Knowing(anna)
	p := plan(known)
	eq(t, fmt.Sprint(rels(p)), "[INBOX/fake]")
	eq(t, [3]int{p.Spared, p.Unmatched, p.Back}, [3]int{2, 2, 0})

	e.apply(t, plan(search.Knowing()), "r1") // when Anna was still a stranger
	p = plan(known)
	eq(t, [4]int{len(p.Items), p.Spared, p.Back, p.AlreadySorted}, [4]int{2, 2, 2, 1})
	e.apply(t, p, "r2")
	if !e.da("INBOX/anna") || !e.da("INBOX/text") || e.da("INBOX/fake") {
		t.Error(e.baum())
	}
	eq(t, len(plan(known).Items), 0)
}
