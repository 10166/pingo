package annotate

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"

	"github.com/10166/pingo/internal/core"
)

// Encode serializes img into the requested format (PNG, JPEG, or pure-Go WebP).
// jpegQuality is clamped to 1..100 (default 90 if <= 0) when format is FormatJPEG.
func Encode(img image.Image, format core.ExportFormat, jpegQuality int) ([]byte, error) {
	if img == nil {
		return nil, errors.New("annotate: nil image")
	}
	b := img.Bounds()
	if b.Empty() {
		return nil, errors.New("annotate: empty image")
	}

	var buf bytes.Buffer
	switch format {
	case core.FormatPNG:
		enc := png.Encoder{CompressionLevel: png.DefaultCompression}
		if err := enc.Encode(&buf, img); err != nil {
			return nil, fmt.Errorf("annotate: encode png: %w", err)
		}
		return buf.Bytes(), nil

	case core.FormatJPEG:
		q := jpegQuality
		if q <= 0 {
			q = 90
		} else if q > 100 {
			q = 100
		}
		if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: q}); err != nil {
			return nil, fmt.Errorf("annotate: encode jpeg: %w", err)
		}
		return buf.Bytes(), nil

	case core.FormatWebP:
		if err := EncodeWebP(&buf, img); err != nil {
			return nil, fmt.Errorf("annotate: encode webp: %w", err)
		}
		return buf.Bytes(), nil

	default:
		return nil, fmt.Errorf("annotate: unsupported export format %d", format)
	}
}
