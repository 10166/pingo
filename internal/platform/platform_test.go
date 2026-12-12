package platform

import (
	"errors"
	"image/color"
	"testing"

	"github.com/10166/pingo/internal/core"
)

func TestNewStubWiresEveryBridge(t *testing.T) {
	stub := NewStub()
	if stub == nil || stub.Capturer == nil || stub.Metal == nil || stub.Inspector == nil ||
		stub.OCR == nil || stub.WindowLevel == nil || stub.LoginItem == nil {
		t.Fatal("NewStub returned incomplete Platform")
	}
	if _, _, err := stub.Capturer.CaptureDisplay(t.Context(), 1); !errors.Is(err, core.ErrNotImplemented) {
		t.Fatalf("stub CaptureDisplay error = %v, want ErrNotImplemented", err)
	}
}

func TestMaterializePixelsReturnsExistingPixels(t *testing.T) {
	p := NewStub()
	frame := &core.CapturedFrame{Width: 1, Height: 1, BytesPerRow: 4, Pixels: []byte{1, 2, 3, 255}}
	pix, err := p.MaterializePixels(frame)
	if err != nil {
		t.Fatalf("MaterializePixels failed: %v", err)
	}
	if &pix[0] != &frame.Pixels[0] {
		t.Fatal("MaterializePixels should return frame.Pixels without copying")
	}
}

type fakeMaterializer struct{}

func (fakeMaterializer) MaterializePixels(frame *core.CapturedFrame) ([]byte, error) {
	frame.Pixels = []byte{9, 8, 7, 255}
	return frame.Pixels, nil
}

// The stub capturer is embedded so only the materializer behaviour is replaced.
type lazyCapturer struct {
	stubCapturer
	fakeMaterializer
}

func TestMaterializePixelsDefersToCapturer(t *testing.T) {
	p := NewStub()
	p.Capturer = lazyCapturer{}
	frame := &core.CapturedFrame{Width: 1, Height: 1, BytesPerRow: 4}

	img, err := p.FrameToNRGBA(frame)
	if err != nil {
		t.Fatalf("FrameToNRGBA failed: %v", err)
	}
	if got := img.NRGBAAt(0, 0); got != (color.NRGBA{R: 7, G: 8, B: 9, A: 255}) {
		t.Fatalf("pixel (0,0) = %+v, want {7 8 9 255}", got)
	}
	if len(frame.Pixels) == 0 {
		t.Fatal("capturer should have populated frame.Pixels")
	}
}

func TestMaterializePixelsRejectsUnbackedFrame(t *testing.T) {
	p := NewStub()
	if _, err := p.MaterializePixels(&core.CapturedFrame{Width: 1, Height: 1}); err == nil {
		t.Fatal("expected error for frame without pixels or materializer")
	}
	if _, err := p.MaterializePixels(nil); err == nil {
		t.Fatal("expected error for nil frame")
	}
}
