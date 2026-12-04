//go:build darwin

package identity

import (
	"crypto/ecdh"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
)

// securityAPI owns the process-lifetime framework handles. Every returned CF
// reference is released by the operation that acquired it.
type securityAPI struct {
	security, core uintptr
	release        func(uintptr)
	dataCreate     func(uintptr, *byte, int64) uintptr
	dataLength     func(uintptr) int64
	dataBytes      func(uintptr) uintptr
	dictCreate     func(uintptr, int64, uintptr, uintptr) uintptr
	dictSet        func(uintptr, uintptr, uintptr)
	dictGet        func(uintptr, uintptr) uintptr
	equal          func(uintptr, uintptr) bool
	numberCreate   func(uintptr, int64, *int32) uintptr
	accessCreate   func(uintptr, uintptr, uint64, *uintptr) uintptr
	keyCreate      func(uintptr, *uintptr) uintptr
	keyPublic      func(uintptr) uintptr
	keyExternal    func(uintptr, *uintptr) uintptr
	keyAttributes  func(uintptr) uintptr
	keyWithData    func(uintptr, uintptr, *uintptr) uintptr
	keyExchange    func(uintptr, uintptr, uintptr, uintptr, *uintptr) uintptr
	keySign        func(uintptr, uintptr, uintptr, *uintptr) uintptr
	keySupported   func(uintptr, int64, uintptr) bool
	stringCreate   func(uintptr, string, uint32) uintptr
	errorCode      func(uintptr) int64
	// constants are the values of frameworkConstants, and keyCallbacks and
	// valueCallbacks the addresses CFDictionaryCreateMutable takes.
	constants                    map[string]uintptr
	keyCallbacks, valueCallbacks uintptr
}

// frameworkConstants are the framework constants enbu reads, all looked up
// when the frameworks load, so a macOS without one has no Secure Enclave
// backend instead of failing part way through an operation.
var frameworkConstants = []string{
	"kCFBooleanFalse",
	"kSecAttrAccessControl", "kSecAttrAccessibleWhenUnlockedThisDeviceOnly", "kSecAttrIsPermanent",
	"kSecAttrKeyClass", "kSecAttrKeyClassPrivate", "kSecAttrKeyClassPublic", "kSecAttrKeySizeInBits",
	"kSecAttrKeyType", "kSecAttrKeyTypeECSECPrimeRandom", "kSecAttrTokenID", "kSecAttrTokenIDSecureEnclave",
	"kSecKeyAlgorithmECDHKeyExchangeStandard", "kSecKeyAlgorithmECDSASignatureMessageX962SHA256", "kSecPrivateKeyAttrs",
}

var loadSecurity = sync.OnceValues(func() (*securityAPI, error) {
	s, err := purego.Dlopen("/System/Library/Frameworks/Security.framework/Security", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return nil, err
	}
	c, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return nil, err
	}
	a := &securityAPI{security: s, core: c}
	for _, f := range []struct {
		target any
		lib    uintptr
		name   string
	}{
		{&a.release, c, "CFRelease"}, {&a.dataCreate, c, "CFDataCreate"}, {&a.dataLength, c, "CFDataGetLength"}, {&a.dataBytes, c, "CFDataGetBytePtr"},
		{&a.dictCreate, c, "CFDictionaryCreateMutable"}, {&a.dictSet, c, "CFDictionarySetValue"}, {&a.dictGet, c, "CFDictionaryGetValue"}, {&a.equal, c, "CFEqual"}, {&a.numberCreate, c, "CFNumberCreate"},
		{&a.accessCreate, s, "SecAccessControlCreateWithFlags"}, {&a.keyCreate, s, "SecKeyCreateRandomKey"}, {&a.keyPublic, s, "SecKeyCopyPublicKey"}, {&a.keyExternal, s, "SecKeyCopyExternalRepresentation"},
		{&a.keyAttributes, s, "SecKeyCopyAttributes"}, {&a.keyWithData, s, "SecKeyCreateWithData"}, {&a.keyExchange, s, "SecKeyCopyKeyExchangeResult"}, {&a.keySign, s, "SecKeyCreateSignature"}, {&a.keySupported, s, "SecKeyIsAlgorithmSupported"},
		{&a.stringCreate, c, "CFStringCreateWithCString"},
		{&a.errorCode, c, "CFErrorGetCode"},
	} {
		ptr, err := purego.Dlsym(f.lib, f.name)
		if err != nil {
			return nil, err
		}
		purego.RegisterFunc(f.target, ptr)
	}
	if err := a.lookupConstants(); err != nil {
		return nil, err
	}
	return a, nil
})

func (a *securityAPI) lookupConstants() error {
	a.constants = make(map[string]uintptr, len(frameworkConstants))
	for _, name := range frameworkConstants {
		lib := a.security
		if strings.HasPrefix(name, "kCF") {
			lib = a.core
		}
		p, err := purego.Dlsym(lib, name)
		if err != nil {
			return fmt.Errorf("framework constant %s: %w", name, err)
		}
		a.constants[name] = *(*uintptr)(unsafe.Pointer(p))
	}
	var err error
	if a.keyCallbacks, err = purego.Dlsym(a.core, "kCFTypeDictionaryKeyCallBacks"); err != nil {
		return err
	}
	a.valueCallbacks, err = purego.Dlsym(a.core, "kCFTypeDictionaryValueCallBacks")
	return err
}

// constant returns a framework constant, which must be one of
// frameworkConstants.
func (a *securityAPI) constant(name string) uintptr {
	v, ok := a.constants[name]
	if !ok {
		panic("identity: " + name + " is not in frameworkConstants") //nolint:forbidigo // a programming mistake the Secure Enclave tests catch.
	}
	return v
}

func (a *securityAPI) dictionary() uintptr {
	return a.dictCreate(0, 0, a.keyCallbacks, a.valueCallbacks)
}

func (a *securityAPI) set(d uintptr, name string, value uintptr) {
	a.dictSet(d, a.constant(name), value)
}

func (a *securityAPI) data(b []byte) uintptr {
	if len(b) == 0 {
		return a.dataCreate(0, nil, 0)
	}
	d := a.dataCreate(0, &b[0], int64(len(b)))
	runtime.KeepAlive(b)
	return d
}

func (a *securityAPI) bytes(d uintptr) []byte {
	n := a.dataLength(d)
	return append([]byte(nil), unsafe.Slice((*byte)(unsafe.Pointer(a.dataBytes(d))), int(n))...)
}

// releaseResult releases what a framework call returned after enbu stopped
// waiting for it.
func (a *securityAPI) releaseResult(ref, nativeErr uintptr) {
	if ref != 0 {
		a.release(ref)
	}
	if nativeErr != 0 {
		a.release(nativeErr)
	}
}

func (a *securityAPI) nativeError(ref uintptr, op string) error {
	if ref != 0 {
		code := a.errorCode(ref)
		a.release(ref)
		return fmt.Errorf("Security framework %s failed (code %d)", op, code)
	}
	return fmt.Errorf("Security framework %s failed", op)
}

// tokenObject returns the wrapped private key of a Secure Enclave key.
func (a *securityAPI) tokenObject(ref uintptr) ([]byte, error) {
	attrs := a.keyAttributes(ref)
	if attrs == 0 {
		return nil, errors.New("Secure Enclave key attributes unavailable")
	}
	defer a.release(attrs)
	token := a.dictGet(attrs, a.constant("kSecAttrTokenID"))
	if token == 0 || !a.equal(token, a.constant("kSecAttrTokenIDSecureEnclave")) {
		return nil, errors.New("key is not a Secure Enclave key")
	}
	name := a.stringCreate(0, enclaveTokenObject, 0x08000100) // kCFStringEncodingUTF8
	if name == 0 {
		return nil, errors.New("CFString creation failed")
	}
	defer a.release(name)
	blob := a.dictGet(attrs, name)
	if blob == 0 {
		return nil, errors.New("Secure Enclave key has no wrapped key data")
	}
	out := a.bytes(blob)
	if len(out) == 0 {
		return nil, errors.New("Secure Enclave key has no wrapped key data")
	}
	return out, nil
}

func (a *securityAPI) wrapKey(ref uintptr) (*enclaveKey, error) {
	public := a.keyPublic(ref)
	if public == 0 {
		a.release(ref)
		return nil, errors.New("Secure Enclave public key unavailable")
	}
	defer a.release(public)
	var nativeErr uintptr
	data := a.keyExternal(public, &nativeErr) // Only the public key is exported.
	if data == 0 {
		a.release(ref)
		return nil, a.nativeError(nativeErr, "public key encoding")
	}
	defer a.release(data)
	pk, err := ecdh.P256().NewPublicKey(a.bytes(data))
	if err != nil {
		a.release(ref)
		return nil, err
	}
	return &enclaveKey{api: a, ref: ref, pk: pk}, nil
}
