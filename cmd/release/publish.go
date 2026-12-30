package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"

	"mail-tools/internal/update"
)

const repo = "Amerlander/mail-tools"

// files of a release: the bare programs, which the updates take, and the packages with the guide. Their names never change, versions 1.0.0 and 1.0.1
// look for them too. target is what cmd/build makes them from.
var files = []struct{ name, target string }{
	{update.Asset("amd64"), "windows-x64"}, {"Mail-Tools.zip", "windows-x64"},
	{update.Asset("arm64"), "windows-arm64"}, {"Mail-Tools-arm64.zip", "windows-arm64"},
	{update.MacAsset, "macos"}, {"Mail-Tools-Mac.zip", "macos"},
}

type releaser struct {
	gh  func(args ...string) ([]byte, error)
	git func(args ...string) (string, error)
	dir string // what check leaves for sign: dist/release/<tag>
	tag string
}

type ghRelease struct {
	ID     int64  `json:"id"`
	Tag    string `json:"tag_name"`
	Draft  bool   `json:"draft"`
	Body   string `json:"body"`
	Page   string `json:"html_url"`
	Assets []struct {
		ID     int64  `json:"id"`
		Name   string `json:"name"`
		Digest string `json:"digest"` // sha256:<hex>
	} `json:"assets"`
}

func (r *releaser) manifestFile() string { return filepath.Join(r.dir, "manifest.txt") }

// check that the files on GitHub are made from the tag in this repository, and write down their check sums for sign.
func (r *releaser) check() error {
	os.Remove(r.manifestFile()) // whatever comes out now, an older answer no longer counts
	toolchain, err := r.toolchain()
	if err != nil {
		return err
	}
	if runtime.Version() != toolchain { // another one may pack a ZIP differently
		return fmt.Errorf("dafür braucht es %s, nicht %s: mit GOTOOLCHAIN=%s starten", toolchain, runtime.Version(), toolchain)
	}
	commit, err := r.sameTag()
	if err != nil {
		return err
	}
	fmt.Printf("Tag %s: hier und auf GitHub derselbe, Commit %s auf main\n", r.tag, commit[:7])
	rel, err := r.find()
	if err != nil {
		return err
	}
	if err := complete(rel); err != nil {
		return err
	}
	if !rel.Draft {
		fmt.Println("Hinweis: Das ist kein Entwurf mehr, das Release ist schon veröffentlicht.")
	}

	theirs := filepath.Join(r.dir, "github")
	if err := errors.Join(os.RemoveAll(theirs), os.MkdirAll(theirs, 0o755)); err != nil {
		return err
	}
	src, err := os.MkdirTemp("", "mail-tools-release-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(src)
	if err := r.clone(src); err != nil {
		return err
	}
	fmt.Println("Lade die Dateien und baue alles neu. Das dauert einige Minuten …")
	var wg sync.WaitGroup
	var loadErr, buildErr error
	wg.Go(func() { loadErr = r.download(rel, theirs) })
	wg.Go(func() { buildErr = rebuild(src, r.tag, toolchain) })
	wg.Wait()
	if err := errors.Join(loadErr, buildErr); err != nil {
		return err
	}
	sums, err := compareAll(theirs, filepath.Join(src, "dist"))
	if err != nil {
		return err
	}
	notes, err := os.ReadFile(filepath.Join(src, "dist", "notes.md"))
	if err != nil {
		return err
	}
	if lines(rel.Body) != lines(string(notes)) {
		return errors.New("der Text des Release auf GitHub ist nicht der des Tags")
	}
	if err := os.WriteFile(r.manifestFile(), update.Manifest(r.tag, sums), 0o644); err != nil {
		return err
	}
	fmt.Printf("Alle %d Dateien sind aus diesem Quelltext gebaut.\n", len(sums))
	if rel.Draft {
		fmt.Printf("Jetzt unterschreiben und veröffentlichen, mit dem Schlüssel in %s:\n  go run ./cmd/release sign %s\n", keyEnv, r.tag)
	}
	return nil
}

func lines(s string) string { return strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n")) }

// toolchain that go.mod of the tag names, which the workflow builds with too.
func (r *releaser) toolchain() (string, error) {
	mod, err := r.git("show", r.tag+":go.mod")
	if err != nil {
		return "", err
	}
	for line := range strings.Lines(mod) {
		if v, ok := strings.CutPrefix(line, "toolchain "); ok {
			return strings.TrimSpace(v), nil
		}
	}
	return "", errors.New("go.mod nennt keine toolchain, also ist unklar, womit das Release gebaut ist")
}

// sameTag: the tag is the same here and on GitHub, and what it marks has landed on main. Returns the commit.
func (r *releaser) sameTag() (commit string, err error) {
	ref := "refs/tags/" + r.tag
	here, err := r.git("rev-parse", "--verify", ref)
	if err != nil {
		return "", fmt.Errorf("den Tag %s gibt es hier nicht: %w", r.tag, err)
	}
	remote, err := r.git("ls-remote", "https://github.com/"+repo+".git", ref)
	if err != nil {
		return "", err
	}
	if there, _, _ := strings.Cut(remote, "\t"); there != here {
		return "", fmt.Errorf("der Tag %s ist auf GitHub ein anderer als hier (%q statt %s)", r.tag, there, here)
	}
	if commit, err = r.git("rev-parse", "--verify", ref+"^{commit}"); err != nil {
		return "", err
	}
	if _, err := r.git("merge-base", "--is-ancestor", commit, "refs/heads/main"); err != nil {
		return "", fmt.Errorf("der Commit %s von %s liegt nicht auf main", commit[:7], r.tag)
	}
	return commit, nil
}

// find the one release of the tag, also as a draft, which GitHub does not give out by its tag.
func (r *releaser) find() (*ghRelease, error) {
	out, err := r.gh("api", "repos/"+repo+"/releases?per_page=100")
	if err != nil {
		return nil, err
	}
	var all, found []ghRelease
	if err := json.Unmarshal(out, &all); err != nil {
		return nil, err
	}
	for _, rel := range all {
		if rel.Tag == r.tag {
			found = append(found, rel)
		}
	}
	switch len(found) {
	case 0:
		return nil, fmt.Errorf("auf GitHub gibt es zu %s noch kein Release. Läuft der Workflow noch? (gh run list)", r.tag)
	case 1:
		return &found[0], nil
	}
	return nil, fmt.Errorf("auf GitHub gibt es zu %s %d Releases, es darf nur eines geben", r.tag, len(found))
}

// complete: the files that belong there and no others, but for a signature of an earlier attempt.
func complete(rel *ghRelease) error {
	var got, want []string
	for _, a := range rel.Assets {
		if a.Name != update.SignatureAsset {
			got = append(got, a.Name)
		}
	}
	for _, f := range files {
		want = append(want, f.name)
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		return fmt.Errorf("im Release liegen %s, erwartet sind %s", strings.Join(got, ", "), strings.Join(want, ", "))
	}
	return nil
}

func (r *releaser) download(rel *ghRelease, dir string) error {
	for _, a := range rel.Assets {
		b, err := r.gh("api", "-H", "Accept: application/octet-stream", fmt.Sprintf("repos/%s/releases/assets/%d", repo, a.ID))
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, filepath.Base(a.Name)), b, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// clone the tag into an empty folder: nothing that lies about in the working folder gets into the programs. Only this one commit, as in the workflow.
func (r *releaser) clone(dir string) error {
	here, err := filepath.Abs(".")
	if err != nil {
		return err
	}
	_, err = r.git("-c", "advice.detachedHead=false", "clone", "--quiet", "--depth", "1", "--branch", r.tag, "file:///"+strings.TrimPrefix(filepath.ToSlash(here), "/"), dir)
	return err
}

// rebuild everything as the workflow does, with the same Go and without settings of this computer that would change the result.
func rebuild(src, tag, toolchain string) error {
	var env []string
	for _, kv := range os.Environ() {
		switch name, _, _ := strings.Cut(kv, "="); strings.ToUpper(name) {
		case "GOFLAGS", "GOEXPERIMENT", "GOAMD64", "GOARM64", "GOOS", "GOARCH", "GOWORK", "GOFIPS140", "CGO_ENABLED", "GOTOOLCHAIN", "GOENV":
		default:
			env = append(env, kv)
		}
	}
	env = append(env, "GOENV=off", "GOTOOLCHAIN="+toolchain)
	goRun := func(args ...string) error {
		cmd := exec.Command("go", append([]string{"run", "./cmd/build"}, args...)...)
		cmd.Dir, cmd.Env = src, env
		_, err := output(cmd)
		return err
	}
	if err := goRun("-notes", tag); err != nil {
		return err
	}
	// one after the other within a system, but both systems at once: most of the time goes into linking, which uses one processor
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, targets := range []string{"windows-x64,windows-arm64", "macos"} {
		wg.Go(func() { errs[i] = goRun("-target", targets, "-package", "-version", tag) })
	}
	wg.Wait()
	return errors.Join(errs...)
}

// compareAll returns the check sums of their files if each is the same as ours.
func compareAll(theirs, ours string) (map[string]string, error) {
	list, errs := make([]string, len(files)), make([]error, len(files))
	var wg sync.WaitGroup
	for i, f := range files {
		wg.Go(func() {
			if errs[i] = compare(filepath.Join(theirs, f.name), filepath.Join(ours, f.name)); errs[i] == nil {
				list[i], errs[i] = sumOf(filepath.Join(theirs, f.name))
			}
			if errs[i] != nil {
				errs[i] = fmt.Errorf("%s: %w", f.name, errs[i])
			}
		})
	}
	wg.Wait()
	sums := map[string]string{}
	for i, f := range files {
		if errs[i] == nil {
			sums[f.name] = list[i]
			fmt.Printf("  stimmt  %s\n", f.name)
		}
	}
	return sums, errors.Join(errs...)
}

// sign what check has seen, and publish it.
func (r *releaser) sign(secret string) error {
	manifest, err := os.ReadFile(r.manifestFile())
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("erst prüfen: go run ./cmd/release check %s", r.tag)
	} else if err != nil {
		return err
	}
	key, err := secretKey(secret)
	if err != nil {
		return err
	}
	previous, err := r.accepted(key)
	if err != nil {
		return err
	}
	signed := update.Sign(manifest, key)
	rel, err := r.find()
	if err != nil {
		return err
	}
	if !rel.Draft {
		return fmt.Errorf("%s ist schon veröffentlicht", r.tag)
	}
	if err := unchanged(rel, manifest, nil); err != nil {
		return err
	}
	file := filepath.Join(r.dir, update.SignatureAsset)
	if err := os.WriteFile(file, signed, 0o644); err != nil {
		return err
	}
	if _, err := r.gh("release", "upload", r.tag, file+"#Signature, checked by the updates ("+update.SignatureAsset+")", "--clobber", "--repo", repo); err != nil {
		return err
	}
	// Once more, now with the signature: what is published is what was signed
	if rel, err = r.find(); err != nil {
		return err
	}
	if err := unchanged(rel, manifest, signed); err != nil {
		return err
	}
	out, err := r.gh("api", "--method", "PATCH", fmt.Sprintf("repos/%s/releases/%d", repo, rel.ID), "-F", "draft=false", "-f", "make_latest=true")
	if err != nil {
		return err
	}
	if err := json.Unmarshal(out, rel); err != nil || rel.Draft || rel.Tag != r.tag {
		return fmt.Errorf("GitHub hat %s nicht veröffentlicht (%v)", r.tag, err)
	}
	fmt.Printf("%s ist unterschrieben und veröffentlicht: %s\n", r.tag, rel.Page)
	if previous != "" {
		fmt.Printf("Installationen ab %s nehmen es an.\n", previous)
	}
	return nil
}

// accepted: would the programs that are out there take this signature? They know the keys of the release before, so that decides, not what the
// repository says today. previous is that release, empty if it has no keys yet.
func (r *releaser) accepted(key ed25519.PrivateKey) (previous string, err error) {
	out, err := r.gh("api", "repos/"+repo+"/releases/latest")
	if err != nil {
		return "", err
	}
	var latest ghRelease
	if err := json.Unmarshal(out, &latest); err != nil {
		return "", err
	}
	if !update.IsRelease(latest.Tag) || update.Compare(r.tag, latest.Tag) <= 0 {
		return "", fmt.Errorf("%s ist nicht neuer als das veröffentlichte %s", r.tag, latest.Tag)
	}
	own, err := r.keysAt(r.tag)
	if err != nil {
		return "", err
	}
	if len(own) < 2 {
		return "", fmt.Errorf("%s hat keine zwei Schlüssel eingebaut (%s)", r.tag, update.KeyFile)
	}
	if nameOf(key, own) == "" {
		return "", fmt.Errorf("mit diesem Schlüssel darf %s nicht unterschrieben werden, er steht dort nicht in %s", r.tag, update.KeyFile)
	}
	before, err := r.keysAt(latest.Tag)
	if err != nil {
		return "", err
	}
	if len(before) == 0 { // 1.0.0 and 1.0.1
		return "", nil
	}
	if nameOf(key, before) == "" {
		return "", fmt.Errorf("Installationen mit %s kennen diesen Schlüssel nicht und würden %s ablehnen", latest.Tag, r.tag)
	}
	return latest.Tag, nil
}

func (r *releaser) keysAt(tag string) ([]update.Key, error) {
	list, err := r.git("ls-tree", "--name-only", "refs/tags/"+tag, update.KeyFile)
	if err != nil || list == "" {
		return nil, err
	}
	text, err := r.git("show", "refs/tags/"+tag+":"+update.KeyFile)
	if err != nil {
		return nil, err
	}
	return update.ParseKeys(text)
}

// unchanged: the files on GitHub are still those of the manifest, and the signature, if there is to be one, is ours.
func unchanged(rel *ghRelease, manifest, signature []byte) error {
	if err := complete(rel); err != nil {
		return err
	}
	sums := map[string]string{}
	for _, a := range rel.Assets {
		if a.Name == update.SignatureAsset {
			if signature != nil && a.Digest != "sha256:"+hash(signature) {
				return errors.New("die Unterschrift auf GitHub ist nicht die eben gemachte")
			}
			signature = nil
			continue
		}
		sums[a.Name] = strings.TrimPrefix(a.Digest, "sha256:")
	}
	if signature != nil {
		return errors.New("die Unterschrift ist nicht auf GitHub angekommen")
	}
	if !bytes.Equal(update.Manifest(rel.Tag, sums), manifest) {
		return fmt.Errorf("die Dateien auf GitHub sind nicht mehr die geprüften: go run ./cmd/release check %s", rel.Tag)
	}
	return nil
}
