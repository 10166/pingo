//go:build windows

package windows

import (
	"fmt"
	"unsafe"

	"github.com/10166/pingo/internal/capture"
	"github.com/10166/pingo/internal/core"
)

const (
	topmost    = ^uintptr(0)
	noSize     = 1
	noMove     = 2
	noZOrder   = 4
	noActivate = 16
	hideWindow = 128
)

func position(h, x, y, w, height, flags uintptr) error {
	defer perMonitor()()
	if ok, _, err := procSetWindowPos.Call(h, topmost, x, y, w, height, flags); ok == 0 {
		return fmt.Errorf("SetWindowPos: %w", err)
	}
	return nil
}

func (*desktop) ElevateToOverlay(h uintptr) error {
	return position(h, 0, 0, 0, 0, noMove|noSize|noActivate)
}

func (*desktop) OrderOutAndShrink(h uintptr) error {
	return position(h, 0, 0, 1, 1, noMove|noZOrder|noActivate|hideWindow)
}

func (d *desktop) SetOverlayFrame(h uintptr, r core.LogicalRect) error {
	display, ok := capture.ResolveActiveDisplay(d.Displays(), core.LogicalPoint{X: r.X + r.W/2, Y: r.Y + r.H/2})
	if ok {
		for _, m := range d.snapshot() {
			if m.ID == display.ID {
				p := m.physical(r)
				return position(h, uintptr(p.Min.X), uintptr(p.Min.Y), uintptr(p.Dx()), uintptr(p.Dy()), noActivate)
			}
		}
	}
	return fmt.Errorf("no monitor for overlay")
}

// ResizePinPixels preserves the exact bitmap dimensions between integer DIPs.
func ResizePinPixels(h uintptr, width, height int) error {
	return position(h, 0, 0, uintptr(width), uintptr(height), noMove|noZOrder|noActivate)
}

// Reapply affinity after hiding/resizing the shell. Use the parallel path
// only when the OS confirms exclusion rather than a black placeholder.
func (*desktop) ExcludedFromCapture(h uintptr) bool {
	if ok, _, _ := user.NewProc("SetWindowDisplayAffinity").Call(h, 0x11); ok == 0 {
		return false
	}
	var mode uint32
	ok, _, _ := user.NewProc("GetWindowDisplayAffinity").Call(h, uintptr(unsafe.Pointer(&mode)))
	return ok != 0 && mode == 0x11
}
