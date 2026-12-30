package mailparse_test

import (
	"fmt"
	"strings"
	"testing"

	"mail-tools/internal/mailparse"
	"mail-tools/internal/rules"
)

// linkMail: a plain and an HTML text and, with it, an attachment
func linkMail(html, attachment string) string {
	s := "From: X <x@y.example>\r\nSubject: Test\r\nMIME-Version: 1.0\r\nContent-Type: multipart/mixed; boundary=m\r\n\r\n" +
		"--m\r\nContent-Type: multipart/alternative; boundary=a\r\n\r\n--a\r\nContent-Type: text/plain\r\n\r\nSiehe https://plain.example/x\r\n" +
		"--a\r\nContent-Type: text/html; charset=utf-8\r\n\r\n" + html + "\r\n--a--\r\n"
	if attachment != "" {
		s += "--m\r\nContent-Type: application/pdf; name=a.pdf\r\nContent-Disposition: attachment\r\n\r\n" + attachment + "\r\n"
	}
	return s + "--m--\r\n"
}

func TestReadBody(t *testing.T) {
	html := `<html><head><style>a{}</style></head><body><a href="https://Evil.example/?a=1&amp;b=2" class=btn><b>www.bank</b>.example
		<br></a><map><area href='https://map.example'></map><a>nothing</a><a name=x href="">empty</a><!-- <a href="https://no.example">no</a> -->
		<a href="https://pic.example"><img src=x alt="www.alt.example"></a></body></html>`
	want := "{https://Evil.example/?a=1&b=2 www.bank.example} {https://map.example } {https://pic.example }"
	text := func(b mailparse.Body) string { return strings.Trim(fmt.Sprint(b.Links), "[]") }
	b, err := mailparse.ReadBody([]byte(linkMail(html, "")), rules.BodyMaxChars, false)
	if err != nil || text(b) != want || b.LinksCut || !strings.Contains(b.Text, "plain.example") {
		t.Errorf("%+v %v", b, err)
	}
	// Without an HTML text the addresses in the plain one are links
	b, _ = mailparse.ReadBody(roh("Siehe https://a.example/x und www.b.example."), rules.BodyMaxChars, false)
	if got := text(b); got != "{https://a.example/x https://a.example/x} {http://www.b.example. www.b.example.}" {
		t.Errorf("plain text: %s", got)
	}

	// Only the beginning of a mail: whether links are missing
	whole := linkMail(html, strings.Repeat("x", 500))
	at := func(s string) int { return strings.Index(whole, s) }
	for _, c := range []struct {
		n    int
		want bool
		what string
	}{
		{at("Siehe"), true, "nothing but headers"},
		{at("plain.example"), true, "in the plain text"},
		{at("text/html"), true, "before the HTML text"},
		{at("map.example"), true, "in the HTML text"},
		{len(whole) - 100, false, "in the attachment"},
	} {
		if b, err := mailparse.ReadBody([]byte(whole[:c.n]), rules.BodyMaxChars, true); err != nil || b.LinksCut != c.want {
			t.Errorf("%s: %+v %v", c.what, b, err)
		}
	}
}
