package core

import (
	"fmt"
	"math"
)

// DisplayID identifies a physical macOS display (CGDirectDisplayID).
type DisplayID uint32

// LogicalPoint represents a point in the unified global desktop coordinate space.
// Canonical coordinate convention across PinGo (outside internal/macos):
//   - Origin (0, 0) is the top-left corner of the primary display.
//   - X increases to the right; Y increases downward.
//   - Units are logical points (pt), independent of Retina scale.
type LogicalPoint struct {
	X float64
	Y float64
}

// LogicalSize represents width and height in logical points (pt).
type LogicalSize struct {
	W float64
	H float64
}

// LogicalRect represents a rectangle in logical points (top-left origin, Y-down).
type LogicalRect struct {
	X float64
	Y float64
	W float64
	H float64
}

// Empty reports whether the rectangle has zero or negative area.
func (r LogicalRect) Empty() bool {
	return r.W <= 0 || r.H <= 0
}

// Right returns X + W.
func (r LogicalRect) Right() float64 {
	return r.X + r.W
}

// Bottom returns Y + H.
func (r LogicalRect) Bottom() float64 {
	return r.Y + r.H
}

// Contains reports whether p lies inside r (half-open on right/bottom edges).
func (r LogicalRect) Contains(p LogicalPoint) bool {
	return !r.Empty() && p.X >= r.X && p.Y >= r.Y && p.X < r.Right() && p.Y < r.Bottom()
}

// Intersect returns the overlapping rectangle of r and o, or a zero rect if disjoint.
func (r LogicalRect) Intersect(o LogicalRect) LogicalRect {
	x1 := math.Max(r.X, o.X)
	y1 := math.Max(r.Y, o.Y)
	x2 := math.Min(r.Right(), o.Right())
	y2 := math.Min(r.Bottom(), o.Bottom())
	if x2 <= x1 || y2 <= y1 {
		return LogicalRect{}
	}
	return LogicalRect{X: x1, Y: y1, W: x2 - x1, H: y2 - y1}
}

// Union returns the smallest rectangle enclosing both r and o.
func (r LogicalRect) Union(o LogicalRect) LogicalRect {
	if r.Empty() {
		return o
	}
	if o.Empty() {
		return r
	}
	x1 := math.Min(r.X, o.X)
	y1 := math.Min(r.Y, o.Y)
	x2 := math.Max(r.Right(), o.Right())
	y2 := math.Max(r.Bottom(), o.Bottom())
	return LogicalRect{X: x1, Y: y1, W: x2 - x1, H: y2 - y1}
}

// ToPhysical converts a logical rect into pixel coordinates using the given Retina scale.
func (r LogicalRect) ToPhysical(scale float64) PhysicalRect {
	if scale <= 0 {
		scale = 1
	}
	return PhysicalRect{
		X: int(math.Round(r.X * scale)),
		Y: int(math.Round(r.Y * scale)),
		W: int(math.Round(r.W * scale)),
		H: int(math.Round(r.H * scale)),
	}
}

// PhysicalPoint represents a pixel coordinate on a backing bitmap/texture.
type PhysicalPoint struct {
	X int
	Y int
}

// PhysicalSize represents dimensions in physical pixels.
type PhysicalSize struct {
	W int
	H int
}

// PhysicalRect represents a rectangle in physical pixels.
type PhysicalRect struct {
	X int
	Y int
	W int
	H int
}

// Empty reports whether the physical rectangle has zero or negative area.
func (r PhysicalRect) Empty() bool {
	return r.W <= 0 || r.H <= 0
}

// ToLogical converts pixel coordinates into logical points using the given Retina scale.
func (r PhysicalRect) ToLogical(scale float64) LogicalRect {
	if scale <= 0 {
		scale = 1
	}
	return LogicalRect{
		X: float64(r.X) / scale,
		Y: float64(r.Y) / scale,
		W: float64(r.W) / scale,
		H: float64(r.H) / scale,
	}
}

// DisplayInfo describes a connected monitor in PinGo's canonical logical coordinates.
type DisplayInfo struct {
	ID           DisplayID
	Bounds       LogicalRect  // Full display bounds in global logical space
	WorkArea     LogicalRect  // Usable work area excluding menu bar and Dock
	PhysicalSize PhysicalSize // Native pixel dimensions (e.g. 3024x1964)
	Scale        float64      // Backing scale factor (1.0, 2.0, etc.)
	IsPrimary    bool
}

// ColorRGBA represents a non-premultiplied 8-bit RGBA color.
type ColorRGBA struct {
	R uint8
	G uint8
	B uint8
	A uint8
}

// Hex returns #RRGGBB (or #RRGGBBAA if alpha < 255).
func (c ColorRGBA) Hex() string {
	if c.A == 255 || c.A == 0 {
		return fmt.Sprintf("#%02X%02X%02X", c.R, c.G, c.B)
	}
	return fmt.Sprintf("#%02X%02X%02X%02X", c.R, c.G, c.B, c.A)
}

// RGBString returns an rgb(r, g, b) formatted string.
func (c ColorRGBA) RGBString() string {
	return fmt.Sprintf("rgb(%d, %d, %d)", c.R, c.G, c.B)
}

// HSLString returns an hsl(h, s%, l%) formatted string.
func (c ColorRGBA) HSLString() string {
	r := float64(c.R) / 255.0
	g := float64(c.G) / 255.0
	b := float64(c.B) / 255.0

	maxV := math.Max(r, math.Max(g, b))
	minV := math.Min(r, math.Min(g, b))
	l := (maxV + minV) / 2.0

	var h, s float64
	if maxV != minV {
		d := maxV - minV
		if l > 0.5 {
			s = d / (2.0 - maxV - minV)
		} else {
			s = d / (maxV + minV)
		}
		switch maxV {
		case r:
			h = (g - b) / d
			if g < b {
				h += 6
			}
		case g:
			h = (b-r)/d + 2
		case b:
			h = (r-g)/d + 4
		}
		h /= 6
	}

	return fmt.Sprintf("hsl(%d, %d%%, %d%%)",
		int(math.Round(h*360)),
		int(math.Round(s*100)),
		int(math.Round(l*100)),
	)
}
