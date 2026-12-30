package main

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"mail-tools/internal/update"
)

// updateStarten (--update): the real program in version 1.0.0 with the demo accounts, in place of the interface within this
// process, and a server that answers like GitHub: 1.1.0 is out, and once that runs and looks a second time, 1.2.0. Both are signed, with a key
// that only this demo knows. The 1.3.0 that 1.2.0 then finds is not: somebody else has published it, and it is refused. Updates do
// not install themselves at first, so that the offer can be seen. The program ends together with this command.
func updateStarten(ctx context.Context, dir string, port int, url string) error {
	if runtime.GOOS != "windows" {
		return errors.New("--update gibt es nur unter Windows")
	}
	versions := []string{"v1.0.0", "v1.1.0", "v1.2.0"}
	releases := filepath.Join(dir, "releases")
	exe := filepath.Join(dir, "mail-tools.exe")
	files := map[string]string{versions[0]: exe}
	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		return err
	}
	key := update.MainKey + " " + base64.StdEncoding.EncodeToString(public)
	var wg sync.WaitGroup
	errs := make([]error, len(versions))
	for i, v := range versions {
		if i > 0 {
			files[v] = filepath.Join(releases, v+".exe")
		}
		wg.Add(1)
		go func(out string) {
			defer wg.Done()
			errs[i] = bauen(ctx, out, v, "-X", "'main.demoKeys="+key+"'")
		}(files[v])
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		return err
	}
	files[forged] = files["v1.2.0"]
	github, err := releaseServer(files, private)
	if err != nil {
		return err
	}
	defer github.Close()
	if err := os.WriteFile(filepath.Join(dir, "update.json"), []byte("{\n  \"auto\": false\n}\n"), 0o644); err != nil {
		return err
	}

	cmd := exec.Command(exe) // MAIL_TOOLS_HOME and the rest are set already
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "MAIL_TOOLS_UPDATE_URL="+github.URL+"/latest", "MAIL_UI_PORT="+strconv.Itoa(port))
	if err := startAndAnswer(ctx, cmd, url, geduld); err != nil {
		return err
	}
	defer instanzBeenden(filepath.Join(dir, "state", "mail-tools.json"))
	fmt.Fprintln(os.Stderr, "Version 1.1.0 wird angeboten; „Jetzt suchen“ findet danach 1.2.0 und zuletzt eine gefälschte 1.3.0. Beenden mit Strg+C.")
	fmt.Println("Demo läuft:", url)
	<-ctx.Done()
	return nil
}

// updateNie: nobody answers there, so that a program with a version does not ask the real GitHub.
const updateNie = "MAIL_TOOLS_UPDATE_URL=http://127.0.0.1:9/"

// forged is the release that the owner of the keys did not sign.
const forged = "v1.3.0"

// bauen builds the program as the release with this version, with more flags for the linker.
func bauen(ctx context.Context, out, version string, more ...string) error {
	flags := append([]string{"-s -w -X main.stamp=" + update.Stamp(version)}, more...)
	build := exec.CommandContext(ctx, "go", "build", "-ldflags", strings.Join(flags, " "), "-o", out, "mail-tools/cmd/mail-tools")
	build.Stdout, build.Stderr = os.Stderr, os.Stderr
	if err := build.Run(); err != nil {
		return fmt.Errorf("go build: %w", err)
	}
	return nil
}

// releaseServer answers like GitHub's API for the newest release and hands out its signature and its file, slowly enough to be watched.
func releaseServer(files map[string]string, key ed25519.PrivateKey) (*httptest.Server, error) {
	_, stranger, err := ed25519.GenerateKey(nil)
	if err != nil {
		return nil, err
	}
	signatures := map[string][]byte{}
	for v, path := range files {
		b, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		sum := sha256.Sum256(b)
		by := key
		if v == forged {
			by = stranger
		}
		signatures[v] = update.Sign(update.Manifest(v, map[string]string{update.Asset(runtime.GOARCH): hex.EncodeToString(sum[:])}), by)
	}
	var again, last atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("GET /latest", func(w http.ResponseWriter, r *http.Request) {
		v := "v1.1.0"
		switch a := r.UserAgent(); {
		case strings.HasSuffix(a, "v1.2.0") && last.Add(1) > 1:
			v = forged
		case strings.HasSuffix(a, "v1.2.0"), strings.HasSuffix(a, "v1.1.0") && again.Add(1) > 1:
			v = "v1.2.0"
		}
		fi, err := os.Stat(files[v])
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"tag_name": v, "html_url": "https://github.com/Amerlander/mail-tools/releases/tag/" + v,
			"assets": []any{
				map[string]any{"name": update.Asset(runtime.GOARCH), "size": fi.Size(), "browser_download_url": "http://" + r.Host + "/download/" + v},
				map[string]any{"name": update.SignatureAsset, "browser_download_url": "http://" + r.Host + "/signature/" + v}}})
	})
	mux.HandleFunc("GET /signature/{version}", func(w http.ResponseWriter, r *http.Request) {
		w.Write(signatures[r.PathValue("version")])
	})
	mux.HandleFunc("GET /download/{version}", func(w http.ResponseWriter, r *http.Request) {
		f, err := os.Open(files[r.PathValue("version")])
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer f.Close()
		for { // about 5 seconds for 25 MB
			if _, err := io.CopyN(w, f, 1<<20); err != nil {
				return
			}
			time.Sleep(180 * time.Millisecond)
		}
	})
	return httptest.NewServer(mux), nil
}

// instanzBeenden ends the program that uses the data folder now: after an update it is no longer the one started here.
func instanzBeenden(file string) {
	var inst struct {
		PID int `json:"pid"`
	}
	if b, err := os.ReadFile(file); err != nil || json.Unmarshal(b, &inst) != nil || inst.PID == 0 {
		return
	}
	if p, err := os.FindProcess(inst.PID); err == nil {
		p.Kill()
	}
}
