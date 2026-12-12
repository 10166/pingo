package capture

import (
	"context"
	"errors"
	"image"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/10166/pingo/internal/core"
)

type mockCapturer struct {
	displays        []core.DisplayInfo
	refreshDisplays []core.DisplayInfo
	captureFn       func(ctx context.Context, id core.DisplayID) (*core.CapturedFrame, *core.CaptureTiming, error)
	mu              sync.Mutex
	callOrder       []core.DisplayID
	refreshCalls    int
}

func (m *mockCapturer) Warmup(context.Context) error { return nil }
func (m *mockCapturer) RefreshDisplays(context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.refreshCalls++
	if len(m.refreshDisplays) > 0 {
		m.displays = m.refreshDisplays
	}
	return nil
}
func (m *mockCapturer) Displays() []core.DisplayInfo {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]core.DisplayInfo, len(m.displays))
	copy(out, m.displays)
	return out
}
func (m *mockCapturer) CaptureDisplay(ctx context.Context, id core.DisplayID) (*core.CapturedFrame, *core.CaptureTiming, error) {
	m.mu.Lock()
	m.callOrder = append(m.callOrder, id)
	m.mu.Unlock()
	if m.captureFn != nil {
		return m.captureFn(ctx, id)
	}
	return &core.CapturedFrame{DisplayID: id, Width: 100, Height: 100}, &core.CaptureTiming{}, nil
}
func (m *mockCapturer) CaptureRect(context.Context, core.DisplayID, core.LogicalRect) (*core.CapturedFrame, error) {
	return nil, core.ErrNotImplemented
}
func (m *mockCapturer) Close() error { return nil }

type mockInspector struct {
	cursor  core.LogicalPoint
	windows []core.WindowInfo
}

func (m *mockInspector) CheckPermissions() core.PermissionStatus {
	return core.PermissionStatus{ScreenRecording: true, Accessibility: true}
}
func (m *mockInspector) RequestScreenRecording() bool        { return true }
func (m *mockInspector) OpenPermissionSettings(string) error { return nil }
func (m *mockInspector) ListVisibleWindows() ([]core.WindowInfo, error) {
	return m.windows, nil
}
func (m *mockInspector) ElementAt(core.LogicalPoint) ([]core.UIElementInfo, error) {
	return nil, nil
}
func (m *mockInspector) CursorPosition() core.LogicalPoint {
	return m.cursor
}

func TestMultiDisplayCoordinatesHeterogeneousDPIAndNegativeOffset(t *testing.T) {
	left1x := core.DisplayInfo{
		ID:           10,
		Bounds:       core.LogicalRect{X: -1920, Y: -120, W: 1920, H: 1080},
		PhysicalSize: core.PhysicalSize{W: 1920, H: 1080},
		Scale:        1.0,
		IsPrimary:    false,
	}
	primary2x := core.DisplayInfo{
		ID:           1,
		Bounds:       core.LogicalRect{X: 0, Y: 0, W: 1512, H: 982},
		PhysicalSize: core.PhysicalSize{W: 3024, H: 1964},
		Scale:        2.0,
		IsPrimary:    true,
	}
	right2x := core.DisplayInfo{
		ID:           20,
		Bounds:       core.LogicalRect{X: 1512, Y: 0, W: 2560, H: 1440},
		PhysicalSize: core.PhysicalSize{W: 5120, H: 2880},
		Scale:        2.0,
		IsPrimary:    false,
	}
	displays := []core.DisplayInfo{left1x, primary2x, right2x}

	// Cursor on negative-offset secondary 1x display.
	d, ok := DisplayAtPoint(displays, core.LogicalPoint{X: -500, Y: -50})
	if !ok || d.ID != left1x.ID {
		t.Fatalf("expected left1x display, got %+v (ok=%v)", d, ok)
	}

	// Cursor on primary 2x display.
	d, ok = DisplayAtPoint(displays, core.LogicalPoint{X: 100, Y: 100})
	if !ok || d.ID != primary2x.ID {
		t.Fatalf("expected primary2x display, got %+v (ok=%v)", d, ok)
	}

	// Cursor out of all displays -> DisplayAtPoint returns false, NearestDisplay picks closest.
	if _, ok := DisplayAtPoint(displays, core.LogicalPoint{X: -2000, Y: 0}); ok {
		t.Fatal("expected out-of-bounds point not to be contained")
	}
	nearest, ok := NearestDisplay(displays, core.LogicalPoint{X: -2000, Y: 0})
	if !ok || nearest.ID != left1x.ID {
		t.Fatalf("expected nearest display left1x, got %+v (ok=%v)", nearest, ok)
	}

	// Logical <-> DisplayLocal & Physical on negative-offset 1x monitor.
	globalLeft := core.LogicalRect{X: -1820, Y: -20, W: 300, H: 200}
	localLeft := LogicalToDisplayLocal(left1x, globalLeft)
	if localLeft != (core.LogicalRect{X: 100, Y: 100, W: 300, H: 200}) {
		t.Fatalf("unexpected local rect on negative display: %+v", localLeft)
	}
	if back := DisplayLocalToLogical(left1x, localLeft); back != globalLeft {
		t.Fatalf("roundtrip global rect mismatch: got %+v want %+v", back, globalLeft)
	}
	physLeft := LogicalToDisplayPhysical(left1x, globalLeft)
	if physLeft != (core.PhysicalRect{X: 100, Y: 100, W: 300, H: 200}) {
		t.Fatalf("unexpected 1x physical rect: %+v", physLeft)
	}
	if back := DisplayPhysicalToLogical(left1x, physLeft); back != globalLeft {
		t.Fatalf("1x physical roundtrip mismatch: got %+v want %+v", back, globalLeft)
	}

	// Logical <-> Physical on right 2x monitor with positive offset.
	globalRight := core.LogicalRect{X: 1612, Y: 50, W: 100, H: 80}
	physRight := LogicalToDisplayPhysical(right2x, globalRight)
	if physRight != (core.PhysicalRect{X: 200, Y: 100, W: 200, H: 160}) {
		t.Fatalf("unexpected 2x physical rect: %+v", physRight)
	}
	if back := DisplayPhysicalToLogical(right2x, physRight); back != globalRight {
		t.Fatalf("2x physical roundtrip mismatch: got %+v want %+v", back, globalRight)
	}

	// Point to physical pixel index on 2x vs 1x.
	pt2x := LogicalPointToDisplayPhysical(right2x, core.LogicalPoint{X: 1512.5, Y: 10.5})
	if pt2x != (core.PhysicalPoint{X: 1, Y: 21}) {
		t.Fatalf("unexpected 2x physical point: %+v", pt2x)
	}
}

func TestCoordinatorActiveDisplayFirstParallelScheduling(t *testing.T) {
	leftDisplay := core.DisplayInfo{
		ID:        10,
		Bounds:    core.LogicalRect{X: -1920, Y: 0, W: 1920, H: 1080},
		Scale:     1.0,
		IsPrimary: false,
	}
	primaryDisplay := core.DisplayInfo{
		ID:        1,
		Bounds:    core.LogicalRect{X: 0, Y: 0, W: 1512, H: 982},
		Scale:     2.0,
		IsPrimary: true,
	}

	releasePrimary := make(chan struct{})
	var primaryReleased atomic.Bool
	var releaseCount atomic.Int32

	capMock := &mockCapturer{
		displays: []core.DisplayInfo{primaryDisplay, leftDisplay},
		captureFn: func(ctx context.Context, id core.DisplayID) (*core.CapturedFrame, *core.CaptureTiming, error) {
			if id == primaryDisplay.ID {
				// Secondary display (since cursor is on leftDisplay) is deliberately slow.
				select {
				case <-releasePrimary:
				case <-ctx.Done():
					return nil, nil, ctx.Err()
				}
			}
			return &core.CapturedFrame{
				DisplayID: id,
				Width:     100,
				Height:    100,
				ReleaseFunc: func() {
					releaseCount.Add(1)
				},
			}, &core.CaptureTiming{TotalFreezeNs: 1_000_000}, nil
		},
	}
	inspMock := &mockInspector{
		cursor: core.LogicalPoint{X: -400, Y: 300}, // Cursor is on leftDisplay!
		windows: []core.WindowInfo{
			{ID: 99, Title: "TestWin", Bounds: core.LogicalRect{X: -500, Y: 100, W: 400, H: 300}, IsOnScreen: true},
		},
	}

	coord := NewCoordinator(capMock, inspMock)

	session, err := coord.StartCapture(context.Background())
	if err != nil {
		t.Fatalf("StartCapture failed: %v", err)
	}

	// Active display MUST become ready BEFORE we unblock the slow secondary display!
	select {
	case ar := <-session.ActiveReady():
		if ar.Err != nil {
			t.Fatalf("active capture error: %v", ar.Err)
		}
		if ar.Display.ID != leftDisplay.ID {
			t.Fatalf("expected active display %d, got %d", leftDisplay.ID, ar.Display.ID)
		}
		if primaryReleased.Load() {
			t.Fatal("active display waited for secondary display")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for active display")
	}

	// Now unblock secondary display and wait for full batch.
	primaryReleased.Store(true)
	close(releasePrimary)

	batch, err := session.Wait()
	if err != nil {
		t.Fatalf("session.Wait failed: %v", err)
	}
	if len(batch.Frames) != 2 {
		t.Fatalf("expected 2 captured frames, got %d", len(batch.Frames))
	}
	if batch.ActiveDisplay.ID != leftDisplay.ID || batch.ActiveFrame.DisplayID != leftDisplay.ID {
		t.Fatalf("unexpected active frame metadata: %+v", batch.ActiveDisplay)
	}
	if len(batch.Windows) != 1 || batch.Windows[0].ID != 99 {
		t.Fatalf("expected windows fetched concurrently, got %+v", batch.Windows)
	}

	// Verify active display was requested first.
	capMock.mu.Lock()
	firstCalled := capMock.callOrder[0]
	capMock.mu.Unlock()
	if firstCalled != leftDisplay.ID {
		t.Fatalf("expected active display %d to be captured first, got order %v", leftDisplay.ID, capMock.callOrder)
	}

	// Batch.Release must be idempotent and release every frame once.
	batch.Release()
	batch.Release()
	if got := releaseCount.Load(); got != 2 {
		t.Fatalf("expected 2 frame releases, got %d", got)
	}
}

func TestCoordinatorDelayedCaptureAndCancellation(t *testing.T) {
	disp := core.DisplayInfo{ID: 1, Bounds: core.LogicalRect{X: 0, Y: 0, W: 800, H: 600}, Scale: 1.0, IsPrimary: true}
	var captures atomic.Int32
	capMock := &mockCapturer{
		displays: []core.DisplayInfo{disp},
		captureFn: func(ctx context.Context, id core.DisplayID) (*core.CapturedFrame, *core.CaptureTiming, error) {
			captures.Add(1)
			return &core.CapturedFrame{DisplayID: id, Width: 800, Height: 600}, &core.CaptureTiming{}, nil
		},
	}
	coord := NewCoordinator(capMock, nil)

	// Cancelled mid-countdown must abort without capturing.
	ctx, cancel := context.WithCancel(context.Background())
	var ticks int
	go func() {
		time.Sleep(25 * time.Millisecond)
		cancel()
	}()
	_, err := coord.CaptureAfterDelayWithInterval(ctx, 200*time.Millisecond, 10*time.Millisecond, func(rem time.Duration) {
		ticks++
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if captures.Load() != 0 {
		t.Fatalf("expected 0 captures after cancellation, got %d", captures.Load())
	}
	if ticks == 0 {
		t.Fatal("expected at least 1 countdown tick before cancel")
	}

	// Completed countdown captures cleanly.
	var remList []time.Duration
	batch, err := coord.CaptureAfterDelayWithInterval(context.Background(), 40*time.Millisecond, 15*time.Millisecond, func(rem time.Duration) {
		remList = append(remList, rem)
	})
	if err != nil {
		t.Fatalf("delayed capture failed: %v", err)
	}
	defer batch.Release()
	if captures.Load() != 1 {
		t.Fatalf("expected 1 capture, got %d", captures.Load())
	}
	if len(remList) < 2 || remList[len(remList)-1] != 0 {
		t.Fatalf("expected countdown ticks ending at 0, got %v", remList)
	}
}

func TestCoordinatorLastSelectionMemory(t *testing.T) {
	coord := NewCoordinator(nil, nil)
	if _, ok := coord.LastSelection(); ok {
		t.Fatal("expected no initial last selection")
	}
	// Negative width/height is normalized.
	coord.SetLastSelection(core.LogicalRect{X: 200, Y: 300, W: -50, H: -40})
	got, ok := coord.LastSelection()
	if !ok || got != (core.LogicalRect{X: 150, Y: 260, W: 50, H: 40}) {
		t.Fatalf("unexpected normalized selection: %+v (ok=%v)", got, ok)
	}
	coord.SetLastSelection(core.LogicalRect{})
	if _, ok := coord.LastSelection(); ok {
		t.Fatal("expected empty SetLastSelection to clear selection")
	}
}

func makeTestFrame(bounds core.LogicalRect, w, h int, scale float64, padBytes int, format core.PixelFormat) *core.CapturedFrame {
	stride := w*4 + padBytes
	pix := make([]byte, h*stride)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			off := y*stride + x*4
			r := uint8((x * 7) % 256)
			g := uint8((y * 11) % 256)
			b := uint8((x + y) % 256)
			a := uint8(255)
			if format == core.PixelFormatBGRA8 {
				pix[off+0] = b
				pix[off+1] = g
				pix[off+2] = r
				pix[off+3] = a
			} else {
				pix[off+0] = r
				pix[off+1] = g
				pix[off+2] = b
				pix[off+3] = a
			}
		}
	}
	return &core.CapturedFrame{
		DisplayID:   1,
		Bounds:      bounds,
		Width:       w,
		Height:      h,
		BytesPerRow: stride,
		Scale:       scale,
		Format:      format,
		Pixels:      pix,
	}
}

func TestSampleMagnifier11x11FormatsAndEdgeClamping(t *testing.T) {
	for _, tc := range []struct {
		name   string
		format core.PixelFormat
		bounds core.LogicalRect
		scale  float64
		w, h   int
	}{
		{"BGRA8_2x_Primary", core.PixelFormatBGRA8, core.LogicalRect{X: 0, Y: 0, W: 20, H: 15}, 2.0, 40, 30},
		{"RGBA8_1x_NegativeSecondary", core.PixelFormatRGBA8, core.LogicalRect{X: -100, Y: -50, W: 30, H: 20}, 1.0, 30, 20},
	} {
		t.Run(tc.name, func(t *testing.T) {
			frame := makeTestFrame(tc.bounds, tc.w, tc.h, tc.scale, 16, tc.format)

			// Sample interior point.
			pt := core.LogicalPoint{X: tc.bounds.X + 5, Y: tc.bounds.Y + 4}
			sample, err := SampleMagnifier(frame, pt, 11)
			if err != nil {
				t.Fatalf("SampleMagnifier interior failed: %v", err)
			}
			if sample.GridSize != 11 || len(sample.Pixels) != 121 {
				t.Fatalf("unexpected sample grid length: %d", len(sample.Pixels))
			}
			expX := int(5 * tc.scale)
			expY := int(4 * tc.scale)
			if sample.CenterPixel != (core.PhysicalPoint{X: expX, Y: expY}) {
				t.Fatalf("unexpected center pixel: %+v", sample.CenterPixel)
			}
			expCenter := core.ColorRGBA{
				R: uint8((expX * 7) % 256),
				G: uint8((expY * 11) % 256),
				B: uint8((expX + expY) % 256),
				A: 255,
			}
			if sample.CenterColor != expCenter {
				t.Fatalf("center color mismatch: got %+v want %+v", sample.CenterColor, expCenter)
			}
			if c, ok := sample.At(5, 5); !ok || c != expCenter {
				t.Fatalf("grid center mismatch: got %+v (ok=%v) want %+v", c, ok, expCenter)
			}

			// Top-left corner clamping (0,0) -> negative offsets clamp to (0,0).
			tlSample, err := SampleMagnifier(frame, core.LogicalPoint{X: tc.bounds.X - 5, Y: tc.bounds.Y - 5}, 11)
			if err != nil {
				t.Fatalf("top-left clamp failed: %v", err)
			}
			if tlSample.CenterPixel != (core.PhysicalPoint{X: 0, Y: 0}) {
				t.Fatalf("expected clamped top-left center (0,0), got %+v", tlSample.CenterPixel)
			}
			c00, _ := tlSample.At(0, 0)
			if c00 != tlSample.CenterColor {
				t.Fatalf("expected clamped top-left grid cell (0,0) to match (0,0), got %+v vs %+v", c00, tlSample.CenterColor)
			}

			// Bottom-right corner clamping -> out-of-bounds right/bottom clamp to (w-1, h-1).
			brSample, err := SampleMagnifier(frame, core.LogicalPoint{X: tc.bounds.Right() + 10, Y: tc.bounds.Bottom() + 10}, 11)
			if err != nil {
				t.Fatalf("bottom-right clamp failed: %v", err)
			}
			if brSample.CenterPixel != (core.PhysicalPoint{X: tc.w - 1, Y: tc.h - 1}) {
				t.Fatalf("expected clamped bottom-right (%d,%d), got %+v", tc.w-1, tc.h-1, brSample.CenterPixel)
			}
			c1010, _ := brSample.At(10, 10)
			if c1010 != brSample.CenterColor {
				t.Fatalf("expected clamped bottom-right cell (10,10) to match center, got %+v vs %+v", c1010, brSample.CenterColor)
			}
		})
	}

	if _, err := SampleMagnifier(nil, core.LogicalPoint{}, 11); !errors.Is(err, ErrInvalidFrame) {
		t.Fatalf("expected ErrInvalidFrame, got %v", err)
	}
	frame := makeTestFrame(core.LogicalRect{W: 10, H: 10}, 10, 10, 1.0, 0, core.PixelFormatRGBA8)
	if _, err := SampleMagnifier(frame, core.LogicalPoint{}, 0); !errors.Is(err, ErrInvalidGridSize) {
		t.Fatalf("expected ErrInvalidGridSize, got %v", err)
	}
}

func TestCropNRGBABGRASwizzleAndDeepCopyIsolation(t *testing.T) {
	bounds := core.LogicalRect{X: -200, Y: -100, W: 40, H: 30}
	frame := makeTestFrame(bounds, 80, 60, 2.0, 32, core.PixelFormatBGRA8)

	cropRect := core.LogicalRect{X: -195, Y: -96, W: 10, H: 8}
	cropped, err := CropNRGBA(frame, cropRect)
	if err != nil {
		t.Fatalf("CropNRGBA failed: %v", err)
	}
	if cropped.Bounds() != image.Rect(0, 0, 20, 16) {
		t.Fatalf("unexpected cropped bounds: %v", cropped.Bounds())
	}

	// Verify exact swizzled pixel values at (x=3, y=2) in cropped -> (10+3, 8+2) in frame.
	got := cropped.NRGBAAt(3, 2)
	srcX, srcY := 13, 10
	want := makeExpectedNRGBA(srcX, srcY)
	if got.R != want.R || got.G != want.G || got.B != want.B || got.A != want.A {
		t.Fatalf("swizzled pixel mismatch: got %+v want %+v", got, want)
	}

	// Deep-copy isolation: wipe source Pixels & release frame, cropped MUST remain intact!
	for i := range frame.Pixels {
		frame.Pixels[i] = 0
	}
	frame.Release()

	gotAfter := cropped.NRGBAAt(3, 2)
	if gotAfter != got {
		t.Fatalf("cropped image shared backing slice with frame.Pixels: before=%+v after=%+v", got, gotAfter)
	}

	// Also verify RGBA8 path & CropImageNRGBA deep copy.
	rgbaFrame := makeTestFrame(core.LogicalRect{W: 20, H: 20}, 20, 20, 1.0, 8, core.PixelFormatRGBA8)
	croppedRGBA, err := CropNRGBA(rgbaFrame, core.LogicalRect{X: 2, Y: 3, W: 5, H: 6})
	if err != nil {
		t.Fatalf("CropNRGBA RGBA8 failed: %v", err)
	}
	if croppedRGBA.NRGBAAt(1, 1) != makeExpectedNRGBA(3, 4) {
		t.Fatalf("RGBA8 crop pixel mismatch: got %+v", croppedRGBA.NRGBAAt(1, 1))
	}

	sub, err := CropImageNRGBA(croppedRGBA, image.Rect(1, 1, 4, 4))
	if err != nil {
		t.Fatalf("CropImageNRGBA failed: %v", err)
	}
	for i := range croppedRGBA.Pix {
		croppedRGBA.Pix[i] = 0
	}
	if sub.NRGBAAt(0, 0) != makeExpectedNRGBA(3, 4) {
		t.Fatalf("CropImageNRGBA shared backing buffer")
	}
}

func makeExpectedNRGBA(x, y int) colorNRGBA {
	return colorNRGBA{
		R: uint8((x * 7) % 256),
		G: uint8((y * 11) % 256),
		B: uint8((x + y) % 256),
		A: 255,
	}
}

type colorNRGBA = struct{ R, G, B, A uint8 }

func TestAdjustRect1pxClamping(t *testing.T) {
	bounds := core.LogicalRect{X: -100, Y: -50, W: 200, H: 150}
	rect := core.LogicalRect{X: 80, Y: 80, W: 20, H: 20}

	// Move right beyond bounds.Right() (100): must clamp X to 80 (80+20==100) preserving size.
	moved := AdjustRect1px(rect, bounds, 5, 1, false)
	if moved != (core.LogicalRect{X: 80, Y: 80, W: 20, H: 20}) {
		t.Fatalf("expected clamped move at bottom-right, got %+v", moved)
	}

	// Move left past bounds.X (-100).
	movedLeft := AdjustRect1px(core.LogicalRect{X: -99, Y: -49, W: 20, H: 20}, bounds, -5, -5, false)
	if movedLeft != (core.LogicalRect{X: -100, Y: -50, W: 20, H: 20}) {
		t.Fatalf("expected clamped move at top-left, got %+v", movedLeft)
	}

	// Resize right/bottom edge: clamp to bounds and enforce minimum 1px dimension.
	resizedMax := AdjustRect1px(core.LogicalRect{X: 85, Y: 85, W: 10, H: 10}, bounds, 20, 20, true)
	if resizedMax != (core.LogicalRect{X: 85, Y: 85, W: 15, H: 15}) {
		t.Fatalf("expected clamped resize at max bounds, got %+v", resizedMax)
	}
	resizedMin := AdjustRect1px(core.LogicalRect{X: 85, Y: 85, W: 3, H: 3}, bounds, -10, -10, true)
	if resizedMin != (core.LogicalRect{X: 85, Y: 85, W: 1, H: 1}) {
		t.Fatalf("expected clamped minimum 1x1 resize, got %+v", resizedMin)
	}

	// Retina 2x 1px precision step (0.5 logical pt per physical px).
	retinaStep := AdjustRect1pxScaled(core.LogicalRect{X: 10, Y: 10, W: 50, H: 50}, bounds, 1, -1, 2.0, false)
	if retinaStep != (core.LogicalRect{X: 10.5, Y: 9.5, W: 50, H: 50}) {
		t.Fatalf("unexpected 2x Retina step: %+v", retinaStep)
	}
}

func TestSnapEngineRankingAndScrollCycle(t *testing.T) {
	pt := core.LogicalPoint{X: 150, Y: 150}
	windows := []core.WindowInfo{
		{ID: 1, OwnerPID: 999, OwnerName: "PinGo", Bounds: core.LogicalRect{X: 0, Y: 0, W: 500, H: 500}, IsOnScreen: true},
		{ID: 2, OwnerPID: 10, OwnerName: "Hidden", Bounds: core.LogicalRect{X: 0, Y: 0, W: 500, H: 500}, IsOnScreen: false},
		{ID: 3, OwnerPID: 11, OwnerName: "Desktop", Bounds: core.LogicalRect{X: 0, Y: 0, W: 500, H: 500}, Layer: -1, IsOnScreen: true},
		{ID: 4, OwnerPID: 12, OwnerName: "Safari", Title: "Docs", Bounds: core.LogicalRect{X: 50, Y: 50, W: 800, H: 600}, Layer: 0, IsOnScreen: true},
		{ID: 5, OwnerPID: 13, OwnerName: "Terminal", Bounds: core.LogicalRect{X: 0, Y: 0, W: 1000, H: 800}, Layer: 0, IsOnScreen: true},
	}
	elements := []core.UIElementInfo{
		{Role: "AXGroup", Title: "Container", Bounds: core.LogicalRect{X: 100, Y: 100, W: 300, H: 200}, Depth: 2},
		{Role: "AXButton", Title: "Submit", Bounds: core.LogicalRect{X: 140, Y: 140, W: 80, H: 30}, Depth: 4},
		{Role: "AXStaticText", Title: "Outside", Bounds: core.LogicalRect{X: 10, Y: 10, W: 20, H: 20}, Depth: 5},
		{Role: "AXToolbar", Title: "Empty", Bounds: core.LogicalRect{X: 150, Y: 150, W: 0, H: 20}, Depth: 1},
	}

	eng := NewSnapEngine(999) // Exclude PinGo's own PID.
	cur, ok := eng.Update(pt, windows, elements)
	if !ok {
		t.Fatal("expected initial snap target")
	}
	// Candidate 0 must be smallest containing element: AXButton ("Submit").
	if cur.Kind != SnapTargetElement || cur.Element.Title != "Submit" {
		t.Fatalf("expected AXButton Submit first, got %+v", cur)
	}

	cands := eng.Candidates()
	if len(cands) != 4 {
		t.Fatalf("expected 4 candidates (2 elements + 2 valid windows), got %d: %+v", len(cands), cands)
	}
	if cands[1].Element.Title != "Container" || cands[2].Window.ID != 4 || cands[3].Window.ID != 5 {
		t.Fatalf("unexpected candidate order: %+v", cands)
	}

	// Scroll wheel cycling forward through parent element -> frontmost window -> back window -> wrap around.
	t1, _ := eng.CycleTarget(1)
	if t1.Kind != SnapTargetElement || t1.Element.Title != "Container" {
		t.Fatalf("expected Container on +1 cycle, got %+v", t1)
	}
	t2, _ := eng.CycleTarget(1)
	if t2.Kind != SnapTargetWindow || t2.Window.ID != 4 {
		t.Fatalf("expected Safari window on +2 cycle, got %+v", t2)
	}
	t3, _ := eng.CycleTarget(1)
	if t3.Kind != SnapTargetWindow || t3.Window.ID != 5 {
		t.Fatalf("expected Terminal window on +3 cycle, got %+v", t3)
	}
	t4, _ := eng.CycleTarget(1)
	if t4.Kind != SnapTargetElement || t4.Element.Title != "Submit" {
		t.Fatalf("expected wrap around to Submit, got %+v", t4)
	}
	tBack, _ := eng.CycleTarget(-1)
	if tBack.Kind != SnapTargetWindow || tBack.Window.ID != 5 {
		t.Fatalf("expected -1 wrap to Terminal window, got %+v", tBack)
	}

	// Micro-movement within identical hierarchy preserves cycle index; moving away resets to 0.
	curSame, ok := eng.Update(core.LogicalPoint{X: 152, Y: 152}, windows, elements)
	if !ok || curSame.Kind != SnapTargetWindow || curSame.Window.ID != 5 {
		t.Fatalf("expected preserved cycle index on micro-movement, got %+v", curSame)
	}
	curMoved, ok := eng.Update(core.LogicalPoint{X: 15, Y: 15}, windows, elements)
	if !ok || curMoved.Kind != SnapTargetElement || curMoved.Element.Title != "Outside" {
		t.Fatalf("expected reset to Outside element on cursor move, got %+v", curMoved)
	}

	// Graceful fallback without AX elements (e.g., Accessibility permission denied).
	curWinOnly, ok := eng.Update(pt, windows, nil)
	if !ok || curWinOnly.Kind != SnapTargetWindow || curWinOnly.Window.ID != 4 {
		t.Fatalf("expected fallback to frontmost window Safari, got %+v", curWinOnly)
	}
}
