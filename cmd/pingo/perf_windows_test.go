//go:build windows

package main

import (
	"context"
	"image"
	"image/color"
	"image/draw"
	"os"
	"runtime"
	"runtime/pprof"
	"slices"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/10166/pingo/internal/core"
	"github.com/10166/pingo/internal/ui"
	"github.com/egoist/mygo"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
)

func workingMiB(t *testing.T) float64 {
	t.Helper()
	var m struct {
		size, faults  uint32
		peak, working uintptr
		rest          [6]uintptr
	}
	m.size = uint32(unsafe.Sizeof(m))
	ok, _, err := syscall.NewLazyDLL("kernel32.dll").NewProc("K32GetProcessMemoryInfo").Call(^uintptr(0), uintptr(unsafe.Pointer(&m)), uintptr(m.size))
	if ok == 0 {
		t.Fatal(err)
	}
	var stats runtime.MemStats
	runtime.ReadMemStats(&stats)
	// Each PSAPI_WORKING_SET_BLOCK describes one resident 4 KiB page.
	pages := make([]uintptr, m.working/4096+4096)
	ok, _, err = syscall.NewLazyDLL("kernel32.dll").NewProc("K32QueryWorkingSet").Call(^uintptr(0), uintptr(unsafe.Pointer(&pages[0])), uintptr(len(pages))*unsafe.Sizeof(pages[0]))
	if ok == 0 {
		t.Fatal(err)
	}
	var private, shareable int
	for _, page := range pages[1 : 1+pages[0]] {
		if page&(1<<8) == 0 {
			private++
		} else {
			shareable++
		}
	}
	t.Logf("private %.1f shareable %.1f Go heap %.1f Go resident estimate %.1f MiB", float64(private)/256, float64(shareable)/256, float64(stats.HeapAlloc)/(1<<20), float64(stats.Sys-stats.HeapReleased)/(1<<20))
	return float64(m.working) / (1 << 20)
}

// Set PINGO_WINDOWS_LIVE=1 and PINGO_PERF=1. Uses no persistent history
// or system clipboard. Measures dispatch to overlay readiness, not scan-out.
func TestWindowsPerf(t *testing.T) {
	if os.Getenv("PINGO_WINDOWS_LIVE") != "1" || os.Getenv("PINGO_PERF") != "1" {
		t.Skip("opt-in 50 desktop cycles")
	}
	p, err := newPlatform()
	if err != nil {
		t.Fatal(err)
	}
	defer p.Capturer.Close()
	var c *AppController
	mygo.RunOnMain(func() { c = NewAppController(p, nil, nil, &memClipboard{}) })
	time.Sleep(time.Second)
	t.Logf("before shell %.1f MiB", workingMiB(t))
	mygo.RunOnMain(func() { c.overlayCtrl.Prewarm(c.primaryLogicalDisplay()) })
	time.Sleep(2 * time.Second)
	t.Logf("window only %.1f", workingMiB(t))
	if err := p.Capturer.Warmup(context.Background()); err != nil {
		t.Fatal(err)
	}
	baseline := workingMiB(t)
	t.Logf("shell %.1f MiB", baseline)
	var readyTimes, freezeTimes, attachTimes []time.Duration
	var alloc runtime.MemStats
	runtime.ReadMemStats(&alloc)
	baseAlloc := alloc.TotalAlloc
	for i := range 50 {
		var start time.Time
		var ready chan struct{}
		mygo.RunOnMain(func() {
			start = time.Now()
			c.BeginCapture(intentStandard)
			ready = c.captureReady
		})
		select {
		case <-ready:
		case <-time.After(5 * time.Second):
			t.Fatal("timeout")
		}
		attachTimes = append(attachTimes, time.Since(start))
		mygo.RunOnMain(func() {
			if !c.overlayCtrl.IsActive() || c.activeFrame == nil {
				t.Error("capture missing")
				return
			}
			readyTimes = append(readyTimes, c.interactive)
			freezeTimes = append(freezeTimes, c.frozen)
			st := c.overlayCtrl.State()
			st.HasSelection = true
			st.Selection = core.LogicalRect{X: 80, Y: 80, W: 320, H: 200}
			st.Doc.AddItem(core.AnnotationItem{Tool: core.ToolRect, Bounds: core.LogicalRect{X: 10, Y: 20, W: 75, H: 55}, Style: st.Doc.Style()})
			st.Touch()
		})
		if t.Failed() {
			return
		}
		time.Sleep(25 * time.Millisecond)
		mygo.RunOnMain(c.handleOverlayCancel)
		if i%10 == 9 {
			t.Logf("cycle %d working set %.1f MiB", i+1, workingMiB(t))
		}
	}
	runtime.ReadMemStats(&alloc)
	t.Logf("allocated %.1f MiB/cycle", float64(alloc.TotalAlloc-baseAlloc)/50/(1<<20))
	for name, d := range map[string][]time.Duration{"interactive": readyTimes, "freeze": freezeTimes, "attached": attachTimes} {
		slices.Sort(d)
		t.Logf("%s p50=%v p95=%v", name, d[24], d[47])
	}
	time.Sleep(3 * time.Second)
	if path := os.Getenv("PINGO_HEAP"); path != "" {
		f, e := os.Create(path)
		if e != nil {
			t.Fatal(e)
		}
		_ = pprof.WriteHeapProfile(f)
		f.Close()
	}
	after := workingMiB(t)
	runtime.ReadMemStats(&alloc)
	t.Logf("after 3s %.1f MiB delta %.1f heap %.1f MiB", after, after-baseline, float64(alloc.HeapAlloc)/(1<<20))
	mygo.RunOnMain(func() {
		img := image.NewNRGBA(image.Rect(0, 0, 1920, 1080))
		draw.Draw(img, img.Bounds(), image.White, image.Point{}, draw.Src)
		if os.Getenv("PINGO_PIN_TEXT") == "1" {
			drawer := font.Drawer{Dst: img, Src: image.Black, Face: basicfont.Face7x13}
			for i := range 48 {
				y := i * 22
				draw.Draw(img, image.Rect(40, y, 140+i*29, y+16), image.NewUniform(color.NRGBA{R: 64, G: byte(120 + i), B: 221, A: 255}), image.Point{}, draw.Src)
				drawer.Dot = fixed.P(155+i*29, y+13)
				drawer.DrawString("PinGo   1080p: text and bars")
			}
		}
		scale := c.primaryLogicalDisplay().Scale
		_, err := c.pinMgr.CreatePin(core.PinSpec{ID: "perf", ContentType: core.PinImage, Image: img, Scale: 1, Opacity: 1, HasShadow: true, ScreenRect: core.LogicalRect{X: 80, Y: 80, W: 1920 / scale, H: 1080 / scale}})
		if err != nil {
			t.Error(err)
		}
	})
	time.Sleep(time.Second)
	t.Logf("1080p pin delta %.1f MiB", workingMiB(t)-after)
	mygo.RunOnMain(c.pinMgr.CloseAll)
	for intent, expected := range map[captureIntent]ui.OverlayIntent{intentQuickOCR: ui.IntentQuickOCR, intentScroll: ui.IntentScroll} {
		var next chan struct{}
		mygo.RunOnMain(func() { c.BeginCapture(intent); next = c.captureReady })
		select {
		case <-next:
		case <-time.After(5 * time.Second):
			t.Fatal("timeout after idle")
		}
		mygo.RunOnMain(func() {
			if c.overlayCtrl.State().Intent != expected {
				t.Errorf("lost intent %v", intent)
			}
			if c.overlayCtrl.State().BackdropImg == nil {
				t.Error("no backdrop after idle")
			}
			c.handleOverlayCancel()
		})
	}
	// Cancel before the first worker can re-enter the UI thread. A stale
	// result must neither revive the overlay nor replace the next backdrop.
	for round := range 5 {
		var cancelled, restarted chan struct{}
		mygo.RunOnMain(func() {
			c.BeginCapture(intentStandard)
			cancelled = c.captureReady
			c.handleOverlayCancel()
			c.BeginCapture(intentScroll)
			restarted = c.captureReady
		})
		for _, done := range []chan struct{}{cancelled, restarted} {
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("timeout on rapid restart")
			}
		}
		mygo.RunOnMain(func() {
			st := c.overlayCtrl.State()
			if !c.overlayCtrl.IsActive() || st.Intent != ui.IntentScroll || st.Captured == nil || st.Captured != c.activeFrame {
				t.Error("stale frame after rapid restart")
			}
			c.handleOverlayCancel()
		})
		time.Sleep(3 * time.Second)
		t.Logf("idle after restart %d: %.1f MiB", round+1, workingMiB(t))
	}
}
