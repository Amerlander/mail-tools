package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"mail-tools/internal/home"
	"mail-tools/internal/lang"
	"mail-tools/internal/server"
	"mail-tools/internal/umzug"
)

// umzugDemoEnv: a folder that stands for the user's folder, with Downloads, Temp, OneDrive and Startmenü in it. For the demo
// (go run ./cmd/demo --umzug): the real start menu and the start with Windows stay untouched.
const umzugDemoEnv = "MAIL_TOOLS_UMZUG_DEMO"

type umzieher struct{ umzug.Mover }

// umzugFuer: the offer to move out of the downloads folder or a temporary one (internal/umzug). nil if the data folder was
// chosen (MAIL_TOOLS_HOME, --home, or files elsewhere) or the program runs with go run.
func umzugFuer(h home.Home, url string, port int, token string) *umzieher {
	exe, err := os.Executable()
	if err != nil {
		return nil
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	elsewhere := slices.ContainsFunc([]string{"MAIL_TOOLS_ACCOUNTS", "MAIL_CORE_VAULT", "MAIL_BACKUP_DIR", "MAIL_SORTER_STATE_DIR"},
		func(k string) bool { return os.Getenv(k) != "" })
	if h.FromEnv || elsewhere || filepath.Dir(exe) != h.Dir {
		return nil
	}
	p := umzug.FindPlaces()
	if d := os.Getenv(umzugDemoEnv); d != "" {
		p = umzug.Places{User: d, Downloads: []string{filepath.Join(d, "Downloads")}, Temp: []string{filepath.Join(d, "Temp")},
			Synced: []string{filepath.Join(d, "OneDrive")}, StartMenu: filepath.Join(d, "Startmenü")}
	}
	return &umzieher{umzug.Mover{Exe: exe, Places: p,
		Running: func(dir string) (string, bool) {
			inst, ok := laufendeInstanz(instanzDatei(dir))
			return inst.URL, ok && inst.URL != url // a file left over from a crash may name the address that this one has now
		},
		Start:   func(exe string) error { return startenUndSehen(nachfolger(exe, port, token), filepath.Dir(exe)) },
		Restart: neuStartenLassen,
		Moved:   func(string) error { return nil },
	}}
}

var neuStartenFrist = 45 * time.Second

// neuStartenLassen: the program file of the Mail-Tools at this address was replaced. It would notice by itself, but change
// over only once nobody has used it for minutes; asked to, it does so as soon as nothing runs. Ends when the page can be
// opened: the new version answers, or the old one says what it is waiting for.
func neuStartenLassen(url string) error {
	base, token, _ := strings.Cut(url, "/?token=")
	port, _ := strconv.Atoi(base[strings.LastIndex(base, ":")+1:])
	client := http.Client{Timeout: 3 * time.Second}
	ask := func(method, path string) (st struct {
		Neu      bool   `json:"neu"`
		Neustart string `json:"neustart"`
	}, status int) { // 0: no answer
		req, err := http.NewRequest(method, base+path, nil)
		if err != nil {
			return st, 0
		}
		req.AddCookie(server.Cookie(port, token))
		req.AddCookie(&http.Cookie{Name: server.CookieBefore, Value: token}) // the running one may be older
		req.Header.Set("X-Mail-Abfrage", "1")                                // nobody is using that page
		res, err := client.Do(req)
		if err != nil {
			return st, 0
		}
		defer res.Body.Close()
		json.NewDecoder(res.Body).Decode(&st)
		return st, res.StatusCode
	}
	ask("POST", "/api/neustart") // refused: it runs on, and what it says next is enough
	busy := time.Now().Add(2 * time.Second)
	for end := time.Now().Add(neuStartenFrist); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
		st, status := ask("GET", "/api/fassung")
		if status != 0 && (!st.Neu || st.Neustart == "" || st.Neustart == "wartet" && time.Now().After(busy)) {
			return nil
		}
	}
	return lang.Error("es antwortet nicht")
}

// aufraeumen: as long as the place is undecided or was left, nothing but the program file stays there.
func (u *umzieher) aufraeumen() {
	if u.Open() {
		os.Remove(filepath.Join(filepath.Dir(u.Exe), "state")) // only if it is empty
	}
}

// startenUndSehen starts the program and sees that it stays. It works in its own folder, so that the old one can be deleted.
func startenUndSehen(cmd *exec.Cmd, dir string) error {
	cmd.Dir = dir
	if err := cmd.Start(); err != nil {
		return err
	}
	ende := make(chan error, 1)
	go func() { ende <- cmd.Wait() }()
	select {
	case err := <-ende:
		return lang.Errorf("es endet gleich wieder (%s)", strings.TrimSpace(fmt.Sprint(err)))
	case <-time.After(1500 * time.Millisecond): // it waits for the port of this one
		return nil
	}
}
