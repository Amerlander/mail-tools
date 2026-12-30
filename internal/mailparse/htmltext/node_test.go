package htmltext

import (
	"encoding/json"
	"strings"
	"testing"

	"mail-tools/internal/nodegold"
)

// Vergleich mit html-to-text der Node-Fassung (festgehaltene Ergebnisse in testdata/node-convert.json).

var samples = []string{
	"",
	"Hallo Welt",
	"<p>Absatz eins</p><p>Absatz zwei</p>",
	"<html><head><title>Titel</title><style>p{color:red}</style></head><body><p>Nur der Body</p></body></html>",
	"<title>Ohne Body &amp; mit Titel</title><style>.x{}</style>Text danach",
	"<div>a<div>b</div>c</div><span>d</span>",
	"<h1>Überschrift groß</h1><h4>klein ß straße</h4>",
	"<ul><li>eins</li><li>zwei<ul><li>innen</li></ul></li><!-- k --><li>drei</li></ul>",
	"<ol start=\"3\"><li>a</li><li>b</li></ol><ol type=\"i\" start=\"8\"><li>x</li><li>y</li></ol><ol type=\"A\"><li>p</li></ol>",
	"<ol start=\"abc\"><li>a</li></ol><ol start=\"0x10\" type=\"a\"><li>b</li></ol>",
	"<a href=\"https://example.com/x?a=1&amp;b=2\">Link</a> und <a href=\"mailto:a@b.de\">Mail</a> und <a href=\"#top\">oben</a>",
	"<a href=\"https://example.com\"><img src=\"https://example.com/i.png\" alt=\"Bild\"></a>",
	"<img src=\"cid:abc\"><img alt=\"nur alt\"><img>",
	"<blockquote><p>Zitat</p><blockquote>tief</blockquote></blockquote>",
	"<pre>  vor\n   formatiert  </pre>nachher",
	"Zeile<br>Umbruch<br/><br>leer</br>x",
	"<table><tr><td>Zelle 1</td><td>Zelle 2</td></tr><tr><th>Kopf</th></tr></table>",
	"<p>unclosed<p>next<div>block</p>",
	"&nbsp;&amp;&lt;&gt;&quot;&#39;&#x20AC;&#8364;&euro;&notit;&not;&noti &copy &COPY; &#0; &#128; &#xD800; &#99999999999;",
	"<a title=\"&notit\" href=\"x?a=1&copy=2&amp;\">t</a>",
	"&Afr;&NotEqualTilde;&fjlig; &amp",
	strings.Repeat("wort ", 40),
	"https://example.com/" + strings.Repeat("sehrlang", 20) + " danach",
	"vor " + strings.Repeat("x", 90) + "undefined" + strings.Repeat("y", 30) + " nach",
	"<hr><p>nach Linie</p>",
	"<script>alert(1)</script>sichtbar<style>.a{}</style>",
	"<svg><title>svg</title><path/></svg>nach svg",
	"<![CDATA[cdata]]>text<!DOCTYPE html><?xml x?>",
	"<p>a</p>\n\n   <p>b</p>\n",
	"<div>​  nbsp und zwsp </div>",
	"tab\tund\fform",
	"<p>Text</p><unbekannt>tag</unbekannt><b>fett</b><i>kursiv</i>",
	"<body><p>eins</p></body><body>zwei</body>",
	"<ul> <li>a</li> text <b>b</b></ul>",
	"<a href=\"x\">a</a><a href=\"x\"></a>",
	"<h2><a href=\"https://e.de\">Link in Überschrift</a></h2>",
	"<p>abc<wbr>def" + strings.Repeat("g", 80) + "</p>",
	"<div>abgeschnitten <a href=\"x",
	"<table><td>ohne tr</td></table>",
	"<p>emoji 😀 " + strings.Repeat("ä", 79) + " ende</p>",
	"<li>ohne liste</li>",
	"<dl><dt>Begriff</dt><dd>Erklärung</dd></dl>",
	"<blockquote>" + strings.Repeat("lang ", 30) + "</blockquote>",
	"<ul><li>" + strings.Repeat("eintrag ", 20) + "</li></ul>",
}

func TestCompareConvert(t *testing.T) {
	out := nodegold.Call(t, "testdata/node-convert.json", "internal/mailparse/htmltext/testdata/convert.mjs", nodegold.F("convert", samples))
	var node []struct {
		Text  *string `json:"text"`
		Error string  `json:"error"`
	}
	if err := json.Unmarshal(out[0].Value, &node); err != nil {
		t.Fatal(err)
	}
	for i, s := range samples {
		got, err := Convert(s)
		want := node[i]
		if want.Text == nil {
			if err == nil {
				t.Errorf("Convert(%.80q): Node wirft %q, Go nicht", s, want.Error)
			}
			continue
		}
		if err != nil {
			t.Errorf("Convert(%.80q): Go-Fehler %v", s, err)
			continue
		}
		if got != *want.Text {
			t.Errorf("Convert(%.80q)\n  Node: %q\n  Go:   %q", s, *want.Text, got)
		}
	}
}
