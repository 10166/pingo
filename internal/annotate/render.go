package annotate

import (
	"image"
	"image/color"
	"math"
	"strconv"
	"strings"
	"sync"

	"github.com/10166/pingo/internal/core"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

var (
	fontOnce      sync.Once
	parsedFont    *opentype.Font
	parsedFontErr error
	faceCacheMu   sync.Mutex
	faceCache     = make(map[int]font.Face)
)

func getFontFace(pixelSize float64) font.Face {
	fontOnce.Do(func() {
		parsedFont, parsedFontErr = opentype.Parse(goregular.TTF)
	})
	if parsedFontErr != nil || parsedFont == nil {
		return basicfont.Face7x13
	}
	sz := int(math.Round(pixelSize))
	if sz < 8 {
		sz = 8
	}
	if sz > 256 {
		sz = 256
	}

	faceCacheMu.Lock()
	defer faceCacheMu.Unlock()
	if f, ok := faceCache[sz]; ok {
		return f
	}
	f, err := opentype.NewFace(parsedFont, &opentype.FaceOptions{
		Size:    float64(sz),
		DPI:     72,
		Hinting: font.HintingFull,
	})
	if err != nil {
		return basicfont.Face7x13
	}
	faceCache[sz] = f
	return f
}

// Composite renders all vector annotations in doc onto a copy of base at either native Retina
// resolution (retinaExport=true) or 1x logical resolution (retinaExport=false).
// Never mutates base.
func Composite(base *image.NRGBA, doc *Document, sourceScale float64, retinaExport bool) *image.NRGBA {
	if base == nil {
		return nil
	}
	if sourceScale <= 0 {
		sourceScale = 1.0
	}

	b := base.Bounds()
	srcW, srcH := b.Dx(), b.Dy()
	if srcW <= 0 || srcH <= 0 {
		return image.NewNRGBA(image.Rect(0, 0, 0, 0))
	}

	var dst *image.NRGBA
	var renderScale float64

	if retinaExport || sourceScale == 1.0 {
		dst = cloneNRGBAZeroOrigin(base)
		renderScale = sourceScale
	} else {
		dstW := int(math.Round(float64(srcW) / sourceScale))
		dstH := int(math.Round(float64(srcH) / sourceScale))
		if dstW < 1 {
			dstW = 1
		}
		if dstH < 1 {
			dstH = 1
		}
		dst = downscaleNRGBA(base, dstW, dstH)
		renderScale = 1.0
	}

	if doc == nil {
		return dst
	}

	items := doc.Items()
	for i := range items {
		renderItem(dst, &items[i], renderScale)
	}
	return dst
}

func cloneNRGBAZeroOrigin(src *image.NRGBA) *image.NRGBA {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	rowBytes := w * 4
	for y := 0; y < h; y++ {
		sOff := y * src.Stride
		dOff := y * dst.Stride
		copy(dst.Pix[dOff:dOff+rowBytes], src.Pix[sOff:sOff+rowBytes])
	}
	return dst
}

func downscaleNRGBA(src *image.NRGBA, dstW, dstH int) *image.NRGBA {
	sb := src.Bounds()
	srcW, srcH := sb.Dx(), sb.Dy()
	dst := image.NewNRGBA(image.Rect(0, 0, dstW, dstH))
	if srcW <= 0 || srcH <= 0 || dstW <= 0 || dstH <= 0 {
		return dst
	}

	scaleX := float64(srcW) / float64(dstW)
	scaleY := float64(srcH) / float64(dstH)

	for dy := 0; dy < dstH; dy++ {
		sy0 := int(math.Floor(float64(dy) * scaleY))
		sy1 := int(math.Ceil(float64(dy+1) * scaleY))
		if sy1 <= sy0 {
			sy1 = sy0 + 1
		}
		if sy1 > srcH {
			sy1 = srcH
		}

		dRow := dy * dst.Stride
		for dx := 0; dx < dstW; dx++ {
			sx0 := int(math.Floor(float64(dx) * scaleX))
			sx1 := int(math.Ceil(float64(dx+1) * scaleX))
			if sx1 <= sx0 {
				sx1 = sx0 + 1
			}
			if sx1 > srcW {
				sx1 = srcW
			}

			var sumR, sumG, sumB, sumA, count uint64
			for sy := sy0; sy < sy1; sy++ {
				sOff := sy*src.Stride + sx0*4
				for sx := sx0; sx < sx1; sx++ {
					a := uint64(src.Pix[sOff+3])
					sumR += uint64(src.Pix[sOff+0]) * a
					sumG += uint64(src.Pix[sOff+1]) * a
					sumB += uint64(src.Pix[sOff+2]) * a
					sumA += a
					count++
					sOff += 4
				}
			}

			dOff := dRow + dx*4
			if count == 0 {
				continue
			}
			outA := (sumA + count/2) / count
			dst.Pix[dOff+3] = uint8(outA)
			if sumA > 0 {
				dst.Pix[dOff+0] = uint8((sumR + sumA/2) / sumA)
				dst.Pix[dOff+1] = uint8((sumG + sumA/2) / sumA)
				dst.Pix[dOff+2] = uint8((sumB + sumA/2) / sumA)
			}
		}
	}
	return dst
}

func resolveColor(item *core.AnnotationItem) color.NRGBA {
	c := item.Style.Color
	op := item.Style.Opacity
	if op <= 0 {
		if item.Tool == core.ToolHighlighter && c.A == 255 {
			op = 0.4
		} else {
			op = 1.0
		}
	} else if op > 1.0 {
		op = 1.0
	}
	a := uint8(math.Round(float64(c.A) * op))
	return color.NRGBA{R: c.R, G: c.G, B: c.B, A: a}
}

func renderItem(dst *image.NRGBA, item *core.AnnotationItem, scale float64) {
	col := resolveColor(item)
	sw := effectiveStrokeWidth(item) * scale
	if sw < 1.0 {
		sw = 1.0
	}

	switch item.Tool {
	case core.ToolSelect:
		return

	case core.ToolRect:
		r := scaleRect(itemBoundsOrPoints(item), scale)
		drawRoundRectStroke(dst, r, 0, sw, col)

	case core.ToolRoundRect:
		r := scaleRect(itemBoundsOrPoints(item), scale)
		cr := math.Min(12.0*scale, math.Min(r.W, r.H)*0.25)
		drawRoundRectStroke(dst, r, cr, sw, col)

	case core.ToolEllipse:
		r := scaleRect(itemBoundsOrPoints(item), scale)
		drawEllipseStroke(dst, r, sw, col)

	case core.ToolLine:
		a, b, ok := itemEndpoints(item)
		if !ok {
			return
		}
		drawSegmentAA(dst, a.X*scale, a.Y*scale, b.X*scale, b.Y*scale, sw, col)

	case core.ToolArrow:
		a, b, ok := itemEndpoints(item)
		if !ok {
			return
		}
		ax, ay := a.X*scale, a.Y*scale
		bx, by := b.X*scale, b.Y*scale
		drawArrow(dst, ax, ay, bx, by, sw, col)

	case core.ToolBrush:
		if len(item.Points) == 0 {
			return
		}
		pts := scalePoints(item.Points, scale)
		if col.A < 255 {
			drawPolylineUniformAlpha(dst, pts, sw, col)
		} else {
			drawPolylineOpaque(dst, pts, sw, col)
		}

	case core.ToolHighlighter:
		if len(item.Points) == 0 {
			return
		}
		pts := scalePoints(item.Points, scale)
		drawPolylineUniformAlpha(dst, pts, sw, col)

	case core.ToolMosaic:
		blockSize := item.Style.MosaicBlock
		if blockSize <= 0 {
			blockSize = 12
		}
		scaledBlock := int(math.Round(float64(blockSize) * scale))
		if scaledBlock < 2 {
			scaledBlock = 2
		}
		r := normalizeLogicalRect(item.Bounds)
		if !r.Empty() {
			pr := r.ToPhysical(scale)
			ApplyMosaic(dst, image.Rect(pr.X, pr.Y, pr.X+pr.W, pr.Y+pr.H), scaledBlock)
		} else if len(item.Points) > 0 {
			pts := scalePoints(item.Points, scale)
			applyMosaicBrush(dst, pts, sw, scaledBlock)
		}

	case core.ToolBlur:
		radius := item.Style.BlurRadius
		if radius <= 0 {
			radius = 8.0
		}
		scaledRadius := radius * scale
		r := normalizeLogicalRect(item.Bounds)
		if !r.Empty() {
			pr := r.ToPhysical(scale)
			ApplyGaussianBlur(dst, image.Rect(pr.X, pr.Y, pr.X+pr.W, pr.Y+pr.H), scaledRadius)
		} else if len(item.Points) > 0 {
			pts := scalePoints(item.Points, scale)
			applyBlurBrush(dst, pts, sw, scaledRadius)
		}

	case core.ToolStepNumber:
		cx, cy, radius := stepBadgeGeometry(item)
		cx *= scale
		cy *= scale
		radius *= scale
		drawStepBadge(dst, cx, cy, radius, item.StepNum, col)

	case core.ToolText:
		if item.Text == "" {
			return
		}
		fontSize := item.Style.FontSize
		if fontSize <= 0 {
			fontSize = 16.0
		}
		scaledSize := fontSize * scale
		var ox, oy float64
		if !item.Bounds.Empty() {
			ox = item.Bounds.X * scale
			oy = item.Bounds.Y * scale
		} else if len(item.Points) > 0 {
			ox = item.Points[0].X * scale
			oy = item.Points[0].Y * scale
		}
		drawText(dst, ox, oy, item.Text, scaledSize, col)
	}
}

func scaleRect(r core.LogicalRect, scale float64) core.LogicalRect {
	return core.LogicalRect{
		X: r.X * scale,
		Y: r.Y * scale,
		W: r.W * scale,
		H: r.H * scale,
	}
}

func scalePoints(pts []core.LogicalPoint, scale float64) []core.LogicalPoint {
	out := make([]core.LogicalPoint, len(pts))
	for i, p := range pts {
		out[i] = core.LogicalPoint{X: p.X * scale, Y: p.Y * scale}
	}
	return out
}

// blendPixel composites src (non-premultiplied) with coverage cov in [0, 1] onto dst at (x, y).
func blendPixel(dst *image.NRGBA, x, y int, c color.NRGBA, cov float64) {
	if cov <= 0 || c.A == 0 {
		return
	}
	b := dst.Bounds()
	if x < b.Min.X || x >= b.Max.X || y < b.Min.Y || y >= b.Max.Y {
		return
	}
	if cov > 1 {
		cov = 1
	}

	sa := (float64(c.A) / 255.0) * cov
	off := (y-b.Min.Y)*dst.Stride + (x-b.Min.X)*4

	if sa >= 0.9999 {
		dst.Pix[off+0] = c.R
		dst.Pix[off+1] = c.G
		dst.Pix[off+2] = c.B
		dst.Pix[off+3] = 255
		return
	}

	da := float64(dst.Pix[off+3]) / 255.0
	outA := sa + da*(1.0-sa)
	if outA <= 1e-6 {
		dst.Pix[off+0] = 0
		dst.Pix[off+1] = 0
		dst.Pix[off+2] = 0
		dst.Pix[off+3] = 0
		return
	}

	invSA := 1.0 - sa
	sr := float64(c.R)
	sg := float64(c.G)
	sb := float64(c.B)
	dr := float64(dst.Pix[off+0])
	dg := float64(dst.Pix[off+1])
	db := float64(dst.Pix[off+2])

	dst.Pix[off+0] = clampUint8((sr*sa + dr*da*invSA) / outA)
	dst.Pix[off+1] = clampUint8((sg*sa + dg*da*invSA) / outA)
	dst.Pix[off+2] = clampUint8((sb*sa + db*da*invSA) / outA)
	dst.Pix[off+3] = clampUint8(outA * 255.0)
}

func clampUint8(v float64) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint8(v + 0.5)
}

func drawRoundRectStroke(dst *image.NRGBA, r core.LogicalRect, cr, sw float64, col color.NRGBA) {
	if r.W <= 0 || r.H <= 0 || col.A == 0 {
		return
	}
	halfSW := sw / 2.0
	pad := halfSW + 1.5
	b := dst.Bounds()
	minX := maxInt(b.Min.X, int(math.Floor(r.X-pad)))
	maxX := minInt(b.Max.X-1, int(math.Ceil(r.X+r.W+pad)))
	minY := maxInt(b.Min.Y, int(math.Floor(r.Y-pad)))
	maxY := minInt(b.Max.Y-1, int(math.Ceil(r.Y+r.H+pad)))

	cx := r.X + r.W/2.0
	cy := r.Y + r.H/2.0
	hw := r.W / 2.0
	hh := r.H / 2.0

	skipMinX := int(math.Ceil(r.X + cr + halfSW + 1.5))
	skipMaxX := int(math.Floor(r.X + r.W - cr - halfSW - 1.5))
	skipMinY := int(math.Ceil(r.Y + halfSW + 1.5))
	skipMaxY := int(math.Floor(r.Y + r.H - halfSW - 1.5))
	canSkipX := skipMinX <= skipMaxX

	for y := minY; y <= maxY; y++ {
		py := float64(y) + 0.5
		skipY := canSkipX && y >= skipMinY && y <= skipMaxY
		for x := minX; x <= maxX; x++ {
			if skipY && x == skipMinX {
				x = skipMaxX
				continue
			}
			px := float64(x) + 0.5
			dist := math.Abs(sdRoundRect(px, py, cx, cy, hw, hh, cr)) - halfSW
			if dist < 0.75 {
				cov := 0.75 - dist
				if cov > 1.0 {
					cov = 1.0
				}
				if cov > 0 {
					blendPixel(dst, x, y, col, cov)
				}
			}
		}
	}
}

func drawEllipseStroke(dst *image.NRGBA, r core.LogicalRect, sw float64, col color.NRGBA) {
	if r.W <= 0 || r.H <= 0 || col.A == 0 {
		return
	}
	halfSW := sw / 2.0
	pad := halfSW + 1.5
	b := dst.Bounds()
	minX := maxInt(b.Min.X, int(math.Floor(r.X-pad)))
	maxX := minInt(b.Max.X-1, int(math.Ceil(r.X+r.W+pad)))
	minY := maxInt(b.Min.Y, int(math.Floor(r.Y-pad)))
	maxY := minInt(b.Max.Y-1, int(math.Ceil(r.Y+r.H+pad)))

	cx := r.X + r.W/2.0
	cy := r.Y + r.H/2.0
	rx := r.W / 2.0
	ry := r.H / 2.0

	for y := minY; y <= maxY; y++ {
		py := float64(y) + 0.5
		for x := minX; x <= maxX; x++ {
			px := float64(x) + 0.5
			dist := distToEllipseBoundary(px, py, cx, cy, rx, ry) - halfSW
			if dist < 0.75 {
				cov := 0.75 - dist
				if cov > 1.0 {
					cov = 1.0
				}
				if cov > 0 {
					blendPixel(dst, x, y, col, cov)
				}
			}
		}
	}
}

func drawSegmentAA(dst *image.NRGBA, x0, y0, x1, y1, sw float64, col color.NRGBA) {
	if col.A == 0 {
		return
	}
	halfSW := sw / 2.0
	pad := halfSW + 1.5
	b := dst.Bounds()
	minX := maxInt(b.Min.X, int(math.Floor(math.Min(x0, x1)-pad)))
	maxX := minInt(b.Max.X-1, int(math.Ceil(math.Max(x0, x1)+pad)))
	minY := maxInt(b.Min.Y, int(math.Floor(math.Min(y0, y1)-pad)))
	maxY := minInt(b.Max.Y-1, int(math.Ceil(math.Max(y0, y1)+pad)))

	a := core.LogicalPoint{X: x0, Y: y0}
	bb := core.LogicalPoint{X: x1, Y: y1}
	for y := minY; y <= maxY; y++ {
		py := float64(y) + 0.5
		for x := minX; x <= maxX; x++ {
			px := float64(x) + 0.5
			dist := distPointToSegment(core.LogicalPoint{X: px, Y: py}, a, bb) - halfSW
			if dist < 0.75 {
				cov := 0.75 - dist
				if cov > 1.0 {
					cov = 1.0
				}
				if cov > 0 {
					blendPixel(dst, x, y, col, cov)
				}
			}
		}
	}
}

func drawArrow(dst *image.NRGBA, x0, y0, x1, y1, sw float64, col color.NRGBA) {
	if col.A == 0 {
		return
	}
	dx := x1 - x0
	dy := y1 - y0
	length := math.Hypot(dx, dy)
	if length < 1e-3 {
		drawSegmentAA(dst, x0, y0, x1, y1, sw, col)
		return
	}
	tip, left, right, ok := arrowHeadPoints(
		core.LogicalPoint{X: x0, Y: y0},
		core.LogicalPoint{X: x1, Y: y1},
		sw,
	)
	if !ok {
		return
	}

	// Shorten shaft slightly so its round cap stops cleanly inside the arrowhead base.
	ux, uy := dx/length, dy/length
	headLen := math.Hypot(tip.X-(left.X+right.X)/2, tip.Y-(left.Y+right.Y)/2)
	shaftEndX := x1 - ux*(headLen*0.75)
	shaftEndY := y1 - uy*(headLen*0.75)
	if length > headLen*0.75 {
		drawSegmentAA(dst, x0, y0, shaftEndX, shaftEndY, sw, col)
	}
	drawFilledTriangleAA(dst, tip, left, right, col)
}

func drawFilledTriangleAA(dst *image.NRGBA, a, b, c core.LogicalPoint, col color.NRGBA) {
	pad := 1.5
	bounds := dst.Bounds()
	minX := maxInt(bounds.Min.X, int(math.Floor(math.Min(a.X, math.Min(b.X, c.X))-pad)))
	maxX := minInt(bounds.Max.X-1, int(math.Ceil(math.Max(a.X, math.Max(b.X, c.X))+pad)))
	minY := maxInt(bounds.Min.Y, int(math.Floor(math.Min(a.Y, math.Min(b.Y, c.Y))-pad)))
	maxY := minInt(bounds.Max.Y-1, int(math.Ceil(math.Max(a.Y, math.Max(b.Y, c.Y))+pad)))

	for y := minY; y <= maxY; y++ {
		py := float64(y) + 0.5
		for x := minX; x <= maxX; x++ {
			px := float64(x) + 0.5
			p := core.LogicalPoint{X: px, Y: py}
			if pointInTriangle(p, a, b, c) {
				dEdge := math.Min(
					distPointToSegment(p, a, b),
					math.Min(distPointToSegment(p, b, c), distPointToSegment(p, c, a)),
				)
				cov := math.Min(1.0, dEdge+0.5)
				blendPixel(dst, x, y, col, cov)
			} else {
				dEdge := math.Min(
					distPointToSegment(p, a, b),
					math.Min(distPointToSegment(p, b, c), distPointToSegment(p, c, a)),
				)
				if dEdge < 0.75 {
					cov := 0.75 - dEdge
					blendPixel(dst, x, y, col, cov)
				}
			}
		}
	}
}

func drawPolylineOpaque(dst *image.NRGBA, pts []core.LogicalPoint, sw float64, col color.NRGBA) {
	if len(pts) == 1 {
		drawSegmentAA(dst, pts[0].X, pts[0].Y, pts[0].X, pts[0].Y, sw, col)
		return
	}
	for i := 1; i < len(pts); i++ {
		drawSegmentAA(dst, pts[i-1].X, pts[i-1].Y, pts[i].X, pts[i].Y, sw, col)
	}
}

func drawPolylineUniformAlpha(dst *image.NRGBA, pts []core.LogicalPoint, sw float64, col color.NRGBA) {
	if len(pts) == 0 || col.A == 0 {
		return
	}
	minX, minY, maxX, maxY, ok := polylineBounds(pts, sw/2.0+1.5, dst.Bounds())
	if !ok {
		return
	}
	w := maxX - minX + 1
	h := maxY - minY + 1
	covBuf := make([]float32, w*h)

	halfSW := sw / 2.0
	stampSegment := func(a, b core.LogicalPoint) {
		pad := halfSW + 1.5
		sMinX := maxInt(minX, int(math.Floor(math.Min(a.X, b.X)-pad)))
		sMaxX := minInt(maxX, int(math.Ceil(math.Max(a.X, b.X)+pad)))
		sMinY := maxInt(minY, int(math.Floor(math.Min(a.Y, b.Y)-pad)))
		sMaxY := minInt(maxY, int(math.Ceil(math.Max(a.Y, b.Y)+pad)))
		for y := sMinY; y <= sMaxY; y++ {
			py := float64(y) + 0.5
			row := (y - minY) * w
			for x := sMinX; x <= sMaxX; x++ {
				px := float64(x) + 0.5
				dist := distPointToSegment(core.LogicalPoint{X: px, Y: py}, a, b) - halfSW
				if dist < 0.75 {
					cov := float32(math.Min(1.0, 0.75-dist))
					idx := row + (x - minX)
					if cov > covBuf[idx] {
						covBuf[idx] = cov
					}
				}
			}
		}
	}

	if len(pts) == 1 {
		stampSegment(pts[0], pts[0])
	} else {
		for i := 1; i < len(pts); i++ {
			stampSegment(pts[i-1], pts[i])
		}
	}

	for y := minY; y <= maxY; y++ {
		row := (y - minY) * w
		for x := minX; x <= maxX; x++ {
			if cov := covBuf[row+(x-minX)]; cov > 0 {
				blendPixel(dst, x, y, col, float64(cov))
			}
		}
	}
}

func polylineBounds(pts []core.LogicalPoint, pad float64, clip image.Rectangle) (minX, minY, maxX, maxY int, ok bool) {
	if len(pts) == 0 || clip.Empty() {
		return 0, 0, 0, 0, false
	}
	fx0, fy0 := pts[0].X, pts[0].Y
	fx1, fy1 := fx0, fy0
	for _, p := range pts[1:] {
		if p.X < fx0 {
			fx0 = p.X
		}
		if p.X > fx1 {
			fx1 = p.X
		}
		if p.Y < fy0 {
			fy0 = p.Y
		}
		if p.Y > fy1 {
			fy1 = p.Y
		}
	}
	minX = maxInt(clip.Min.X, int(math.Floor(fx0-pad)))
	maxX = minInt(clip.Max.X-1, int(math.Ceil(fx1+pad)))
	minY = maxInt(clip.Min.Y, int(math.Floor(fy0-pad)))
	maxY = minInt(clip.Max.Y-1, int(math.Ceil(fy1+pad)))
	if minX > maxX || minY > maxY {
		return 0, 0, 0, 0, false
	}
	return minX, minY, maxX, maxY, true
}

func copySubNRGBA(src *image.NRGBA, rect image.Rectangle) *image.NRGBA {
	r := rect.Intersect(src.Bounds())
	sub := image.NewNRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
	rowBytes := r.Dx() * 4
	for y := 0; y < r.Dy(); y++ {
		sOff := (r.Min.Y+y-src.Bounds().Min.Y)*src.Stride + (r.Min.X-src.Bounds().Min.X)*4
		dOff := y * sub.Stride
		copy(sub.Pix[dOff:dOff+rowBytes], src.Pix[sOff:sOff+rowBytes])
	}
	return sub
}

func applyBrushEffect(dst *image.NRGBA, pts []core.LogicalPoint, sw float64, effectFn func(*image.NRGBA, image.Rectangle)) {
	minX, minY, maxX, maxY, ok := polylineBounds(pts, sw/2.0+2.0, dst.Bounds())
	if !ok {
		return
	}
	region := image.Rect(minX, minY, maxX+1, maxY+1)
	filtered := copySubNRGBA(dst, region)
	effectFn(filtered, filtered.Bounds())

	halfSW := sw / 2.0
	b := dst.Bounds()
	for y := region.Min.Y; y < region.Max.Y; y++ {
		py := float64(y) + 0.5
		for x := region.Min.X; x < region.Max.X; x++ {
			px := float64(x) + 0.5
			d := distPointToPolyline(core.LogicalPoint{X: px, Y: py}, pts) - halfSW
			if d <= 0 {
				fOff := (y-region.Min.Y)*filtered.Stride + (x-region.Min.X)*4
				dOff := (y-b.Min.Y)*dst.Stride + (x-b.Min.X)*4
				copy(dst.Pix[dOff:dOff+4], filtered.Pix[fOff:fOff+4])
			}
		}
	}
}

func applyMosaicBrush(dst *image.NRGBA, pts []core.LogicalPoint, sw float64, blockSize int) {
	applyBrushEffect(dst, pts, sw, func(sub *image.NRGBA, r image.Rectangle) {
		ApplyMosaic(sub, r, blockSize)
	})
}

func applyBlurBrush(dst *image.NRGBA, pts []core.LogicalPoint, sw float64, radius float64) {
	applyBrushEffect(dst, pts, sw, func(sub *image.NRGBA, r image.Rectangle) {
		ApplyGaussianBlur(sub, r, radius)
	})
}

func drawFilledCircleAA(dst *image.NRGBA, cx, cy, radius float64, col color.NRGBA) {
	if radius <= 0 || col.A == 0 {
		return
	}
	b := dst.Bounds()
	pad := 1.5
	minX := maxInt(b.Min.X, int(math.Floor(cx-radius-pad)))
	maxX := minInt(b.Max.X-1, int(math.Ceil(cx+radius+pad)))
	minY := maxInt(b.Min.Y, int(math.Floor(cy-radius-pad)))
	maxY := minInt(b.Max.Y-1, int(math.Ceil(cy+radius+pad)))

	for y := minY; y <= maxY; y++ {
		py := float64(y) + 0.5
		for x := minX; x <= maxX; x++ {
			px := float64(x) + 0.5
			dist := math.Hypot(px-cx, py-cy) - radius
			if dist < 0.75 {
				cov := 0.75 - dist
				if cov > 1.0 {
					cov = 1.0
				}
				if cov > 0 {
					blendPixel(dst, x, y, col, cov)
				}
			}
		}
	}
}

func drawStepBadge(dst *image.NRGBA, cx, cy, radius float64, stepNum int, col color.NRGBA) {
	if col.A == 0 {
		col = color.NRGBA{R: 255, G: 59, B: 48, A: 255}
	}
	// Outer white ring for legibility against dark backgrounds.
	ringCol := color.NRGBA{R: 255, G: 255, B: 255, A: col.A}
	drawFilledCircleAA(dst, cx, cy, radius+1.5, ringCol)
	drawFilledCircleAA(dst, cx, cy, radius, col)

	if stepNum <= 0 {
		stepNum = 1
	}
	label := strconv.Itoa(stepNum)
	fontSize := radius * 1.25
	if len(label) >= 2 {
		fontSize = radius * 1.05
	}
	if len(label) >= 3 {
		fontSize = radius * 0.82
	}
	face := getFontFace(fontSize)
	bounds, advance := font.BoundString(face, label)
	textW := float64(advance) / 64.0
	ascent := float64(-bounds.Min.Y) / 64.0
	descent := float64(bounds.Max.Y) / 64.0
	textH := ascent + descent

	// Choose white or dark digit color based on badge luminance.
	lum := 0.299*float64(col.R) + 0.587*float64(col.G) + 0.114*float64(col.B)
	textCol := color.NRGBA{R: 255, G: 255, B: 255, A: col.A}
	if lum > 200 {
		textCol = color.NRGBA{R: 20, G: 20, B: 20, A: col.A}
	}

	dotX := cx - textW/2.0
	dotY := cy + (ascent - textH/2.0)

	drawer := &font.Drawer{
		Dst:  dst,
		Src:  image.NewUniform(textCol),
		Face: face,
		Dot:  fixed.Point26_6{X: fixed.Int26_6(math.Round(dotX * 64)), Y: fixed.Int26_6(math.Round(dotY * 64))},
	}
	drawer.DrawString(label)
}

func drawText(dst *image.NRGBA, x, y float64, text string, fontSize float64, col color.NRGBA) {
	if col.A == 0 || text == "" {
		return
	}
	face := getFontFace(fontSize)
	metrics := face.Metrics()
	ascent := float64(metrics.Ascent) / 64.0
	lineHeight := float64(metrics.Height) / 64.0
	if lineHeight <= 0 {
		lineHeight = fontSize * 1.25
	}

	lines := strings.Split(text, "\n")
	src := image.NewUniform(col)
	for i, line := range lines {
		if line == "" {
			continue
		}
		baselineY := y + ascent + float64(i)*lineHeight
		drawer := &font.Drawer{
			Dst:  dst,
			Src:  src,
			Face: face,
			Dot:  fixed.Point26_6{X: fixed.Int26_6(math.Round(x * 64)), Y: fixed.Int26_6(math.Round(baselineY * 64))},
		}
		drawer.DrawString(line)
	}
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
