package main

/*
#cgo LDFLAGS: -framework CryptoKit -framework LocalAuthentication -framework Security -framework Foundation
#include <stdint.h>
#include <stdlib.h>

void cred_se_free(void *p);
int32_t cred_se_available(void);
int32_t cred_se_create_key(uint8_t **outBlob, long *outBlobLen, uint8_t **outPub, long *outPubLen, char **errOut);
int32_t cred_se_ecdh(const uint8_t *blob, long blobLen, const uint8_t *peer, long peerLen, const char *reason,
                     uint8_t **outSecret, long *outSecretLen, char **errOut);
int32_t cred_se_auth_open(const char *reason, char **errOut);
void cred_se_auth_close(int32_t handle);
int32_t cred_se_ecdh_ctx(int32_t handle, const uint8_t *blob, long blobLen, const uint8_t *peer, long peerLen,
                         uint8_t **outSecret, long *outSecretLen, char **errOut);
int32_t cred_se_public_key(const uint8_t *blob, long blobLen, uint8_t **out, long *outLen, char **errOut);
int32_t cred_se_requires_presence(const uint8_t *blob, long blobLen, char **errOut);
int32_t cred_kc_describe_access(const char *service, const char *account, char **out);
void cred_se_reuse_durations(double *defaultOut, double *maxOut);
int32_t cred_kc_set(const char *service, const char *account, const uint8_t *data, long dataLen, char **errOut);
int32_t cred_kc_delete(const char *service, const char *account);
int32_t cred_kc_get(const char *service, const char *account, uint8_t **out, long *outLen, char **errOut);
*/
import "C"

import (
	"errors"
	"unsafe"
)

func seAvailable() bool {
	return C.cred_se_available() == 1
}

func takeBytes(p *C.uint8_t, n C.long) []byte {
	defer C.cred_se_free(unsafe.Pointer(p))
	return C.GoBytes(unsafe.Pointer(p), C.int(n))
}

func takeError(p *C.char) error {
	defer C.cred_se_free(unsafe.Pointer(p))
	return errors.New(C.GoString(p))
}

func seCreateKey() (blob, pub []byte, err error) {
	var b, p *C.uint8_t
	var bl, pl C.long
	var e *C.char
	if C.cred_se_create_key(&b, &bl, &p, &pl, &e) != 0 {
		return nil, nil, takeError(e)
	}
	return takeBytes(b, bl), takeBytes(p, pl), nil
}

func seECDH(blob, peer []byte, reason string) ([]byte, error) {
	cr := C.CString(reason)
	defer C.free(unsafe.Pointer(cr))
	var s *C.uint8_t
	var sl C.long
	var e *C.char
	rc := C.cred_se_ecdh(
		(*C.uint8_t)(unsafe.Pointer(&blob[0])), C.long(len(blob)),
		(*C.uint8_t)(unsafe.Pointer(&peer[0])), C.long(len(peer)),
		cr, &s, &sl, &e)
	if rc != 0 {
		return nil, takeError(e)
	}
	return takeBytes(s, sl), nil
}

// kcSet stores data through the Security framework, so the item trusts this
// program rather than /usr/bin/security.
func kcSet(service, account string, data []byte) error {
	cs, ca := C.CString(service), C.CString(account)
	defer C.free(unsafe.Pointer(cs))
	defer C.free(unsafe.Pointer(ca))
	var e *C.char
	if C.cred_kc_set(cs, ca, (*C.uint8_t)(unsafe.Pointer(&data[0])), C.long(len(data)), &e) != 0 {
		return takeError(e)
	}
	return nil
}

func kcGet(service, account string) ([]byte, error) {
	cs, ca := C.CString(service), C.CString(account)
	defer C.free(unsafe.Pointer(cs))
	defer C.free(unsafe.Pointer(ca))
	var p *C.uint8_t
	var n C.long
	var e *C.char
	if C.cred_kc_get(cs, ca, &p, &n, &e) != 0 {
		return nil, takeError(e)
	}
	return takeBytes(p, n), nil
}

// kcDelete returns the OSStatus of SecItemDelete.
func kcDelete(service, account string) int {
	cs, ca := C.CString(service), C.CString(account)
	defer C.free(unsafe.Pointer(cs))
	defer C.free(unsafe.Pointer(ca))
	return int(C.cred_kc_delete(cs, ca))
}

// authOpen authenticates the user once and returns a context handle.
func authOpen(reason string) (int32, error) {
	cr := C.CString(reason)
	defer C.free(unsafe.Pointer(cr))
	var e *C.char
	h := C.cred_se_auth_open(cr, &e)
	if h < 0 {
		return 0, takeError(e)
	}
	return int32(h), nil
}

func authClose(h int32) { C.cred_se_auth_close(C.int32_t(h)) }

func seECDHCtx(h int32, blob, peer []byte) ([]byte, error) {
	if len(blob) == 0 || len(peer) == 0 {
		return nil, errors.New("empty key or peer")
	}
	var s *C.uint8_t
	var sl C.long
	var e *C.char
	rc := C.cred_se_ecdh_ctx(C.int32_t(h),
		(*C.uint8_t)(unsafe.Pointer(&blob[0])), C.long(len(blob)),
		(*C.uint8_t)(unsafe.Pointer(&peer[0])), C.long(len(peer)),
		&s, &sl, &e)
	if rc != 0 {
		return nil, takeError(e)
	}
	return takeBytes(s, sl), nil
}

func sePublicKey(blob []byte) ([]byte, error) {
	var p *C.uint8_t
	var n C.long
	var e *C.char
	if C.cred_se_public_key((*C.uint8_t)(unsafe.Pointer(&blob[0])), C.long(len(blob)), &p, &n, &e) != 0 {
		return nil, takeError(e)
	}
	return takeBytes(p, n), nil
}

func reuseDurations() (def, max float64) {
	var d, m C.double
	C.cred_se_reuse_durations(&d, &m)
	return float64(d), float64(m)
}

// seRequiresPresence reports whether the key refuses to work without
// authentication. A key that works silently is not one cred created.
func seRequiresPresence(blob []byte) bool {
	var e *C.char
	rc := C.cred_se_requires_presence((*C.uint8_t)(unsafe.Pointer(&blob[0])), C.long(len(blob)), &e)
	if e != nil {
		C.cred_se_free(unsafe.Pointer(e))
	}
	return rc == 1
}

// kcDescribeAccess is diagnostic only: it describes the item's access list.
func kcDescribeAccess(service, account string) (string, error) {
	cs, ca := C.CString(service), C.CString(account)
	defer C.free(unsafe.Pointer(cs))
	defer C.free(unsafe.Pointer(ca))
	var o *C.char
	rc := C.cred_kc_describe_access(cs, ca, &o)
	text := C.GoString(o)
	C.cred_se_free(unsafe.Pointer(o))
	if rc != 0 {
		return "", errors.New(text)
	}
	return text, nil
}
