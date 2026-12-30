// Package agentstest is a passkey in software, for tests: it answers what a browser would ask the authenticator.
package agentstest

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"testing"

	"github.com/go-webauthn/webauthn/protocol/webauthncbor"
	"github.com/go-webauthn/webauthn/protocol/webauthncose"
)

// Key is a passkey for localhost.
type Key struct {
	Origin     string // the page that asks
	Unverified bool   // touched only, without fingerprint or PIN

	id      []byte
	user    []byte
	private *ecdsa.PrivateKey
}

func New(t testing.TB, origin string) *Key {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	id := make([]byte, 16)
	rand.Read(id)
	return &Key{Origin: origin, id: id, private: k}
}

type options struct {
	Challenge string `json:"challenge"`
	User      struct {
		ID string `json:"id"`
	} `json:"user"`
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func (k *Key) authData(flags byte) []byte {
	h := sha256.Sum256([]byte("localhost"))
	flags |= 0x01 // present
	if !k.Unverified {
		flags |= 0x04
	}
	return append(append(h[:], flags), 0, 0, 0, 0) // a synced passkey does not count
}

func (k *Key) client(t testing.TB, kind string, publicKey any) (options, []byte) {
	t.Helper()
	b, err := json.Marshal(publicKey)
	if err != nil {
		t.Fatal(err)
	}
	var o options
	if err := json.Unmarshal(b, &o); err != nil || o.Challenge == "" {
		t.Fatalf("no challenge in %s (%v)", b, err)
	}
	c, _ := json.Marshal(map[string]any{"type": kind, "challenge": o.Challenge, "origin": k.Origin, "crossOrigin": false})
	return o, c
}

// Create answers navigator.credentials.create.
func (k *Key) Create(t testing.TB, publicKey any) json.RawMessage {
	t.Helper()
	o, client := k.client(t, "webauthn.create", publicKey)
	k.user, _ = base64.RawURLEncoding.DecodeString(o.User.ID)
	x, y := make([]byte, 32), make([]byte, 32)
	k.private.X.FillBytes(x)
	k.private.Y.FillBytes(y)
	pub, err := webauthncbor.Marshal(webauthncose.EC2PublicKeyData{
		PublicKeyData: webauthncose.PublicKeyData{KeyType: int64(webauthncose.EllipticKey), Algorithm: int64(webauthncose.AlgES256)},
		Curve:         int64(webauthncose.P256), XCoord: x, YCoord: y,
	})
	if err != nil {
		t.Fatal(err)
	}
	data := append(k.authData(0x40), make([]byte, 16)...) // attested, without a model number
	data = binary.BigEndian.AppendUint16(data, uint16(len(k.id)))
	data = append(append(data, k.id...), pub...)
	att, err := webauthncbor.Marshal(map[string]any{"fmt": "none", "attStmt": map[string]any{}, "authData": data})
	if err != nil {
		t.Fatal(err)
	}
	return k.answer(map[string]any{"clientDataJSON": b64(client), "attestationObject": b64(att)})
}

// Sign answers navigator.credentials.get.
func (k *Key) Sign(t testing.TB, publicKey any) json.RawMessage {
	t.Helper()
	_, client := k.client(t, "webauthn.get", publicKey)
	data := k.authData(0)
	h := sha256.Sum256(client)
	sum := sha256.Sum256(append(append([]byte{}, data...), h[:]...))
	sig, err := ecdsa.SignASN1(rand.Reader, k.private, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	return k.answer(map[string]any{"clientDataJSON": b64(client), "authenticatorData": b64(data), "signature": b64(sig), "userHandle": b64(k.user)})
}

func (k *Key) answer(response map[string]any) json.RawMessage {
	b, _ := json.Marshal(map[string]any{"id": b64(k.id), "rawId": b64(k.id), "type": "public-key", "response": response,
		"clientExtensionResults": map[string]any{}, "authenticatorAttachment": "platform"})
	return b
}
