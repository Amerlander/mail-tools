package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"mail-tools/internal/lang"
	"mail-tools/internal/server"
)

// umzugStarten (--umzug): the real program, just downloaded. It lies alone in Downloads of an invented user's folder (dir) and
// starts as if double-clicked, with its symbol in the notification area; the offer to move, the new folder and the entry in the
// start menu stay within dir, and the start with Windows cannot be switched on. It runs on after this command has ended.
func umzugStarten(dir string, port int, token string, language lang.Language) error {
	if runtime.GOOS != "windows" {
		return errors.New("--umzug gibt es nur unter Windows")
	}
	os.Remove(filepath.Join(dir, "MAIL")) // empty, from datenordner: nobody has such a folder yet
	exe := filepath.Join(dir, "Downloads", "mail-tools.exe")
	bau := exec.Command("go", "build", "-o", exe, "mail-tools/cmd/mail-tools")
	bau.Stdout, bau.Stderr = os.Stderr, os.Stderr
	if err := bau.Run(); err != nil {
		return fmt.Errorf("go build: %w", err)
	}
	if err := lang.Choose(filepath.Dir(exe), language); err != nil { // else it is that of the system; so it is after the move, which leaves the file behind
		return err
	}
	ln, err := server.ListenNear(port)
	if err != nil {
		return err
	}
	port = ln.Port()
	ln.Close()

	url, err := wieDoppelklick(context.Background(), exe, dir, port, token)
	if err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, "Ordner des erfundenen Benutzers:", dir)
	fmt.Fprintln(os.Stderr, "Beenden über das Symbol in der Taskleiste. Danach startet es der Eintrag in", filepath.Join(dir, "Startmenü"))
	fmt.Println("Demo läuft:", url)
	return nil
}

// wieDoppelklick starts a built program as if double-clicked, for the invented user whose folder is user, and waits until it
// answers. It does not end together with this command.
func wieDoppelklick(ctx context.Context, exe, user string, port int, token string, env ...string) (url string, err error) {
	cmd := exec.Command(exe)
	cmd.Dir = filepath.Dir(exe)
	cmd.Env = append(slices.DeleteFunc(os.Environ(), func(kv string) bool {
		return strings.HasPrefix(kv, "MAIL_") || strings.HasPrefix(kv, "IMAP_PASSWORD=")
	}), "MAIL_TOOLS_UMZUG_DEMO="+user, "MAIL_UI_NO_OPEN=1", "MAIL_UI_PORT="+strconv.Itoa(port), "MAIL_UI_TOKEN="+token)
	cmd.Env = append(cmd.Env, env...)
	url = server.PageURL(port, token)
	return url, startAndAnswer(ctx, cmd, url, geduld)
}

// Versions of the download for --download; the one installed is 1.0.0.
var downloads = map[string]string{"neuer": "v1.1.0", "gleich": "v1.0.0", "aelter": "v0.9.0"}

// downloadStarten (--download): the invented user has Mail-Tools 1.0.0 with the demo accounts already (home, a folder in user)
// and has downloaded another version, which is started. running: the installed one runs too, its address is on stderr. Both
// end together with this command.
func downloadStarten(ctx context.Context, user, home, which string, running bool, port int, token string) error {
	if runtime.GOOS != "windows" {
		return errors.New("--download gibt es nur unter Windows")
	}
	installed, download := filepath.Join(home, "mail-tools.exe"), filepath.Join(user, "Downloads", "mail-tools.exe")
	for exe, v := range map[string]string{installed: "v1.0.0", download: downloads[which]} {
		if err := bauen(ctx, exe, v); err != nil {
			return err
		}
	}
	defer instanzBeenden(filepath.Join(home, "state", "mail-tools.json"))
	defer instanzBeenden(filepath.Join(user, "Downloads", "state", "mail-tools.json"))
	env := []string{"MAIL_SORTER_MASTER=" + master, updateNie}
	if running {
		ln, err := server.ListenNear(port + 1)
		if err != nil {
			return err
		}
		ln.Close()
		url, err := wieDoppelklick(ctx, installed, user, ln.Port(), token, env...)
		if err != nil {
			return err
		}
		fmt.Fprintln(os.Stderr, "Das vorhandene Mail-Tools läuft:", url)
	}
	url, err := wieDoppelklick(ctx, download, user, port, token, env...)
	if err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, "Ordner des erfundenen Benutzers:", user)
	fmt.Println("Demo läuft:", url)
	<-ctx.Done()
	return nil
}
