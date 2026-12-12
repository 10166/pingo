//go:build windows

package windows

import (
	"fmt"
	"runtime"
	"syscall"
	"unsafe"

	win "golang.org/x/sys/windows"
)

var (
	combase        = syscall.NewLazyDLL("combase.dll")
	roInitialize   = combase.NewProc("RoInitialize")
	roUninitialize = combase.NewProc("RoUninitialize")
	roFactory      = combase.NewProc("RoGetActivationFactory")
	rawString      = combase.NewProc("WindowsGetStringRawBuffer")
	newString      = combase.NewProc("WindowsCreateString")
	deleteString   = combase.NewProc("WindowsDeleteString")
	moveMemory     = kernel.NewProc("RtlMoveMemory")
)

func hresult(hr uintptr, op string) error {
	if int32(hr) < 0 {
		return fmt.Errorf("%s: HRESULT %#08x", op, uint32(hr))
	}
	return nil
}

func apartment(fn func() error) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	hr, _, _ := roInitialize.Call(1) // RO_INIT_MULTITHREADED
	if err := hresult(hr, "RoInitialize"); err != nil {
		return err
	}
	defer roUninitialize.Call()
	return fn()
}

type object struct{ vt *[64]uintptr }

func guid(id string) *win.GUID {
	g, err := win.GUIDFromString("{" + id + "}")
	if err != nil {
		panic(err)
	}
	return &g
}

// Slots follow the Windows SDK ABI, including IUnknown (0-2) and,
// for WinRT, IInspectable (3-5). Keep Go out-parameters alive across calls.
//
//go:uintptrescapes
func (o *object) call(slot int, args ...uintptr) error {
	if o == nil {
		return fmt.Errorf("missing COM object for slot %d", slot)
	}
	hr, _, _ := syscall.SyscallN(o.vt[slot], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
	if int32(hr) < 0 {
		return hresult(hr, fmt.Sprintf("COM slot %d", slot))
	}
	return nil
}
func (o *object) release() {
	if o != nil {
		syscall.SyscallN(o.vt[2], uintptr(unsafe.Pointer(o)))
	}
}

//go:uintptrescapes
func (o *object) get(slot int, args ...uintptr) (*object, error) {
	var v *object
	var pin runtime.Pinner
	pin.Pin(&v)
	defer pin.Unpin()
	err := o.call(slot, append(args, uintptr(unsafe.Pointer(&v)))...)
	return v, err
}
func (o *object) query(id string) (*object, error) {
	return o.get(0, uintptr(unsafe.Pointer(guid(id))))
}
func (o *object) number(slot int) (uint32, error) {
	var v uint32
	err := o.call(slot, uintptr(unsafe.Pointer(&v)))
	return v, err
}
func (o *object) text(slot int) (string, error) {
	var h uintptr
	if err := o.call(slot, uintptr(unsafe.Pointer(&h))); err != nil {
		return "", err
	}
	if h == 0 {
		return "", nil
	}
	defer deleteString.Call(h)
	var n uint32
	p, _, _ := rawString.Call(h, uintptr(unsafe.Pointer(&n)))
	if n == 0 {
		return "", nil
	}
	buf := make([]uint16, n)
	moveMemory.Call(uintptr(unsafe.Pointer(&buf[0])), p, uintptr(n)*2)
	return syscall.UTF16ToString(buf), nil
}
func factory(class, id string) (*object, error) {
	name, err := syscall.UTF16FromString(class)
	if err != nil {
		return nil, err
	}
	var h uintptr
	hr, _, _ := newString.Call(uintptr(unsafe.Pointer(&name[0])), uintptr(len(name)-1), uintptr(unsafe.Pointer(&h)))
	if err := hresult(hr, "WindowsCreateString"); err != nil {
		return nil, err
	}
	defer deleteString.Call(h)
	var out *object
	hr, _, _ = roFactory.Call(h, uintptr(unsafe.Pointer(guid(id))), uintptr(unsafe.Pointer(&out)))
	return out, hresult(hr, class)
}

// each visits each borrowed item from a WinRT IVectorView.
func (o *object) each(fn func(*object) error) error {
	n, err := o.number(7)
	if err != nil {
		return err
	}
	for i := range n {
		item, err := o.get(6, uintptr(i))
		if err != nil {
			return err
		}
		err = fn(item)
		item.release()
		if err != nil {
			return err
		}
	}
	return nil
}
