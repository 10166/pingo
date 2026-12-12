package windows

import (
	"image"
	"math"

	"github.com/10166/pingo/internal/capture"
	"github.com/10166/pingo/internal/core"
)

type monitor struct {
	core.DisplayInfo
	pixels, work image.Rectangle
	dpi          int
}

// MyGo beta.12 rounds display origins at the smallest DPI, independently
// of offsets and lengths at the monitor's own DPI. Ties go toward +infinity.
func dip(n, dpi int) float64 { return math.Floor(float64(n*96)/float64(dpi) + 0.5) }

func layout(ms []monitor) {
	minDPI := ms[0].dpi
	for _, m := range ms {
		minDPI = min(minDPI, m.dpi)
	}
	for i := range ms {
		m := &ms[i]
		m.Scale = float64(m.dpi) / 96
		m.PhysicalSize = core.PhysicalSize{W: m.pixels.Dx(), H: m.pixels.Dy()}
		m.Bounds = core.LogicalRect{X: dip(m.pixels.Min.X, minDPI), Y: dip(m.pixels.Min.Y, minDPI), W: dip(m.pixels.Dx(), m.dpi), H: dip(m.pixels.Dy(), m.dpi)}
		m.WorkArea = m.logical(m.work)
	}
}

func (m monitor) logical(r image.Rectangle) core.LogicalRect {
	off := r.Min.Sub(m.pixels.Min)
	return core.LogicalRect{X: m.Bounds.X + dip(off.X, m.dpi), Y: m.Bounds.Y + dip(off.Y, m.dpi), W: dip(r.Dx(), m.dpi), H: dip(r.Dy(), m.dpi)}
}

func (m monitor) cursor(p image.Point) core.LogicalPoint {
	off := p.Sub(m.pixels.Min)
	return core.LogicalPoint{X: m.Bounds.X + math.Floor(float64(off.X)*96/float64(m.dpi)), Y: m.Bounds.Y + math.Floor(float64(off.Y)*96/float64(m.dpi))}
}

func (m monitor) physical(r core.LogicalRect) image.Rectangle {
	// Rounded DIP dimensions can lose a pixel at fractional scale.
	if r == m.Bounds {
		return m.pixels
	}
	p := capture.LogicalToDisplayPhysical(m.DisplayInfo, r)
	return image.Rect(p.X, p.Y, p.X+p.W, p.Y+p.H).Add(m.pixels.Min)
}

// Choose the greatest intersection, then the nearest rectangle in a gap.
func owner(ms []monitor, r image.Rectangle) monitor {
	best, area, dist := 0, -1, math.MaxInt
	for i, m := range ms {
		b := m.pixels
		v := b.Intersect(r)
		a := v.Dx() * v.Dy()
		x := max(0, b.Min.X-r.Max.X, r.Min.X-b.Max.X)
		y := max(0, b.Min.Y-r.Max.Y, r.Min.Y-b.Max.Y)
		d := x*x + y*y
		if a > area || a == area && d < dist {
			best, area, dist = i, a, d
		}
	}
	return ms[best]
}
