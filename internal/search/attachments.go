package search

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"mail-tools/internal/lang"
	"mail-tools/internal/mailparse"
)

// AttachDir (in the folder of a mail) holds its attachments as files (internal/backup, texts.go).
const AttachDir = "attachments"

// AttachmentsOfLostMail: entries is what lies in a folder without an .eml, and name one of the folders in it. Is that the one with the attachments of a mail whose .eml
// is gone? A mail that was attached to it is no mail of the backup. Beside the attachments lie the text and assets/, as in every mail folder.
func AttachmentsOfLostMail(entries []os.DirEntry, name string) bool {
	if name != AttachDir {
		return false
	}
	text, assets := false, false
	for _, e := range entries {
		text = text || !e.IsDir() && strings.HasSuffix(strings.ToLower(e.Name()), ".md")
		assets = assets || e.IsDir() && e.Name() == "assets"
	}
	return text && assets
}

// The attachments of an open mail, to open them in the browser or to download them.

// File is one attachment as the browser gets it.
type File struct {
	Name   string
	Type   string // "application/octet-stream" if the browser is to download it
	Opens  bool   // the browser may show it itself
	Data   []byte
	listed PreviewAttachment
}

// attachments: those the preview lists, without the pictures that stand in the text of the mail (filesOf).
func attachments(m *mailparse.Mail) []File {
	out := []File{}
	for _, a := range filesOf(m) {
		f := File{Name: a.Filename, Type: shownType(a), Data: a.Content}
		f.listed = PreviewAttachment{Name: shownName(a.Filename), Type: a.ContentType, Size: a.Size()}
		if f.Name == "" {
			f.Name = lang.T("Anhang") + extensions[baseType(f.Type)]
			if baseType(a.ContentType) == "message/rfc822" {
				f.Name = lang.T("Anhang") + ".eml"
			}
		}
		if f.listed.Type == "" {
			f.listed.Type = "application/octet-stream"
		}
		if f.Type == "" {
			f.Type = "application/octet-stream"
		} else {
			f.Opens, f.listed.Opens = true, true
		}
		out = append(out, f)
	}
	return out
}

// extensions of what the browser shows, for an attachment without a name
var extensions = map[string]string{"application/pdf": ".pdf", "image/png": ".png", "image/jpeg": ".jpg", "image/gif": ".gif", "image/webp": ".webp",
	"image/bmp": ".bmp", "text/plain": ".txt"}

func baseType(t string) string {
	t, _, _ = strings.Cut(t, ";")
	return strings.ToLower(strings.TrimSpace(t))
}

// shownType: the type under which the browser shows an attachment, "" if it is to download it. The content decides and not what the mail says, and
// only what cannot run a script at the address of the interface is shown: PDFs, pictures without SVG, and plain text, never HTML.
func shownType(a *mailparse.Attachment) string {
	t := http.DetectContentType(a.Content)
	switch base := baseType(t); {
	case base != "text/plain":
		if extensions[base] == "" {
			return ""
		}
	case baseType(a.ContentType) != "text/plain" || len(a.Content) == 0:
		return "" // also a script or a table is text, those belong to another program
	case t == "text/plain; charset=utf-8" && !utf8.Valid(a.Content):
		return "text/plain; charset=windows-1252"
	}
	return t
}

// Attachment: the nr-th attachment the preview of a mail lists, from 0
func (s *Service) Attachment(id string, nr int) (File, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, m, err := s.geparst(id)
	if err != nil {
		return File{}, err
	}
	return PickFile(attachments(m), nr)
}

// PickFile: the nr-th of these files, or the error for the interface
func PickFile(files []File, nr int) (File, error) {
	if nr < 0 || nr >= len(files) {
		return File{}, fehler(404, lang.T("Diesen Anhang gibt es nicht."))
	}
	return files[nr], nil
}

// RevealAttachments opens the folder with the attachments of a mail like Reveal, the first one selected. Without it, the ZIP they are in (a mail of before, or files
// that run something), and without that the mail.
func (s *Service) RevealAttachments(id string) error {
	path, _, err := s.EmlFile(id)
	if err != nil {
		return err
	}
	dir := filepath.Join(filepath.Dir(path), AttachDir)
	if fi, err := os.Lstat(dir); err == nil && fi.IsDir() { // no link that leads out of the backup, as below
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			if e.Type().IsRegular() {
				return s.show(filepath.Join(dir, e.Name()))
			}
		}
	}
	zip := strings.TrimSuffix(path, filepath.Ext(path)) + ".zip"
	if fi, err := os.Lstat(zip); err == nil && fi.Mode().IsRegular() { // no link that leads out of the backup
		path = zip
	}
	return s.show(path)
}
