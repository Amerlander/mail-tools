// Package filetext reads the text of files that came as mail attachments: PDF, Office, plain text, and scans and photos
// by text recognition. The files are untrusted, so a process of its own reads them (the same program, started with
// ChildArg): without files, network or environment, with limits for time and memory. If a file makes it hang or crash,
// only that process ends; the next file gets a new one.
//
// The reader of PDFs is PDFium compiled to WebAssembly (pure Go, no cgo): even a flaw in PDFium stays inside the sandbox
// of the WebAssembly runtime, which gets no access to the disk here. Office files and images are read in Go. The text
// recognition of the system only gets the pixels that come out of that (ocr_windows.go, ocr_darwin.go).
package filetext

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// ChildArg as the first argument makes the program the reading process: a main that uses New calls ChildMain then.
const ChildArg = "file-text"

const (
	// MaxSize: larger files are not read
	MaxSize = 25 << 20
	// TextMax: at most this much text per file (characters), several hundred pages
	TextMax = 1_000_000

	softLimit   = 20 * time.Second // the child stops after the page it is on and returns what it has
	hardLimit   = 40 * time.Second // then the parent ends the child
	startLimit  = 2 * time.Minute  // the very first start translates PDFium for this processor (about 10 s)
	memoryLimit = 1 << 30          // for the whole child process

	filesPerProcess = 100 // then a new one, so that nothing files leave behind can add up
	wasmPages       = 512 << 20 / 65536
)

var (
	// ErrUnreadable: damaged, protected by a password, not what its name says, or the reader hung or crashed on it
	ErrUnreadable = errors.New("Datei nicht lesbar")
	// ErrNotStarted: the reading process does not start; says nothing about the file
	ErrNotStarted = errors.New("Leser für Anhänge startet nicht")

	errTime = errors.New("Zeitlimit überschritten")
)

// Options for New; the zero value is right outside of tests
type Options struct {
	Exe  string   // default: this program
	Args []string // default: ChildArg
	Hard time.Duration
}

// Reader reads one file after the other in one child process, started when needed. Not for concurrent use.
type Reader struct {
	o   Options
	cmd *exec.Cmd
	in  io.WriteCloser
	out *bufio.Reader
	lim limiter

	count int // files this child process was given
}

// New: a reader; Close ends its process.
func New(o Options) *Reader {
	if o.Args == nil {
		o.Args = []string{ChildArg}
	}
	if o.Hard == 0 {
		o.Hard = hardLimit
	}
	return &Reader{o: o}
}

// Result: the text of a file
type Result struct {
	Text       string
	Partly     bool // not all of it (TextMax, softLimit)
	Recognized bool // at least some of it by text recognition
}

// Answers of the child
const (
	ansReady = iota
	ansText
	ansUnreadable

	// added to ansText
	ansPartly     = 0x10
	ansRecognized = 0x20
)

func (r Result) answer() byte {
	a := byte(ansText)
	if r.Partly {
		a |= ansPartly
	}
	if r.Recognized {
		a |= ansRecognized
	}
	return a
}

func writeFrame(w io.Writer, kind byte, data []byte) error {
	head := make([]byte, 5)
	head[0] = kind
	binary.BigEndian.PutUint32(head[1:], uint32(len(data)))
	if _, err := w.Write(append(head, data...)); err != nil {
		return err
	}
	return nil
}

func readFrame(r io.Reader, limit uint32) (kind byte, data []byte, err error) {
	head := make([]byte, 5)
	if _, err := io.ReadFull(r, head); err != nil {
		return 0, nil, err
	}
	n := binary.BigEndian.Uint32(head[1:])
	if n > limit {
		return 0, nil, fmt.Errorf("%d Bytes angekündigt, erlaubt sind %d", n, limit)
	}
	data = make([]byte, n)
	_, err = io.ReadFull(r, data)
	return head[0], data, err
}

type frame struct {
	kind byte
	data []byte
	err  error
}

// answer waits for the next answer of the child, at most d; without one the child is ended.
func (r *Reader) answer(ctx context.Context, d time.Duration) (frame, error) {
	c := make(chan frame, 1)
	go func(out io.Reader) {
		kind, data, err := readFrame(out, 4*TextMax)
		c <- frame{kind, data, err}
	}(r.out)
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case f := <-c:
		if f.err != nil {
			r.Close()
		}
		return f, f.err
	case <-t.C:
		r.Close()
		return frame{}, errTime
	case <-ctx.Done():
		r.Close()
		return frame{}, ctx.Err()
	}
}

func (r *Reader) start(ctx context.Context) error {
	exe := r.o.Exe
	if exe == "" {
		var err error
		if exe, err = os.Executable(); err != nil {
			return err
		}
	}
	cmd := exec.Command(exe, append(append([]string{}, r.o.Args...), cacheDir())...)
	// Nothing of the environment (it may hold passwords and the token of the interface)
	cmd.Env = []string{"SystemRoot=" + os.Getenv("SystemRoot")}
	cmd.Dir = os.TempDir()
	cmd.SysProcAttr = procAttr()
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	r.cmd, r.in, r.out = cmd, in, bufio.NewReader(out)
	// The child waits for the first file, so the limits are in force before it reads anything
	if r.lim, err = limit(cmd.Process.Pid); err != nil {
		r.Close()
		return err
	}
	f, err := r.answer(ctx, startLimit)
	if err == nil && f.kind != ansReady {
		r.Close()
		err = errors.New("unerwartete Antwort")
	}
	return err
}

// Read: the text of a file. Errors: ErrUnreadable, ErrNotStarted or that of ctx.
//
// Whether a file can be read must not depend on those read before it in the same process, nor on a moment in which the
// computer was short of memory (it happened to two of 2,000 files of the real backup): a file that failed in a used
// process gets a second try in a new one, unless it ran into the time limit.
func (r *Reader) Read(ctx context.Context, kind Kind, data []byte) (Result, error) {
	if len(data) > MaxSize {
		return Result{}, fmt.Errorf("%w: %d Bytes", ErrUnreadable, len(data))
	}
	if r.count >= filesPerProcess {
		r.Close()
	}
	used := r.count > 0
	res, err := r.read(ctx, kind, data)
	if used && errors.Is(err, ErrUnreadable) && !errors.Is(err, errTime) && ctx.Err() == nil {
		r.Close()
		res, err = r.read(ctx, kind, data)
	}
	return res, err
}

func (r *Reader) read(ctx context.Context, kind Kind, data []byte) (Result, error) {
	if r.cmd == nil {
		if err := r.start(ctx); err != nil {
			if ctx.Err() != nil {
				return Result{}, ctx.Err()
			}
			return Result{}, fmt.Errorf("%w: %w", ErrNotStarted, err)
		}
	}
	r.count++
	// The child may stop reading in the middle, so the writing must not hold up the time limit
	go func(in io.Writer) { writeFrame(in, byte(kind), data) }(r.in)
	f, err := r.answer(ctx, r.o.Hard)
	switch {
	case ctx.Err() != nil:
		return Result{}, ctx.Err()
	case err != nil:
		return Result{}, fmt.Errorf("%w: %w", ErrUnreadable, err)
	case f.kind&0xf == ansText:
		return Result{Text: string(f.data), Partly: f.kind&ansPartly != 0, Recognized: f.kind&ansRecognized != 0}, nil
	}
	return Result{}, fmt.Errorf("%w: %s", ErrUnreadable, f.data)
}

// Close ends the child process. The reader stays usable: the next Read starts a new one.
func (r *Reader) Close() {
	if r.cmd == nil {
		return
	}
	r.cmd.Process.Kill()
	r.in.Close()
	r.cmd.Wait()
	r.lim.release()
	r.cmd, r.count = nil, 0
}

// cacheDir keeps PDFium as translated for this processor (about 20 MB, may be deleted at any time), so that the reader
// starts in a moment instead of 10 seconds. "" = without.
func cacheDir() string {
	d, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	d = filepath.Join(d, "Mail-Tools", "pdf")
	if os.MkdirAll(d, 0o700) != nil {
		return ""
	}
	return d
}
