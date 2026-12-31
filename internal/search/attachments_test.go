package search

import (
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mail-tools/internal/mailparse"
)

// The content decides what the browser shows, and nothing that could run a script at the address of the interface is among it.
func TestShownType(t *testing.T) {
	png, _ := base64.StdEncoding.DecodeString(pngB64)
	for _, c := range []struct{ said, content, want string }{
		{"application/pdf", "%PDF-1.4\n", "application/pdf"},
		{"application/octet-stream", "%PDF-1.4\n", "application/pdf"},
		{"application/pdf", "<html><script>alert(1)</script>", ""},
		{"image/png", string(png), "image/png"},
		{"image/svg+xml", `<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`, ""},
		{"text/plain", "Grüße", "text/plain; charset=utf-8"},
		{"text/plain", "Gr\xfc\xdfe", "text/plain; charset=windows-1252"},
		{"text/plain", "<html><script>alert(1)</script>", ""},
		{"text/plain", "", ""},
		{"text/html", "<p>Hallo", ""},
		{"text/csv", "a;b", ""},
		{"application/zip", "PK\x03\x04", ""},
		{"image/png", "MZ\x90\x00", ""},
	} {
		if got := shownType(&mailparse.Attachment{ContentType: c.said, Content: []byte(c.content)}); got != c.want {
			t.Errorf("%s %q: %q, want %q", c.said, c.content, got, c.want)
		}
	}
}

// Attachments count as the preview lists them: without the pictures in the text. One without a name gets one.
func TestAttachmentList(t *testing.T) {
	m := &mailparse.Mail{HasHTML: true, HTML: "<img src=cid:a>", Attachments: []*mailparse.Attachment{
		{CID: "a", Related: true, ContentType: "image/png"},
		{ContentType: "message/rfc822", Content: []byte("From: a@b.example\r\n\r\nHallo")},
		{Filename: "Angebot.docx", Content: []byte("PK\x03\x04")},
		{ContentType: "application/pdf", Content: []byte("%PDF-1.4")},
	}}
	var got []string
	for _, f := range attachments(m) {
		got = append(got, strings.Join([]string{f.listed.Name, f.listed.Type, f.Name, f.Type}, "|"))
	}
	eq(t, "list", got, []string{"(ohne Namen)|message/rfc822|Anhang.eml|application/octet-stream",
		"Angebot.docx|application/octet-stream|Angebot.docx|application/octet-stream", "(ohne Namen)|application/pdf|Anhang.pdf|application/pdf"})
	for _, nr := range []int{-1, 3} {
		if _, err := PickFile(attachments(m), nr); err == nil {
			t.Errorf("attachment %d", nr)
		}
	}
}

// „Im Backup-Ordner zeigen“ at the attachments selects their ZIP, and the mail where there is none.
func TestRevealAttachments(t *testing.T) {
	fx := newFixture(t)
	fx.run(IndexOptions{})
	var calls []string
	s := New(Options{DataDir: func() (string, error) { return fx.dataDir, nil }, IndexFile: func() string { return fx.dbFile }, Platform: "windows",
		Spawn: func(_, cmdline string) error { calls = append(calls, cmdline); return nil }})
	defer s.Close()
	var id string
	for _, h := range fx.search(Params{Limit: "50"}).Hits {
		if h.Subject == "Ihre Rechnung 2024-0815" {
			id = itoa(h.ID)
		}
	}
	f, err := s.Attachment(id, 0)
	if err != nil || f.Name != "Rechnung-2024-0815.pdf" || !f.Opens || !strings.HasPrefix(string(f.Data), "%PDF") {
		t.Fatalf("attachment: %+v %v", f, err)
	}
	mail, _, _ := s.EmlFile(id)
	zip := strings.TrimSuffix(mail, filepath.Ext(mail)) + ".zip"
	if err := s.RevealAttachments(id); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(zip, []byte("PK"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := s.RevealAttachments(id); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(filepath.Dir(mail), AttachDir, "Rechnung-2024-0815.pdf")
	os.Mkdir(filepath.Dir(file), 0o755)
	if err := errors.Join(os.WriteFile(file, []byte("%PDF"), 0o644), s.RevealAttachments(id)); err != nil {
		t.Fatal(err)
	}
	eq(t, "calls", calls, []string{`explorer.exe /select,"` + mail + `"`, `explorer.exe /select,"` + zip + `"`, `explorer.exe /select,"` + file + `"`})
}

// A mail that was attached to one of the backup is no mail of its own, also not once the .eml it came with is gone.
func TestAttachedMailIsNoMail(t *testing.T) {
	dir := t.TempDir()
	for _, d := range []string{"assets", AttachDir, "Ablage"} {
		os.Mkdir(filepath.Join(dir, d), 0o755)
	}
	of := func(name string) bool {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		return AttachmentsOfLostMail(entries, name)
	}
	eq(t, "a folder of the mailbox of that name", of(AttachDir), false)
	os.WriteFile(filepath.Join(dir, "x.md"), nil, 0o644)
	eq(t, "attachments", of(AttachDir), true)
	eq(t, "another folder", of("Ablage"), false)
}
