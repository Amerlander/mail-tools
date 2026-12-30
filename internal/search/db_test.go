package search

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// The job that updates the index opens the file while the status, a search or the probe opens and closes it too: then it has to wait.

// newIndex: an empty index, closed again, so that its -wal is gone and the next connection has to set it up anew
func newIndex(t *testing.T) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "index.sqlite")
	db, err := openWrite(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	return file
}

func TestOpenWriteWaitsForLock(t *testing.T) {
	file := newIndex(t)
	holder, err := openConn(file, "PRAGMA busy_timeout = 5000; PRAGMA locking_mode = EXCLUSIVE; BEGIN EXCLUSIVE;")
	if err != nil {
		t.Fatal(err)
	}
	released := make(chan struct{})
	go func() {
		defer close(released)
		time.Sleep(300 * time.Millisecond) // long enough that opening without waiting is over
		holder.Close()
	}()
	db, err := openWrite(file)
	if err != nil {
		t.Errorf("openWrite while another connection holds the file: %v", err)
	}
	db.Close()
	<-released
}

func TestOpenWhileOthersOpenAndClose(t *testing.T) {
	file := newIndex(t)
	stop := make(chan struct{})
	var readers sync.WaitGroup
	for range 4 {
		readers.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
				}
				db, err := openRead(file)
				if err != nil {
					t.Errorf("openRead: %v", err)
					return
				}
				if !schemaOk(db) {
					t.Error("the reader does not see the schema version")
				}
				db.Close()
			}
		})
	}
	longest := time.Duration(0)
	for i := range 50 { // without the fix it failed after 2 to 32 rounds
		start := time.Now()
		db, err := openWrite(file)
		if err != nil {
			t.Errorf("openWrite, round %d: %v", i, err)
			break
		}
		longest = max(longest, time.Since(start))
		if _, err := db.ExecContext(context.Background(), `INSERT INTO meta(key, value) VALUES('round', ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, i); err != nil {
			t.Errorf("writing, round %d: %v", i, err)
		}
		db.Close()
	}
	close(stop)
	readers.Wait()
	t.Logf("opening took %v at most", longest)
}
