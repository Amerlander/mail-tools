package update

import (
	"bytes"
	"crypto/ed25519"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"maps"
	"slices"
	"strings"

	"mail-tools/internal/lang"
)

// A release is only installed if it is signed with a key that never was on GitHub, so that nobody who takes over the account
// there can give every installation a program of their own. What is signed is one text with the version and the SHA-256 of each
// file, by name: neither an older program nor one for another system can take the place of the right one.
//
// The text and its signature are one more file of the release:
//
//	Mail-Tools release v1.2.3
//	<SHA-256>  Mail-Tools.zip
//	<SHA-256>  mail-tools.exe
//	signature <Ed25519, base64>
//
// It is made by go run ./cmd/release on the owner's computer (docs/program.md „Releases und Updates“).

// SignatureAsset is the name of that file. Versions 1.0.0 and 1.0.1 do not know it and pass over it.
const SignatureAsset = "mail-tools-signature.txt"

const (
	signedHead    = "Mail-Tools release " // the keys sign nothing else, so no other text can be taken for a release
	signatureLine = "\nsignature "
	signatureMax  = 64 << 10
)

// Key is the public half of a key that may sign releases.
type Key struct {
	Name   string // MainKey or SpareKey
	Public ed25519.PublicKey
}

// The main key signs. The spare one is kept apart, for the day the main one is lost or stolen.
const (
	MainKey  = "main"
	SpareKey = "spare"
)

// KeyFile holds the public keys, from the root of the repository.
const KeyFile = "internal/update/release-keys.txt"

//go:embed release-keys.txt
var keyText string

// Keys that are built into this program. None: then it installs no update at all.
func Keys() []Key {
	keys, err := ParseKeys(keyText)
	if err != nil {
		return nil // TestKeyFile sees to it that this does not happen
	}
	return keys
}

// ParseKeys reads a KeyFile: a line „<name> <base64>“ for each key, # for remarks.
func ParseKeys(text string) ([]Key, error) {
	var keys []Key
	for line := range strings.Lines(text) {
		if line = strings.TrimSpace(line); line == "" || line[0] == '#' {
			continue
		}
		name, value, _ := strings.Cut(line, " ")
		b, err := base64.StdEncoding.DecodeString(value)
		if err != nil || len(b) != ed25519.PublicKeySize || name != MainKey && name != SpareKey {
			return nil, fmt.Errorf("%s: no public key: %q", KeyFile, line)
		}
		if slices.ContainsFunc(keys, func(k Key) bool { return k.Name == name || k.Public.Equal(ed25519.PublicKey(b)) }) {
			return nil, fmt.Errorf("%s: twice: %q", KeyFile, line)
		}
		keys = append(keys, Key{name, b})
	}
	return keys, nil
}

// Manifest is the text to sign: the version and the SHA-256 (hex) of each file by its name.
func Manifest(version string, sums map[string]string) []byte {
	var b bytes.Buffer
	fmt.Fprintf(&b, "%s%s\n", signedHead, version)
	for _, name := range slices.Sorted(maps.Keys(sums)) {
		fmt.Fprintf(&b, "%s  %s\n", sums[name], name)
	}
	return b.Bytes()
}

// Sign makes the SignatureAsset out of a Manifest.
func Sign(manifest []byte, key ed25519.PrivateKey) []byte {
	return fmt.Appendf(nil, "%s%s%s\n", bytes.TrimSuffix(manifest, []byte("\n")), signatureLine,
		base64.StdEncoding.EncodeToString(ed25519.Sign(key, manifest)))
}

// SignedSum is the SHA-256 that the file of this name has to have in this version, if one of the keys signed it.
func SignedSum(signed []byte, keys []Key, version, name string) (string, error) {
	if len(signed) == 0 {
		return "", lang.Error("es ist nicht unterschrieben und könnte gefälscht sein")
	}
	forged := lang.Error("die Unterschrift stimmt nicht, es könnte gefälscht sein")
	at := bytes.LastIndex(signed, []byte(signatureLine))
	if at < 0 {
		return "", forged
	}
	manifest := signed[:at+1]
	signature, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(signed[at+len(signatureLine):])))
	if err != nil || !slices.ContainsFunc(keys, func(k Key) bool { return ed25519.Verify(k.Public, manifest, signature) }) {
		return "", forged
	}
	// from here on it is the text that was signed
	head, files, _ := strings.Cut(string(manifest), "\n")
	if head != signedHead+version {
		return "", lang.Error("die Unterschrift gehört zu einer anderen Version, es könnte gefälscht sein")
	}
	for line := range strings.Lines(files) {
		sum, file, _ := strings.Cut(strings.TrimSuffix(line, "\n"), "  ")
		if b, err := hex.DecodeString(sum); file == name && err == nil && len(b) == 32 {
			return sum, nil
		}
	}
	return "", lang.Error("die Unterschrift gilt nicht für diese Datei, es könnte gefälscht sein")
}
