//go:build darwin && !ios

package macos

import (
	"fmt"
	"sync"

	"github.com/ebitengine/purego"
)

const (
	kCGEventSourceStateCombinedSessionState int32  = 0
	kVKANSIV                                uint16 = 0x09
	kCGEventFlagMaskCommand                 uint64 = 0x00100000
	kCGSessionEventTap                      uint32 = 1
)

var (
	cgOnce sync.Once
	cgErr  error

	cgEventSourceCreate        func(stateID int32) uintptr
	cgEventCreateKeyboardEvent func(source uintptr, virtualKey uint16, keyDown bool) uintptr
	cgEventSetFlags            func(event uintptr, flags uint64)
	cgEventPost                func(tap uint32, event uintptr)
	cfRelease                  func(cf uintptr)
)

func initCG() error {
	cgOnce.Do(func() {
		cg, err := purego.Dlopen("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			cgErr = fmt.Errorf("dlopen CoreGraphics: %w", err)
			return
		}
		cf, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			cgErr = fmt.Errorf("dlopen CoreFoundation: %w", err)
			return
		}
		srcAddr, err := purego.Dlsym(cg, "CGEventSourceCreate")
		if err != nil {
			cgErr = err
			return
		}
		keyAddr, err := purego.Dlsym(cg, "CGEventCreateKeyboardEvent")
		if err != nil {
			cgErr = err
			return
		}
		flagAddr, err := purego.Dlsym(cg, "CGEventSetFlags")
		if err != nil {
			cgErr = err
			return
		}
		postAddr, err := purego.Dlsym(cg, "CGEventPost")
		if err != nil {
			cgErr = err
			return
		}
		relAddr, err := purego.Dlsym(cf, "CFRelease")
		if err != nil {
			cgErr = err
			return
		}
		purego.RegisterFunc(&cgEventSourceCreate, srcAddr)
		purego.RegisterFunc(&cgEventCreateKeyboardEvent, keyAddr)
		purego.RegisterFunc(&cgEventSetFlags, flagAddr)
		purego.RegisterFunc(&cgEventPost, postAddr)
		purego.RegisterFunc(&cfRelease, relAddr)
	})
	return cgErr
}

// SimulatePaste synthesizes a Cmd+V keystroke at the session event tap.
// Caller must ensure Accessibility permission is granted and the target app is focused.
func SimulatePaste() error {
	if err := initCG(); err != nil {
		return fmt.Errorf("simulate paste init: %w", err)
	}
	src := cgEventSourceCreate(kCGEventSourceStateCombinedSessionState)
	if src != 0 {
		defer cfRelease(src)
	}
	down := cgEventCreateKeyboardEvent(src, kVKANSIV, true)
	up := cgEventCreateKeyboardEvent(src, kVKANSIV, false)
	if down != 0 {
		defer cfRelease(down)
		cgEventSetFlags(down, kCGEventFlagMaskCommand)
		cgEventPost(kCGSessionEventTap, down)
	}
	if up != 0 {
		defer cfRelease(up)
		cgEventSetFlags(up, kCGEventFlagMaskCommand)
		cgEventPost(kCGSessionEventTap, up)
	}
	return nil
}
