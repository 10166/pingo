package stitch

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"runtime"
	"testing"

	"github.com/10166/pingo/internal/core"
)

// makeSyntheticDocument creates a rich, non-repeating scrollable image of width x totalHeight
// simulating a webpage or chat log with colored cards, text-like glyphs, and dividers.
func makeSyntheticDocument(width, totalHeight int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, width, totalHeight))
	for y := 0; y < totalHeight; y++ {
		bg := uint8(245 - (y%40)/4)
		rowBlock := y / 36
		isDivider := (y % 36) == 35
		for x := 0; x < width; x++ {
			var r, g, b uint8 = bg, bg, bg
			if isDivider {
				r, g, b = 210, 214, 220
			} else {
				// Unique per-block badge & pseudo-text lines so rows are distinguishable.
				if x >= 16 && x < 40 && (y%36) >= 6 && (y%36) < 28 {
					r = uint8((rowBlock*53 + 40) % 230)
					g = uint8((rowBlock*97 + 70) % 230)
					b = uint8((rowBlock*131 + 110) % 230)
				} else if x >= 52 && x < width-24 && (y%36) >= 8 && (y%36) < 26 {
					// Pseudo-text characters with unique bit-pattern per rowBlock & y.
					lineLen := 100 + ((rowBlock * 37) % (width - 160))
					if x < 52+lineLen {
						v := ((x * 13) ^ (y * 29) ^ (rowBlock * 17)) & 0x07
						if v < 3 && (y%6) < 4 {
							r, g, b = 35, 42, 54
						}
					}
				}
			}
			img.SetNRGBA(x, y, color.NRGBA{R: r, G: g, B: b, A: 255})
		}
	}
	return img
}

// renderViewport extracts a viewport frame from docBody at scrollY and optionally overlays
// a sticky header (top headerH rows) and sticky footer (bottom footerH rows).
func renderViewport(docBody *image.NRGBA, scrollY, viewW, viewH, headerH, footerH int) *image.NRGBA {
	frame := image.NewNRGBA(image.Rect(0, 0, viewW, viewH))
	bodyH := viewH - headerH - footerH

	// Sticky top header.
	for y := 0; y < headerH; y++ {
		for x := 0; x < viewW; x++ {
			c := color.NRGBA{R: 32, G: 38, B: 48, A: 255}
			if y == headerH-1 {
				c = color.NRGBA{R: 60, G: 130, B: 246, A: 255}
			} else if x >= 16 && x < 80 && y >= 12 && y < headerH-12 {
				c = color.NRGBA{R: 235, G: 240, B: 248, A: 255}
			}
			frame.SetNRGBA(x, y, c)
		}
	}

	// Scrolling body slice.
	for y := 0; y < bodyH; y++ {
		srcY := scrollY + y
		srcOff := docBody.PixOffset(0, srcY)
		dstOff := frame.PixOffset(0, headerH+y)
		copy(frame.Pix[dstOff:dstOff+viewW*4], docBody.Pix[srcOff:srcOff+viewW*4])
	}

	// Sticky bottom footer.
	for i := 0; i < footerH; i++ {
		y := headerH + bodyH + i
		for x := 0; x < viewW; x++ {
			c := color.NRGBA{R: 24, G: 28, B: 34, A: 255}
			if i == 0 {
				c = color.NRGBA{R: 90, G: 98, B: 112, A: 255}
			} else if x >= viewW-90 && x < viewW-20 && i >= 8 && i < footerH-8 {
				c = color.NRGBA{R: 46, G: 184, B: 114, A: 255}
			}
			frame.SetNRGBA(x, y, c)
		}
	}

	return frame
}

func assertImagesEqual(t *testing.T, got, want *image.NRGBA) {
	t.Helper()
	if got.Bounds() != want.Bounds() {
		t.Fatalf("image bounds mismatch: got %v want %v", got.Bounds(), want.Bounds())
	}
	if !bytes.Equal(got.Pix, want.Pix) {
		for y := 0; y < got.Bounds().Dy(); y++ {
			gRow := got.Pix[y*got.Stride : y*got.Stride+got.Bounds().Dx()*4]
			wRow := want.Pix[y*want.Stride : y*want.Stride+want.Bounds().Dx()*4]
			if !bytes.Equal(gRow, wRow) {
				t.Fatalf("first pixel mismatch at row y=%d", y)
			}
		}
	}
}

func TestStitchScrollNoStickyExactFidelity(t *testing.T) {
	const w, viewH = 480, 400
	steps := []int{0, 42, 115, 115, 250, 390, 560}
	doc := makeSyntheticDocument(w, 1200)

	s := NewRollingStitcher()
	s.Reset(core.LogicalRect{X: 100, Y: 100, W: float64(w), H: float64(viewH)})
	defer s.Release()

	prevScroll := 0
	for i, sy := range steps {
		frame := renderViewport(doc, sy, w, viewH, 0, 0)
		appended, err := s.PushFrame(frame)
		if err != nil {
			t.Fatalf("step %d (scrollY=%d) PushFrame failed: %v", i, sy, err)
		}
		if i == 0 {
			if appended != viewH {
				t.Fatalf("expected initial appended=%d, got %d", viewH, appended)
			}
		} else {
			wantAppended := sy - prevScroll
			if appended != wantAppended {
				t.Fatalf("step %d expected appended=%d, got %d", i, wantAppended, appended)
			}
		}
		prevScroll = sy
	}

	got, err := s.Finalize()
	if err != nil {
		t.Fatalf("Finalize failed: %v", err)
	}
	wantHeight := steps[len(steps)-1] + viewH
	want := image.NewNRGBA(image.Rect(0, 0, w, wantHeight))
	copy(want.Pix, doc.Pix[:wantHeight*w*4])
	assertImagesEqual(t, got, want)
}

func TestStitchStickyHeaderAndFooterExactFidelity(t *testing.T) {
	const w, viewH = 500, 460
	const headerH, footerH = 48, 36
	bodyViewH := viewH - headerH - footerH // 376

	docBody := makeSyntheticDocument(w, 1600)
	scrollOffsets := []int{0, 64, 155, 290, 470, 595}

	s := NewRollingStitcher()
	s.Reset(core.LogicalRect{X: 0, Y: 0, W: float64(w), H: float64(viewH)})
	defer s.Release()

	var totalAppended int
	for i, sy := range scrollOffsets {
		frame := renderViewport(docBody, sy, w, viewH, headerH, footerH)
		n, err := s.PushFrame(frame)
		if err != nil {
			t.Fatalf("step %d (sy=%d) failed: %v", i, sy, err)
		}
		totalAppended += n
	}

	if s.StickyHeaderHeight() != headerH {
		t.Fatalf("expected sticky header %d, got %d", headerH, s.StickyHeaderHeight())
	}
	if s.StickyFooterHeight() != footerH {
		t.Fatalf("expected sticky footer %d, got %d", footerH, s.StickyFooterHeight())
	}

	// Verify Preview() works mid-session and matches Finalize().
	preview := s.Preview()
	finalImg, err := s.Finalize()
	if err != nil {
		t.Fatalf("Finalize failed: %v", err)
	}
	assertImagesEqual(t, preview, finalImg)

	// Build exact expected image: 1 sticky header + stitched body + 1 sticky footer.
	totalBodyH := scrollOffsets[len(scrollOffsets)-1] + bodyViewH
	wantH := headerH + totalBodyH + footerH
	if totalAppended != wantH {
		t.Fatalf("sum(appended)=%d does not match expected height %d", totalAppended, wantH)
	}

	firstFrame := renderViewport(docBody, 0, w, viewH, headerH, footerH)
	want := image.NewNRGBA(image.Rect(0, 0, w, wantH))
	// Copy header once.
	copy(want.Pix[:headerH*w*4], firstFrame.Pix[:headerH*w*4])
	// Copy continuous ground-truth body.
	copy(want.Pix[headerH*w*4:(headerH+totalBodyH)*w*4], docBody.Pix[:totalBodyH*w*4])
	// Copy footer once.
	footerStart := (viewH - footerH) * w * 4
	copy(want.Pix[(headerH+totalBodyH)*w*4:], firstFrame.Pix[footerStart:])

	assertImagesEqual(t, finalImg, want)
}

func TestStitchExcludeFooterOption(t *testing.T) {
	const w, viewH = 400, 360
	const headerH, footerH = 40, 30
	bodyViewH := viewH - headerH - footerH

	docBody := makeSyntheticDocument(w, 900)
	s := NewRollingStitcher(WithIncludeFooter(false))
	defer s.Release()

	f0 := renderViewport(docBody, 0, w, viewH, headerH, footerH)
	f1 := renderViewport(docBody, 100, w, viewH, headerH, footerH)

	if _, err := s.PushFrame(f0); err != nil {
		t.Fatalf("f0 failed: %v", err)
	}
	if _, err := s.PushFrame(f1); err != nil {
		t.Fatalf("f1 failed: %v", err)
	}
	out, err := s.Finalize()
	if err != nil {
		t.Fatalf("Finalize failed: %v", err)
	}
	wantH := headerH + bodyViewH + 100
	if out.Bounds().Dy() != wantH {
		t.Fatalf("expected height %d without footer, got %d", wantH, out.Bounds().Dy())
	}
}

func TestStitchTooFastAndReverseScrollRecovery(t *testing.T) {
	const w, viewH = 400, 320
	doc := makeSyntheticDocument(w, 1200)

	s := NewRollingStitcher(WithMinOverlapRows(24))
	defer s.Release()

	// Frame 0 at y=0, Frame 1 at y=100 (valid).
	if _, err := s.PushFrame(renderViewport(doc, 0, w, viewH, 0, 0)); err != nil {
		t.Fatalf("frame 0 failed: %v", err)
	}
	if _, err := s.PushFrame(renderViewport(doc, 100, w, viewH, 0, 0)); err != nil {
		t.Fatalf("frame 1 failed: %v", err)
	}

	// Scroll too fast: jump from y=100 to y=410 (shift=310, overlap=10 < 24).
	if _, err := s.PushFrame(renderViewport(doc, 410, w, viewH, 0, 0)); !errors.Is(err, ErrNoOverlap) {
		t.Fatalf("expected ErrNoOverlap for fast scroll, got %v", err)
	}

	// Reverse scroll: go backward from y=100 to y=30.
	if _, err := s.PushFrame(renderViewport(doc, 30, w, viewH, 0, 0)); !errors.Is(err, ErrReverseScroll) {
		t.Fatalf("expected ErrReverseScroll for upward scroll, got %v", err)
	}

	// State must still be intact at y=100 so scrolling down to y=180 recovers seamlessly!
	appended, err := s.PushFrame(renderViewport(doc, 180, w, viewH, 0, 0))
	if err != nil || appended != 80 {
		t.Fatalf("expected recovery append=80, got appended=%d err=%v", appended, err)
	}

	out, err := s.Finalize()
	if err != nil {
		t.Fatalf("Finalize failed: %v", err)
	}
	wantH := 180 + viewH
	want := image.NewNRGBA(image.Rect(0, 0, w, wantH))
	copy(want.Pix, doc.Pix[:wantH*w*4])
	assertImagesEqual(t, out, want)
}

func TestStitchDynamicFooterReconciliation(t *testing.T) {
	// Simulates a document whose bottom 40 rows happen to be blank white in frames 0 and 1,
	// then reveal text in frame 2 (shrinking botSame from 40 -> 0).
	const w, viewH = 360, 300
	doc := makeSyntheticDocument(w, 900)
	// Paint rows [260:400] solid white so F0 (0..300) and F1 (100..400) share identical bottom 40 rows!
	for y := 260; y < 400; y++ {
		for x := 0; x < w; x++ {
			doc.SetNRGBA(x, y, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
		}
	}

	s := NewRollingStitcher()
	defer s.Release()

	for i, sy := range []int{0, 100, 220} {
		if _, err := s.PushFrame(renderViewport(doc, sy, w, viewH, 0, 0)); err != nil {
			t.Fatalf("step %d (sy=%d) failed: %v", i, sy, err)
		}
	}
	out, err := s.Finalize()
	if err != nil {
		t.Fatalf("Finalize failed: %v", err)
	}
	wantH := 220 + viewH
	want := image.NewNRGBA(image.Rect(0, 0, w, wantH))
	copy(want.Pix, doc.Pix[:wantH*w*4])
	assertImagesEqual(t, out, want)
}

func TestStitchErrorsAndReleaseLifecycle(t *testing.T) {
	s := NewRollingStitcher()

	if _, err := s.Finalize(); !errors.Is(err, ErrNoFrames) {
		t.Fatalf("expected ErrNoFrames before pushing, got %v", err)
	}
	if s.Preview() != nil {
		t.Fatal("expected nil Preview before pushing")
	}
	if _, err := s.PushFrame(nil); !errors.Is(err, ErrInvalidFrame) {
		t.Fatalf("expected ErrInvalidFrame on nil, got %v", err)
	}

	doc := makeSyntheticDocument(300, 600)
	if _, err := s.PushFrame(renderViewport(doc, 0, 300, 250, 0, 0)); err != nil {
		t.Fatalf("initial push failed: %v", err)
	}
	wrongSize := image.NewNRGBA(image.Rect(0, 0, 320, 250))
	if _, err := s.PushFrame(wrongSize); !errors.Is(err, ErrSizeMismatch) {
		t.Fatalf("expected ErrSizeMismatch, got %v", err)
	}

	// Release clears all buffers and is idempotent.
	s.Release()
	s.Release()
	if s.Preview() != nil {
		t.Fatal("expected nil Preview after Release")
	}
	if _, err := s.Finalize(); !errors.Is(err, ErrNoFrames) {
		t.Fatalf("expected ErrNoFrames after Release, got %v", err)
	}

	// MaxHeight guard.
	sCap := NewRollingStitcher(WithMaxHeight(280))
	defer sCap.Release()
	if _, err := sCap.PushFrame(renderViewport(doc, 0, 300, 250, 0, 0)); err != nil {
		t.Fatalf("initial capped push failed: %v", err)
	}
	if _, err := sCap.PushFrame(renderViewport(doc, 60, 300, 250, 0, 0)); !errors.Is(err, ErrMaxHeightExceeded) {
		t.Fatalf("expected ErrMaxHeightExceeded, got %v", err)
	}
}

func TestStitchSparseChatWindowAndBlinkingCursor(t *testing.T) {
	const w, viewH = 420, 360
	doc := image.NewNRGBA(image.Rect(0, 0, w, 1000))
	// Uniform background with sparse chat bubbles every ~120px.
	for y := 0; y < 1000; y++ {
		for x := 0; x < w; x++ {
			doc.SetNRGBA(x, y, color.NRGBA{R: 28, G: 30, B: 36, A: 255})
		}
	}
	for msg := 0; msg < 8; msg++ {
		y0 := 20 + msg*115
		for y := y0; y < y0+44; y++ {
			for x := 24; x < 180+(msg*31)%180; x++ {
				r := uint8(60 + (msg*23)%160)
				g := uint8(110 + (msg*41)%120)
				b := uint8(200)
				if (x+y*3)%7 == 0 {
					r, g, b = 240, 244, 250
				}
				doc.SetNRGBA(x, y, color.NRGBA{R: r, G: g, B: b, A: 255})
			}
		}
	}

	s := NewRollingStitcher()
	defer s.Release()

	f0 := renderViewport(doc, 0, w, viewH, 0, 0)
	if _, err := s.PushFrame(f0); err != nil {
		t.Fatalf("f0 failed: %v", err)
	}

	// Simulate blinking cursor (tiny 2x12 change with 0 scroll).
	fBlink := renderViewport(doc, 0, w, viewH, 0, 0)
	for y := 30; y < 42; y++ {
		fBlink.SetNRGBA(50, y, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
		fBlink.SetNRGBA(51, y, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
	}
	nBlink, err := s.PushFrame(fBlink)
	if err != nil || nBlink != 0 {
		t.Fatalf("expected 0 appended rows on blinking cursor, got n=%d err=%v", nBlink, err)
	}

	// Now scroll through sparse chat.
	for _, sy := range []int{95, 210, 350} {
		n, err := s.PushFrame(renderViewport(doc, sy, w, viewH, 0, 0))
		if err != nil || n == 0 {
			t.Fatalf("scroll sy=%d failed: n=%d err=%v", sy, n, err)
		}
	}
	out, err := s.Finalize()
	if err != nil {
		t.Fatalf("Finalize failed: %v", err)
	}
	wantH := 350 + viewH
	want := image.NewNRGBA(image.Rect(0, 0, w, wantH))
	copy(want.Pix, doc.Pix[:wantH*w*4])
	assertImagesEqual(t, out, want)
}

func TestStitchBoundedMemoryGrowth(t *testing.T) {
	const w, viewH = 1024, 640
	const frames = 30
	const step = 100
	doc := makeSyntheticDocument(w, viewH+frames*step)

	s := NewRollingStitcher()
	runtime.GC()
	var mBefore, mAfter runtime.MemStats
	runtime.ReadMemStats(&mBefore)

	for i := 0; i < frames; i++ {
		frame := renderViewport(doc, i*step, w, viewH, 0, 0)
		if _, err := s.PushFrame(frame); err != nil {
			t.Fatalf("frame %d failed: %v", i, err)
		}
	}

	runtime.GC()
	runtime.ReadMemStats(&mAfter)

	// Storing all 30 full 1024x640 frames would require ~78.6 MB.
	// Bounded rolling buffers (1 prevFrame + incremental output strips) require < ~20 MB.
	rawFramesBytes := uint64(frames * w * viewH * 4)
	var liveDelta uint64
	if mAfter.HeapAlloc > mBefore.HeapAlloc {
		liveDelta = mAfter.HeapAlloc - mBefore.HeapAlloc
	}
	if liveDelta >= rawFramesBytes/2 {
		t.Fatalf("rolling stitcher retained too much memory: liveDelta=%d bytes vs rawFrames/2=%d", liveDelta, rawFramesBytes/2)
	}

	out, err := s.Finalize()
	if err != nil {
		t.Fatalf("Finalize failed: %v", err)
	}
	if out.Bounds().Dy() != viewH+(frames-1)*step {
		t.Fatalf("unexpected final height: %d", out.Bounds().Dy())
	}
	s.Release()
}

func BenchmarkStitchMemory(b *testing.B) {
	const w, viewH = 1280, 800
	const numFrames = 25
	const step = 120
	doc := makeSyntheticDocument(w, viewH+numFrames*step)

	// Pre-render frames outside the timed region so benchmark measures stitcher allocations only.
	frames := make([]*image.NRGBA, numFrames)
	for i := 0; i < numFrames; i++ {
		frames[i] = renderViewport(doc, i*step, w, viewH, 48, 36)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for iter := 0; iter < b.N; iter++ {
		s := NewRollingStitcher()
		s.Reset(core.LogicalRect{W: w, H: viewH})
		for _, f := range frames {
			if _, err := s.PushFrame(f); err != nil {
				b.Fatalf("PushFrame failed: %v", err)
			}
		}
		out, err := s.Finalize()
		if err != nil {
			b.Fatalf("Finalize failed: %v", err)
		}
		if out.Bounds().Dy() != viewH+(numFrames-1)*step {
			b.Fatalf("unexpected height: %d", out.Bounds().Dy())
		}
		s.Release()
	}
}

func TestStitch1pxScrollSparseDocumentRegression(t *testing.T) {
	// Regression test: sparse viewport (e.g., terminal/editor with 2 sparse lines on uniform
	// background) scrolled by 1px must not be misclassified as stationary (dy == 0).
	const w, viewH = 800, 400
	doc := image.NewNRGBA(image.Rect(0, 0, w, 600))
	for y := 0; y < 600; y++ {
		for x := 0; x < w; x++ {
			doc.SetNRGBA(x, y, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
		}
	}
	for _, y0 := range []int{10, 380} {
		for y := y0; y < y0+6; y++ {
			for x := 40; x < 140; x++ {
				if (x+y)%2 == 0 {
					doc.SetNRGBA(x, y, color.NRGBA{R: 40, G: 40, B: 40, A: 255})
				}
			}
		}
	}

	s := NewRollingStitcher()
	defer s.Release()

	if _, err := s.PushFrame(renderViewport(doc, 0, w, viewH, 0, 0)); err != nil {
		t.Fatalf("frame 0 failed: %v", err)
	}
	n, err := s.PushFrame(renderViewport(doc, 1, w, viewH, 0, 0))
	if err != nil || n != 1 {
		t.Fatalf("1px scroll on sparse 800x400 document misclassified: got appended=%d err=%v, want appended=1", n, err)
	}
}

func TestStitch1pxScrollSparseReverseAndMultiStep(t *testing.T) {
	const w, viewH = 800, 400
	doc := image.NewNRGBA(image.Rect(0, 0, w, 600))
	for y := 0; y < 600; y++ {
		for x := 0; x < w; x++ {
			doc.SetNRGBA(x, y, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
		}
	}
	for _, y0 := range []int{10, 380} {
		for y := y0; y < y0+6; y++ {
			for x := 40; x < 140; x++ {
				if (x+y)%2 == 0 {
					doc.SetNRGBA(x, y, color.NRGBA{R: 40, G: 40, B: 40, A: 255})
				}
			}
		}
	}

	s := NewRollingStitcher()
	defer s.Release()

	if _, err := s.PushFrame(renderViewport(doc, 0, w, viewH, 0, 0)); err != nil {
		t.Fatalf("frame 0 failed: %v", err)
	}
	// 1px forward steps.
	for step := 1; step <= 4; step++ {
		n, err := s.PushFrame(renderViewport(doc, step, w, viewH, 0, 0))
		if err != nil || n != 1 {
			t.Fatalf("1px forward step %d failed: got appended=%d err=%v", step, n, err)
		}
	}
	// 1px reverse scroll from y=4 back to y=3 must report ErrReverseScroll.
	if _, err := s.PushFrame(renderViewport(doc, 3, w, viewH, 0, 0)); !errors.Is(err, ErrReverseScroll) {
		t.Fatalf("expected ErrReverseScroll on 1px upward scroll, got %v", err)
	}
	out, err := s.Finalize()
	if err != nil {
		t.Fatalf("Finalize failed: %v", err)
	}
	wantH := 4 + viewH
	want := image.NewNRGBA(image.Rect(0, 0, w, wantH))
	copy(want.Pix, doc.Pix[:wantH*w*4])
	assertImagesEqual(t, out, want)
}

func TestMovingScrollbar(t *testing.T) {
	const w, h = 480, 360
	doc := makeSyntheticDocument(w, 1000)
	s := NewRollingStitcher(WithEdgeRetry(24))
	for i, offset := range []int{0, 90, 195, 260} {
		f := renderViewport(doc, offset, w, h, 0, 0)
		for y := range h {
			v := byte(245)
			if y >= i*40 && y < i*40+125 {
				v = 20
			}
			for x := w - 24; x < w; x++ {
				f.SetNRGBA(x, y, color.NRGBA{R: v, G: v, B: v, A: 255})
			}
		}
		if _, err := s.PushFrame(f); err != nil {
			t.Fatalf("scroll %d: %v", offset, err)
		}
	}
	out, err := s.Finalize()
	if err != nil || out.Bounds().Dy() != h+260 {
		t.Fatalf("wrong stitched height: %v, %v", out.Bounds(), err)
	}
	for y := range h + 260 {
		off := y * w * 4
		if !bytes.Equal(out.Pix[off:off+(w-24)*4], doc.Pix[off:off+(w-24)*4]) {
			t.Fatalf("wrong seam at %d", y)
		}
	}
}

func TestScrollThumbnail(t *testing.T) {
	s := NewRollingStitcher()
	doc := makeSyntheticDocument(480, 900)
	for _, y := range []int{0, 72, 144, 216} {
		if _, err := s.PushFrame(renderViewport(doc, y, 480, 360, 30, 20)); err != nil {
			t.Fatal(err)
		}
	}
	img := s.Preview()
	for _, size := range []int{96, 1024} {
		thumb, w, h := s.Thumbnail(size, size)
		if w != 480 || h != 576 || thumb.Bounds().Dx() > size || thumb.Bounds().Dy() > size {
			t.Fatal(w, h, thumb.Bounds())
		}
		for y := range thumb.Bounds().Dy() {
			for x := range thumb.Bounds().Dx() {
				if thumb.NRGBAAt(x, y) != img.NRGBAAt(x*w/thumb.Bounds().Dx(), y*h/thumb.Bounds().Dy()) {
					t.Fatal(x, y)
				}
			}
		}
	}
}

func TestBrowserWindowScroll(t *testing.T) {
	const w, h, left, right = 780, 520, 236, 96
	const pageW = w - left - right
	doc := makeSyntheticDocument(pageW, 1500)
	for _, tc := range []struct {
		name        string
		top, bottom int
	}{
		{"sidebars", 92, 28},
		{"large toolbar", 250, 28},
		{"docked tools", 92, 248},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := NewRollingStitcher(WithEdgeRetry(20))
			defer s.Release()
			bodyH := h - tc.top - tc.bottom
			// Draw a browser with static controls on either side, and a
			// scroller offset from the origin of a larger desktop bitmap.
			window := func(scroll int) *image.NRGBA {
				f := image.NewNRGBA(image.Rect(0, 0, w+30, h+20)).SubImage(image.Rect(12, 8, 12+w, 8+h)).(*image.NRGBA)
				for y := range h {
					for x := range w {
						v := byte(40)
						switch {
						case y < tc.top:
							v = byte(80 + y%124)
						case y >= h-tc.bottom:
							v = byte(100 + y%128)
						case x >= left && x < w-right:
							continue
						case y < h-tc.bottom-10 && y%30 < 14:
							v = byte(255 - y%80)
						}
						f.SetNRGBA(12+x, 8+y, color.NRGBA{R: v, G: v, B: v, A: 255})
					}
				}
				for y := range bodyH {
					off := f.PixOffset(12+left, 8+tc.top+y)
					copy(f.Pix[off:off+pageW*4], doc.Pix[(scroll+y)*doc.Stride:])
				}
				return f
			}
			first := window(0)
			if _, err := s.PushFrame(first); err != nil {
				t.Fatal(err)
			}
			prev := 0
			for _, scroll := range []int{52, 113, 113, 190, 265} {
				n, err := s.PushFrame(window(scroll))
				if err != nil || n != scroll-prev {
					t.Fatalf("scroll %d: got %d, %v", scroll, n, err)
				}
				prev = scroll
			}
			out, err := s.Finalize()
			if err != nil {
				t.Fatal(err)
			}
			if out.Bounds() != image.Rect(0, 0, w, h+prev) {
				t.Fatalf("result bounds %v", out.Bounds())
			}
			for y := range h + prev {
				for x := range w {
					// Sidebar controls stay in place, footer moves to the end.
					srcY := y
					if y >= h-tc.bottom {
						srcY = max(h-tc.bottom-1, y-prev)
					}
					want := first.NRGBAAt(12+x, 8+srcY)
					if x >= left && x < w-right && y >= tc.top && y < h+prev-tc.bottom {
						want = doc.NRGBAAt(x-left, y-tc.top)
					}
					if got := out.NRGBAAt(x, y); got != want {
						t.Fatalf("pixel (%d,%d): got %v, want %v", x, y, got, want)
					}
				}
			}
		})
	}
}

func TestBrowserInternalScrollbar(t *testing.T) {
	const w, h = 600, 340
	doc := makeSyntheticDocument(w, 900)
	window := func(offset, thumb int) *image.NRGBA {
		frame := renderViewport(doc, offset, w, h, 50, 30)
		for y := 50; y < h-30; y++ {
			for x := 0; x < w; x++ {
				switch {
				case x < 112 || x >= 480:
					frame.SetNRGBA(x, y, color.NRGBA{G: byte(y), A: 255})
				case x >= 460:
					v := byte(245)
					if y >= thumb && y < thumb+110 {
						v = 10
					}
					frame.SetNRGBA(x, y, color.NRGBA{R: v, G: v, B: v, A: 255})
				}
			}
		}
		return frame
	}
	s := NewRollingStitcher(WithEdgeRetry(20))
	defer s.Release()
	for _, tc := range []struct{ offset, thumb, added int }{{0, 50, h}, {0, 100, 0}, {75, 110, 75}, {150, 160, 75}} {
		if n, err := s.PushFrame(window(tc.offset, tc.thumb)); err != nil || n != tc.added {
			t.Fatalf("%+v: added %d, %v", tc, n, err)
		}
	}
	out := s.Preview()
	for y := 0; y < h-80+150; y++ {
		o := (y + 50) * out.Stride
		d := y * doc.Stride
		if !bytes.Equal(out.Pix[o+112*4:o+460*4], doc.Pix[d+112*4:d+460*4]) {
			t.Fatalf("page seam at %d", y)
		}
	}
}
