package sorter

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/emersion/go-imap/v2"

	"mail-tools/internal/imapx/imaptest"
	"mail-tools/internal/jsonx"
	"mail-tools/internal/rules"
)

var suggestTargets = rules.Folders{
	{Key: "lesen", Path: []string{"Lesen"}, Usual: []string{"Newsletter", "Read later"}},
	{Key: "bestellungen", Path: []string{"Bestellungen und Belege"}, Usual: []string{"Bestellungen", "Shopping"}},
	{Key: "rechnungen", Path: []string{"Bestellungen und Belege", "Rechnungen"}, Usual: []string{"Rechnungen", "Invoices"}},
	{Key: "dev", Path: []string{"Meldungen"}, Usual: []string{"Alerts"}},
	{Key: "server", Path: []string{"Meldungen"}},
	{Key: "spamWerbung", Path: []string{"Spam"}, NotJunk: []string{"Spam-Verdacht"}},
}

// folderList: "path" or "path=\Mark"
func folderList(delimiter string, paths ...string) []FolderInfo {
	list := []FolderInfo{{Path: "INBOX", Delimiter: delimiter}}
	for _, p := range paths {
		p, mark, _ := strings.Cut(p, "=")
		list = append(list, FolderInfo{Path: p, Delimiter: delimiter, SpecialUse: mark})
	}
	return list
}

func TestSuggest(t *testing.T) {
	for _, c := range []struct {
		name, delimiter string
		folders         []string
		conf            *jsonx.Object
		want            string
	}{
		{"an empty account", "/", nil, nil, ""},
		{"by name, whatever the case", "/", []string{"NEWSLETTER", "Familie"}, nil, "lesen=NEWSLETTER"},
		{"below other folders and a namespace", ".", []string{"INBOX.Firma", "INBOX.Firma.Invoices"}, nil, "rechnungen=INBOX.Firma.Invoices"},
		{"the folder of the rules is there: that one", "/", []string{"Lesen", "Newsletter"}, nil, ""},
		{"two fit: nobody can tell", "/", []string{"Firma/Rechnungen", "Privat/Rechnungen"}, nil, ""},
		{"all keys of a target", "/", []string{"Alerts"}, nil, "dev=Alerts server=Alerts"},
		{"the new one below moves along", "/", []string{"Shopping"}, nil, "bestellungen=Shopping rechnungen=Shopping/Rechnungen (new)"},
		{"the provider's own spam", "/", []string{`Spam=\Junk`}, nil, "spamWerbung=Spam-Verdacht (new)"},
		{"never sent, drafts, trash, spam and archive", "/", []string{`Alerts=\Sent`, `Newsletter=\Trash`, "Papierkorb/Rechnungen", "Archiv/Shopping", `Weg=\Junk`, "Weg/Bestellungen"}, nil, ""},
		{"what is chosen stays", "/", []string{"Newsletter", "Post"}, jsonx.NewObject().Set("lesen", "Post"), ""},
	} {
		var got []string
		for _, x := range Suggest(folderList(c.delimiter, c.folders...), suggestTargets, Conf{FolderPaths: c.conf}) {
			s := x.Key + "=" + x.Path
			if x.New {
				s += " (new)"
			}
			got = append(got, s)
		}
		slices.Sort(got)
		if g := strings.Join(got, " "); g != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.name, g, c.want)
		}
	}
}

func TestChoosable(t *testing.T) {
	var got []string
	for _, f := range Choosable(append(folderList("/", "Familie", `Gesendet=\Sent`, "Entwürfe", "Papierkorb/Alt", `Spam=\Junk`, "Archiv/2025", "Firma/Rechnungen"),
		FolderInfo{Path: "Firma", Delimiter: "/", NoMails: true})) {
		got = append(got, f.Path)
	}
	if want := []string{"Familie", "Archiv/2025", "Firma/Rechnungen"}; !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
}

// Many servers keep a deleted folder in the list as long as there are others below it.
func TestDeletedButListed(t *testing.T) {
	list := append(folderList("/", "Einkauf/Alt"), FolderInfo{Path: "Einkauf", Delimiter: "/", NoMails: true})
	target := rules.Folders{{Key: "bestellungen", Path: []string{"Bestellungen"}}}
	r, err := ResolveFolders(list, target, Conf{FolderPaths: jsonx.NewObject().Set("bestellungen", "Einkauf")})
	if err != nil || r.Gone["bestellungen"] != "Einkauf" || len(r.Resolved) != 0 {
		t.Errorf("%+v %v", r, err)
	}

	// By the name in the rules: missing, at its old place, and no second folder of that name
	list[len(list)-1].Path = "BESTELLUNGEN"
	if r, err = ResolveFolders(list, target, Conf{}); err != nil || r.Missing["bestellungen"] != "BESTELLUNGEN" || len(r.Resolved) != 0 {
		t.Errorf("by name: %+v %v", r, err)
	}
	if path, there := Default(list, target[0]); path != "BESTELLUNGEN" || there {
		t.Errorf("Default: %s %v", path, there)
	}
	if path, neu, err := NewFolder(list, "Bestellungen"); path != "BESTELLUNGEN" || !neu || err != nil {
		t.Errorf("NewFolder: %s %v %v", path, neu, err)
	}
	var none *NoFolderError
	if _, err := FindFolder(list, "Bestellungen"); !errors.As(err, &none) {
		t.Errorf("FindFolder: %v", err)
	}
	list = append(list, FolderInfo{Path: "INBOX/Bestellungen", Delimiter: "/"})
	if r, err = ResolveFolders(list, target, Conf{}); err != nil || r.Resolved["bestellungen"] != "INBOX/Bestellungen" {
		t.Errorf("another one is there: %+v %v", r, err)
	}
	// The provider's own spam folder is never made anew
	list = append(folderList("/", "Spam/Alt"), FolderInfo{Path: "Spam", Delimiter: "/", SpecialUse: `\Junk`, NoMails: true})
	if path, _ := Default(list, suggestTargets[5]); path != "Spam-Verdacht" {
		t.Errorf("spam: %s", path)
	}
}

// deletedTarget: a mailbox whose target folder is deleted but still listed, spelled in its own way, with a mail for it before and
// after one for another folder.
func deletedTarget(t *testing.T, o imaptest.Options) *undoServer {
	t.Helper()
	o.Deleted = "7 Bestellungen und Belege"
	s := &undoServer{imaptest.Start(t, o), t, t.TempDir()}
	s.Create(t, o.Deleted+"/Alt")
	s.Create(t, "5 Lesen")
	for i, m := range [][2]string{{"shop@a.example", "Bestellung"}, {"x@y.example", "Newsletter Mai"}, {"shop@a.example", "Versand"}} {
		s.Add(t, "INBOX", fmt.Sprintf("Message-ID: <%d@test.example>\r\nFrom: %s\r\nSubject: %s\r\n\r\nHallo\r\n", i, m[0], m[1]))
	}
	return s
}

// A target found only by the name in the rules is created again, at the place the folders below it are, and all mails move.
func TestSortIntoDeletedButListed(t *testing.T) {
	s := deletedTarget(t, imaptest.Options{})
	rs := compile(t, planRules)
	p := goPlan(t, s.Server, rs, 100)
	r, err := Apply(t.Context(), p, goConnect(t, s.Server), s.state, NewRunID())
	if err != nil || r.Moved != 3 || !slices.Equal(p.ToCreate, []string{"7 Bestellungen und Belege"}) || !slices.Equal(r.CreatedFolders, p.ToCreate) {
		t.Fatalf("%+v %v, to create %q", r, err, p.ToCreate)
	}
	if got := s.counts("INBOX", "7 Bestellungen und Belege", "5 Lesen"); !slices.Equal(got, []int{0, 2, 1}) {
		t.Errorf("INBOX, Bestellungen, Lesen: %v", got)
	}
	if p = goPlan(t, s.Server, rs, 100); len(p.ToCreate) != 0 {
		t.Errorf("still missing: %q", p.ToCreate)
	}
}

// A server that does not create the folder again, or only claims that it is there: the other mails move, and the error names it.
func TestServerRefusesFolder(t *testing.T) {
	for _, no := range []*imap.Error{
		{Type: imap.StatusResponseTypeNo, Code: imap.ResponseCodeNoPerm, Text: "Permission denied"},
		{Type: imap.StatusResponseTypeNo, Code: imap.ResponseCodeAlreadyExists, Text: "Mailbox already exists"},
	} {
		s := deletedTarget(t, imaptest.Options{OnCreate: func(string) error { return no }})
		r, err := Apply(t.Context(), goPlan(t, s.Server, compile(t, planRules), 100), goConnect(t, s.Server), s.state, NewRunID())
		var refused *RefusedFolderError
		if !errors.As(err, &refused) || !slices.Equal(refused.Paths, []string{"7 Bestellungen und Belege"}) || refused.Reason != no.Text {
			t.Errorf("%s: %v", no.Text, err)
		}
		if got := s.counts("INBOX", "5 Lesen"); !slices.Equal(got, []int{2, 1}) || r.Moved != 1 || len(r.CreatedFolders) != 0 {
			t.Errorf("%s: INBOX, Lesen: %v, %+v", no.Text, got, r)
		}
	}
}

func TestNewFolder(t *testing.T) {
	list := folderList(".", "INBOX.Firma", `INBOX.Gesendet=\Sent`)
	for _, c := range []struct{ name, want string }{
		{"Belege", "INBOX.Belege true"},
		{" Firma / Belege 2026 ", "INBOX.Firma.Belege 2026 true"},
		{"firma", "INBOX.Firma false"}, // there already
		{"Spam-Verdacht", "INBOX.Spam-Verdacht true"},
		{"", "Bitte einen Namen"},
		{"Firma //", "Bitte einen Namen"},
		{"a.b", "trennt"},
		{"a:b", "Diese Zeichen"},
		{"Gesendet", "eigene Aufgabe"},
		{"Papierkorb / Belege", "selbst füllt oder leert"},
	} {
		path, neu, err := NewFolder(list, c.name)
		got := fmt.Sprint(path, " ", neu)
		if err != nil {
			got = err.Error()
			var named *ErrFolderName
			if !errors.As(err, &named) {
				t.Errorf("%q: %T", c.name, err)
			}
		}
		if got != c.want && (err == nil || !strings.Contains(got, c.want)) {
			t.Errorf("%q: %s, want %s", c.name, got, c.want)
		}
	}
}

// A chosen folder that is gone holds up only its own mails: they stay, the others move, and nothing is created in its place.
func TestPlanGoneFolder(t *testing.T) {
	c := &fakeClient{boxes: map[string]*box{"INBOX": {uidValidity: "7", msgs: []fakeMail{
		{uid: 1, from: "shop@a.de", subject: "Bestellung"}, {uid: 2, from: "x@y", subject: "Newsletter Mai"},
	}}}}
	rs := compile(t, planRules)
	conf := Conf{FolderPaths: jsonx.NewObject().Set("bestellungen", "Einkauf")}
	p, err := PlanAccount(t.Context(), PlanOptions{Account: "k", Conf: conf, Limit: 100, Client: c, Rules: rs})
	if err != nil {
		t.Fatal(err)
	}
	if items(p) != `[2,"news","5 Lesen"]` || len(p.Gone) != 1 || p.Gone[0].Folder != "Einkauf" || p.Gone[0].RuleID != "shop" ||
		!slices.Equal(p.GoneFolders, []string{"Einkauf"}) || len(p.ToCreate) != 0 || p.Moved != 1 {
		t.Errorf("gone: %s %+v", jsonString(p), p)
	}
	conf.NewFolders = []string{"Einkauf"}
	if p, err = PlanAccount(t.Context(), PlanOptions{Account: "k", Conf: conf, Limit: 100, Client: c, Rules: rs}); err != nil ||
		!slices.Equal(p.ToCreate, []string{"Einkauf"}) || len(p.Gone) != 0 || p.Moved != 2 {
		t.Errorf("new: %+v %v", p, err)
	}
}

func TestLayoutOf(t *testing.T) {
	for _, c := range []struct {
		delimiter string
		folders   []string
		want      Layout
		levels    string // of INBOX<delimiter>Kunden
	}{
		{".", []string{"INBOX.Kunden", "INBOX.Sent"}, Layout{".", true}, "Kunden"},
		{".", []string{"INBOX.Kunden", "Sent"}, Layout{".", false}, "INBOX|Kunden"},
		{"/", []string{"INBOX/Kunden", "Sent"}, Layout{"/", false}, "INBOX|Kunden"},
		{"/", nil, Layout{"/", false}, "INBOX|Kunden"},
	} {
		l := LayoutOf(folderList(c.delimiter, c.folders...))
		if got := strings.Join(l.Levels("INBOX"+c.delimiter+"Kunden"), "|"); l != c.want || got != c.levels {
			t.Errorf("%s %v: %+v %q", c.delimiter, c.folders, l, got)
		}
	}
}

func TestLoggedFolders(t *testing.T) {
	dir := t.TempDir()
	if got, err := LoggedFolders(dir, "a"); len(got) != 0 || err != nil {
		t.Errorf("no log: %v %v", got, err)
	}
	log := `{"account":"a","source":"INBOX","dest":"INBOX.Dev","undone":true}
{"account":"b","source":"INBOX","dest":"INBOX.Other a"}
{"account":"a","source":"INBOX.Dev","dest":"INBOX.Lesen"}
{"account":"a","sour
`
	if err := os.WriteFile(filepath.Join(dir, movesFile), []byte(log), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := LoggedFolders(dir, "a"); strings.Join(got, "|") != "INBOX|INBOX.Dev|INBOX.Lesen" || err != nil {
		t.Errorf("%v %v", got, err)
	}
}
