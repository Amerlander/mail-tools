package agents

import (
	"crypto/rand"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"mail-tools/internal/lang"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
)

// --- passkeys.json: the passkeys that approve. Deleting the file is the way out when they are lost: without a passkey
// nothing asks for one, and agents with a passkey level are refused until there is a new one. A file that cannot be read
// is no such reset (readJSON).
//
// Passkeys belong to a name, not to a port: every program on this computer that shows a page at localhost shares them.
// Therefore only signatures made on the own page count, with its port (Config.Origin), and the user number is random per
// data folder: with a fixed one the passkey of a demo would replace the real one in the password manager.

const rpID = "localhost"

type passkey struct {
	ID         string              `json:"id"`
	Name       string              `json:"name"`
	CreatedAt  string              `json:"createdAt"`
	LastUsedAt string              `json:"lastUsedAt,omitempty"`
	Credential webauthn.Credential `json:"credential"`
}

type keysFile struct {
	User     []byte    `json:"user"`
	Passkeys []passkey `json:"passkeys"`

	name string
}

// KeyState is a passkey as the page shows it.
type KeyState struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	CreatedAt  string `json:"createdAt"`
	LastUsedAt string `json:"lastUsedAt,omitempty"`
}

// keysFile is the user of the webauthn library.
func (f *keysFile) WebAuthnID() []byte          { return f.User }
func (f *keysFile) WebAuthnName() string        { return f.name }
func (f *keysFile) WebAuthnDisplayName() string { return f.name }
func (f *keysFile) WebAuthnCredentials() []webauthn.Credential {
	out := make([]webauthn.Credential, len(f.Passkeys))
	for i, k := range f.Passkeys {
		out[i] = k.Credential
	}
	return out
}

func (s *Service) keysPath() string { return filepath.Join(s.c.Dir, "passkeys.json") }

func (s *Service) readKeys() (*keysFile, error) {
	f := &keysFile{name: s.c.KeyName}
	return f, readJSON(s.keysPath(), f)
}

func (s *Service) webauthn() (*webauthn.WebAuthn, error) {
	return webauthn.New(&webauthn.Config{RPID: rpID, RPDisplayName: "Mail-Tools", RPOrigins: []string{s.c.Origin}})
}

// --- Signatures. A challenge belongs to one thing that is about to happen, counts once and only for a short time.

type pending struct {
	session webauthn.SessionData
	expires time.Time
	create  bool // makes a passkey instead of using one
	do      func() (any, error)
	valid   func() error // asked before do: is the thing still there as it was shown? (nil: always)
}

// Signature is what the browser needs to ask for the passkey; the answer goes to Complete with this ID.
type Signature struct {
	ID        string `json:"id"`
	Create    bool   `json:"create,omitempty"`
	PublicKey any    `json:"publicKey"`
}

var errSignature = &Error{Text: "Diese Freigabe gilt nicht mehr oder wurde schon benutzt. Bitte noch einmal versuchen."}

func (s *Service) addPending(p *pending) string {
	for id, x := range s.pending {
		if s.c.Now().After(x.expires) {
			delete(s.pending, id)
		}
	}
	p.expires = s.c.Now().Add(s.c.SignFor)
	id := newID()
	s.pending[id] = p
	return id
}

// signed does something at once, or, if it loosens the protection and there is a passkey, asks for a signature first.
// Under s.mu, which do then has as well.
func (s *Service) signed(loosens bool, valid func() error, do func() (any, error)) (Outcome, error) {
	if loosens {
		keys, err := s.readKeys()
		if err != nil {
			return Outcome{}, err
		}
		if len(keys.Passkeys) > 0 {
			sig, err := s.sign(keys, valid, do)
			return Outcome{Signature: sig}, err
		}
	}
	v, err := do()
	return Outcome{Value: v}, err
}

func (s *Service) sign(keys *keysFile, valid func() error, do func() (any, error)) (*Signature, error) {
	w, err := s.webauthn()
	if err != nil {
		return nil, err
	}
	options, session, err := w.BeginLogin(keys, webauthn.WithUserVerification(protocol.VerificationRequired))
	if err != nil {
		return nil, err
	}
	return &Signature{ID: s.addPending(&pending{session: *session, valid: valid, do: do}), PublicKey: options.Response}, nil
}

// AddPasskey starts making a passkey. If there is one already, that one signs first; then Complete answers with the
// Signature that makes the new one.
func (s *Service) AddPasskey() (Outcome, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	o, err := s.signed(true, nil, func() (any, error) { return s.create() })
	if sig, ok := o.Value.(*Signature); ok && err == nil {
		return Outcome{Signature: sig}, nil
	}
	return o, err
}

func (s *Service) create() (*Signature, error) {
	keys, err := s.readKeys()
	if err != nil {
		return nil, err
	}
	if len(keys.User) == 0 {
		keys.User = make([]byte, 32)
		rand.Read(keys.User)
	}
	w, err := s.webauthn()
	if err != nil {
		return nil, err
	}
	options, session, err := w.BeginRegistration(keys, webauthn.WithAuthenticatorSelection(protocol.AuthenticatorSelection{
		ResidentKey: protocol.ResidentKeyRequirementPreferred, UserVerification: protocol.VerificationRequired,
	}), webauthn.WithExclusions(webauthn.Credentials(keys.WebAuthnCredentials()).CredentialDescriptors()))
	if err != nil {
		return nil, err
	}
	first := len(keys.Passkeys) == 0
	p := &pending{session: *session, create: true}
	p.valid = func() error { // started without a signature because there was no passkey: then there must still be none
		now, err := s.readKeys()
		if err == nil && first && len(now.Passkeys) > 0 {
			err = errSignature
		}
		return err
	}
	return &Signature{ID: s.addPending(p), Create: true, PublicKey: options.Response}, nil
}

// RemovePasskey needs a signature, by any of them.
func (s *Service) RemovePasskey(id string) (Outcome, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	has := func() (*keysFile, int, error) {
		keys, err := s.readKeys()
		if err != nil {
			return nil, 0, err
		}
		i := slices.IndexFunc(keys.Passkeys, func(k passkey) bool { return k.ID == id })
		if i < 0 {
			return nil, 0, &Error{Text: lang.T("Diesen Passkey gibt es nicht mehr. Seite neu laden.")}
		}
		return keys, i, nil
	}
	if _, _, err := has(); err != nil {
		return Outcome{}, err
	}
	return s.signed(true, nil, func() (any, error) {
		keys, i, err := has()
		if err != nil {
			return nil, err
		}
		keys.Passkeys = slices.Delete(keys.Passkeys, i, i+1)
		return nil, writeJSON(s.keysPath(), keys)
	})
}

// Complete takes what the browser signed and does what the signature was asked for.
func (s *Service) Complete(id string, answer json.RawMessage) (Outcome, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.pending[id]
	delete(s.pending, id) // whatever comes of it, it counts once
	if p == nil || s.c.Now().After(p.expires) {
		return Outcome{}, errSignature
	}
	if p.valid != nil {
		if err := p.valid(); err != nil {
			return Outcome{}, err
		}
	}
	if p.create {
		return Outcome{}, s.store(p, answer)
	}
	if err := s.verify(p, answer); err != nil {
		return Outcome{}, err
	}
	v, err := p.do()
	if sig, ok := v.(*Signature); ok && err == nil {
		return Outcome{Signature: sig}, nil
	}
	return Outcome{Value: v}, err
}

func refused(err error) error {
	why := err.Error()
	if e, ok := err.(*protocol.Error); ok && e.DevInfo != "" {
		why += " (" + e.DevInfo + ")"
	}
	return &Error{Text: lang.T("Der Passkey wurde nicht anerkannt: ") + why}
}

func (s *Service) verify(p *pending, answer []byte) error {
	keys, err := s.readKeys()
	if err != nil {
		return err
	}
	w, err := s.webauthn()
	if err != nil {
		return err
	}
	parsed, err := protocol.ParseCredentialRequestResponseBytes(answer)
	if err != nil {
		return refused(err)
	}
	c, err := w.ValidateLogin(keys, p.session, parsed)
	if err != nil {
		return refused(err)
	}
	for i := range keys.Passkeys { // counter and backup state are to be kept
		if slices.Equal(keys.Passkeys[i].Credential.ID, c.ID) {
			keys.Passkeys[i].Credential, keys.Passkeys[i].LastUsedAt = *c, s.c.Now().UTC().Format(time.RFC3339)
		}
	}
	return writeJSON(s.keysPath(), keys)
}

func (s *Service) store(p *pending, answer []byte) error {
	keys, err := s.readKeys()
	if err != nil {
		return err
	}
	keys.User = p.session.UserID
	w, err := s.webauthn()
	if err != nil {
		return err
	}
	parsed, err := protocol.ParseCredentialCreationResponseBytes(answer)
	if err != nil {
		return refused(err)
	}
	c, err := w.CreateCredential(keys, p.session, parsed)
	if err != nil {
		return refused(err)
	}
	now := s.c.Now()
	keys.Passkeys = append(keys.Passkeys, passkey{ID: newID(), Name: strings.TrimSpace(lang.T("Passkey vom ") + now.Local().Format(lang.T("02.01.2006, 15:04"))),
		CreatedAt: now.UTC().Format(time.RFC3339), Credential: *c})
	return writeJSON(s.keysPath(), keys)
}
