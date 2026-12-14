package ui

import (
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"slices"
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

// assertCleanGraph fails the test if the view read a signal outside a binding,
// wrote one while it was made, or made a Watch or an Effect that reads no
// signal and so never runs again: each is a view that would not follow its state.
func assertCleanGraph(t *testing.T, tester *ui.Tester) {
	t.Helper()
	if u := tester.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if w := tester.OwnedWrites(); len(w) > 0 {
		t.Errorf("signals written while the view was made: %v", w)
	}
	if s := tester.StaticEffects(); len(s) > 0 {
		t.Errorf("Watch or Effect reading no signal: %v", s)
	}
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
	img1 := ui.Render(func() {
		c := ui.Current()
		c.SetTheme(PinGoDarkTheme())
		OverlayView(stStage1)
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

	imgCenter := ui.Render(func() {
		c := ui.Current()
		c.SetTheme(PinGoDarkTheme())
		OverlayView(stCenter)
	}, 960, 600, 1)
	assertNonEmptyRGBA(t, "OverlayCenter", imgCenter)

	// 3. Magnifier HUD near bottom-right corner (tests edge auto-flip).
	stCenter.Cursor = core.LogicalPoint{X: 952, Y: 592}
	stCenter.RefreshMagnifier()
	imgEdge := ui.Render(func() {
		c := ui.Current()
		c.SetTheme(PinGoDarkTheme())
		OverlayView(stCenter)
	}, 960, 600, 1)
	assertNonEmptyRGBA(t, "OverlayEdgeFlip", imgEdge)

	// 4. Inline IME text editor + OCR result overlay inside OverlayView.
	stCenter.EditingText = true
	stCenter.TextDraft.Set("中文IME测试")
	stCenter.TextAnchor = core.LogicalPoint{X: 40, Y: 40}
	stCenter.OCRResult = &core.OCRResult{FullText: "识别测试文本"}
	stCenter.OCRSelected.Set("识别测试文本")
	imgTextAndOCR := ui.Render(func() {
		c := ui.Current()
		c.SetTheme(PinGoDarkTheme())
		OverlayView(stCenter)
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

	tester := ui.NewTester(func() {
		c := ui.Current()
		c.SetTheme(PinGoDarkTheme())
		OverlayView(st)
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
	assertCleanGraph(t, tester)
	st.ClearSessionData()
}

func TestOverlayEscapeCancelsCapture(t *testing.T) {
	for _, phase := range []string{"before selection", "Ctrl still held", "dragging", "style", "text", "OCR loading", "OCR result"} {
		t.Run(phase, func(t *testing.T) {
			var cancels int
			ctrl := NewOverlayController(nil, OverlayActions{})
			ctrl.SetActions(OverlayActions{OnCancel: func() {
				cancels++
				ctrl.Dismiss()
			}})
			ctrl.BeginSession(core.DisplayInfo{Bounds: core.LogicalRect{W: 900, H: 600}, Scale: 1}, nil, nil)
			st := ctrl.State()
			tester := ui.NewTester(func() { OverlayView(st) }, 900, 600)
			tester.Frame()
			var mods ui.Modifiers
			switch phase {
			case "before selection":
			case "Ctrl still held":
				mods = ui.Ctrl
			case "dragging":
				tester.Press(ui.Point{X: 100, Y: 100}, 0)
				tester.MoveTo(ui.Point{X: 360, Y: 300})
				if st.DragMode != "select" {
					t.Fatal("selection drag did not start")
				}
			default:
				st.HasSelection = true
				st.Selection = core.LogicalRect{X: 50, Y: 50, W: 400, H: 300}
				st.ShowStylePopover = phase == "style"
				st.EditingText = phase == "text"
				st.OCRLoading = phase == "OCR loading"
				if phase == "OCR result" {
					st.OCRResult = &core.OCRResult{FullText: "result"}
				}
				st.Touch()
				tester.Frame()
				if st.EditingText {
					tester.Type("draft")
					if st.TextDraft.Peek() != "draft" {
						t.Fatal("text editor did not receive keyboard focus")
					}
				}
				if st.OCRResult != nil {
					tester.ClickAt(ui.Point{X: 650, Y: 150})
				}
			}
			tester.Key(mods, ui.KeyEscape)
			if cancels != 1 || ctrl.IsActive() || st.HasSelection || st.DragMode != "" || st.EditingText ||
				st.TextDraft.Peek() != "" || st.OCRLoading || st.OCRResult != nil || st.ShowStylePopover {
				t.Fatalf("one Escape should cancel and clear the session, got %d cancellations", cancels)
			}
			assertCleanGraph(t, tester)
		})
	}
}

func TestOverlayOCRWarmupStatus(t *testing.T) {
	preparing := ui.NewSignal(true)
	st := NewOverlayState(core.DisplayInfo{}, nil, OverlayActions{PreparingOCR: preparing})
	st.OCRLoading = true
	tester := ui.NewTester(func() { OverlayView(st) }, 900, 600)
	tester.Frame()
	if _, ok := tester.Find("正在准备识别模型 · Esc 取消"); !ok {
		t.Fatal("missing model preparation status")
	}
	preparing.Set(false)
	tester.Frame()
	if _, ok := tester.Find("正在离线识别文字..."); !ok {
		t.Fatal("overlay did not switch to recognition status")
	}
	assertCleanGraph(t, tester)
}

func TestQuickOCRDiscardsCanceledResult(t *testing.T) {
	st := NewOverlayState(core.DisplayInfo{}, nil, OverlayActions{})
	var copied string
	st.Actions.OnQuickOCRText = func(text string) { copied = text }
	start := func() {
		st.Intent = IntentQuickOCR
		st.HasSelection = true
		st.Selection = core.LogicalRect{W: 200, H: 100}
	}
	start()
	st.Actions.OnOCR = func(ctx context.Context, _ core.LogicalRect, _ []core.AnnotationItem) (*core.OCRResult, error) {
		// Escape and reopen while the previous recognition is still running.
		st.ClearSessionData()
		if ctx.Err() != context.Canceled {
			t.Fatal("dismissal did not cancel the OCR worker")
		}
		start()
		return &core.OCRResult{FullText: "old"}, nil
	}
	triggerOverlayOCR(st)
	if copied != "" || st.OCRResult != nil {
		t.Fatal("canceled OCR affected the new capture")
	}
	st.Actions.OnOCR = func(context.Context, core.LogicalRect, []core.AnnotationItem) (*core.OCRResult, error) {
		return &core.OCRResult{FullText: "new"}, nil
	}
	triggerOverlayOCR(st)
	if copied != "new" {
		t.Fatal("current quick OCR result was not copied")
	}
}

func TestOverlayDragMagnifier(t *testing.T) {
	st := NewOverlayState(core.DisplayInfo{Bounds: core.LogicalRect{W: 900, H: 600}, Scale: 1}, nil, OverlayActions{
		OnSampleMagnifier: func(pt core.LogicalPoint) *MagnifierSample {
			return &MagnifierSample{Center: pt}
		},
	})
	tester := ui.NewTester(func() { OverlayView(st) }, 900, 600)
	tester.Frame()
	drag := func(from, to ui.Point, mode string) {
		t.Helper()
		tester.Press(from, 0)
		tester.MoveTo(to)
		tester.Frame()
		want := core.LogicalPoint{X: float64(to.X), Y: float64(to.Y)}
		if st.DragMode != mode || st.Cursor != want || st.Magnifier == nil || st.Magnifier.Center != want {
			t.Fatalf("expected %s at %v, got mode=%q cursor=%v sample=%+v", mode, want, st.DragMode, st.Cursor, st.Magnifier)
		}
		tester.Release(to)
		tester.Frame()
	}
	drag(ui.Point{X: 120, Y: 150}, ui.Point{X: 500, Y: 400}, "select")
	drag(ui.Point{X: 500, Y: 275}, ui.Point{X: 550, Y: 275}, "resize_sel")
	assertCleanGraph(t, tester)
}

func TestOverlayRepositionTextDraft(t *testing.T) {
	st := NewOverlayState(core.DisplayInfo{Bounds: core.LogicalRect{W: 1200, H: 800}, Scale: 1}, nil, OverlayActions{})
	st.HasSelection = true
	st.Selection = core.LogicalRect{X: 50, Y: 50, W: 900, H: 600}
	st.Doc.SetActiveTool(core.ToolText)
	tester := ui.NewTester(func() { OverlayView(st) }, 1200, 800)
	tester.Frame()
	tester.ClickAt(ui.Point{X: 120, Y: 150})
	tester.Frame()
	tester.Type("hello")
	tester.ClickAt(ui.Point{X: 500, Y: 400})
	tester.Frame()
	if r, ok := tester.Find("确定"); !ok || r.X < 500 || r.Y < 400 {
		t.Fatalf("editor did not follow the new anchor: %+v", r)
	}
	style := st.Doc.Style()
	style.FontSize = 32
	st.Doc.SetStyle(style)
	st.Touch()
	tester.Frame()
	tester.Type("!")
	tester.Key(0, ui.KeyEnter)
	tester.Frame()
	items := st.Doc.Items()
	if st.EditingText || len(items) != 1 || items[0].Text != "hello!" || items[0].Style != style ||
		items[0].Bounds.X != 450 || items[0].Bounds.Y != 350 {
		t.Fatalf("expected one draft committed at the new anchor, got %+v", items)
	}
	assertCleanGraph(t, tester)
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

		img := ui.Render(func() {
			c := ui.Current()
			c.SetTheme(PinGoDarkTheme())
			ToolbarView(st, st.Actions)
		}, 1200, 800, 1)
		assertNonEmptyRGBA(t, "Toolbar_"+tc.name, img)
	}
}

func TestPinEscapeStopsPendingOCR(t *testing.T) {
	st := NewPinItemState(core.PinSpec{ID: "esc", Image: image.NewNRGBA(image.Rect(0, 0, 180, 100))})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	st.cancelOCR, st.OCRLoading = cancel, true
	actions := PinActions{PreparingOCR: ui.NewSignal(true)}
	tester := ui.NewTester(func() { PinView(st, actions, func() { t.Fatal("Escape closed the pin") }) }, 180, 100)
	tester.Frame()
	if _, ok := tester.Find("正在准备识别模型"); !ok {
		t.Fatal("missing pin warmup status")
	}
	tester.Key(0, ui.KeyEscape)
	if ctx.Err() != context.Canceled || st.OCRLoading || st.Spec.Image == nil {
		t.Fatal("Escape must cancel the worker and leave the pin open")
	}
	assertCleanGraph(t, tester)
}

func TestClosePinCancelsOCR(t *testing.T) {
	st := NewPinItemState(core.PinSpec{ID: "cancel", Image: image.NewNRGBA(image.Rect(0, 0, 180, 100))})
	var called bool
	actions := PinActions{OnOCR: func(ctx context.Context, _ core.PinSpec) (*core.OCRResult, error) {
		called = true
		st.Release()
		if ctx.Err() != context.Canceled {
			t.Fatal("closing the pin did not stop OCR")
		}
		return &core.OCRResult{FullText: "late result"}, nil
	}}
	tester := ui.NewTester(func() { PinView(st, actions, nil) }, 180, 100)
	tester.Frame()
	tester.Key(PrimaryMod(), ui.KeyO)
	if !called || st.OCRLoading || st.OCRActive || st.OCRResult != nil || st.Spec.Image != nil {
		t.Fatal("OCR outlived its pin")
	}
	assertCleanGraph(t, tester)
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
	r1 := ui.Render(func() {
		c := ui.Current()
		c.SetTheme(PinGoDarkTheme())
		PinView(stImg, PinActions{}, nil)
	}, 240, 160, 1)
	assertNonEmptyRGBA(t, "PinImage", r1)

	// 2. In-Pin OCR selection highlight overlay (on-demand via Cmd+O)
	ocrCalled := 0
	var copiedOCR string
	actions := PinActions{
		OnOCR: func(_ context.Context, spec core.PinSpec) (*core.OCRResult, error) {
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
	tester := ui.NewTester(func() {
		c := ui.Current()
		c.SetTheme(PinGoDarkTheme())
		PinView(stImg, actions, nil)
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
	tester.Wheel(ui.Point{X: 120, Y: 80}, 0, -300, false, 0)
	if stImg.Spec.Scale < 0.10 || stImg.Spec.Scale > 5.00 {
		t.Fatalf("pin scale out of bounds: %v", stImg.Spec.Scale)
	}
	tester.HoldModifiers(ui.Alt)
	tester.Wheel(ui.Point{X: 120, Y: 80}, 0, 50, false, 0)
	tester.HoldModifiers(0)
	if stImg.Spec.Opacity < 0.10 || stImg.Spec.Opacity > 1.00 {
		t.Fatalf("pin opacity out of bounds: %v", stImg.Spec.Opacity)
	}
	assertCleanGraph(t, tester)

	// 3. Collapsed pin thumbnail
	stImg.Spec.Collapsed = true
	rCollapsed := ui.Render(func() {
		c := ui.Current()
		c.SetTheme(PinGoDarkTheme())
		PinView(stImg, actions, nil)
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
	rText := ui.Render(func() {
		c := ui.Current()
		c.SetTheme(PinGoDarkTheme())
		PinView(stText, PinActions{}, nil)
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
	rColor := ui.Render(func() {
		c := ui.Current()
		c.SetTheme(PinGoDarkTheme())
		PinView(stColor, PinActions{}, nil)
	}, 210, 130, 1)
	assertNonEmptyRGBA(t, "PinColor", rColor)
}

func TestRenderScrollHUDHistoryPrefsAndToast(t *testing.T) {
	// 1. ScrollHUDView
	scrollPrev := makeCheckerNRGBA(180, 260, color.NRGBA{R: 35, G: 50, B: 75, A: 255}, color.NRGBA{R: 90, G: 130, B: 190, A: 255})
	scrollState := NewScrollHUDState(ScrollActions{})
	scrollState.Viewport = core.LogicalRect{X: 100, Y: 100, W: 500, H: 400}
	scrollState.Preview.Set(ui.NewBitmap(scrollPrev))
	scrollState.StitchedWidth.Set(1000)
	scrollState.StitchedHeight.Set(3420)
	scrollState.FrameCount.Set(12)
	scrollState.Warning.Set("滚动略快，请放慢速度")
	imgScroll := ui.Render(func() {
		c := ui.Current()
		c.SetTheme(PinGoDarkTheme())
		ScrollHUDView(scrollState)
	}, 216, 380, 1)
	assertNonEmptyRGBA(t, "ScrollHUDView", imgScroll)
	scrollState.Release()
	if scrollState.Preview.Peek() != nil {
		t.Fatal("ScrollHUDState.Release should clear the preview")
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
	imgHist := ui.Render(func() {
		c := ui.Current()
		c.SetTheme(PinGoDarkTheme())
		HistoryView(histState, nil)
	}, 780, 540, 1)
	assertNonEmptyRGBA(t, "HistoryView", imgHist)

	histState.ReleaseThumbnails()
	if len(histState.Thumbnails) != 0 || len(histState.Items.Peek()) != 0 {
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
	imgPrefs := ui.Render(func() {
		c := ui.Current()
		c.SetTheme(PinGoDarkTheme())
		PrefsView(prefsState, nil)
	}, 660, 640, 1)
	assertNonEmptyRGBA(t, "PrefsView", imgPrefs)

	// 4. ToastOverlayView
	toastState := NewToastState()
	toastState.Title.Set("已识别并复制 42 字")
	toastState.Detail.Set("PinGo 离线 OCR 完成 (84ms)")
	toastState.Kind.Set("success")
	imgToast := ui.Render(func() {
		c := ui.Current()
		c.SetTheme(PinGoDarkTheme())
		ToastOverlayView(toastState)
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
		OnOCR: func(_ context.Context, rect core.LogicalRect, _ []core.AnnotationItem) (*core.OCRResult, error) {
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

	testerOCR := ui.NewTester(func() {
		c := ui.Current()
		c.SetTheme(PinGoDarkTheme())
		OverlayView(stOCR)
	}, 900, 600)
	testerOCR.Frame()

	testerOCR.Press(ui.Point{X: 100, Y: 100}, 0)
	testerOCR.MoveTo(ui.Point{X: 340, Y: 260})
	testerOCR.Release(ui.Point{X: 340, Y: 260})
	if !ocrTriggered || stOCR.OCRResult == nil {
		t.Fatalf("expected IntentQuickOCR to auto-trigger OnOCR on selection release")
	}
	if stOCR.OCRSelected.Peek() != "Line one Line two" {
		t.Fatalf("expected initial smart-merge text, got %q", stOCR.OCRSelected)
	}

	// Click "智能分段" toggle button to switch to LayoutPreserveLines and update OCRSelected.
	if err := testerOCR.Click("智能分段"); err != nil {
		t.Fatalf("Click 智能分段 failed: %v", err)
	}
	if stOCR.OCRLayoutMode != core.LayoutPreserveLines {
		t.Fatalf("expected OCRLayoutMode=LayoutPreserveLines, got %v", stOCR.OCRLayoutMode)
	}
	if stOCR.OCRSelected.Peek() != "Line one\nLine two" {
		t.Fatalf("expected OCRSelected to update on toggle, got %q", stOCR.OCRSelected)
	}
	// Click again ("保留换行") to switch back to LayoutSmartMerge.
	if err := testerOCR.Click("保留换行"); err != nil {
		t.Fatalf("Click 保留换行 failed: %v", err)
	}
	if stOCR.OCRSelected.Peek() != "Line one Line two" {
		t.Fatalf("expected OCRSelected to switch back to smart merge, got %q", stOCR.OCRSelected)
	}
	assertCleanGraph(t, testerOCR)

	// 2. IntentScroll auto-triggers OnStartScroll on drag release.
	var scrollRect core.LogicalRect
	stScroll := NewOverlayState(display, nil, OverlayActions{
		OnStartScroll: func(rect core.LogicalRect) {
			scrollRect = rect
		},
	})
	stScroll.Intent = IntentScroll
	testerScroll := ui.NewTester(func() {
		c := ui.Current()
		c.SetTheme(PinGoDarkTheme())
		OverlayView(stScroll)
	}, 900, 600)
	testerScroll.Frame()

	testerScroll.Press(ui.Point{X: 80, Y: 90}, 0)
	testerScroll.MoveTo(ui.Point{X: 380, Y: 390})
	testerScroll.Release(ui.Point{X: 380, Y: 390})
	if scrollRect.W != 300 || scrollRect.H != 300 {
		t.Fatalf("expected IntentScroll to trigger OnStartScroll with 300x300, got %+v", scrollRect)
	}
	assertCleanGraph(t, testerScroll)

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
	if sc.State().FrameCount.Peek() != 3 {
		t.Fatalf("expected FrameCount=3, got %d", sc.State().FrameCount.Peek())
	}
	sc.Close()

	hc := NewHistoryWindowController(HistoryActions{
		List: func() ([]core.HistoryEntry, error) {
			return []core.HistoryEntry{{ID: "h1", Width: 100, Height: 100}}, nil
		},
	})
	hc.Open()
	if len(hc.State().Items.Peek()) != 1 {
		t.Fatalf("expected 1 history entry on Open")
	}
	hc.Close()
	if len(hc.State().Items.Peek()) != 0 {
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
		OnOCR: func(context.Context, core.LogicalRect, []core.AnnotationItem) (*core.OCRResult, error) {
			ocrCount++
			return &core.OCRResult{FullText: "ok"}, nil
		},
		OnStartScroll: func(core.LogicalRect) { scrollCount++ },
		OnCancel:      func() { cancelCount++ },
	})
	st.BackdropImg = makeCheckerNRGBA(2400, 1600, color.NRGBA{R: 30, G: 90, B: 180, A: 255}, color.NRGBA{R: 200, G: 210, B: 230, A: 255})
	st.Backdrop = ui.NewBitmap(st.BackdropImg)

	tester := ui.NewTester(func() {
		c := ui.Current()
		c.SetTheme(PinGoDarkTheme())
		OverlayView(st)
	}, 1200, 800)
	tester.Frame()

	// Drag across screen (including near top menu-bar y=0..24) to create a selection.
	tester.Press(ui.Point{X: 120, Y: 10}, 0)
	tester.MoveTo(ui.Point{X: 680, Y: 360})
	tester.Release(ui.Point{X: 680, Y: 360})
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
		{"长图", func() int { return scrollCount }},
		{"贴图", func() int { return pinnedCount }},
		{"保存", func() int { return savedCount }},
		{"复制", func() int { return copiedCount }},
		{"✕", func() int { return cancelCount }},
		{"OCR", func() int { return ocrCount }},
	} {
		if err := tester.Click(tc.label); err != nil {
			t.Fatalf("Click(%q) failed: %v", tc.label, err)
		}
		if tc.check() != 1 {
			t.Fatalf("expected %q callback count=1, got %d", tc.label, tc.check())
		}
	}
	assertCleanGraph(t, tester)

	// Verify rendered overlay frame is transparent-safe in Stage 1 (no backdrop yet) and does not paint opaque black.
	stStage1 := NewOverlayState(display, nil, OverlayActions{})
	stStage1.HasCursor = true
	stStage1.Cursor = core.LogicalPoint{X: 300, Y: 300}
	imgStage1 := ui.Render(func() {
		c := ui.Current()
		c.SetTheme(PinGoDarkTheme())
		OverlayView(stStage1)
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
		OnOCR: func(context.Context, core.LogicalRect, []core.AnnotationItem) (*core.OCRResult, error) {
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

	tester := ui.NewTester(func() {
		c := ui.Current()
		c.SetTheme(PinGoDarkTheme())
		OverlayView(st)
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
	imgSnap := ui.Render(func() {
		c := ui.Current()
		c.SetTheme(PinGoDarkTheme())
		OverlayView(st)
	}, 1200, 800, 1)
	snappedPx := imgSnap.RGBAAt(250, 200)
	dimmedPx := imgSnap.RGBAAt(20, 200)
	if int(snappedPx.R)+int(snappedPx.G)+int(snappedPx.B) <= int(dimmedPx.R)+int(dimmedPx.G)+int(dimmedPx.B) {
		t.Fatalf("expected snapped window center %v brighter than dimmed outer mask %v", snappedPx, dimmedPx)
	}

	// 2. Select region and verify Control+2 triggers OnPin!
	st.Selection = core.LogicalRect{X: 100, Y: 80, W: 400, H: 300}
	st.HasSelection = true
	st.Touch()
	tester.Frame()
	tester.Key(pinModifier(), ui.Key2)
	if pinCount != 1 {
		t.Fatalf("expected pin shortcut to trigger OnPin once, got %d", pinCount)
	}

	// 3. The OCR panel's own close button keeps the selection.
	if err := tester.Click("OCR"); err != nil {
		t.Fatalf("Click OCR failed: %v", err)
	}
	tester.Frame()
	if st.OCRResult == nil || st.OCRPanelRect.Empty() {
		t.Fatalf("expected OCRResult and OCRPanelRect populated, res=%v rect=%+v", st.OCRResult, st.OCRPanelRect)
	}
	tester.ClickAt(ui.Point{X: float32(st.OCRPanelRect.Right()) - 24, Y: float32(st.OCRPanelRect.Y) + 24})
	if st.OCRResult != nil || !st.HasSelection {
		t.Fatalf("expected ✕ to close only the OCR panel, res=%v hasSel=%v", st.OCRResult, st.HasSelection)
	}
	assertCleanGraph(t, tester)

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

func TestPinWheelAndPinchZoom(t *testing.T) {
	pinImg := makeCheckerNRGBA(400, 300, color.NRGBA{R: 40, G: 110, B: 220, A: 255}, color.NRGBA{R: 240, G: 245, B: 255, A: 255})
	st := NewPinItemState(core.PinSpec{
		ID:          "pin-zoom",
		ContentType: core.PinImage,
		ScreenRect:  core.LogicalRect{X: 100, Y: 100, W: 200, H: 150},
		Image:       pinImg,
		Scale:       1.0,
		Opacity:     1.0,
	})
	defer st.Release()

	tester := ui.NewTester(func() {
		c := ui.Current()
		c.SetTheme(PinGoDarkTheme())
		PinView(st, PinActions{}, nil)
	}, 400, 300)
	tester.Frame()

	// 1. Two-finger pinch zoom-in anchored at (60, 45) local -> cursor screen point stays invariant.
	cursorX, cursorY := 60.0, 45.0
	anchorScreenX := st.Spec.ScreenRect.X + cursorX
	anchorScreenY := st.Spec.ScreenRect.Y + cursorY

	tester.Pinch(ui.Point{X: float32(cursorX), Y: float32(cursorY)}, 1.5)
	if math.Abs(st.Spec.Scale-1.5) > 0.01 {
		t.Fatalf("expected pinch 1.5x scale, got %.4f", st.Spec.Scale)
	}
	if !st.ShowBadge || st.BadgeText != "150%" {
		t.Fatalf("expected zoom badge 150%%, got show=%v text=%q", st.ShowBadge, st.BadgeText)
	}
	newRatio := st.Spec.Scale / 1.0
	gotAnchorX := st.Spec.ScreenRect.X + cursorX*newRatio
	gotAnchorY := st.Spec.ScreenRect.Y + cursorY*newRatio
	if math.Abs(gotAnchorX-anchorScreenX) > 0.5 || math.Abs(gotAnchorY-anchorScreenY) > 0.5 {
		t.Fatalf("pinch anchor drifted: want (%.2f, %.2f), got (%.2f, %.2f)", anchorScreenX, anchorScreenY, gotAnchorX, gotAnchorY)
	}

	// 2. Pinch zoom-out and lower/upper clamping (0.10..5.00).
	for i := 0; i < 12; i++ {
		tester.Pinch(ui.Point{X: 60, Y: 45}, 2.0)
	}
	if math.Abs(st.Spec.Scale-5.0) > 1e-3 {
		t.Fatalf("expected max scale clamp 5.00, got %.4f", st.Spec.Scale)
	}
	for i := 0; i < 20; i++ {
		tester.Pinch(ui.Point{X: 60, Y: 45}, 0.5)
	}
	if math.Abs(st.Spec.Scale-0.10) > 1e-3 {
		t.Fatalf("expected min scale clamp 0.10, got %.4f", st.Spec.Scale)
	}

	// 3. Keyboard shortcuts Cmd+= / Cmd+- / Cmd+0.
	tester.Key(ui.Cmd, ui.Key0)
	if math.Abs(st.Spec.Scale-1.0) > 1e-3 {
		t.Fatalf("expected Cmd+0 to reset scale to 1.0, got %.4f", st.Spec.Scale)
	}
	tester.Key(ui.Cmd, ui.KeyEqual)
	if st.Spec.Scale <= 1.05 {
		t.Fatalf("expected Cmd+= to zoom in above 1.0, got %.4f", st.Spec.Scale)
	}
	tester.Key(ui.Cmd, ui.KeyMinus)
	if math.Abs(st.Spec.Scale-1.0) > 0.02 {
		t.Fatalf("expected Cmd+- to zoom back near 1.0, got %.4f", st.Spec.Scale)
	}

	// 4. Stepless micro-scaling assertions (no fixed-gear snapping on pinch or wheel).
	tester.Key(ui.Cmd, ui.Key0)
	tester.Pinch(ui.Point{X: 60, Y: 45}, 1.017)
	if math.Abs(st.Spec.Scale-1.017) > 1e-4 {
		t.Fatalf("expected stepless micro-pinch 1.017, got %.6f", st.Spec.Scale)
	}
	tester.Key(ui.Cmd, ui.Key0)
	tester.Wheel(ui.Point{X: 60, Y: 45}, 0, -4, false, 0)
	wantMicroWheel := math.Exp(4 * 0.0012)
	if math.Abs(st.Spec.Scale-wantMicroWheel) > 1e-4 || st.Spec.Scale >= 1.015 {
		t.Fatalf("expected stepless micro-wheel ~%.6f (<1.015), got %.6f", wantMicroWheel, st.Spec.Scale)
	}
	tester.Wheel(ui.Point{X: 60, Y: 45}, 0, 4, false, 0)
	if math.Abs(st.Spec.Scale-1.0) > 1e-5 {
		t.Fatalf("expected symmetric opposite wheel delta to return to 1.0, got %.6f", st.Spec.Scale)
	}

	// 5. Wheel scroll zoom + collapsed ignores wheel/pinch.
	beforeWheel := st.Spec.Scale
	tester.Wheel(ui.Point{X: 60, Y: 45}, 0, -40, false, 0)
	if st.Spec.Scale <= beforeWheel {
		t.Fatalf("expected upward wheel scroll to zoom in from %.3f, got %.3f", beforeWheel, st.Spec.Scale)
	}
	st.Spec.Collapsed = true
	collapsedScale := st.Spec.Scale
	tester.Pinch(ui.Point{X: 28, Y: 28}, 1.5)
	tester.Wheel(ui.Point{X: 28, Y: 28}, 0, -40, false, 0)
	if math.Abs(st.Spec.Scale-collapsedScale) > 1e-4 {
		t.Fatalf("expected collapsed pin to ignore pinch/wheel zoom, changed %.3f -> %.3f", collapsedScale, st.Spec.Scale)
	}
}

// The pin's context menu is filled as it opens, and its items act on the pin.
func TestPinContextMenuViaTester(t *testing.T) {
	ocrCalls := 0
	var copiedText string
	closed := false
	st := NewPinItemState(core.PinSpec{
		ID:          "pin-menu",
		ContentType: core.PinText,
		ScreenRect:  core.LogicalRect{W: 260, H: 140},
		Text:        "menu",
		Scale:       1,
		Opacity:     1,
	})
	tester := ui.NewTester(func() {
		c := ui.Current()
		c.SetTheme(PinGoDarkTheme())
		PinView(st, PinActions{
			OnOCR: func(context.Context, core.PinSpec) (*core.OCRResult, error) {
				ocrCalls++
				return &core.OCRResult{FullText: "menu ocr"}, nil
			},
			OnCopyText: func(text string) { copiedText = text },
		}, func() { closed = true })
	}, 260, 140)
	tester.Frame()
	center := ui.Point{X: 130, Y: 70}

	tester.RightClickAt(center)
	menu := tester.Menu()
	if !slices.Contains(menu, "贴图内划词 OCR") {
		t.Fatalf("pin menu lacks the OCR item: %q", menu)
	}
	if err := tester.ChooseMenuItem("贴图内划词 OCR"); err != nil {
		t.Fatalf("choosing the OCR item: %v", err)
	}
	if ocrCalls != 1 || !st.OCRActive {
		t.Fatalf("expected the menu item to run the OCR once and select with it, calls=%d active=%v", ocrCalls, st.OCRActive)
	}

	// With a selection the menu offers to copy the text, which it writes.
	st.OCRSelectedText = "copied words"
	st.Touch()
	tester.Frame()
	tester.RightClickAt(center)
	if err := tester.ChooseMenuItem("复制选中文字"); err != nil {
		t.Fatalf("choosing the copy item: %v", err)
	}
	if copiedText != "copied words" || tester.Clipboard() != "copied words" {
		t.Fatalf("expected the menu item to copy the selection, action=%q clipboard=%q", copiedText, tester.Clipboard())
	}

	tester.RightClickAt(center)
	if err := tester.ChooseMenuItem("关闭贴图"); err != nil {
		t.Fatalf("choosing the close item: %v", err)
	}
	if !closed {
		t.Fatal("expected the close item to close the pin")
	}
	assertCleanGraph(t, tester)
}

func TestPrefsShortcutRecording(t *testing.T) {
	st := NewPrefsState(PrefsActions{})
	st.ActiveTab = prefsTabHotkeys
	tester := ui.NewTester(func() { PrefsView(st, nil) }, 740, 540)
	tester.Frame()
	initial := st.Config.Hotkeys.Capture
	start := func() {
		if err := tester.Click(formatKeycap(initial)); err != nil {
			t.Fatal(err)
		}
		if st.RecordingField != "capture" {
			t.Fatal("keycap did not start recording")
		}
	}
	start()
	tester.Key(0, ui.KeyEscape)
	if st.RecordingField != "" || st.Config.Hotkeys.Capture != initial {
		t.Fatal("escape did not cancel")
	}
	start()
	tester.Key(ui.Alt|ui.Shift, ui.KeyJ)
	if st.RecordingField != "" || st.Config.Hotkeys.Capture != platformText("Option+Shift+J", "Alt+Shift+J") {
		t.Fatalf("recorded %q", st.Config.Hotkeys.Capture)
	}
	assertCleanGraph(t, tester)
}

func TestPrefsWindowLightDarkAndUpdates(t *testing.T) {
	var savedCount int
	var lastSaved core.Config
	var lastAppearance core.AppearanceMode
	var checkCalls int

	st := NewPrefsState(PrefsActions{
		AppVersion: "1.1.0",
		LoadConfig: func() core.Config {
			return core.DefaultConfig()
		},
		SaveConfig: func(cfg core.Config) error {
			savedCount++
			lastSaved = cfg
			return nil
		},
		CheckPermissions: func() core.PermissionStatus {
			return core.PermissionStatus{ScreenRecording: true, Accessibility: false}
		},
		OnAppearanceChange: func(mode core.AppearanceMode) {
			lastAppearance = mode
		},
		CheckUpdates: func() (*core.UpdateInfo, error) {
			checkCalls++
			return &core.UpdateInfo{
				CurrentVersion: "1.1.0",
				LatestVersion:  "1.2.0",
				TagName:        "v1.2.0",
				ReleaseName:    "PinGo v1.2.0",
				Notes:          "- Improved screenshot pipeline\n- Faster OCR",
				HTMLURL:        "https://github.com/10166/pingo/releases/tag/v1.2.0",
				DownloadURL:    "https://github.com/10166/pingo/releases/download/v1.2.0/PinGo-v1.2.0-arm64.dmg",
				AssetName:      "PinGo-v1.2.0-arm64.dmg",
				PublishedAt:    time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC),
				HasUpdate:      true,
				CheckedAt:      time.Now(),
			}, nil
		},
	})

	tester := ui.NewTester(func() {
		PrefsView(st, nil)
	}, 740, 540)

	// The canvas is sampled below the groups, at the left of the pane: the reset
	// button at the pane's end moves with the fonts' line heights, as each
	// platform has its own, and covers the lower right.
	canvasX, canvasY := 400, 520

	// 1. Light mode default check (canvas pixel at right pane should be bright #f5f5f7).
	tester.SetDark(false)
	tester.Frame()
	lightImg := tester.Image()
	assertNonEmptyRGBA(t, "PrefsLight", lightImg)
	lightBg := lightImg.RGBAAt(canvasX, canvasY)

	// 2. Dark mode adaptive check (canvas pixel at right pane should be dark #1d1d20).
	tester.SetDark(true)
	tester.Frame()
	darkImg := tester.Image()
	assertNonEmptyRGBA(t, "PrefsDark", darkImg)
	darkBg := darkImg.RGBAAt(canvasX, canvasY)

	lightLum := int(lightBg.R) + int(lightBg.G) + int(lightBg.B)
	darkLum := int(darkBg.R) + int(darkBg.G) + int(darkBg.B)
	if lightLum <= darkLum+300 {
		t.Fatalf("expected light mode background %v much brighter than dark mode %v", lightBg, darkBg)
	}

	// 3. Switch appearance segment to "深色" -> updates config and fires OnAppearanceChange + SaveConfig.
	if err := tester.Click("深色"); err != nil {
		t.Fatalf("Click 深色 failed: %v", err)
	}
	if st.Config.Appearance != core.AppearanceDark || lastAppearance != core.AppearanceDark || lastSaved.Appearance != core.AppearanceDark || savedCount == 0 {
		t.Fatalf("expected appearance switch persisted: cfg=%q callback=%q saved=%q count=%d", st.Config.Appearance, lastAppearance, lastSaved.Appearance, savedCount)
	}

	// 4. Navigate across all tabs and trigger manual update check.
	for _, tab := range []struct {
		label string
		id    string
	}{
		{"快捷键", prefsTabHotkeys},
		{"导出", prefsTabExport},
		{platformText("权限", "OCR 语言"), prefsTabPermissions},
		{"更新与关于", prefsTabUpdates},
	} {
		if err := tester.Click(tab.label); err != nil {
			t.Fatalf("Click tab %q failed: %v", tab.label, err)
		}
		if st.ActiveTab != tab.id {
			t.Fatalf("expected ActiveTab=%q, got %q", tab.id, st.ActiveTab)
		}
		assertNonEmptyRGBA(t, "PrefsTab_"+tab.id, tester.Image())
	}

	if err := tester.Click("立即检查"); err != nil {
		t.Fatalf("Click 立即检查 failed: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		tester.Frame()
		if st.UpdateInfo != nil && st.UpdateInfo.HasUpdate && !st.CheckingUpdates {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if checkCalls != 1 || st.UpdateInfo == nil || !st.UpdateInfo.HasUpdate {
		t.Fatalf("expected CheckUpdates called once with update found, calls=%d info=%+v err=%q", checkCalls, st.UpdateInfo, st.UpdateError)
	}
	assertNonEmptyRGBA(t, "PrefsUpdatesWithRelease", tester.Image())
	assertCleanGraph(t, tester)
}

func TestExportPrefsVisualCheck(t *testing.T) {
	outDir := os.Getenv("PINGO_DUMP_PREFS_DIR")
	if outDir == "" {
		t.Skip("set PINGO_DUMP_PREFS_DIR to dump light/dark preferences screenshots")
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}

	st := NewPrefsState(PrefsActions{
		AppVersion: "1.1.0",
		LoadConfig: func() core.Config {
			cfg := core.DefaultConfig()
			cfg.Export.Format = core.FormatJPEG
			cfg.Update.LastCheckedAt = time.Date(2026, 12, 12, 18, 30, 0, 0, time.Local)
			return cfg
		},
		CheckPermissions: func() core.PermissionStatus {
			return core.PermissionStatus{ScreenRecording: true, Accessibility: false}
		},
	})
	st.UpdateInfo = &core.UpdateInfo{
		CurrentVersion: "1.1.0",
		LatestVersion:  "1.2.0",
		TagName:        "v1.2.0",
		Notes:          "• 偏好设置支持跟随系统浅色/深色外观\n• 贴图支持鼠标滚轮与触控板双指捏合缩放\n• 支持 GitHub Release 自动与手动更新检测",
		AssetName:      "PinGo-v1.2.0-arm64.dmg",
		PublishedAt:    time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC),
		HasUpdate:      true,
	}

	tester := ui.NewTester(func() {
		PrefsView(st, nil)
	}, 740, 540)

	dump := func(name string, dark bool, tab string) {
		st.SetTab(tab)
		tester.SetDark(dark)
		tester.Frame()
		f, err := os.Create(filepath.Join(outDir, name+".png"))
		if err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		defer f.Close()
		if err := png.Encode(f, tester.Image()); err != nil {
			t.Fatalf("encode %s: %v", name, err)
		}
	}

	dump("prefs_light_general", false, prefsTabGeneral)
	dump("prefs_light_hotkeys", false, prefsTabHotkeys)
	dump("prefs_light_export", false, prefsTabExport)
	dump("prefs_light_updates", false, prefsTabUpdates)
	dump("prefs_dark_general", true, prefsTabGeneral)
	dump("prefs_dark_updates", true, prefsTabUpdates)
}

func TestPrefsInstallUpdate(t *testing.T) {
	var installs, restarts int
	var manual string
	finish := make(chan struct{})
	st := NewPrefsState(PrefsActions{
		OpenURL: func(url string) error { manual = url; return nil },
		InstallUpdate: func(version string, progress func(int)) error {
			if version != "1.2.0" {
				t.Errorf("wrong update version %s", version)
			}
			installs++
			if installs == 1 {
				return errors.New("校验失败")
			}
			progress(55)
			<-finish
			progress(100)
			return nil
		},
		Restart: func() error {
			restarts++
			if restarts == 1 {
				return errors.New("请先完成截图")
			}
			return nil
		},
	})
	st.ActiveTab = prefsTabUpdates
	st.UpdateInfo = &core.UpdateInfo{HasUpdate: true, LatestVersion: "1.2.0", DownloadURL: "https://example.com/manual"}
	tester := ui.NewTester(func() { PrefsView(st, nil) }, 740, 540)
	tester.Frame()
	click := func(label string) {
		t.Helper()
		if err := tester.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	wait := func(ready func() bool) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for !ready() {
			if time.Now().After(deadline) {
				t.Fatal("update status did not change")
			}
			tester.Frame()
			time.Sleep(time.Millisecond)
		}
	}
	click("下载更新")
	if manual != st.UpdateInfo.DownloadURL || installs != 0 {
		t.Fatal("a release without an update package must use the manual download")
	}
	st.UpdateInfo.HasUpdatePackage = true
	st.Touch()
	tester.Frame()
	click("下载并安装")
	wait(func() bool { return !st.Installing })
	if st.InstallError != "校验失败" || st.UpdateReady || restarts != 0 {
		t.Fatal("failed install should be retryable without restarting")
	}
	click("下载并安装")
	wait(func() bool { return st.InstallPercent == 55 })
	if !st.Installing || st.UpdateReady {
		t.Fatal("download progress did not leave install pending")
	}
	close(finish)
	wait(func() bool { return st.UpdateReady })
	if restarts != 0 || installs != 2 {
		t.Fatal("update should wait for explicit restart")
	}
	click("重启完成更新")
	if !st.UpdateReady || st.InstallError != "请先完成截图" {
		t.Fatal("blocked restart should keep the staged update")
	}
	click("重启完成更新")
	if restarts != 2 || installs != 2 {
		t.Fatal("restart should not reinstall")
	}
	assertCleanGraph(t, tester)
}

func TestOversizedPinZoomAndDrag(t *testing.T) {
	// A 20x20 square in the middle of a very long image should still be
	// square when zoomed to 500%, with both axes extending off screen.
	img := image.NewNRGBA(image.Rect(0, 0, 180, 4000))
	for y := 1990; y < 2010; y++ {
		for x := 80; x < 100; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 255, A: 255})
		}
	}
	st := NewPinItemState(core.PinSpec{Image: img, ScreenRect: core.LogicalRect{X: 10, Y: -1850, W: 180, H: 4000}})
	defer st.Release()
	st.desktop = core.LogicalRect{X: -100, W: 400, H: 300}
	tester := ui.NewTester(func() { PinView(st, PinActions{}, nil) }, 400, 300)
	tester.Frame()
	for _, x := range []float32{90, 180, 200} {
		tester.Pinch(ui.Point{X: x, Y: 150}, 2)
		tester.Frame()
	}
	if got := st.Spec.ScreenRect; got != (core.LogicalRect{X: -350, Y: -9850, W: 900, H: 20000}) {
		t.Fatalf("pin moved off anchor: %+v", got)
	}
	checkSquare := func(cy int) {
		t.Helper()
		render := tester.Image()
		for _, pt := range []image.Point{{200, cy}, {151, cy}, {249, cy}, {200, cy - 49}, {200, cy + 49}, {145, cy}, {255, cy}, {200, cy - 55}, {200, cy + 55}} {
			inside := pt.In(image.Rect(150, cy-50, 250, cy+50))
			if red := render.RGBAAt(pt.X, pt.Y).R; (red > 128) != inside {
				t.Fatalf("wrong square at %v: red=%d, inside=%v", pt, red, inside)
			}
		}
	}
	checkSquare(150)
	tester.Drag(ui.Point{X: 200, Y: 150}, ui.Point{X: 200, Y: 190})
	tester.Frame()
	checkSquare(190)
	tester.Pinch(ui.Point{X: 200, Y: 190}, 0.5)
	if got := st.Spec.ScreenRect; got.Y+2000*st.Spec.Scale != 190 || got.X+90*st.Spec.Scale != 100 || st.Spec.Scale != 2.5 {
		t.Fatalf("zoom after pan lost anchor: %+v", got)
	}
}
