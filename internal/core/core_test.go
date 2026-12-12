package core

import (
	"sync/atomic"
	"testing"
)

func TestLogicalRectGeometry(t *testing.T) {
	a := LogicalRect{X: 10, Y: 20, W: 100, H: 50}
	b := LogicalRect{X: 60, Y: 40, W: 100, H: 60}

	if a.Empty() {
		t.Fatal("expected non-empty rect")
	}
	if !a.Contains(LogicalPoint{X: 10, Y: 20}) {
		t.Fatal("expected top-left corner to be contained")
	}
	if a.Contains(LogicalPoint{X: 110, Y: 20}) {
		t.Fatal("expected right edge to be exclusive")
	}

	inter := a.Intersect(b)
	if inter != (LogicalRect{X: 60, Y: 40, W: 50, H: 30}) {
		t.Fatalf("unexpected intersection: %+v", inter)
	}

	union := a.Union(b)
	if union != (LogicalRect{X: 10, Y: 20, W: 150, H: 80}) {
		t.Fatalf("unexpected union: %+v", union)
	}

	phys := a.ToPhysical(2.0)
	if phys != (PhysicalRect{X: 20, Y: 40, W: 200, H: 100}) {
		t.Fatalf("unexpected physical rect: %+v", phys)
	}
	back := phys.ToLogical(2.0)
	if back != a {
		t.Fatalf("expected roundtrip logical rect %+v, got %+v", a, back)
	}
}

func TestColorRGBAFormats(t *testing.T) {
	c := ColorRGBA{R: 255, G: 0, B: 128, A: 255}
	if got := c.Hex(); got != "#FF0080" {
		t.Fatalf("unexpected hex: %s", got)
	}
	if got := c.RGBString(); got != "rgb(255, 0, 128)" {
		t.Fatalf("unexpected rgb: %s", got)
	}
	if got := c.HSLString(); got != "hsl(330, 100%, 50%)" {
		t.Fatalf("unexpected hsl: %s", got)
	}
}

func TestCapturedFrameReleaseIdempotent(t *testing.T) {
	var count atomic.Int32
	frame := &CapturedFrame{
		IOSurfaceRef: 0x1234,
		MetalTexture: 0x5678,
		SampleBuffer: 0x9abc,
		Pixels:       []byte{1, 2, 3, 4},
		ReleaseFunc: func() {
			count.Add(1)
		},
	}

	frame.Release()
	frame.Release()

	if count.Load() != 1 {
		t.Fatalf("expected ReleaseFunc to run once, got %d", count.Load())
	}
	if frame.IOSurfaceRef != 0 || frame.MetalTexture != 0 || frame.SampleBuffer != 0 || frame.Pixels != nil {
		t.Fatal("expected frame handles and pixels to be cleared on Release")
	}
}

func TestDefaultConfig(t *testing.T) {
	win := DefaultConfigFor("windows").Hotkeys
	if win != (HotkeyConfig{Capture: "Alt+1", PinClipboard: "Alt+2", QuickOCR: "Alt+3", ScrollCapture: "Alt+4", TogglePins: "Alt+Shift+H", ClearClickThrough: "Alt+Shift+P"}) {
		t.Fatal(win)
	}
	cfg := DefaultConfigFor("darwin")
	if cfg.Hotkeys.Capture != "Control+1" {
		t.Fatalf("unexpected default capture hotkey: %s", cfg.Hotkeys.Capture)
	}
	if cfg.Hotkeys.ScrollCapture != "Control+4" {
		t.Fatalf("unexpected default scroll hotkey: %s", cfg.Hotkeys.ScrollCapture)
	}
	if cfg.History.MaxEntries != 30 {
		t.Fatalf("unexpected default max history entries: %d", cfg.History.MaxEntries)
	}
	if cfg.Appearance != AppearanceSystem {
		t.Fatalf("unexpected default appearance: %q", cfg.Appearance)
	}
	if !cfg.Update.AutoCheck || cfg.Update.IntervalHours != 24 {
		t.Fatalf("unexpected default update config: %+v", cfg.Update)
	}
}
