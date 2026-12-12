package core

import (
	"image/color"
	"testing"
)

func TestPixelsToNRGBABGRAWithRowPadding(t *testing.T) {
	// 2x2 BGRA8 with 4-byte row padding (stride = 12 bytes instead of 8).
	bgra := []byte{
		10, 20, 30, 255, 40, 50, 60, 200, 0, 0, 0, 0,
		70, 80, 90, 255, 100, 110, 120, 128, 0, 0, 0, 0,
	}
	img, err := PixelsToNRGBA(bgra, 2, 2, 12, PixelFormatBGRA8)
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

func TestPixelsToNRGBARGBAIsCopiedVerbatim(t *testing.T) {
	rgba := []byte{1, 2, 3, 4, 5, 6, 7, 8}
	img, err := PixelsToNRGBA(rgba, 2, 1, 0, PixelFormatRGBA8)
	if err != nil {
		t.Fatalf("PixelsToNRGBA failed: %v", err)
	}
	if got := img.NRGBAAt(1, 0); got != (color.NRGBA{R: 5, G: 6, B: 7, A: 8}) {
		t.Fatalf("pixel (1,0) = %+v, want {5 6 7 8}", got)
	}
}

func TestPixelsToNRGBARejectsInvalidBuffers(t *testing.T) {
	cases := []struct {
		name          string
		pix           []byte
		width, height int
		bytesPerRow   int
	}{
		{name: "zero dimensions", pix: make([]byte, 16), width: 0, height: 1},
		{name: "buffer too small", pix: make([]byte, 8), width: 2, height: 2},
		{name: "padding shortens last row", pix: make([]byte, 15), width: 2, height: 2, bytesPerRow: 12},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := PixelsToNRGBA(tc.pix, tc.width, tc.height, tc.bytesPerRow, PixelFormatBGRA8); err == nil {
				t.Fatal("expected error")
			}
		})
	}
}
