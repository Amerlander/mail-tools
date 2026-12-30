package main

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"time"

	"mail-tools/internal/imapx/imaptest"
	"mail-tools/internal/search"
)

// --nachzuegler: a mail of a new sender that arrives in the first account only after the first backup. Sorted without backing up
// again („Postfächer“, „Neu sortieren …“), it lies in „Unbestätigt“ and is not in the backup yet.

// firstServer is that of the first account (kontenAnlegen).
var firstServer *imaptest.Server

var demoLate = mail{0, "Kunstpreis Lindenau <jury@kunstpreis-lindenau.example>", "Einladung zum Kunstpreis 2027", `<div style="max-width:520px;margin:0 auto;font-family:Georgia,serif">
<div style="background:#5b3a29;color:#fff;padding:18px 20px;font-size:22px">Kunstpreis Lindenau 2027</div>
<div style="border:1px solid #dccfc4;padding:20px">
<p>Guten Tag,</p>
<p>die Jury hat Ihre Schalen in der Ausstellung gesehen und lädt Sie ein, <b>drei Arbeiten</b> einzureichen.</p>
<ul><li>Einsendeschluss: 31. März</li><li>Die Teilnahme kostet nichts.</li></ul>
<p>Mit freundlichen Grüßen<br>Die Jury</p>
<img src="https://kunstpreis-lindenau.example/logo.png" width="120" height="40" alt="Logo">
</div></div>`, false}

// demoImage stands in for the internet when „Bilder aus dem Internet laden“ is on: it says which sender would have seen the mail, and gives a
// small picture for each.
func demoImage(_ context.Context, url string) ([]byte, error) {
	fmt.Fprintln(os.Stderr, "Bild beim Absender abgerufen:", url)
	img := image.NewNRGBA(image.Rect(0, 0, 120, 40))
	draw.Draw(img, img.Rect, image.NewUniform(color.NRGBA{0x5b, 0x3a, 0x29, 0xff}), image.Point{}, draw.Src)
	var b bytes.Buffer
	err := png.Encode(&b, img)
	return b.Bytes(), err
}

func addLate(ctx context.Context, t *ohneTest, index *search.Service) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(300 * time.Millisecond):
		}
		if st, err := index.Status(); err == nil && st.Ready && (st.Job == nil || st.Job.Status != "running") {
			firstServer.Add(t, "INBOX", rohNeu(9001, demoKonten[0].user, "dkim=none; spf=pass smtp.mailfrom=jury@kunstpreis-lindenau.example", demoLate))
			fmt.Fprintf(os.Stderr, "Neue Mail angekommen: %s\n", demoLate.subject)
			return
		}
	}
}
