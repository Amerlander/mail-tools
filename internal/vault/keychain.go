package vault

import (
	"crypto/rand"
	"encoding/hex"

	"mail-tools/internal/jsonx"
	"mail-tools/internal/lang"
)

// The modes of the Mac. The vault's key is made up at random and lies in the login keychain of macOS, which hands it only to
// the program that put it there; any other has to ask the owner for the password of the Mac.
//   - keychain: Mail-Tools fetches the key without asking.
//   - touchid: before that, once per start of the program, macOS asks for Touch ID or the password of the Mac. It is
//     Mail-Tools that insists on it, not the keychain: that takes a program signed with an Apple developer account.
const (
	modeKeychain = "keychain"
	modeTouchID  = "touchid"
)

// KeyStore keeps the key of a vault outside of vault.json.
type KeyStore interface {
	Save(name string, key []byte) error
	Load(name string) ([]byte, error)
	Delete(name string) error
	// Confirm asks for Touch ID or the password of the Mac.
	Confirm(reason string) error
}

func inKeychain(mode string) bool { return mode == modeKeychain || mode == modeTouchID }

func (v *Vault) keys() (KeyStore, error) {
	if v.Keys != nil {
		return v.Keys, nil
	}
	return systemKeys()
}

func (v *Vault) confirm(ks KeyStore, mode string) error {
	if mode != modeTouchID {
		return nil
	}
	return ks.Confirm(lang.T("die Passwörter deiner Postfächer entsperren"))
}

func (v *Vault) initKeychain(mode string) (string, []byte, error) {
	ks, err := v.keys()
	if err != nil {
		return "", nil, err
	}
	if err := v.confirm(ks, mode); err != nil {
		return "", nil, err
	}
	key, id := make([]byte, 32), make([]byte, 6)
	rand.Read(key)
	rand.Read(id)
	name := "vault-" + hex.EncodeToString(id) // each vault its own: a second data folder does not take the key of the first
	check, err := seal(key, "ok")
	if err != nil {
		return "", nil, err
	}
	if err := ks.Save(name, key); err != nil {
		return "", nil, err
	}
	err = v.create(jsonx.NewObject().Set("version", 1.0).Set("mode", mode).Set("keyName", name).Set("check", check).Set("entries", jsonx.NewObject()))
	if err != nil {
		ks.Delete(name)
		return "", nil, err
	}
	if mode == modeTouchID {
		return lang.T("Tresor angelegt (Schutz: Touch ID oder Mac-Passwort)."), key, nil
	}
	return lang.T("Tresor angelegt (Schutz: Schlüsselbund, ohne Abfrage)."), key, nil
}

func (v *Vault) keychainKey(vault *jsonx.Object) ([]byte, error) {
	ks, err := v.keys()
	if err != nil {
		return nil, err
	}
	if err := v.confirm(ks, vault.Str("mode")); err != nil {
		return nil, err
	}
	key, err := ks.Load(vault.Str("keyName"))
	if err != nil {
		return nil, err
	}
	if _, err := open(key, vault.Obj("check")); err != nil {
		return nil, lang.Error("Der Schlüssel im Schlüsselbund passt nicht zum Tresor.")
	}
	return key, nil
}
