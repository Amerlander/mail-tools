// Package vault ist der Passwort-Tresor fuer IMAP-Passwoerter, Datei vault.json im Datenordner (nicht im Git),
// portiert aus der frueheren Node-Fassung; eine dort angelegte vault.json bleibt lesbar.
//
// Modi, beim Anlegen gewaehlt:
//
//   - hello:  Schluessel in Windows Hello (TPM). Jeder Start loest eine Hello-Abfrage aus (PIN/Biometrie); ohne sie
//     kann kein Programm entschluesseln. AES-Schluessel = SHA-256 der Hello-Signatur ueber eine feste Challenge.
//
//   - master: AES-256-GCM, Schluessel per scrypt aus einem Master-Passwort. Es wird einmal pro Programmstart abgefragt.
//
//   - dpapi:  Windows-DPAPI (an das Windows-Benutzerkonto gebunden), keine Abfrage, entsperrt mit der Anmeldung.
//
//   - keychain, touchid: the key lies in the keychain of macOS (keychain.go).
//
// Hello und DPAPI gibt es nur unter Windows, keychain und touchid nur auf dem Mac; unter Linux bleibt nur master.
// Klartext-Passwoerter stehen nie in einer Datei.
package vault

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"golang.org/x/crypto/scrypt"
	"golang.org/x/term"

	"mail-tools/internal/jsonx"
	"mail-tools/internal/lang"
)

// scrypt wie in Node: N=2^15, r=8, p=1, Schluessel 32 Byte
const (
	scryptN = 1 << 15
	scryptR = 8
	scryptP = 1
)

// newKeyName: every new vault has a key of its own in Windows Hello. Up to now all of them shared „mail-core“, and creating
// a second vault for the same Windows user replaced the key of the first, whose passwords were lost with it.
func newKeyName() (string, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return fmt.Sprintf("mail-tools-%x", b), nil
}

// ErrExists is what Init says of a vault that is there already (errors.Is): it stays as it is.
var ErrExists = lang.Error("vault.json existiert schon (zum Neuanlegen die Datei loeschen)")

// Why Windows Hello gave no signature (errors.Is), as far as it matters for what to do next
var (
	ErrHelloMissing  = lang.Error("Windows Hello ist nicht eingerichtet")
	ErrHelloCanceled = lang.Error("Windows Hello abgebrochen")
)

type helloError struct {
	msg   string
	cause error // one of the two above, or nil
}

func (e *helloError) Error() string { return e.msg }
func (e *helloError) Unwrap() error { return e.cause }

// newHelloError: detail is what hello-key.ps1 said.
func newHelloError(detail string) error {
	e := &helloError{msg: "Windows-Hello-Abfrage fehlgeschlagen"}
	if detail == "" {
		return e
	}
	e.msg += ": " + detail
	switch {
	case strings.Contains(detail, "nicht eingerichtet"):
		e.cause = ErrHelloMissing
	case strings.Contains(detail, "UserCanceled"), strings.Contains(detail, "UserPrefersPassword"):
		e.cause = ErrHelloCanceled
	}
	return e
}

// Vault ist eine Tresordatei.
type Vault struct {
	File string

	// Prompt fragt das Master-Passwort ab (Standard: Konsole, Eingabe verdeckt). MAIL_SORTER_MASTER geht vor.
	Prompt func(question string) (string, error)
	// HelloSign liefert die Hello-Signatur (base64) ueber challenge; create legt den Schluessel neu an.
	// Standard: hello-key.ps1 ueber powershell.exe.
	HelloSign func(challenge string, create bool, keyName string) (string, error)
	// HelloCheck: is Windows Hello set up for this user? It asks for nothing. Standard: hello-check.ps1.
	HelloCheck func() (bool, error)
	// DPAPI verschluesselt (encrypt) oder entschluesselt einen Wert. Standard: PowerShell wie in Node.
	DPAPI func(encrypt bool, input string) (string, error)
	// Keys keeps the key of the modes keychain and touchid. Default: the keychain of macOS.
	Keys KeyStore
	// Front brings the window of Windows Hello before all others; false: there is none, or Windows did not allow it. Default: frontPrompt.
	Front func() bool

	// Two locks, so that nobody who only wants to know which accounts there are waits for an answer of the owner:
	// opening is held by whoever opens the vault, for as long as the question is on the screen; mu guards the file and what
	// follows, and only ever for a moment. Take opening before mu.
	opening  sync.Mutex
	mu       sync.Mutex
	key      []byte    // entsperrter Schluessel (hello, master), gilt bis zum Programmende
	question *Question // the vault is being opened just now
}

// Question is what the owner is being asked, so that the vault can be opened.
type Question struct {
	Mode  string    // of the vault: hello, touchid, keychain, master
	Since time.Time // when opening it began; the window comes a moment later, and in mode keychain mostly none does
}

// Question: the vault waits for an answer of the owner; nil if it does not. It never waits itself.
func (v *Vault) Question() *Question {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.question == nil {
		return nil
	}
	q := *v.question
	return &q
}

// ToFront brings the open question before all other windows, which only works with Windows Hello.
func (v *Vault) ToFront() bool {
	if q := v.Question(); q == nil || q.Mode != "hello" {
		return false
	}
	if v.Front != nil {
		return v.Front()
	}
	return frontPrompt()
}

// asks runs fn, which brings up a question and returns the key, and keeps that key. Call it with opening held.
func (v *Vault) asks(mode string, fn func() ([]byte, error)) ([]byte, error) {
	v.mu.Lock()
	v.question = &Question{Mode: mode, Since: time.Now()}
	v.mu.Unlock()
	var key []byte
	defer func() {
		v.mu.Lock()
		defer v.mu.Unlock()
		v.question = nil
		if key != nil {
			v.key = key
		}
	}()
	k, err := fn()
	if err == nil {
		key = k
	}
	return key, err
}

func (v *Vault) openKey() []byte {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.key
}

// snapshot reads the file.
func (v *Vault) snapshot() (*jsonx.Object, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.read()
}

// Open: <home>/vault.json, ueberschreibbar mit MAIL_CORE_VAULT.
func Open(home string) *Vault {
	file := os.Getenv("MAIL_CORE_VAULT")
	if file == "" {
		file = filepath.Join(home, "vault.json")
	}
	return &Vault{File: file}
}

// --- Datei

func (v *Vault) read() (*jsonx.Object, error) {
	b, err := os.ReadFile(v.File)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	val, err := jsonx.Parse(b)
	if err != nil {
		return nil, lang.Errorf("vault.json ist kein gültiges JSON: %v", err)
	}
	o, ok := val.(*jsonx.Object)
	if !ok {
		return nil, lang.Error("vault.json ist kein gültiges JSON-Objekt")
	}
	if o.Obj("entries") == nil {
		o.Set("entries", jsonx.NewObject())
	}
	return o, nil
}

func (v *Vault) write(vault *jsonx.Object) error {
	if err := os.MkdirAll(filepath.Dir(v.File), 0o755); err != nil {
		return err
	}
	b, err := jsonx.Stringify(vault)
	if err != nil {
		return err
	}
	tmp := fmt.Sprintf("%s.%d.tmp", v.File, os.Getpid())
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, v.File)
}

// --- Verschluesselung: AES-256-GCM, iv 12 Byte, Tag getrennt, alles base64

func seal(key []byte, plain string) (*jsonx.Object, error) {
	gcm, err := newGCM(key)
	if err != nil {
		return nil, err
	}
	iv := make([]byte, 12)
	if _, err := rand.Read(iv); err != nil {
		return nil, err
	}
	out := gcm.Seal(nil, iv, []byte(plain), nil)
	data, tag := out[:len(out)-gcm.Overhead()], out[len(out)-gcm.Overhead():]
	enc := base64.StdEncoding.EncodeToString
	return jsonx.NewObject().Set("iv", enc(iv)).Set("tag", enc(tag)).Set("data", enc(data)), nil
}

func open(key []byte, e *jsonx.Object) (string, error) {
	if e == nil {
		return "", lang.Error("Eintrag fehlt")
	}
	dec := func(k string) ([]byte, error) { return base64.StdEncoding.DecodeString(e.Str(k)) }
	iv, err1 := dec("iv")
	tag, err2 := dec("tag")
	data, err3 := dec("data")
	if err := errors.Join(err1, err2, err3); err != nil {
		return "", err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCMWithNonceSize(block, len(iv))
	if err != nil {
		return "", err
	}
	plain, err := gcm.Open(nil, iv, append(data, tag...), nil)
	return string(plain), err
}

func newGCM(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func deriveKey(master, saltB64 string) ([]byte, error) {
	salt, err := base64.StdEncoding.DecodeString(saltB64)
	if err != nil {
		return nil, err
	}
	return scrypt.Key([]byte(master), salt, scryptN, scryptR, scryptP, 32)
}

func helloKey(sig string) ([]byte, error) {
	b, err := base64.StdEncoding.DecodeString(sig)
	if err != nil {
		return nil, err
	}
	h := sha256.Sum256(b)
	return h[:], nil
}

// --- Schluessel

// masterKey: the key of the open vault; else it is opened, which may ask the owner. Whoever comes meanwhile waits for the same answer.
func (v *Vault) masterKey(vault *jsonx.Object) ([]byte, error) {
	if key := v.openKey(); key != nil {
		return key, nil
	}
	v.opening.Lock()
	defer v.opening.Unlock()
	if key := v.openKey(); key != nil {
		return key, nil
	}
	return v.asks(vault.Str("mode"), func() ([]byte, error) { return v.unlock(vault) })
}

func (v *Vault) unlock(vault *jsonx.Object) ([]byte, error) {
	if inKeychain(vault.Str("mode")) {
		return v.keychainKey(vault)
	}
	if vault.Str("mode") == "hello" {
		keyName := vault.Str("keyName")
		if _, ok := vault.Get("keyName"); !ok {
			keyName = "mail-sorter" // Tresore von vor mail-core
		}
		sig, err := v.helloSign(vault.Str("challenge"), false, keyName)
		if err != nil {
			return nil, err
		}
		key, err := helloKey(sig)
		if err != nil {
			return nil, err
		}
		if _, err := open(key, vault.Obj("check")); err != nil {
			return nil, lang.Error("Hello-Schluessel passt nicht zum Tresor (neu angelegt?)")
		}
		return key, nil
	}
	master := os.Getenv("MAIL_SORTER_MASTER")
	if master == "" {
		var err error
		if master, err = v.ask(lang.T("Master-Passwort fuer den Tresor: ")); err != nil {
			return nil, err
		}
	}
	key, err := deriveKey(master, vault.Obj("kdf").Str("salt"))
	if err != nil {
		return nil, err
	}
	if _, err := open(key, vault.Obj("check")); err != nil {
		return nil, lang.Error("Master-Passwort falsch")
	}
	return key, nil
}

// --- Oeffentliche API

// BestMode: how a new vault is protected here, unless the user chooses: with Windows Hello, or with the Windows account
// where Hello is not set up; on a Mac with Touch ID or its password. Elsewhere only the master password is left. It asks the
// user for nothing.
func (v *Vault) BestMode() string {
	check := v.HelloCheck
	if check == nil {
		switch runtime.GOOS {
		case "windows":
		case "darwin":
			return modeTouchID
		default:
			return "master"
		}
		check = helloCheckPowerShell
	}
	if ok, err := check(); err == nil && ok {
		return "hello"
	}
	return "dpapi"
}

// Init legt den Tresor an (mode: hello, dpapi, keychain, touchid, sonst master). Rueckgabe: Meldung fuer die Oberflaeche. The vault is open
// after that: whoever just created it is not asked again for the first password.
func (v *Vault) Init(mode string) (string, error) {
	v.opening.Lock()
	defer v.opening.Unlock()
	existing, err := v.snapshot()
	if err != nil {
		return "", err
	}
	if existing != nil {
		return "", ErrExists
	}
	v.mu.Lock()
	v.key = nil
	v.mu.Unlock()
	if mode == "dpapi" {
		if runtime.GOOS != "windows" {
			return "", lang.Error("DPAPI gibt es nur unter Windows (hier bleibt der Modus master)")
		}
		vault := jsonx.NewObject().Set("version", 1.0).Set("mode", mode).Set("entries", jsonx.NewObject())
		return lang.T("Tresor angelegt (Modus dpapi, an dein Windows-Konto gebunden)."), v.create(vault)
	}
	if mode != "hello" && !inKeychain(mode) {
		mode = "master"
	}
	msg := ""
	_, err = v.asks(mode, func() (key []byte, err error) {
		msg, key, err = v.init(mode)
		return key, err
	})
	return msg, err
}

// create writes the new vault.
func (v *Vault) create(vault *jsonx.Object) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.write(vault)
}

// init makes a vault that has a key: the message for the interface, and the key.
func (v *Vault) init(mode string) (string, []byte, error) {
	switch mode {
	case modeKeychain, modeTouchID:
		return v.initKeychain(mode)
	case "hello":
		c := make([]byte, 32)
		if _, err := rand.Read(c); err != nil {
			return "", nil, err
		}
		challenge := base64.StdEncoding.EncodeToString(c)
		keyName, err := newKeyName()
		if err != nil {
			return "", nil, err
		}
		first, err := v.helloSign(challenge, true, keyName) // legt den Hello-Schluessel an
		if err != nil {
			return "", nil, err
		}
		second, err := v.helloSign(challenge, false, keyName)
		if err != nil {
			return "", nil, err
		}
		if first != second {
			return "", nil, lang.Error("Hello-Signatur ist nicht deterministisch, Modus hello nicht nutzbar")
		}
		key, err := helloKey(first)
		if err != nil {
			return "", nil, err
		}
		check, err := seal(key, "ok")
		if err != nil {
			return "", nil, err
		}
		vault := jsonx.NewObject().Set("version", 1.0).Set("mode", mode).Set("keyName", keyName).
			Set("challenge", challenge).Set("check", check).Set("entries", jsonx.NewObject())
		if err := v.create(vault); err != nil {
			return "", nil, err
		}
		return lang.T("Tresor angelegt (Modus hello, Schluessel in Windows Hello)."), key, nil
	}
	master, err := v.ask(lang.T("Neues Master-Passwort: "))
	if err != nil {
		return "", nil, err
	}
	if len(utf16.Encode([]rune(master))) < 8 { // Laenge wie in JavaScript (UTF-16-Einheiten)
		return "", nil, lang.Error("Master-Passwort mindestens 8 Zeichen")
	}
	again, err := v.ask(lang.T("Wiederholen: "))
	if err != nil {
		return "", nil, err
	}
	if master != again {
		return "", nil, lang.Error("Eingaben stimmen nicht ueberein")
	}
	s := make([]byte, 16)
	if _, err := rand.Read(s); err != nil {
		return "", nil, err
	}
	salt := base64.StdEncoding.EncodeToString(s)
	key, err := deriveKey(master, salt)
	if err != nil {
		return "", nil, err
	}
	check, err := seal(key, "ok")
	if err != nil {
		return "", nil, err
	}
	kdf := jsonx.NewObject().Set("salt", salt).Set("N", float64(scryptN)).Set("r", float64(scryptR)).Set("p", float64(scryptP))
	vault := jsonx.NewObject().Set("version", 1.0).Set("mode", "master").Set("kdf", kdf).Set("check", check).Set("entries", jsonx.NewObject())
	if err := v.create(vault); err != nil {
		return "", nil, err
	}
	return lang.T("Tresor angelegt (Modus master)."), key, nil
}

// Set speichert das Passwort eines Kontos (ersetzt ein vorhandenes).
func (v *Vault) Set(account, password string) error {
	vault, err := v.snapshot()
	if err != nil {
		return err
	}
	if vault == nil {
		return lang.Error("Kein Tresor. Zuerst: node src/index.js vault init")
	}
	var entry *jsonx.Object
	if vault.Str("mode") == "dpapi" {
		blob, err := v.dpapi(true, password)
		if err != nil {
			return err
		}
		entry = jsonx.NewObject().Set("blob", blob)
	} else {
		key, err := v.masterKey(vault)
		if err != nil {
			return err
		}
		if entry, err = seal(key, password); err != nil {
			return err
		}
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if vault, err = v.read(); err != nil { // anew: while the owner was asked, another password may have been saved
		return err
	}
	if vault == nil {
		return lang.Error("Kein Tresor. Zuerst: node src/index.js vault init")
	}
	vault.Obj("entries").Set(account, entry)
	return v.write(vault)
}

// Remove loescht das Passwort eines Kontos.
func (v *Vault) Remove(account string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	vault, err := v.read()
	if err != nil {
		return err
	}
	if _, ok := vault.Obj("entries").Get(account); vault == nil || !ok {
		return lang.Errorf("Kein Eintrag fuer %s", account)
	}
	vault.Obj("entries").Delete(account)
	return v.write(vault)
}

// Info ist der Tresor ohne Geheimnisse.
type Info struct {
	Mode     string   `json:"mode"`
	Accounts []string `json:"accounts"`
}

// List: Modus und Konten mit Passwort, nil ohne Tresor. Entschluesselt nichts (keine Hello-Abfrage). It does not wait for an open question either:
// nearly every page of the interface asks for this.
func (v *Vault) List() (*Info, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	vault, err := v.read()
	if err != nil || vault == nil {
		return nil, err
	}
	accounts := vault.Obj("entries").Keys()
	if accounts == nil {
		accounts = []string{}
	}
	return &Info{Mode: vault.Str("mode"), Accounts: accounts}, nil
}

// WillAsk: which question of the system does the next Get bring up, "Windows Hello" or "Touch ID"? "" for none: the vault is
// open, a question is on the screen already, or it is protected otherwise. It never waits. The keychain of the Mac counts as
// none: it asks only once after an update, and nobody can know that before.
func (v *Vault) WillAsk() string {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.question != nil {
		return ""
	}
	vault, err := v.read()
	if err != nil || vault == nil || v.key != nil {
		return ""
	}
	switch vault.Str("mode") {
	case "hello":
		return "Windows Hello"
	case modeTouchID:
		return "Touch ID"
	}
	return ""
}

// Locked: the next Get asks somebody for something, the system or for the master password, or a question is on the screen already. For what goes on by itself
// in the background and must not bring up a question. It never waits.
func (v *Vault) Locked() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.question != nil {
		return true
	}
	vault, err := v.read()
	if err != nil || vault == nil || v.key != nil {
		return false
	}
	switch mode := vault.Str("mode"); mode {
	case "dpapi":
		return false
	case "hello", modeTouchID:
		return true
	default:
		return !inKeychain(mode) && os.Getenv("MAIL_SORTER_MASTER") == ""
	}
}

// Get liefert das Passwort aus dem Tresor; ok=false, wenn es keinen Tresor oder Eintrag gibt.
func (v *Vault) Get(account string) (password string, ok bool, err error) {
	vault, err := v.snapshot()
	if err != nil || vault == nil {
		return "", false, err
	}
	entry := vault.Obj("entries").Obj(account)
	if entry == nil {
		return "", false, nil
	}
	if vault.Str("mode") == "dpapi" {
		password, err = v.dpapi(false, entry.Str("blob"))
		return password, err == nil, err
	}
	key, err := v.masterKey(vault)
	if err != nil {
		return "", false, err
	}
	password, err = open(key, entry)
	return password, err == nil, err
}

// Missing: Namen aus names, die noch kein Passwort im Tresor haben (ohne Entschluesselung).
func (v *Vault) Missing(names []string) ([]string, error) {
	info, err := v.List()
	if err != nil {
		return nil, err
	}
	have := map[string]bool{}
	if info != nil {
		for _, a := range info.Accounts {
			have[a] = true
		}
	}
	out := []string{}
	for _, n := range names {
		if !have[n] {
			out = append(out, n)
		}
	}
	return out, nil
}

// --- Abfrage, Hello, DPAPI

func (v *Vault) ask(question string) (string, error) {
	if v.Prompt != nil {
		return v.Prompt(question)
	}
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		return "", lang.Error("Master-Passwort: keine Konsole für die Eingabe (MAIL_SORTER_MASTER setzen)")
	}
	fmt.Fprint(os.Stderr, question)
	b, err := term.ReadPassword(fd)
	fmt.Fprintln(os.Stderr)
	return string(b), err
}

func (v *Vault) helloSign(challenge string, create bool, keyName string) (string, error) {
	if v.HelloSign != nil {
		return v.HelloSign(challenge, create, keyName)
	}
	return helloSignPowerShell(challenge, create, keyName)
}

func (v *Vault) dpapi(encrypt bool, input string) (string, error) {
	if v.DPAPI != nil {
		return v.DPAPI(encrypt, input)
	}
	return dpapiPowerShell(encrypt, input)
}

// helloScript fragt Windows Hello nach der Signatur fuer den Tresor (Modus hello).
//
//go:embed hello-key.ps1
var helloScript []byte

//go:embed hello-check.ps1
var helloCheckScript []byte

// scriptFile: an embedded script lies in the temporary folder for powershell -File, named after its content.
func scriptFile(name string, script []byte) (string, error) {
	sum := sha256.Sum256(script)
	p := filepath.Join(os.TempDir(), fmt.Sprintf("mail-tools-%s-%x.ps1", name, sum[:6]))
	if b, err := os.ReadFile(p); err == nil && bytes.Equal(b, script) {
		return p, nil
	}
	tmp := fmt.Sprintf("%s.%d.tmp", p, os.Getpid())
	if err := os.WriteFile(tmp, script, 0o644); err != nil {
		return "", err
	}
	return p, os.Rename(tmp, p)
}

func helloCheckPowerShell() (bool, error) {
	script, err := scriptFile("hello-check", helloCheckScript)
	if err != nil {
		return false, err
	}
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", script)
	cmd.Env = powershellEnv()
	ohneFenster(cmd)
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)) == "yes", err
}

func helloSignPowerShell(challenge string, create bool, keyName string) (string, error) {
	if runtime.GOOS != "windows" {
		return "", lang.Error("Windows Hello gibt es nur unter Windows")
	}
	script, err := scriptFile("hello-key", helloScript)
	if err != nil {
		return "", err
	}
	mode := "open"
	if create {
		mode = "create"
	}
	cmd := exec.Command("powershell.exe", "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", script)
	cmd.Env = powershellEnv("HELLO_MODE="+mode, "HELLO_CHALLENGE="+challenge, "HELLO_KEYNAME="+keyName)
	ohneFenster(cmd)
	var stderr bytes.Buffer
	cmd.Stderr = io.MultiWriter(os.Stderr, &stderr) // ohne Konsole sieht niemand die Ausgabe: auch in die Meldung
	out, err := cmd.Output()
	sig := strings.TrimSpace(string(out))
	if err != nil || sig == "" {
		msg, _, _ := strings.Cut(strings.TrimSpace(stderr.String()), "\n") // erste Zeile der PowerShell-Meldung
		return "", newHelloError(strings.TrimSpace(msg))
	}
	return sig, nil
}

// Umgebung fuer powershell.exe (Windows PowerShell 5.1) ohne PSModulePath: aus pwsh 7 gestartet zeigt die Variable auf
// dessen Module, und 5.1 kann dann Microsoft.PowerShell.Security (ConvertTo-SecureString) nicht laden. Ohne die
// Variable setzt 5.1 seinen eigenen Standard.
func powershellEnv(extra ...string) []string {
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(kv), "PSMODULEPATH=") {
			env = append(env, kv)
		}
	}
	return append(env, extra...)
}

// DPAPI ueber PowerShell wie in Node. Ausgabe als UTF-8, damit Passwoerter mit Umlauten heil ankommen.
func dpapiPowerShell(encrypt bool, input string) (string, error) {
	if runtime.GOOS != "windows" {
		return "", lang.Error("DPAPI gibt es nur unter Windows")
	}
	script := `[Console]::OutputEncoding = [Text.Encoding]::UTF8; `
	if encrypt {
		script += `ConvertFrom-SecureString (ConvertTo-SecureString $env:MS_INPUT -AsPlainText -Force)`
	} else {
		script += `[System.Net.NetworkCredential]::new("", (ConvertTo-SecureString $env:MS_INPUT)).Password`
	}
	cmd := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command", script)
	cmd.Env = powershellEnv("MS_INPUT=" + input)
	ohneFenster(cmd)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", lang.Errorf("DPAPI fehlgeschlagen: %s", strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(string(out)), nil
}
