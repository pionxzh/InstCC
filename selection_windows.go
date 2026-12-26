package main

import (
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

type selection int

const (
	unknown selection = iota
	caret
	selected
	multiple
	protected
)

// A UIA provider can stall. Confine all COM pointers to a single MTA worker
// and never queue a stale selection request behind a blocked one.
type selectionRequest struct {
	pid   uint32
	reply chan selection
}

var queries = make(chan selectionRequest)
var startAutomation = sync.OnceFunc(func() { go automationWorker() })

func (f focus) selection() selection {
	// Known editors identify themselves on copy. Skip the slower query.
	if f.code {
		return unknown
	}
	if f.edit {
		var left, right uint32
		ok, _, _ := user.NewProc("SendMessageTimeoutW").Call(f.control, 0xb0,
			uintptr(unsafe.Pointer(&left)), uintptr(unsafe.Pointer(&right)), 2, 30, 0)
		if ok != 0 {
			if left == right {
				return caret
			}
			return selected
		}
	}
	startAutomation()
	timeout := time.NewTimer(55 * time.Millisecond)
	defer timeout.Stop()
	q := selectionRequest{f.pid, make(chan selection, 1)}
	select {
	case queries <- q:
	case <-timeout.C:
		return unknown
	}
	select {
	case s := <-q.reply:
		return s
	case <-timeout.C:
		return unknown
	}
}

// Method slots include IUnknown, per UIAutomationClient.h.
type comObject struct{ vtable *[3]uintptr }

func (p *comObject) method(slot int) uintptr {
	return *(*uintptr)(unsafe.Add(unsafe.Pointer(p.vtable), uintptr(slot)*unsafe.Sizeof(uintptr(0))))
}
func (p *comObject) release() { syscall.SyscallN(p.method(2), uintptr(unsafe.Pointer(p))) }
func (p *comObject) object(slot int, args ...uintptr) *comObject {
	var obj *comObject
	var hr uintptr
	if len(args) == 0 {
		hr, _, _ = syscall.SyscallN(p.method(slot), uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&obj)))
	} else {
		hr, _, _ = syscall.SyscallN(p.method(slot), uintptr(unsafe.Pointer(p)), args[0], uintptr(unsafe.Pointer(&obj)))
	}
	if int32(hr) < 0 {
		return nil
	}
	return obj
}
func (p *comObject) number(slot int) int32 {
	var n int32
	hr, _, _ := syscall.SyscallN(p.method(slot), uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&n)))
	if int32(hr) < 0 {
		return -1
	}
	return n
}

func automationWorker() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	ole := windows.NewLazySystemDLL("ole32.dll")
	hr, _, _ := ole.NewProc("CoInitializeEx").Call(0, 0)
	var api *comObject
	if int32(hr) >= 0 {
		defer ole.NewProc("CoUninitialize").Call()
		cls, _ := windows.GUIDFromString("{FF48DBA4-60EF-4201-AA87-54103EEF594E}")
		iid, _ := windows.GUIDFromString("{30CBE57D-D9D0-452A-AB13-7AC5AC4825EE}")
		hr, _, _ = ole.NewProc("CoCreateInstance").Call(uintptr(unsafe.Pointer(&cls)), 0, 1, uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&api)))
		if int32(hr) < 0 {
			api = nil
		}
	}
	if api != nil {
		defer api.release()
	}
	for q := range queries {
		if api == nil {
			q.reply <- unknown
			continue
		}
		q.reply <- api.focusedSelection(q.pid)
	}
}

func (api *comObject) focusedSelection(pid uint32) selection {
	elem := api.object(8) // GetFocusedElement
	if elem == nil {
		return unknown
	}
	defer elem.release()
	if uint32(elem.number(20)) != pid {
		return unknown
	}
	if elem.number(35) == 1 {
		return protected
	}
	switch elem.number(21) {
	case 50004, 50030: // Edit, Document
	default:
		return unknown
	}
	pattern := elem.object(16, 10014) // GetCurrentPattern(UIA_TextPatternId)
	if pattern == nil {
		return unknown
	}
	defer pattern.release()
	ranges := pattern.object(5) // GetSelection
	if ranges == nil {
		return unknown
	}
	defer ranges.release()
	n := ranges.number(3)
	if n > 1 {
		return multiple
	}
	if n != 1 {
		return unknown
	}
	r := ranges.object(4, 0)
	if r == nil {
		return unknown
	}
	defer r.release()
	var cmp int32
	hr, _, _ := syscall.SyscallN(r.method(5), uintptr(unsafe.Pointer(r)), 0, uintptr(unsafe.Pointer(r)), 1, uintptr(unsafe.Pointer(&cmp)))
	if int32(hr) < 0 {
		return unknown
	}
	if cmp == 0 {
		return caret
	}
	return selected
}
