package ui

import (
	"github.com/ebitengine/purego/objc"
	"github.com/egoist/mygo/ui"
)

func configurePinPanel(st *PinItemState) {
	win := objc.ID(st.win.NativeHandle())
	// MyGo's frameless panels still have a hidden title bar. AppKit constrains
	// titled windows to the work area, including on setFrame:display:.
	const nonactivatingPanel = 1 << 7
	win.Send(objc.RegisterName("setStyleMask:"), uintptr(nonactivatingPanel))
	syncPinWindowBounds(st)

	// Inactive panels can miss magnifyWithEvent: at the content view. Handle
	// only this panel's magnifications before responder dispatch. Consuming
	// them here prevents a second zoom via OnPinch when the panel is key.
	const magnifyMask = 1 << 30
	events := objc.ID(objc.GetClass("NSEvent"))
	block := objc.NewBlock(func(_ objc.Block, ev objc.ID) objc.ID {
		if ev.Send(objc.RegisterName("window")) != win || st.win == nil || st.Spec.ClickThrough || st.Spec.Collapsed {
			return ev
		}
		type point struct{ X, Y float64 }
		p := objc.Send[point](ev, objc.RegisterName("locationInWindow"))
		scale := 1 + objc.Send[float64](ev, objc.RegisterName("magnification"))
		handlePinPinch(st, ui.Pinch{X: float32(p.X), Y: float32(float64(st.win.Bounds().Height) - p.Y), Scale: float32(scale)})
		return 0
	})
	defer block.Release()
	monitor := events.Send(objc.RegisterName("addLocalMonitorForEventsMatchingMask:handler:"), uintptr(magnifyMask), uintptr(block))
	if monitor != 0 {
		monitor.Send(objc.RegisterName("retain"))
		st.win.OnClosed(func() {
			events.Send(objc.RegisterName("removeMonitor:"), monitor)
			monitor.Send(objc.RegisterName("release"))
		})
	}
}
