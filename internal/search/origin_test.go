package search

import (
	"testing"

	"mail-tools/internal/rules"
)

// What the rules get to see of a sender.
func TestRuleOrigin(t *testing.T) {
	for _, c := range []struct{ name, host, note, listID, want string }{
		{"signed by itself", netcup, "dkim=pass header.d=bank.example", "", rules.OriginConfirmed},
		{"signed by its mailing service", netcup, "dkim=pass header.d=mailer.example; spf=pass smtp.mailfrom=x@mailer.example", "", rules.OriginForeign},
		{"not signed", netcup, "dkim=none; spf=pass smtp.mailfrom=a@bank.example", "", rules.OriginUnsigned},
		{"check failed", netcup, "dkim=fail header.d=bank.example; spf=fail smtp.mailfrom=a@bank.example", "", rules.OriginFailed},
		{"check failed on the way through a mailing list", netcup, "dkim=fail header.d=bank.example; spf=pass smtp.mailfrom=l@list.example", "<l.list.example>", rules.OriginForeign},
		{"provider whose notes nobody knows", "imap.example.org", "dkim=pass header.d=bank.example", "", rules.OriginUnchecked},
	} {
		head := netcupTop + "Authentication-Results: mx2f44; " + c.note + "\n" + from
		m := &rules.Message{From: "Bank <info@bank.example>", Headers: map[string]string{}}
		if c.listID != "" {
			m.Headers["list-id"] = c.listID
		}
		if got := (&Judge{host: c.host}).RuleOrigin([]byte(head), m); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
}
