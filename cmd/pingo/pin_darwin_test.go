package main

import (
	"image"
	"math"
	"os"
	"testing"
	"time"

	"github.com/10166/pingo/internal/core"
	"github.com/10166/pingo/internal/ui"
	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
	"github.com/egoist/mygo"
)

// Drive NSApplication's actual dispatch, including its local event monitors,
// without posting anything to other applications or moving the pointer.
func TestLivePinMagnify(t *testing.T) {
	if os.Getenv("PINGO_MACOS_LIVE") != "1" {
		t.Skip("requires a live macOS desktop")
	}
	pm := ui.NewPinManager(ui.PinActions{})
	defer mygo.RunOnMain(pm.CloseAll)
	var st *ui.PinItemState
	var win *mygo.Window
	mygo.RunOnMain(func() {
		st, _ = pm.CreatePin(core.PinSpec{
			ID: "magnify", Image: image.NewNRGBA(image.Rect(0, 0, 200, 160)),
			ScreenRect: core.LogicalRect{X: 150, Y: 150, W: 200, H: 160},
		})
		for _, w := range mygo.Windows() {
			if w.Title() == "PinGo Pin magnify" {
				win = w
			}
		}
	})
	if win == nil {
		t.Fatal("missing pin window")
	}
	time.Sleep(180 * time.Millisecond)
	mygo.RunOnMain(func() {
		sendPinMagnify(t, win, 0.5)
	})
	time.Sleep(100 * time.Millisecond)
	mygo.RunOnMain(func() {
		if math.Abs(st.Spec.Scale-1.5) > 0.001 || win.Bounds() != (mygo.Rectangle{X: 110, Y: 110, Width: 300, Height: 240}) {
			t.Errorf("unexpected magnification: scale %v bounds %+v", st.Spec.Scale, win.Bounds())
		}
		sendPinMagnify(t, win, -0.5)
		if math.Abs(st.Spec.Scale-0.75) > 0.001 || win.Bounds() != (mygo.Rectangle{X: 150, Y: 190, Width: 150, Height: 120}) {
			t.Errorf("unexpected reduction: scale %v bounds %+v", st.Spec.Scale, win.Bounds())
		}
	})
}

func sendPinMagnify(t *testing.T, w *mygo.Window, delta float64) {
	t.Helper()
	var setType func(uintptr, uint32)
	var setInteger func(uintptr, uint32, int64)
	var setDouble func(uintptr, uint32, float64)
	purego.RegisterLibFunc(&setType, purego.RTLD_DEFAULT, "CGEventSetType")
	purego.RegisterLibFunc(&setInteger, purego.RTLD_DEFAULT, "CGEventSetIntegerValueField")
	purego.RegisterLibFunc(&setDouble, purego.RTLD_DEFAULT, "CGEventSetDoubleValueField")
	win := objc.ID(w.NativeHandle())
	event := objc.ID(objc.GetClass("NSEvent"))
	type point struct{ X, Y float64 }
	var mouse func(objc.ID, objc.SEL, uint, point, uint, float64, int, uintptr, int, int, float32) objc.ID
	purego.RegisterLibFunc(&mouse, purego.RTLD_DEFAULT, "objc_msgSend")
	ev := mouse(event, objc.RegisterName("mouseEventWithType:location:modifierFlags:timestamp:windowNumber:context:eventNumber:clickCount:pressure:"), 5, point{80, 80}, 0, 0, int(win.Send(objc.RegisterName("windowNumber"))), 0, 0, 0, 0)
	cg := uintptr(ev.Send(objc.RegisterName("CGEvent")))
	// Same synthetic HID zoom event used by MyGo's darwin TestPinch.
	setType(cg, 29)
	setInteger(cg, 110, 8)
	setDouble(cg, 113, delta)
	ev = event.Send(objc.RegisterName("eventWithCGEvent:"), cg)
	if ev.Send(objc.RegisterName("type")) != 30 || ev.Send(objc.RegisterName("window")) != win {
		t.Error("failed to construct magnify event")
		return
	}

	app := objc.ID(objc.GetClass("NSApplication")).Send(objc.RegisterName("sharedApplication"))
	app.Send(objc.RegisterName("sendEvent:"), ev)
}
