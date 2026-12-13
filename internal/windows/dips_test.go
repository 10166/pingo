package windows

import (
	"image"
	"testing"

	"github.com/10166/pingo/internal/capture"
	"github.com/10166/pingo/internal/core"
)

func TestFractionalDPIFrameEdges(t *testing.T) {
	// Like 3840x2160 at 275%, both dimensions lose one pixel on a DIP round trip.
	ms := []monitor{
		{pixels: image.Rect(-23, -12, 0, 0), dpi: 264},
		{pixels: image.Rect(0, 0, 1920, 1080), dpi: 96},
	}
	layout(ms)
	m := ms[0]
	frame := &core.CapturedFrame{
		Bounds: m.Bounds, Scale: m.Scale, Width: 23, Height: 12,
		Format: core.PixelFormatRGBA8, BytesPerRow: 23 * 4, Pixels: make([]byte, 23*12*4),
	}
	for i := 0; i < frame.Width*frame.Height; i++ {
		frame.Pixels[i*4] = byte(i % frame.Width)
		frame.Pixels[i*4+1] = byte(i / frame.Width)
	}
	for _, tc := range []struct {
		name  string
		local core.LogicalRect
		want  image.Rectangle
	}{
		{"full", core.LogicalRect{W: 8, H: 4}, image.Rect(0, 0, 23, 12)},
		{"right", core.LogicalRect{X: 4, W: 4, H: 2}, image.Rect(11, 0, 23, 6)},
		{"bottom", core.LogicalRect{Y: 1, W: 4, H: 3}, image.Rect(0, 3, 11, 12)},
		{"interior", core.LogicalRect{X: 1, Y: 1, W: 4, H: 2}, image.Rect(3, 3, 14, 9)},
		{"clipped", core.LogicalRect{X: 4, Y: 1, W: 8, H: 4}, image.Rect(11, 3, 23, 12)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := capture.DisplayLocalToLogical(m.DisplayInfo, tc.local)
			if got := m.physical(r.Intersect(m.Bounds)).Sub(m.pixels.Min); got != tc.want {
				t.Errorf("capture region %v, want %v", got, tc.want)
			}
			img, err := capture.CropNRGBA(frame, r)
			if err != nil {
				t.Fatal(err)
			}
			if img.Bounds().Size() != tc.want.Size() {
				t.Fatalf("crop size %v, want %v", img.Bounds().Size(), tc.want.Size())
			}
			last := img.NRGBAAt(tc.want.Dx()-1, tc.want.Dy()-1)
			if int(last.R) != tc.want.Max.X-1 || int(last.G) != tc.want.Max.Y-1 {
				t.Errorf("wrong bottom-right pixel: %v", last)
			}
		})
	}
}

func TestMixedDPI(t *testing.T) {
	ms := []monitor{{pixels: image.Rect(-2560, -100, 0, 1340), dpi: 144, work: image.Rect(-2560, -100, 0, 1280)}, {pixels: image.Rect(0, 0, 1920, 1080), dpi: 120}}
	layout(ms)
	m := ms[0]
	if m.Bounds != (core.LogicalRect{X: -2048, Y: -80, W: 1707, H: 960}) || m.WorkArea.H != 920 || m.physical(m.Bounds) != m.pixels {
		t.Fatalf("%+v", m)
	}
	if p := m.cursor(image.Pt(-2559, -98)); p.X != -2048 || p.Y != -79 {
		t.Fatal(p)
	}
	r := image.Rect(-2410, 50, -2260, 200)
	if m.physical(m.logical(r)) != r {
		t.Fatal("roundtrip")
	}
	if owner(ms, image.Rect(-30, 0, 20, 40)).dpi != 144 || owner(ms, image.Rect(500, 1200, 501, 1201)).dpi != 120 {
		t.Fatal("monitor ownership")
	}
	if dip(-1, 192) != 0 {
		t.Fatal("negative tie")
	}
}
