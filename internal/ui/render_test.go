package ui

import (
	"image"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/10166/pingo/internal/core"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func makeCheckerNRGBA(w, h int, a, b color.NRGBA) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if ((x/16)+(y/16))%2 == 0 {
				img.SetNRGBA(x, y, a)
			} else {
				img.SetNRGBA(x, y, b)
			}
		}
	}
	return img
}

func assertNonEmptyRGBA(t *testing.T, name string, img *image.RGBA) {
	t.Helper()
	if img == nil {
		t.Fatalf("%s: ui.Render returned nil image", name)
	}
	if img.Bounds().Dx() <= 0 || img.Bounds().Dy() <= 0 {
		t.Fatalf("%s: empty bounds %v", name, img.Bounds())
	}
	nonZero := 0
	for i := 0; i < len(img.Pix); i += 4 {
		if img.Pix[i] != 0 || img.Pix[i+1] != 0 || img.Pix[i+2] != 0 || img.Pix[i+3] != 0 {
			nonZero++
			if nonZero > 16 {
				return
			}
		}
	}
	t.Fatalf("%s: rendered image has fewer than 16 non-empty pixels", name)
}

func TestRenderOverlayViewCenterAndEdges(t *testing.T) {
	display := core.DisplayInfo{
		ID:     1,
		Bounds: core.LogicalRect{W: 960, H: 600},
		Scale:  2.0,
	}

	// 1. Pre-freeze Stage 1 overlay (no backdrop yet -> p.Hole cutout + snap highlight).
	stStage1 := NewOverlayState(display, nil, OverlayActions{})
	stStage1.SnapCandidates = []SnapCandidate{
		{Label: "Safari — PinGo", Bounds: core.LogicalRect{X: 120, Y: 80, W: 520, H: 360}},
	}
	stStage1.HasCursor = true
	stStage1.Cursor = core.LogicalPoint{X: 300, Y: 240}
	img1 := ui.Render(func(c *ui.Context) {
		c.SetTheme(PinGoDarkTheme())
		OverlayView(c, stStage1)
	}, 960, 600, 1)
	assertNonEmptyRGBA(t, "OverlayStage1", img1)

	// 2. Frozen backdrop + active selection + 12 vector annotations + magnifier near center.
	backdrop := makeCheckerNRGBA(960, 600, color.NRGBA{R: 40, G: 110, B: 210, A: 255}, color.NRGBA{R: 220, G: 230, B: 245, A: 255})
	stCenter := NewOverlayState(display, nil, OverlayActions{})
	stCenter.BackdropImg = backdrop
	stCenter.Backdrop = ui.NewBitmap(backdrop)
	stCenter.HasSelection = true
	stCenter.Selection = core.LogicalRect{X: 160, Y: 100, W: 560, H: 340}
	stCenter.HasCursor = true
	stCenter.Cursor = core.LogicalPoint{X: 440, Y: 260}
	stCenter.RefreshMagnifier()
	if stCenter.Magnifier == nil || len(stCenter.Magnifier.Pixels) != 121 {
		t.Fatalf("expected 11x11=121 magnifier pixels, got %#v", stCenter.Magnifier)
	}

	// Populate vector items across tool types.
	style := DefaultAnnotationStyle()
	stCenter.Doc.AddItem(core.AnnotationItem{Tool: core.ToolRect, Bounds: core.LogicalRect{X: 20, Y: 20, W: 80, H: 50}, Style: style})
	stCenter.Doc.AddItem(core.AnnotationItem{Tool: core.ToolRoundRect, Bounds: core.LogicalRect{X: 120, Y: 20, W: 80, H: 50}, Style: style})
	stCenter.Doc.AddItem(core.AnnotationItem{Tool: core.ToolEllipse, Bounds: core.LogicalRect{X: 220, Y: 20, W: 70, H: 50}, Style: style})
	stCenter.Doc.AddItem(core.AnnotationItem{Tool: core.ToolArrow, Points: []core.LogicalPoint{{X: 20, Y: 100}, {X: 140, Y: 140}}, Bounds: core.LogicalRect{X: 20, Y: 100, W: 120, H: 40}, Style: style})
	stCenter.Doc.AddItem(core.AnnotationItem{Tool: core.ToolBrush, Points: []core.LogicalPoint{{X: 160, Y: 100}, {X: 210, Y: 120}, {X: 250, Y: 110}}, Bounds: core.LogicalRect{X: 160, Y: 100, W: 90, H: 20}, Style: style})
	stCenter.Doc.AddItem(core.AnnotationItem{Tool: core.ToolHighlighter, Points: []core.LogicalPoint{{X: 20, Y: 170}, {X: 180, Y: 170}}, Bounds: core.LogicalRect{X: 20, Y: 170, W: 160, H: 12}, Style: style})
	stCenter.Doc.AddItem(core.AnnotationItem{Tool: core.ToolMosaic, Bounds: core.LogicalRect{X: 20, Y: 200, W: 90, H: 40}, Style: style})
	stCenter.Doc.AddItem(core.AnnotationItem{Tool: core.ToolBlur, Bounds: core.LogicalRect{X: 130, Y: 200, W: 90, H: 40}, Style: style})
	stCenter.Doc.AddItem(core.AnnotationItem{Tool: core.ToolStepNumber, Points: []core.LogicalPoint{{X: 260, Y: 220}}, Bounds: core.LogicalRect{X: 246, Y: 206, W: 28, H: 28}, StepNum: 1, Style: style})
	stCenter.Doc.AddItem(core.AnnotationItem{Tool: core.ToolText, Points: []core.LogicalPoint{{X: 300, Y: 210}}, Bounds: core.LogicalRect{X: 300, Y: 210, W: 120, H: 24}, Text: "PinGo 标注", Style: style})

	imgCenter := ui.Render(func(c *ui.Context) {
		c.SetTheme(PinGoDarkTheme())
		OverlayView(c, stCenter)
	}, 960, 600, 1)
	assertNonEmptyRGBA(t, "OverlayCenter", imgCenter)

	// 3. Magnifier HUD near bottom-right corner (tests edge auto-flip).
	stCenter.Cursor = core.LogicalPoint{X: 952, Y: 592}
	stCenter.RefreshMagnifier()
	imgEdge := ui.Render(func(c *ui.Context) {
		c.SetTheme(PinGoDarkTheme())
		OverlayView(c, stCenter)
	}, 960, 600, 1)
	assertNonEmptyRGBA(t, "OverlayEdgeFlip", imgEdge)

	// 4. Inline IME text editor + OCR result overlay inside OverlayView.
	stCenter.EditingText = true
	stCenter.TextDraft = "中文IME测试"
	stCenter.TextAnchor = core.LogicalPoint{X: 40, Y: 40}
	stCenter.OCRResult = &core.OCRResult{FullText: "识别测试文本"}
	stCenter.OCRSelected = "识别测试文本"
	imgTextAndOCR := ui.Render(func(c *ui.Context) {
		c.SetTheme(PinGoDarkTheme())
		OverlayView(c, stCenter)
	}, 960, 600, 1)
	assertNonEmptyRGBA(t, "OverlayInlineTextAndOCR", imgTextAndOCR)

	// Verify ClearSessionData releases backdrop pixels cleanly.
	stCenter.ClearSessionData()
	if stCenter.Backdrop != nil || stCenter.BackdropImg != nil || stCenter.HasSelection {
		t.Fatal("ClearSessionData did not release backdrop/selection state")
	}
}

func TestOverlayInteractionsViaTester(t *testing.T) {
	display := core.DisplayInfo{
		ID:     1,
		Bounds: core.LogicalRect{W: 900, H: 600},
		Scale:  1.0,
	}
	var copiedColor string
	var canceled bool
	st := NewOverlayState(display, nil, OverlayActions{
		OnCopyColor: func(text string) { copiedColor = text },
		OnCancel:    func() { canceled = true },
	})
	st.BackdropImg = makeCheckerNRGBA(900, 600, color.NRGBA{R: 12, G: 34, B: 56, A: 255}, color.NRGBA{R: 12, G: 34, B: 56, A: 255})
	st.Backdrop = ui.NewBitmap(st.BackdropImg)
	st.HasSelection = true
	st.Selection = core.LogicalRect{X: 100, Y: 100, W: 200, H: 150}
	st.HasCursor = true
	st.Cursor = core.LogicalPoint{X: 150, Y: 150}

	tester := ui.NewTester(func(c *ui.Context) {
		c.SetTheme(PinGoDarkTheme())
		OverlayView(c, st)
	}, 900, 600)
	tester.Frame()

	// 1px move right & Option+Down resize.
	tester.Key(0, ui.KeyRight)
	if st.Selection.X != 101 {
		t.Fatalf("expected 1px move X=101, got %.1f", st.Selection.X)
	}
	tester.Key(ui.Alt, ui.KeyDown)
	if st.Selection.H != 151 {
		t.Fatalf("expected Option+Down resize H=151, got %.1f", st.Selection.H)
	}

	// 'C' copies color under cursor.
	tester.Key(0, ui.KeyC)
	if copiedColor != "#0C2238" {
		t.Fatalf("expected copied color #0C2238, got %q", copiedColor)
	}

	// Undo / Redo shortcut check.
	st.Doc.AddItem(core.AnnotationItem{Tool: core.ToolRect, Bounds: core.LogicalRect{X: 10, Y: 10, W: 30, H: 30}, Style: DefaultAnnotationStyle()})
	if len(st.Doc.Items()) != 1 {
		t.Fatalf("expected 1 annotation item")
	}
	tester.Key(ui.Cmd, ui.KeyZ)
	if len(st.Doc.Items()) != 0 {
		t.Fatalf("expected Cmd+Z to undo item")
	}
	tester.Key(ui.Cmd|ui.Shift, ui.KeyZ)
	if len(st.Doc.Items()) != 1 {
		t.Fatalf("expected Cmd+Shift+Z to redo item")
	}

	// Esc cancels session.
	tester.Key(0, ui.KeyEscape)
	if !canceled {
		t.Fatalf("expected Escape to trigger OnCancel")
	}
	st.ClearSessionData()
}

func TestToolbarSmartAvoidanceAndRender(t *testing.T) {
	screen := core.LogicalRect{W: 1200, H: 800}

	below := ComputeToolbarLayout(core.LogicalRect{X: 200, Y: 120, W: 400, H: 200}, screen, 700, 42)
	if below.Placement != ToolbarBelow {
		t.Fatalf("expected ToolbarBelow, got %v", below.Placement)
	}

	above := ComputeToolbarLayout(core.LogicalRect{X: 200, Y: 580, W: 400, H: 200}, screen, 700, 42)
	if above.Placement != ToolbarAbove {
		t.Fatalf("expected ToolbarAbove, got %v", above.Placement)
	}

	inside := ComputeToolbarLayout(core.LogicalRect{X: 200, Y: 10, W: 400, H: 780}, screen, 700, 42)
	if inside.Placement != ToolbarInside {
		t.Fatalf("expected ToolbarInside, got %v", inside.Placement)
	}

	for _, tc := range []struct {
		name string
		sel  core.LogicalRect
	}{
		{"Below", core.LogicalRect{X: 150, Y: 100, W: 500, H: 220}},
		{"Above", core.LogicalRect{X: 150, Y: 540, W: 500, H: 230}},
		{"Inside", core.LogicalRect{X: 150, Y: 10, W: 500, H: 780}},
	} {
		st := NewOverlayState(core.DisplayInfo{Bounds: screen, Scale: 2}, nil, OverlayActions{})
		st.HasSelection = true
		st.Selection = tc.sel
		st.ShowStylePopover = true
		st.Doc.SetActiveTool(core.ToolArrow)

		img := ui.Render(func(c *ui.Context) {
			c.SetTheme(PinGoDarkTheme())
			ToolbarView(c, st, st.Actions)
		}, 1200, 800, 1)
		assertNonEmptyRGBA(t, "Toolbar_"+tc.name, img)
	}
}

func TestRenderPinViewsAndLiveOCR(t *testing.T) {
	// 1. Image pin (rotated & flipped with zoom badge)
	pinImg := makeCheckerNRGBA(240, 160, color.NRGBA{R: 50, G: 130, B: 230, A: 255}, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
	stImg := NewPinItemState(core.PinSpec{
		ID:          "pin-img",
		ContentType: core.PinImage,
		ScreenRect:  core.LogicalRect{X: 40, Y: 40, W: 240, H: 160},
		Image:       pinImg,
		Scale:       1.5,
		Opacity:     0.9,
		RotationDeg: 90,
		FlipH:       true,
		HasShadow:   true,
	})
	stImg.ShowBadge = true
	stImg.BadgeText = "150%"
	r1 := ui.Render(func(c *ui.Context) {
		c.SetTheme(PinGoDarkTheme())
		PinView(c, stImg, PinActions{}, nil)
	}, 240, 160, 1)
	assertNonEmptyRGBA(t, "PinImage", r1)

	// 2. In-Pin OCR selection highlight overlay (on-demand via Cmd+O)
	ocrCalled := 0
	var copiedOCR string
	actions := PinActions{
		OnOCR: func(spec core.PinSpec) (*core.OCRResult, error) {
			ocrCalled++
			return &core.OCRResult{
				FullText: "Hello PinGo OCR",
				Blocks: []core.OCRBlock{
					{Text: "Hello PinGo OCR", Confidence: 0.99, Box: core.NormalizedRect{X: 0.1, Y: 0.2, W: 0.8, H: 0.2}},
				},
			}, nil
		},
		OnCopyText: func(text string) { copiedOCR = text },
	}
	if ocrCalled != 0 {
		t.Fatalf("OCR must not run automatically before Cmd+O")
	}
	tester := ui.NewTester(func(c *ui.Context) {
		c.SetTheme(PinGoDarkTheme())
		PinView(c, stImg, actions, nil)
	}, 240, 160)
	tester.Frame()

	tester.Key(ui.Cmd, ui.KeyO)
	if ocrCalled != 1 || !stImg.OCRActive || len(stImg.OCRHighlights) != 1 {
		t.Fatalf("expected Cmd+O to activate on-demand OCR once, called=%d active=%v", ocrCalled, stImg.OCRActive)
	}
	tester.Key(ui.Cmd, ui.KeyC)
	if copiedOCR != "Hello PinGo OCR" {
		t.Fatalf("expected Cmd+C to copy OCR text, got %q", copiedOCR)
	}
	rOCR := tester.Image()
	assertNonEmptyRGBA(t, "PinImageOCR", rOCR)

	// Wheel zoom clamped 10%..500% and Option+wheel opacity clamped 10%..100%.
	tester.Wheel(120, 80, 0, -300)
	if stImg.Spec.Scale < 0.10 || stImg.Spec.Scale > 5.00 {
		t.Fatalf("pin scale out of bounds: %v", stImg.Spec.Scale)
	}
	tester.HoldModifiers(ui.Alt)
	tester.Wheel(120, 80, 0, 50)
	tester.HoldModifiers(0)
	if stImg.Spec.Opacity < 0.10 || stImg.Spec.Opacity > 1.00 {
		t.Fatalf("pin opacity out of bounds: %v", stImg.Spec.Opacity)
	}

	// 3. Collapsed pin thumbnail
	stImg.Spec.Collapsed = true
	rCollapsed := ui.Render(func(c *ui.Context) {
		c.SetTheme(PinGoDarkTheme())
		PinView(c, stImg, actions, nil)
	}, 56, 56, 1)
	assertNonEmptyRGBA(t, "PinCollapsed", rCollapsed)
	stImg.Release()

	// 4. Text note pin
	stText := NewPinItemState(core.PinSpec{
		ID:          "pin-text",
		ContentType: core.PinText,
		ScreenRect:  core.LogicalRect{W: 260, H: 140},
		Text:        "func main() {\n    println(\"PinGo\")\n}",
		Scale:       1.0,
		Opacity:     1.0,
	})
	rText := ui.Render(func(c *ui.Context) {
		c.SetTheme(PinGoDarkTheme())
		PinView(c, stText, PinActions{}, nil)
	}, 260, 140, 1)
	assertNonEmptyRGBA(t, "PinText", rText)

	// 5. HEX Color card pin
	stColor := NewPinItemState(core.PinSpec{
		ID:          "pin-color",
		ContentType: core.PinColor,
		ScreenRect:  core.LogicalRect{W: 210, H: 130},
		Color:       &core.ColorRGBA{R: 59, G: 130, B: 246, A: 255},
		Scale:       1.0,
		Opacity:     1.0,
	})
	rColor := ui.Render(func(c *ui.Context) {
		c.SetTheme(PinGoDarkTheme())
		PinView(c, stColor, PinActions{}, nil)
	}, 210, 130, 1)
	assertNonEmptyRGBA(t, "PinColor", rColor)
}

func TestRenderScrollHUDHistoryPrefsAndToast(t *testing.T) {
	// 1. ScrollHUDView
	scrollPrev := makeCheckerNRGBA(180, 260, color.NRGBA{R: 35, G: 50, B: 75, A: 255}, color.NRGBA{R: 90, G: 130, B: 190, A: 255})
	scrollState := &ScrollHUDState{
		Viewport:       core.LogicalRect{X: 100, Y: 100, W: 500, H: 400},
		PreviewBitmap:  ui.NewBitmap(scrollPrev),
		StitchedWidth:  1000,
		StitchedHeight: 3420,
		FrameCount:     12,
		Warning:        "滚动略快，请放慢速度",
	}
	imgScroll := ui.Render(func(c *ui.Context) {
		c.SetTheme(PinGoDarkTheme())
		ScrollHUDView(c, scrollState)
	}, 216, 380, 1)
	assertNonEmptyRGBA(t, "ScrollHUDView", imgScroll)
	scrollState.Release()
	if scrollState.PreviewBitmap != nil {
		t.Fatal("ScrollHUDState.Release should clear PreviewBitmap")
	}

	// Verify right-edge flip for ScrollHUD placement.
	hudLeft := ComputeScrollHUDBounds(core.LogicalRect{X: 1200, Y: 100, W: 220, H: 400}, core.LogicalRect{W: 1440, H: 900})
	if hudLeft.X >= 1200 {
		t.Fatalf("expected scroll HUD to flip left of viewport, got X=%.1f", hudLeft.X)
	}

	// 2. HistoryView + ReleaseThumbnails
	thumbImg := makeCheckerNRGBA(160, 100, color.NRGBA{R: 60, G: 180, B: 120, A: 255}, color.NRGBA{R: 30, G: 90, B: 70, A: 255})
	histState := NewHistoryState(HistoryActions{
		List: func() ([]core.HistoryEntry, error) {
			return []core.HistoryEntry{
				{ID: "h1", CreatedAt: time.Now(), Width: 1280, Height: 720, AppName: "Xcode"},
				{ID: "h2", CreatedAt: time.Now(), Width: 800, Height: 600, AppName: "Safari"},
			}, nil
		},
		LoadThumbnail: func(id string) (*image.NRGBA, error) {
			return thumbImg, nil
		},
	})
	histState.Reload()
	if len(histState.Thumbnails) != 2 {
		t.Fatalf("expected 2 loaded thumbnails, got %d", len(histState.Thumbnails))
	}
	imgHist := ui.Render(func(c *ui.Context) {
		c.SetTheme(PinGoDarkTheme())
		HistoryView(c, histState, nil)
	}, 780, 540, 1)
	assertNonEmptyRGBA(t, "HistoryView", imgHist)

	histState.ReleaseThumbnails()
	if len(histState.Thumbnails) != 0 || len(histState.Entries) != 0 {
		t.Fatal("ReleaseThumbnails must clear all cached thumbnails and entries")
	}

	// 3. PrefsView (including JPEG quality slider + hotkey conflict banner)
	prefsState := NewPrefsState(PrefsActions{
		LoadConfig: func() core.Config {
			cfg := core.DefaultConfig()
			cfg.Export.Format = core.FormatJPEG
			cfg.Hotkeys.QuickOCR = cfg.Hotkeys.Capture // Trigger conflict banner
			return cfg
		},
		CheckPermissions: func() core.PermissionStatus {
			return core.PermissionStatus{ScreenRecording: true, Accessibility: false}
		},
	})
	if len(prefsState.Conflicts) == 0 {
		t.Fatal("expected hotkey conflict to be detected")
	}
	imgPrefs := ui.Render(func(c *ui.Context) {
		c.SetTheme(PinGoDarkTheme())
		PrefsView(c, prefsState, nil)
	}, 660, 640, 1)
	assertNonEmptyRGBA(t, "PrefsView", imgPrefs)

	// 4. ToastOverlayView
	imgToast := ui.Render(func(c *ui.Context) {
		c.SetTheme(PinGoDarkTheme())
		ToastOverlayView(c, &ToastState{
			Title:  "已识别并复制 42 字",
			Detail: "PinGo 离线 OCR 完成 (84ms)",
			Kind:   "success",
		})
	}, 320, 66, 1)
	assertNonEmptyRGBA(t, "ToastOverlayView", imgToast)
}

func TestOverlayIntentsOCRLayoutAndShiftAspectLock(t *testing.T) {
	display := core.DisplayInfo{
		ID:     1,
		Bounds: core.LogicalRect{W: 900, H: 600},
		Scale:  1.0,
	}

	// 1. IntentQuickOCR auto-triggers OCR on drag release and toggles layout mode.
	var ocrTriggered bool
	stOCR := NewOverlayState(display, nil, OverlayActions{
		OnOCR: func(rect core.LogicalRect, _ []core.AnnotationItem) (*core.OCRResult, error) {
			ocrTriggered = true
			return &core.OCRResult{
				FullText: "Line one Line two",
				Blocks: []core.OCRBlock{
					{Text: "Line one", Box: core.NormalizedRect{X: 0.1, Y: 0.1, W: 0.4, H: 0.1}},
					{Text: "Line two", Box: core.NormalizedRect{X: 0.1, Y: 0.2, W: 0.4, H: 0.1}},
				},
			}, nil
		},
		OnFormatOCR: func(res *core.OCRResult, mode core.TextLayoutMode) string {
			if mode == core.LayoutPreserveLines {
				return "Line one\nLine two"
			}
			return "Line one Line two"
		},
	})
	stOCR.Intent = IntentQuickOCR

	testerOCR := ui.NewTester(func(c *ui.Context) {
		c.SetTheme(PinGoDarkTheme())
		OverlayView(c, stOCR)
	}, 900, 600)
	testerOCR.Frame()

	testerOCR.Press(100, 100)
	testerOCR.Move(340, 260)
	testerOCR.Release(340, 260)
	if !ocrTriggered || stOCR.OCRResult == nil {
		t.Fatalf("expected IntentQuickOCR to auto-trigger OnOCR on selection release")
	}
	if stOCR.OCRSelected != "Line one Line two" {
		t.Fatalf("expected initial smart-merge text, got %q", stOCR.OCRSelected)
	}

	// Click "智能分段" toggle button to switch to LayoutPreserveLines and update OCRSelected.
	if err := testerOCR.Click("智能分段"); err != nil {
		t.Fatalf("Click 智能分段 failed: %v", err)
	}
	if stOCR.OCRLayoutMode != core.LayoutPreserveLines {
		t.Fatalf("expected OCRLayoutMode=LayoutPreserveLines, got %v", stOCR.OCRLayoutMode)
	}
	if stOCR.OCRSelected != "Line one\nLine two" {
		t.Fatalf("expected OCRSelected to update on toggle, got %q", stOCR.OCRSelected)
	}
	// Click again ("保留换行") to switch back to LayoutSmartMerge.
	if err := testerOCR.Click("保留换行"); err != nil {
		t.Fatalf("Click 保留换行 failed: %v", err)
	}
	if stOCR.OCRSelected != "Line one Line two" {
		t.Fatalf("expected OCRSelected to switch back to smart merge, got %q", stOCR.OCRSelected)
	}

	// 2. IntentScroll auto-triggers OnStartScroll on drag release.
	var scrollRect core.LogicalRect
	stScroll := NewOverlayState(display, nil, OverlayActions{
		OnStartScroll: func(rect core.LogicalRect) {
			scrollRect = rect
		},
	})
	stScroll.Intent = IntentScroll
	testerScroll := ui.NewTester(func(c *ui.Context) {
		c.SetTheme(PinGoDarkTheme())
		OverlayView(c, stScroll)
	}, 900, 600)
	testerScroll.Frame()

	testerScroll.Press(80, 90)
	testerScroll.Move(380, 390)
	testerScroll.Release(380, 390)
	if scrollRect.W != 300 || scrollRect.H != 300 {
		t.Fatalf("expected IntentScroll to trigger OnStartScroll with 300x300, got %+v", scrollRect)
	}

	// 3. Shift 1:1 aspect-lock for ToolMosaic and ToolBlur.
	for _, tool := range []core.ToolType{core.ToolMosaic, core.ToolBlur} {
		draft := core.AnnotationItem{
			Tool:   tool,
			Points: []core.LogicalPoint{{X: 20, Y: 20}},
		}
		updateDraftAnnotation(&draft, core.LogicalPoint{X: 90, Y: 55}, true)
		if draft.Bounds.W != 70 || draft.Bounds.H != 70 {
			t.Fatalf("tool %v with Shift expected 70x70 square, got %+v", tool, draft.Bounds)
		}
	}

	// 4. ClearSessionData resets Intent back to IntentStandard.
	stOCR.ClearSessionData()
	if stOCR.Intent != IntentStandard {
		t.Fatalf("expected ClearSessionData to reset Intent to IntentStandard, got %v", stOCR.Intent)
	}
}

func TestHeadlessControllersWithoutAppRun(t *testing.T) {
	display := core.DisplayInfo{
		ID:     1,
		Bounds: core.LogicalRect{W: 1280, H: 800},
		Scale:  2.0,
	}

	oc := NewOverlayController(nil, OverlayActions{})
	oc.Prewarm(display)
	oc.BeginSession(display, nil, nil)
	oc.SetIntent(IntentQuickOCR)
	if !oc.IsActive() || oc.State().Intent != IntentQuickOCR {
		t.Fatalf("expected active overlay with IntentQuickOCR")
	}
	oc.AttachFrozenImage(makeCheckerNRGBA(64, 64, color.NRGBA{R: 10, G: 20, B: 30, A: 255}, color.NRGBA{R: 40, G: 50, B: 60, A: 255}))
	oc.Dismiss()
	if oc.IsActive() {
		t.Fatalf("expected overlay inactive after Dismiss")
	}

	pm := NewPinManager(PinActions{})
	pin, err := pm.CreatePin(core.PinSpec{
		ID:           "headless-1",
		ContentType:  core.PinText,
		Text:         "headless pin",
		ClickThrough: true,
	})
	if err != nil || pin == nil || pm.Count() != 1 {
		t.Fatalf("CreatePin headless failed: pin=%v err=%v count=%d", pin, err, pm.Count())
	}
	if pm.ClearAllClickThrough() != 1 {
		t.Fatalf("expected 1 click-through cleared")
	}
	if pm.ToggleAllVisible() != false {
		t.Fatalf("expected ToggleAllVisible -> hidden")
	}
	pm.CloseAll()
	if pm.Count() != 0 {
		t.Fatalf("expected 0 pins after CloseAll")
	}

	sc := NewScrollHUDController(ScrollActions{})
	sc.Open(core.LogicalRect{X: 10, Y: 10, W: 300, H: 400}, display.Bounds)
	sc.UpdatePreview(makeCheckerNRGBA(40, 80, color.NRGBA{R: 1, G: 2, B: 3, A: 255}, color.NRGBA{R: 9, G: 9, B: 9, A: 255}), 40, 80, 3, "")
	if sc.State().FrameCount != 3 {
		t.Fatalf("expected FrameCount=3, got %d", sc.State().FrameCount)
	}
	sc.Close()

	hc := NewHistoryWindowController(HistoryActions{
		List: func() ([]core.HistoryEntry, error) {
			return []core.HistoryEntry{{ID: "h1", Width: 100, Height: 100}}, nil
		},
	})
	hc.Open()
	if len(hc.State().Entries) != 1 {
		t.Fatalf("expected 1 history entry on Open")
	}
	hc.Close()
	if len(hc.State().Entries) != 0 {
		t.Fatalf("expected entries released on Close")
	}

	pc := NewPrefsWindowController(PrefsActions{})
	pc.Open()
	pc.Hide()

	tc := NewToastController()
	tc.Show(mygo.Rectangle{Width: 1280, Height: 800}, "OCR", "Copied", "success", time.Millisecond)
	tc.Hide()
}

func TestOverlayToolbarButtonClicksViaTester(t *testing.T) {
	display := core.DisplayInfo{
		ID:     1,
		Bounds: core.LogicalRect{W: 1200, H: 800},
		Scale:  2.0,
	}
	var copiedCount, savedCount, pinnedCount, ocrCount, scrollCount, cancelCount int
	st := NewOverlayState(display, nil, OverlayActions{
		OnCopy: func(core.LogicalRect, []core.AnnotationItem) { copiedCount++ },
		OnSave: func(core.LogicalRect, []core.AnnotationItem) { savedCount++ },
		OnPin:  func(core.LogicalRect, []core.AnnotationItem) { pinnedCount++ },
		OnOCR: func(core.LogicalRect, []core.AnnotationItem) (*core.OCRResult, error) {
			ocrCount++
			return &core.OCRResult{FullText: "ok"}, nil
		},
		OnStartScroll: func(core.LogicalRect) { scrollCount++ },
		OnCancel:      func() { cancelCount++ },
	})
	st.BackdropImg = makeCheckerNRGBA(2400, 1600, color.NRGBA{R: 30, G: 90, B: 180, A: 255}, color.NRGBA{R: 200, G: 210, B: 230, A: 255})
	st.Backdrop = ui.NewBitmap(st.BackdropImg)

	tester := ui.NewTester(func(c *ui.Context) {
		c.SetTheme(PinGoDarkTheme())
		OverlayView(c, st)
	}, 1200, 800)
	tester.Frame()

	// Drag across screen (including near top menu-bar y=0..24) to create a selection.
	tester.Press(120, 10)
	tester.Move(680, 360)
	tester.Release(680, 360)
	tester.Frame()

	if !st.HasSelection || st.Selection.W < 500 || st.Selection.Y != 10 {
		t.Fatalf("expected full-screen top-inclusive selection, got %+v (has=%v)", st.Selection, st.HasSelection)
	}
	if st.ToolbarRect.W < 680 {
		t.Fatalf("expected wide unclipped toolbar, got %+v", st.ToolbarRect)
	}

	// Click every toolbar action pill via ui.Tester (real hit-testing & OnClick dispatch).
	for _, tc := range []struct {
		label string
		check func() int
	}{
		{"OCR", func() int { return ocrCount }},
		{"长图", func() int { return scrollCount }},
		{"贴图", func() int { return pinnedCount }},
		{"保存", func() int { return savedCount }},
		{"复制", func() int { return copiedCount }},
		{"✕", func() int { return cancelCount }},
	} {
		if err := tester.Click(tc.label); err != nil {
			t.Fatalf("Click(%q) failed: %v", tc.label, err)
		}
		if tc.label == "OCR" && st.OCRResult != nil {
			// Close the opened OCR panel before clicking the toolbar's close button.
			tester.Key(0, ui.KeyEscape)
		}
		if tc.check() != 1 {
			t.Fatalf("expected %q callback count=1, got %d", tc.label, tc.check())
		}
	}

	// Verify rendered overlay frame is transparent-safe in Stage 1 (no backdrop yet) and does not paint opaque black.
	stStage1 := NewOverlayState(display, nil, OverlayActions{})
	stStage1.HasCursor = true
	stStage1.Cursor = core.LogicalPoint{X: 300, Y: 300}
	imgStage1 := ui.Render(func(c *ui.Context) {
		c.SetTheme(PinGoDarkTheme())
		OverlayView(c, stStage1)
	}, 1200, 800, 1)
	// Alpha at (10,10) should be translucent (~56% of 255 = 143), NEVER opaque 255.
	px := imgStage1.RGBAAt(10, 10)
	if px.A == 255 {
		t.Fatalf("expected translucent Stage 1 overlay pixel at (10,10), got opaque %+v", px)
	}
}

func TestOverlayControl2PinOCRPanelAndSnap(t *testing.T) {
	display := core.DisplayInfo{
		ID:     1,
		Bounds: core.LogicalRect{W: 1200, H: 800},
		Scale:  2.0,
	}
	var pinCount int
	st := NewOverlayState(display, nil, OverlayActions{
		OnPin: func(rect core.LogicalRect, _ []core.AnnotationItem) {
			if !rect.Empty() {
				pinCount++
			}
		},
		OnOCR: func(core.LogicalRect, []core.AnnotationItem) (*core.OCRResult, error) {
			return &core.OCRResult{
				FullText: "你好 PinGo OCR",
				Blocks: []core.OCRBlock{
					{Text: "你好", Box: core.NormalizedRect{X: 0.1, Y: 0.1, W: 0.2, H: 0.1}},
					{Text: "PinGo OCR", Box: core.NormalizedRect{X: 0.1, Y: 0.25, W: 0.3, H: 0.1}},
				},
			}, nil
		},
	})
	st.BackdropImg = makeCheckerNRGBA(2400, 1600, color.NRGBA{R: 30, G: 90, B: 180, A: 255}, color.NRGBA{R: 200, G: 210, B: 230, A: 255})
	st.Backdrop = ui.NewBitmap(st.BackdropImg)

	tester := ui.NewTester(func(c *ui.Context) {
		c.SetTheme(PinGoDarkTheme())
		OverlayView(c, st)
	}, 1200, 800)
	tester.Frame()

	// 1. Verify window snap deduplication, menubar strip, and full-screen fallback.
	wins := []core.WindowInfo{
		{ID: 1, OwnerName: "Window Server", Title: "Menubar", Layer: 24, IsOnScreen: true, Bounds: core.LogicalRect{X: 0, Y: 0, W: 1200, H: 30}},
		{ID: 2, OwnerName: "Google Chrome", Title: "Docs", Layer: 0, IsOnScreen: true, Bounds: core.LogicalRect{X: 100, Y: 80, W: 700, H: 500}},
		{ID: 3, OwnerName: "Google Chrome", Title: "Duplicate", Layer: 0, IsOnScreen: true, Bounds: core.LogicalRect{X: 101, Y: 80, W: 700, H: 500}},
	}
	st.RebuildSnapCandidates(display, wins, nil, core.LogicalPoint{X: 250, Y: 16})
	if cand, ok := st.ActiveSnap(); !ok || !strings.Contains(cand.Label, "Menubar") {
		t.Fatalf("expected Menubar snap candidate at y=16, got %+v (ok=%v)", cand, ok)
	}
	st.RebuildSnapCandidates(display, wins, nil, core.LogicalPoint{X: 250, Y: 200})
	if len(st.SnapCandidates) != 2 { // deduplicated Chrome + 全屏 fallback
		t.Fatalf("expected 2 deduplicated snap candidates (Chrome + 全屏), got %d: %+v", len(st.SnapCandidates), st.SnapCandidates)
	}
	if !strings.Contains(st.SnapCandidates[0].Label, "Google Chrome") || !strings.Contains(st.SnapCandidates[0].Label, "700×500") {
		t.Fatalf("unexpected primary window snap label: %q", st.SnapCandidates[0].Label)
	}

	// Render frozen backdrop with active snap and ensure snapped region is brighter than dimmed background.
	imgSnap := ui.Render(func(c *ui.Context) {
		c.SetTheme(PinGoDarkTheme())
		OverlayView(c, st)
	}, 1200, 800, 1)
	snappedPx := imgSnap.RGBAAt(250, 200)
	dimmedPx := imgSnap.RGBAAt(20, 200)
	if int(snappedPx.R)+int(snappedPx.G)+int(snappedPx.B) <= int(dimmedPx.R)+int(dimmedPx.G)+int(dimmedPx.B) {
		t.Fatalf("expected snapped window center %v brighter than dimmed outer mask %v", snappedPx, dimmedPx)
	}

	// 2. Select region and verify Control+2 triggers OnPin!
	st.Selection = core.LogicalRect{X: 100, Y: 80, W: 400, H: 300}
	st.HasSelection = true
	tester.Frame()
	tester.Key(ui.Ctrl, ui.Key2)
	if pinCount != 1 {
		t.Fatalf("expected Control+2 to trigger OnPin once, got %d", pinCount)
	}

	// 3. Click OCR button and verify OCR result panel renders, has valid OCRPanelRect, and closes on Esc.
	if err := tester.Click("OCR"); err != nil {
		t.Fatalf("Click OCR failed: %v", err)
	}
	tester.Frame()
	if st.OCRResult == nil || st.OCRPanelRect.Empty() {
		t.Fatalf("expected OCRResult and OCRPanelRect populated, res=%v rect=%+v", st.OCRResult, st.OCRPanelRect)
	}
	tester.Key(0, ui.KeyEscape)
	if st.OCRResult != nil || !st.HasSelection {
		t.Fatalf("expected Esc to close OCR panel first while keeping selection, res=%v hasSel=%v", st.OCRResult, st.HasSelection)
	}

	// 4. Verify moving from maximized window onto overlapping smaller window/control NEVER locks onto maximized window.
	stLock := NewOverlayState(core.DisplayInfo{ID: 1, Bounds: core.LogicalRect{W: 2560, H: 1440}, Scale: 2}, nil, OverlayActions{})
	multiWins := []core.WindowInfo{
		{ID: 1, OwnerName: "系统设置", Title: "辅助功能", Layer: 0, IsOnScreen: true, Bounds: core.LogicalRect{X: 800, Y: 300, W: 740, H: 733}},
		{ID: 2, OwnerName: "Antigravity", Title: "IDE", Layer: 0, IsOnScreen: true, Bounds: core.LogicalRect{X: 0, Y: 30, W: 2560, H: 1320}},
	}
	// First hover maximized area only -> snaps to Antigravity 2560x1320.
	stLock.RebuildSnapCandidates(stLock.Display, multiWins, nil, core.LogicalPoint{X: 200, Y: 500})
	if cand, ok := stLock.ActiveSnap(); !ok || !strings.Contains(cand.Label, "Antigravity") {
		t.Fatalf("expected Antigravity snap on left half, got %+v", cand)
	}
	// Move into overlapping 系统设置 window -> must immediately snap to 系统设置 (SnapIndex=0), NOT stay locked on Antigravity!
	stLock.RebuildSnapCandidates(stLock.Display, multiWins, nil, core.LogicalPoint{X: 1000, Y: 500})
	if cand, ok := stLock.ActiveSnap(); !ok || !strings.Contains(cand.Label, "系统设置") || stLock.SnapIndex != 0 {
		t.Fatalf("expected instant switch to 系统设置 at overlap, got %+v idx=%d", cand, stLock.SnapIndex)
	}
	// Scroll-wheel cycle to Antigravity within the same window stack, move 2px inside same stack -> must keep cycled index!
	stLock.SnapIndex = 1
	stLock.RebuildSnapCandidates(stLock.Display, multiWins, nil, core.LogicalPoint{X: 1002, Y: 502})
	if stLock.SnapIndex != 1 {
		t.Fatalf("expected scroll-cycled SnapIndex=1 preserved within same hierarchy, got %d", stLock.SnapIndex)
	}
	// Hover an AX button inside 系统设置 -> must switch immediately to friendly Chinese label "按钮"!
	axElems := []core.UIElementInfo{
		{Role: "AXButton", Title: "保存", Bounds: core.LogicalRect{X: 980, Y: 480, W: 80, H: 32}, Depth: 2},
	}
	stLock.RebuildSnapCandidates(stLock.Display, multiWins, axElems, core.LogicalPoint{X: 1002, Y: 502})
	if cand, ok := stLock.ActiveSnap(); !ok || !strings.Contains(cand.Label, "按钮 · 保存") || stLock.SnapIndex != 0 {
		t.Fatalf("expected instant snap to AXButton 按钮 · 保存, got %+v idx=%d", cand, stLock.SnapIndex)
	}
}

func TestNoWebViewOrCGOInUI(t *testing.T) {
	forbidden := []string{
		"WK" + "WebView",
		"New" + "WebView",
		"import " + `"C"`,
		"WindowOptions{" + "URL:",
	}
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".go") {
			continue
		}
		data, err := os.ReadFile(filepath.Clean(ent.Name()))
		if err != nil {
			t.Fatalf("ReadFile %s: %v", ent.Name(), err)
		}
		src := string(data)
		for _, bad := range forbidden {
			if strings.Contains(src, bad) {
				t.Fatalf("file %s contains forbidden pattern %q", ent.Name(), bad)
			}
		}
	}
}
