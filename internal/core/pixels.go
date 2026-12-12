package core

import (
	"fmt"
	"image"
)

// PixelsToNRGBA converts raw BGRA8 or RGBA8 bytes (with optional row padding) into *image.NRGBA.
func PixelsToNRGBA(pix []byte, width, height, bytesPerRow int, format PixelFormat) (*image.NRGBA, error) {
	if width <= 0 || height <= 0 {
		return nil, fmt.Errorf("frame: invalid dimensions %dx%d", width, height)
	}
	minStride := width * 4
	if bytesPerRow < minStride {
		bytesPerRow = minStride
	}
	needed := (height-1)*bytesPerRow + minStride
	if len(pix) < needed {
		return nil, fmt.Errorf("frame: pixel buffer too small (%d < %d)", len(pix), needed)
	}

	out := image.NewNRGBA(image.Rect(0, 0, width, height))
	if format == PixelFormatRGBA8 {
		for y := 0; y < height; y++ {
			srcRow := pix[y*bytesPerRow : y*bytesPerRow+minStride]
			dstRow := out.Pix[y*out.Stride : y*out.Stride+minStride]
			copy(dstRow, srcRow)
		}
		return out, nil
	}

	// BGRA8 -> RGBA8 (straight alpha; screen frames are opaque on every platform).
	for y := 0; y < height; y++ {
		srcRow := pix[y*bytesPerRow : y*bytesPerRow+minStride]
		dstRow := out.Pix[y*out.Stride : y*out.Stride+minStride]
		for x := 0; x < minStride; x += 4 {
			dstRow[x+0] = srcRow[x+2] // R
			dstRow[x+1] = srcRow[x+1] // G
			dstRow[x+2] = srcRow[x+0] // B
			dstRow[x+3] = srcRow[x+3] // A
		}
	}
	return out, nil
}
