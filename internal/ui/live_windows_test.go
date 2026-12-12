//go:build windows

package ui

// A live run of the windows on the Windows desktop, on the real windows the
// tester cannot make, behind no platform: what each controller does to its
// window, from making it to closing it, with a picture of what it shows. Set
// PINGO_WINDOWS_LIVE=1 to run it, and PINGO_LIVE_OUT_DIR for where the
// pictures go.

import (
	"image"
	"image/color"
	"image/draw"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/10166/pingo/internal/core"
	"github.com/10166/pingo/internal/windows"
	"github.com/egoist/mygo"
)

func TestMain(m *testing.M) {
	runtime.LockOSThread()
	if os.Getenv("PINGO_WINDOWS_LIVE") != "1" {
		os.Exit(m.Run())
	}
	// Keep the main loop alive between independent desktop tests.
	mygo.App.OnWindowAllClosed(func() {})
	codeCh := make(chan int, 1)
	mygo.App.WhenReady(func() {
		go func() {
			code := m.Run()
			mygo.RunOnMain(mygo.App.Quit)
			codeCh <- code
		}()
	})
	if err := mygo.App.Run(); err != nil {
		panic(err)
	}
	os.Exit(<-codeCh)
}

// livePicture saves what win shows, once it has drawn since the change.
func livePicture(t *testing.T, outDir, name string, win func() *mygo.Window) {
	t.Helper()
	time.Sleep(450 * time.Millisecond)
	w := win()
	if w == nil || w.IsDestroyed() {
		t.Errorf("%s: no window to capture", name)
		return
	}
	p, err := w.CapturePage()
	if err != nil {
		t.Errorf("%s: CapturePage: %v", name, err)
		return
	}
	f, err := os.Create(filepath.Join(outDir, name+".png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.Write(p); err != nil {
		t.Fatal(err)
	}
}

func TestLiveWindowsDesktopWindows(t *testing.T) {
	if os.Getenv("PINGO_WINDOWS_LIVE") != "1" {
		t.Skip("set PINGO_WINDOWS_LIVE=1 to run the live Windows desktop GUI check")
	}
	outDir := os.Getenv("PINGO_LIVE_OUT_DIR")
	if outDir == "" {
		outDir = t.TempDir()
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}

	screen := mygo.Screen.PrimaryDisplay()
	// The overlay opens on part of the screen, not all of it: enough to show
	// the toolbar in each of its places.
	const w, h = 900.0, 560.0
	originX := float64(screen.Bounds.X) + 80
	originY := float64(screen.Bounds.Y) + 80
	display := core.DisplayInfo{
		ID:           core.DisplayID(screen.ID),
		Bounds:       core.LogicalRect{X: originX, Y: originY, W: w, H: h},
		WorkArea:     core.LogicalRect{X: originX, Y: originY, W: w, H: h},
		PhysicalSize: core.PhysicalSize{W: int(w), H: int(h)},
		Scale:        1,
		IsPrimary:    true,
	}
	backdrop := liveBackdrop(int(w), int(h))

	// 1. Overlay: the 1x1 shell, expanded, with a selection, its style popover
	// and the OCR panel.
	plat, err := windows.NewPlatform()
	if err != nil {
		t.Fatal(err)
	}
	defer plat.Capturer.Close()
	oc := NewOverlayController(plat.WindowLevel, OverlayActions{})
	mygo.RunOnMain(func() { oc.Prewarm(display) })
	time.Sleep(300 * time.Millisecond)
	// Hidden, the shell is told to be 1x1; what the platform makes of that is
	// its own, and logged.
	if oc.win.IsVisible() {
		t.Error("prewarmed shell is visible")
	}
	t.Logf("prewarmed overlay bounds: %+v", oc.WindowBounds())
	mygo.RunOnMain(func() {
		oc.BeginSession(display, nil, nil)
		oc.AttachFrozenImage(backdrop)
	})
	time.Sleep(300 * time.Millisecond)
	if b := oc.WindowBounds(); b.Width < int(w)-2 || b.Height < int(h)-2 || b.X != int(originX) || b.Y != int(originY) {
		t.Errorf("overlay bounds %+v, want %vx%v at (%v, %v)", b, w, h, originX, originY)
	}
	livePicture(t, outDir, "live_overlay_stage1", func() *mygo.Window { return oc.win })

	mygo.RunOnMain(func() {
		st := oc.State()
		st.HasSelection = true
		st.Selection = core.LogicalRect{X: 180, Y: 120, W: 480, H: 260}
		oc.ShowOverlayToast("已复制 OCR 文本")
		st.Touch()
	})
	livePicture(t, outDir, "live_overlay_selection", func() *mygo.Window { return oc.win })

	mygo.RunOnMain(func() {
		st := oc.State()
		st.Doc.SetActiveTool(core.ToolRect)
		st.ShowStylePopover = true
		st.StatusToast = ""
		st.Touch()
	})
	livePicture(t, outDir, "live_overlay_popover", func() *mygo.Window { return oc.win })

	mygo.RunOnMain(func() {
		st := oc.State()
		st.ShowStylePopover = false
		st.OCRResult = &core.OCRResult{
			FullText: "你好 PinGo OCR",
			Blocks: []core.OCRBlock{
				{Text: "你好", Box: core.NormalizedRect{X: 0.1, Y: 0.1, W: 0.2, H: 0.1}},
				{Text: "PinGo OCR", Box: core.NormalizedRect{X: 0.1, Y: 0.25, W: 0.3, H: 0.1}},
			},
			Barcodes: []core.BarcodeResult{{Payload: "https://github.com/10166/pingo"}},
		}
		st.OCRSelected.Set("你好 PinGo OCR")
		st.Touch()
	})
	livePicture(t, outDir, "live_overlay_ocr", func() *mygo.Window { return oc.win })

	mygo.RunOnMain(oc.Dismiss)
	time.Sleep(200 * time.Millisecond)
	t.Logf("dismissed overlay bounds: %+v", oc.WindowBounds())

	// 2. Pins: an image, a text note and a color card.
	pm := NewPinManager(PinActions{})
	specs := []core.PinSpec{
		{
			ID:          "live-img",
			ContentType: core.PinImage,
			ScreenRect:  core.LogicalRect{X: originX + 60, Y: originY + 60, W: 300, H: 200},
			Image:       backdrop,
			Scale:       1,
			Opacity:     1,
			HasShadow:   true,
		},
		{
			ID:          "live-text",
			ContentType: core.PinText,
			ScreenRect:  core.LogicalRect{X: originX + 400, Y: originY + 60, W: 260, H: 110},
			Text:        "PinGo on Windows\nMyGo 1.0",
			Scale:       1,
			Opacity:     1,
		},
		{
			ID:          "live-color",
			ContentType: core.PinColor,
			ScreenRect:  core.LogicalRect{X: originX + 400, Y: originY + 200, W: 210, H: 124},
			Color:       &core.ColorRGBA{R: 59, G: 130, B: 246, A: 255},
			Scale:       1,
			Opacity:     1,
		},
	}
	var created []*PinItemState
	mygo.RunOnMain(func() {
		for _, spec := range specs {
			st, err := pm.CreatePin(spec)
			if err != nil {
				t.Errorf("CreatePin %s: %v", spec.ID, err)
				continue
			}
			created = append(created, st)
		}
	})
	if pm.Count() != len(specs) {
		t.Errorf("%d pins open, want %d", pm.Count(), len(specs))
	}
	for _, st := range created {
		livePicture(t, outDir, "live_"+st.Spec.ID, func() *mygo.Window { return st.win })
	}
	mygo.RunOnMain(func() {
		// The first toggle hides every pin, the next shows them.
		if pm.ToggleAllVisible() {
			t.Errorf("ToggleAllVisible reported the pins shown, want hidden")
		}
		if !pm.ToggleAllVisible() {
			t.Errorf("ToggleAllVisible reported the pins hidden, want shown")
		}
		pm.CloseAll()
	})
	if pm.Count() != 0 {
		t.Errorf("%d pins after CloseAll", pm.Count())
	}

	// 3. Preferences, each pane.
	pc := NewPrefsWindowController(PrefsActions{
		AppVersion: "1.1.0",
		CheckPermissions: func() core.PermissionStatus {
			return core.PermissionStatus{ScreenRecording: true}
		},
	})
	mygo.RunOnMain(pc.Open)
	for _, tab := range []string{prefsTabGeneral, prefsTabHotkeys, prefsTabExport, prefsTabPermissions, prefsTabUpdates} {
		mygo.RunOnMain(func() { pc.State().SetTab(tab) })
		livePicture(t, outDir, "live_prefs_"+tab, func() *mygo.Window { return pc.win })
	}
	mygo.RunOnMain(pc.Hide)

	// 4. History.
	hc := NewHistoryWindowController(HistoryActions{
		List: func() ([]core.HistoryEntry, error) {
			return []core.HistoryEntry{
				{ID: "h1", AppName: "Notepad", Width: 1280, Height: 720, CreatedAt: time.Now()},
				{ID: "h2", AppName: "Explorer", Width: 800, Height: 600, CreatedAt: time.Now()},
			}, nil
		},
		LoadThumbnail: func(string) (*image.NRGBA, error) { return backdrop, nil },
	})
	mygo.RunOnMain(hc.Open)
	livePicture(t, outDir, "live_history", func() *mygo.Window { return hc.win })
	mygo.RunOnMain(hc.Close)

	// 5. Toast.
	tc := NewToastController()
	mygo.RunOnMain(func() {
		tc.Show(mygo.Rectangle{X: int(originX), Y: int(originY), Width: int(w), Height: int(h)},
			"PinGo", "MyGo 1.0 on Windows", "success", 4*time.Second)
	})
	livePicture(t, outDir, "live_toast", func() *mygo.Window { return tc.win })
	mygo.RunOnMain(tc.Hide)

	// 6. Scrolling capture HUD.
	sc := NewScrollHUDController(ScrollActions{})
	mygo.RunOnMain(func() {
		sc.Open(core.LogicalRect{X: originX + 100, Y: originY + 60, W: 420, H: 440}, display.Bounds)
		sc.UpdatePreview(backdrop, 900, 2800, 12, "滚动略快，请放慢速度")
	})
	if got := sc.State().FrameCount.Peek(); got != 12 {
		t.Errorf("HUD frame count %d, want 12", got)
	}
	livePicture(t, outDir, "live_scroll_hud", func() *mygo.Window { return sc.win })
	mygo.RunOnMain(sc.Close)

	// The windows go before the app quits: the Preferences window keeps its
	// close from closing it, which would keep the app from quitting.
	mygo.RunOnMain(func() {
		for _, win := range []*mygo.Window{oc.win, pc.win, hc.win, tc.win, sc.win} {
			if win != nil && !win.IsDestroyed() {
				win.Destroy()
			}
		}
	})
	t.Logf("pictures in %s", outDir)
}

// liveBackdrop makes the frozen screen the windows show: a checkerboard with
// bars, so that dimming, cutouts and zoom show.
func liveBackdrop(w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.Draw(img, img.Bounds(), &image.Uniform{color.NRGBA{R: 236, G: 240, B: 246, A: 255}}, image.Point{}, draw.Src)
	for y := 0; y < h; y += 40 {
		for x := 0; x < w; x += 40 {
			if (x/40+y/40)%2 == 0 {
				draw.Draw(img, image.Rect(x, y, x+40, y+40), &image.Uniform{color.NRGBA{R: 96, G: 150, B: 226, A: 255}}, image.Point{}, draw.Src)
			}
		}
	}
	draw.Draw(img, image.Rect(0, 0, w, 28), &image.Uniform{color.NRGBA{R: 20, G: 24, B: 32, A: 255}}, image.Point{}, draw.Src)
	return img
}
