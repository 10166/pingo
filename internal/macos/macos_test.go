//go:build darwin

package macos

import (
	"context"
	"image"
	"image/color"
	"math"
	"sync/atomic"
	"testing"

	"github.com/ebitengine/purego/objc"

	"github.com/10166/pingo/internal/core"
)

// Compile-time interface satisfaction checks.
var (
	_ core.ScreenCapturer    = (*SCKCapturer)(nil)
	_ core.MetalBridge       = (*MetalBridgeImpl)(nil)
	_ core.WindowInspector   = (*WindowAXInspector)(nil)
	_ core.OCREngine         = (*VisionOCR)(nil)
	_ core.WindowLevelBridge = (*AppKitWindowBridge)(nil)
	_ core.LoginItemManager  = (*SMAppServiceLoginItem)(nil)
)

func TestNewPlatformAndStubPlatform(t *testing.T) {
	stub := NewStubPlatform()
	if stub == nil || stub.Capturer == nil || stub.Metal == nil || stub.Inspector == nil || stub.OCR == nil || stub.WindowLevel == nil || stub.LoginItem == nil {
		t.Fatal("NewStubPlatform returned incomplete Platform")
	}

	p, err := NewPlatform()
	if err != nil {
		t.Fatalf("NewPlatform failed: %v", err)
	}
	if p == nil || p.Capturer == nil || p.Metal == nil || p.Inspector == nil || p.OCR == nil || p.WindowLevel == nil || p.LoginItem == nil {
		t.Fatal("NewPlatform returned incomplete Platform")
	}
	if err := p.Capturer.Close(); err != nil {
		t.Fatalf("Capturer.Close failed: %v", err)
	}
}

func TestAppKitCoordinateRoundTrip(t *testing.T) {
	primaryH := 1080.0
	cases := []struct {
		name   string
		appKit CGRect
		want   core.LogicalRect
	}{
		{
			name:   "primary top-left quarter",
			appKit: CGRect{Origin: CGPoint{X: 0, Y: 540}, Size: CGSize{Width: 960, Height: 540}},
			want:   core.LogicalRect{X: 0, Y: 0, W: 960, H: 540},
		},
		{
			name:   "primary bottom-right window",
			appKit: CGRect{Origin: CGPoint{X: 100, Y: 80}, Size: CGSize{Width: 400, Height: 300}},
			want:   core.LogicalRect{X: 100, Y: 700, W: 400, H: 300},
		},
		{
			name:   "external display left negative X and above primary",
			appKit: CGRect{Origin: CGPoint{X: -1920, Y: 1080}, Size: CGSize{Width: 1920, Height: 1080}},
			want:   core.LogicalRect{X: -1920, Y: -1080, W: 1920, H: 1080},
		},
		{
			name:   "external display below primary",
			appKit: CGRect{Origin: CGPoint{X: 200, Y: -720}, Size: CGSize{Width: 1280, Height: 720}},
			want:   core.LogicalRect{X: 200, Y: 1080, W: 1280, H: 720},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := AppKitRectToTopLeft(tc.appKit, primaryH)
			if math.Abs(got.X-tc.want.X) > 1e-6 || math.Abs(got.Y-tc.want.Y) > 1e-6 ||
				math.Abs(got.W-tc.want.W) > 1e-6 || math.Abs(got.H-tc.want.H) > 1e-6 {
				t.Fatalf("AppKitRectToTopLeft(%+v) = %+v, want %+v", tc.appKit, got, tc.want)
			}
			rt := TopLeftRectToAppKit(got, primaryH)
			if math.Abs(rt.Origin.X-tc.appKit.Origin.X) > 1e-6 ||
				math.Abs(rt.Origin.Y-tc.appKit.Origin.Y) > 1e-6 ||
				math.Abs(rt.Size.Width-tc.appKit.Size.Width) > 1e-6 ||
				math.Abs(rt.Size.Height-tc.appKit.Size.Height) > 1e-6 {
				t.Fatalf("TopLeftRectToAppKit round-trip = %+v, want %+v", rt, tc.appKit)
			}
		})
	}

	pt := AppKitPointToTopLeft(CGPoint{X: 350, Y: 980}, primaryH)
	if pt.X != 350 || pt.Y != 100 {
		t.Fatalf("AppKitPointToTopLeft = %+v, want {350 100}", pt)
	}
}

func TestVisionBoxToTopLeft(t *testing.T) {
	cases := []struct {
		name string
		in   CGRect
		want core.NormalizedRect
	}{
		{
			name: "top-left corner in Vision (y_bl=0.8, h=0.2)",
			in:   CGRect{Origin: CGPoint{X: 0.1, Y: 0.8}, Size: CGSize{Width: 0.3, Height: 0.2}},
			want: core.NormalizedRect{X: 0.1, Y: 0.0, W: 0.3, H: 0.2},
		},
		{
			name: "bottom-right corner in Vision (y_bl=0.0, h=0.15)",
			in:   CGRect{Origin: CGPoint{X: 0.5, Y: 0.0}, Size: CGSize{Width: 0.4, Height: 0.15}},
			want: core.NormalizedRect{X: 0.5, Y: 0.85, W: 0.4, H: 0.15},
		},
		{
			name: "clamped out-of-range coordinates",
			in:   CGRect{Origin: CGPoint{X: -0.1, Y: 0.9}, Size: CGSize{Width: 1.2, Height: 0.2}},
			want: core.NormalizedRect{X: 0.0, Y: 0.0, W: 1.0, H: 0.2},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := VisionBoxToTopLeft(tc.in)
			if math.Abs(got.X-tc.want.X) > 1e-6 || math.Abs(got.Y-tc.want.Y) > 1e-6 ||
				math.Abs(got.W-tc.want.W) > 1e-6 || math.Abs(got.H-tc.want.H) > 1e-6 {
				t.Fatalf("VisionBoxToTopLeft(%+v) = %+v, want %+v", tc.in, got, tc.want)
			}
		})
	}
}

func TestFrameReleaseIdempotency(t *testing.T) {
	var releaseCalls atomic.Int32
	fn := makeFrameReleaseFunc(0, 0, nil)
	// Calling makeFrameReleaseFunc with zeroes should be a safe no-op multiple times.
	fn()
	fn()

	var metalCalls atomic.Int32
	mockMetal := &countingMetalBridge{onRelease: func(uintptr) { metalCalls.Add(1) }}
	guarded := makeFrameReleaseFunc(0, 0x1234, mockMetal)

	frame := &core.CapturedFrame{
		IOSurfaceRef: 0xABCD,
		MetalTexture: 0x1234,
		SampleBuffer: 0xDEAD,
		Pixels:       []byte{1, 2, 3, 4},
		ReleaseFunc: func() {
			releaseCalls.Add(1)
			guarded()
			guarded() // Direct repeated call must also be idempotent.
		},
	}

	frame.Release()
	frame.Release()
	frame.Release()

	if releaseCalls.Load() != 1 {
		t.Fatalf("ReleaseFunc called %d times, want 1", releaseCalls.Load())
	}
	if metalCalls.Load() != 1 {
		t.Fatalf("MetalBridge.ReleaseTexture called %d times, want 1", metalCalls.Load())
	}
	if frame.IOSurfaceRef != 0 || frame.MetalTexture != 0 || frame.SampleBuffer != 0 || frame.Pixels != nil {
		t.Fatalf("CapturedFrame fields not cleared after Release: %+v", frame)
	}
}

type countingMetalBridge struct {
	onRelease func(uintptr)
}

func (c *countingMetalBridge) BindIOSurfaceTexture(uintptr, int, int, core.PixelFormat) (uintptr, error) {
	return 0, nil
}

func (c *countingMetalBridge) ReleaseTexture(tex uintptr) {
	if c.onRelease != nil {
		c.onRelease(tex)
	}
}

func TestAutoreleasePoolAndBlockCopyRelease(t *testing.T) {
	if err := initRuntime(); err != nil {
		t.Fatalf("initRuntime failed: %v", err)
	}

	for i := 0; i < 50; i++ {
		WithAutoreleasePool(func() {
			s := nsString("PinGo-Autorelease-Test")
			if goString(s) != "PinGo-Autorelease-Test" {
				t.Fatalf("round-trip nsString mismatch")
			}

			var invoked int32
			blk := objc.NewBlock(func(_ objc.Block, v int32) {
				invoked = v
			})
			copied := blk.Copy()
			copied.Invoke(int32(42))
			copied.Release()
			blk.Release()

			if invoked != 42 {
				t.Fatalf("block not invoked: got %d, want 42", invoked)
			}
		})
	}
}

func TestPixelsToNRGBA(t *testing.T) {
	// 2x2 BGRA8 with 4-byte row padding (stride = 12 bytes instead of 8).
	bgra := []byte{
		10, 20, 30, 255, 40, 50, 60, 200, 0, 0, 0, 0,
		70, 80, 90, 255, 100, 110, 120, 128, 0, 0, 0, 0,
	}
	img, err := PixelsToNRGBA(bgra, 2, 2, 12, core.PixelFormatBGRA8)
	if err != nil {
		t.Fatalf("PixelsToNRGBA failed: %v", err)
	}
	c00 := img.NRGBAAt(0, 0)
	if c00 != (color.NRGBA{R: 30, G: 20, B: 10, A: 255}) {
		t.Fatalf("pixel (0,0) = %+v, want {30 20 10 255}", c00)
	}
	c11 := img.NRGBAAt(1, 1)
	if c11 != (color.NRGBA{R: 120, G: 110, B: 100, A: 128}) {
		t.Fatalf("pixel (1,1) = %+v, want {120 110 100 128}", c11)
	}
}

func TestNonTCCErrorGuardsAndOfflineAPIs(t *testing.T) {
	p, err := NewPlatform()
	if err != nil {
		t.Fatalf("NewPlatform failed: %v", err)
	}
	defer p.Capturer.Close()

	// Metal error guards
	if _, err := p.Metal.BindIOSurfaceTexture(0, 100, 100, core.PixelFormatBGRA8); err == nil {
		t.Fatal("expected error binding nil IOSurface")
	}
	if _, err := p.Metal.BindIOSurfaceTexture(1, 0, 100, core.PixelFormatBGRA8); err == nil {
		t.Fatal("expected error binding 0-width texture")
	}
	p.Metal.ReleaseTexture(0)

	// WindowLevelBridge error guards
	if err := p.WindowLevel.ElevateToOverlay(0); err == nil {
		t.Fatal("expected error for nil nativeWindow in ElevateToOverlay")
	}
	if err := p.WindowLevel.OrderOutAndShrink(0); err == nil {
		t.Fatal("expected error for nil nativeWindow in OrderOutAndShrink")
	}
	if bridge, ok := p.WindowLevel.(*AppKitWindowBridge); !ok {
		t.Fatal("expected *AppKitWindowBridge")
	} else if err := bridge.SetOverlayFrame(0, core.LogicalRect{W: 100, H: 100}); err == nil {
		t.Fatal("expected error for nil nativeWindow in SetOverlayFrame")
	}

	// Inspector offline checks
	_ = p.Inspector.CheckPermissions()
	_ = p.Inspector.CursorPosition()
	if err := p.Inspector.OpenPermissionSettings("invalid-kind"); err == nil {
		t.Fatal("expected error for invalid permission settings kind")
	}

	// Display enumeration via CoreGraphics (does not require TCC)
	displays := p.Capturer.Displays()
	if len(displays) > 0 {
		for _, d := range displays {
			if d.Bounds.Empty() {
				t.Errorf("display %d has empty bounds: %+v", d.ID, d)
			}
			if d.Scale <= 0 {
				t.Errorf("display %d has invalid scale: %v", d.ID, d.Scale)
			}
			expectedW := int(math.Round(d.Bounds.W * d.Scale))
			expectedH := int(math.Round(d.Bounds.H * d.Scale))
			if d.PhysicalSize.W < expectedW || d.PhysicalSize.H < expectedH {
				t.Errorf("display %d PhysicalSize %+v smaller than Bounds*Scale (%dx%d)", d.ID, d.PhysicalSize, expectedW, expectedH)
			}
		}
	}

	// Vision error guards (full Vision model invocation is covered in TestLiveVisionOCR)
	if _, err := p.OCR.Recognize(context.Background(), nil); err == nil {
		t.Fatal("expected error recognizing nil image")
	}
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	blank := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	if _, err := p.OCR.Recognize(canceledCtx, blank); err == nil {
		t.Fatal("expected error recognizing with canceled context")
	}
}

func TestNSNumberNegativeIntegerValue(t *testing.T) {
	if err := initRuntime(); err != nil {
		t.Fatalf("initRuntime failed: %v", err)
	}
	WithAutoreleasePool(func() {
		numCls := class("NSNumber")
		cases := []int{-2147483623, -100, -1, 0, 24, 1000}
		for _, want := range cases {
			num := send(numCls, "numberWithInt:", uintptr(int32(want)))
			got := nsNumberInteger(num)
			if got != want {
				t.Fatalf("nsNumberInteger(NSNumber(%d)) = %d, want %d", want, got, want)
			}
		}
	})
}

func TestIsIgnoredSnapWindow(t *testing.T) {
	cases := []struct {
		name   string
		owner  string
		title  string
		layer  int
		bounds core.LogicalRect
		want   bool
	}{
		{
			name:   "Notification Center full-screen overlay",
			owner:  "通知中心",
			title:  "Notification Center",
			layer:  23,
			bounds: core.LogicalRect{X: 0, Y: 0, W: 2560, H: 1440},
			want:   true,
		},
		{
			name:   "English Notification Center overlay",
			owner:  "Notification Center",
			title:  "",
			layer:  20,
			bounds: core.LogicalRect{X: 0, Y: 0, W: 1440, H: 900},
			want:   true,
		},
		{
			name:   "Control Center overlay",
			owner:  "控制中心",
			title:  "Control Center",
			layer:  24,
			bounds: core.LogicalRect{X: 0, Y: 0, W: 2560, H: 1440},
			want:   true,
		},
		{
			name:   "Window Server Menubar strip allowed",
			owner:  "Window Server",
			title:  "Menubar",
			layer:  24,
			bounds: core.LogicalRect{X: 0, Y: 0, W: 2560, H: 30},
			want:   false,
		},
		{
			name:   "Window Server empty backdrop rejected",
			owner:  "Window Server",
			title:  "",
			layer:  0,
			bounds: core.LogicalRect{X: 0, Y: 0, W: 2560, H: 1440},
			want:   true,
		},
		{
			name:   "Dock full-screen wallpaper rejected",
			owner:  "Dock",
			title:  "Desktop Picture",
			layer:  0,
			bounds: core.LogicalRect{X: 0, Y: 0, W: 2560, H: 1440},
			want:   true,
		},
		{
			name:   "Normal Chrome window allowed",
			owner:  "Google Chrome",
			title:  "PinGo",
			layer:  0,
			bounds: core.LogicalRect{X: 59, Y: 103, W: 1657, H: 1151},
			want:   false,
		},
		{
			name:   "High-layer unknown large overlay rejected",
			owner:  "SomeSystemOverlay",
			title:  "",
			layer:  22,
			bounds: core.LogicalRect{X: 0, Y: 0, W: 1440, H: 900},
			want:   true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isIgnoredSnapWindow(tc.owner, tc.title, tc.layer, tc.bounds); got != tc.want {
				t.Fatalf("isIgnoredSnapWindow(%q, %q, %d, %+v) = %v, want %v", tc.owner, tc.title, tc.layer, tc.bounds, got, tc.want)
			}
		})
	}

	insp, err := NewWindowAXInspector()
	if err != nil {
		t.Fatalf("NewWindowAXInspector failed: %v", err)
	}
	if elems, err := insp.ElementAtForWindows(core.LogicalPoint{X: 100, Y: 100}, nil); err != nil || len(elems) != 0 {
		t.Fatalf("expected nil/empty elements for empty windows slice, got elems=%v err=%v", elems, err)
	}
}
