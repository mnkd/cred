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
