//go:build windows

package main

import (
	"bytes"
	"image"
	"image/draw"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/10166/pingo/internal/app"
	"github.com/10166/pingo/internal/core"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestMain(m *testing.M) {
	runtime.LockOSThread()
	if os.Getenv("PINGO_WINDOWS_LIVE") != "1" {
		os.Exit(m.Run())
	}
	mygo.App.OnWindowAllClosed(func() {})
	done := make(chan int, 1)
	mygo.App.WhenReady(func() {
		go func() {
			done <- m.Run()
			mygo.RunOnMain(func() {
				for _, w := range mygo.Windows() {
					w.Destroy()
				}
				mygo.App.Quit()
			})
		}()
	})
	if err := mygo.App.Run(); err != nil {
		panic(err)
	}
	os.Exit(<-done)
}

// Exercise the controller without registering shortcuts or touching user state.
func TestLiveWindowsCaptureToHistory(t *testing.T) {
	if os.Getenv("PINGO_WINDOWS_LIVE") != "1" {
		t.Skip("requires Windows desktop")
	}
	p, err := newPlatform()
	if err != nil {
		t.Fatal(err)
	}
	defer p.Capturer.Close()
	dir := t.TempDir()
	history, err := app.NewDiskHistoryStore(filepath.Join(dir, "history"), 5)
	if err != nil {
		t.Fatal(err)
	}
	var c *AppController
	var ready <-chan struct{}
	mygo.RunOnMain(func() {
		c = NewAppController(p, app.NewConfigStore(filepath.Join(dir, "config.json")), history, &memClipboard{})
		c.BeginCapture(intentStandard)
		ready = c.captureReady
	})
	select {
	case <-ready:
	case <-time.After(8 * time.Second):
		t.Fatal("capture timeout")
	}
	time.Sleep(300 * time.Millisecond)
	var expected []byte
	mygo.RunOnMain(func() {
		st := c.overlayCtrl.State()
		if !c.overlayCtrl.IsActive() || st.BackdropImg == nil {
			t.Error("no frozen overlay")
			return
		}
		st.HasSelection = true
		st.Selection = core.LogicalRect{X: 80, Y: 80, W: 260, H: 160}
		before, _, _, err := c.ensureCompositedSelection(st.Selection)
		if err != nil {
			t.Error(err)
			return
		}
		st.Doc.AddItem(core.AnnotationItem{Tool: core.ToolRect, Bounds: core.LogicalRect{X: 20, Y: 20, W: 100, H: 70}, Style: st.Doc.Style()})
		st.Touch()
		after, _, _, err := c.ensureCompositedSelection(st.Selection)
		if err != nil {
			t.Error(err)
			return
		}
		if bytes.Equal(before.Pix, after.Pix) {
			t.Error("annotation did not change pixels")
		}
		expected = after.Pix
		c.handlePinShortcut()
	})
	if c.pinMgr.Count() != 1 || c.overlayCtrl.IsActive() {
		t.Fatal("selection did not become a pin")
	}
	defer mygo.RunOnMain(c.pinMgr.CloseAll)
	deadline := time.Now().Add(4 * time.Second)
	for {
		list, err := history.List()
		if err != nil {
			t.Fatal(err)
		}
		if len(list) == 1 {
			img, err := history.LoadFull(list[0].ID)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(img.Pix, expected) {
				t.Fatal("history differs from annotated image")
			}
			mygo.RunOnMain(func() { c.historyWin.Open(); c.handleHistoryPin(list[0].ID) })
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("missing history entry")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if c.pinMgr.Count() != 2 {
		t.Fatal("history pin missing")
	}
	time.Sleep(300 * time.Millisecond)
	mygo.RunOnMain(func() {
		c.historyWin.Close()
		c.prefsWin.OpenTab("hotkeys")
		if c.prefsWin.State().Config.Hotkeys.Capture != "Alt+1" {
			t.Error("unexpected Windows shortcut")
		}
	})
	time.Sleep(300 * time.Millisecond)
}

func TestLiveWindowsScroll(t *testing.T) {
	if os.Getenv("PINGO_WINDOWS_LIVE") != "1" {
		t.Skip("requires Windows desktop")
	}
	p, err := newPlatform()
	if err != nil {
		t.Fatal(err)
	}
	defer p.Capturer.Close()
	var primary core.DisplayInfo
	for _, d := range p.Capturer.Displays() {
		if d.IsPrimary {
			primary = d
		}
	}
	r := core.LogicalRect{X: 80, Y: 80, W: 480, H: 360}
	size := r.ToPhysical(primary.Scale)
	w, h := size.W, size.H
	step := h / 5
	const steps = 14
	doc := image.NewNRGBA(image.Rect(0, 0, w, h+step*steps))
	rng := rand.New(rand.NewPCG(7, 19))
	for i := 0; i < len(doc.Pix); i += 4 {
		v := byte(rng.Uint32())
		doc.Pix[i], doc.Pix[i+1], doc.Pix[i+2], doc.Pix[i+3] = v, v, v, 255
	}
	viewport := func(n int) *image.NRGBA {
		frame := image.NewNRGBA(image.Rect(0, 0, w, h))
		draw.Draw(frame, frame.Bounds(), doc, image.Pt(0, n*step), draw.Src)
		track := image.Rect(w-w/20, 0, w, h)
		draw.Draw(frame, track, image.White, image.Point{}, draw.Src)
		y := n * h / (steps * 2)
		draw.Draw(frame, image.Rect(track.Min.X, y, w, y+h/3), image.Black, image.Point{}, draw.Src)
		return frame
	}
	var win *mygo.Window
	var c *AppController
	clip := &memClipboard{}
	bmp := ui.NewBitmap(viewport(0))
	mygo.RunOnMain(func() {
		win = mygo.NewWindow(mygo.WindowOptions{Title: "PinGo scroll test", Frameless: true, DisableResize: true, Width: int(r.W), Height: int(r.H), Content: ui.View(func() {
			ui.Image(bmp).Style(s.Width(s.Fill), s.Height(s.Fill))
		})})
		win.SetAlwaysOnTop(true)
		win.SetBounds(mygo.Rectangle{X: 80, Y: 80, Width: int(r.W), Height: int(r.H)})
		win.Show()
		c = NewAppController(p, nil, nil, clip)
		c.activeDisplay = primary
	})
	defer win.Destroy()
	time.Sleep(350 * time.Millisecond)
	mygo.RunOnMain(func() { c.handleStartScroll(r) })
	defer mygo.RunOnMain(c.cancelScrollCapture)
	time.Sleep(250 * time.Millisecond)
	for n := 1; n <= steps; n++ {
		frame := viewport(n)
		mygo.RunOnMain(func() { bmp.Update(frame) })
		time.Sleep(80 * time.Millisecond)
	}
	time.Sleep(300 * time.Millisecond)
	mygo.RunOnMain(func() {
		st := c.scrollHUD.State()
		t.Logf("frames=%d height=%d warning=%q", st.FrameCount.Peek(), st.StitchedHeight.Peek(), st.Warning.Peek())
		if warning := st.Warning.Peek(); warning != "" {
			t.Error(warning)
		}
		c.finishScrollCapture()
	})
	if clip.img == nil || clip.img.Bounds() != doc.Bounds() {
		t.Fatalf("expected stitched size %v", doc.Bounds())
	}
	for y := 8; y < doc.Bounds().Dy()-8; y++ {
		i := doc.PixOffset(12, y)
		if !bytes.Equal(clip.img.Pix[i:i+64], doc.Pix[i:i+64]) {
			t.Fatalf("misaligned row %d", y)
		}
	}
}
