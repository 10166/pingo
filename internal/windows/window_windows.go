//go:build windows

package windows

import (
	"fmt"
	"github.com/10166/pingo/internal/core"
	"image"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

func (*desktop) CheckPermissions() core.PermissionStatus {
	return core.PermissionStatus{ScreenRecording: true, Accessibility: true}
}
func (*desktop) RequestScreenRecording() bool                              { return true }
func (*desktop) OpenPermissionSettings(string) error                       { return nil }
func (*desktop) ElementAt(core.LogicalPoint) ([]core.UIElementInfo, error) { return nil, nil }
func (d *desktop) CursorPosition() core.LogicalPoint {
	defer perMonitor()()
	var pt struct{ x, y int32 }
	ms := d.snapshot()
	if ok, _, _ := user.NewProc("GetCursorPos").Call(uintptr(unsafe.Pointer(&pt))); ok == 0 || len(ms) == 0 {
		return core.LogicalPoint{}
	}
	p := image.Pt(int(pt.x), int(pt.y))
	return owner(ms, image.Rectangle{Min: p, Max: p.Add(image.Pt(1, 1))}).cursor(p)
}
func processName(pid uint32) string {
	h, err := syscall.OpenProcess(0x1000, false, pid) // PROCESS_QUERY_LIMITED_INFORMATION
	if err != nil {
		return ""
	}
	defer syscall.CloseHandle(h)
	var buf [1024]uint16
	n := uint32(len(buf))
	if ok, _, _ := kernel.NewProc("QueryFullProcessImageNameW").Call(uintptr(h), 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n))); ok == 0 {
		return ""
	}
	name := filepath.Base(syscall.UTF16ToString(buf[:n]))
	return strings.TrimSuffix(name, filepath.Ext(name))
}

type enumeration struct {
	ms      []monitor
	windows []core.WindowInfo
	names   map[uint32]string
}

var enumWindow = syscall.NewCallback(func(h uintptr, e *enumeration) uintptr {
	if visible, _, _ := user.NewProc("IsWindowVisible").Call(h); visible == 0 {
		return 1
	}
	if minimized, _, _ := user.NewProc("IsIconic").Call(h); minimized != 0 {
		return 1
	}
	var pid, cloaked uint32
	user.NewProc("GetWindowThreadProcessId").Call(h, uintptr(unsafe.Pointer(&pid)))
	if pid == 0 || int(pid) == os.Getpid() {
		return 1
	}
	dwmAttribute.Call(h, 14, uintptr(unsafe.Pointer(&cloaked)), 4) // DWMWA_CLOAKED
	if cloaked != 0 {
		return 1
	}
	var b rect
	if hr, _, _ := dwmAttribute.Call(h, 9, uintptr(unsafe.Pointer(&b)), unsafe.Sizeof(b)); hr != 0 {
		if ok, _, _ := user.NewProc("GetWindowRect").Call(h, uintptr(unsafe.Pointer(&b))); ok == 0 {
			return 1
		}
	}
	r := b.image()
	m := owner(e.ms, r)
	if !m.pixels.Overlaps(r) {
		return 1
	}
	var title [512]uint16
	user.NewProc("GetWindowTextW").Call(h, uintptr(unsafe.Pointer(&title[0])), uintptr(len(title)))
	if _, ok := e.names[pid]; !ok {
		e.names[pid] = processName(pid)
	}
	e.windows = append(e.windows, core.WindowInfo{ID: uint32(h), OwnerPID: int32(pid), OwnerName: e.names[pid], Title: syscall.UTF16ToString(title[:]), Bounds: m.logical(r), IsOnScreen: true})
	return 1
})

func (d *desktop) ListVisibleWindows() ([]core.WindowInfo, error) {
	defer perMonitor()()
	e := enumeration{ms: d.snapshot(), names: make(map[uint32]string)}
	if len(e.ms) == 0 {
		return nil, fmt.Errorf("no displays")
	}
	if ok, _, err := user.NewProc("EnumWindows").Call(enumWindow, uintptr(unsafe.Pointer(&e))); ok == 0 {
		return nil, fmt.Errorf("EnumWindows: %w", err)
	}
	return e.windows, nil
}
