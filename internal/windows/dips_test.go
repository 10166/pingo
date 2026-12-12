package windows

import (
	"image"
	"testing"

	"github.com/10166/pingo/internal/core"
)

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
