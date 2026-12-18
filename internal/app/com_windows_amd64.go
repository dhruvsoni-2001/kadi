package app

import (
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// object is a COM object of Windows. Its functions are called by their place in
// its table, which the interface definitions fix for good.
type object struct{ table *[64]uintptr }

// call runs a function of the object.
//
// The directive keeps what the pointers in args point to in place and alive
// until the call returns. That only works if they are written in the call
// itself, so never pass a list that was made before.
//
//go:uintptrescapes
func (o *object) call(function int, args ...uintptr) error {
	all := append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)
	if result, _, _ := syscall.SyscallN(o.table[function], all...); int32(result) < 0 {
		return syscall.Errno(uint32(result))
	}
	return nil
}

func (o *object) retain() { syscall.SyscallN(o.table[1], uintptr(unsafe.Pointer(o))) }

func (o *object) release() {
	if o != nil {
		syscall.SyscallN(o.table[2], uintptr(unsafe.Pointer(o)))
	}
}

// as returns another interface of the object, or nil if it has none. A newer
// version of an interface has the functions of all older ones first.
func (o *object) as(id string) *object {
	guid, err := windows.GUIDFromString(id)
	if err != nil {
		return nil
	}
	var other *object
	if o.call(0, uintptr(unsafe.Pointer(&guid)), uintptr(unsafe.Pointer(&other))) != nil {
		return nil
	}
	return other
}

// text returns a string that Windows made for the caller.
func (o *object) text(function int) (string, error) {
	var value *uint16
	err := o.call(function, uintptr(unsafe.Pointer(&value)))
	return take(value), err
}

// textOf is text for a function that also needs a name or an option.
//
//go:uintptrescapes
func (o *object) textOf(function int, about uintptr) (string, error) {
	var value *uint16
	err := o.call(function, about, uintptr(unsafe.Pointer(&value)))
	return take(value), err
}

// take copies a string of Windows and frees it.
func take(value *uint16) string {
	if value == nil {
		return ""
	}
	defer windows.CoTaskMemFree(unsafe.Pointer(value))
	return windows.UTF16PtrToString(value)
}

// handler is an object that Windows calls when something happens.
type handler struct {
	table  *[4]uintptr
	invoke func(first uintptr, second *object)
}

var handlerTable = [4]uintptr{
	syscall.NewCallback(func(h *handler, id *windows.GUID, out **handler) uintptr {
		if *id != (windows.GUID{Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}) { // IUnknown
			*out = nil
			return uintptr(windows.E_NOINTERFACE)
		}
		*out = h
		return 0
	}),
	syscall.NewCallback(func(*handler) uintptr { return 1 }), // kept alive by handlers
	syscall.NewCallback(func(*handler) uintptr { return 1 }),
	syscall.NewCallback(func(h *handler, first uintptr, second *object) uintptr {
		h.invoke(first, second)
		return 0
	}),
}

// handlers keeps every handler, because Windows holds pointers to them that Go
// doesn't know of. There is one window, so there are only a few.
var handlers []*handler

func newHandler(invoke func(first uintptr, second *object)) uintptr {
	h := &handler{&handlerTable, invoke}
	handlers = append(handlers, h)
	return uintptr(unsafe.Pointer(h))
}
