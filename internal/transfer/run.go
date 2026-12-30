package transfer

import (
	"cmp"
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"mail-tools/internal/imapx"
	"mail-tools/internal/lang"
	"mail-tools/internal/mailparse"
)

// Result: how far it got; also the progress while it runs.
type Result struct {
	Total     int      `json:"total"`
	Done      int      `json:"done"`   // mails dealt with
	Copied    int      `json:"copied"` // accepted by the new account
	Failed    int      `json:"failed"` // refused by the new account
	Lost      int      `json:"lost"`   // no longer in the old account, or it did not hand them out
	Bytes     int64    `json:"bytes"`
	BytesDone int64    `json:"bytesDone"`
	Folder    string   `json:"folder"`  // being copied, by its name to show
	Folders   int      `json:"folders"` // folders that got mails
	Refused   []string `json:"refused"` // the first refused mails and why
}

// Options for Run. Both Connect functions are called again if a connection breaks.
type Options struct {
	From, To   *Mailbox
	Rows       []*Row // of Plan, only the ones to copy
	Gone       bool   // the mails too that were copied before and are gone by now
	RecordFile string // "" for none
	FromName   string // account names for the record
	ToName     string

	ConnectFrom, ConnectTo func(ctx context.Context) (*imapx.Conn, error)
	OnProgress             func(Result)
}

const (
	fetchMails      = 25      // per FETCH, if they are small
	fetchBytes      = 8 << 20 // per FETCH, a larger mail comes alone
	maxRefused      = 5       // refused mails one after another before giving up
	maxRefusedShown = 10
)

var (
	// retries: how long to wait before connecting again, after a break; afterwards it ends with the error
	retries = []time.Duration{time.Second, 5 * time.Second, 20 * time.Second, time.Minute}
	// grace: how long a cancelled run may finish the mail it is sending
	grace = 10 * time.Second
)

// Count: how many mails Run would copy with these rows.
func Count(rows []*Row, gone bool) (n int, bytes int64) {
	for _, r := range rows {
		n, bytes = n+r.Missing, bytes+r.Bytes
		if gone {
			n, bytes = n+r.Gone, bytes+r.GoneBytes
		}
	}
	return n, bytes
}

// source is a mail as it lies in the old account.
type source struct {
	Mail
	raw   []byte // nil: not there any more
	flags []imap.Flag
	date  time.Time
}

type run struct {
	Options
	res     *Result
	rec     *recorder
	to      *imapx.Conn
	refused int // one after another

	// the folder being filled
	folder  string
	flags   []imap.Flag // the server keeps here
	next    imap.UID    // the first new mail gets, 0 unknown
	arrived map[Key]int // copied into it in this run
}

// Run copies the mails. The result is valid with an error too. A cancelled ctx ends it after the mail being sent, with the
// error of ctx.
func Run(ctx context.Context, o Options) (*Result, error) {
	r := &run{Options: o, res: &Result{Refused: []string{}}}
	r.res.Total, r.res.Bytes = Count(o.Rows, o.Gone)
	var err error
	if r.rec, err = openRecorder(o.RecordFile, o.FromName, o.ToName); err != nil {
		return r.res, lang.Errorf("Protokoll der Übertragung nicht beschreibbar: %w", err)
	}
	defer r.rec.close()
	if r.to, err = r.connect(ctx); err != nil {
		return r.res, err
	}
	defer func() { r.to.Logout() }()

	// Reading and writing overlap: while one batch is sent, the next is fetched
	inner, stop := context.WithCancel(ctx)
	defer stop()
	type batch struct {
		row   *Row
		first bool
		mails []source
		err   error
	}
	batches := make(chan batch, 1)
	go func() {
		defer close(batches)
		rd := &reader{ctx: inner, connect: o.ConnectFrom}
		defer rd.close()
		for _, row := range o.Rows {
			mails := row.missing
			if o.Gone {
				mails = slices.Concat(row.missing, row.gone)
			}
			slices.SortFunc(mails, func(a, b Mail) int { return cmp.Compare(a.UID, b.UID) })
			for i := 0; i < len(mails); {
				n, size := 1, mails[i].Size
				for i+n < len(mails) && n < fetchMails && size+mails[i+n].Size <= fetchBytes {
					size += mails[i+n].Size
					n++
				}
				got, err := rd.read(row.folder, mails[i:i+n])
				select {
				case batches <- batch{row, i == 0, got, err}:
				case <-inner.Done():
					return
				}
				if err != nil {
					return
				}
				i += n
			}
		}
	}()

	late, done := imapx.WithGrace(ctx, grace)
	defer done()
	skip := false // the folder could not be created
	for b := range batches {
		if ctx.Err() != nil {
			break
		}
		if b.err != nil {
			return r.res, b.err
		}
		if b.first {
			r.res.Folder = b.row.Name
			r.progress()
			if skip, err = r.open(late, b.row); err != nil {
				return r.res, err
			}
		}
		for _, m := range b.mails {
			if ctx.Err() != nil {
				break
			}
			switch {
			case skip:
				r.res.Failed++
			case m.raw == nil:
				r.res.Lost++
			default:
				if err := r.copy(ctx, late, b.row, m); err != nil {
					return r.res, err
				}
			}
			r.res.Done++
			r.res.BytesDone += m.Size
			r.progress()
		}
	}
	return r.res, ctx.Err()
}

// connect: to the new account, with a connection that may add mails. create, enter and send go past Conn.Select, so it is asked for here.
func (r *run) connect(ctx context.Context) (*imapx.Conn, error) {
	c, err := r.ConnectTo(ctx)
	if err != nil {
		return nil, err
	}
	if err := c.May(imapx.Add); err != nil {
		c.Logout()
		return nil, err
	}
	return c, nil
}

func (r *run) progress() {
	if r.OnProgress != nil {
		res := *r.res
		res.Refused = slices.Clone(res.Refused)
		r.OnProgress(res)
	}
}

func (r *run) refuse(what, why string) {
	if len(r.res.Refused) < maxRefusedShown {
		r.res.Refused = append(r.res.Refused, what+": "+why)
	}
}

// open prepares the folder the mails of a row go to, and creates it if need be. refused: the server does not want it.
func (r *run) open(ctx context.Context, row *Row) (refused bool, err error) {
	err = r.again(ctx, func() error {
		if err := r.create(ctx, row.To); err != nil {
			return err
		}
		return r.enter(ctx, row.To)
	})
	var no *imap.Error
	if errors.As(err, &no) {
		r.refuse(lang.T("Ordner „%s“", row.ToName), no.Text)
		return true, nil
	}
	r.folder, r.arrived = row.To, map[Key]int{}
	if err == nil {
		r.res.Folders++
	}
	return false, err
}

var reExists = regexp.MustCompile(`(?i)exist|already`)

func (r *run) create(ctx context.Context, path string) error {
	for _, f := range r.To.Folders {
		if f.Path == path {
			return nil
		}
	}
	parts := strings.Split(path, r.To.delimiter)
	for i := range parts {
		p := strings.Join(parts[:i+1], r.To.delimiter)
		// The last one even if the server knows it: it is a level that holds no mails, which creating it changes
		if i < len(parts)-1 && r.To.exists[p] || strings.EqualFold(p, "INBOX") {
			continue
		}
		err := r.to.Do(ctx, true, func(cl *imapclient.Client) error { return cl.Create(p, nil).Wait() })
		var no *imap.Error
		if errors.As(err, &no) && (no.Code == imap.ResponseCodeAlreadyExists || reExists.MatchString(no.Text)) {
			err = nil
		}
		if err != nil {
			return err
		}
		r.To.exists[p] = true
		// Subscribed, so that mail programs show it; that is optional
		if err := r.to.Do(ctx, true, func(cl *imapclient.Client) error { return cl.Subscribe(p).Wait() }); err != nil && r.to.Err() != nil {
			return err
		}
	}
	return nil
}

// enter selects the folder, to know which flags it keeps and where the new mails begin.
func (r *run) enter(ctx context.Context, path string) error {
	return r.to.Do(ctx, true, func(cl *imapclient.Client) error {
		d, err := cl.Select(path, nil).Wait()
		if err == nil {
			r.flags, r.next = d.PermanentFlags, d.UIDNext
		}
		return err
	})
}

// keep: the flags of a mail that the folder takes. Refusing one flag, some servers would refuse the mail.
func (r *run) keep(flags []imap.Flag) []imap.Flag {
	any := hasFlag(r.flags, imap.FlagWildcard)
	var out []imap.Flag
	for _, f := range flags {
		if strings.EqualFold(string(f), `\Recent`) || hasFlag([]imap.Flag{f}, imap.FlagDeleted) {
			continue
		}
		system := strings.HasPrefix(string(f), `\`)
		if any || hasFlag(r.flags, f) || system && len(r.flags) == 0 {
			out = append(out, f)
		}
	}
	return out
}

// copy sends one mail.
func (r *run) copy(ctx, late context.Context, row *Row, m source) error {
	err := r.send(late, m)
	var no *imap.Error
	switch {
	case err == nil:
	case errors.As(err, &no) && r.to.Err() == nil:
		r.res.Failed++
		r.refused++
		r.refuse(subjectOf(m.raw), no.Text)
		if no.Code == imap.ResponseCodeOverQuota || r.refused >= maxRefused {
			r.res.Done++
			r.progress()
			return lang.Errorf("Das neue Postfach nimmt keine weiteren Mails an: %s", no.Text)
		}
		// go-imap closes the connection when the server refuses a mail before it was sent
		if r.to.Do(late, true, func(cl *imapclient.Client) error { return cl.Noop().Wait() }) != nil {
			r.to.Close()
			return r.again(ctx, func() error { return r.enterAgain(ctx) })
		}
		return nil
	case ctx.Err() != nil: // cut while sending: whether this mail has arrived, the next check says
		return ctx.Err()
	default: // the connection broke, perhaps after the server had the mail
		if err := r.again(ctx, func() error {
			there, err := r.hasArrived(ctx, m.Key)
			if err != nil || there {
				return err
			}
			return r.send(late, m)
		}); err != nil {
			return err
		}
	}
	r.refused = 0
	r.arrived[m.Key]++
	r.res.Copied++
	if err := r.rec.add(row.From, m.Key); err != nil {
		return lang.Errorf("Protokoll der Übertragung nicht beschreibbar: %w", err)
	}
	return nil
}

func (r *run) send(ctx context.Context, m source) error {
	return r.to.Do(ctx, true, func(cl *imapclient.Client) error {
		cmd := cl.Append(r.folder, int64(len(m.raw)), &imap.AppendOptions{Flags: r.keep(m.flags), Time: m.date})
		_, werr := cmd.Write(m.raw)
		cerr := cmd.Close()
		_, err := cmd.Wait() // the server's answer says more than a failed write
		return cmp.Or(err, werr, cerr)
	})
}

// enterAgain selects the folder on a new connection without forgetting where the mails of this run begin.
func (r *run) enterAgain(ctx context.Context) error {
	next := r.next
	err := r.enter(ctx, r.folder)
	r.next = next
	return err
}

// hasArrived: is one more of this mail in the folder than this run knows of?
func (r *run) hasArrived(ctx context.Context, k Key) (bool, error) {
	if err := r.enterAgain(ctx); err != nil || r.next == 0 {
		return false, err
	}
	n := 0
	err := readKeys(ctx, r.to, uint32(r.next), 0, func(m Mail, _ bool) {
		if m.Key == k && m.UID >= uint32(r.next) {
			n++
		}
	})
	return n > r.arrived[k], err
}

// again does fn, and if the connection is broken, connects and tries it again, a few times. A server that says no is not
// asked again.
func (r *run) again(ctx context.Context, fn func() error) error {
	return retry(ctx, func() error {
		if r.to.Err() != nil {
			c, err := r.connect(ctx)
			if err != nil {
				return err
			}
			r.to = c
		}
		err := fn()
		if err != nil && ctx.Err() == nil {
			var no *imap.Error
			if errors.As(err, &no) && r.to.Err() == nil {
				return &final{err}
			}
			r.to.Close()
		}
		return err
	})
}

// final: an error that trying again does not change
type final struct{ error }

func (f *final) Unwrap() error { return f.error }

func retry(ctx context.Context, fn func() error) error {
	for i := 0; ; i++ {
		err := fn()
		var stop *final
		if err == nil || errors.As(err, &stop) || i == len(retries) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(retries[i]):
		}
	}
}

func subjectOf(raw []byte) string {
	if m, _, err := mailparse.HeadMessage(raw[:min(len(raw), 64<<10)]); err == nil && m.Subject != "" {
		return m.Subject
	}
	return lang.T("(ohne Betreff)")
}

// reader fetches mails from the old account.
type reader struct {
	ctx     context.Context
	connect func(ctx context.Context) (*imapx.Conn, error)
	conn    *imapx.Conn
}

func (rd *reader) close() {
	if rd.conn != nil {
		rd.conn.Logout()
	}
}

// read fetches the mails of a folder in this order.
func (rd *reader) read(f *Folder, mails []Mail) ([]source, error) {
	out := make([]source, len(mails))
	index := map[imap.UID]int{}
	for i, m := range mails {
		out[i].Mail = m
		index[imap.UID(m.UID)] = i
	}
	fetch := func(only func(source) bool) error {
		set := imap.UIDSet{}
		n := 0
		for _, m := range out {
			if only(m) {
				set.AddNum(imap.UID(m.UID))
				n++
			}
		}
		if n == 0 {
			return nil
		}
		body := &imap.FetchItemBodySection{Peek: true}
		return rd.conn.FetchEach(rd.ctx, set, &imap.FetchOptions{UID: true, Flags: true, InternalDate: true, BodySection: []*imap.FetchItemBodySection{body}},
			func(m *imapclient.FetchMessageBuffer) {
				i, ok := index[m.UID]
				if ok && len(m.BodySection) > 0 && len(m.BodySection[0].Bytes) > 0 {
					out[i].raw, out[i].flags, out[i].date = m.BodySection[0].Bytes, m.Flags, m.InternalDate
				}
			})
	}
	err := retry(rd.ctx, func() (err error) {
		if rd.conn == nil {
			if rd.conn, err = rd.connect(rd.ctx); err != nil {
				rd.conn = nil
				return err
			}
		}
		defer func() {
			if err != nil {
				rd.conn.Close()
				rd.conn = nil
			}
		}()
		v, err := rd.conn.Select(rd.ctx, f.Path, true)
		if err != nil {
			return err
		}
		if v != f.UIDValidity {
			return &final{errors.New(lang.T("Der Ordner „") + show(f.Kind, f.Segments) + lang.T("“ im alten Postfach hat sich seit dem Vergleich geändert. Bitte neu vergleichen"))}
		}
		missing := func(m source) bool { return m.raw == nil }
		if err := fetch(missing); err != nil {
			return err
		}
		return fetch(missing) // what the server left out, once more
	})
	return out, err
}
