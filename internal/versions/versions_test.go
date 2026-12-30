package versions

import (
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=Mira Holt", "-c", "user.email=mira@toepferei-holt.example"}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func write(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, s := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// commit makes a version and writes its files into the folder, as the callers do.
func commit(t *testing.T, r *Repo, title string, files map[string]string) ID {
	t.Helper()
	tip, _ := r.Tip()
	change := map[string][]byte{}
	for n, s := range files {
		change[n] = []byte(s)
	}
	id, err := r.Commit(tip, change, title, func() (func(), error) { write(t, r.dir, files); return func() {}, nil })
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func start(t *testing.T) (*Repo, ID) {
	t.Helper()
	r, err := Init(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return r, commit(t, r, "Mitgelieferte Regeln", map[string]string{"folders.json": "a\n", "common/10-a.json": "b\n", "common.md": "c\n"})
}

func all(string) bool { return true }

func text(files map[string][]byte) string {
	var out []string
	for _, n := range slices.Sorted(maps.Keys(files)) {
		out = append(out, n+"="+strings.TrimSpace(string(files[n])))
	}
	return strings.Join(out, " ")
}

// Ordinary Git finds nothing wrong with what is written here, and nothing to commit.
func TestOrdinaryGitReadsIt(t *testing.T) {
	r, first := start(t)
	second := commit(t, r, "Neue Regel: Töpferhof", map[string]string{"common/10-a.json": "b2\n", "accounts/x/1.json": "d\n"})
	third, err := r.Commit(second, map[string][]byte{"accounts/x/1.json": nil}, "Gelöscht", func() (func(), error) {
		return func() {}, os.RemoveAll(filepath.Join(r.dir, "accounts"))
	})
	if err != nil {
		t.Fatal(err)
	}
	if out := git(t, r.dir, "fsck", "--strict", "--no-dangling"); out != "" {
		t.Errorf("fsck: %s", out)
	}
	if out := git(t, r.dir, "status", "--porcelain"); out != "" {
		t.Errorf("status: %s", out)
	}
	if out := git(t, r.dir, "log", "--format=%H %an %s"); out != string(third)+" Mail-Tools Gelöscht\n"+string(second)+" Mail-Tools Neue Regel: Töpferhof\n"+string(first)+" Mail-Tools Mitgelieferte Regeln" {
		t.Errorf("log: %s", out)
	}
	if a, _ := r.Applied(); a != third {
		t.Errorf("applied %s", a)
	}

	// packed by „git gc“, it is still read and written
	git(t, r.dir, "gc", "-q")
	if r, err = Open(r.dir); err != nil {
		t.Fatal(err)
	}
	files, err := r.Files(second, all)
	if err != nil || text(files) != "accounts/x/1.json=d common.md=c common/10-a.json=b2 folders.json=a" {
		t.Errorf("%s %v", text(files), err)
	}
	commit(t, r, "Danach", map[string]string{"common.md": "c2\n"})
	if out := git(t, r.dir, "status", "--porcelain"); out != "" {
		t.Errorf("status after gc: %s", out)
	}
	log, err := r.Log(mustTip(t, r), 3)
	if err != nil || len(log) != 3 || log[0].Title != "Danach" || log[2].ID != second || time.Since(log[0].At) > time.Minute {
		t.Errorf("%v %v", log, err)
	}
}

func mustTip(t *testing.T, r *Repo) ID {
	t.Helper()
	id, err := r.Tip()
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// A commit made with ordinary Git, whatever its hooks and settings are, is the next version; one on another branch is not.
func TestCommitsOfOrdinaryGit(t *testing.T) {
	r, first := start(t)
	write(t, r.dir, map[string]string{"folders.json": "a2\n"})
	git(t, r.dir, "commit", "-qam", "von Hand")
	tip := mustTip(t, r)
	if a, _ := r.Applied(); tip == first || a != first {
		t.Errorf("tip %s applied %s", tip, a)
	}
	// a change that starts from the version before does not cover it up
	if _, err := r.Commit(first, map[string][]byte{"common.md": []byte("x")}, "zu spät", nil); !errors.Is(err, ErrMoved) {
		t.Errorf("%v", err)
	}
	git(t, r.dir, "checkout", "-qb", "versuch")
	write(t, r.dir, map[string]string{"folders.json": "a3\n"})
	git(t, r.dir, "commit", "-qam", "Versuch")
	if mustTip(t, r) != tip {
		t.Error("a commit on another branch counts")
	}
	if here, name := r.CheckedOut(); here || name != "versuch" {
		t.Errorf("%v %s", here, name)
	}
	// with another branch checked out the files in the folder are not touched
	if _, err := r.Commit(tip, map[string][]byte{"folders.json": []byte("neu\n")}, "Neue Regel", func() (func(), error) { t.Error("files written"); return nil, nil }); err != nil {
		t.Fatal(err)
	}
	if out := git(t, r.dir, "status", "--porcelain"); out != "" {
		t.Errorf("status: %s", out)
	}
	git(t, r.dir, "checkout", "-q", "main")
	if b, _ := os.ReadFile(filepath.Join(r.dir, "folders.json")); string(b) != "neu\n" {
		t.Errorf("%q", b)
	}
}

// Hooks in the folder are never run.
func TestNoHooks(t *testing.T) {
	r, _ := start(t)
	hook := "#!/bin/sh\necho x > \"$(git rev-parse --show-toplevel)/hook-ran\"\n"
	for _, n := range []string{"pre-commit", "post-commit", "commit-msg", "reference-transaction", "post-index-change"} {
		os.WriteFile(filepath.Join(r.git, "hooks", n), []byte(hook), 0o755)
	}
	commit(t, r, "Neue Regel", map[string]string{"folders.json": "a2\n"})
	if _, err := os.Stat(filepath.Join(r.dir, "hook-ran")); err == nil {
		t.Error("a hook ran")
	}
}

// Git is busy with the index (somebody writes a commit message): the version is made at once, the index follows. What is staged stays staged.
func TestBusyIndex(t *testing.T) {
	r, _ := start(t)
	write(t, r.dir, map[string]string{"common.md": "staged\n"})
	git(t, r.dir, "add", "common.md")
	lock := filepath.Join(r.git, "index.lock")
	os.WriteFile(lock, nil, 0o644)
	commit(t, r, "eins", map[string]string{"folders.json": "a2\n"})
	commit(t, r, "zwei", map[string]string{"folders.json": "a3\n", "neu.json": "n\n"})
	os.Remove(lock)
	r.CatchUp()
	if out := git(t, r.dir, "status", "--porcelain"); out != "M  common.md" {
		t.Errorf("status: %q", out)
	}
	if _, err := os.Stat(filepath.Join(r.git, indexTodo)); err == nil {
		t.Error("still something to catch up with")
	}
}

// A reference that stays locked stops only the change, with a message; nothing in the folder changes.
func TestBusyBranch(t *testing.T) {
	defer func(d time.Duration) { refPatience = d }(refPatience)
	refPatience = 50 * time.Millisecond
	r, first := start(t)
	lock := filepath.Join(r.git, "refs", "heads", "main.lock")
	os.WriteFile(lock, nil, 0o644)
	if _, err := r.Commit(first, map[string][]byte{"folders.json": []byte("x")}, "x", func() (func(), error) { t.Error("files written"); return nil, nil }); !errors.Is(err, ErrBusy) {
		t.Errorf("%v", err)
	}
	if mustTip(t, r) != first {
		t.Error("a version was made")
	}
}

// If the files in the folder cannot be written, there is no version either; and without a difference there is none.
func TestNoVersion(t *testing.T) {
	r, first := start(t)
	if _, err := r.Commit(first, map[string][]byte{"folders.json": []byte("x")}, "x", func() (func(), error) { return nil, os.ErrPermission }); !errors.Is(err, os.ErrPermission) {
		t.Errorf("%v", err)
	}
	if id, err := r.Commit(first, map[string][]byte{"folders.json": []byte("a\n")}, "x", nil); err != nil || id != first {
		t.Errorf("%s %v", id, err)
	}
	if mustTip(t, r) != first {
		t.Error("a version was made")
	}
}

// A version that took something over names it as its second parent, which the history itself never follows; ordinary Git finds nothing wrong with it.
func TestTook(t *testing.T) {
	r, first := start(t)
	took, err := r.Snapshot(map[string][]byte{"common/10-a.json": []byte("new\n")}, "Mitgelieferte Regeln")
	if err != nil {
		t.Fatal(err)
	}
	if mustTip(t, r) != first {
		t.Fatal("a snapshot alone is no version")
	}
	second, err := r.CommitTaking(first, took, map[string][]byte{"common/10-a.json": []byte("new\n")}, "Entwurf", func() (func(), error) {
		return func() {}, os.WriteFile(filepath.Join(r.dir, "common", "10-a.json"), []byte("new\n"), 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	commit(t, r, "Danach", map[string]string{"common.md": "c2\n"})
	log, err := r.Log(mustTip(t, r), 9)
	if err != nil || len(log) != 3 || log[0].Took != "" || log[1].ID != second || log[1].Took != took || log[2].ID != first || log[2].Took != "" {
		t.Errorf("%+v %v", log, err)
	}
	if files, err := r.Files(took, all); err != nil || text(files) != "common/10-a.json=new" {
		t.Errorf("%s %v", text(files), err)
	}
	git(t, r.dir, "gc", "-q", "--prune=now") // it is part of the history, so it stays
	if out := git(t, r.dir, "fsck", "--strict") + git(t, r.dir, "status", "--porcelain") + git(t, r.dir, "log", "--first-parent", "--format=%s"); out != "Danach\nEntwurf\nMitgelieferte Regeln" {
		t.Errorf("git: %s", out)
	}
}
