package vault

import (
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// Die Fake-Hello-Signatur: deterministisch je Schluesselname und Challenge, wie eine echte Hello-Signatur.
// Damit hat die Node-Fassung die Fixtures in testdata/ geschrieben (als Fake-powershell.exe).
func fakeSignature(challenge, keyName string) string {
	h := sha256.Sum256([]byte("fake-hello:" + keyName + ":" + challenge))
	return base64.StdEncoding.EncodeToString(h[:])
}

func fakeHello(challenge string, _ bool, keyName string) (string, error) {
	return fakeSignature(challenge, keyName), nil
}

func answers(t *testing.T, a ...string) func(string) (string, error) {
	return func(q string) (string, error) {
		if len(a) == 0 {
			t.Fatalf("unerwartete Abfrage: %s", q)
		}
		next := a[0]
		a = a[1:]
		return next, nil
	}
}

func newVault(t *testing.T) *Vault {
	t.Setenv("MAIL_SORTER_MASTER", "")
	return &Vault{File: filepath.Join(t.TempDir(), "vault.json"), HelloSign: fakeHello}
}

const umlautPW = "pässwört-€-😀 \"x\"\\"

func TestMasterAnlegenSetzenLesen(t *testing.T) {
	v := newVault(t)
	v.Prompt = answers(t, "geheim-123", "geheim-123") // anlegen, wiederholen; danach ist er offen
	msg, err := v.Init("master")
	must(t, err)
	if msg != "Tresor angelegt (Modus master)." {
		t.Error(msg)
	}
	if _, err := v.Init("master"); err == nil || !strings.Contains(err.Error(), "existiert schon") {
		t.Errorf("zweites Init: %v", err)
	}
	must(t, v.Set("a", umlautPW))
	must(t, v.Set("b", "pw-b"))

	// neuer Prozess: Abfrage des Master-Passworts, einmal
	v2 := &Vault{File: v.File, Prompt: answers(t, "geheim-123")}
	pw, ok, err := v2.Get("a")
	must(t, err)
	if !ok || pw != umlautPW {
		t.Errorf("Get a = %q %v", pw, ok)
	}
	pw, _, _ = v2.Get("b")
	if pw != "pw-b" {
		t.Errorf("Get b = %q", pw)
	}
	if _, ok, _ := v2.Get("fehlt"); ok {
		t.Error("fehlt gefunden")
	}

	v3 := &Vault{File: v.File, Prompt: answers(t, "falsch-falsch")}
	if _, _, err := v3.Get("a"); err == nil || err.Error() != "Master-Passwort falsch" {
		t.Errorf("falsches Passwort: %v", err)
	}
	t.Setenv("MAIL_SORTER_MASTER", "geheim-123")
	v4 := &Vault{File: v.File}
	if pw, _, err := v4.Get("b"); err != nil || pw != "pw-b" {
		t.Errorf("mit MAIL_SORTER_MASTER: %q %v", pw, err)
	}

	info, err := v.List()
	must(t, err)
	if !reflect.DeepEqual(info, &Info{Mode: "master", Accounts: []string{"a", "b"}}) {
		t.Errorf("List = %+v", info)
	}
	must(t, v.Remove("a"))
	if err := v.Remove("a"); err == nil || err.Error() != "Kein Eintrag fuer a" {
		t.Errorf("Remove zweimal: %v", err)
	}
	missing, _ := v.Missing([]string{"a", "b", "c"})
	if !reflect.DeepEqual(missing, []string{"a", "c"}) {
		t.Errorf("Missing = %v", missing)
	}
}

func TestMasterPruefungen(t *testing.T) {
	v := newVault(t)
	v.Prompt = answers(t, "kurz")
	if _, err := v.Init("master"); err == nil || err.Error() != "Master-Passwort mindestens 8 Zeichen" {
		t.Errorf("kurz: %v", err)
	}
	v.Prompt = answers(t, "geheim-123", "geheim-124")
	if _, err := v.Init(""); err == nil || err.Error() != "Eingaben stimmen nicht ueberein" {
		t.Errorf("ungleich: %v", err)
	}
	if _, err := os.Stat(v.File); err == nil {
		t.Error("Datei trotz Fehler angelegt")
	}
}

func TestOhneTresor(t *testing.T) {
	v := newVault(t)
	if info, err := v.List(); info != nil || err != nil {
		t.Errorf("List = %v %v", info, err)
	}
	if _, ok, err := v.Get("a"); ok || err != nil {
		t.Errorf("Get = %v %v", ok, err)
	}
	if err := v.Set("a", "x"); err == nil || !strings.HasPrefix(err.Error(), "Kein Tresor") {
		t.Errorf("Set = %v", err)
	}
	if m, _ := v.Missing([]string{"a"}); !reflect.DeepEqual(m, []string{"a"}) {
		t.Errorf("Missing = %v", m)
	}
}

func TestHelloMitFakeSignatur(t *testing.T) {
	v := newVault(t)
	msg, err := v.Init("hello")
	must(t, err)
	if !strings.Contains(msg, "Modus hello") {
		t.Error(msg)
	}
	must(t, v.Set("a", umlautPW))
	v2 := &Vault{File: v.File, HelloSign: fakeHello}
	if pw, _, err := v2.Get("a"); err != nil || pw != umlautPW {
		t.Errorf("Get = %q %v", pw, err)
	}
	other := &Vault{File: v.File, HelloSign: func(c string, _ bool, k string) (string, error) { return fakeHello(c+"x", false, k) }}
	if _, _, err := other.Get("a"); err == nil || !strings.Contains(err.Error(), "passt nicht") {
		t.Errorf("anderer Schluessel: %v", err)
	}
	nichtDeterministisch := &Vault{File: filepath.Join(t.TempDir(), "v.json"), HelloSign: func(_ string, create bool, _ string) (string, error) {
		if create {
			return "AAAA", nil
		}
		return "BBBB", nil
	}}
	if _, err := nichtDeterministisch.Init("hello"); err == nil || !strings.Contains(err.Error(), "nicht deterministisch") {
		t.Errorf("nicht deterministisch: %v", err)
	}
}

// Two vaults of the same Windows user: creating the second leaves the key of the first alone.
func TestHelloKeyOfItsOwn(t *testing.T) {
	keys := map[string]bool{} // what is in Windows Hello
	asked := 0
	sign := func(challenge string, create bool, keyName string) (string, error) {
		asked++
		if create == keys[keyName] {
			t.Errorf("key %q: create %v although exists %v", keyName, create, keys[keyName])
		}
		keys[keyName] = true
		return fakeSignature(challenge, keyName), nil
	}
	dir := t.TempDir()
	a, b := &Vault{File: filepath.Join(dir, "a.json"), HelloSign: sign}, &Vault{File: filepath.Join(dir, "b.json"), HelloSign: sign}
	for _, v := range []*Vault{a, b} {
		_, err := v.Init("hello")
		must(t, err)
		asked = 0
		must(t, v.Set("konto", "pw"))
		if asked != 0 {
			t.Error("asked again for the first password of a new vault")
		}
	}
	if len(keys) != 2 || keys["mail-core"] {
		t.Errorf("keys = %v", keys)
	}
	for _, v := range []*Vault{a, b} {
		if pw, _, err := (&Vault{File: v.File, HelloSign: sign}).Get("konto"); err != nil || pw != "pw" {
			t.Errorf("%s: %q %v", v.File, pw, err)
		}
	}
}

func TestHelloError(t *testing.T) {
	for detail, want := range map[string]error{
		"Windows Hello ist auf diesem Geraet nicht eingerichtet (PIN/Biometrie anlegen).": ErrHelloMissing,
		"Hello-Schluessel nicht verfuegbar: UserCanceled":                                 ErrHelloCanceled,
		"Hello-Abfrage nicht bestanden: UserCanceled":                                     ErrHelloCanceled,
		"Hello-Schluessel nicht verfuegbar: NotFound":                                     nil,
		"": nil,
	} {
		err := newHelloError(detail)
		for _, kind := range []error{ErrHelloMissing, ErrHelloCanceled} {
			if errors.Is(err, kind) != (kind == want) {
				t.Errorf("%q is %v: %v", detail, kind, errors.Is(err, kind))
			}
		}
		if !strings.HasPrefix(err.Error(), "Windows-Hello-Abfrage fehlgeschlagen") {
			t.Error(err)
		}
	}
}

func TestBestMode(t *testing.T) {
	v := newVault(t)
	for _, c := range []struct {
		ok   bool
		err  error
		want string
	}{{true, nil, "hello"}, {false, nil, "dpapi"}, {false, errors.New("x"), "dpapi"}} {
		v.HelloCheck = func() (bool, error) { return c.ok, c.err }
		if got := v.BestMode(); got != c.want {
			t.Errorf("%+v: %s", c, got)
		}
	}
	if runtime.GOOS == "windows" {
		if _, err := helloCheckPowerShell(); err != nil { // the real question to Windows; it opens no window and touches no key
			t.Error(err)
		}
	}
}

// Aus pwsh 7 gestartet erbt powershell.exe sonst dessen PSModulePath und laedt Microsoft.PowerShell.Security nicht.
func TestPowerShellEnvOhnePSModulePath(t *testing.T) {
	t.Setenv("PSModulePath", `C:\Program Files\PowerShell\7\Modules`)
	t.Setenv("MAIL_TOOLS_TEST_ENV", "bleibt")
	env := powershellEnv("MS_INPUT=x")
	for _, kv := range env {
		if strings.HasPrefix(strings.ToUpper(kv), "PSMODULEPATH=") {
			t.Errorf("PSModulePath geerbt: %s", kv)
		}
	}
	if !slices.Contains(env, "MAIL_TOOLS_TEST_ENV=bleibt") || env[len(env)-1] != "MS_INPUT=x" {
		t.Errorf("Umgebung = %v", env)
	}
}

// Echter DPAPI-Aufruf mit dem PSModulePath, den pwsh 7 setzt (wie aus einem pwsh-Terminal gestartet).
func TestDPAPIMitPwshModulpfad(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("DPAPI gibt es nur unter Windows")
	}
	t.Setenv("PSModulePath", filepath.Join(os.Getenv("ProgramFiles"), "PowerShell", "7", "Modules"))
	enc, err := dpapiPowerShell(true, umlautPW)
	must(t, err)
	dec, err := dpapiPowerShell(false, enc)
	must(t, err)
	if dec != umlautPW {
		t.Errorf("DPAPI = %q", dec)
	}
}

// Von der frueheren Node-Fassung geschriebene Tresore (Fixture-Master fixtureMaster, Passwoerter fixturePasswords):
// Go liest sie weiter.
const fixtureMaster = "fixture-master-1"

var fixturePasswords = map[string]string{"info_a.de": "imap-pw-1", "umlaut": umlautPW}

func TestNodeFixtureMaster(t *testing.T) {
	v := &Vault{File: filepath.Join("testdata", "node-master.json"), Prompt: answers(t, fixtureMaster)}
	t.Setenv("MAIL_SORTER_MASTER", "")
	checkFixture(t, v, "master")
}

func TestNodeFixtureHello(t *testing.T) {
	v := &Vault{File: filepath.Join("testdata", "node-hello.json"), HelloSign: fakeHello}
	checkFixture(t, v, "hello")
}

func checkFixture(t *testing.T, v *Vault, mode string) {
	t.Helper()
	info, err := v.List()
	must(t, err)
	if info.Mode != mode || !reflect.DeepEqual(info.Accounts, []string{"info_a.de", "umlaut"}) {
		t.Errorf("List = %+v", info)
	}
	for name, want := range fixturePasswords {
		got, ok, err := v.Get(name)
		if err != nil || !ok || got != want {
			t.Errorf("Get %s = %q %v %v", name, got, ok, err)
		}
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
