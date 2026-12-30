package backup

import (
	"context"
	"fmt"
	"path"
	"path/filepath"
	"slices"

	"mail-tools/internal/lang"
	"mail-tools/internal/mailparse"

	"github.com/emersion/go-imap/v2"
)

// MailboxStats: Zahlen eines IMAP-Ordners in einem Lauf. Found are the mails the run looked at (sync.go).
type MailboxStats struct {
	Found      int `json:"found"`
	Saved      int `json:"saved"`
	New        int `json:"-"` // of the saved ones: the backup did not have them before
	Duplicates int `json:"duplicates"`
}

// Events: Rueckmeldungen eines Laufs (jedes Feld darf nil sein).
type Events struct {
	Log      func(string)
	Progress func(index, total int, logMsg string)
	Stats    func(mailbox string, st MailboxStats)
	Phase    func(string) // Job.Phase
}

func (e Events) phase(p string) {
	if e.Phase != nil {
		e.Phase(p)
	}
}

func (e Events) progress(index, total int, logMsg string) {
	if e.Progress != nil {
		e.Progress(index, total, logMsg)
	}
}

func (e Events) log(s string) {
	if e.Log != nil {
		e.Log(s)
	}
}

// FetchOptions fuer FetchAndBackup.
type FetchOptions struct {
	Connect func(ctx context.Context) (Client, error)
	Looks             // which mails are looked at
	Output  string    // Kontoordner
	Index   *Index    // nil: Pruefung nur ueber den Ordnernamen (alter Weg)
	States  *StateLog // records the files of new mails (nil: not)
	// OnFolders gets the folders of the server before the first mail is fetched (nil: nobody asks for them)
	OnFolders func([]*imap.ListData)
	Events    Events
	Images    ImageFetcher // nil: no image is loaded from the internet
	Spam      SpamCheck    // SaveOptions.Spam

	look   *look            // notes where the mails lie, and lets the backup follow at the end (nil: it does not follow)
	saving func(key string) // SaveOptions.saving
}

// FetchResult: Zahlen je Ordner (Reihenfolge des ersten Auftretens).
type FetchResult struct {
	Mailboxes   []string
	Stats       map[string]*MailboxStats
	Loaded      int // mails loaded whole. Of the others the header lines said that they are saved
	Followed    FollowCount // mails that lie elsewhere on the server than in the backup
	FollowError string      // the backup did not follow, so the next run has to look at these mails again
	Aborted     bool
	Marks       map[string]SyncMark // up to where every folder was looked through, once the run got to its end
}

// FetchAndBackup looks at the mails of the server (Looks) and saves each the backup does not have yet. Of a mail that is saved already only the header lines
// are read, unless its content matters. Ein abgebrochener ctx beendet den Lauf (Result.Aborted). Der Fehler ist der des Abrufs (Verbindung, Suche).
func FetchAndBackup(ctx context.Context, o FetchOptions) (*FetchResult, error) {
	r := &FetchResult{Stats: map[string]*MailboxStats{}}
	o.Events.log("Connecting to IMAP and searching messages...")
	client, err := o.Connect(ctx)
	if err != nil {
		return r, err
	}
	defer client.Logout()
	list, err := client.Mailboxes(ctx)
	if err == nil && o.OnFolders != nil {
		o.OnFolders(list)
	}
	f := &fetching{FetchOptions: o, client: client, r: r, side: sideOf(list), marks: map[string]SyncMark{}}
	if err == nil {
		for _, mb := range mailboxOrder(list) {
			if mb.skip {
				continue
			}
			if err = f.folder(ctx, mb); err != nil {
				break
			}
		}
	}
	if ctx.Err() != nil {
		o.Events.log("=== ABORTED ===")
		r.Aborted = true
		return r, nil
	}
	if err != nil {
		return r, err
	}
	o.Events.log("=== FINISHED FETCHING ===")
	if f.total > 0 {
		o.Events.log(lang.T("%d Mails angesehen, davon %d geladen", f.total, r.Loaded))
	}
	if f.duplicates > 0 {
		o.Events.log(lang.T("%d bereits gesichert (in anderem Ordner)", f.duplicates))
	}
	if o.look != nil {
		o.follow(ctx, client, r)
		if ctx.Err() != nil {
			r.Aborted = true
			return r, nil
		}
		for mailbox, uids := range o.look.unfinished() {
			again(f.marks, mailbox, uids...)
		}
	}
	r.Marks = f.marks
	return r, nil
}

// fetching: a run at work.
type fetching struct {
	FetchOptions
	client Client
	r      *FetchResult
	side   folderSide
	marks  map[string]SyncMark

	total, processed, duplicates int
}

func (f *fetching) stats(mb string) *MailboxStats {
	st, ok := f.r.Stats[mb]
	if !ok {
		st = &MailboxStats{}
		f.r.Stats[mb] = st
		f.r.Mailboxes = append(f.r.Mailboxes, mb)
	}
	return st
}

func (f *fetching) emit(mb string) {
	if f.Events.Stats != nil {
		f.Events.Stats(mb, *f.r.Stats[mb])
	}
}

func (f *fetching) progress(mb string) {
	if f.Events.Progress != nil {
		f.Events.Progress(f.processed, f.total, fmt.Sprintf("Processing %d/%d | %s", f.processed, f.total, mb))
	}
}

// folder looks at the mails of one folder.
func (f *fetching) folder(ctx context.Context, mb mailboxInfo) error {
	validity, next, err := f.client.Open(ctx, mb.path)
	if err != nil {
		return err
	}
	look := f.at(mb.path, validity, next)
	heads, err := f.client.Heads(ctx, mb.path, look.query())
	if err != nil {
		return err
	}
	st := f.stats(mb.path)
	st.Found += len(heads)
	f.total += len(heads)
	f.emit(mb.path)
	if len(heads) > 0 {
		f.Events.log(fmt.Sprintf("Found %d messages in %s.", len(heads), mb.path))
	}
	f.marks[mb.path] = look.marked(validity, heads)
	if f.look != nil {
		for _, h := range heads {
			f.look.there[h.Key] = true
		}
	}

	var load []Head
	for _, h := range heads {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		savedAt, saved := f.savedAlready(mb, h, look.fresh(h))
		if !saved {
			load = append(load, h)
			continue
		}
		if f.look != nil && (look.fresh(h) || !f.inTrash(mb)) { // whether it is the mail itself that lies in the trash was not asked
			f.look.note(h.Key, sighting{mailbox: mb.path, savedAt: savedAt, uid: imap.UID(h.UID), fresh: look.fresh(h)})
		}
		f.count(mb.path, statusAt(savedAt, FolderPath(f.side.layout, mb.path)))
	}
	f.emit(mb.path)
	f.progress(mb.path)
	return f.load(ctx, mb, look, load)
}

// savedAlready: the header lines are enough to tell that the backup has this mail, and where.
func (f *fetching) savedAlready(mb mailboxInfo, h Head, fresh bool) (string, bool) {
	if f.Index == nil || h.Key == "" {
		return "", false
	}
	if fresh && f.inTrash(mb) { // the mail itself, or an old version of its draft? (look.saw)
		return "", false
	}
	return f.Index.savedByKey(h.Key, f.side)
}

func (f *fetching) inTrash(mb mailboxInfo) bool {
	return isTrash(FolderPath(f.side.layout, mb.path), f.side.trash)
}

func statusAt(savedAt, folder string) SaveStatus {
	if samePath(path.Dir(savedAt), filepath.ToSlash(folder)) {
		return Exists
	}
	return Duplicate
}

func (f *fetching) count(mb string, res SaveStatus) {
	f.processed++
	if res == NotSaved {
		return
	}
	st := f.stats(mb)
	st.Saved++
	switch res {
	case Saved:
		st.New++
	case Duplicate:
		st.Duplicates++
		f.duplicates++
	}
}

// load loads these mails whole and saves those the backup does not have.
func (f *fetching) load(ctx context.Context, mb mailboxInfo, look folderLook, heads []Head) error {
	saveOpt := SaveOptions{Index: f.Index, States: f.States, Log: f.Events.Log, Images: f.Images, Spam: f.Spam, saving: f.saving}
	for part := range slices.Chunk(heads, fetchBatch) {
		byUID := map[uint32]Head{}
		var uids []uint32
		for _, h := range part {
			byUID[h.UID] = h
			uids = append(uids, h.UID)
		}
		failed := func(h Head) { // it is looked at again
			again(f.marks, mb.path, h.UID)
			if f.look != nil && h.Key != "" {
				f.look.unclear[h.Key] = true
			}
		}
		err := f.client.Load(ctx, mb.path, uids, func(uid uint32, src []byte) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			h, ok := byUID[uid]
			if !ok {
				return nil
			}
			delete(byUID, uid)
			f.r.Loaded++
			mail, err := mailparse.Parse(src, mailparse.Options{})
			if err != nil {
				f.Events.log("ERROR PARSING EMAIL")
				failed(h)
				f.count(mb.path, NotSaved)
				return nil
			}
			m := f.side.message(mb, uid, src)
			m.Mail = mail
			res := SaveIfNotExist(ctx, m, f.Output, saveOpt)
			if f.look != nil {
				f.look.saw(m, res, look.fresh(h))
			}
			if res == NotSaved {
				failed(h)
			}
			f.count(mb.path, res)
			f.emit(mb.path)
			f.progress(mb.path)
			return nil
		})
		if err != nil {
			return err
		}
		if len(byUID) == 0 {
			continue
		}
		// Not delivered: gone in the meantime, or still there?
		var left []uint32
		for uid := range byUID {
			left = append(left, uid)
		}
		still, err := f.client.Heads(ctx, mb.path, HeadQuery{Open: left})
		if err != nil {
			return err
		}
		for _, h := range still {
			failed(h)
			f.count(mb.path, NotSaved)
		}
		gone := len(left) - len(still)
		f.stats(mb.path).Found -= gone
		f.total -= gone
		f.emit(mb.path)
	}
	return nil
}

// follow moves the mails in the backup that lie elsewhere on the server. Whatever goes wrong here, the mails are saved: it does not spoil the run.
func (o FetchOptions) follow(ctx context.Context, client Client, r *FetchResult) {
	var err error
	r.Followed, err = o.look.follow(ctx, client)
	if err != nil && ctx.Err() == nil {
		r.FollowError = err.Error()
		o.Events.log(lang.T("Das Backup ist dem Postfach nicht ganz gefolgt: ") + err.Error())
	}
	if n := r.Followed.Moved; n > 0 {
		o.Events.log(lang.T("Auf dem Server woanders, deshalb auch im Backup verschoben: %d.", n))
	}
	if n := r.Followed.Open; n > 0 {
		o.Events.log(mailsLie(n) + lang.T(" im Backup noch im alten Ordner: Verschieben ging nicht, zum Beispiel weil eine Datei geöffnet ist. Mail-Tools holt es nach."))
	}
	if n := r.Followed.Cold; n > 0 {
		o.Events.log(mailsLie(n) + lang.T(" nur in der zweiten Kopie, dort weiter im früheren Ordner."))
	}
}
