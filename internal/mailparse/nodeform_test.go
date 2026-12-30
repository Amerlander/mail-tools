package mailparse_test

import (
	"encoding/json"
	"time"

	"mail-tools/internal/mailparse"
)

// Form der Node-Ergebnisse (dump.mjs der Node-Fassung) fuer TestCompareCases.

type textInfo struct {
	Len  int    `json:"len"`
	Sha  string `json:"sha"`
	NSha string `json:"nsha"`
}

type addrJS struct {
	Value json.RawMessage `json:"value"`
	Text  *string         `json:"text"`
}

type attJS struct {
	Filename           *string `json:"filename"`
	ContentType        *string `json:"contentType"`
	ContentDisposition *string `json:"contentDisposition"`
	CID                *string `json:"cid"`
	Related            bool    `json:"related"`
	Size               *int    `json:"size"`
	Sha                *string `json:"sha"`
}

type fullJS struct {
	MessageID   *string   `json:"messageId"`
	Subject     *string   `json:"subject"`
	Date        *string   `json:"date"`
	HasDate     bool      `json:"hasDate"`
	From        *addrJS   `json:"from"`
	To          *addrJS   `json:"to"`
	Cc          *addrJS   `json:"cc"`
	Bcc         *addrJS   `json:"bcc"`
	ReplyTo     *addrJS   `json:"replyTo"`
	XSpam       *string   `json:"xSpam"`
	XSpamLevel  *string   `json:"xSpamLevel"`
	Text        *textInfo `json:"text"`
	HTML        *textInfo `json:"html"`
	TextErr     *string   `json:"textErr"`
	Attachments []attJS   `json:"attachments"`
}

type headJS struct {
	MessageID *string           `json:"messageId"`
	From      string            `json:"from"`
	To        string            `json:"to"`
	Subject   string            `json:"subject"`
	Date      *string           `json:"date"`
	Headers   map[string]string `json:"headers"`
}

func str(s string) *string { return &s }

func isoDate(t time.Time) *string {
	if t.IsZero() {
		return nil
	}
	return str(t.UTC().Format("2006-01-02T15:04:05.000Z"))
}

func jsonOf(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func eqJSON(a, b any) bool {
	var x, y any
	_ = json.Unmarshal([]byte(jsonOf(a)), &x)
	_ = json.Unmarshal([]byte(jsonOf(b)), &y)
	return jsonOf(x) == jsonOf(y)
}

func addrOf(l *mailparse.AddressList) *addrJS {
	if l == nil {
		return nil
	}
	if l.Lists != nil {
		return &addrJS{}
	}
	v, _ := json.Marshal(l.Value)
	return &addrJS{Value: v, Text: str(l.Text)}
}
