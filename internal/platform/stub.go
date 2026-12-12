package platform

import (
	"context"
	"image"

	"github.com/10166/pingo/internal/core"
)

// stubCapturer reports core.ErrNotImplemented for every capture operation.
type stubCapturer struct{}

func (stubCapturer) Warmup(context.Context) error          { return core.ErrNotImplemented }
func (stubCapturer) RefreshDisplays(context.Context) error { return core.ErrNotImplemented }
func (stubCapturer) Displays() []core.DisplayInfo          { return nil }
func (stubCapturer) CaptureDisplay(context.Context, core.DisplayID) (*core.CapturedFrame, *core.CaptureTiming, error) {
	return nil, nil, core.ErrNotImplemented
}
func (stubCapturer) CaptureRect(context.Context, core.DisplayID, core.LogicalRect) (*core.CapturedFrame, error) {
	return nil, core.ErrNotImplemented
}
func (stubCapturer) Close() error { return nil }

type stubMetal struct{}

func (stubMetal) BindIOSurfaceTexture(uintptr, int, int, core.PixelFormat) (uintptr, error) {
	return 0, core.ErrNotImplemented
}
func (stubMetal) ReleaseTexture(uintptr) {}

type stubInspector struct{}

func (stubInspector) CheckPermissions() core.PermissionStatus { return core.PermissionStatus{} }
func (stubInspector) RequestScreenRecording() bool            { return false }
func (stubInspector) OpenPermissionSettings(string) error     { return core.ErrNotImplemented }
func (stubInspector) ListVisibleWindows() ([]core.WindowInfo, error) {
	return nil, core.ErrNotImplemented
}
func (stubInspector) ElementAt(core.LogicalPoint) ([]core.UIElementInfo, error) {
	return nil, core.ErrNotImplemented
}
func (stubInspector) CursorPosition() core.LogicalPoint { return core.LogicalPoint{} }

type stubOCR struct{}

func (stubOCR) Recognize(context.Context, image.Image) (*core.OCRResult, error) {
	return nil, core.ErrNotImplemented
}

type stubWindowLevel struct{}

func (stubWindowLevel) ElevateToOverlay(uintptr) error  { return core.ErrNotImplemented }
func (stubWindowLevel) OrderOutAndShrink(uintptr) error { return core.ErrNotImplemented }

type stubLoginItem struct{}

func (stubLoginItem) IsEnabled() (bool, error) { return false, core.ErrNotImplemented }
func (stubLoginItem) SetEnabled(bool) error    { return core.ErrNotImplemented }
