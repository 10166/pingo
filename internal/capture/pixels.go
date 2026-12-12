package capture

import (
	"errors"
	"image"
	"math"

	"github.com/10166/pingo/internal/core"
)

var (
	// ErrInvalidFrame is returned when a CapturedFrame is nil, lacks pixels, or has invalid dimensions.
	ErrInvalidFrame = errors.New("capture: invalid captured frame")
	// ErrInvalidGridSize is returned when SampleMagnifier receives a non-positive grid size.
	ErrInvalidGridSize = errors.New("capture: grid size must be >= 1")
	// ErrEmptyRect is returned when a requested crop region has zero or disjoint area.
	ErrEmptyRect = errors.New("capture: empty or disjoint crop rect")
	// ErrUnsupportedPixelFormat is returned for unrecognized PixelFormat values.
	ErrUnsupportedPixelFormat = errors.New("capture: unsupported pixel format")
)

// MagnifierSample holds an NxN pixel grid centered around a cursor location.
type MagnifierSample struct {
	GridSize    int
	CenterPixel core.PhysicalPoint
	CenterColor core.ColorRGBA
	Pixels      []core.ColorRGBA // Row-major, length == GridSize * GridSize
}

// At returns the sampled color at grid offset (gx, gy) in [0, GridSize).
func (m MagnifierSample) At(gx, gy int) (core.ColorRGBA, bool) {
	if gx < 0 || gy < 0 || gx >= m.GridSize || gy >= m.GridSize {
		return core.ColorRGBA{}, false
	}
	idx := gy*m.GridSize + gx
	if idx < 0 || idx >= len(m.Pixels) {
		return core.ColorRGBA{}, false
	}
	return m.Pixels[idx], true
}

// SampleMagnifier reads a gridSize x gridSize pixel grid centered at global logical
// coordinate pt from frame, clamping out-of-bounds coordinates to the display edges.
func SampleMagnifier(frame *core.CapturedFrame, pt core.LogicalPoint, gridSize int) (MagnifierSample, error) {
	if gridSize <= 0 {
		return MagnifierSample{}, ErrInvalidGridSize
	}
	stride, err := validateFramePixels(frame)
	if err != nil {
		return MagnifierSample{}, err
	}

	scale := effectiveScale(frame.Scale)
	cx := clampInt(int(math.Floor((pt.X-frame.Bounds.X)*scale+1e-9)), 0, frame.Width-1)
	cy := clampInt(int(math.Floor((pt.Y-frame.Bounds.Y)*scale+1e-9)), 0, frame.Height-1)

	half := gridSize / 2
	pixels := make([]core.ColorRGBA, gridSize*gridSize)
	for gy := 0; gy < gridSize; gy++ {
		sy := clampInt(cy+gy-half, 0, frame.Height-1)
		rowOff := sy * stride
		for gx := 0; gx < gridSize; gx++ {
			sx := clampInt(cx+gx-half, 0, frame.Width-1)
			off := rowOff + sx*4
			c, err := readPixelColor(frame.Pixels[off:off+4], frame.Format)
			if err != nil {
				return MagnifierSample{}, err
			}
			pixels[gy*gridSize+gx] = c
		}
	}

	centerColor := pixels[half*gridSize+half]
	return MagnifierSample{
		GridSize:    gridSize,
		CenterPixel: core.PhysicalPoint{X: cx, Y: cy},
		CenterColor: centerColor,
		Pixels:      pixels,
	}, nil
}

// CropNRGBA crops rect (in global logical coordinates) from frame into an independent
// *image.NRGBA, performing BGRA8 -> NRGBA channel swizzle when necessary.
// The returned image never shares its backing buffer with frame.Pixels.
func CropNRGBA(frame *core.CapturedFrame, rect core.LogicalRect) (*image.NRGBA, error) {
	stride, err := validateFramePixels(frame)
	if err != nil {
		return nil, err
	}
	if rect.Empty() {
		return nil, ErrEmptyRect
	}

	clipped := rect.Intersect(frame.Bounds)
	if clipped.Empty() {
		return nil, ErrEmptyRect
	}

	scale := effectiveScale(frame.Scale)
	local := core.LogicalRect{
		X: clipped.X - frame.Bounds.X,
		Y: clipped.Y - frame.Bounds.Y,
		W: clipped.W,
		H: clipped.H,
	}
	phys := local.ToPhysical(scale)
	x0 := clampInt(phys.X, 0, frame.Width)
	y0 := clampInt(phys.Y, 0, frame.Height)
	x1 := clampInt(phys.X+phys.W, 0, frame.Width)
	y1 := clampInt(phys.Y+phys.H, 0, frame.Height)
	if x1 <= x0 || y1 <= y0 {
		return nil, ErrEmptyRect
	}

	w := x1 - x0
	h := y1 - y0
	out := image.NewNRGBA(image.Rect(0, 0, w, h))

	switch frame.Format {
	case core.PixelFormatRGBA8:
		rowBytes := w * 4
		for y := 0; y < h; y++ {
			srcOff := (y0+y)*stride + x0*4
			dstOff := y * out.Stride
			copy(out.Pix[dstOff:dstOff+rowBytes], frame.Pixels[srcOff:srcOff+rowBytes])
		}
	case core.PixelFormatBGRA8:
		for y := 0; y < h; y++ {
			srcOff := (y0+y)*stride + x0*4
			dstOff := y * out.Stride
			srcRow := frame.Pixels[srcOff : srcOff+w*4]
			dstRow := out.Pix[dstOff : dstOff+w*4]
			for x := 0; x < w; x++ {
				si := x * 4
				dstRow[si+0] = srcRow[si+2] // R <- B_pos+2
				dstRow[si+1] = srcRow[si+1] // G
				dstRow[si+2] = srcRow[si+0] // B <- R_pos+0
				dstRow[si+3] = srcRow[si+3] // A
			}
		}
	default:
		return nil, ErrUnsupportedPixelFormat
	}

	return out, nil
}

// CropImageNRGBA deep-copies rect from src into an independent *image.NRGBA whose
// Rect starts at (0, 0) and shares no backing slice with src.Pix.
func CropImageNRGBA(src *image.NRGBA, rect image.Rectangle) (*image.NRGBA, error) {
	if src == nil {
		return nil, ErrInvalidFrame
	}
	clipped := rect.Intersect(src.Bounds())
	if clipped.Empty() {
		return nil, ErrEmptyRect
	}
	w := clipped.Dx()
	h := clipped.Dy()
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	rowBytes := w * 4
	for y := 0; y < h; y++ {
		srcOff := src.PixOffset(clipped.Min.X, clipped.Min.Y+y)
		dstOff := y * out.Stride
		copy(out.Pix[dstOff:dstOff+rowBytes], src.Pix[srcOff:srcOff+rowBytes])
	}
	return out, nil
}

// AdjustRect1px performs 1px position move (resizeRightBottom == false) or right/bottom
// resize (resizeRightBottom == true), clamping the resulting rectangle strictly inside bounds.
func AdjustRect1px(rect, bounds core.LogicalRect, dx, dy int, resizeRightBottom bool) core.LogicalRect {
	return AdjustRect1pxScaled(rect, bounds, dx, dy, 1.0, resizeRightBottom)
}

// AdjustRect1pxScaled behaves like AdjustRect1px but steps by 1/scale logical points
// (i.e. 1 physical pixel on Retina displays).
func AdjustRect1pxScaled(rect, bounds core.LogicalRect, dx, dy int, scale float64, resizeRightBottom bool) core.LogicalRect {
	if bounds.Empty() {
		return core.LogicalRect{}
	}
	if rect.Empty() {
		return rect.Intersect(bounds)
	}
	s := effectiveScale(scale)
	stepX := float64(dx) / s
	stepY := float64(dy) / s
	minDimX := math.Min(1.0/s, bounds.W)
	minDimY := math.Min(1.0/s, bounds.H)

	if !resizeRightBottom {
		w := math.Min(rect.W, bounds.W)
		h := math.Min(rect.H, bounds.H)
		nx := clampFloat(rect.X+stepX, bounds.X, bounds.Right()-w)
		ny := clampFloat(rect.Y+stepY, bounds.Y, bounds.Bottom()-h)
		return core.LogicalRect{X: nx, Y: ny, W: w, H: h}
	}

	x := clampFloat(rect.X, bounds.X, math.Max(bounds.X, bounds.Right()-minDimX))
	y := clampFloat(rect.Y, bounds.Y, math.Max(bounds.Y, bounds.Bottom()-minDimY))
	nw := clampFloat(rect.W+stepX, minDimX, bounds.Right()-x)
	nh := clampFloat(rect.H+stepY, minDimY, bounds.Bottom()-y)
	return core.LogicalRect{X: x, Y: y, W: nw, H: nh}
}

func validateFramePixels(frame *core.CapturedFrame) (int, error) {
	if frame == nil || frame.Width <= 0 || frame.Height <= 0 || len(frame.Pixels) == 0 {
		return 0, ErrInvalidFrame
	}
	if frame.Format != core.PixelFormatBGRA8 && frame.Format != core.PixelFormatRGBA8 {
		return 0, ErrUnsupportedPixelFormat
	}
	stride := frame.BytesPerRow
	if stride <= 0 {
		stride = frame.Width * 4
	}
	if stride < frame.Width*4 {
		return 0, ErrInvalidFrame
	}
	needed := (frame.Height-1)*stride + frame.Width*4
	if len(frame.Pixels) < needed {
		return 0, ErrInvalidFrame
	}
	return stride, nil
}

func readPixelColor(pix []byte, format core.PixelFormat) (core.ColorRGBA, error) {
	switch format {
	case core.PixelFormatBGRA8:
		return core.ColorRGBA{R: pix[2], G: pix[1], B: pix[0], A: pix[3]}, nil
	case core.PixelFormatRGBA8:
		return core.ColorRGBA{R: pix[0], G: pix[1], B: pix[2], A: pix[3]}, nil
	default:
		return core.ColorRGBA{}, ErrUnsupportedPixelFormat
	}
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func clampFloat(v, lo, hi float64) float64 {
	if hi < lo {
		return lo
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
