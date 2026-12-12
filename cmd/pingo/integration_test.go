package main

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/10166/pingo/internal/annotate"
	"github.com/10166/pingo/internal/app"
	"github.com/10166/pingo/internal/capture"
	"github.com/10166/pingo/internal/core"
	"github.com/10166/pingo/internal/ocr"
	"github.com/10166/pingo/internal/platform"
	"github.com/10166/pingo/internal/stitch"
	"golang.org/x/image/webp"
)

type memClipboard struct {
	img  *image.NRGBA
	text string
}

func (m *memClipboard) ReadImage() (*image.NRGBA, error) {
	if m.img == nil {
		return nil, os.ErrNotExist
	}
	return toNRGBA(m.img), nil
}
func (m *memClipboard) WriteImage(img *image.NRGBA) error {
	m.img = toNRGBA(img)
	return nil
}
func (m *memClipboard) ReadText() (string, error)   { return m.text, nil }
func (m *memClipboard) WriteText(text string) error { m.text = text; return nil }

func TestAnnotateDocAdapterAndCompositeAllFormats(t *testing.T) {
	ad := newAnnotateDocAdapter()
	ad.SetActiveTool(core.ToolRect)
	id1 := ad.AddItem(core.AnnotationItem{
		Tool:   core.ToolRect,
		Bounds: core.LogicalRect{X: 10, Y: 10, W: 80, H: 40},
		Style:  ad.Style(),
	})
	if id1 == 0 || ad.SelectedID() != id1 {
		t.Fatalf("expected valid selected id, got %d", id1)
	}
	if !ad.MoveItem(id1, 5, 5) {
		t.Fatal("expected MoveItem to succeed")
	}
	if _, ok := ad.HitTest(core.LogicalPoint{X: 15, Y: 15}); !ok {
		t.Fatal("expected HitTest to hit moved rectangle edge")
	}
	if !ad.Undo() {
		t.Fatal("expected Undo of MoveItem")
	}
	if !ad.Undo() || ad.CanUndo() {
		t.Fatal("expected second Undo back to empty")
	}
	if !ad.Redo() || !ad.Redo() || len(ad.Items()) != 1 {
		t.Fatal("expected Redo to restore moved item")
	}

	base := image.NewNRGBA(image.Rect(0, 0, 200, 120))
	for y := 0; y < 120; y++ {
		for x := 0; x < 200; x++ {
			base.SetNRGBA(x, y, color.NRGBA{R: 30, G: 60, B: 120, A: 255})
		}
	}

	comp := annotate.Composite(base, ad.Document(), 2.0, true)
	for _, tc := range []struct {
		name   string
		format core.ExportFormat
		decode func([]byte) (image.Image, error)
	}{
		{"PNG", core.FormatPNG, func(b []byte) (image.Image, error) { return png.Decode(bytes.NewReader(b)) }},
		{"JPEG", core.FormatJPEG, func(b []byte) (image.Image, error) { return jpeg.Decode(bytes.NewReader(b)) }},
		{"WebP", core.FormatWebP, func(b []byte) (image.Image, error) { return webp.Decode(bytes.NewReader(b)) }},
	} {
		data, err := annotate.Encode(comp, tc.format, 92)
		if err != nil {
			t.Fatalf("%s encode failed: %v", tc.name, err)
		}
		dec, err := tc.decode(data)
		if err != nil {
			t.Fatalf("%s decode failed: %v", tc.name, err)
		}
		if dec.Bounds().Dx() != 200 || dec.Bounds().Dy() != 120 {
			t.Fatalf("%s dimension mismatch: %v", tc.name, dec.Bounds())
		}
	}
}

func TestEndToEndControllerPipelineAnd50CycleRelease(t *testing.T) {
	tmpDir := t.TempDir()
	cfgStore := app.NewConfigStore(filepath.Join(tmpDir, "config.json"))
	cfg := core.DefaultConfig()
	cfg.Export.SaveDir = filepath.Join(tmpDir, "exports")
	cfg.Export.Format = core.FormatWebP
	if err := cfgStore.Save(cfg); err != nil {
		t.Fatalf("save config: %v", err)
	}

	histStore, err := app.NewDiskHistoryStore(filepath.Join(tmpDir, "history"), 5)
	if err != nil {
		t.Fatalf("history store: %v", err)
	}

	plat := platform.NewStub()
	clip := &memClipboard{}
	ctrl := NewAppController(plat, cfgStore, histStore, clip)

	// Simulate 50 capture -> annotate -> copy/cancel cycles verifying zero leaked frames.
	var released atomic.Int32
	for i := 0; i < 50; i++ {
		if err := ctrl.state.Transition(app.StateCapturing); err != nil {
			t.Fatalf("cycle %d -> Capturing: %v", i, err)
		}
		frame := makeSyntheticBGRAFrame(400, 300, func() { released.Add(1) })
		ctrl.state.AttachFrames(frame)
		ctrl.mu.Lock()
		ctrl.activeDisplay = core.DisplayInfo{ID: 1, Bounds: core.LogicalRect{W: 200, H: 150}, Scale: 2.0, IsPrimary: true}
		ctrl.activeFrame = frame
		ctrl.mu.Unlock()

		if err := ctrl.state.Transition(app.StateOverlayActive); err != nil {
			t.Fatalf("cycle %d -> OverlayActive: %v", i, err)
		}

		if i == 0 {
			// Verify saveImageToDisk produces a valid WebP file on disk.
			img, _, appName, err := ctrl.ensureCompositedSelection(core.LogicalRect{X: 10, Y: 10, W: 80, H: 60})
			if err != nil {
				t.Fatalf("ensureCompositedSelection: %v", err)
			}
			savedPath, err := ctrl.saveImageToDisk(img, appName)
			if err != nil {
				t.Fatalf("saveImageToDisk(WebP): %v", err)
			}
			if filepath.Ext(savedPath) != ".webp" {
				t.Fatalf("expected .webp file, got %s", savedPath)
			}
			raw, err := os.ReadFile(savedPath)
			if err != nil {
				t.Fatalf("read saved webp: %v", err)
			}
			if _, err := webp.Decode(bytes.NewReader(raw)); err != nil {
				t.Fatalf("decode saved webp: %v", err)
			}
		}

		ctrl.dismissToIdle()
		if ctrl.state.ActiveFrameCount() != 0 {
			t.Fatalf("cycle %d leaked active frames: %d", i, ctrl.state.ActiveFrameCount())
		}
	}
	if released.Load() != 50 {
		t.Fatalf("expected 50 releases, got %d", released.Load())
	}

	// Verify capture.SampleMagnifier + PinSelectText + Stitcher integration.
	sampleFrame := makeSyntheticBGRAFrame(100, 100, nil)
	mag, err := capture.SampleMagnifier(sampleFrame, core.LogicalPoint{X: 20, Y: 20}, 11)
	if err != nil || len(mag.Pixels) != 121 {
		t.Fatalf("SampleMagnifier failed: err=%v len=%d", err, len(mag.Pixels))
	}

	ocrRes := &core.OCRResult{
		Blocks: []core.OCRBlock{
			{Text: "Hello PinGo", Box: core.NormalizedRect{X: 0.1, Y: 0.2, W: 0.5, H: 0.1}},
		},
	}
	if formatted := ocr.FormatResult(ocrRes, core.LayoutSmartMerge); formatted != "Hello PinGo" {
		t.Fatalf("unexpected FormatResult: %q", formatted)
	}
	rects, txt := ctrl.handlePinSelectText(ocrRes, core.LogicalPoint{X: 10, Y: 25}, core.LogicalPoint{X: 60, Y: 25}, core.LogicalSize{W: 100, H: 100})
	if len(rects) == 0 || txt == "" {
		t.Fatalf("expected PinSelectText match, got rects=%d txt=%q", len(rects), txt)
	}

	// Verify RollingStitcher wired cleanly.
	st := stitch.NewRollingStitcher()
	st.Reset(core.LogicalRect{W: 100, H: 80})
	f1 := makeGradientNRGBA(100, 80, 0)
	f2 := makeGradientNRGBA(100, 80, 20)
	if _, err := st.PushFrame(f1); err != nil {
		t.Fatalf("stitch f1: %v", err)
	}
	if appended, err := st.PushFrame(f2); err != nil || appended != 20 {
		t.Fatalf("stitch f2: appended=%d err=%v", appended, err)
	}
	out, err := st.Finalize()
	if err != nil || out.Bounds().Dy() != 100 {
		t.Fatalf("stitch finalize: err=%v h=%v", err, out)
	}
	st.Release()

	// Verify hex color parsing & pin image transform helpers.
	if col, ok := parseHexColor("#38BDF8"); !ok || col.R != 0x38 || col.G != 0xBD || col.B != 0xF8 {
		t.Fatalf("unexpected parseHexColor: %+v ok=%v", col, ok)
	}
	rot := transformPinImage(image.NewNRGBA(image.Rect(0, 0, 20, 10)), 90, false, false)
	if rot.Bounds().Dx() != 10 || rot.Bounds().Dy() != 20 {
		t.Fatalf("expected rotated 10x20, got %v", rot.Bounds())
	}

	// Verify nil-safe controller construction, OnFormatOCR, and rotated Pin re-annotation layout.
	nilSafe := NewAppController(nil, nil, nil, nil)
	if nilSafe == nil {
		t.Fatal("expected non-nil AppController with nil dependencies")
	}
	multiLineOCR := &core.OCRResult{
		Blocks: []core.OCRBlock{
			{Text: "First wrapped line", Box: core.NormalizedRect{X: 0.1, Y: 0.10, W: 0.5, H: 0.08}},
			{Text: "second line", Box: core.NormalizedRect{X: 0.1, Y: 0.19, W: 0.4, H: 0.08}},
		},
	}
	merged := ctrl.handleFormatOCR(multiLineOCR, core.LayoutSmartMerge)
	preserved := ctrl.handleFormatOCR(multiLineOCR, core.LayoutPreserveLines)
	if merged == preserved || preserved != "First wrapped line\nsecond line" {
		t.Fatalf("unexpected OCR layout formats: merged=%q preserved=%q", merged, preserved)
	}

	pinImg := image.NewNRGBA(image.Rect(0, 0, 240, 120))
	ctrl.handlePinReannotate(core.PinSpec{
		ID:          "pin-rot",
		ContentType: core.PinImage,
		ScreenRect:  core.LogicalRect{X: 300, Y: 200, W: 120, H: 60},
		Image:       pinImg,
		RotationDeg: 90,
		Scale:       1.0,
	})
	reSt := ctrl.overlayCtrl.State()
	if reSt.Display.Bounds.W < 780 {
		t.Fatalf("expected generous overlay width >= 780 to avoid clipping ToolbarView, got %.1f", reSt.Display.Bounds.W)
	}
	if reSt.Selection.W != 60 || reSt.Selection.H != 120 {
		t.Fatalf("expected rotated selection 60x120 at 2x scale, got %+v", reSt.Selection)
	}
	compPin, _, _, err := ctrl.ensureCompositedSelection(reSt.Selection)
	if err != nil || compPin.Bounds().Dx() != 120 || compPin.Bounds().Dy() != 240 {
		t.Fatalf("expected re-annotated rotated output 120x240, got err=%v bounds=%v", err, compPin.Bounds())
	}
	ctrl.dismissToIdle()

	// Verify the context-aware pin shortcut and redesigned tray menu structure.
	wantPin := core.DefaultConfig().Hotkeys.PinClipboard
	if ctrl.cfg.Hotkeys.PinClipboard != wantPin {
		t.Fatalf("expected default PinClipboard hotkey %q, got %q", wantPin, ctrl.cfg.Hotkeys.PinClipboard)
	}
	// When overlay is active with selection, handlePinShortcut should pin selection instead of clipboard.
	dispPin := ctrl.primaryLogicalDisplay()
	framePin := makeSyntheticBGRAFrame(400, 300, nil)
	ctrl.mu.Lock()
	ctrl.activeDisplay = dispPin
	ctrl.activeFrame = framePin
	ctrl.mu.Unlock()
	ctrl.overlayCtrl.BeginSession(dispPin, nil, nil)
	ctrl.overlayCtrl.State().Selection = core.LogicalRect{X: 10, Y: 10, W: 120, H: 90}
	ctrl.overlayCtrl.State().HasSelection = true
	pinsBefore := ctrl.pinMgr.Count()
	ctrl.handlePinShortcut()
	if ctrl.pinMgr.Count() != pinsBefore+1 {
		t.Fatalf("expected handlePinShortcut to pin active overlay selection (before=%d after=%d)", pinsBefore, ctrl.pinMgr.Count())
	}
	ctrl.pinMgr.CloseAll()

	// Tray menu should contain crisp SVG icons, native Accelerator shortcuts, and NO parenthesized hotkey text.
	trayMenu := ctrl.buildTrayMenu()
	items := trayMenu.Items()
	if len(items) == 0 {
		t.Fatal("expected non-empty tray menu")
	}
	var foundPin bool
	for _, it := range items {
		if strings.Contains(it.Label, "(Alt+") || strings.Contains(it.Label, "(Control+") || strings.Contains(it.Label, "(Cmd") {
			t.Fatalf("tray menu item label must not inline hotkey parentheses: %q", it.Label)
		}
		if it.ID == "pin" {
			foundPin = true
			if it.Accelerator != wantPin {
				t.Fatalf("expected tray pin accelerator %q, got %q", wantPin, it.Accelerator)
			}
			if it.Icon == nil {
				t.Fatal("expected tray pin item to have template icon")
			}
		}
	}
	if !foundPin {
		t.Fatal("expected tray menu to include pin item")
	}
}

func makeSyntheticBGRAFrame(w, h int, onRelease func()) *core.CapturedFrame {
	pix := make([]byte, w*h*4)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			i := (y*w + x) * 4
			pix[i+0] = byte(x) // B
			pix[i+1] = byte(y) // G
			pix[i+2] = 200     // R
			pix[i+3] = 255     // A
		}
	}
	return &core.CapturedFrame{
		DisplayID:   1,
		Bounds:      core.LogicalRect{W: float64(w) / 2, H: float64(h) / 2},
		Width:       w,
		Height:      h,
		BytesPerRow: w * 4,
		Scale:       2.0,
		Format:      core.PixelFormatBGRA8,
		Pixels:      pix,
		ReleaseFunc: onRelease,
	}
}

func makeGradientNRGBA(w, h, yOffset int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		gy := y + yOffset
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, color.NRGBA{
				R: uint8((gy*7 + x*3) % 251),
				G: uint8((gy*11 + x*5) % 241),
				B: uint8((gy*13 + x*17) % 239),
				A: 255,
			})
		}
	}
	return img
}

func TestAppControllerUpdateThrottlingAndAppearance(t *testing.T) {
	tmpDir := t.TempDir()
	cfgStore := app.NewConfigStore(filepath.Join(tmpDir, "config.json"))
	cfg := core.DefaultConfig()
	if cfg.Appearance != core.AppearanceSystem {
		t.Fatalf("expected default AppearanceSystem, got %q", cfg.Appearance)
	}
	if err := cfgStore.Save(cfg); err != nil {
		t.Fatalf("save config: %v", err)
	}

	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"tag_name": "v9.9.0",
			"name": "PinGo v9.9.0",
			"body": "Test release",
			"html_url": "https://github.com/10166/pingo/releases/tag/v9.9.0",
			"assets": [{"name": "PinGo-v9.9.0-arm64.dmg", "browser_download_url": "https://example.com/PinGo-v9.9.0-arm64.dmg"}]
		}`))
	}))
	defer srv.Close()

	ctrl := NewAppController(platform.NewStub(), cfgStore, nil, &memClipboard{})
	ctrl.updater.APIBaseURL = srv.URL

	// 1. First auto-check runs (LastCheckedAt is zero) and persists LastCheckedAt.
	info, checked := ctrl.checkUpdatesAuto(context.Background())
	if !checked || info == nil || !info.HasUpdate {
		t.Fatalf("expected first auto-check to find update, got checked=%v info=%+v", checked, info)
	}
	if hits.Load() != 1 {
		t.Fatalf("expected 1 HTTP hit, got %d", hits.Load())
	}

	// 2. Immediate second auto-check is throttled (zero HTTP hits).
	if _, checked2 := ctrl.checkUpdatesAuto(context.Background()); checked2 {
		t.Fatal("expected immediate second auto-check to be throttled")
	}
	if hits.Load() != 1 {
		t.Fatalf("expected still 1 HTTP hit after throttle, got %d", hits.Load())
	}

	// 3. Reloading persisted config preserves LastCheckedAt >= 24h throttle.
	reloaded, err := cfgStore.Load()
	if err != nil {
		t.Fatalf("reload config: %v", err)
	}
	if reloaded.Update.LastCheckedAt.IsZero() {
		t.Fatal("expected LastCheckedAt persisted to config.json")
	}
	if ctrl.updater.ShouldAutoCheck(reloaded.Update) {
		t.Fatal("expected reloaded config to remain throttled")
	}

	// 4. Manual check bypasses the auto-check interval.
	manualInfo, err := ctrl.CheckUpdatesManual()
	if err != nil || manualInfo == nil || !manualInfo.HasUpdate {
		t.Fatalf("expected manual check to succeed, got info=%+v err=%v", manualInfo, err)
	}
	if hits.Load() != 2 {
		t.Fatalf("expected 2 HTTP hits after manual check, got %d", hits.Load())
	}
	_ = time.Now()
}
