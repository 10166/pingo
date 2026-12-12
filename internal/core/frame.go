package core

import (
	"sync"
	"time"
)

// PixelFormat specifies the native pixel layout of a CapturedFrame.
type PixelFormat uint8

const (
	// PixelFormatBGRA8 is macOS ScreenCaptureKit's native kCVPixelFormatType_32BGRA / MTLPixelFormatBGRA8Unorm.
	// Preferred for zero-copy IOSurface -> MTLTexture binding without channel swapping.
	PixelFormatBGRA8 PixelFormat = iota
	// PixelFormatRGBA8 is standard Go image.NRGBA / RGBA layout.
	PixelFormatRGBA8
)

// CapturedFrame holds a captured display or region frame.
// Callers MUST invoke Release() when the frame is no longer needed so IOSurface,
// CMSampleBuffer, and Metal textures are freed immediately.
type CapturedFrame struct {
	DisplayID    DisplayID
	Bounds       LogicalRect
	Width        int
	Height       int
	BytesPerRow  int
	Scale        float64
	Format       PixelFormat
	IOSurfaceRef uintptr // macOS IOSurfaceRef (0 in CPU/mock frames)
	MetalTexture uintptr // Bound MTLTexture pointer when attached (0 if unbound)
	SampleBuffer uintptr // Owning CMSampleBufferRef (released by ReleaseFunc)
	Pixels       []byte  // Optional CPU-accessible pixel buffer (lazy or test mock)
	ReleaseFunc  func()

	releaseOnce sync.Once
}

// Release frees all OS, GPU, and Go memory backing this frame. Safe to call multiple times.
func (f *CapturedFrame) Release() {
	if f == nil {
		return
	}
	f.releaseOnce.Do(func() {
		if f.ReleaseFunc != nil {
			f.ReleaseFunc()
			f.ReleaseFunc = nil
		}
		f.IOSurfaceRef = 0
		f.MetalTexture = 0
		f.SampleBuffer = 0
		f.Pixels = nil
	})
}

// CaptureTiming records nanosecond-precision latencies across the sub-16ms capture pipeline.
type CaptureTiming struct {
	HotkeyAt            time.Time
	OverlayShownNs      int64 // Hotkey -> 1x1 shell resized & orderFrontRegardless
	WindowListNs        int64 // CGWindowListCopyWindowInfo completion
	SampleBufferReadyNs int64 // SCScreenshotManager completion callback arrival
	MetalBindNs         int64 // IOSurface -> MTLTexture zero-copy bind duration
	FirstPresentNs      int64 // First Metal drawable commit
	TotalInteractiveNs  int64 // Hotkey -> interactive overlay + window snap ready (SLA < 16ms, target < 8ms)
	TotalFreezeNs       int64 // Hotkey -> live frozen IOSurface texture locked in
}

// WindowInfo describes an on-screen macOS window in canonical top-left logical coordinates.
type WindowInfo struct {
	ID         uint32
	OwnerPID   int32
	OwnerName  string
	Title      string
	Bounds     LogicalRect
	Layer      int
	IsOnScreen bool
}

// UIElementInfo describes an Accessibility (AXUIElement) control bounding box.
type UIElementInfo struct {
	Role   string
	Title  string
	Bounds LogicalRect
	Depth  int
}
