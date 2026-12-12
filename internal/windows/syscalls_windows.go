//go:build windows

package windows

import (
	"image"
	"runtime"
	"syscall"
)

var (
	user                           = syscall.NewLazyDLL("user32.dll")
	gdi                            = syscall.NewLazyDLL("gdi32.dll")
	kernel                         = syscall.NewLazyDLL("kernel32.dll")
	dpiContext                     = user.NewProc("SetThreadDpiAwarenessContext")
	monitorDPI                     = syscall.NewLazyDLL("shcore.dll").NewProc("GetDpiForMonitor")
	dwmAttribute                   = syscall.NewLazyDLL("dwmapi.dll").NewProc("DwmGetWindowAttribute")
	procBitBlt                     = gdi.NewProc("BitBlt")
	procCreateCompatibleDC         = gdi.NewProc("CreateCompatibleDC")
	procCreateDIBSection           = gdi.NewProc("CreateDIBSection")
	procDeleteDC                   = gdi.NewProc("DeleteDC")
	procDeleteObject               = gdi.NewProc("DeleteObject")
	procEnumDisplayMonitors        = user.NewProc("EnumDisplayMonitors")
	procEnumWindows                = user.NewProc("EnumWindows")
	procGdiFlush                   = gdi.NewProc("GdiFlush")
	procGetCursorPos               = user.NewProc("GetCursorPos")
	procGetDC                      = user.NewProc("GetDC")
	procGetMonitorInfoW            = user.NewProc("GetMonitorInfoW")
	procGetWindowRect              = user.NewProc("GetWindowRect")
	procGetWindowTextW             = user.NewProc("GetWindowTextW")
	procGetWindowThreadProcessId   = user.NewProc("GetWindowThreadProcessId")
	procIsIconic                   = user.NewProc("IsIconic")
	procIsWindowVisible            = user.NewProc("IsWindowVisible")
	procQueryFullProcessImageNameW = kernel.NewProc("QueryFullProcessImageNameW")
	procReleaseDC                  = user.NewProc("ReleaseDC")
	procSelectObject               = gdi.NewProc("SelectObject")
	procSetWindowPos               = user.NewProc("SetWindowPos")
)

func perMonitor() func() {
	runtime.LockOSThread()
	old, _, _ := dpiContext.Call(^uintptr(3)) // DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2
	return func() {
		if old != 0 {
			dpiContext.Call(old)
		}
		runtime.UnlockOSThread()
	}
}

type rect struct{ left, top, right, bottom int32 }

func (r rect) image() image.Rectangle {
	return image.Rect(int(r.left), int(r.top), int(r.right), int(r.bottom))
}
