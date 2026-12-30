package backup

import (
	"context"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"

	"github.com/emersion/go-imap/v2"

	"mail-tools/internal/imapx/imaptest"
	"mail-tools/internal/mailparse"
)

// Several versions of a mail under one Message-ID: the draft, the draft changed, the mail that was sent (drafts.go).

const (
	draftDate = "Tue, 5 May 2020 10:00:00 +0200"
	sentDate  = "Tue, 5 May 2020 10:20:00 +0200"
)

func ofDraft(date, text string) string {
	return "Message-ID: <Ton@beispiel.de>\r\nFrom: info@beispiel.de\r\nTo: x@example.org\r\nSubject: Bestellung Ton\r\nDate: " + date + "\r\n\r\n" + text + "\r\n"
}

// newDraftEnv: an account with the folders in this order; "*" marks the one for drafts, "#" the trash.
func newDraftEnv(t *testing.T, folders ...string) *restoreEnv {
	e := &restoreEnv{T: t, srv: imaptest.Start(t, imaptest.Options{}), dir: t.TempDir()}
	e.srv.Dated = true
	for _, f := range folders {
		if name, marked := strings.CutPrefix(f, "*"); marked {
			e.srv.CreateMarked(t, name, imap.MailboxAttrDrafts)
		} else if name, marked := strings.CutPrefix(f, "#"); marked {
			e.srv.CreateMarked(t, name, imap.MailboxAttrTrash)
		} else {
			e.srv.Create(t, f)
		}
	}
	return e
}

// texts: the last line of every saved mail, by its folder on the server
func (e *restoreEnv) texts(folder string) string {
	e.Helper()
	var out []string
	for _, f := range emlUnter(e, filepath.Join(e.dir, restoreAccount, folder)) {
		s := strings.TrimSpace(string(must(os.ReadFile(f))))
		out = append(out, s[strings.LastIndex(s, "\n")+1:])
	}
	return strings.Join(out, ",")
}

// inIndex: the folder the index names for the mail, read anew
func (e *restoreEnv) inIndex() string {
	e.Helper()
	x := NewIndex(IndexFileFor(e.dir, restoreAccount), filepath.Join(e.dir, restoreAccount))
	must(x.Load())
	en, _ := x.Get("ton@beispiel.de")
	return path.Dir(en.Path)
}

func (e *restoreEnv) counts(r Run, found, saved, duplicates, deleted int) {
	e.Helper()
	n := 0
	if r.Clear != nil {
		n = r.Clear.N
	}
	if r.Found != found || r.Saved != saved || r.Duplicates != duplicates || n != deleted {
		e.Errorf("found %d, saved %d, duplicates %d, deleted %d; want %d, %d, %d, %d", r.Found, r.Saved, r.Duplicates, n, found, saved, duplicates, deleted)
	}
}

func TestSentMailBesideItsDraft(t *testing.T) {
	for _, drafts := range []string{"Entwürfe", "*Brouillons"} { // by its name, by the mark of the server
		e := newDraftEnv(t, drafts, "Gesendet")
		drafts = strings.TrimPrefix(drafts, "*")
		e.srv.Add(t, drafts, ofDraft(draftDate, "Entwurf"))
		e.counts(e.again(), 1, 1, 0, 0)
		before := tree(t, filepath.Join(e.dir, restoreAccount, drafts))

		e.srv.Add(t, "Gesendet", ofDraft(sentDate, "Gesendet"))
		e.counts(e.again(), 2, 2, 0, 0)
		eq(t, e.texts("Gesendet"), "Gesendet")
		eq(t, e.inIndex(), "Gesendet")
		sameTree(t, "the draft", tree(t, filepath.Join(e.dir, restoreAccount, drafts)), before)

		// from now on the mail counts, as any other
		e.srv.Create(t, "Archiv")
		e.srv.Add(t, "Archiv", ofDraft(sentDate, "Gesendet"))
		e.counts(e.again(), 3, 3, 2, 0)
		eq(t, len(emlUnter(t, e.dir)), 2)
	}
}

func TestDeletionOnlyOnceTheSentMailIsSaved(t *testing.T) {
	e := newDraftEnv(t, "Entwürfe", "Gesendet")
	e.srv.Add(t, "Entwürfe", ofDraft(draftDate, "Entwurf"))
	e.backup("")
	e.srv.Add(t, "Gesendet", ofDraft(sentDate, "Gesendet"))
	// it cannot be saved: a file is where its folder would be
	block := filepath.Join(e.dir, restoreAccount, "Gesendet")
	write(t, block, "")
	e.counts(e.backup("2021-01-01"), 2, 1, 0, 1)
	eq(t, e.srv.Count(t, "Gesendet"), 1)
	eq(t, e.srv.Count(t, "Entwürfe"), 0)
	if err := os.Remove(block); err != nil {
		t.Fatal(err)
	}
	e.counts(e.backup("2021-01-01"), 1, 1, 0, 1)
	eq(t, e.srv.Count(t, "Gesendet"), 0)
	eq(t, e.texts("Gesendet"), "Gesendet")
	eq(t, e.texts("Entwürfe"), "Entwurf")
}

func TestChangedDraft(t *testing.T) {
	e := newDraftEnv(t, "Entwürfe", "Gesendet")
	e.srv.Add(t, "Entwürfe", ofDraft(draftDate, "eins"))
	e.backup("")
	e.srv.Add(t, "Entwürfe", ofDraft(draftDate, "zwei")) // the same name for its folder
	e.srv.Add(t, "Entwürfe", ofDraft(sentDate, "zwei"))  // nothing new but the date
	e.counts(e.again(), 3, 3, 0, 0)
	eq(t, e.texts("Entwürfe"), "eins,zwei")
	// both are still there, and no run adds another
	lines := string(must(os.ReadFile(IndexFileFor(e.dir, restoreAccount))))
	e.counts(e.again(), 3, 3, 0, 0)
	eq(t, e.texts("Entwürfe"), "eins,zwei")
	eq(t, string(must(os.ReadFile(IndexFileFor(e.dir, restoreAccount)))), lines)

	e.srv.Add(t, "Gesendet", ofDraft(sentDate, "zwei")) // the text of the draft, but another mail
	e.backup("")
	eq(t, e.texts("Gesendet"), "zwei")
	eq(t, e.inIndex(), "Gesendet")
}

// Gmail shows the draft in „Alle Nachrichten“ as well, and a deleted draft lies in the trash. Neither is the mail that is sent.
func TestDraftSeenElsewhere(t *testing.T) {
	e := newDraftEnv(t, "*Entwürfe", "Papierkorb", "Alle Nachrichten", "Gesendet")
	e.srv.Add(t, "Entwürfe", ofDraft(draftDate, "Entwurf"))
	e.srv.Add(t, "Alle Nachrichten", ofDraft(draftDate, "Entwurf"))
	e.srv.Add(t, "Papierkorb", ofDraft(draftDate, "Entwurf"))
	e.backup("") // whichever folder comes first
	eq(t, len(emlUnter(t, e.dir)), 1)

	e = newDraftEnv(t, "*Entwürfe", "Papierkorb", "Gesendet")
	e.srv.Add(t, "Entwürfe", ofDraft(draftDate, "Entwurf"))
	e.backup("")
	e.srv.Add(t, "Papierkorb", ofDraft(sentDate, "verworfen"))
	e.counts(e.again(), 2, 2, 0, 0)
	e.counts(e.again(), 2, 2, 0, 0)
	eq(t, e.texts("Papierkorb"), "verworfen")
	eq(t, e.inIndex(), "Entwürfe")
	e.srv.Add(t, "Gesendet", ofDraft(sentDate, "Gesendet"))
	e.backup("")
	eq(t, e.texts("Gesendet"), "Gesendet")
	eq(t, e.inIndex(), "Gesendet")
}

// The first backup reads the trash before the sent mails, and an old version of the draft lies there under the same Message-ID.
func TestSentMailBesideAVersionInTheTrash(t *testing.T) {
	for _, trash := range []string{"Deleted Items", "#Corbeille"} { // by its name, by the mark of the server
		e := newDraftEnv(t, trash, "Gesendet")
		trash = strings.TrimPrefix(trash, "#")
		e.srv.Add(t, trash, ofDraft(draftDate, "verworfen"))
		e.srv.Add(t, "Gesendet", ofDraft(sentDate, "Gesendet"))
		e.counts(e.again(), 2, 2, 0, 0)
		eq(t, e.texts(trash), "verworfen")
		eq(t, e.texts("Gesendet"), "Gesendet")
		eq(t, e.inIndex(), "Gesendet")
		// from now on the mail counts, also for the version in the trash
		e.counts(e.again(), 2, 2, 1, 0)
		eq(t, len(emlUnter(t, e.dir)), 2)
	}
}

func TestDeletionOnlyOnceTheMailIsSavedBesideTheTrash(t *testing.T) {
	e := newDraftEnv(t, "Deleted Items", "Gesendet")
	e.srv.Add(t, "Deleted Items", ofDraft(draftDate, "verworfen"))
	e.srv.Add(t, "Gesendet", ofDraft(sentDate, "Gesendet"))
	// it cannot be saved: a file is where its folder would be
	block := filepath.Join(e.dir, restoreAccount, "Gesendet")
	write(t, block, "")
	e.counts(e.backup("2021-01-01"), 2, 1, 0, 1)
	eq(t, e.srv.Count(t, "Deleted Items"), 0)
	eq(t, e.srv.Count(t, "Gesendet"), 1)
	if err := os.Remove(block); err != nil {
		t.Fatal(err)
	}
	e.counts(e.backup("2021-01-01"), 1, 1, 0, 1)
	eq(t, e.srv.Count(t, "Gesendet"), 0)
	eq(t, e.texts("Gesendet"), "Gesendet")
	eq(t, e.texts("Deleted Items"), "verworfen")
}

// The first backup reads the trash before the drafts, and an old version of the draft lies there under the same Message-ID.
func TestDraftBesideAVersionInTheTrash(t *testing.T) {
	for _, folders := range [][]string{{"Deleted Items", "Drafts"}, {"#Corbeille", "*Brouillons"}} { // by name, by mark
		e := newDraftEnv(t, append(folders, "Gesendet")...)
		trash, drafts := strings.TrimPrefix(folders[0], "#"), strings.TrimPrefix(folders[1], "*")
		e.srv.Add(t, trash, ofDraft(draftDate, "verworfen"))
		e.srv.Add(t, drafts, ofDraft(sentDate, "Entwurf"))
		for range 2 { // no further run adds another
			e.counts(e.again(), 2, 2, 0, 0)
			eq(t, e.texts(trash), "verworfen")
			eq(t, e.texts(drafts), "Entwurf")
			eq(t, e.inIndex(), drafts)
		}
		e.srv.Add(t, "Gesendet", ofDraft(sentDate, "Gesendet"))
		e.counts(e.again(), 3, 3, 0, 0)
		eq(t, e.texts("Gesendet"), "Gesendet")
		eq(t, e.inIndex(), "Gesendet")
		eq(t, len(emlUnter(t, e.dir)), 3)
	}
}

func TestDeletionOnlyOnceTheDraftIsSavedBesideTheTrash(t *testing.T) {
	e := newDraftEnv(t, "Deleted Items", "Drafts")
	e.srv.Add(t, "Deleted Items", ofDraft(draftDate, "verworfen"))
	e.srv.Add(t, "Drafts", ofDraft(sentDate, "Entwurf"))
	// it cannot be saved: a file is where its folder would be
	block := filepath.Join(e.dir, restoreAccount, "Drafts")
	write(t, block, "")
	e.counts(e.backup("2021-01-01"), 2, 1, 0, 1)
	eq(t, e.srv.Count(t, "Deleted Items"), 0)
	eq(t, e.srv.Count(t, "Drafts"), 1)
	if err := os.Remove(block); err != nil {
		t.Fatal(err)
	}
	e.counts(e.backup("2021-01-01"), 1, 1, 0, 1)
	eq(t, e.srv.Count(t, "Drafts"), 0)
	eq(t, e.texts("Drafts"), "Entwurf")
	eq(t, e.texts("Deleted Items"), "verworfen")
}

// The draft as it lies in the trash already, only its date is new; the mail sent from it is another one.
func TestSameDraftInTheTrash(t *testing.T) {
	e := newDraftEnv(t, "Deleted Items", "Drafts", "Gesendet")
	e.srv.Add(t, "Deleted Items", ofDraft(draftDate, "Entwurf"))
	e.srv.Add(t, "Drafts", ofDraft(sentDate, "Entwurf"))
	for range 2 {
		e.counts(e.again(), 2, 2, 1, 0)
		eq(t, len(emlUnter(t, e.dir)), 1)
	}
	e.srv.Add(t, "Gesendet", ofDraft(sentDate, "Gesendet"))
	e.backup("")
	eq(t, e.texts("Gesendet"), "Gesendet")
	eq(t, e.inIndex(), "Gesendet")
}

// The draft lies in the backup, but its line in the index is lost: it is not saved again and still comes before the trash.
func TestDraftFoundBesideTheTrash(t *testing.T) {
	e := newDraftEnv(t, "Deleted Items", "Drafts")
	e.srv.Add(t, "Deleted Items", ofDraft(draftDate, "verworfen"))
	e.backup("")
	index := IndexFileFor(e.dir, restoreAccount)
	before := read(t, index)
	e.srv.Add(t, "Drafts", ofDraft(sentDate, "Entwurf"))
	e.backup("")
	write(t, index, before)
	eq(t, e.inIndex(), "Deleted Items")
	e.counts(e.again(), 2, 2, 0, 0)
	eq(t, len(emlUnter(t, e.dir)), 2)
	eq(t, e.inIndex(), "Drafts")
}

func TestMailMovedOutOfTheTrash(t *testing.T) {
	e := newDraftEnv(t, "Deleted Items", "Kunden")
	e.srv.Add(t, "Deleted Items", ofDraft(sentDate, "Hallo"))
	e.backup("")
	c := e.client()
	defer c.Logout()
	must(c.DeleteByUID(context.Background(), "Deleted Items", []uint32{1}))
	e.srv.Add(t, "Kunden", ofDraft(sentDate, "Hallo"))
	for range 2 {
		e.counts(e.again(), 1, 1, 1, 0)
		eq(t, len(emlUnter(t, e.dir)), 1)
	}
}

func TestIndexBuiltAnewNamesTheSentMail(t *testing.T) {
	e := newDraftEnv(t, "Entwürfe", "Papierkorb", "Zuletzt")
	e.srv.Add(t, "Entwürfe", ofDraft(draftDate, "Entwurf"))
	e.backup("")
	e.srv.Add(t, "Papierkorb", ofDraft(draftDate, "verworfen"))
	e.srv.Add(t, "Zuletzt", ofDraft(sentDate, "Gesendet"))
	e.backup("")
	eq(t, len(emlUnter(t, e.dir)), 3)
	for range 5 { // eight goroutines read the files, in any order
		os.Remove(IndexFileFor(e.dir, restoreAccount))
		open(t, IndexFileFor(e.dir, restoreAccount), filepath.Join(e.dir, restoreAccount))
		eq(t, e.inIndex(), "Zuletzt")
	}
	e.counts(e.again(), 3, 3, 2, 0)
	eq(t, len(emlUnter(t, e.dir)), 3)
}

// The draft left on the server does not stand for the sent mail that is gone there.
func TestSentMailMissingBesideItsDraft(t *testing.T) {
	e := newDraftEnv(t, "Entwürfe", "Gesendet")
	e.srv.Add(t, "Entwürfe", ofDraft(draftDate, "Entwurf"))
	e.backup("")
	e.srv.Add(t, "Gesendet", ofDraft(sentDate, "Gesendet"))
	e.backup("")
	eq(t, gaps(e.checkAccount("")), "")
	c := e.client()
	defer c.Logout()
	must(c.DeleteByUID(context.Background(), "Gesendet", []uint32{1}))
	eq(t, len(e.checkAccount("").Folders), 1)
	eq(t, e.checkAccount("").Folders[0].Folder, "Gesendet")
}

func TestFollowLeavesTheDraft(t *testing.T) {
	e := newDraftEnv(t, "Entwürfe")
	e.srv.Add(t, "Entwürfe", ofDraft(draftDate, "Entwurf"))
	e.state = t.TempDir()
	e.backup("") // it notes the place in the log
	serverLog{t, e.state, restoreAccount}.moved(run1, "INBOX", "Kunden", "ton@beispiel.de")
	if r, err := (Follow{DataDir: e.dir, StateDir: e.state, Account: restoreAccount}).Run(); r.FollowCount != (FollowCount{}) || err != nil {
		t.Error(r, err)
	}
	eq(t, e.texts("Entwürfe"), "Entwurf")
}

// A mail program may put every older version of a draft into the trash, all under the Message-ID of the draft.
func TestVersionsInTheTrash(t *testing.T) {
	for _, folders := range [][]string{{"Deleted Items", "Drafts"}, {"#Corbeille", "*Brouillons"}} { // by name, by mark
		e := newDraftEnv(t, append(folders, "Gesendet")...)
		trash, drafts := strings.TrimPrefix(folders[0], "#"), strings.TrimPrefix(folders[1], "*")
		e.srv.Add(t, trash, ofDraft(draftDate, "eins"))
		e.srv.Add(t, trash, ofDraft(draftDate, "zwei")) // the same name for its folder
		e.counts(e.again(), 2, 2, 0, 0)
		eq(t, e.texts(trash), "eins,zwei")

		// no further run adds another, also where only the date is new
		e.srv.Add(t, trash, ofDraft(sentDate, "zwei"))
		e.srv.Add(t, trash, ofDraft(sentDate, "eins"))
		lines := read(t, IndexFileFor(e.dir, restoreAccount))
		for range 2 {
			e.counts(e.again(), 4, 4, 0, 0)
			eq(t, e.texts(trash), "eins,zwei")
			eq(t, read(t, IndexFileFor(e.dir, restoreAccount)), lines)
		}

		e.srv.Add(t, drafts, ofDraft(sentDate, "Entwurf"))
		e.backup("")
		eq(t, e.texts(drafts), "Entwurf")
		eq(t, e.inIndex(), drafts)
		e.srv.Add(t, "Gesendet", ofDraft(sentDate, "Gesendet"))
		for range 2 {
			e.backup("")
			eq(t, e.texts("Gesendet"), "Gesendet")
			eq(t, e.inIndex(), "Gesendet")
			eq(t, len(emlUnter(t, e.dir)), 4)
		}
	}
}

func TestDeletionOnlyOnceEachVersionInTheTrashIsSaved(t *testing.T) {
	e := newDraftEnv(t, "Deleted Items", "Deleted Items/Alt")
	e.srv.Add(t, "Deleted Items", ofDraft(draftDate, "eins"))
	e.srv.Add(t, "Deleted Items", ofDraft(draftDate, "zwei"))
	e.srv.Add(t, "Deleted Items/Alt", ofDraft(sentDate, "drei"))
	// the third cannot be saved: a file is where its folder would be
	block := filepath.Join(e.dir, restoreAccount, "Deleted Items", "Alt")
	write(t, block, "")
	e.counts(e.backup("2021-01-01"), 3, 2, 0, 2)
	eq(t, e.srv.Count(t, "Deleted Items"), 0)
	eq(t, e.srv.Count(t, "Deleted Items/Alt"), 1)
	eq(t, e.texts("Deleted Items"), "eins,zwei")
	if err := os.Remove(block); err != nil {
		t.Fatal(err)
	}
	e.counts(e.backup("2021-01-01"), 1, 1, 0, 1)
	eq(t, e.srv.Count(t, "Deleted Items/Alt"), 0)
	eq(t, e.texts("Deleted Items/Alt"), "drei")
}

// A version the backup has is recognised in another folder and under another date, although the index names a different one.
func TestVersionFoundInAnotherFolder(t *testing.T) {
	e := newDraftEnv(t, "Deleted Items", "Drafts", "Kunden")
	e.srv.Add(t, "Drafts", ofDraft(draftDate, "eins"))
	e.backup("")
	e.srv.Add(t, "Drafts", ofDraft(draftDate, "zwei"))
	e.backup("")
	e.srv.Add(t, "Deleted Items", ofDraft(sentDate, "eins")) // thrown away
	for range 2 {
		e.counts(e.again(), 3, 3, 1, 0)
		eq(t, len(emlUnter(t, e.dir)), 2)
		eq(t, e.inIndex(), "Drafts")
	}

	// two in the trash, and the one the index does not name is moved out of it
	e = newDraftEnv(t, "Deleted Items", "Kunden")
	e.srv.Add(t, "Deleted Items", ofDraft(draftDate, "eins"))
	e.srv.Add(t, "Deleted Items", ofDraft(sentDate, "zwei"))
	e.backup("")
	c := e.client()
	defer c.Logout()
	must(c.DeleteByUID(context.Background(), "Deleted Items", []uint32{2}))
	e.srv.Add(t, "Kunden", ofDraft(sentDate, "zwei"))
	for range 2 {
		e.counts(e.again(), 2, 2, 1, 0)
		eq(t, len(emlUnter(t, e.dir)), 2)
	}
}

// The line of the draft in the index is lost, and the draft has a new date: it still comes before the trash.
func TestDraftWithANewDateFoundBesideTheTrash(t *testing.T) {
	e := newDraftEnv(t, "Deleted Items", "Drafts")
	e.srv.Add(t, "Deleted Items", ofDraft(draftDate, "verworfen"))
	e.backup("")
	index := IndexFileFor(e.dir, restoreAccount)
	before := read(t, index)
	e.srv.Add(t, "Drafts", ofDraft(draftDate, "Entwurf"))
	e.backup("")
	write(t, index, before)
	c := e.client()
	defer c.Logout()
	must(c.DeleteByUID(context.Background(), "Drafts", []uint32{1}))
	e.srv.Add(t, "Drafts", ofDraft(sentDate, "Entwurf"))
	e.counts(e.again(), 2, 2, 0, 0)
	eq(t, len(emlUnter(t, e.dir)), 2)
	eq(t, e.inIndex(), "Drafts")
}

// Old mail folders have no tag in their name.
func TestVersionInAnOldFolder(t *testing.T) {
	e := newDraftEnv(t, "Deleted Items")
	e.srv.Add(t, "Deleted Items", ofDraft(draftDate, "eins"))
	e.srv.Add(t, "Deleted Items", ofDraft(sentDate, "zwei"))
	e.backup("")
	tag, n := " "+ShortTag("ton@beispiel.de"), 0
	for _, f := range emlUnter(t, e.dir) {
		if folder := filepath.Dir(f); strings.Contains(read(t, f), "zwei") {
			if err := os.Rename(folder, strings.TrimSuffix(folder, tag)); err != nil {
				t.Fatal(err)
			}
			n++
		}
	}
	eq(t, n, 1)
	e.srv.Add(t, "Deleted Items", ofDraft("Tue, 5 May 2020 11:00:00 +0200", "zwei"))
	e.counts(e.again(), 3, 3, 0, 0)
	eq(t, len(emlUnter(t, e.dir)), 2)
}

func TestTagOf(t *testing.T) {
	for name, want := range map[string]string{
		"2020-05-05_10-00-00 infoATbeispiel+de Bestellung_Ton 0a1b2c3d":           "0a1b2c3d",
		"2020-05-05_10-00-00 infoATbeispiel+de Bestellung_Ton 0a1b2c3d 2":         "0a1b2c3d",
		"2020-05-05_10-00-00 _SPAM_  infoATbeispiel+de Bestellung_Ton 0a1b2c3d 2": "0a1b2c3d",
		"NO_VALID_DATE NO-FROM ___ 0a1b2c3d":                                      "0a1b2c3d",
		"2020-05-05_10-00-00 infoATbeispiel+de deadbeef":                          "", // the subject
		"2020-05-05_10-00-00 infoATbeispiel+de Bestellung_Ton 2":                  "",
		"Deleted Items":    "no mail",
		"2020 Kunden A B":  "no mail",
		"2020-05-05_Messe": "no mail",
	} {
		tag, mail := tagOf(name)
		if !mail {
			tag = "no mail"
		}
		if tag != want {
			t.Errorf("%s: %q, want %q", name, tag, want)
		}
	}
}

// saveVersion backs up a version of an old mail, as a run does.
func (e *upkeepEnv) saveVersion(mailbox, text string) string {
	e.t.Helper()
	return e.saveSource(mailbox, ofDraft(draftDate, text))
}

func (e *upkeepEnv) saveSource(mailbox, source string) string {
	e.t.Helper()
	src := []byte(source)
	mail, err := mailparse.Parse(src, mailparse.Options{})
	if err != nil {
		e.t.Fatal(err)
	}
	m := &Message{Source: src, Mail: mail, Mailbox: Mailbox{Path: mailbox}, UID: 1}
	x := open(e.t, IndexFileFor(e.data, "a"), e.root)
	if err := x.AdoptCold(must(loadCold(e.data, "a"))); err != nil {
		e.t.Fatal(err)
	}
	x.ReadCold = e.coldReader("a")
	l := &StateLog{File: StatesFileFor(e.data, "a")}
	defer l.Close()
	if s := SaveIfNotExist(context.Background(), m, e.root, SaveOptions{Index: x, States: l}); s == NotSaved {
		e.t.Fatal("not saved")
	}
	return m.SavedAt
}

func TestVersionsInTheSecondCopy(t *testing.T) {
	e := newUpkeep(t)
	draft := e.saveVersion("Entwürfe", "eins")
	if err := e.SetCopyDir(e.dir); err != nil {
		t.Fatal(err)
	}
	e.Idle()
	e.keep(3)
	if e.isHere(draft) {
		t.Fatal("the old draft is still here")
	}
	eq(t, e.saveVersion("Entwürfe", "eins"), draft) // recognised although it is only in the copy
	changed := e.saveVersion("Entwürfe", "zwei")
	if changed == draft {
		t.Fatal("the changed draft takes the path of the one in the copy")
	}
	sent := e.saveVersion("Gesendet", "drei")
	e.runNow(true)
	for p, text := range map[string]string{draft: "eins", changed: "zwei", sent: "drei"} {
		if e.isHere(p) || !strings.Contains(read(t, e.eml(filepath.Join(e.dir, "a"), p)), text) {
			t.Errorf("%s is not in the copy only", p)
		}
	}
	// the index built anew from the copy names the sent mail
	os.Remove(IndexFileFor(e.data, "a"))
	eq(t, e.saveVersion("Archiv", "drei"), sent)
}

// Versions in the trash that are only in the second copy: some servers write the source anew at every fetch.
func TestVersionsOfTheTrashInTheSecondCopy(t *testing.T) {
	e := newUpkeep(t)
	one, two := e.saveVersion("Papierkorb", "eins"), e.saveVersion("Papierkorb", "zwei")
	if err := e.SetCopyDir(e.dir); err != nil {
		t.Fatal(err)
	}
	e.Idle()
	e.keep(3)
	if one == two || e.isHere(one) || e.isHere(two) {
		t.Fatalf("not two versions in the copy only: %s, %s", one, two)
	}
	for text, p := range map[string]string{"eins": one, "zwei": two} {
		eq(t, e.saveVersion("Papierkorb", text), p)
		eq(t, e.saveSource("Papierkorb", "X-Server: 2\r\n"+ofDraft(draftDate, text)), p)
		eq(t, e.saveSource("Papierkorb", ofDraft(sentDate, text)), p)
	}
	eq(t, len(emlUnter(t, filepath.Join(e.dir, "a"))), 2)

	// out of reach: rather saved once more than taken for saved, and then recognised
	if err := os.Rename(e.dir, e.dir+"-weg"); err != nil {
		t.Fatal(err)
	}
	e.fresh()
	again := e.saveSource("Papierkorb", ofDraft(sentDate, "zwei"))
	if again == two || !e.isHere(again) {
		t.Errorf("taken for saved: %s", again)
	}
	eq(t, e.saveSource("Papierkorb", ofDraft(sentDate, "zwei")), again)
}

// The file check never takes the draft for the sent mail that is lost, nor the other way round.
func TestCheckTellsVersionsApart(t *testing.T) {
	e := newUpkeep(t)
	draft, sent := e.saveVersion("Entwürfe", "eins"), e.saveVersion("Gesendet", "zwei")
	if st := e.runNow(true); len(st.Check.Findings) != 0 {
		t.Fatalf("%+v", st.Check.Findings)
	}
	for _, p := range []string{sent, draft} {
		aside := filepath.Join(e.home, "weg")
		folder := filepath.Join(e.root, filepath.FromSlash(p))
		if err := os.Rename(folder, aside); err != nil {
			t.Fatal(err)
		}
		if f := one(t, e.runNow(true)); f.Path != p || f.Kind != KindMissing {
			t.Errorf("%+v", f)
		}
		if err := os.Rename(aside, folder); err != nil {
			t.Fatal(err)
		}
		e.runNow(true)
	}
}
