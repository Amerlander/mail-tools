package sorter

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"mail-tools/internal/imapx"
	"mail-tools/internal/mailparse"
	"mail-tools/internal/rules"
)

// IMAP ist der Client des Sortierers auf einer echten Verbindung, portiert aus packages/sorter/src/imap.js
// (imapflow). Umschlag und Kopfzeilen werden so gelesen wie dort, damit die Regeln dieselben Texte sehen.
type IMAP struct {
	*imapx.Conn
	// OnRead hears how far ReadMessages is (nil: nobody listens); a large folder takes minutes.
	OnRead func(done, total int)
}

var _ Client = (*IMAP)(nil)

// Connect verbindet und meldet an (Zeitlimits wie imapflow, wenn o keine setzt).
func Connect(ctx context.Context, cred imapx.Credentials, o imapx.Options) (*IMAP, error) {
	c, err := imapx.Dial(ctx, cred, o)
	if err != nil {
		return nil, err
	}
	return &IMAP{Conn: c}, nil
}

// Kopfzeilen, die ReadMessages zusaetzlich zum Umschlag holt (fuer Regeln mit "header"; dieselben wie
// sorterHeaderNames in internal/mailparse/callers.go fuer das Backup). datingFields are for Mail.Ahead and Mail.Back only.
var headerFields = append([]string{"list-id", "list-unsubscribe", "precedence", "message-id", "x-original-to", "delivered-to", "reply-to", "x-spamd-result"}, datingFields...)

var datingFields = []string{"date", "received"}

// moveBatch: so viele UIDs je MOVE (sehr lange UID-Listen lehnt der Server ab).
const moveBatch = 200

// specialUse: Attribute, die imapflow als specialUse meldet.
var specialUse = []imap.MailboxAttr{imap.MailboxAttrAll, imap.MailboxAttrArchive, imap.MailboxAttrDrafts,
	imap.MailboxAttrFlagged, imap.MailboxAttrJunk, imap.MailboxAttrSent, imap.MailboxAttrTrash}

func (c *IMAP) ListFolders(ctx context.Context) ([]FolderInfo, error) {
	list, err := c.List(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]FolderInfo, 0, len(list))
	for _, l := range list {
		f := FolderInfo{Path: l.Mailbox}
		if l.Delim != 0 {
			f.Delimiter = string(l.Delim)
		}
		f.SpecialUse = specialUseOf(l.Attrs)
		f.NoMails = slices.Contains(l.Attrs, imap.MailboxAttrNoSelect) || slices.Contains(l.Attrs, imap.MailboxAttrNonExistent)
		out = append(out, f)
	}
	if err := c.markJunk(ctx, out); err != nil {
		return nil, err
	}
	return out, nil
}

func specialUseOf(attrs []imap.MailboxAttr) string {
	for _, a := range attrs {
		if slices.Contains(specialUse, a) {
			return string(a)
		}
	}
	return ""
}

// markJunk asks for the provider's own spam folder where the plain list does not name it: servers need to say that only on request
// (RFC 6154). The other folders with a purpose of their own come with the answer. A server that does not understand the question
// changes nothing.
func (c *IMAP) markJunk(ctx context.Context, list []FolderInfo) error {
	junk := string(imap.MailboxAttrJunk)
	if slices.ContainsFunc(list, func(f FolderInfo) bool { return f.SpecialUse == junk }) {
		return nil
	}
	err := c.Do(ctx, true, func(cl *imapclient.Client) error {
		if !cl.Caps().Has(imap.CapSpecialUse) {
			return nil
		}
		marked, err := cl.List("", "*", &imap.ListOptions{ReturnSpecialUse: true}).Collect()
		if err != nil {
			return err
		}
		for _, l := range marked {
			if i := slices.IndexFunc(list, func(f FolderInfo) bool { return f.Path == l.Mailbox }); i >= 0 && list[i].SpecialUse == "" {
				list[i].SpecialUse = specialUseOf(l.Attrs)
			}
		}
		return nil
	})
	if c.Err() != nil || ctx.Err() != nil {
		return err
	}
	return nil
}

func (c *IMAP) UIDValidity(ctx context.Context, mailbox string) (string, error) {
	v, err := c.Select(ctx, mailbox, true)
	if err != nil {
		return "", err
	}
	return strconv.FormatUint(uint64(v), 10), nil
}

// addressText wie addressText(env.from) mit den Adressen, wie imapflow sie aus dem Umschlag bildet
// (parseEnvelope: Name dekodiert und ohne umschliessende Anfuehrungszeichen, Gruppen ohne Adresse).
func addressText(list []imap.Address) string {
	var parts []string
	for _, a := range list {
		name := processName(mailparse.DecodeUTF8([]byte(a.Name)))
		address := ""
		if a.Host == "" {
			if name == "" && a.Mailbox != "" {
				name = processName(mailparse.DecodeWords(mailparse.DecodeUTF8([]byte(a.Mailbox))))
			}
		} else {
			address = mailparse.DecodeUTF8([]byte(a.Mailbox + "@" + a.Host))
		}
		if name == "" && address == "" {
			continue
		}
		parts = append(parts, name+" <"+address+">")
	}
	return strings.Join(parts, ", ")
}

// processName wie tools.processName in imapflow: umschliessende Anfuehrungszeichen weg.
func processName(s string) string {
	if len(s) > 2 && s[0] == '"' && s[len(s)-1] == '"' {
		return s[1 : len(s)-1]
	}
	return s
}

var reFold = regexp.MustCompile(`\r?\n[ \t]+`)
var reLine = regexp.MustCompile(`\r?\n`)

// parseHeaders wie in imap.js: entfaltet, Schluessel klein, Wert ohne Leerraum aussen, spaetere gewinnen.
func parseHeaders(b []byte) map[string]string {
	h := map[string]string{}
	text := reFold.ReplaceAllString(mailparse.DecodeUTF8(b), " ")
	for _, line := range reLine.Split(text, -1) {
		if i := strings.IndexByte(line, ':'); i > 0 {
			h[strings.ToLower(line[:i])] = strings.TrimFunc(line[i+1:], isJSSpace)
		}
	}
	return h
}

func isJSSpace(r rune) bool {
	switch r {
	case ' ', '\t', '\n', '\v', '\f', '\r', 0xA0, 0x1680, 0x2028, 0x2029, 0x202F, 0x205F, 0x3000, 0xFEFF:
		return true
	}
	return r >= 0x2000 && r <= 0x200A
}

func uidSetOf(uids []uint32) imap.UIDSet {
	var s imap.UIDSet
	for _, u := range uids {
		s.AddNum(imap.UID(u))
	}
	return s
}

// uidRange: Bereich statt langer UID-Liste (sonst scheitert der IMAP-Befehl bei grossen Postfaechern).
func uidRange(uids []uint32) imap.UIDSet {
	lo, hi := slices.Min(uids), slices.Max(uids)
	return imap.UIDSet{{Start: imap.UID(lo), Stop: imap.UID(hi)}}
}

// ReadMessages liest Umschlagdaten (kein Text) aller Mails eines Ordners ab einem Datum, wie readMessages.
func (c *IMAP) ReadMessages(ctx context.Context, mailbox, since string) ([]Mail, error) {
	if _, err := c.Select(ctx, mailbox, true); err != nil {
		return nil, err
	}
	criteria := &imap.SearchCriteria{}
	if since != "" {
		t, err := time.Parse("2006-01-02", since)
		if err != nil {
			return nil, err
		}
		criteria.Since = t
	}
	var uids []uint32
	err := c.Do(ctx, true, func(cl *imapclient.Client) error {
		data, err := cl.UIDSearch(criteria, nil).Wait()
		if err != nil {
			return err
		}
		for _, u := range data.AllUIDs() {
			uids = append(uids, uint32(u))
		}
		return nil
	})
	if err != nil {
		return []Mail{}, err
	}
	return c.readUIDs(ctx, uids)
}

// CountMails: how many mails the folder holds.
func (c *IMAP) CountMails(ctx context.Context, mailbox string) (n int, err error) {
	err = c.Do(ctx, true, func(cl *imapclient.Client) error {
		st, err := cl.Status(mailbox, &imap.StatusOptions{NumMessages: true}).Wait()
		if err == nil && st.NumMessages != nil {
			n = int(*st.NumMessages)
		}
		return err
	})
	return n, err
}

// State of a folder that is there, for MarkRule and MarkDefault.
func (c *IMAP) State(ctx context.Context, mailbox string) (s State, err error) {
	err = c.Do(ctx, true, func(cl *imapclient.Client) error {
		st, err := cl.Status(mailbox, &imap.StatusOptions{NumMessages: true, UIDNext: true, UIDValidity: true}).Wait()
		if err != nil {
			return err
		}
		s = State{UIDValidity: strconv.FormatUint(uint64(st.UIDValidity), 10), Next: uint32(st.UIDNext), Exists: true}
		if st.NumMessages != nil {
			s.Mails = int(*st.NumMessages)
		}
		return nil
	})
	return s, err
}

// IDsBefore: the Message-IDs of the mails in the folder that ReadMessages leaves out with this date.
func (c *IMAP) IDsBefore(ctx context.Context, mailbox, date string) ([]string, error) {
	t, err := time.Parse("2006-01-02", date)
	if err != nil {
		return nil, err
	}
	if _, err := c.Select(ctx, mailbox, true); err != nil {
		return nil, err
	}
	old := map[uint32]bool{}
	var uids []uint32
	err = c.Do(ctx, true, func(cl *imapclient.Client) error {
		data, err := cl.UIDSearch(&imap.SearchCriteria{Before: t}, nil).Wait()
		if err != nil {
			return err
		}
		for _, u := range data.AllUIDs() {
			uids, old[uint32(u)] = append(uids, uint32(u)), true
		}
		return nil
	})
	if err != nil || len(uids) == 0 {
		return nil, err
	}
	var ids []string
	section := &imap.FetchItemBodySection{Specifier: imap.PartSpecifierHeader, HeaderFields: []string{"message-id"}, Peek: true}
	err = c.FetchEach(ctx, uidRange(uids), &imap.FetchOptions{UID: true, BodySection: []*imap.FetchItemBodySection{section}}, func(m *imapclient.FetchMessageBuffer) {
		if !old[uint32(m.UID)] || len(m.BodySection) == 0 {
			return
		}
		if id := parseHeaders(m.BodySection[0].Bytes)["message-id"]; id != "" {
			ids = append(ids, idKey(id))
		}
	})
	return ids, err
}

// ReadUIDs is ReadMessages for these mails. Those that are gone are left out.
func (c *IMAP) ReadUIDs(ctx context.Context, mailbox string, uids []uint32) ([]Mail, error) {
	if _, err := c.Select(ctx, mailbox, true); err != nil {
		return nil, err
	}
	return c.readUIDs(ctx, uids)
}

// ReadFlags: the flags of all mails in the folder, by UID.
func (c *IMAP) ReadFlags(ctx context.Context, mailbox string) (map[uint32][]string, error) {
	out := map[uint32][]string{}
	if _, err := c.Select(ctx, mailbox, true); err != nil {
		return nil, err
	}
	if c.NumMessages() == 0 {
		return out, nil // "1:*" names no mail then, and some servers refuse it
	}
	all := imap.UIDSet{}
	all.AddRange(1, 0)
	err := c.FetchEach(ctx, all, &imap.FetchOptions{UID: true, Flags: true}, func(m *imapclient.FetchMessageBuffer) {
		var flags []string
		for _, f := range m.Flags {
			flags = append(flags, string(f))
		}
		out[uint32(m.UID)] = flags
	})
	return out, err
}

func (c *IMAP) readUIDs(ctx context.Context, uids []uint32) ([]Mail, error) {
	if len(uids) == 0 {
		return []Mail{}, nil
	}
	wanted := map[uint32]bool{}
	for _, u := range uids {
		wanted[u] = true
	}
	out := []Mail{}
	section := &imap.FetchItemBodySection{Specifier: imap.PartSpecifierHeader, HeaderFields: headerFields, Peek: true}
	err := c.Do(ctx, true, func(cl *imapclient.Client) error {
		cmd := cl.Fetch(uidRange(uids), &imap.FetchOptions{UID: true, Envelope: true, Flags: true, InternalDate: true, BodySection: []*imap.FetchItemBodySection{section}})
		for {
			msg := cmd.Next()
			if msg == nil {
				break
			}
			buf, err := msg.Collect()
			if err != nil {
				cmd.Close()
				return err
			}
			if !wanted[uint32(buf.UID)] {
				continue
			}
			out = append(out, mailOf(buf))
			if c.OnRead != nil && (len(out)%100 == 0 || len(out) == len(uids)) {
				c.OnRead(len(out), len(uids))
			}
		}
		return cmd.Close()
	})
	return out, err
}

func mailOf(buf *imapclient.FetchMessageBuffer) Mail {
	var raw []byte
	if len(buf.BodySection) > 0 {
		raw = buf.BodySection[0].Bytes
	}
	headers := parseHeaders(raw)
	for _, name := range datingFields {
		delete(headers, name) // no rule finds them in the backup
	}
	env := buf.Envelope
	if env == nil {
		env = &imap.Envelope{}
	}
	m := Mail{UID: uint32(buf.UID), Headers: headers, Arrived: buf.InternalDate}
	m.Ahead, m.Back = mailparse.Dating(raw)
	// env.messageId ?? headers['message-id']: imapflow liefert die Message-ID roh (mit <>); go-imap entfernt die
	// Klammern, deshalb zuerst die rohe Kopfzeile.
	if id, ok := headers["message-id"]; ok && id != "" {
		m.MessageID = &id
	} else if env.MessageID != "" {
		id := "<" + env.MessageID + ">"
		m.MessageID = &id
	}
	m.From = addressText(env.From)
	// To, Cc und der urspruengliche Empfaenger (Catch-All-Zustellung)
	m.To = strings.Join([]string{addressText(env.To), addressText(env.Cc), headers["x-original-to"], headers["delivered-to"]}, ", ")
	m.Subject = mailparse.DecodeUTF8([]byte(env.Subject))
	if !env.Date.IsZero() {
		d := env.Date
		m.Date = &d
	}
	for _, f := range buf.Flags {
		m.Flags = append(m.Flags, string(f))
	}
	return m
}

// FetchBodies wie fetchBodyTexts: je Paket ein UID FETCH BODY.PEEK[]<0.size> (die Mails bleiben
// ungelesen), Text wie bodyTextFromSource. Scheitert ein Paket oder eine Mail, wird sie gezaehlt und
// uebersprungen; ist die Verbindung weg (Zeitlimit, Abbruch), endet der Abruf mit dem Fehler.
func (c *IMAP) FetchBodies(ctx context.Context, mailbox string, uids []uint32, size, batchSize int, onBody func(uint32, mailparse.Body, []byte), onProgress func(int, int)) (int, error) {
	errs := 0
	if len(uids) == 0 {
		return 0, nil
	}
	if _, err := c.Select(ctx, mailbox, true); err != nil {
		return 0, err
	}
	section := &imap.FetchItemBodySection{Peek: true, Partial: &imap.SectionPartial{Offset: 0, Size: int64(size)}}
	for i := 0; i < len(uids); i += batchSize {
		if err := ctx.Err(); err != nil {
			return errs, err
		}
		batch := uids[i:min(i+batchSize, len(uids))]
		wanted := map[uint32]bool{}
		for _, u := range batch {
			wanted[u] = true
		}
		type quelle struct {
			uid uint32
			src []byte
		}
		var sources []quelle
		err := c.Do(ctx, true, func(cl *imapclient.Client) error {
			cmd := cl.Fetch(uidSetOf(batch), &imap.FetchOptions{UID: true, BodySection: []*imap.FetchItemBodySection{section}})
			for {
				msg := cmd.Next()
				if msg == nil {
					break
				}
				buf, err := msg.Collect()
				if err != nil {
					cmd.Close()
					return err
				}
				if wanted[uint32(buf.UID)] && len(buf.BodySection) > 0 {
					sources = append(sources, quelle{uint32(buf.UID), buf.BodySection[0].Bytes})
				}
			}
			return cmd.Close()
		})
		if err != nil {
			if c.Err() != nil {
				return errs, err
			}
			errs += len(batch) - len(sources) // Paket (Rest) ueberspringen
		}
		for _, q := range sources {
			body, err := mailparse.ReadBody(q.src[:min(len(q.src), size)], rules.BodyMaxChars, len(q.src) >= size)
			if err != nil {
				errs++
				continue
			}
			head := q.src
			if end := mailparse.HeadEnd(head); end >= 0 {
				head = head[:end]
			}
			onBody(q.uid, body, head)
		}
		if onProgress != nil {
			onProgress(min(i+batchSize, len(uids)), len(uids))
		}
	}
	return errs, nil
}

// headBatch: so many headers per FETCH.
const headBatch = 100

// FetchHeads: UID FETCH BODY.PEEK[HEADER], in batches. A mail that has gone meanwhile is left out.
func (c *IMAP) FetchHeads(ctx context.Context, mailbox string, uids []uint32, onHead func(uint32, []byte)) error {
	if len(uids) == 0 {
		return nil
	}
	if _, err := c.Select(ctx, mailbox, true); err != nil {
		return err
	}
	section := &imap.FetchItemBodySection{Specifier: imap.PartSpecifierHeader, Peek: true}
	for i := 0; i < len(uids); i += headBatch {
		if err := ctx.Err(); err != nil {
			return err
		}
		batch := uids[i:min(i+headBatch, len(uids))]
		heads := map[uint32][]byte{}
		err := c.Do(ctx, true, func(cl *imapclient.Client) error {
			cmd := cl.Fetch(uidSetOf(batch), &imap.FetchOptions{UID: true, BodySection: []*imap.FetchItemBodySection{section}})
			for {
				msg := cmd.Next()
				if msg == nil {
					break
				}
				buf, err := msg.Collect()
				if err != nil {
					cmd.Close()
					return err
				}
				if len(buf.BodySection) > 0 {
					heads[uint32(buf.UID)] = buf.BodySection[0].Bytes
				}
			}
			return cmd.Close()
		})
		if err != nil {
			return err
		}
		for _, uid := range batch {
			if h, ok := heads[uid]; ok {
				onHead(uid, h)
			}
		}
	}
	return nil
}

// FetchWhole: UID FETCH BODY.PEEK[], in packages of at most wholeBatch mails and wholeBatchMax bytes. The sizes are asked for first.
func (c *IMAP) FetchWhole(ctx context.Context, mailbox string, uids []uint32, maxSize int64, onMails func([][]byte) bool) error {
	if len(uids) == 0 {
		return nil
	}
	if _, err := c.Select(ctx, mailbox, true); err != nil {
		return err
	}
	sizes := map[uint32]int64{}
	err := c.FetchEach(ctx, uidSetOf(uids), &imap.FetchOptions{UID: true, RFC822Size: true}, func(m *imapclient.FetchMessageBuffer) {
		sizes[uint32(m.UID)] = m.RFC822Size
	})
	if err != nil {
		return err
	}
	uids = slices.DeleteFunc(slices.Clone(uids), func(u uint32) bool { return sizes[u] <= 0 || sizes[u] > maxSize })
	section := &imap.FetchItemBodySection{Peek: true}
	for len(uids) > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, bytes := 0, int64(0)
		for n < min(len(uids), wholeBatch) && (n == 0 || bytes+sizes[uids[n]] <= wholeBatchMax) {
			bytes += sizes[uids[n]]
			n++
		}
		batch := uids[:n]
		uids = uids[n:]
		raw := map[uint32][]byte{}
		err := c.FetchEach(ctx, uidSetOf(batch), &imap.FetchOptions{UID: true, BodySection: []*imap.FetchItemBodySection{section}}, func(m *imapclient.FetchMessageBuffer) {
			if len(m.BodySection) > 0 {
				raw[uint32(m.UID)] = m.BodySection[0].Bytes
			}
		})
		if err != nil && (c.Err() != nil || ctx.Err() != nil) {
			return err // else the server cannot give one of them; the others count
		}
		var mails [][]byte
		for _, u := range batch {
			if b, ok := raw[u]; ok {
				mails = append(mails, b)
			}
		}
		if len(mails) > 0 && !onMails(mails) {
			return nil
		}
	}
	return nil
}

// Present: UIDValidity und die noch vorhandenen, nicht markierten Mails (UID SEARCH UID lo:hi UNFLAGGED).
func (c *IMAP) Present(ctx context.Context, mailbox string, uids []uint32) (string, map[uint32]bool, error) {
	v, err := c.Select(ctx, mailbox, c.May(imapx.Move) != nil)
	if err != nil {
		return "", nil, err
	}
	present := map[uint32]bool{}
	err = c.Do(ctx, true, func(cl *imapclient.Client) error {
		data, err := cl.UIDSearch(&imap.SearchCriteria{UID: []imap.UIDSet{uidRange(uids)}, NotFlag: []imap.Flag{imap.FlagFlagged}}, nil).Wait()
		if err != nil {
			return err
		}
		for _, u := range data.AllUIDs() {
			present[uint32(u)] = true
		}
		return nil
	})
	return strconv.FormatUint(uint64(v), 10), present, err
}

var reExists = regexp.MustCompile(`(?i)exist|already`)

// CreateFolder legt einen Ordner samt fehlender Oberordner an und abonniert ihn (damit Mailbird ihn zeigt). If the server does not
// create it, the error is a RefusedFolderError.
func (c *IMAP) CreateFolder(ctx context.Context, path, delimiter string) error {
	if err := c.May(imapx.Add); err != nil {
		return err
	}
	parts := strings.Split(path, delimiter)
	for i := 1; i <= len(parts); i++ {
		p := strings.Join(parts[:i], delimiter)
		err := c.Do(ctx, false, func(cl *imapclient.Client) error { return cl.Create(p, nil).Wait() })
		if err != nil {
			ie, ok := err.(*imap.Error)
			if !ok || c.Err() != nil {
				return err
			}
			refused := &RefusedFolderError{Paths: []string{path}, Reason: ie.Text}
			if !reExists.MatchString(string(ie.Code) + " " + ie.Text) {
				return refused
			}
			// Some servers say so of a deleted folder too, as long as they list it: then it does not open
			if i == len(parts) {
				if _, err := c.Select(ctx, p, true); errors.As(err, &ie) {
					return refused
				} else if err != nil {
					return err
				}
			}
		}
		if err := c.Do(ctx, false, func(cl *imapclient.Client) error { return cl.Subscribe(p).Wait() }); err != nil && c.Err() != nil {
			return err // Abonnieren ist optional, nur eine abgebrochene Verbindung zaehlt
		}
	}
	return nil
}

// toMove opens the folder to change something in it, if the connection may do that.
func (c *IMAP) toMove(ctx context.Context, mailbox string) error {
	if err := c.May(imapx.Move); err != nil {
		return err
	}
	_, err := c.Select(ctx, mailbox, false)
	return err
}

// Move verschiebt UIDs (hoechstens moveBatch je Befehl). Ein Abbruch von ctx wirkt erst danach.
func (c *IMAP) Move(ctx context.Context, mailbox string, uids []uint32, dest string) error {
	if err := c.toMove(ctx, mailbox); err != nil {
		return err
	}
	for i := 0; i < len(uids); i += moveBatch {
		batch := uids[i:min(i+moveBatch, len(uids))]
		err := c.Do(ctx, false, func(cl *imapclient.Client) error {
			_, err := cl.Move(uidSetOf(batch), dest).Wait()
			return err
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// MarkRead marks these mails as read; marked are those that were not.
func (c *IMAP) MarkRead(ctx context.Context, mailbox string, uids []uint32) (marked []uint32, err error) {
	if err := c.toMove(ctx, mailbox); err != nil {
		return nil, err
	}
	for batch := range slices.Chunk(uids, moveBatch) {
		var unread []uint32
		err := c.Do(ctx, false, func(cl *imapclient.Client) error {
			data, err := cl.UIDSearch(&imap.SearchCriteria{UID: []imap.UIDSet{uidSetOf(batch)}, NotFlag: []imap.Flag{imap.FlagSeen}}, nil).Wait()
			if err != nil {
				return err
			}
			for _, u := range data.AllUIDs() {
				unread = append(unread, uint32(u))
			}
			return nil
		})
		if err == nil && len(unread) > 0 {
			err = c.setRead(ctx, unread, imap.StoreFlagsAdd)
		}
		if err != nil {
			return marked, err
		}
		marked = append(marked, unread...)
	}
	return marked, nil
}

// MarkUnread takes back that these mails are read.
func (c *IMAP) MarkUnread(ctx context.Context, mailbox string, uids []uint32) error {
	if err := c.toMove(ctx, mailbox); err != nil {
		return err
	}
	for batch := range slices.Chunk(uids, moveBatch) {
		if err := c.setRead(ctx, batch, imap.StoreFlagsDel); err != nil {
			return err
		}
	}
	return nil
}

func (c *IMAP) setRead(ctx context.Context, uids []uint32, op imap.StoreFlagsOp) error {
	return c.Do(ctx, false, func(cl *imapclient.Client) error {
		return cl.Store(uidSetOf(uids), &imap.StoreFlags{Op: op, Silent: true, Flags: []imap.Flag{imap.FlagSeen}}, nil).Close()
	})
}

// searchedIDs: up to so many Message-IDs are searched for one by one. For more, one read of the whole folder is cheaper: a
// server goes through the folder for every search.
const searchedIDs = 10

// FindIDs finds many Message-IDs at once.
func (c *IMAP) FindIDs(ctx context.Context, mailbox string, messageIDs []string) (map[string][]uint32, error) {
	// Not read-only where moving is possible: the mails found are usually moved next, and that would select the folder again
	if _, err := c.Select(ctx, mailbox, c.May(imapx.Move) != nil); err != nil {
		return nil, err
	}
	out := map[string][]uint32{}
	if len(messageIDs) <= searchedIDs {
		for _, id := range messageIDs {
			err := c.Do(ctx, true, func(cl *imapclient.Client) error {
				uids, err := searchID(cl, id)
				for _, u := range uids {
					out[id] = append(out[id], uint32(u))
				}
				return err
			})
			if err != nil {
				return nil, err
			}
			slices.Sort(out[id])
		}
		return out, nil
	}
	if c.NumMessages() == 0 {
		return out, nil // "1:*" names no mail then, and some servers refuse it
	}
	byKey := map[string][]uint32{}
	section := &imap.FetchItemBodySection{Specifier: imap.PartSpecifierHeader, HeaderFields: []string{"message-id"}, Peek: true}
	all := imap.UIDSet{}
	all.AddRange(1, 0)
	err := c.FetchEach(ctx, all, &imap.FetchOptions{UID: true, BodySection: []*imap.FetchItemBodySection{section}}, func(m *imapclient.FetchMessageBuffer) {
		if len(m.BodySection) == 0 {
			return
		}
		if id := parseHeaders(m.BodySection[0].Bytes)["message-id"]; id != "" {
			byKey[idKey(id)] = append(byKey[idKey(id)], uint32(m.UID))
		}
	})
	if err != nil {
		return nil, err
	}
	for _, id := range messageIDs {
		if uids := byKey[idKey(id)]; len(uids) > 0 {
			out[id] = slices.Sorted(slices.Values(uids))
		}
	}
	return out, nil
}

// idKey is what stands in the angle brackets, with them; some mails have more in the header. Without brackets it is all of it.
func idKey(id string) string {
	if i := strings.IndexByte(id, '<'); i >= 0 {
		if n := strings.IndexByte(id[i:], '>'); n > 1 {
			return id[i : i+n+1]
		}
	}
	return strings.TrimSpace(id)
}

// searchID: the UIDs of the mails with the Message-ID in the selected folder.
func searchID(cl *imapclient.Client, messageID string) ([]imap.UID, error) {
	data, err := cl.UIDSearch(&imap.SearchCriteria{Header: []imap.SearchCriteriaHeaderField{{Key: "Message-ID", Value: messageID}}}, nil).Wait()
	if err != nil {
		return nil, err
	}
	return data.AllUIDs(), nil
}

// MoveBack findet eine einzelne Mail per Message-ID und schiebt sie in einen anderen Ordner, wie moveBackByMessageId.
func (c *IMAP) MoveBack(ctx context.Context, from, messageID, to string) (bool, error) {
	if err := c.toMove(ctx, from); err != nil {
		return false, err
	}
	found := false
	err := c.Do(ctx, false, func(cl *imapclient.Client) error {
		uids, err := searchID(cl, messageID)
		if err != nil || len(uids) == 0 {
			return err
		}
		found = true
		_, err = cl.Move(imap.UIDSetNum(uids...), to).Wait()
		return err
	})
	return found, err
}
