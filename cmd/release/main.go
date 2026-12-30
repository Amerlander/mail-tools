// release: publishes what the workflow has built for a tag, signed with the key that only the owner of Mail-Tools has. An installed Mail-Tools takes
// nothing else (internal/update/sign.go). Runs on the owner's computer, in the main checkout, and needs gh, signed in.
//
//	go run ./cmd/release check v1.2.3   # is the draft on GitHub really made from the tag here? Builds everything anew and compares; needs no key
//	go run ./cmd/release sign v1.2.3    # signs what check has seen, adds the signature to the draft and publishes it
//	go run ./cmd/release keys           # makes the two keys, once; only in a terminal, since it shows them
//	go run ./cmd/release keys -lost main|spare   # when one is lost or stolen
//	go run ./cmd/release key            # which key is this? To try out a backup
//
// sign and key take the secret key from the environment (keyEnv), where the vault of the computer puts it after Windows Hello, or ask for it. No command
// writes it into a file or a log, and none hands it on to another program.
//
// The whole way, and what it does not protect: docs/program.md „Releases und Updates“.
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"mail-tools/internal/update"
)

func main() {
	secret := os.Getenv(keyEnv)
	os.Unsetenv(keyEnv) // before anything else is started: git, go and gh have no business with it
	if err := run(secret, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "Fehler:", err)
		os.Exit(1)
	}
}

func run(secret string, args []string) error {
	usage := errors.New("go run ./cmd/release check|sign v1.2.3, oder keys [-lost main|spare], oder key")
	if len(args) == 0 {
		return usage
	}
	if _, err := os.Stat("go.mod"); err != nil {
		return errors.New("im Wurzelordner starten (go run ./cmd/release)")
	}
	switch command, rest := args[0], args[1:]; command {
	case "check", "sign":
		if len(rest) != 1 || !update.IsRelease(rest[0]) {
			return usage
		}
		r := &releaser{gh: gh, git: git, dir: filepath.Join("dist", "release", rest[0]), tag: rest[0]}
		if command == "check" {
			return r.check()
		}
		return r.sign(secret)
	case "keys":
		fl := flag.NewFlagSet("keys", flag.ExitOnError)
		lost := fl.String("lost", "", "welcher Schlüssel verloren oder gestohlen ist: main oder spare")
		fl.Parse(rest)
		return newKeys(*lost)
	case "key":
		return whichKey(secret)
	}
	return usage
}

// output of a program; if it fails, what it had to say is in the error.
func output(cmd *exec.Cmd) ([]byte, error) {
	out, err := cmd.Output()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return out, fmt.Errorf("%s: %w\n%s", strings.Join(cmd.Args[:min(3, len(cmd.Args))], " "), err, strings.TrimSpace(string(exit.Stderr)))
	}
	return out, err
}

func git(args ...string) (string, error) {
	out, err := output(exec.Command("git", args...))
	return strings.TrimSpace(string(out)), err
}

func gh(args ...string) ([]byte, error) { return output(exec.Command("gh", args...)) }
