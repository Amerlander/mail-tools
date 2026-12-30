package filetext

import (
	"bytes"
	"context"
	"errors"
	"image"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"mail-tools/internal/filetext/filetest"
)

// TestMain: this test program is the child process too, once as it is and once with files that make it misbehave
func TestMain(m *testing.M) {
	if IsChild(os.Args) {
		ChildMain(os.Args)
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "misbehave" {
		misbehave()
		return
	}
	os.Exit(m.Run())
}

func misbehave() {
	writeFrame(os.Stdout, ansReady, nil)
	for n := 0; ; n++ {
		_, pdf, err := readFrame(os.Stdin, MaxSize)
		if err != nil {
			return
		}
		switch s := string(pdf); s {
		case "only as first":
			if n > 0 {
				writeFrame(os.Stdout, ansUnreadable, []byte("not the first"))
				continue
			}
			writeFrame(os.Stdout, ansText, pdf)
		case "hang":
			time.Sleep(time.Hour)
		case "crash":
			panic("crash")
		case "memory":
			var keep [][]byte
			for {
				b := make([]byte, 64<<20)
				for i := 0; i < len(b); i += 4096 {
					b[i] = 1
				}
				keep = append(keep, b)
			}
		case "env":
			writeFrame(os.Stdout, ansText, []byte(strings.Join(os.Environ(), "\n")))
		default:
			writeFrame(os.Stdout, ansText, pdf)
		}
	}
}

// reads: the reader finds these words in the file
func reads(t *testing.T, r *Reader, name string, kind Kind, data []byte, words ...string) Result {
	t.Helper()
	res, err := r.Read(context.Background(), kind, data)
	if err != nil {
		t.Errorf("%s: %v", name, err)
	}
	for _, w := range words {
		if !strings.Contains(res.Text, w) {
			t.Errorf("%s: %q fehlt in %q", name, w, res.Text)
		}
	}
	return res
}

func TestReadRealPDF(t *testing.T) {
	r := New(Options{})
	defer r.Close()
	res := reads(t, r, "PDF", PDF, filetest.PDF("Rechnung für Müller\nWärmepum-\npenanlage", "Zweite Seite mit genug Text"), "Rechnung für Müller", "Wärmepumpenanlage", "Zweite Seite")
	if res.Partly || res.Recognized {
		t.Errorf("%+v", res)
	}
	for name, b := range map[string][]byte{"no PDF": []byte("hello"), "damaged": []byte("%PDF-1.4\n1 0 obj <<"), "empty": nil} {
		if _, err := r.Read(context.Background(), PDF, b); !errors.Is(err, ErrUnreadable) {
			t.Errorf("%s: %v", name, err)
		}
	}
	reads(t, r, "after bad files", PDF, filetest.PDF("danach"), "danach")
}

func TestOfficeAndText(t *testing.T) {
	r := New(Options{})
	defer r.Close()
	reads(t, r, "Word", Office, filetest.Word("Kursplan Herbst\nTöpfern & Glasieren"), "Kursplan Herbst\nTöpfern & Glasieren")
	reads(t, r, "Excel", Office, filetest.Excel("Teilnehmer", "Name\tBetrag\nMüller\t118.5"), "Teilnehmer", "Name", "Müller", "118.5")
	res := reads(t, r, "PowerPoint", Office, filetest.Zip("ppt/slides/slide10.xml", `<p:sld xmlns:a="a" xmlns:p="p"><a:t>zuletzt</a:t></p:sld>`,
		"ppt/slides/slide2.xml", `<p:sld xmlns:a="a" xmlns:p="p"><a:p><a:r><a:t>zuerst</a:t></a:r></a:p></p:sld>`))
	if strings.Join(strings.Fields(res.Text), " ") != "zuerst zuletzt" {
		t.Errorf("slides: %q", res.Text)
	}
	res = reads(t, r, "OpenDocument", Office, filetest.Zip("mimetype", "application/vnd.oasis.opendocument.text", "content.xml",
		`<o:document-content xmlns:o="o" xmlns:t="t"><o:font>Schriftart</o:font><o:body><t:p>Satzung<t:tab/>des <t:span>Vereins</t:span></t:p></o:body></o:document-content>`), "Satzung des Vereins")
	if strings.Contains(res.Text, "Schriftart") {
		t.Errorf("not text of the document: %q", res.Text)
	}
	res = reads(t, r, "tracked changes", Office, filetest.Zip("word/document.xml",
		`<w:document xmlns:w="w"><w:body><w:p><w:del><w:delText>alt</w:delText></w:del><w:ins><w:t>neu</w:t></w:ins></w:p></w:body></w:document>`), "neu")
	if strings.Contains(res.Text, "alt") {
		t.Errorf("deleted words: %q", res.Text)
	}
	for name, b := range map[string][]byte{"with a password": {0xd0, 0xcf, 0x11, 0xe0}, "only a zip": filetest.Zip("a.txt", "x"), "damaged": filetest.Zip("word/document.xml", "<w><t>x")} {
		if _, err := r.Read(context.Background(), Office, b); !errors.Is(err, ErrUnreadable) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Blanks pack into a thousandth
	if res, err := r.Read(context.Background(), Office, filetest.Zip("word/document.xml", "<w><t>vorn</t>"+strings.Repeat(" ", unpackMax+1000))); err != nil || !res.Partly {
		t.Errorf("zip bomb: partly %v, %v", res.Partly, err)
	}

	reads(t, r, "UTF-8", Text, []byte("Datum;Größe"), "Datum;Größe")
	reads(t, r, "Windows", Text, []byte("Datum;Gr\xf6\xdfe"), "Datum;Größe")
	reads(t, r, "UTF-16", Text, []byte("\xff\xfeG\x00r\x00\xf6\x00\xdf\x00e\x00"), "Größe")
	if _, err := r.Read(context.Background(), Text, []byte("a\x00b")); !errors.Is(err, ErrUnreadable) {
		t.Errorf("no text: %v", err)
	}
}

func TestTextRecognition(t *testing.T) {
	r := New(Options{})
	defer r.Close()
	const text = "Quittung der Werkstatt\nBrennofen gewartet am 12.03.2026\nSumme 184,50 Euro"
	if runtime.GOOS != "windows" && runtime.GOOS != "darwin" {
		if res := reads(t, r, "without text recognition", PDF, filetest.ScannedPDF(text)); strings.TrimSpace(res.Text) != "" {
			t.Errorf("%q", res.Text)
		}
		t.Skip("no text recognition here")
	}
	page := filetest.Page(text)
	res := reads(t, r, "scanned PDF", PDF, filetest.ScannedPDF(text, "Rückseite"), "Quittung der Werkstatt", "Brennofen", "184,50", "Rückseite")
	if !res.Recognized || res.Partly {
		t.Errorf("scanned PDF: %+v", res)
	}
	for name, b := range map[string][]byte{"JPEG": filetest.JPEG(page), "PNG": filetest.PNG(page)} {
		if res := reads(t, r, name, Image, b, "Quittung", "Brennofen"); !res.Recognized {
			t.Errorf("%s: %+v", name, res)
		}
	}
	// A phone stores the page lying on its side and notes how to turn it
	side := filetest.JPEG(turn(page, 8))
	exif := append([]byte("\xff\xe1\x00\x22Exif\x00\x00MM\x00\x2a\x00\x00\x00\x08\x00\x01\x01\x12\x00\x03\x00\x00\x00\x01\x00\x06\x00\x00\x00\x00\x00\x00"), side[2:]...)
	reads(t, r, "photo", Image, append([]byte{0xff, 0xd8}, exif...), "Quittung", "Brennofen")

	umlauts := filetest.Page("Die alte Ölleitung liegt tief\nÄrger mit der Übergabe\nSchlüssel, Größe, Gerät, höher")
	res = reads(t, r, "umlauts", Image, filetest.PNG(umlauts), "Schlüssel", "Größe", "Gerät", "höher")
	if runtime.GOOS == "darwin" { // Windows loses the dots of some capitals
		for _, w := range []string{"Ölleitung", "Ärger", "Übergabe"} {
			if !strings.Contains(res.Text, w) {
				t.Errorf("umlauts: no %q in %q", w, res.Text)
			}
		}
	}

	if res := reads(t, r, "blank", Image, filetest.PNG(filetest.Page(""))); res.Text != "" || res.Recognized {
		t.Errorf("blank: %+v", res)
	}
	reads(t, r, "tiny", Image, filetest.PNG(image.NewGray(image.Rect(0, 0, 1, 1))))
	reads(t, r, "transparent", Image, filetest.PNG(image.NewNRGBA(image.Rect(0, 0, 300, 300))))
	if _, err := r.Read(context.Background(), Image, []byte("no image")); !errors.Is(err, ErrUnreadable) {
		t.Errorf("no image: %v", err)
	}
}

func TestTurn(t *testing.T) {
	img := &image.Gray{Pix: []byte{1, 2, 3, 4, 5, 6}, Stride: 3, Rect: image.Rect(0, 0, 3, 2)}
	for o, want := range map[int][]byte{1: {1, 2, 3, 4, 5, 6}, 2: {3, 2, 1, 6, 5, 4}, 3: {6, 5, 4, 3, 2, 1}, 4: {4, 5, 6, 1, 2, 3},
		5: {1, 4, 2, 5, 3, 6}, 6: {4, 1, 5, 2, 6, 3}, 7: {6, 3, 5, 2, 4, 1}, 8: {3, 6, 2, 5, 1, 4}} {
		if got := turn(img, o).Pix; !bytes.Equal(got, want) {
			t.Errorf("%d: %v, want %v", o, got, want)
		}
	}
	for name, b := range map[string]string{"cut": "\xff\xd8\xff\xe1\x00\x10Exif\x00\x00MM", "no place": "\xff\xd8\xff\xe1\x00\x10Exif\x00\x00MM\x00\x2a\xff\xff\xff\xff", "empty": ""} {
		if o := orientation([]byte(b)); o != 1 {
			t.Errorf("%s: %d", name, o)
		}
	}
}

func TestKindOf(t *testing.T) {
	for _, c := range []struct {
		name, ct string
		want     Kind
	}{
		{"Rechnung.PDF", "application/octet-stream", PDF}, {"", "application/pdf", PDF}, {"scan", "Application/PDF", PDF},
		{"Kurs.docx", "application/octet-stream", Office}, {"Foto.JPG", "image/jpeg", Image}, {"liste.csv", "text/plain", Text}, {"", "text/plain", Text},
		{"firmware.hex", "text/plain", None}, {"smime.p7s", "application/pkcs7-signature", None}, {"alles.zip", "application/zip", None}, {"logo.svg", "image/svg+xml", None},
	} {
		if got := KindOf(c.name, c.ct); got != c.want {
			t.Errorf("%s (%s): %d, want %d", c.name, c.ct, got, c.want)
		}
	}
}

func TestChildThatMisbehaves(t *testing.T) {
	t.Setenv("MAIL_SORTER_MASTER", "geheim")
	r := New(Options{Args: []string{"misbehave"}, Hard: 5 * time.Second})
	defer r.Close()
	for _, bad := range []string{"hang", "crash", "memory"} {
		t0 := time.Now()
		if _, err := r.Read(context.Background(), PDF, []byte(bad)); !errors.Is(err, ErrUnreadable) {
			t.Errorf("%s: %v", bad, err)
		}
		if d := time.Since(t0); d > 20*time.Second {
			t.Errorf("%s: took %v", bad, d)
		}
		reads(t, r, "after "+bad, PDF, []byte("good"), "good")
	}
	if env, err := r.Read(context.Background(), PDF, []byte("env")); err != nil || strings.Contains(env.Text, "geheim") {
		t.Errorf("environment of the child: %q %v", env.Text, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(200*time.Millisecond, cancel)
	if _, err := r.Read(ctx, PDF, []byte("hang")); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
}

// A file that fails only because of those before it is read in a new process
func TestSecondTryInNewProcess(t *testing.T) {
	r := New(Options{Args: []string{"misbehave"}})
	defer r.Close()
	for _, s := range []string{"good", "only as first", "good"} {
		reads(t, r, s, PDF, []byte(s), s)
	}
	for range filesPerProcess {
		if _, err := r.Read(context.Background(), PDF, []byte("good")); err != nil {
			t.Fatal(err)
		}
	}
	if r.count > filesPerProcess {
		t.Errorf("%d files in one process", r.count)
	}
}

func TestReaderDoesNotStart(t *testing.T) {
	r := New(Options{Exe: "gibt-es-nicht.exe"})
	if _, err := r.Read(context.Background(), PDF, filetest.PDF("x")); !errors.Is(err, ErrNotStarted) {
		t.Error(err)
	}
}
