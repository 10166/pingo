//go:build windows

package windows

import (
	"image"

	"github.com/10166/pingo/internal/core"
	"github.com/makiuchi-d/gozxing"
	"github.com/makiuchi-d/gozxing/multi/qrcode"
	"github.com/makiuchi-d/gozxing/oned"
)

func readCodes(gray *image.Gray) []core.BarcodeResult {
	w, h := gray.Rect.Dx(), gray.Rect.Dy()
	src, err := gozxing.NewPlanarYUVLuminanceSource(gray.Pix, w, h, 0, 0, w, h, false)
	if err != nil {
		return nil
	}
	bmp, err := gozxing.NewBinaryBitmap(gozxing.NewHybridBinarizer(src))
	if err != nil {
		return nil
	}
	found, _ := qrcode.NewQRCodeMultiReader().DecodeMultipleWithoutHint(bmp)
	for _, reader := range []gozxing.Reader{oned.NewCode128Reader(), oned.NewMultiFormatUPCEANReader(nil), oned.NewCode39ReaderWithCheckDigitFlag(true)} {
		if code, err := reader.DecodeWithoutHints(bmp); err == nil {
			found = append(found, code)
			break
		}
	}
	var out []core.BarcodeResult
	for _, v := range found {
		x0, y0, x1, y1 := 1., 1., 0., 0.
		for _, p := range v.GetResultPoints() {
			x, y := p.GetX()/float64(w), p.GetY()/float64(h)
			x0, y0, x1, y1 = min(x0, x), min(y0, y), max(x1, x), max(y1, y)
		}
		if x1 < x0 {
			continue
		}
		out = append(out, core.BarcodeResult{Payload: v.GetText(), Symbology: v.GetBarcodeFormat().String(), Box: core.NormalizedRect{X: x0, Y: y0, W: x1 - x0, H: max(1/float64(h), y1-y0)}})
	}
	return out
}
