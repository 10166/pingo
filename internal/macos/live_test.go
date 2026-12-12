//go:build darwin

package macos

import (
	"context"
	"image"
	"image/color"
	"os"
	"runtime"
	"testing"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"

	"github.com/10166/pingo/internal/core"
)

func requireLive(t *testing.T) {
	t.Helper()
	if os.Getenv("PINGO_MACOS_LIVE") != "1" {
		t.Skip("skipping live macOS test (set PINGO_MACOS_LIVE=1 to run)")
	}
}

func TestLiveCGWindowListAndInspector(t *testing.T) {
	requireLive(t)
	p, err := NewPlatform()
	if err != nil {
		t.Fatalf("NewPlatform failed: %v", err)
	}
	defer p.Capturer.Close()

	perms := p.Inspector.CheckPermissions()
	t.Logf("TCC permissions: ScreenRecording=%v Accessibility=%v", perms.ScreenRecording, perms.Accessibility)
	t.Logf("Displays: %+v", p.Capturer.Displays())

	start := time.Now()
	wins, err := p.Inspector.ListVisibleWindows()
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("ListVisibleWindows failed: %v", err)
	}
	t.Logf("ListVisibleWindows returned %d windows in %v", len(wins), elapsed)
	for i, w := range wins {
		if i < 5 {
			t.Logf("  win[%d]: id=%d pid=%d owner=%q title=%q bounds=%+v layer=%d",
				i, w.ID, w.OwnerPID, w.OwnerName, w.Title, w.Bounds, w.Layer)
		}
	}

	cur := p.Inspector.CursorPosition()
	t.Logf("CursorPosition: %+v", cur)

	elems, err := p.Inspector.ElementAt(cur)
	if err != nil {
		t.Fatalf("ElementAt failed: %v", err)
	}
	t.Logf("ElementAt(%+v) returned %d elements (Accessibility=%v)", cur, len(elems), perms.Accessibility)
}

func TestLiveCaptureAndMetalBind(t *testing.T) {
	requireLive(t)
	p, err := NewPlatform()
	if err != nil {
		t.Fatalf("NewPlatform failed: %v", err)
	}
	defer p.Capturer.Close()

	perms := p.Inspector.CheckPermissions()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := p.Capturer.Warmup(ctx); err != nil {
		if !perms.ScreenRecording {
			t.Skipf("Screen Recording TCC not granted; Warmup returned expected error: %v", err)
		}
		t.Fatalf("Warmup failed: %v", err)
	}

	displays := p.Capturer.Displays()
	if len(displays) == 0 {
		t.Fatal("expected at least 1 active display")
	}
	t.Logf("Displays (%d): %+v", len(displays), displays)

	target := displays[0]
	for _, d := range displays {
		if d.IsPrimary {
			target = d
			break
		}
	}

	frame, timing, err := p.Capturer.CaptureDisplay(ctx, target.ID)
	if err != nil {
		t.Fatalf("CaptureDisplay failed: %v", err)
	}
	defer frame.Release()

	t.Logf("CaptureDisplay timing: SampleBufferReady=%.2fms MetalBind=%.4fms TotalFreeze=%.2fms",
		float64(timing.SampleBufferReadyNs)/1e6,
		float64(timing.MetalBindNs)/1e6,
		float64(timing.TotalFreezeNs)/1e6)

	if frame.IOSurfaceRef == 0 {
		t.Fatal("expected non-zero IOSurfaceRef")
	}
	if frame.MetalTexture == 0 {
		t.Fatal("expected non-zero MetalTexture")
	}
	if frame.Width <= 0 || frame.Height <= 0 {
		t.Fatalf("invalid frame dimensions %dx%d", frame.Width, frame.Height)
	}

	nrgba, err := FrameToNRGBA(frame)
	if err != nil {
		t.Fatalf("FrameToNRGBA failed: %v", err)
	}
	if nrgba.Bounds().Dx() != frame.Width || nrgba.Bounds().Dy() != frame.Height {
		t.Fatalf("NRGBA size %v != frame %dx%d", nrgba.Bounds(), frame.Width, frame.Height)
	}

	// Also test CaptureRect on a 200x200 logical region.
	rect := core.LogicalRect{
		X: target.Bounds.X + 20,
		Y: target.Bounds.Y + 20,
		W: 200,
		H: 200,
	}
	rFrame, err := p.Capturer.CaptureRect(ctx, target.ID, rect)
	if err != nil {
		t.Fatalf("CaptureRect failed: %v", err)
	}
	defer rFrame.Release()
	if len(rFrame.Pixels) == 0 {
		t.Fatal("expected non-empty Pixels from CaptureRect")
	}
	t.Logf("CaptureRect: %dx%d pixels=%d bytes", rFrame.Width, rFrame.Height, len(rFrame.Pixels))
}

func TestLiveMetalIOSurfaceBind(t *testing.T) {
	requireLive(t)
	p, err := NewPlatform()
	if err != nil {
		t.Fatalf("NewPlatform failed: %v", err)
	}
	defer p.Capturer.Close()

	var cvCreate func(allocator uintptr, width, height uint, pixelFormat uint32, attrs uintptr, out *uintptr) int32
	purego.RegisterLibFunc(&cvCreate, libCV, "CVPixelBufferCreate")

	const w, h = 1920, 1080
	var pb uintptr
	WithAutoreleasePool(func() {
		ioSurfKeyPtr, _ := purego.Dlsym(libCV, "kCVPixelBufferIOSurfacePropertiesKey")
		var ioSurfKey uintptr
		if ioSurfKeyPtr != 0 {
			ioSurfKey = **(**uintptr)(unsafe.Pointer(&ioSurfKeyPtr))
		}
		emptyDict := send(class("NSDictionary"), "dictionary")
		attrs := send(class("NSDictionary"), "dictionaryWithObject:forKey:", uintptr(emptyDict), ioSurfKey)
		if rc := cvCreate(0, w, h, cvPixelFormat32BGRA, uintptr(attrs), &pb); rc != 0 || pb == 0 {
			t.Fatalf("CVPixelBufferCreate failed: rc=%d pb=%d", rc, pb)
		}
	})
	defer cfRelease(pb)

	ioSurf := cvPixelBufferGetIOSurfaceFn(pb)
	if ioSurf == 0 {
		t.Fatal("CVPixelBufferGetIOSurface returned 0")
	}

	// Warm one bind, then measure 50 bind/release cycles.
	tex0, err := p.Metal.BindIOSurfaceTexture(ioSurf, w, h, core.PixelFormatBGRA8)
	if err != nil {
		t.Fatalf("BindIOSurfaceTexture failed: %v", err)
	}
	if tex0 == 0 {
		t.Fatal("BindIOSurfaceTexture returned 0")
	}
	p.Metal.ReleaseTexture(tex0)

	var totalNs int64
	for i := 0; i < 50; i++ {
		start := time.Now()
		tex, err := p.Metal.BindIOSurfaceTexture(ioSurf, w, h, core.PixelFormatBGRA8)
		totalNs += time.Since(start).Nanoseconds()
		if err != nil {
			t.Fatalf("cycle %d BindIOSurfaceTexture failed: %v", i, err)
		}
		p.Metal.ReleaseTexture(tex)
	}
	avgMs := float64(totalNs) / 50.0 / 1e6
	t.Logf("Metal IOSurface zero-copy bind avg=%.4fms (50 cycles, %dx%d)", avgMs, w, h)
}

func TestLiveVisionOCR(t *testing.T) {
	requireLive(t)
	p, err := NewPlatform()
	if err != nil {
		t.Fatalf("NewPlatform failed: %v", err)
	}
	defer p.Capturer.Close()

	// Draw high-contrast block letters "HELLO" on white background to test Vision offline OCR.
	img := makeSyntheticTextImage()
	res, err := p.OCR.Recognize(context.Background(), img)
	if err != nil {
		t.Fatalf("VisionOCR.Recognize failed: %v", err)
	}
	t.Logf("VisionOCR elapsed=%v blocks=%d barcodes=%d fullText=%q",
		res.Elapsed, len(res.Blocks), len(res.Barcodes), res.FullText)
	for _, b := range res.Blocks {
		if b.Box.X < 0 || b.Box.Y < 0 || b.Box.X+b.Box.W > 1.001 || b.Box.Y+b.Box.H > 1.001 {
			t.Errorf("invalid normalized box: %+v", b.Box)
		}
	}
}

func TestLive50CycleLeakCheck(t *testing.T) {
	requireLive(t)
	p, err := NewPlatform()
	if err != nil {
		t.Fatalf("NewPlatform failed: %v", err)
	}
	defer p.Capturer.Close()

	perms := p.Inspector.CheckPermissions()
	ctx := context.Background()
	canCapture := perms.ScreenRecording && p.Capturer.Warmup(ctx) == nil

	var disp core.DisplayInfo
	if canCapture {
		ds := p.Capturer.Displays()
		if len(ds) > 0 {
			disp = ds[0]
		} else {
			canCapture = false
		}
	}

	ocrImg := makeSyntheticTextImage()
	runtime.GC()
	var mBefore, mAfter runtime.MemStats
	runtime.ReadMemStats(&mBefore)

	for i := 0; i < 50; i++ {
		if canCapture {
			f, _, err := p.Capturer.CaptureDisplay(ctx, disp.ID)
			if err != nil {
				t.Fatalf("cycle %d CaptureDisplay failed: %v", i, err)
			}
			f.Release()
		}
		if _, err := p.OCR.Recognize(ctx, ocrImg); err != nil {
			t.Fatalf("cycle %d OCR failed: %v", i, err)
		}
	}

	runtime.GC()
	runtime.ReadMemStats(&mAfter)
	t.Logf("50-cycle leak check (capture=%v): HeapAlloc before=%dKB after=%dKB",
		canCapture, mBefore.HeapAlloc/1024, mAfter.HeapAlloc/1024)
}

func makeSyntheticTextImage() *image.NRGBA {
	w, h := 320, 120
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	white := color.NRGBA{R: 255, G: 255, B: 255, A: 255}
	black := color.NRGBA{R: 0, G: 0, B: 0, A: 255}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, white)
		}
	}
	fillRect := func(x0, y0, rw, rh int) {
		for y := y0; y < y0+rh; y++ {
			for x := x0; x < x0+rw; x++ {
				img.SetNRGBA(x, y, black)
			}
		}
	}
	// Draw bold block glyphs "HI 2026" roughly.
	// 'H'
	fillRect(20, 30, 8, 50)
	fillRect(44, 30, 8, 50)
	fillRect(20, 51, 32, 8)
	// 'I'
	fillRect(66, 30, 8, 50)
	// 'T'
	fillRect(88, 30, 32, 8)
	fillRect(100, 30, 8, 50)
	return img
}
