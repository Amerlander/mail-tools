package server

import (
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/emersion/go-imap/v2"
)

// A mail of a list can be looked at before it is backed up, from wherever it lies on the server, and stays unread there. After the backup the index has it.
func TestMailAnsehen(t *testing.T) {
	h, _ := backupServer(t)
	s := testPostfach(t)
	name := konto(t, h, s.Port)
	stelle := func(id string) float64 {
		t.Helper()
		w := do(h, "GET", "/api/suche/stelle?"+url.Values{"account": {name}, "messageId": {id}}.Encode(), "", true)
		if w.Code != 200 {
			t.Fatalf("%s: %d %s", id, w.Code, w.Body)
		}
		return jsonOf(t, w.Body)["id"].(float64)
	}
	hole := func(id, folder string, code int) map[string]any {
		t.Helper()
		w := do(h, "POST", "/api/suche/holen", fmt.Sprintf(`{"account":%q,"messageId":%q,"folder":%q}`, name, id, folder), true)
		if w.Code != code {
			t.Fatalf("%s in %q: %d %s", id, folder, w.Code, w.Body)
		}
		return jsonOf(t, w.Body)
	}

	// Of a dry run, those that move and those that stay
	var konten []vorschauKonto
	run := probelauf(t, h)["dryRunId"].(string)
	w := do(h, "GET", "/api/sorter/dryrun/"+run+"/mails", "", true)
	if json.Unmarshal(w.Body.Bytes(), &konten); len(konten) != 1 {
		t.Fatalf("dry run: %d %s", w.Code, w.Body)
	}
	i := slices.IndexFunc(konten[0].Mails, func(m vorschauMail) bool { return m.MessageID == "<m1@test>" })
	if i < 0 || !slices.ContainsFunc(konten[0].Stay, func(m bleibtMail) bool { return m.MessageID == "<m4@test>" }) {
		t.Fatalf("without a name: %+v", konten[0])
	}
	if id := stelle("<m1@test>"); id != 0 {
		t.Errorf("before the backup: %v", id)
	}
	folder := konten[0].Mails[i].Folder
	if m := hole("<m1@test>", folder, 200); m["headers"].(map[string]any)["subject"] != "Dein REWE eBon vom 12.10." || m["frame"] == nil || m["rules"] == nil {
		t.Errorf("from the inbox: %v", m)
	}

	// Moved: where the list has it, and also if the list is wrong about that
	sortiere(t, h)
	for _, in := range []string{folder, "", "gibt es nicht"} {
		hole("<m1@test>", in, 200)
	}
	hole("<weg@test>", folder, 404)
	if w := do(h, "POST", "/api/suche/holen", `{"account":"other","messageId":"<m1@test>"}`, true); w.Code != 400 {
		t.Errorf("another account: %d %s", w.Code, w.Body)
	}
	n := 0
	for _, f := range []string{"INBOX", folder} {
		for _, m := range s.Mails(t, f) {
			if n++; slices.Contains(m.Flags, imap.FlagSeen) {
				t.Errorf("read by looking at it, in %s: %+v", f, m)
			}
		}
	}
	if n < 2 {
		t.Errorf("%d mails", n)
	}

	start(t, h, "/api/backup/run", `{}`)
	warteAuf(t, h, "/api/backup/job")
	warteIndex(t, h)
	id := stelle("<m1@test>")
	if w := do(h, "GET", fmt.Sprint("/api/suche/mail/", id), "", true); w.Code != 200 || !strings.Contains(w.Body.String(), "REWE eBon vom") {
		t.Errorf("in the backup: %v, %d %s", id, w.Code, w.Body)
	}
	von := func(query string) (n float64, subjects string) {
		t.Helper()
		w := do(h, "GET", "/api/suche/absender?"+query, "", true)
		if w.Code != 200 {
			t.Fatalf("%s: %d %s", query, w.Code, w.Body)
		}
		m := jsonOf(t, w.Body)
		for _, x := range m["mails"].([]any) {
			subjects += x.(map[string]any)["subject"].(string) + "|"
		}
		return m["total"].(float64), subjects
	}
	if n, l := von("address=EBON@rewe.de"); n != 1 || l != "Dein REWE eBon vom 12.10.|" {
		t.Errorf("of the sender: %v %s", n, l)
	}
	if n, l := von("address=ebon@rewe.de&offset=1"); n != 1 || l != "" {
		t.Errorf("after the last one: %v %s", n, l)
	}
	if n, _ := von("address=rewe.de"); n != 0 {
		t.Errorf("a part of the address: %v", n)
	}
}
