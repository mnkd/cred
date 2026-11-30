// Package protecttest provides a software stand-in for the Secure Enclave,
// so code that uses package protect can be tested without Touch ID.
package protecttest

import (
	"crypto/ecdh"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"

	"github.com/mnkd/cred/internal/protect"
)

// Enclave implements protect.Enclave with software P-256 keys. The key blob
// is the private key itself, so it must never be used outside tests.
type Enclave struct {
	Unavailable bool  // Available reports false
	NoPresence  bool  // keys work without user presence
	AuthErr     error // returned by Authenticate
	ECDHErr     error // returned by ECDH of an authenticated session
	ItemErr     error // returned by LoadKeyItem
	Item        []byte

	Reasons []string // the reason of every Authenticate call
	Created int      // number of keys created
}

var _ protect.Enclave = (*Enclave)(nil)

func (e *Enclave) Available() bool { return !e.Unavailable }

func (e *Enclave) CreateKey() ([]byte, error) {
	k, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	e.Created++
	return k.Bytes(), nil
}

func (e *Enclave) PublicKey(blob []byte) ([]byte, error) {
	k, err := ecdh.P256().NewPrivateKey(blob)
	if err != nil {
		return nil, fmt.Errorf("public key: %w", err)
	}
	return k.PublicKey().Bytes(), nil
}

func (e *Enclave) RequiresPresence(blob []byte) bool { return !e.NoPresence }

func (e *Enclave) Authenticate(reason string) (protect.Session, error) {
	e.Reasons = append(e.Reasons, reason)
	if e.AuthErr != nil {
		return nil, e.AuthErr
	}
	return &session{ecdhErr: e.ECDHErr}, nil
}

func (e *Enclave) LoadKeyItem() ([]byte, error) {
	if e.ItemErr != nil {
		return nil, e.ItemErr
	}
	if e.Item == nil {
		return nil, fs.ErrNotExist
	}
	return append([]byte(nil), e.Item...), nil
}

func (e *Enclave) StoreKeyItem(data []byte) error {
	if e.Item != nil {
		return errors.New("the key item already exists")
	}
	e.Item = append([]byte(nil), data...)
	return nil
}

type session struct {
	closed  bool
	ecdhErr error
}

func (s *session) ECDH(blob, peer []byte) ([]byte, error) {
	if s.closed {
		return nil, errors.New("session is closed")
	}
	if s.ecdhErr != nil {
		return nil, s.ecdhErr
	}
	k, err := ecdh.P256().NewPrivateKey(blob)
	if err != nil {
		return nil, err
	}
	p, err := ecdh.P256().NewPublicKey(peer)
	if err != nil {
		return nil, err
	}
	return k.ECDH(p)
}

func (s *session) Close() { s.closed = true }
