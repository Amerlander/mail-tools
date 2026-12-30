//go:build !darwin

package vault

import "mail-tools/internal/lang"

func systemKeys() (KeyStore, error) {
	return nil, lang.Error("Dieser Tresor wurde auf einem Mac angelegt. Sein Schlüssel liegt dort im Schlüsselbund.")
}
