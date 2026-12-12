//go:build windows

package ui

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/10166/pingo/internal/core"
	"github.com/10166/pingo/internal/windows"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestLiveWindowsPlatform(t *testing.T) {
	if os.Getenv("PINGO_WINDOWS_LIVE") != "1" {
		t.Skip("requires Windows desktop")
	}
	p, err := windows.NewPlatform()
	if err != nil {
		t.Fatal(err)
	}
	defer p.Capturer.Close()
	ctx := context.Background()
	displays := p.Capturer.Displays()
	screens := mygo.Screen.Displays()
	if len(displays) != len(screens) {
		t.Fatalf("monitor counts %d vs %d", len(displays), len(screens))
	}
	logical := func(r mygo.Rectangle) core.LogicalRect {
		return core.LogicalRect{X: float64(r.X), Y: float64(r.Y), W: float64(r.Width), H: float64(r.Height)}
	}
	var primary core.DisplayInfo
	for _, d := range displays {
		t.Logf("display %+v", d)
		if d.IsPrimary {
			primary = d
		}
		match := false
		for _, screen := range screens {
			if d.ID == core.DisplayID(screen.ID) && d.Bounds == logical(screen.Bounds) && d.WorkArea == logical(screen.WorkArea) && d.Scale == screen.ScaleFactor && d.IsPrimary == screen.Primary {
				match = true
			}
		}
		if !match {
			t.Fatalf("MyGo displays differ: %+v", screens)
		}
		f, _, err := p.Capturer.CaptureDisplay(ctx, d.ID)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Release()
		if f.Width != d.PhysicalSize.W || f.Height != d.PhysicalSize.H || len(f.Pixels) != 4*f.Width*f.Height {
			t.Fatal("frame dimensions")
		}
		var rgb byte
		for i := 0; i < len(f.Pixels); i += 4 {
			rgb |= f.Pixels[i] | f.Pixels[i+1] | f.Pixels[i+2]
			if f.Pixels[i+3] != 255 {
				t.Fatal("non-opaque pixel")
			}
		}
		if rgb == 0 {
			t.Fatal("black desktop")
		}
	}
	if list, err := p.Inspector.ListVisibleWindows(); err != nil || len(list) == 0 {
		t.Fatalf("windows=%d err=%v", len(list), err)
	}
	for i := 0; ; i++ {
		point := mygo.Screen.CursorScreenPoint()
		pos := p.Inspector.CursorPosition()
		if float64(point.X) == pos.X && float64(point.Y) == pos.Y {
			break
		}
		if i == 10 {
			t.Fatalf("cursor %+v vs %+v", point, pos)
		}
		time.Sleep(30 * time.Millisecond)
	}
	// A vivid reference patch must disappear from GDI after exclusion.
	var w *mygo.Window
	mygo.RunOnMain(func() {
		w = mygo.NewWindow(mygo.WindowOptions{Title: "PinGo capture check", Frameless: true, Width: 180, Height: 180, Content: ui.View(func() {
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.RGBA(240, 10, 220, 1))).Children(func() {})
		})})
		w.SetAlwaysOnTop(true)
		w.SetBounds(mygo.Rectangle{X: int(primary.Bounds.X) + 100, Y: int(primary.Bounds.Y) + 100, Width: 180, Height: 180})
		w.Show()
	})
	defer w.Destroy()
	marker := func() bool {
		time.Sleep(450 * time.Millisecond)
		r := core.LogicalRect{X: primary.Bounds.X + 160, Y: primary.Bounds.Y + 160, W: 40, H: 40}
		f, err := p.Capturer.CaptureRect(ctx, primary.ID, r)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Release()
		n := 0
		for i := 0; i < len(f.Pixels); i += 4 {
			if f.Pixels[i] > 170 && f.Pixels[i+1] < 60 && f.Pixels[i+2] > 190 {
				n++
			}
		}
		return n > f.Width*f.Height/2
	}
	if !marker() {
		t.Fatal("reference patch missing before protection")
	}
	w.SetContentProtection(true)
	if marker() {
		t.Fatal("protected patch leaked into capture")
	}
}
