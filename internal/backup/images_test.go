package backup

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/emersion/go-imap/v2"

	"mail-tools/internal/accounts"
	"mail-tools/internal/home"
	"mail-tools/internal/imapx"
	"mail-tools/internal/imapx/imaptest"
)

// imageServer notes what is asked of it. /away redirects to the address in away.
type imageServer struct {
	*httptest.Server
	away string
	mu   sync.Mutex
	got  []string
}

func startImages(t *testing.T) *imageServer {
	s := &imageServer{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.got = append(s.got, r.URL.RequestURI())
		s.mu.Unlock()
		if r.URL.Path == "/away" {
			http.Redirect(w, r, s.away, http.StatusFound)
			return
		}
		fmt.Fprint(w, "PNG"+r.URL.Path)
	}))
	t.Cleanup(s.Close)
	return s
}

// asked: the requests since the last call, sorted
func (s *imageServer) asked() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	slices.Sort(s.got)
	out := strings.Join(s.got, " ")
	s.got = nil
	return out
}

func imageMail(id, from, subject, headers string, images ...string) string {
	body := "<p>Hallo</p>"
	for _, u := range images {
		body += fmt.Sprintf(`<img src="%s">`, u)
	}
	return fmt.Sprintf("Message-ID: <%s@x.example>\r\nFrom: %s\r\nTo: info@toepferei-holt.example\r\nSubject: %s\r\nDate: Mon, 5 Oct 2026 10:00:00 +0200\r\n%s"+
		"MIME-Version: 1.0\r\nContent-Type: multipart/related; boundary=b\r\n\r\n--b\r\nContent-Type: text/html; charset=utf-8\r\n\r\n%s<img src=\"cid:logo\">\r\n"+
		"--b\r\nContent-Type: image/png; name=logo.png\r\nContent-ID: <logo>\r\nContent-Disposition: inline; filename=logo.png\r\nContent-Transfer-Encoding: base64\r\n\r\nUE5H\r\n--b--\r\n",
		id, from, subject, headers, body)
}

// The switch decides whether the backup calls an address in a mail at all. On, it never does for spam and trash, nor on this computer. „web“ is
// the internet here: the one address the loader of the test may reach although it is on this computer. „router“ is any other server there.
func TestImagesFromTheInternet(t *testing.T) {
	web, router := startImages(t), startImages(t)
	web.away = router.URL + "/redirected"
	port := router.URL[strings.LastIndexByte(router.URL, ':'):]

	srv := imaptest.Start(t, imaptest.Options{})
	srv.CreateMarked(t, "Bulk", imap.MailboxAttrJunk) // known as spam by the mark of the server only
	for _, f := range []string{"Spam", "Spam/Werbung", "Papierkorb"} {
		srv.Create(t, f)
	}
	srv.Add(t, "INBOX", imageMail("letter", "Anna <anna@a.example>", "Brief", "", web.URL+"/letter.png?an=anna", web.URL+"/away", router.URL+"/direct",
		"http://localhost"+port+"/name", "http://[::1]"+port+"/six"))
	const rule = "Gewinnspiel <info@gewinn.example>"
	srv.Add(t, "INBOX", imageMail("rule", rule, "Sie haben gewonnen", "", web.URL+"/rule"))
	for i, h := range []string{"X-Spam-Flag: YES\r\n", "X-Spam-Status: Yes, score=9.1\r\n", "X-Spam-Level: *******\r\n"} {
		srv.Add(t, "INBOX", imageMail(fmt.Sprint("marked", i), "B <b@b.example>", fmt.Sprint("Markiert ", i), h, web.URL+"/marked"))
	}
	for _, f := range []string{"Bulk", "Spam", "Spam/Werbung", "Papierkorb"} {
		srv.Add(t, f, imageMail(strings.ReplaceAll(f, "/", "-"), "C <c@c.example>", "In "+f, "", web.URL+"/aside", router.URL+"/aside"))
	}
	const mails = 9

	k := accounts.Account{Name: "konto", Imap: accounts.Imap{Host: "imap.x.example", Port: 993, User: "u"}, Backup: accounts.Backup{Enabled: true}}
	exempt := netip.MustParseAddrPort(strings.TrimPrefix(web.URL, "http://"))
	service := func(images ImageFetcher) (*Service, string) {
		dir := t.TempDir()
		return New(Config{DataDir: func() (home.DataDir, error) { return home.DataDir{Path: dir}, nil }, Vault: fakeVault{},
			Accounts:   func() ([]accounts.Account, error) { return []accounts.Account{k}, nil },
			ImagesFile: filepath.Join(dir, ImagesFileName), Images: images,
			Connect: func(ctx context.Context, _ accounts.Imap, _ string) (Client, error) {
				return Connect(ctx, srv.Credentials(), imapx.Options{Plain: true}, nil)
			}}), dir
	}
	run := func(s *Service, spam func(string) (SpamCheck, error)) {
		t.Helper()
		r := s.BackupAccount(context.Background(), k, AccountOptions{Mode: "voll", Spam: spam})
		if r.Status != "ok" || r.Saved != mails {
			t.Fatalf("%s, %d saved, %v", r.Status, r.Saved, strOr(r.Error))
		}
	}
	// md: the readable copy of a mail, and where its images lie
	md := func(dir, subject string) (text, assets string) {
		t.Helper()
		filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
			if strings.HasSuffix(p, ".md") {
				if b, _ := os.ReadFile(p); strings.Contains(string(b), "subject: \""+subject+"\"\n") {
					text, assets = string(b), filepath.Join(filepath.Dir(p), "assets")
				}
			}
			return nil
		})
		if text == "" {
			t.Fatalf("no copy of %s", subject)
		}
		return text, assets
	}
	contains := func(text string, parts ...string) {
		t.Helper()
		for _, p := range parts {
			if !strings.Contains(text, p) {
				t.Errorf("%q is missing in\n%s", p, text)
			}
		}
	}
	byRule := func(string) (SpamCheck, error) {
		return func(m *Message) bool {
			return m.Mail.From.Text != "" && strings.Contains(m.Mail.From.Text, "gewinn.example")
		}, nil
	}
	const inside = "data:image/png;base64,UE5H"

	// Off: never switched on, switched off, or the file cannot be read
	for _, content := range []string{"", `{"load": false}`, `{"load": tru`} {
		s, dir := service(imagesOver(exempt))
		if content != "" {
			os.WriteFile(filepath.Join(dir, ImagesFileName), []byte(content), 0o644)
		}
		run(s, byRule)
		if w, r := web.asked(), router.asked(); w != "" || r != "" {
			t.Fatalf("%q: requests although it is off: %s | %s", content, w, r)
		}
		text, assets := md(dir, "Brief")
		contains(text, web.URL+"/letter.png?an=anna", web.URL+"/away", router.URL+"/direct", inside)
		if e, err := os.ReadDir(assets); err != nil || len(e) != 0 {
			t.Errorf("assets: %v %v", e, err)
		}
	}

	// On: only the letter in the inbox, and nothing from this computer, not even by a redirect
	s, dir := service(imagesOver(exempt))
	if err := s.SetLoadsImages(true); err != nil || !s.LoadsImages() {
		t.Fatal(err)
	}
	run(s, byRule)
	if w, r := web.asked(), router.asked(); w != "/away /letter.png?an=anna" || r != "" {
		t.Errorf("on: %q | %q", w, r)
	}
	text, assets := md(dir, "Brief")
	contains(text, "./assets/1.png", web.URL+"/away", router.URL+"/direct", inside)
	eq(t, string(must(os.ReadFile(filepath.Join(assets, "1.png")))), "PNG/letter.png")
	for _, subject := range []string{"In Bulk", "In Spam", "In Spam/Werbung", "In Papierkorb"} {
		text, _ := md(dir, subject)
		contains(text, web.URL+"/aside", router.URL+"/aside", inside)
	}

	// Switched off again: what was loaded stays, and nothing is loaded for a mail saved anew
	if err := s.SetLoadsImages(false); err != nil {
		t.Fatal(err)
	}
	run(s, byRule)
	eq(t, string(must(os.ReadFile(filepath.Join(assets, "1.png")))), "PNG/letter.png")
	eq(t, web.asked()+router.asked(), "")

	// Nobody can tell what is spam: nothing is loaded. The loader of the program reaches neither server.
	s, _ = service(imagesOver(exempt))
	s.SetLoadsImages(true)
	run(s, func(string) (SpamCheck, error) { return nil, fmt.Errorf("rules broken") })
	s, dir = service(nil)
	s.SetLoadsImages(true)
	run(s, nil)
	if w, r := web.asked(), router.asked(); w != "" || r != "" {
		t.Errorf("requests: %s | %s", w, r)
	}
	text, _ = md(dir, "Brief")
	contains(text, web.URL+"/letter.png?an=anna", router.URL+"/direct")
}

// Switched off while a backup runs: it stops loading at once.
func TestImagesSwitchedOffMeanwhile(t *testing.T) {
	asked := 0
	s := New(Config{ImagesFile: filepath.Join(t.TempDir(), ImagesFileName), Images: func(context.Context, string) ([]byte, error) { asked++; return []byte("PNG"), nil }})
	if err := s.SetLoadsImages(true); err != nil {
		t.Fatal(err)
	}
	fetch, _ := s.imagesFor("konto", AccountOptions{})
	fetch(context.Background(), "https://bilder.example/1.png")
	s.SetLoadsImages(false)
	if _, err := fetch(context.Background(), "https://bilder.example/2.png"); err == nil || asked != 1 {
		t.Errorf("%v, %d requests", err, asked)
	}
}

// Spam in the inbox is known by the rules, those for the text of a mail too.
func TestSpamByRules(t *testing.T) {
	is := SpamByRules(compile(t, `{"rules": [{"id": "own", "folder": "lesen", "when": {"subject": "Glasuren"}},
		{"id": "subject", "folder": "spamWerbung", "when": {"subject": "gewonnen"}}, {"id": "text", "folder": "spamPhishing", "when": {"body": "Hallo"}}]}`), nil, nil)
	for subject, want := range map[string]bool{"Sie haben gewonnen": true, "Nur der Text": true, "Glasuren gewonnen": false} {
		if got := is(&Message{Source: []byte(imageMail("a", "A <a@a.example>", subject, ""))}); got != want {
			t.Errorf("%s: %v", subject, got)
		}
	}
}
