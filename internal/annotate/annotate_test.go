package annotate

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"
	"math/rand"
	"testing"

	"github.com/10166/pingo/internal/core"
	"golang.org/x/image/webp"
)

func makeSolidNRGBA(w, h int, c color.NRGBA) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, c)
		}
	}
	return img
}

func TestConstrainAspect(t *testing.T) {
	start := core.LogicalPoint{X: 100, Y: 100}

	// Shift=false preserves raw rect & endpoint.
	r, end := ConstrainAspect(core.ToolRect, start, core.LogicalPoint{X: 160, Y: 130}, false)
	if r != (core.LogicalRect{X: 100, Y: 100, W: 60, H: 30}) || end != (core.LogicalPoint{X: 160, Y: 130}) {
		t.Fatalf("unconstrained rect mismatch: got %+v, %+v", r, end)
	}

	// Shift=true on Rect/RoundRect/Ellipse locks 1:1 across negative drag quadrant.
	for _, tool := range []core.ToolType{core.ToolRect, core.ToolRoundRect, core.ToolEllipse} {
		r, end = ConstrainAspect(tool, start, core.LogicalPoint{X: 40, Y: 70}, true)
		if math.Abs(r.W-60) > 1e-6 || math.Abs(r.H-60) > 1e-6 || r.X != 40 || r.Y != 40 {
			t.Fatalf("tool %d expected 60x60 square at (40,40), got %+v (end=%+v)", tool, r, end)
		}
	}

	// Shift=true on Line/Arrow snaps to nearest 45 degrees.
	_, snapped := ConstrainAspect(core.ToolArrow, core.LogicalPoint{X: 0, Y: 0}, core.LogicalPoint{X: 100, Y: 10}, true)
	if math.Abs(snapped.Y) > 1e-6 || snapped.X <= 99 {
		t.Fatalf("expected horizontal 0-deg snap, got %+v", snapped)
	}
	_, snapped = ConstrainAspect(core.ToolLine, core.LogicalPoint{X: 0, Y: 0}, core.LogicalPoint{X: 90, Y: 100}, true)
	if math.Abs(snapped.X-snapped.Y) > 1e-6 {
		t.Fatalf("expected 45-deg snap where X==Y, got %+v", snapped)
	}
}

func TestDocumentUndoRedoAndDefensiveCopy(t *testing.T) {
	doc := NewDocument()
	if doc.CanUndo() || doc.CanRedo() || doc.Undo() || doc.Redo() {
		t.Fatal("empty document should not undo/redo")
	}

	pts := []core.LogicalPoint{{X: 10, Y: 10}, {X: 50, Y: 60}}
	id1 := doc.AddItem(core.AnnotationItem{
		Tool:   core.ToolArrow,
		Points: pts,
		Style:  core.AnnotationStyle{Color: core.ColorRGBA{R: 255, A: 255}, StrokeWidth: 4},
	})
	// Mutating caller slice must not affect document.
	pts[0].X = 999
	got, ok := doc.GetItem(id1)
	if !ok || got.Points[0].X != 10 {
		t.Fatalf("expected defensive copy on AddItem, got %+v", got)
	}

	// Returned Items slice must also be defensively copied.
	items := doc.Items()
	items[0].Points[1].Y = 888
	got2, _ := doc.GetItem(id1)
	if got2.Points[1].Y != 60 {
		t.Fatalf("expected defensive copy on Items(), got %+v", got2)
	}

	id2 := doc.AddItem(core.AnnotationItem{
		Tool:   core.ToolRect,
		Bounds: core.LogicalRect{X: 20, Y: 20, W: 80, H: 40},
		Style:  core.AnnotationStyle{Color: core.ColorRGBA{G: 255, A: 255}, StrokeWidth: 2},
	})

	if !doc.MoveItem(id2, 15, -5) {
		t.Fatal("MoveItem failed")
	}
	moved, _ := doc.GetItem(id2)
	if moved.Bounds.X != 35 || moved.Bounds.Y != 15 {
		t.Fatalf("unexpected moved bounds: %+v", moved.Bounds)
	}

	if !doc.ResizeItem(id2, core.LogicalRect{X: 35, Y: 15, W: 120, H: 90}, nil) {
		t.Fatal("ResizeItem failed")
	}
	newStyle := core.AnnotationStyle{Color: core.ColorRGBA{B: 255, A: 255}, StrokeWidth: 6}
	if !doc.UpdateStyle(id2, newStyle) {
		t.Fatal("UpdateStyle failed")
	}

	if !doc.DeleteItem(id1) {
		t.Fatal("DeleteItem failed")
	}
	if doc.Count() != 1 {
		t.Fatalf("expected 1 item after delete, got %d", doc.Count())
	}

	// Undo delete -> id1 restored at index 0.
	if !doc.Undo() || doc.Count() != 2 || doc.Items()[0].ID != id1 {
		t.Fatalf("undo delete failed: %+v", doc.Items())
	}
	// Undo style, resize, move -> bounds back to original.
	doc.Undo()
	doc.Undo()
	doc.Undo()
	restored, _ := doc.GetItem(id2)
	if restored.Bounds != (core.LogicalRect{X: 20, Y: 20, W: 80, H: 40}) {
		t.Fatalf("expected original bounds after undos, got %+v", restored.Bounds)
	}

	// Redo all the way back.
	for doc.CanRedo() {
		doc.Redo()
	}
	if doc.Count() != 1 || doc.Items()[0].Style.Color.B != 255 {
		t.Fatalf("redo failed: %+v", doc.Items())
	}

	// New edit clears redo stack.
	doc.Undo()
	if !doc.CanRedo() {
		t.Fatal("expected CanRedo true")
	}
	doc.AddItem(core.AnnotationItem{Tool: core.ToolStepNumber, Points: []core.LogicalPoint{{X: 10, Y: 10}}})
	if doc.CanRedo() {
		t.Fatal("expected CanRedo false after new command")
	}
}

func TestStepNumberAutoIncrementAndRenumber(t *testing.T) {
	doc := NewDocument()
	if doc.NextStepNum() != 1 {
		t.Fatalf("expected initial NextStepNum=1, got %d", doc.NextStepNum())
	}

	s1 := doc.AddItem(core.AnnotationItem{Tool: core.ToolStepNumber, Points: []core.LogicalPoint{{X: 30, Y: 30}}})
	s2 := doc.AddItem(core.AnnotationItem{Tool: core.ToolStepNumber, Points: []core.LogicalPoint{{X: 60, Y: 30}}})
	s3 := doc.AddItem(core.AnnotationItem{Tool: core.ToolStepNumber, Points: []core.LogicalPoint{{X: 90, Y: 30}}})

	it1, _ := doc.GetItem(s1)
	it2, _ := doc.GetItem(s2)
	it3, _ := doc.GetItem(s3)
	if it1.StepNum != 1 || it2.StepNum != 2 || it3.StepNum != 3 {
		t.Fatalf("unexpected step numbers: %d, %d, %d", it1.StepNum, it2.StepNum, it3.StepNum)
	}

	doc.DeleteItem(s2)
	if !doc.RenumberSteps() {
		t.Fatal("expected RenumberSteps to return true")
	}
	it3, _ = doc.GetItem(s3)
	if it3.StepNum != 2 || doc.NextStepNum() != 3 {
		t.Fatalf("expected step 3->2 and NextStepNum=3, got %d and %d", it3.StepNum, doc.NextStepNum())
	}

	// Undo renumber restores StepNum=3.
	if !doc.Undo() {
		t.Fatal("undo renumber failed")
	}
	it3, _ = doc.GetItem(s3)
	if it3.StepNum != 3 {
		t.Fatalf("expected StepNum=3 after undo renumber, got %d", it3.StepNum)
	}
}

func TestHitTestAllPrimitives(t *testing.T) {
	doc := NewDocument()

	rectID := doc.AddItem(core.AnnotationItem{
		Tool:   core.ToolRect,
		Bounds: core.LogicalRect{X: 10, Y: 10, W: 100, H: 80},
		Style:  core.AnnotationStyle{StrokeWidth: 2},
	})
	roundID := doc.AddItem(core.AnnotationItem{
		Tool:   core.ToolRoundRect,
		Bounds: core.LogicalRect{X: 150, Y: 10, W: 100, H: 80},
		Style:  core.AnnotationStyle{StrokeWidth: 2},
	})
	ellipseID := doc.AddItem(core.AnnotationItem{
		Tool:   core.ToolEllipse,
		Bounds: core.LogicalRect{X: 280, Y: 10, W: 100, H: 60},
		Style:  core.AnnotationStyle{StrokeWidth: 4},
	})
	lineID := doc.AddItem(core.AnnotationItem{
		Tool:   core.ToolLine,
		Points: []core.LogicalPoint{{X: 10, Y: 120}, {X: 110, Y: 120}},
		Style:  core.AnnotationStyle{StrokeWidth: 2},
	})
	arrowID := doc.AddItem(core.AnnotationItem{
		Tool:   core.ToolArrow,
		Points: []core.LogicalPoint{{X: 150, Y: 120}, {X: 250, Y: 120}},
		Style:  core.AnnotationStyle{StrokeWidth: 3},
	})
	brushID := doc.AddItem(core.AnnotationItem{
		Tool:   core.ToolBrush,
		Points: []core.LogicalPoint{{X: 10, Y: 170}, {X: 50, Y: 190}, {X: 90, Y: 170}},
		Style:  core.AnnotationStyle{StrokeWidth: 4},
	})
	highID := doc.AddItem(core.AnnotationItem{
		Tool:   core.ToolHighlighter,
		Points: []core.LogicalPoint{{X: 150, Y: 180}, {X: 250, Y: 180}},
		Style:  core.AnnotationStyle{StrokeWidth: 16},
	})
	textID := doc.AddItem(core.AnnotationItem{
		Tool:   core.ToolText,
		Bounds: core.LogicalRect{X: 10, Y: 220, W: 90, H: 28},
		Text:   "PinGo",
		Style:  core.AnnotationStyle{FontSize: 18},
	})
	mosaicID := doc.AddItem(core.AnnotationItem{
		Tool:   core.ToolMosaic,
		Bounds: core.LogicalRect{X: 150, Y: 220, W: 60, H: 40},
	})
	blurID := doc.AddItem(core.AnnotationItem{
		Tool:   core.ToolBlur,
		Bounds: core.LogicalRect{X: 240, Y: 220, W: 60, H: 40},
	})
	stepID := doc.AddItem(core.AnnotationItem{
		Tool:    core.ToolStepNumber,
		Points:  []core.LogicalPoint{{X: 350, Y: 240}},
		StepNum: 1,
	})

	cases := []struct {
		name string
		pt   core.LogicalPoint
		want uint64
		hit  bool
	}{
		{"rect edge", core.LogicalPoint{X: 10, Y: 50}, rectID, true},
		{"rect hollow center miss", core.LogicalPoint{X: 60, Y: 50}, 0, false},
		{"roundrect edge", core.LogicalPoint{X: 200, Y: 10}, roundID, true},
		{"ellipse edge", core.LogicalPoint{X: 330, Y: 10}, ellipseID, true},
		{"ellipse hollow center miss", core.LogicalPoint{X: 330, Y: 40}, 0, false},
		{"line mid", core.LogicalPoint{X: 60, Y: 122}, lineID, true},
		{"arrow head wing", core.LogicalPoint{X: 245, Y: 117}, arrowID, true},
		{"brush bend", core.LogicalPoint{X: 50, Y: 190}, brushID, true},
		{"highlighter wide stroke", core.LogicalPoint{X: 200, Y: 189}, highID, true},
		{"text box", core.LogicalPoint{X: 50, Y: 234}, textID, true},
		{"mosaic filled region", core.LogicalPoint{X: 180, Y: 240}, mosaicID, true},
		{"blur filled region", core.LogicalPoint{X: 270, Y: 240}, blurID, true},
		{"step badge", core.LogicalPoint{X: 354, Y: 244}, stepID, true},
		{"far miss", core.LogicalPoint{X: 500, Y: 500}, 0, false},
	}

	for _, tc := range cases {
		gotID, ok := doc.HitTest(tc.pt)
		if ok != tc.hit || (tc.hit && gotID != tc.want) {
			t.Errorf("%s: HitTest(%+v) = (%d, %v), want (%d, %v)", tc.name, tc.pt, gotID, ok, tc.want, tc.hit)
		}
	}

	// Z-order check: overlapping item added later wins.
	topID := doc.AddItem(core.AnnotationItem{
		Tool:   core.ToolMosaic,
		Bounds: core.LogicalRect{X: 160, Y: 225, W: 40, H: 30},
	})
	if gotID, ok := doc.HitTest(core.LogicalPoint{X: 180, Y: 240}); !ok || gotID != topID {
		t.Fatalf("expected topmost overlapping ID %d, got (%d, %v)", topID, gotID, ok)
	}
}

func TestMosaicAndGaussianBlurEffects(t *testing.T) {
	// Checkerboard image to verify mosaic averaging and Gaussian smoothing.
	img := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			if (x+y)%2 == 0 {
				img.SetNRGBA(x, y, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
			} else {
				img.SetNRGBA(x, y, color.NRGBA{R: 0, G: 0, B: 0, A: 255})
			}
		}
	}

	mosaicRect := image.Rect(8, 8, 24, 24)
	ApplyMosaic(img, mosaicRect, 8)
	// Outside rect must be untouched.
	if c := img.NRGBAAt(0, 0); c.R != 255 {
		t.Fatalf("expected untouched pixel outside mosaic rect, got %+v", c)
	}
	// Inside an 8x8 block, all pixels must be identical (average ~128).
	first := img.NRGBAAt(8, 8)
	if first.R < 120 || first.R > 135 {
		t.Fatalf("unexpected mosaic block average: %+v", first)
	}
	for y := 8; y < 16; y++ {
		for x := 8; x < 16; x++ {
			if img.NRGBAAt(x, y) != first {
				t.Fatalf("mosaic block not uniform at (%d,%d)", x, y)
			}
		}
	}

	blurRect := image.Rect(32, 32, 56, 56)
	ApplyGaussianBlur(img, blurRect, 3.0)
	if c := img.NRGBAAt(63, 63); c.R != 255 {
		t.Fatalf("expected untouched pixel outside blur rect, got %+v", c)
	}
	blurredCenter := img.NRGBAAt(44, 44)
	if blurredCenter.R < 110 || blurredCenter.R > 145 {
		t.Fatalf("expected blurred checkerboard near ~128, got %+v", blurredCenter)
	}

	// Out-of-bounds / empty rect safety (must not panic).
	ApplyMosaic(img, image.Rect(100, 100, 120, 120), 8)
	ApplyGaussianBlur(img, image.Rect(-20, -20, -5, -5), 4.0)
}

func TestCompositeAllToolsAndScale(t *testing.T) {
	base := makeSolidNRGBA(800, 600, color.NRGBA{R: 30, G: 40, B: 50, A: 255})
	// Put a bright pattern in mosaic/blur area so effects are observable.
	for y := 220; y < 270; y++ {
		for x := 220; x < 320; x++ {
			if (x/2+y/2)%2 == 0 {
				base.SetNRGBA(x, y, color.NRGBA{R: 250, G: 250, B: 250, A: 255})
			} else {
				base.SetNRGBA(x, y, color.NRGBA{R: 10, G: 10, B: 10, A: 255})
			}
		}
	}

	doc := NewDocument()
	doc.AddItem(core.AnnotationItem{Tool: core.ToolSelect})
	doc.AddItem(core.AnnotationItem{
		Tool:   core.ToolRect,
		Bounds: core.LogicalRect{X: 10, Y: 10, W: 80, H: 60},
		Style:  core.AnnotationStyle{Color: core.ColorRGBA{R: 255, A: 255}, StrokeWidth: 2},
	})
	doc.AddItem(core.AnnotationItem{
		Tool:   core.ToolRoundRect,
		Bounds: core.LogicalRect{X: 110, Y: 10, W: 80, H: 60},
		Style:  core.AnnotationStyle{Color: core.ColorRGBA{G: 255, A: 255}, StrokeWidth: 3},
	})
	doc.AddItem(core.AnnotationItem{
		Tool:   core.ToolEllipse,
		Bounds: core.LogicalRect{X: 210, Y: 10, W: 80, H: 60},
		Style:  core.AnnotationStyle{Color: core.ColorRGBA{B: 255, A: 255}, StrokeWidth: 2},
	})
	doc.AddItem(core.AnnotationItem{
		Tool:   core.ToolLine,
		Points: []core.LogicalPoint{{X: 10, Y: 100}, {X: 120, Y: 100}},
		Style:  core.AnnotationStyle{Color: core.ColorRGBA{R: 255, G: 255, A: 255}, StrokeWidth: 3},
	})
	doc.AddItem(core.AnnotationItem{
		Tool:   core.ToolArrow,
		Points: []core.LogicalPoint{{X: 140, Y: 100}, {X: 260, Y: 100}},
		Style:  core.AnnotationStyle{Color: core.ColorRGBA{R: 255, G: 128, A: 255}, StrokeWidth: 3},
	})
	doc.AddItem(core.AnnotationItem{
		Tool:   core.ToolBrush,
		Points: []core.LogicalPoint{{X: 10, Y: 140}, {X: 50, Y: 160}, {X: 100, Y: 140}},
		Style:  core.AnnotationStyle{Color: core.ColorRGBA{R: 200, G: 50, B: 200, A: 255}, StrokeWidth: 4},
	})
	doc.AddItem(core.AnnotationItem{
		Tool:   core.ToolHighlighter,
		Points: []core.LogicalPoint{{X: 140, Y: 150}, {X: 200, Y: 150}, {X: 260, Y: 150}},
		Style:  core.AnnotationStyle{Color: core.ColorRGBA{R: 255, G: 255, B: 0, A: 255}, StrokeWidth: 16, Opacity: 0.4},
	})
	doc.AddItem(core.AnnotationItem{
		Tool:   core.ToolText,
		Bounds: core.LogicalRect{X: 10, Y: 190, W: 140, H: 30},
		Text:   "Hello PinGo",
		Style:  core.AnnotationStyle{Color: core.ColorRGBA{R: 255, G: 255, B: 255, A: 255}, FontSize: 18},
	})
	doc.AddItem(core.AnnotationItem{
		Tool:   core.ToolMosaic,
		Bounds: core.LogicalRect{X: 110, Y: 110, W: 20, H: 20},
		Style:  core.AnnotationStyle{MosaicBlock: 8},
	})
	doc.AddItem(core.AnnotationItem{
		Tool:   core.ToolBlur,
		Bounds: core.LogicalRect{X: 110, Y: 115, W: 40, H: 20},
		Style:  core.AnnotationStyle{BlurRadius: 3},
	})
	doc.AddItem(core.AnnotationItem{
		Tool:   core.ToolStepNumber,
		Points: []core.LogicalPoint{{X: 350, Y: 50}},
		Style:  core.AnnotationStyle{Color: core.ColorRGBA{R: 255, G: 59, B: 48, A: 255}, FontSize: 16},
	})

	// Retina 2x export keeps 800x600 physical size and scales logical coords by 2.
	out2x := Composite(base, doc, 2.0, true)
	if out2x.Bounds() != image.Rect(0, 0, 800, 600) {
		t.Fatalf("unexpected 2x bounds: %v", out2x.Bounds())
	}
	// Base must NOT be mutated!
	if base.NRGBAAt(20, 20) != (color.NRGBA{R: 30, G: 40, B: 50, A: 255}) {
		t.Fatal("base image was mutated by Composite")
	}
	// Rect edge at logical (10, 10) -> physical (20, 20) must be red.
	if c := out2x.NRGBAAt(20, 20); c.R < 200 || c.G > 50 {
		t.Fatalf("expected red rect stroke at 2x (20,20), got %+v", c)
	}
	// Highlighter uniformity check: overlap vertex (200*2=400, 150*2=300) vs mid-segment (170*2=340, 300) must match!
	cSeg := out2x.NRGBAAt(340, 300)
	cVertex := out2x.NRGBAAt(400, 300)
	if cSeg != cVertex {
		t.Fatalf("highlighter double-blended at vertex: seg=%+v vertex=%+v", cSeg, cVertex)
	}
	// Step badge center at (350*2=700, 50*2=100) should have non-background pixels around it.
	hasBadge := false
	for x := 685; x <= 715; x++ {
		if c := out2x.NRGBAAt(x, 100); c.R > 200 && c.G < 100 {
			hasBadge = true
			break
		}
	}
	if !hasBadge {
		t.Fatal("expected step badge pixels near (700,100)")
	}

	// 1x logical downscale from 2x source produces 400x300 output.
	out1x := Composite(base, doc, 2.0, false)
	if out1x.Bounds() != image.Rect(0, 0, 400, 300) {
		t.Fatalf("unexpected 1x downscaled bounds: %v", out1x.Bounds())
	}
	if c := out1x.NRGBAAt(10, 10); c.R < 200 || c.G > 50 {
		t.Fatalf("expected red rect stroke at 1x (10,10), got %+v", c)
	}
}

func assertImagesEqual(t *testing.T, want *image.NRGBA, got image.Image) {
	t.Helper()
	wb := want.Bounds()
	gb := got.Bounds()
	if wb.Dx() != gb.Dx() || wb.Dy() != gb.Dy() {
		t.Fatalf("size mismatch: want %dx%d, got %dx%d", wb.Dx(), wb.Dy(), gb.Dx(), gb.Dy())
	}
	for y := 0; y < wb.Dy(); y++ {
		for x := 0; x < wb.Dx(); x++ {
			wc := want.NRGBAAt(wb.Min.X+x, wb.Min.Y+y)
			gc := color.NRGBAModel.Convert(got.At(gb.Min.X+x, gb.Min.Y+y)).(color.NRGBA)
			if wc != gc {
				t.Fatalf("pixel mismatch at (%d,%d): want %+v, got %+v", x, y, wc, gc)
			}
		}
	}
}

func TestEncodePNGJPEGAndWebPRoundTrip(t *testing.T) {
	// Create image with alpha transparency, solid blocks, gradients, and odd dimensions.
	img := image.NewNRGBA(image.Rect(0, 0, 127, 65))
	for y := 0; y < 65; y++ {
		for x := 0; x < 127; x++ {
			switch {
			case x < 40 && y < 30:
				img.SetNRGBA(x, y, color.NRGBA{R: 240, G: 80, B: 40, A: 255})
			case x >= 40 && x < 90 && y < 30:
				// Semi-transparent region!
				img.SetNRGBA(x, y, color.NRGBA{R: 20, G: 180, B: 220, A: uint8((x * 3) % 256)})
			default:
				img.SetNRGBA(x, y, color.NRGBA{
					R: uint8((x * 2) % 256),
					G: uint8((y * 4) % 256),
					B: uint8((x + y) % 256),
					A: 255,
				})
			}
		}
	}

	// PNG round-trip (exact including alpha).
	pngBytes, err := Encode(img, core.FormatPNG, 0)
	if err != nil {
		t.Fatalf("Encode PNG error: %v", err)
	}
	decPNG, err := png.Decode(bytes.NewReader(pngBytes))
	if err != nil {
		t.Fatalf("png.Decode error: %v", err)
	}
	assertImagesEqual(t, img, decPNG)

	// JPEG round-trip.
	jpgBytes, err := Encode(img, core.FormatJPEG, 92)
	if err != nil {
		t.Fatalf("Encode JPEG error: %v", err)
	}
	decJPG, err := jpeg.Decode(bytes.NewReader(jpgBytes))
	if err != nil {
		t.Fatalf("jpeg.Decode error: %v", err)
	}
	if decJPG.Bounds().Dx() != 127 || decJPG.Bounds().Dy() != 65 {
		t.Fatalf("JPEG bounds mismatch: %v", decJPG.Bounds())
	}

	// WebP lossless round-trip (DecodeConfig + pixel-exact Decode including Alpha!).
	webpBytes, err := Encode(img, core.FormatWebP, 0)
	if err != nil {
		t.Fatalf("Encode WebP error: %v", err)
	}
	cfg, err := webp.DecodeConfig(bytes.NewReader(webpBytes))
	if err != nil {
		t.Fatalf("webp.DecodeConfig error: %v", err)
	}
	if cfg.Width != 127 || cfg.Height != 65 {
		t.Fatalf("webp config dimensions mismatch: %dx%d", cfg.Width, cfg.Height)
	}
	decWebP, err := webp.Decode(bytes.NewReader(webpBytes))
	if err != nil {
		t.Fatalf("webp.Decode error: %v", err)
	}
	assertImagesEqual(t, img, decWebP)
}

func TestEncodeWebPEdgeCases(t *testing.T) {
	// 1x1 transparent pixel.
	p1 := makeSolidNRGBA(1, 1, color.NRGBA{R: 12, G: 34, B: 56, A: 78})
	b1, err := Encode(p1, core.FormatWebP, 0)
	if err != nil {
		t.Fatalf("1x1 webp encode: %v", err)
	}
	d1, err := webp.Decode(bytes.NewReader(b1))
	if err != nil {
		t.Fatalf("1x1 webp decode: %v", err)
	}
	assertImagesEqual(t, p1, d1)

	// 1x10 solid opaque (tests 1-symbol trees & odd RIFF padding).
	p2 := makeSolidNRGBA(1, 10, color.NRGBA{R: 200, G: 200, B: 200, A: 255})
	b2, err := Encode(p2, core.FormatWebP, 0)
	if err != nil {
		t.Fatalf("1x10 webp encode: %v", err)
	}
	d2, err := webp.Decode(bytes.NewReader(b2))
	if err != nil {
		t.Fatalf("1x10 webp decode: %v", err)
	}
	assertImagesEqual(t, p2, d2)

	// 16x16 all transparent black (tests zero-pixel cache interaction).
	pZero := makeSolidNRGBA(16, 16, color.NRGBA{})
	bZero, err := Encode(pZero, core.FormatWebP, 0)
	if err != nil {
		t.Fatalf("transparent zero webp encode: %v", err)
	}
	dZero, err := webp.Decode(bytes.NewReader(bZero))
	if err != nil {
		t.Fatalf("transparent zero webp decode: %v", err)
	}
	assertImagesEqual(t, pZero, dZero)

	// High-entropy random noise (stresses canonical Huffman length limiting <= 15 bits).
	rng := rand.New(rand.NewSource(42))
	noise := image.NewNRGBA(image.Rect(0, 0, 173, 113))
	for i := range noise.Pix {
		noise.Pix[i] = uint8(rng.Intn(256))
	}
	b3, err := Encode(noise, core.FormatWebP, 0)
	if err != nil {
		t.Fatalf("noise webp encode: %v", err)
	}
	d3, err := webp.Decode(bytes.NewReader(b3))
	if err != nil {
		t.Fatalf("noise webp decode: %v", err)
	}
	assertImagesEqual(t, noise, d3)
}

func BenchmarkCompositeAndBlur(b *testing.B) {
	base := makeSolidNRGBA(2560, 1600, color.NRGBA{R: 45, G: 55, B: 65, A: 255})
	doc := NewDocument()
	for i := 0; i < 18; i++ {
		off := float64(i * 40)
		switch i % 4 {
		case 0:
			doc.AddItem(core.AnnotationItem{
				Tool:   core.ToolRect,
				Bounds: core.LogicalRect{X: 40 + off, Y: 40 + off*0.5, W: 160, H: 90},
				Style:  core.AnnotationStyle{Color: core.ColorRGBA{R: 255, G: 60, B: 60, A: 255}, StrokeWidth: 3},
			})
		case 1:
			doc.AddItem(core.AnnotationItem{
				Tool:   core.ToolArrow,
				Points: []core.LogicalPoint{{X: 50 + off, Y: 300}, {X: 200 + off, Y: 420}},
				Style:  core.AnnotationStyle{Color: core.ColorRGBA{G: 220, B: 120, A: 255}, StrokeWidth: 3},
			})
		case 2:
			doc.AddItem(core.AnnotationItem{
				Tool:   core.ToolStepNumber,
				Points: []core.LogicalPoint{{X: 100 + off, Y: 500}},
				Style:  core.AnnotationStyle{Color: core.ColorRGBA{R: 255, G: 59, B: 48, A: 255}, FontSize: 16},
			})
		case 3:
			doc.AddItem(core.AnnotationItem{
				Tool:   core.ToolText,
				Bounds: core.LogicalRect{X: 80 + off, Y: 600, W: 140, H: 28},
				Text:   "Step Note",
				Style:  core.AnnotationStyle{Color: core.ColorRGBA{R: 255, G: 255, B: 255, A: 255}, FontSize: 16},
			})
		}
	}
	// Local Gaussian blur + mosaic regions (realistic privacy redaction sizes).
	doc.AddItem(core.AnnotationItem{
		Tool:   core.ToolBlur,
		Bounds: core.LogicalRect{X: 200, Y: 200, W: 220, H: 120},
		Style:  core.AnnotationStyle{BlurRadius: 8},
	})
	doc.AddItem(core.AnnotationItem{
		Tool:   core.ToolMosaic,
		Bounds: core.LogicalRect{X: 500, Y: 200, W: 220, H: 120},
		Style:  core.AnnotationStyle{MosaicBlock: 12},
	})

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out := Composite(base, doc, 2.0, true)
		if out == nil {
			b.Fatal("nil composite output")
		}
	}
}
