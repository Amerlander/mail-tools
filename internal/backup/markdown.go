package backup

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	htmltomarkdown "github.com/JohannesKaufmann/html-to-markdown/v2"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"mail-tools/internal/mailparse"
)

// The .md of a mail: to read, search and filter it in Obsidian or a text editor. Everything in it comes from the .eml, so it belongs to the user, who may write
// into it (ownText in filestate.go). The text is made as in convertEmailToMarkdown of Node, with html-to-markdown instead of turndown. Different from Node on purpose:
//   - The head is properties in YAML, with links to the attachments as files (textHead). Mails saved before get it from Upkeep.reformTexts (texts.go).
//   - Mails ohne HTML: der Text unveraendert (Node: textAsHtml durch turndown).
//   - Images on the internet: only if the owner wants it and not for every mail (images.go), http(s) only. One that is not loaded keeps its
//     address (Node fell back to the text of the whole mail then). Local paths are never read.

// imageExt wie path.extname(new URL(src).pathname).slice(1) || 'jpg', nur Buchstaben und Ziffern.
func imageExt(u *url.URL) string {
	ext := strings.TrimPrefix(path.Ext(u.Path), ".")
	for _, r := range ext {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9') || len(ext) > 10 {
			return "jpg"
		}
	}
	if ext == "" {
		return "jpg"
	}
	return ext
}

func attr(n *html.Node, key string) (string, bool) {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val, true
		}
	}
	return "", false
}

func setAttr(n *html.Node, key, val string) {
	for i := range n.Attr {
		if n.Attr[i].Key == key {
			n.Attr[i].Val = val
			return
		}
	}
	n.Attr = append(n.Attr, html.Attribute{Key: key, Val: val})
}

// localizeImages laedt externe Bilder nach assetsDir (1.png, 2.jpg, … in der Reihenfolge im Dokument) und setzt
// src auf ./assets/<name>. Entfernt vorher CSS (style, link rel=stylesheet). fetch nil: loads nothing.
func localizeImages(ctx context.Context, doc *html.Node, assetsDir string, fetch ImageFetcher) {
	var imgs, remove []*html.Node
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			switch n.DataAtom {
			case atom.Style:
				remove = append(remove, n)
				return
			case atom.Link:
				if rel, _ := attr(n, "rel"); rel == "stylesheet" {
					remove = append(remove, n)
					return
				}
			case atom.Img:
				imgs = append(imgs, n)
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	for _, n := range remove {
		n.Parent.RemoveChild(n)
	}
	if fetch == nil {
		return
	}

	type job struct {
		n    *html.Node
		u    *url.URL
		data []byte
	}
	var jobs []*job
	for _, n := range imgs {
		src, _ := attr(n, "src")
		if strings.HasPrefix(src, "data:image/") {
			continue // eingebettet (auch cid:-Bilder, die mailparse eingesetzt hat)
		}
		u, err := url.Parse(src)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			continue
		}
		jobs = append(jobs, &job{n: n, u: u})
	}
	if len(jobs) == 0 {
		return
	}
	ch := make(chan *job)
	var wg sync.WaitGroup
	for range min(imageWorkers, len(jobs)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range ch {
				if ctx.Err() == nil {
					j.data, _ = fetch(ctx, j.u.String())
				}
			}
		}()
	}
	for _, j := range jobs {
		ch <- j
	}
	close(ch)
	wg.Wait()
	counter := 1
	for _, j := range jobs {
		if j.data == nil {
			continue
		}
		name := fmt.Sprintf("%d.%s", counter, imageExt(j.u))
		if err := os.WriteFile(filepath.Join(assetsDir, name), j.data, 0o644); err != nil {
			continue
		}
		setAttr(j.n, "src", "./assets/"+name)
		counter++
	}
}

// htmlToMarkdown: Bilder lokal ablegen, dann html-to-markdown (Fehler und Panik: ok false).
func htmlToMarkdown(ctx context.Context, src, assetsDir string, fetch ImageFetcher) (md string, ok bool) {
	defer func() {
		if recover() != nil {
			md, ok = "", false
		}
	}()
	doc, err := html.Parse(strings.NewReader(src))
	if err != nil {
		return "", false
	}
	localizeImages(ctx, doc, assetsDir, fetch)
	out, err := htmltomarkdown.ConvertNode(doc)
	if err != nil {
		return "", false
	}
	return string(out), true
}

// textForm is the form of the .md written now (MailState.Form). 0 stands for the one of before, whose head was a list in the text (legacyHead).
const textForm = 2

// legacyBody stood between that head and the text of the mail.
const legacyBody = "\n### Email Body:\n\n"

// mailText is what the .md of a mail says: head and text. It creates assetsDir, also without images (as in Node). links: from unpack.
func mailText(ctx context.Context, m *mailparse.Mail, account, folder string, links []attachmentLink, assetsDir string, fetch ImageFetcher) string {
	os.MkdirAll(assetsDir, 0o755)
	return textHead(m, account, folder, links) + mailBody(ctx, m, assetsDir, fetch)
}

func mailBody(ctx context.Context, m *mailparse.Mail, assetsDir string, fetch ImageFetcher) string {
	if m.HasHTML {
		if md, ok := htmlToMarkdown(ctx, m.HTML, assetsDir, fetch); ok {
			return md
		}
	}
	return m.Text
}

// textHead: the properties Obsidian shows and filters by (YAML), then the links to the attachments. The names of the properties are the same in every
// language, so that a filter fits every mail. account and folder are those of the backup. A property without a value is left out.
func textHead(m *mailparse.Mail, account, folder string, links []attachmentLink) string {
	var b strings.Builder
	list := func(name string, l *mailparse.AddressList) {
		if all := addressTexts(l); len(all) > 0 {
			b.WriteString(name + ":\n")
			for _, a := range all {
				b.WriteString("  - " + yamlText(a) + "\n")
			}
		}
	}
	b.WriteString("---\nsubject: " + yamlText(m.Subject) + "\n")
	if from := addressTexts(m.From); len(from) > 0 {
		b.WriteString("from: " + yamlText(strings.Join(from, ", ")) + "\n")
	}
	list("to", m.To)
	list("cc", m.Cc)
	if m.HasDate && !m.DateInvalid {
		b.WriteString("date: " + m.Date.In(time.Local).Format("2006-01-02T15:04:05") + "\n")
	}
	b.WriteString(folderLine(folder) + "\naccount: " + yamlText(account) + "\n")
	if spam := strings.TrimSpace(m.Headers.String("x-spam") + " " + m.Headers.String("x-spam-level")); spam != "" {
		b.WriteString("spam: " + yamlText(spam) + "\n")
	}
	b.WriteString("---\n\n")
	if len(links) > 0 {
		for i, l := range links {
			if i > 0 {
				b.WriteString(", ")
			} else {
				b.WriteString("**Attachments:** ")
			}
			b.WriteString("[" + l.text + "](./" + reLinkUnsafe.ReplaceAllStringFunc(l.file, func(s string) string { return fmt.Sprintf("%%%02X", s[0]) }) + ")")
		}
		b.WriteString("\n\n")
	}
	return b.String()
}

// reLinkUnsafe: what would end or change a link in Markdown. File names have no other such characters (attachmentName).
var reLinkUnsafe = regexp.MustCompile(`[ %()]`)

func folderLine(folder string) string { return "folder: " + yamlText(folder) }

// inFolder puts another folder into the head of a .md and leaves everything else as it is. false: it has no such head.
func inFolder(md []byte, folder string) ([]byte, bool) {
	const start = "---\nsubject: "
	end := bytes.Index(md, []byte("\n---\n"))
	if !bytes.HasPrefix(md, []byte(start)) || end < 0 {
		return nil, false
	}
	from := bytes.Index(md[:end], []byte("\nfolder: ")) + 1 // the values before it are in quotes and have no line breaks
	if from == 0 {
		return nil, false
	}
	to := from + bytes.IndexByte(md[from:], '\n')
	return slices.Concat(md[:from], []byte(folderLine(folder)), md[to:]), true
}

// yamlText is a text as YAML and JSON both write it, in one line.
func yamlText(s string) string {
	s = strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == 0xFFFE || r == 0xFFFF {
			return ' '
		}
		return r
	}, s)), " ")
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.Encode(s)
	return strings.TrimSuffix(b.String(), "\n")
}

// addressTexts: „Name <address>“ of everybody in a line of the header, those in a group too.
func addressTexts(l *mailparse.AddressList) (out []string) {
	if l == nil {
		return nil
	}
	var add func([]*mailparse.Address)
	add = func(list []*mailparse.Address) {
		for _, a := range list {
			switch {
			case a == nil:
			case len(a.Group) > 0:
				add(a.Group)
			case a.Name != "" && a.Address != "":
				out = append(out, a.Name+" <"+a.Address+">")
			case a.Name+a.Address != "":
				out = append(out, a.Name+a.Address)
			}
		}
	}
	add(l.Value)
	return out
}

// legacyHead is the head of a .md in the form of before. Only to recognise one that nobody changed (Upkeep.reform).
func legacyHead(m *mailparse.Mail, mailbox string) string {
	or := func(s, alt string) string {
		if s == "" {
			return alt
		}
		return s
	}
	from, to := "", ""
	if m.From != nil {
		from = m.From.Text
	}
	if m.To != nil {
		to = m.To.Text
	}
	var atts []string
	for _, a := range m.Attachments {
		atts = append(atts, fmt.Sprintf("[%s](%s)", a.Filename, a.CID))
	}
	spamState := ""
	if m.Headers.String("x-spam-level") != "" || m.Headers.String("x-spam") != "" {
		spamState = fmt.Sprintf("# Spam: %s: %s", m.Headers.String("x-spam"), m.Headers.String("x-spam-level"))
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n  \n### Email Metadata:\n", spamState)
	fmt.Fprintf(&b, "- **Mailbox:** %s\n", or(mailbox, "Unknown Mailbox"))
	fmt.Fprintf(&b, "- **From:** %s\n", or(from, "Unknown Sender"))
	fmt.Fprintf(&b, "- **To:** %s\n", or(to, "Unknown Receiver"))
	fmt.Fprintf(&b, "- **Subject:** %s\n", or(m.Subject, "No Subject"))
	fmt.Fprintf(&b, "- **Date:** %s\n", DateString(m))
	fmt.Fprintf(&b, "- **Attachments:** %s\n", or(strings.Join(atts, ", "), "None"))
	return b.String() + legacyBody
}
