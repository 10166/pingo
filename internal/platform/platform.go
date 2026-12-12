// Package platform assembles the OS-native bridges PinGo needs behind the ports
// declared in internal/core. The app controller depends on this package instead of
// a concrete platform package; internal/macos and internal/windows build the bridges.
package platform

import (
	"errors"
	"image"

	"github.com/10166/pingo/internal/core"
)

// Platform bundles every OS-native bridge. A nil Metal means the platform delivers
// captured frames as CPU pixels directly.
type Platform struct {
	Capturer    core.ScreenCapturer
	Metal       core.MetalBridge
	Inspector   core.WindowInspector
	OCR         core.OCREngine
	WindowLevel core.WindowLevelBridge
	LoginItem   core.LoginItemManager
}

// NewStub returns placeholder bridges. Every operation reports core.ErrNotImplemented,
// so the app stays runnable where no native platform exists.
func NewStub() *Platform {
	return &Platform{
		Capturer:    stubCapturer{},
		Metal:       stubMetal{},
		Inspector:   stubInspector{},
		OCR:         stubOCR{},
		WindowLevel: stubWindowLevel{},
		LoginItem:   stubLoginItem{},
	}
}

// MaterializePixels returns the frame's CPU pixel bytes, asking the capturer to copy
// them out when the platform keeps them lazily backed.
func (p *Platform) MaterializePixels(frame *core.CapturedFrame) ([]byte, error) {
	if frame == nil {
		return nil, errors.New("platform: nil CapturedFrame")
	}
	if len(frame.Pixels) > 0 {
		return frame.Pixels, nil
	}
	if p != nil {
		if m, ok := p.Capturer.(core.PixelMaterializer); ok {
			return m.MaterializePixels(frame)
		}
	}
	return nil, errors.New("platform: frame has no CPU pixels")
}

// FrameToNRGBA converts a CapturedFrame into an independent *image.NRGBA copy.
func (p *Platform) FrameToNRGBA(frame *core.CapturedFrame) (*image.NRGBA, error) {
	if frame == nil {
		return nil, errors.New("platform: nil CapturedFrame")
	}
	pix, err := p.MaterializePixels(frame)
	if err != nil {
		return nil, err
	}
	return core.PixelsToNRGBA(pix, frame.Width, frame.Height, frame.BytesPerRow, frame.Format)
}
