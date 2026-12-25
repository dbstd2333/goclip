//go:build darwin && !ios

package macos

import (
	"fmt"
	"strings"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

type id = objc.ID

var (
	objcOnce sync.Once

	poolPush func() uintptr
	poolPop  func(uintptr)

	msgID         func(obj id, sel objc.SEL) id
	msgInt        func(obj id, sel objc.SEL) int
	msgUint       func(obj id, sel objc.SEL) uint
	msgBool       func(obj id, sel objc.SEL) bool
	msgIDArg      func(obj id, sel objc.SEL, a id) id
	msgBoolIDArg  func(obj id, sel objc.SEL, a id) bool
	msgSetIDID    func(obj id, sel objc.SEL, a, b id) bool
	msgDataBytes  func(obj id, sel objc.SEL) uintptr
	msgDataWithBP func(cls id, sel objc.SEL, bytes uintptr, length uint) id
	msgRepType    func(obj id, sel objc.SEL, fileType uint, props id) id
	msgUTF8       func(obj id, sel objc.SEL) uintptr
	msgStrWithUTF func(cls id, sel objc.SEL, cstr uintptr) id
	msgArrayIdx   func(obj id, sel objc.SEL, idx uint) id
)

func initObjC() {
	objcOnce.Do(func() {
		libObjC, err := purego.Dlopen("/usr/lib/libobjc.A.dylib", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			panic(fmt.Sprintf("goclip: dlopen libobjc: %v", err))
		}
		// Ensure AppKit and Foundation frameworks are loaded.
		if _, err := purego.Dlopen("/System/Library/Frameworks/AppKit.framework/AppKit", purego.RTLD_NOW|purego.RTLD_GLOBAL); err != nil {
			panic(fmt.Sprintf("goclip: dlopen AppKit: %v", err))
		}
		pushAddr, err := purego.Dlsym(libObjC, "objc_autoreleasePoolPush")
		if err != nil {
			panic(fmt.Sprintf("goclip: dlsym objc_autoreleasePoolPush: %v", err))
		}
		popAddr, err := purego.Dlsym(libObjC, "objc_autoreleasePoolPop")
		if err != nil {
			panic(fmt.Sprintf("goclip: dlsym objc_autoreleasePoolPop: %v", err))
		}
		sendAddr, err := purego.Dlsym(libObjC, "objc_msgSend")
		if err != nil {
			panic(fmt.Sprintf("goclip: dlsym objc_msgSend: %v", err))
		}
		purego.RegisterFunc(&poolPush, pushAddr)
		purego.RegisterFunc(&poolPop, popAddr)

		purego.RegisterFunc(&msgID, sendAddr)
		purego.RegisterFunc(&msgInt, sendAddr)
		purego.RegisterFunc(&msgUint, sendAddr)
		purego.RegisterFunc(&msgBool, sendAddr)
		purego.RegisterFunc(&msgIDArg, sendAddr)
		purego.RegisterFunc(&msgBoolIDArg, sendAddr)
		purego.RegisterFunc(&msgSetIDID, sendAddr)
		purego.RegisterFunc(&msgDataBytes, sendAddr)
		purego.RegisterFunc(&msgDataWithBP, sendAddr)
		purego.RegisterFunc(&msgRepType, sendAddr)
		purego.RegisterFunc(&msgUTF8, sendAddr)
		purego.RegisterFunc(&msgStrWithUTF, sendAddr)
		purego.RegisterFunc(&msgArrayIdx, sendAddr)
	})
}

func withPool(fn func()) {
	initObjC()
	pool := poolPush()
	defer poolPop(pool)
	fn()
}

func class(name string) id {
	return id(objc.GetClass(name))
}

func sel(name string) objc.SEL {
	return objc.RegisterName(name)
}

func nsString(s string) id {
	b := append([]byte(s), 0)
	return msgStrWithUTF(class("NSString"), sel("stringWithUTF8String:"), uintptr(unsafe.Pointer(&b[0])))
}

func goString(ns id) string {
	if ns == 0 {
		return ""
	}
	ptr := msgUTF8(ns, sel("UTF8String"))
	if ptr == 0 {
		return ""
	}
	p := *(**byte)(unsafe.Pointer(&ptr))
	var n int
	for *(*byte)(unsafe.Add(unsafe.Pointer(p), n)) != 0 {
		n++
	}
	if n == 0 {
		return ""
	}
	return strings.Clone(string(unsafe.Slice(p, n)))
}

func nsData(b []byte) id {
	if len(b) == 0 {
		return msgDataWithBP(class("NSData"), sel("dataWithBytes:length:"), 0, 0)
	}
	return msgDataWithBP(class("NSData"), sel("dataWithBytes:length:"), uintptr(unsafe.Pointer(&b[0])), uint(len(b)))
}

func nsDataLen(d id) int64 {
	if d == 0 {
		return 0
	}
	return int64(msgUint(d, sel("length")))
}

func goBytes(d id) []byte {
	n := nsDataLen(d)
	if n <= 0 {
		return nil
	}
	ptr := msgDataBytes(d, sel("bytes"))
	if ptr == 0 {
		return nil
	}
	p := *(**byte)(unsafe.Pointer(&ptr))
	out := make([]byte, n)
	copy(out, unsafe.Slice(p, n))
	return out
}

func arrayItems(arr id) []id {
	if arr == 0 {
		return nil
	}
	n := msgUint(arr, sel("count"))
	if n == 0 {
		return nil
	}
	out := make([]id, n)
	s := sel("objectAtIndex:")
	for i := range n {
		out[i] = msgArrayIdx(arr, s, i)
	}
	return out
}

func nsArray(items ...id) id {
	arr := msgID(msgID(class("NSMutableArray"), sel("alloc")), sel("init"))
	msgID(arr, sel("autorelease"))
	add := sel("addObject:")
	for _, it := range items {
		if it != 0 {
			msgIDArg(arr, add, it)
		}
	}
	return arr
}
