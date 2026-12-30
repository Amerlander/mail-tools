package vault

import (
	"errors"
	"runtime"
	"sync"
	"unsafe"

	"mail-tools/internal/lang"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

// The keychain and Touch ID without cgo (purego). An item belongs to the program that adds it. Without an Apple developer
// account macOS knows a program by its exact contents, so the first access of a new version asks the owner, who can answer
// „Immer erlauben“.

type keychain struct {
	add, find  func(query objc.ID, result *objc.ID) int32
	remove     func(query objc.ID) int32
	message    func(status int32, reserved uintptr) objc.ID
	constants  map[string]objc.ID
	hasTouchID bool // the framework is there; whether the Mac has a sensor is another matter
}

const service = "Mail-Tools"

var systemKeys = sync.OnceValues(func() (KeyStore, error) {
	const dir = "/System/Library/Frameworks/"
	lib, err := purego.Dlopen(dir+"Security.framework/Security", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
	if err != nil {
		return nil, err
	}
	if _, err := purego.Dlopen(dir+"Foundation.framework/Foundation", purego.RTLD_LAZY|purego.RTLD_GLOBAL); err != nil {
		return nil, err
	}
	k := &keychain{constants: map[string]objc.ID{}}
	purego.RegisterLibFunc(&k.add, lib, "SecItemAdd")
	purego.RegisterLibFunc(&k.find, lib, "SecItemCopyMatching")
	purego.RegisterLibFunc(&k.remove, lib, "SecItemDelete")
	purego.RegisterLibFunc(&k.message, lib, "SecCopyErrorMessageString")
	for _, name := range []string{"kSecClass", "kSecClassGenericPassword", "kSecAttrService", "kSecAttrAccount", "kSecAttrLabel", "kSecValueData", "kSecReturnData"} {
		p, err := purego.Dlsym(lib, name)
		if err != nil {
			return nil, err
		}
		k.constants[name] = **(**objc.ID)(unsafe.Pointer(&p)) // the symbol is a variable that holds the string
	}
	_, err = purego.Dlopen(dir+"LocalAuthentication.framework/LocalAuthentication", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
	k.hasTouchID = err == nil
	return k, nil
})

func sel(name string) objc.SEL { return objc.RegisterName(name) }

func str(s string) objc.ID {
	return objc.ID(objc.GetClass("NSString")).Send(sel("stringWithUTF8String:"), s)
}

// withPool: what Foundation makes along the way is freed at the end.
func withPool(f func()) {
	runtime.LockOSThread() // a pool belongs to its thread
	defer runtime.UnlockOSThread()
	pool := objc.ID(objc.GetClass("NSAutoreleasePool")).Send(sel("new"))
	defer pool.Send(sel("drain"))
	f()
}

func (k *keychain) query(name string) objc.ID {
	q := objc.ID(objc.GetClass("NSMutableDictionary")).Send(sel("dictionary"))
	k.set(q, "kSecClass", k.constants["kSecClassGenericPassword"])
	k.set(q, "kSecAttrService", str(service))
	k.set(q, "kSecAttrAccount", str(name))
	return q
}

func (k *keychain) set(q objc.ID, key string, value objc.ID) {
	q.Send(sel("setObject:forKey:"), value, k.constants[key])
}

func (k *keychain) problem(status int32) error {
	const canceled, denied, notFound = -128, -25293, -25300
	switch status {
	case 0:
		return nil
	case canceled, denied:
		return lang.Error("Zugriff auf den Schlüsselbund abgelehnt, nichts geändert. Erneut klicken und „Immer erlauben“ wählen.")
	case notFound:
		return lang.Error("Der Schlüssel des Tresors fehlt im Schlüsselbund dieses Macs.")
	}
	text := ""
	withPool(func() {
		if m := k.message(status, 0); m != 0 {
			text = objc.Send[string](m, sel("UTF8String"))
			m.Send(sel("release"))
		}
	})
	return lang.Errorf("Schlüsselbund: %s (%d)", text, status)
}

func (k *keychain) Save(name string, key []byte) error {
	var status int32
	withPool(func() {
		q := k.query(name)
		k.set(q, "kSecAttrLabel", str("Mail-Tools: Schlüssel des Tresors"))
		k.set(q, "kSecValueData", objc.ID(objc.GetClass("NSData")).Send(sel("dataWithBytes:length:"), key, uint(len(key))))
		status = k.add(q, nil)
	})
	return k.problem(status)
}

func (k *keychain) Load(name string) ([]byte, error) {
	var status int32
	var key []byte
	withPool(func() {
		q := k.query(name)
		k.set(q, "kSecReturnData", objc.ID(objc.GetClass("NSNumber")).Send(sel("numberWithBool:"), true))
		var data objc.ID
		if status = k.find(q, &data); status != 0 {
			return
		}
		key = make([]byte, objc.Send[uint](data, sel("length")))
		if len(key) > 0 {
			data.Send(sel("getBytes:length:"), key, uint(len(key)))
		}
		data.Send(sel("release"))
	})
	return key, k.problem(status)
}

func (k *keychain) Delete(name string) error {
	var status int32
	withPool(func() { status = k.remove(k.query(name)) })
	return k.problem(status)
}

func (k *keychain) Confirm(reason string) error {
	if !k.hasTouchID {
		return lang.Error("Dieser Mac kann nicht nach Touch ID oder dem Passwort fragen.")
	}
	type answer struct {
		ok   bool
		code int
		text string
	}
	got := make(chan answer, 1)
	withPool(func() {
		context := objc.ID(objc.GetClass("LAContext")).Send(sel("new"))
		block := objc.NewBlock(func(_ objc.Block, ok bool, err objc.ID) {
			a := answer{ok: ok}
			if err != 0 {
				a.code, a.text = objc.Send[int](err, sel("code")), objc.Send[string](err.Send(sel("localizedDescription")), sel("UTF8String"))
			}
			got <- a
		})
		const ownerAuthentication = 2 // Touch ID, a watch, or the password of the Mac
		context.Send(sel("evaluatePolicy:localizedReason:reply:"), ownerAuthentication, str(reason), block)
		block.Release()
		context.Send(sel("autorelease")) // it keeps itself alive until it has answered
	})
	a := <-got
	const failed, userCancel, systemCancel, appCancel = -1, -2, -4, -9
	switch {
	case a.ok:
		return nil
	case a.code == failed, a.code == userCancel, a.code == systemCancel, a.code == appCancel:
		return lang.Error("Touch ID abgebrochen, nichts geändert. Erneut klicken.")
	}
	return errors.New("Touch ID: " + a.text)
}
