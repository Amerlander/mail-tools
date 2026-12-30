package main

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"mail-tools/internal/update"
)

// account stands in for GitHub and for the repository here. Each release has the files with their contents.
type account struct {
	t        *testing.T
	releases []map[string]any
	files    map[string]string // of the draft v1.2.0
	keys     map[string]string // by tag, the KeyFile of its commit
	refs     map[string]string // of git here
	remote   string            // the tag on GitHub
	onMain   bool
	uploaded func() // happens on GitHub right after the signature arrived
}

func newAccount(t *testing.T, before, now []ed25519.PrivateKey) (*account, *releaser) {
	a := &account{t: t, files: map[string]string{}, keys: map[string]string{"v1.1.0": keyText(before), "v1.2.0": keyText(now)},
		refs: map[string]string{"refs/tags/v1.2.0": "tag1", "refs/tags/v1.2.0^{commit}": "commit1"}, remote: "tag1\trefs/tags/v1.2.0", onMain: true,
		releases: []map[string]any{{"id": 2, "tag_name": "v1.2.0", "draft": true}, {"id": 1, "tag_name": "v1.1.0", "draft": false}}}
	for _, f := range files {
		a.files[f.name] = "content of " + f.name
	}
	return a, &releaser{gh: a.gh, git: a.git, dir: t.TempDir(), tag: "v1.2.0"}
}

func keyText(keys []ed25519.PrivateKey) string {
	var b strings.Builder
	for i, k := range keys {
		b.WriteString([]string{update.MainKey, update.SpareKey}[i] + " " + base64.StdEncoding.EncodeToString(public(k)) + "\n")
	}
	return b.String()
}

func (a *account) gh(args ...string) ([]byte, error) {
	line := strings.Join(args, " ")
	switch {
	case strings.HasSuffix(line, "/releases/latest"):
		return json.Marshal(a.releases[len(a.releases)-1])
	case strings.HasSuffix(line, "/releases?per_page=100"):
		for _, r := range a.releases {
			var assets []any
			if r["tag_name"] == "v1.2.0" {
				for name, content := range a.files {
					assets = append(assets, map[string]any{"name": name, "digest": "sha256:" + hash([]byte(content))})
				}
			}
			r["assets"] = assets
		}
		return json.Marshal(a.releases)
	case strings.HasPrefix(line, "release upload v1.2.0 "):
		file, _, _ := strings.Cut(args[3], "#")
		b, err := os.ReadFile(file)
		a.files[filepath.Base(file)] = string(b)
		if a.uploaded != nil {
			a.uploaded()
		}
		return nil, err
	case strings.HasPrefix(line, "api --method PATCH repos/"+repo+"/releases/2 -F draft=false"):
		a.releases[0]["draft"] = false
		return json.Marshal(a.releases[0])
	}
	a.t.Fatalf("gh %s", line)
	return nil, nil
}

func (a *account) git(args ...string) (string, error) {
	last := args[len(args)-1]
	switch args[0] {
	case "rev-parse":
		if v := a.refs[last]; v != "" {
			return v, nil
		}
		return "", errors.New("unknown")
	case "ls-remote":
		return a.remote, nil
	case "merge-base":
		if !a.onMain {
			return "", errors.New("exit status 1")
		}
		return "", nil
	case "ls-tree":
		if a.keys[strings.TrimPrefix(args[2], "refs/tags/")] == "" {
			return "", nil
		}
		return last, nil
	case "show":
		tag, _, _ := strings.Cut(strings.TrimPrefix(last, "refs/tags/"), ":")
		return a.keys[tag], nil
	}
	a.t.Fatalf("git %v", args)
	return "", nil
}

func (a *account) published() bool { return a.releases[0]["draft"] == false }

// checked: what check leaves behind
func (a *account) checked(r *releaser) {
	sums := map[string]string{}
	for _, f := range files {
		sums[f.name] = hash([]byte(a.files[f.name]))
	}
	if err := os.WriteFile(r.manifestFile(), update.Manifest(r.tag, sums), 0o644); err != nil {
		a.t.Fatal(err)
	}
}

func TestSignPublishes(t *testing.T) {
	main, spare, old := newKey(t), newKey(t), newKey(t)
	for name, c := range map[string]struct{ before, now []ed25519.PrivateKey }{
		"as always":                      {[]ed25519.PrivateKey{main, spare}, []ed25519.PrivateKey{main, spare}},
		"the first signed one":           {nil, []ed25519.PrivateKey{main, spare}},
		"main was stolen, spare took on": {[]ed25519.PrivateKey{old, main}, []ed25519.PrivateKey{main, spare}},
	} {
		t.Run(name, func(t *testing.T) {
			a, r := newAccount(t, c.before, c.now)
			a.checked(r)
			if err := r.sign(written(main)); err != nil {
				t.Fatal(err)
			}
			if !a.published() {
				t.Fatal("not published")
			}
			// an installation takes it, under the name each of them looks for
			keys, _ := update.ParseKeys(keyText(c.now))
			for _, f := range files {
				if sum, err := update.SignedSum([]byte(a.files[update.SignatureAsset]), keys, "v1.2.0", f.name); err != nil || sum != hash([]byte(a.files[f.name])) {
					t.Errorf("%s: %v", f.name, err)
				}
			}
			if strings.Contains(a.files[update.SignatureAsset], written(main)[:9]) {
				t.Error("the secret key is in the signature file")
			}
		})
	}
}

// Whatever does not fit: it stays a draft.
func TestSignRefuses(t *testing.T) {
	main, spare, other := newKey(t), newKey(t), newKey(t)
	both := []ed25519.PrivateKey{main, spare}
	for name, c := range map[string]struct {
		before, now []ed25519.PrivateKey
		key         string
		spoil       func(*account, *releaser)
		text        string
	}{
		"not checked":             {both, both, written(main), func(a *account, r *releaser) { os.Remove(r.manifestFile()) }, "erst prüfen"},
		"strange key":             {both, both, written(other), nil, "nicht unterschrieben werden"},
		"not a key":               {both, both, "hunter2", nil, "kein Schlüssel"},
		"no key":                  {both, both, "", nil, "leer"},
		"unknown to those before": {both, []ed25519.PrivateKey{other, spare}, written(other), nil, "würden v1.2.0 ablehnen"},
		"no keys built in":        {both, nil, written(main), nil, "keine zwei Schlüssel"},
		"file swapped since":      {both, both, written(main), func(a *account, _ *releaser) { a.files["mail-tools.exe"] = "evil" }, "nicht mehr die geprüften"},
		"file added since":        {both, both, written(main), func(a *account, _ *releaser) { a.files["setup.exe"] = "evil" }, "setup.exe"},
		"file swapped at the end": {both, both, written(main), func(a *account, _ *releaser) {
			a.uploaded = func() { a.files["Mail-Tools.zip"] = "evil" }
		}, "nicht mehr die geprüften"},
		"signature swapped": {both, both, written(main), func(a *account, _ *releaser) {
			a.uploaded = func() { a.files[update.SignatureAsset] = "evil" }
		}, "nicht die eben gemachte"},
		"published already": {both, both, written(main), func(a *account, _ *releaser) { a.releases[0]["draft"] = false }, "schon veröffentlicht"},
		"two drafts": {both, both, written(main), func(a *account, _ *releaser) {
			a.releases = slices.Insert(a.releases, 1, map[string]any{"id": 3, "tag_name": "v1.2.0", "draft": true})
		}, "nur eines"},
		"not newer": {both, both, written(main), func(a *account, _ *releaser) { a.releases[1]["tag_name"] = "v1.2.0" }, "nicht neuer"},
	} {
		t.Run(name, func(t *testing.T) {
			a, r := newAccount(t, c.before, c.now)
			a.checked(r)
			if c.spoil != nil {
				c.spoil(a, r)
			}
			err := r.sign(c.key)
			if err == nil || !strings.Contains(err.Error(), c.text) {
				t.Errorf("%v, expected %q", err, c.text)
			}
			if a.published() && name != "published already" {
				t.Error("published")
			}
		})
	}
}

func TestSameTag(t *testing.T) {
	a, r := newAccount(t, nil, nil)
	if commit, err := r.sameTag(); err != nil || commit != "commit1" {
		t.Fatal(commit, err)
	}
	for name, spoil := range map[string]func(*account){
		"moved on GitHub":   func(a *account) { a.remote = "tag2\trefs/tags/v1.2.0" },
		"not on GitHub":     func(a *account) { a.remote = "" },
		"unknown here":      func(a *account) { a.refs = nil },
		"never landed here": func(a *account) { a.onMain = false },
	} {
		if a, r = newAccount(t, nil, nil); true {
			spoil(a)
		}
		if _, err := r.sameTag(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
