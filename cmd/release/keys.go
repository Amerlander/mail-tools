package main

import (
	"bufio"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strings"

	"golang.org/x/term"

	"mail-tools/internal/update"
)

// keyEnv is where sign and key find the secret key: in the environment, put there by the vault that asks for Windows Hello.
const keyEnv = "MAIL_TOOLS_RELEASE_KEY"

// The written form of a secret key can be copied by hand: 14 groups of 4 letters or digits, none of which look alike, with a check sum that finds a
// slip of the pen.

const checkLen = 3

func written(key ed25519.PrivateKey) string {
	seed := key.Seed()
	text := base32.StdEncoding.EncodeToString(append(seed, checkSum(seed)...))
	var groups []string
	for ; text != ""; text = text[4:] {
		groups = append(groups, text[:4])
	}
	return strings.Join(groups, "-")
}

func checkSum(seed []byte) []byte {
	sum := sha256.Sum256(append([]byte("mail-tools release key\x00"), seed...))
	return sum[:checkLen]
}

// readKey never says what it was given: that may be in a log.
func readKey(text string) (ed25519.PrivateKey, error) {
	text = strings.NewReplacer("-", "", " ", "", "\t", "", "\r", "", "\n", "", "0", "O", "1", "I", "8", "B").Replace(strings.ToUpper(text))
	b, err := base32.StdEncoding.DecodeString(text)
	if err != nil || len(b) != ed25519.SeedSize+checkLen || subtle.ConstantTimeCompare(b[ed25519.SeedSize:], checkSum(b[:ed25519.SeedSize])) != 1 {
		return nil, errors.New("das ist kein Schlüssel oder er ist falsch abgeschrieben (14 Gruppen aus 4 Zeichen)")
	}
	return ed25519.NewKeyFromSeed(b[:ed25519.SeedSize]), nil
}

func public(key ed25519.PrivateKey) ed25519.PublicKey { return key.Public().(ed25519.PublicKey) }

// nameOf the key in a list, empty if it is not there.
func nameOf(key ed25519.PrivateKey, keys []update.Key) string {
	for _, k := range keys {
		if k.Public.Equal(public(key)) {
			return k.Name
		}
	}
	return ""
}

func isTerminal() bool {
	return term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd()))
}

// secretKey from the environment, or else typed in without being shown.
func secretKey(secret string) (ed25519.PrivateKey, error) {
	if secret == "" {
		if !isTerminal() {
			return nil, fmt.Errorf("%s ist leer, und hier lässt sich der Schlüssel nicht eingeben", keyEnv)
		}
		return askKey("Schlüssel (bleibt unsichtbar): ")
	}
	return readKey(secret)
}

func askKey(prompt string) (ed25519.PrivateKey, error) {
	fmt.Print(prompt)
	b, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Println()
	if err != nil {
		return nil, err
	}
	return readKey(string(b))
}

func whichKey(secret string) error {
	key, err := secretKey(secret)
	if err != nil {
		return err
	}
	keys, err := keysInFile()
	if err != nil {
		return err
	}
	switch nameOf(key, keys) {
	case update.MainKey:
		fmt.Println("Das ist der Hauptschlüssel (main), mit dem Releases unterschrieben werden.")
	case update.SpareKey:
		fmt.Println("Das ist der Ersatzschlüssel (spare).")
	default:
		return fmt.Errorf("der Schlüssel ist richtig geschrieben, steht aber nicht in %s", update.KeyFile)
	}
	return nil
}

func keysInFile() ([]update.Key, error) {
	b, err := os.ReadFile(update.KeyFile)
	if err != nil {
		return nil, err
	}
	return update.ParseKeys(string(b))
}

// nextKeys: which keys stay, under which name, and which are to be made. A program knows only the two keys it was built with. So when the main key is
// gone, the spare one, which every installation knows, takes its place, and only the new spare one is unknown to those that skip a few releases.
func nextKeys(have []update.Key, lost string) (stay []update.Key, make []string, err error) {
	if (len(have) == 0) != (lost == "") {
		if lost != "" {
			return nil, nil, errors.New("es gibt noch keine Schlüssel (ohne -lost legt der Befehl sie an)")
		}
		return nil, nil, errors.New("es gibt schon Schlüssel; ist einer verloren oder gestohlen: -lost main oder -lost spare")
	}
	if lost == "" {
		return nil, []string{update.MainKey, update.SpareKey}, nil
	}
	if lost != update.MainKey && lost != update.SpareKey {
		return nil, nil, errors.New("-lost main oder -lost spare")
	}
	for _, k := range have {
		if k.Name != lost {
			stay = append(stay, update.Key{Name: update.MainKey, Public: k.Public})
		}
	}
	if len(stay) != 1 {
		return nil, nil, fmt.Errorf("in %s steht kein anderer Schlüssel, der bleiben könnte", update.KeyFile)
	}
	return stay, []string{update.SpareKey}, nil
}

const alternateScreen, normalScreen = "\x1b[?1049h\x1b[2J\x1b[H", "\x1b[2J\x1b[?1049l"

// newKeys shows each new key once, has it typed in again from its backup, and only then writes the public halves into the repository.
func newKeys(lost string) error {
	have, err := keysInFile()
	if err != nil {
		return err
	}
	keys, names, err := nextKeys(have, lost)
	if err != nil {
		return err
	}
	if !isTerminal() { // an agent, a pipe, a log: whatever is shown there is kept somewhere
		return errors.New("Schlüssel zeigt dieser Befehl nur in einem eigenen Terminal, in dem ein Mensch sitzt (Windows Terminal oder PowerShell, nicht Git Bash)")
	}
	restore, err := enableScreens()
	if err != nil {
		return fmt.Errorf("dieses Terminal kann den Schlüssel nicht wieder verbergen, bitte Windows Terminal nehmen: %w", err)
	}
	defer restore()
	stop := make(chan os.Signal, 1) // Ctrl+C must not leave the key on the screen
	signal.Notify(stop, os.Interrupt)
	go func() {
		<-stop
		fmt.Print(normalScreen)
		restore()
		fmt.Println("Abgebrochen, nichts gespeichert.")
		os.Exit(1)
	}()
	for _, name := range names {
		_, key, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return err
		}
		if err := handOver(name, key); err != nil {
			return err
		}
		keys = append(keys, update.Key{Name: name, Public: public(key)})
	}
	if err := writeKeys(keys); err != nil {
		return err
	}
	fmt.Printf("Fertig. Die öffentlichen Hälften stehen in %s und gehören in den nächsten Commit.\n", update.KeyFile)
	return nil
}

var keyTexts = map[string]string{
	update.MainKey: `HAUPTSCHLÜSSEL (main): Mit ihm wird jedes Release unterschrieben.

Er gehört an drei Stellen:
  1. auf Papier oder einen USB-Stick, zu Hause aufbewahrt
  2. in den Passwortmanager
  3. in den Geheimnis-Tresor dieses Computers (danach, in einem zweiten Fenster):
     claude-secrets setup secret mail-tools-release ` + keyEnv,
	update.SpareKey: `ERSATZSCHLÜSSEL (spare): nur für den Tag, an dem der Hauptschlüssel verloren oder gestohlen ist.

Er gehört auf Papier oder einen USB-Stick, getrennt vom Hauptschlüssel aufbewahrt,
und weder in den Tresor noch auf diesen Computer.`,
}

func handOver(name string, key ed25519.PrivateKey) error {
	fmt.Print(alternateScreen) // a screen of its own, which leaves nothing in the history of the window
	defer fmt.Print(normalScreen)
	fmt.Printf("%s\n\n    %s\n\nNur Buchstaben und die Ziffern 2 bis 7. Kein Foto und kein Bildschirmfoto davon machen.\n", keyTexts[name], written(key))
	fmt.Print("\nWenn er gesichert ist: Enter. Danach verschwindet er und kommt nie wieder.")
	if _, err := bufio.NewReader(os.Stdin).ReadString('\n'); err != nil {
		return err
	}
	for {
		fmt.Print("\x1b[2J\x1b[H")
		again, err := askKey("Zur Probe aus der Sicherung eingeben (bleibt unsichtbar, Strg+C bricht ab):\n")
		if err == nil && again.Equal(key) {
			return nil
		}
		if err == nil {
			err = errors.New("das ist ein anderer Schlüssel")
		}
		fmt.Printf("%v\nEnter zeigt ihn noch einmal.", err)
		if _, err := bufio.NewReader(os.Stdin).ReadString('\n'); err != nil {
			return err
		}
		fmt.Printf("\x1b[2J\x1b[H%s\n\n    %s\n\nEnter, wenn die Sicherung stimmt.", keyTexts[name], written(key))
		if _, err := bufio.NewReader(os.Stdin).ReadString('\n'); err != nil {
			return err
		}
	}
}

// writeKeys keeps the remarks at the top of the file.
func writeKeys(keys []update.Key) error {
	b, err := os.ReadFile(update.KeyFile)
	if err != nil {
		return err
	}
	var out strings.Builder
	for line := range strings.Lines(string(b)) {
		if strings.HasPrefix(line, "#") {
			out.WriteString(line)
		}
	}
	for _, k := range keys {
		fmt.Fprintf(&out, "%s %s\n", k.Name, base64.StdEncoding.EncodeToString(k.Public))
	}
	return os.WriteFile(update.KeyFile, []byte(out.String()), 0o644)
}
