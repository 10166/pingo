package core

import (
	"context"
	"errors"
	"image"
)

// ErrNotImplemented is returned by stub platform adapters prior to M0/Wave 1 completion.
var ErrNotImplemented = errors.New("not implemented")

// ScreenCapturer defines the low-latency macOS 14+ ScreenCaptureKit contract.
type ScreenCapturer interface {
	// Warmup pre-caches SCShareableContent and SCContentFilter instances in the background
	// so hotkey triggers incur 0ms WindowServer enumeration overhead.
	Warmup(ctx context.Context) error
	// RefreshDisplays rebuilds cached display metadata and content filters after monitor changes.
	RefreshDisplays(ctx context.Context) error
	// Displays returns cached active displays without blocking on IPC.
	Displays() []DisplayInfo
	// CaptureDisplay captures the target display via SCScreenshotManager.captureSampleBufferWithFilter
	// returning an IOSurface-backed CapturedFrame and nanosecond stage timing.
	CaptureDisplay(ctx context.Context, id DisplayID) (*CapturedFrame, *CaptureTiming, error)
	// CaptureRect captures a specific logical region (used by scrolling capture).
	CaptureRect(ctx context.Context, id DisplayID, rect LogicalRect) (*CapturedFrame, error)
	// Close tears down cached ScreenCaptureKit objects and display callbacks.
	Close() error
}

// PixelMaterializer copies a frame's pixels into CPU memory for platforms that keep
// them GPU/IOSurface-backed until first use. frame.Pixels is populated on success.
type PixelMaterializer interface {
	MaterializePixels(frame *CapturedFrame) ([]byte, error)
}

// MetalBridge binds IOSurface pixel buffers into Metal textures with zero CPU copy.
type MetalBridge interface {
	BindIOSurfaceTexture(ioSurface uintptr, width, height int, format PixelFormat) (uintptr, error)
	ReleaseTexture(tex uintptr)
}

// WindowInspector exposes macOS permissions, visible window bounds, and Accessibility elements.
type WindowInspector interface {
	CheckPermissions() PermissionStatus
	RequestScreenRecording() bool
	OpenPermissionSettings(kind string) error // "screen" or "accessibility"
	ListVisibleWindows() ([]WindowInfo, error)
	ElementAt(pt LogicalPoint) ([]UIElementInfo, error)
	CursorPosition() LogicalPoint
}

// OCREngine performs local offline text and barcode recognition via Vision.framework.
type OCREngine interface {
	Recognize(ctx context.Context, img image.Image) (*OCRResult, error)
}

// WindowLevelBridge provides macOS NSWindow overlay elevation and shrink-to-1x1 orderOut helpers.
type WindowLevelBridge interface {
	ElevateToOverlay(nativeWindow uintptr) error
	OrderOutAndShrink(nativeWindow uintptr) error
}

// LoginItemManager manages macOS SMAppService launch-at-login registration.
type LoginItemManager interface {
	IsEnabled() (bool, error)
	SetEnabled(enabled bool) error
}

// Stitcher incrementally stitches scrolled viewport frames into a single tall image.
type Stitcher interface {
	Reset(viewport LogicalRect)
	PushFrame(frame *image.NRGBA) (appendedRows int, err error)
	Preview() *image.NRGBA
	Finalize() (*image.NRGBA, error)
	Release()
}

// HistoryStore persists recent screenshots to disk while keeping RAM near zero at idle.
type HistoryStore interface {
	Add(img *image.NRGBA, appName string) (HistoryEntry, error)
	List() ([]HistoryEntry, error)
	LoadThumbnail(id string) (*image.NRGBA, error)
	LoadFull(id string) (*image.NRGBA, error)
	Delete(id string) error
	Clear() error
}

// ClipboardPort abstracts system clipboard image and text read/write operations.
type ClipboardPort interface {
	ReadImage() (*image.NRGBA, error)
	WriteImage(img *image.NRGBA) error
	ReadText() (string, error)
	WriteText(text string) error
}
