package mailparse_test

import (
	"strings"
	"testing"
	"time"

	"mail-tools/internal/mailparse"
)

func TestDating(t *testing.T) {
	const day = 24 * time.Hour
	const top = "Received: from out.example by mx.example (Postfix)\r\n\twith ESMTPS id 1; Mon, 01 Jun 2026 12:00:00 +0200 (CEST)"
	for name, c := range map[string]struct {
		lines       []string
		ahead, back time.Duration
	}{
		"in time":           {[]string{top, "Date: Mon, 01 Jun 2026 10:00:00 +0000"}, 0, 0},
		"another zone":      {[]string{top, "Date: Mon, 01 Jun 2026 19:00:00 +0900"}, 0, 0},
		"ahead":             {[]string{top, "Date: Wed, 03 Jun 2026 10:00:00 +0000"}, 2 * day, 0},
		"back":              {[]string{top, "Date: Fri, 01 May 2026 10:00:00 +0000"}, 0, 31 * day},
		"held up":           {[]string{top, "Received: by pc.example; Fri, 01 May 2026 10:00:00 +0000", "Date: Fri, 01 May 2026 10:00:00 +0000"}, 0, 0},
		"invented way":      {[]string{top, "Received: by x.example; Wed, 03 Jun 2026 10:00:00 +0000", "Date: Wed, 03 Jun 2026 10:00:00 +0000"}, 2 * day, 0},
		"a lower line":      {[]string{top, "Received: by x.example; nonsense", "Date: Fri, 01 May 2026 10:00:00 +0000"}, 0, 0},
		"date before lines": {[]string{"Date: Wed, 03 Jun 2026 10:00:00 +0000", top}, 2 * day, 0},
		"no delivery":       {[]string{"Date: Wed, 03 Jun 2026 10:00:00 +0000"}, 0, 0},
		"unread delivery":   {[]string{"Received: by mx.example", "Received: by x.example; Mon, 01 Jun 2026 10:00:00 +0000", "Date: Wed, 03 Jun 2026 10:00:00 +0000"}, 0, 0},
		"no date":           {[]string{top}, 0, 0},
		"unread date":       {[]string{top, "Date: yesterday"}, 0, 0},
	} {
		head := strings.Join(c.lines, "\r\n") + "\r\n\r\nDate: Wed, 03 Jun 2036 10:00:00 +0000\r\n"
		if ahead, back := mailparse.Dating([]byte(head)); ahead != c.ahead || back != c.back {
			t.Errorf("%s: %s ahead, %s back", name, ahead, back)
		}
	}
	msg, _, err := mailparse.HeadMessage([]byte(top + "\r\nDate: Wed, 03 Jun 2026 10:00:00 +0000\r\n"))
	if err != nil || msg.Ahead != 2*day {
		t.Errorf("for the rules: %+v %v", msg, err)
	}
}
