// Package enclave calls the Swift bridge in swift/bridge.swift for the Secure
// Enclave (ADR-009), and implements protect.Enclave with it.
//
// The Swift code is built into a static library by `make swift`, and the
// Makefile passes it to the linker through CGO_LDFLAGS. A #cgo LDFLAGS
// directive cannot name it: Go rejects the __LLVM,__swift_modhash section that
// swiftc emits in objects named by a directive, while CGO_LDFLAGS is trusted.
package enclave

/*
#cgo LDFLAGS: -framework CryptoKit -framework Foundation -framework LocalAuthentication -framework Security
#include <stdint.h>
#include <stdlib.h>

void cred_enclave_free(void *p);
int32_t cred_enclave_available(void);
int32_t cred_enclave_create_key(uint8_t **out, long *outLen, char **errOut);
int32_t cred_enclave_public_key(const uint8_t *blob, long blobLen, uint8_t **out, long *outLen, char **errOut);
int32_t cred_enclave_requires_presence(const uint8_t *blob, long blobLen);
void *cred_enclave_auth_open(const char *reason, char **errOut);
void cred_enclave_auth_close(void *handle);
int32_t cred_enclave_ecdh(void *handle, const uint8_t *blob, long blobLen, const uint8_t *peer, long peerLen,
                          uint8_t **out, long *outLen, char **errOut);
int32_t cred_enclave_item_add(const char *service, const char *account, const uint8_t *data, long dataLen, char **errOut);
int32_t cred_enclave_item_get(const char *service, const char *account, uint8_t **out, long *outLen, char **errOut);
*/
import "C"

import (
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"unsafe"

	"github.com/mnkd/cred/internal/protect"
)

// The keychain item that holds the key blob. It is separate from the items
// of namespaces ("cred:<namespace>"), which go-keyring stores.
const (
	keyService = "cred-se"
	keyAccount = "key"
)

// errSecItemNotFound from Security.framework.
const errSecItemNotFound = -25300

// Available reports whether this Mac has a Secure Enclave that cred can use.
func Available() bool {
	return C.cred_enclave_available() == 1
}

// Device is this Mac's Secure Enclave.
type Device struct{}

var _ protect.Enclave = Device{}

func (Device) Available() bool { return Available() }

func (Device) CreateKey() ([]byte, error) {
	var out *C.uint8_t
	var n C.long
	var e *C.char
	if C.cred_enclave_create_key(&out, &n, &e) != 0 {
		return nil, takeError(e)
	}
	return takeBytes(out, n), nil
}

func (Device) PublicKey(blob []byte) ([]byte, error) {
	if len(blob) == 0 {
		return nil, errors.New("empty key")
	}
	var out *C.uint8_t
	var n C.long
	var e *C.char
	if C.cred_enclave_public_key(cBytes(blob), C.long(len(blob)), &out, &n, &e) != 0 {
		return nil, takeError(e)
	}
	return takeBytes(out, n), nil
}

func (Device) RequiresPresence(blob []byte) bool {
	if len(blob) == 0 {
		return false
	}
	return C.cred_enclave_requires_presence(cBytes(blob), C.long(len(blob))) == 1
}

func (Device) Authenticate(reason string) (protect.Session, error) {
	cr := C.CString(reason)
	defer C.free(unsafe.Pointer(cr))
	var e *C.char
	h := C.cred_enclave_auth_open(cr, &e)
	if h == nil {
		// LocalAuthentication's messages end with a period ("Authentication
		// canceled."), which reads badly inside cred's own error message.
		return nil, errors.New(strings.TrimSuffix(takeError(e).Error(), "."))
	}
	return &session{handle: h}, nil
}

func (Device) LoadKeyItem() ([]byte, error) {
	cs, ca := C.CString(keyService), C.CString(keyAccount)
	defer C.free(unsafe.Pointer(cs))
	defer C.free(unsafe.Pointer(ca))
	var out *C.uint8_t
	var n C.long
	var e *C.char
	status := C.cred_enclave_item_get(cs, ca, &out, &n, &e)
	if status == errSecItemNotFound {
		C.cred_enclave_free(unsafe.Pointer(e))
		return nil, fmt.Errorf("key item: %w", fs.ErrNotExist)
	}
	if status != 0 {
		return nil, takeError(e)
	}
	return takeBytes(out, n), nil
}

func (Device) StoreKeyItem(data []byte) error {
	if len(data) == 0 {
		return errors.New("empty key")
	}
	cs, ca := C.CString(keyService), C.CString(keyAccount)
	defer C.free(unsafe.Pointer(cs))
	defer C.free(unsafe.Pointer(ca))
	var e *C.char
	if C.cred_enclave_item_add(cs, ca, cBytes(data), C.long(len(data)), &e) != 0 {
		return takeError(e)
	}
	return nil
}

type session struct {
	handle unsafe.Pointer
}

func (s *session) ECDH(blob, peer []byte) ([]byte, error) {
	if s.handle == nil {
		return nil, errors.New("the authentication was closed")
	}
	if len(blob) == 0 || len(peer) == 0 {
		return nil, errors.New("empty key or peer")
	}
	var out *C.uint8_t
	var n C.long
	var e *C.char
	if C.cred_enclave_ecdh(s.handle, cBytes(blob), C.long(len(blob)), cBytes(peer), C.long(len(peer)), &out, &n, &e) != 0 {
		return nil, takeError(e)
	}
	return takeBytes(out, n), nil
}

func (s *session) Close() {
	if s.handle != nil {
		C.cred_enclave_auth_close(s.handle)
		s.handle = nil
	}
}

func cBytes(b []byte) *C.uint8_t {
	return (*C.uint8_t)(unsafe.Pointer(&b[0]))
}

func takeBytes(p *C.uint8_t, n C.long) []byte {
	defer C.cred_enclave_free(unsafe.Pointer(p))
	return C.GoBytes(unsafe.Pointer(p), C.int(n))
}

func takeError(p *C.char) error {
	defer C.cred_enclave_free(unsafe.Pointer(p))
	return errors.New(C.GoString(p))
}
