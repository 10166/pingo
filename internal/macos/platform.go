//go:build darwin

package macos

// NewPlatform initializes all real macOS 14+ pure-Go bridges (ScreenCaptureKit, Metal,
// CoreGraphics/AXUIElement, Vision OCR, AppKit WindowLevel, and SMAppService).
func NewPlatform() (*Platform, error) {
	if err := initRuntime(); err != nil {
		return nil, err
	}
	metal, err := NewMetalBridge()
	if err != nil {
		return nil, err
	}
	capturer, err := NewSCKCapturer(metal)
	if err != nil {
		return nil, err
	}
	inspector, err := NewWindowAXInspector()
	if err != nil {
		return nil, err
	}
	ocr, err := NewVisionOCR()
	if err != nil {
		return nil, err
	}
	winLevel, err := NewAppKitWindowBridge()
	if err != nil {
		return nil, err
	}
	loginItem, err := NewSMAppServiceLoginItem()
	if err != nil {
		return nil, err
	}

	return &Platform{
		Capturer:    capturer,
		Metal:       metal,
		Inspector:   inspector,
		OCR:         ocr,
		WindowLevel: winLevel,
		LoginItem:   loginItem,
	}, nil
}
