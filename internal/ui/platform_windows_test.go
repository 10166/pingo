//go:build windows

package ui

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"math"
	"os"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/10166/pingo/internal/core"
	"github.com/10166/pingo/internal/windows"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestLiveWindowsPlatform(t *testing.T) {
	if os.Getenv("PINGO_WINDOWS_LIVE") != "1" {
		t.Skip("requires Windows desktop")
	}
	p, err := windows.NewPlatform()
	if err != nil {
		t.Fatal(err)
	}
	defer p.Capturer.Close()
	ctx := context.Background()
	displays := p.Capturer.Displays()
	screens := mygo.Screen.Displays()
	if len(displays) != len(screens) {
		t.Fatalf("monitor counts %d vs %d", len(displays), len(screens))
	}
	logical := func(r mygo.Rectangle) core.LogicalRect {
		return core.LogicalRect{X: float64(r.X), Y: float64(r.Y), W: float64(r.Width), H: float64(r.Height)}
	}
	var primary core.DisplayInfo
	for _, d := range displays {
		t.Logf("display %+v", d)
		if d.IsPrimary {
			primary = d
		}
		match := false
		for _, screen := range screens {
			if d.ID == core.DisplayID(screen.ID) && d.Bounds == logical(screen.Bounds) && d.WorkArea == logical(screen.WorkArea) && d.Scale == screen.ScaleFactor && d.IsPrimary == screen.Primary {
				match = true
			}
		}
		if !match {
			t.Fatalf("MyGo displays differ: %+v", screens)
		}
		f, _, err := p.Capturer.CaptureDisplay(ctx, d.ID)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Release()
		if f.Width != d.PhysicalSize.W || f.Height != d.PhysicalSize.H || len(f.Pixels) != 4*f.Width*f.Height {
			t.Fatal("frame dimensions")
		}
		var rgb byte
		for i := 0; i < len(f.Pixels); i += 4 {
			rgb |= f.Pixels[i] | f.Pixels[i+1] | f.Pixels[i+2]
			if f.Pixels[i+3] != 255 {
				t.Fatal("non-opaque pixel")
			}
		}
		if rgb == 0 {
			t.Fatal("black desktop")
		}
	}
	if list, err := p.Inspector.ListVisibleWindows(); err != nil || len(list) == 0 {
		t.Fatalf("windows=%d err=%v", len(list), err)
	}
	for i := 0; ; i++ {
		point := mygo.Screen.CursorScreenPoint()
		pos := p.Inspector.CursorPosition()
		if float64(point.X) == pos.X && float64(point.Y) == pos.Y {
			break
		}
		if i == 10 {
			t.Fatalf("cursor %+v vs %+v", point, pos)
		}
		time.Sleep(30 * time.Millisecond)
	}
	// A vivid reference patch must disappear from GDI after exclusion.
	var w *mygo.Window
	mygo.RunOnMain(func() {
		w = mygo.NewWindow(mygo.WindowOptions{Title: "PinGo capture check", Frameless: true, Width: 180, Height: 180, Content: ui.View(func() {
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.RGBA(240, 10, 220, 1))).Children(func() {})
		})})
		w.SetAlwaysOnTop(true)
		w.SetBounds(mygo.Rectangle{X: int(primary.Bounds.X) + 100, Y: int(primary.Bounds.Y) + 100, Width: 180, Height: 180})
		w.Show()
	})
	defer w.Destroy()
	marker := func() bool {
		time.Sleep(450 * time.Millisecond)
		r := core.LogicalRect{X: primary.Bounds.X + 160, Y: primary.Bounds.Y + 160, W: 40, H: 40}
		f, err := p.Capturer.CaptureRect(ctx, primary.ID, r)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Release()
		n := 0
		for i := 0; i < len(f.Pixels); i += 4 {
			if f.Pixels[i] > 170 && f.Pixels[i+1] < 60 && f.Pixels[i+2] > 190 {
				n++
			}
		}
		return n > f.Width*f.Height/2
	}
	overlayMarker := func() bool {
		grab := p.Capturer.(interface {
			CaptureOverlay(context.Context, core.DisplayID) (*core.CapturedFrame, *core.CaptureTiming, error)
		})
		f, _, err := grab.CaptureOverlay(ctx, primary.ID)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Release()
		xy := int(math.Round(180 * primary.Scale))
		off := xy*f.BytesPerRow + xy*4
		px := f.Pixels[off : off+4]
		t.Logf("overlay sample %v", px)
		return math.Abs(float64(px[0])-240) < 6 && math.Abs(float64(px[1])-10) < 6 && math.Abs(float64(px[2])-220) < 6
	}

	if !marker() || !overlayMarker() {
		t.Fatal("reference patch missing before protection")
	}
	w.SetContentProtection(true)
	if marker() || overlayMarker() {
		t.Fatal("protected patch leaked into capture")
	}
}

func TestLiveWindowsPinPixels(t *testing.T) {
	if os.Getenv("PINGO_WINDOWS_LIVE") != "1" {
		t.Skip("requires Windows desktop")
	}
	p, err := windows.NewPlatform()
	if err != nil {
		t.Fatal(err)
	}
	defer p.Capturer.Close()
	screen := mygo.Screen.PrimaryDisplay()
	scale := screen.ScaleFactor
	pm := NewPinManager(PinActions{})
	for _, width := range []int{360, 361, 362, 363, 1200} {
		height := width - 120
		img := image.NewNRGBA(image.Rect(0, 0, width, height))
		for y := range height {
			for x := range width {
				v := byte((x + y) % 2 * 255)
				img.SetNRGBA(x, y, color.NRGBA{R: v, G: v, B: v, A: 255})
			}
		}
		r := core.LogicalRect{X: 120, Y: 120, W: float64(width) / scale, H: float64(height) / scale}
		var st *PinItemState
		mygo.RunOnMain(func() {
			st, err = pm.CreatePin(core.PinSpec{ID: "pixel-test", ContentType: core.PinImage, ScreenRect: r, Image: img, Scale: 1, Opacity: 1, HasShadow: true})
			if err == nil {
				st.win.SetContentProtection(false)
			}
		})
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(350 * time.Millisecond)
		if width == 1200 {
			mygo.RunOnMain(func() {
				if st.restoreImage == nil || st.Spec.Image != nil {
					t.Error("large pin not compacted")
				}
				restored := st.imageSpec().Image
				if restored == nil || !bytes.Equal(restored.Pix, img.Pix) {
					t.Error("pin pixels changed after compaction")
				}
				st.Touch()
			})
			time.Sleep(100 * time.Millisecond)
		}
		t.Logf("input %dx%d, scale %v, window %+v, client %+v", width, height, scale, st.win.Bounds(), st.win.ContentBounds())
		f, err := p.Capturer.CaptureRect(context.Background(), core.DisplayID(screen.ID), r)
		mygo.RunOnMain(pm.CloseAll)
		if err != nil {
			t.Fatal(err)
		}
		wrong, blur := 0, 0
		for y := 8; y < height-8; y++ {
			for x := 8; x < width-8; x++ {
				v := f.Pixels[y*f.BytesPerRow+x*4]
				if math.Abs(float64(v)-float64(img.NRGBAAt(x, y).R)) > 3 {
					wrong++
				}
				if v > 4 && v < 251 {
					blur++
				}
			}
		}
		f.Release()
		if wrong > 0 {
			t.Errorf("%d incorrect pixels, %d blurred", wrong, blur)
		}
	}
}

func TestLiveWindowsControlSnap(t *testing.T) {
	if os.Getenv("PINGO_WINDOWS_LIVE") != "1" {
		t.Skip("requires Windows desktop")
	}
	p, err := windows.NewPlatform()
	if err != nil {
		t.Fatal(err)
	}
	defer p.Capturer.Close()
	dll := syscall.NewLazyDLL("user32.dll")
	var h uintptr
	mygo.RunOnMain(func() {
		class, _ := syscall.UTF16PtrFromString("BUTTON")
		name, _ := syscall.UTF16PtrFromString("PinGo UIA")
		h, _, err = dll.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(name)), 0x90000000, 120, 120, 360, 180, 0, 0, 0, 0)
	})
	if h == 0 {
		t.Fatal(err)
	}
	defer mygo.RunOnMain(func() { dll.NewProc("DestroyWindow").Call(h) })
	scale := mygo.Screen.PrimaryDisplay().ScaleFactor
	r := core.LogicalRect{X: 120 / scale, Y: 120 / scale, W: 360 / scale, H: 180 / scale}
	pt := core.LogicalPoint{X: r.X + r.W/2, Y: r.Y + r.H/2}
	probe := p.Inspector.(interface {
		ElementAtForWindows(core.LogicalPoint, []core.WindowInfo) ([]core.UIElementInfo, error)
	})
	items, err := probe.ElementAtForWindows(pt, []core.WindowInfo{{ID: uint32(h), Bounds: r, IsOnScreen: true}})
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range items {
		if v.Role == "AXButton" && v.Title == "PinGo UIA" && v.Bounds.Contains(pt) {
			t.Logf("%+v", v)
			return
		}
	}
	t.Fatalf("no native button: %+v", items)
}

// A real full-screen MyGo frame loop. Measure UI frame callbacks rather
// than inferring panel scan-out or compositor presents from pointer events.
func TestWindowsDragFrames(t *testing.T) {
	if os.Getenv("PINGO_WINDOWS_LIVE") != "1" || os.Getenv("PINGO_PERF") != "1" {
		t.Skip("opt-in full-screen drag")
	}
	screen := mygo.Screen.PrimaryDisplay()
	b := screen.Bounds
	d := core.DisplayInfo{Bounds: core.LogicalRect{W: float64(b.Width), H: float64(b.Height)}, Scale: screen.ScaleFactor}
	size := d.Bounds.ToPhysical(d.Scale)
	img := liveBackdrop(size.W, size.H)
	samples := make(chan time.Duration, 1)
	var w *mygo.Window
	mygo.RunOnMain(func() {
		st := NewOverlayState(d, nil, OverlayActions{})
		st.BackdropImg = img
		st.Backdrop = bitmapFromPixels(img)
		st.DragMode = "select"
		st.DragStart = core.LogicalPoint{X: 80, Y: 80}
		st.Doc.AddItem(core.AnnotationItem{Tool: core.ToolRect, Bounds: core.LogicalRect{X: 20, Y: 20, W: 150, H: 70}, Style: st.Doc.Style()})
		w = mygo.NewWindow(mygo.WindowOptions{Title: "PinGo drag benchmark", Width: b.Width, Height: b.Height, DisableResize: true, Frameless: true, Transparent: true, Panel: true, Content: ui.View(func() {
			OverlayView(st)
			var start time.Time
			i := 0
			ui.OnFrame(func(f ui.Frame) bool {
				i++
				if i == 20 {
					start = time.Now()
				}
				if i == 260 {
					samples <- time.Since(start)
					return false
				}
				pt := core.LogicalPoint{X: d.Bounds.W * (.55 + .22*math.Sin(float64(i)*.04)), Y: d.Bounds.H * (.55 + .18*math.Cos(float64(i)*.06))}
				overlayDragMove(st, ui.PointerEvent{}, pt)
				st.Touch()
				return true
			})
		})})
		w.SetBounds(b)
		w.SetAlwaysOnTop(true)
		w.Show()
	})
	defer w.Destroy()
	select {
	case dt := <-samples:
		t.Logf("%v: 240 frame intervals in %v, %.1f Hz", size, dt, 240/dt.Seconds())
	case <-time.After(25 * time.Second):
		t.Fatal("frame timeout")
	}
}

func TestPackedPinPreservesAlpha(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 256, 128))
	for y := range 128 {
		for x := range 256 {
			src.SetNRGBA(x, y, color.NRGBA{R: 199, G: 30, B: 5, A: byte(x)})
		}
	}
	data, bmp := packPin(src)
	if bmp == nil {
		t.Fatal("pack failed")
	}
	got := unpackPin(data)
	if got == nil || !bytes.Equal(src.Pix, got.Pix) {
		t.Fatal("lossy alpha or color")
	}
}
