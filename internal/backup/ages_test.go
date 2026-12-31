package backup

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func older(a Ages, months int) (s AgeSum) {
	for _, o := range a.Older {
		if o.Months == months {
			s = o.AgeSum
		}
	}
	return s
}

func TestAges(t *testing.T) {
	e := newUpkeep(t)
	e.saveFrom("INBOX", "neu@x", 0)
	e.saveFrom("INBOX", "alt@x", 200)
	e.saveFrom("INBOX", "uralt@x", 11*366)
	ages := func() Ages {
		t.Helper()
		a, err := e.Ages()
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	a := ages()
	if a.Mails != 3 || a.Here != 3 || a.Bytes == 0 || a.HereBytes != a.Bytes || a.Years[0].Mails != 1 || a.Years[0].Year != time.Now().AddDate(0, 0, -11*366).Year() {
		t.Errorf("ages: %+v", a)
	}
	for months, want := range map[int]int{1: 2, 6: 2, 12: 1, 120: 1} {
		if s := older(a, months); s.Mails != want || s.Here != want || s.Bytes == 0 {
			t.Errorf("older than %d months: %+v, want %d", months, s, want)
		}
	}
	sum := 0
	for _, y := range a.Years {
		sum += y.Mails
	}
	if sum != 3 {
		t.Errorf("years: %+v", a.Years)
	}

	// Only in the second copy: still counted, but no longer here
	if err := e.SetCopyDir(e.dir); err != nil {
		t.Fatal(err)
	}
	e.keep(12)
	if b := ages(); b.Mails != 3 || b.Here != 2 || b.Bytes != a.Bytes || b.HereBytes >= a.HereBytes || older(b, 12).Mails != 1 || older(b, 12).Here != 0 {
		t.Errorf("one in the copy: %+v", b)
	}
	e.saveFrom("INBOX", "noch@x", 1)
	if b := ages(); b.Mails != 4 {
		t.Errorf("a new one: %+v", b)
	}
}

// The owner stops the copy in the middle: nothing more is copied, nothing leaves this computer, and it goes on where it was.
func TestStopTheCopy(t *testing.T) {
	e := newUpkeep(t)
	const n = 60
	for i := range n {
		e.saveFrom("INBOX", fmt.Sprintf("m%d@x", i), 400)
	}
	e.c.SlowCopy = 20 * time.Millisecond
	if err := e.StopCopy(true); err == nil {
		t.Error("stopped without a copy")
	}
	if err := e.SetCopyDir(e.dir); err != nil {
		t.Fatal(err)
	}
	if err := e.SetKeep(12); err != nil { // while it is being made
		t.Fatal(err)
	}
	for limit := time.Now().Add(time.Minute); ; time.Sleep(5 * time.Millisecond) {
		if r := e.status().Running; r != nil && r.Step == stepCopy && r.Done > 0 {
			if r.Total != n || r.Bytes == 0 || r.Bytes > r.BytesTotal {
				t.Errorf("progress: %+v", r)
			}
			break
		}
		if time.Now().After(limit) {
			t.Fatal("it never began")
		}
	}
	if err := e.StopCopy(true); err != nil {
		t.Fatal(err)
	}
	e.Idle()
	st := e.status().Copy
	there := len(contents(t, e.dir))
	// there may be more than Mails: stopped between the files of a mail, it is not recorded and counts as missing
	if !st.Stopped || st.Running || st.Waiting || st.Pending == 0 || st.Mails+st.Pending != n || there < st.Mails || there > st.Mails+copyWorkers || !st.Behind() || st.Cold != 0 {
		t.Fatalf("stopped: %+v, there: %d", st, there)
	}
	missing := st.Pending

	e.saveFrom("INBOX", "neu@x", 0) // waits, and is counted
	e.fresh()                       // also after a restart
	if st := e.runNow(false).Copy; !st.Stopped || st.Pending != missing+1 || len(contents(t, e.dir)) != there || st.Cold != 0 || len(contents(t, e.root)) != n+1 {
		t.Errorf("with a new mail: %+v", st)
	}
	if err := e.CheckCopy(); err == nil {
		t.Error("a stopped copy is checked")
	}

	if err := e.StopCopy(false); err != nil {
		t.Fatal(err)
	}
	e.Idle()
	if st := e.status().Copy; st.Stopped || st.Pending != 0 || st.Mails != n+1 || st.Cold != n || st.Behind() || len(contents(t, e.dir)) != n+1 {
		t.Errorf("gone on: %+v", st)
	}
}

// While the copy is out of reach, what it lacked before counts as well, not only what came since.
func TestPendingWhileAwayAfterAStart(t *testing.T) {
	e := newUpkeep(t)
	for i := range 5 {
		e.saveFrom("INBOX", fmt.Sprintf("m%d@x", i), i)
	}
	e.SetCopyDir(e.dir)
	e.Idle()
	os.Rename(e.dir, e.dir+"-weg")
	e.saveFrom("INBOX", "neu@x", 0)
	if st := e.runNow(false).Copy; st.Pending != 1 {
		t.Errorf("one new mail: %+v", st)
	}
	os.Rename(e.dir+"-weg", e.dir)
	if st := e.runNow(false).Copy; st.Pending != 0 || st.Mails != 6 {
		t.Errorf("caught up: %+v", st)
	}
}

// The progress speaks of all accounts together, also of those that are complete.
func TestCopyProgressOfAllAccounts(t *testing.T) {
	e := newUpkeep(t)
	e.saveFrom("INBOX", "eins@x", 1)
	e.saveFrom("INBOX", "zwei@x", 1)
	e.SetCopyDir(e.dir)
	e.Idle()
	b := &StateLog{File: StatesFileFor(e.data, "b")}
	folder := "INBOX/2026-01-01_x"
	write(t, filepath.Join(e.data, "b", filepath.FromSlash(folder), "m.eml"), "Message-ID: <b@x>\r\n\r\nText\r\n")
	m, err := mailStateOf(filepath.Join(e.data, "b", filepath.FromSlash(folder)), folder, "b@x")
	if err != nil || b.Saved(m) != nil {
		t.Fatal(err)
	}
	b.Close()
	var j *copyJob
	mark, _ := readMark(e.dir)
	e.Idle()
	if j, err = e.prepareCopy(context.Background(), e.data, "b", e.dir, mark, &copyAccount{}); err != nil || len(j.open) != 1 {
		t.Fatalf("%+v %v", j, err)
	}
	p := e.copyTotal(context.Background(), e.data, []string{"a", "b"}, []*copyJob{j})
	if p.Done != 2 || p.Total != 3 || p.Bytes == 0 || p.BytesTotal-p.Bytes != m.size() {
		t.Errorf("total: %+v", p)
	}
}

func TestPace(t *testing.T) {
	var e pace
	at := time.Now()
	say := func(after time.Duration, done int, bytes int64) int {
		at = at.Add(after)
		return e.left(UpkeepProgress{Step: stepCopy, Done: done, Total: 1000, Bytes: bytes, BytesTotal: 10000}, at)
	}
	if say(0, 500, 5000) != 0 || say(5*time.Second, 550, 5500) != 0 {
		t.Error("too early to say")
	}
	if got := say(5*time.Second, 600, 6000); got != 40 { // 100 in 10 s, 400 left
		t.Errorf("left: %d", got)
	}
	if got := say(10*time.Hour, 600, 6000); got != 280 { // asleep: counts as a minute
		t.Errorf("after a sleep: %d", got)
	}
	e = pace{}
	say(0, 0, 0)
	if got := say(10*time.Second, 500, 1000); got != 90 { // half of the mails, but the large ones are still to come
		t.Errorf("large ones left: %d", got)
	}
}
