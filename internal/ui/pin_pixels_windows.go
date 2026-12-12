//go:build windows

package ui

import (
	"bytes"
	"image"
	"image/png"
	"io"
	"math"
	"runtime/debug"
	"time"

	"github.com/10166/pingo/internal/windows"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// MyGo takes integer DIPs. At 150%, 361 px rounds to 241 DIP and back to
// 362 px. Correct only rounding drift at native zoom on the source scale.
func alignPinPixels(st *PinItemState) {
	if st.Bitmap == nil || st.Spec.Collapsed || st.Spec.Scale != 1 {
		return
	}
	b := effectivePinBounds(st)
	w, h := st.Bitmap.Size()
	if st.Spec.RotationDeg%180 != 0 {
		w, h = h, w
	}
	scale := mygo.Screen.DisplayMatching(st.win.Bounds()).ScaleFactor
	if math.Abs(b.W*scale-float64(w)) > 1 || math.Abs(b.H*scale-float64(h)) > 1 {
		return
	}
	if math.Round(math.Round(b.W)*scale) != float64(w) || math.Round(math.Round(b.H)*scale) != float64(h) {
		_ = windows.ResizePinPixels(st.win.NativeHandle(), w, h)
	}
}

// Updated only by UI callbacks. A burst of pins needs one scavenging pass.
var pinReclaim *time.Timer

func schedulePinReclaim() {
	if pinReclaim != nil {
		pinReclaim.Stop()
	}
	pinReclaim = time.AfterFunc(300*time.Millisecond, debug.FreeOSMemory)
}

// Large, static screenshots often compress well. Keep their native texture
// and one lossless PNG for device recovery, OCR, copy and re-annotation.
func compactPin(st *PinItemState) {
	src, c := st.Spec.Image, st.uiCtx
	if src == nil || st.Bitmap == nil || !mygo.App.IsReady() || src.Bounds().Dx()*src.Bounds().Dy() < 1024*1024 {
		return
	}
	go func() {
		data, bitmap := packPin(src)
		if bitmap == nil {
			c.Post(schedulePinReclaim)
			return
		}
		c.Post(func() {
			if st.Spec.Image != src || st.Bitmap == nil {
				return
			}
			st.Spec.Image = nil
			st.restoreImage = func() *image.NRGBA { return unpackPin(data) }
			st.Bitmap = bitmap
			st.Touch()
			// Retain decoded pixels through the first GPU upload.
			time.AfterFunc(150*time.Millisecond, func() {
				c.Post(func() {
					if st.Bitmap == bitmap {
						bitmap.ReleasePixels()
					}
					schedulePinReclaim()
				})
			})
		})
	}()
}

// Stop encoding a noisy photograph once keeping PNG would save <50%.
type pinBuffer struct {
	bytes.Buffer
	limit int
}

func (b *pinBuffer) Write(p []byte) (int, error) {
	if len(p) > b.limit-b.Len() {
		return 0, io.ErrShortWrite
	}
	return b.Buffer.Write(p)
}

func packPin(src *image.NRGBA) ([]byte, *ui.Bitmap) {
	buf := pinBuffer{limit: src.Bounds().Dx() * src.Bounds().Dy() * 2}
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if enc.Encode(&buf, src) != nil {
		return nil, nil
	}
	data := bytes.Clone(buf.Bytes())
	bmp, err := ui.DecodeBitmap(data)
	if err != nil {
		return nil, nil
	}
	return data, bmp
}

func unpackPin(data []byte) *image.NRGBA {
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	switch v := img.(type) {
	case *image.NRGBA:
		return v
	case *image.RGBA:
		return &image.NRGBA{Pix: v.Pix, Stride: v.Stride, Rect: v.Rect}
	}
	return nil
}
