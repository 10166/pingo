package capture

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sync"
	"time"

	"github.com/10166/pingo/internal/core"
)

var (
	// ErrNoCapturer is returned when Coordinator has no ScreenCapturer configured.
	ErrNoCapturer = errors.New("capture: screen capturer is nil")
	// ErrNoDisplays is returned when no active displays are available.
	ErrNoDisplays = errors.New("capture: no active displays available")
)

// ActiveResult carries the active display's capture outcome as soon as it completes.
type ActiveResult struct {
	Display core.DisplayInfo
	Frame   *core.CapturedFrame
	Timing  *core.CaptureTiming
	Err     error
}

// CaptureBatch holds all frames and metadata collected during a multi-display capture.
type CaptureBatch struct {
	ActiveDisplay core.DisplayInfo
	ActiveFrame   *core.CapturedFrame
	ActiveTiming  *core.CaptureTiming
	Frames        map[core.DisplayID]*core.CapturedFrame
	Timings       map[core.DisplayID]*core.CaptureTiming
	Errors        map[core.DisplayID]error
	Windows       []core.WindowInfo
	WindowsErr    error
	Cursor        core.LogicalPoint
	Displays      []core.DisplayInfo

	releaseOnce sync.Once
}

// Release frees all captured frames in the batch. Safe to call multiple times.
func (b *CaptureBatch) Release() {
	if b == nil {
		return
	}
	b.releaseOnce.Do(func() {
		if b.ActiveFrame != nil {
			b.ActiveFrame.Release()
			b.ActiveFrame = nil
		}
		for id, f := range b.Frames {
			if f != nil {
				f.Release()
			}
			delete(b.Frames, id)
		}
	})
}

// CaptureSession exposes two-stage active-display-first parallel capture results.
// Callers can wait on ActiveReady() for the cursor's display while secondary displays
// and window enumeration complete concurrently, then call Wait() for the full batch.
type CaptureSession struct {
	activeCh chan ActiveResult
	doneCh   chan struct{}
	batch    *CaptureBatch
	err      error
}

// ActiveReady returns a channel that yields the active display capture result once.
func (s *CaptureSession) ActiveReady() <-chan ActiveResult {
	return s.activeCh
}

// Wait blocks until all display captures and window inspection finish and returns the batch.
func (s *CaptureSession) Wait() (*CaptureBatch, error) {
	<-s.doneCh
	return s.batch, s.err
}

// Coordinator orchestrates active-display-first multi-display capture, delayed capture,
// last-selection memory, and global <-> display-local coordinate transforms.
type Coordinator struct {
	capturer  core.ScreenCapturer
	inspector core.WindowInspector

	mu               sync.RWMutex
	lastSelection    core.LogicalRect
	hasLastSelection bool
}

// NewCoordinator constructs a Coordinator backed by capturer and optional inspector.
func NewCoordinator(capturer core.ScreenCapturer, inspector core.WindowInspector) *Coordinator {
	return &Coordinator{
		capturer:  capturer,
		inspector: inspector,
	}
}

// LastSelection returns the remembered logical selection rectangle, if any.
func (c *Coordinator) LastSelection() (core.LogicalRect, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if !c.hasLastSelection || c.lastSelection.Empty() {
		return core.LogicalRect{}, false
	}
	return c.lastSelection, true
}

// SetLastSelection stores a normalized logical selection rectangle for repeat-capture.
// Passing an empty rectangle clears the stored selection.
func (c *Coordinator) SetLastSelection(rect core.LogicalRect) {
	norm := normalizeRect(rect)
	c.mu.Lock()
	defer c.mu.Unlock()
	if norm.Empty() {
		c.lastSelection = core.LogicalRect{}
		c.hasLastSelection = false
		return
	}
	c.lastSelection = norm
	c.hasLastSelection = true
}

// ClearLastSelection clears the remembered selection rectangle.
func (c *Coordinator) ClearLastSelection() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.lastSelection = core.LogicalRect{}
	c.hasLastSelection = false
}

// StartCapture initiates an active-display-first parallel capture across all displays.
// The active display (resolved from CursorPosition + Displays) is dispatched first and
// delivers its result on session.ActiveReady() without waiting for secondary displays.
func (c *Coordinator) StartCapture(ctx context.Context) (*CaptureSession, error) {
	if c.capturer == nil {
		return nil, ErrNoCapturer
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	displays := c.capturer.Displays()
	if len(displays) == 0 {
		if err := c.capturer.RefreshDisplays(ctx); err != nil {
			return nil, fmt.Errorf("capture: refresh displays: %w", err)
		}
		displays = c.capturer.Displays()
	}
	if len(displays) == 0 {
		return nil, ErrNoDisplays
	}

	var cursor core.LogicalPoint
	if c.inspector != nil {
		cursor = c.inspector.CursorPosition()
	}

	active, ok := ResolveActiveDisplay(displays, cursor)
	if !ok {
		return nil, ErrNoDisplays
	}

	return c.start(ctx, displays, active, cursor, false)
}

// StartOverlay uses the controller's resolved display and window snapshot.
// The cursor can move between hotkey dispatch and the capture goroutine.
func (c *Coordinator) StartOverlay(ctx context.Context, displays []core.DisplayInfo, active core.DisplayInfo, cursor core.LogicalPoint) (*CaptureSession, error) {
	if len(displays) == 0 {
		return nil, ErrNoDisplays
	}
	return c.start(ctx, displays, active, cursor, true)
}

func (c *Coordinator) start(ctx context.Context, displays []core.DisplayInfo, active core.DisplayInfo, cursor core.LogicalPoint, overlay bool) (*CaptureSession, error) {
	secondaries := make([]core.DisplayInfo, 0, len(displays)-1)
	for _, d := range displays {
		if d.ID != active.ID {
			secondaries = append(secondaries, d)
		}
	}

	displaysCopy := make([]core.DisplayInfo, len(displays))
	copy(displaysCopy, displays)

	session := &CaptureSession{
		activeCh: make(chan ActiveResult, 1),
		doneCh:   make(chan struct{}),
	}

	type dispResult struct {
		id     core.DisplayID
		frame  *core.CapturedFrame
		timing *core.CaptureTiming
		err    error
	}

	resultsCh := make(chan dispResult, len(displays))
	var wg sync.WaitGroup

	// Dispatch active display capture immediately before secondary displays.
	activeStarted := make(chan struct{})
	wg.Add(1)
	go func(d core.DisplayInfo) {
		defer wg.Done()
		close(activeStarted)
		grab := c.capturer.CaptureDisplay
		if direct, ok := c.capturer.(interface {
			CaptureOverlay(context.Context, core.DisplayID) (*core.CapturedFrame, *core.CaptureTiming, error)
		}); ok && overlay {
			grab = direct.CaptureOverlay
		}
		frame, timing, err := grab(ctx, d.ID)
		ar := ActiveResult{
			Display: d,
			Frame:   frame,
			Timing:  timing,
			Err:     err,
		}
		session.activeCh <- ar
		close(session.activeCh)
		resultsCh <- dispResult{id: d.ID, frame: frame, timing: timing, err: err}
	}(active)

	// Wait for the active capture goroutine to begin running before launching secondaries.
	<-activeStarted

	for _, d := range secondaries {
		wg.Add(1)
		go func(disp core.DisplayInfo) {
			defer wg.Done()
			frame, timing, err := c.capturer.CaptureDisplay(ctx, disp.ID)
			resultsCh <- dispResult{id: disp.ID, frame: frame, timing: timing, err: err}
		}(d)
	}

	// Fetch visible windows concurrently if inspector is available.
	var winWg sync.WaitGroup
	var windows []core.WindowInfo
	var winErr error
	if c.inspector != nil && !overlay {
		winWg.Add(1)
		go func() {
			defer winWg.Done()
			windows, winErr = c.inspector.ListVisibleWindows()
		}()
	}

	go func() {
		wg.Wait()
		close(resultsCh)
		winWg.Wait()

		batch := &CaptureBatch{
			ActiveDisplay: active,
			Frames:        make(map[core.DisplayID]*core.CapturedFrame, len(displaysCopy)),
			Timings:       make(map[core.DisplayID]*core.CaptureTiming, len(displaysCopy)),
			Errors:        make(map[core.DisplayID]error),
			Windows:       windows,
			WindowsErr:    winErr,
			Cursor:        cursor,
			Displays:      displaysCopy,
		}

		var activeErr error
		for res := range resultsCh {
			if res.err != nil {
				batch.Errors[res.id] = res.err
				if res.id == active.ID {
					activeErr = res.err
				}
				continue
			}
			batch.Frames[res.id] = res.frame
			if res.timing != nil {
				batch.Timings[res.id] = res.timing
			}
			if res.id == active.ID {
				batch.ActiveFrame = res.frame
				batch.ActiveTiming = res.timing
			}
		}

		session.batch = batch
		session.err = activeErr
		close(session.doneCh)
	}()

	return session, nil
}

// CaptureAll captures the active display first and concurrently captures all secondary
// displays, returning once the full batch completes.
func (c *Coordinator) CaptureAll(ctx context.Context) (*CaptureBatch, error) {
	session, err := c.StartCapture(ctx)
	if err != nil {
		return nil, err
	}
	return session.Wait()
}

// CaptureActiveFirst starts parallel capture of all displays, invokes onActive as soon
// as the active display completes (without waiting for slower secondary displays), and
// returns the completed batch.
func (c *Coordinator) CaptureActiveFirst(
	ctx context.Context,
	onActive func(ActiveResult),
) (*CaptureBatch, error) {
	session, err := c.StartCapture(ctx)
	if err != nil {
		return nil, err
	}
	ar := <-session.ActiveReady()
	if onActive != nil {
		onActive(ar)
	}
	return session.Wait()
}

// CaptureAfterDelay waits for delay (commonly 3s or 5s) while invoking onTick every second
// (starting immediately with the full delay), then executes CaptureAll. Cancelling ctx
// aborts the countdown cleanly and returns ctx.Err().
func (c *Coordinator) CaptureAfterDelay(
	ctx context.Context,
	delay time.Duration,
	onTick func(remaining time.Duration),
) (*CaptureBatch, error) {
	return c.CaptureAfterDelayWithInterval(ctx, delay, time.Second, onTick)
}

// CaptureAfterDelayWithInterval behaves like CaptureAfterDelay with a configurable tick interval.
func (c *Coordinator) CaptureAfterDelayWithInterval(
	ctx context.Context,
	delay time.Duration,
	tickInterval time.Duration,
	onTick func(remaining time.Duration),
) (*CaptureBatch, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if delay > 0 {
		if tickInterval <= 0 {
			tickInterval = time.Second
		}
		if onTick != nil {
			onTick(delay)
		}

		deadline := time.Now().Add(delay)
		ticker := time.NewTicker(tickInterval)
		defer ticker.Stop()

		timer := time.NewTimer(delay)
		defer timer.Stop()

	waitLoop:
		for {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-timer.C:
				if onTick != nil {
					onTick(0)
				}
				break waitLoop
			case now := <-ticker.C:
				rem := deadline.Sub(now)
				if rem < 0 {
					rem = 0
				}
				if onTick != nil {
					onTick(rem)
				}
				if rem == 0 {
					break waitLoop
				}
			}
		}
	}

	return c.CaptureAll(ctx)
}

// DisplayAtPoint returns the display whose logical bounds contain pt.
// If multiple displays overlap, the primary display is preferred.
func DisplayAtPoint(displays []core.DisplayInfo, pt core.LogicalPoint) (core.DisplayInfo, bool) {
	var found core.DisplayInfo
	hasFound := false
	for _, d := range displays {
		if d.Bounds.Contains(pt) {
			if d.IsPrimary || !hasFound {
				found = d
				hasFound = true
				if d.IsPrimary {
					return found, true
				}
			}
		}
	}
	return found, hasFound
}

// NearestDisplay returns the display containing pt, or the display with the shortest
// distance from pt to its logical bounds.
func NearestDisplay(displays []core.DisplayInfo, pt core.LogicalPoint) (core.DisplayInfo, bool) {
	if len(displays) == 0 {
		return core.DisplayInfo{}, false
	}
	if d, ok := DisplayAtPoint(displays, pt); ok {
		return d, true
	}

	best := displays[0]
	bestDist := pointRectDistSq(pt, best.Bounds)
	for _, d := range displays[1:] {
		dist := pointRectDistSq(pt, d.Bounds)
		if dist < bestDist || (dist == bestDist && d.IsPrimary) {
			best = d
			bestDist = dist
		}
	}
	return best, true
}

// ResolveActiveDisplay determines the active display for a cursor position, falling back
// to nearest display, then primary display, then the first display in the slice.
func ResolveActiveDisplay(displays []core.DisplayInfo, cursor core.LogicalPoint) (core.DisplayInfo, bool) {
	if len(displays) == 0 {
		return core.DisplayInfo{}, false
	}
	if d, ok := DisplayAtPoint(displays, cursor); ok {
		return d, true
	}
	if d, ok := NearestDisplay(displays, cursor); ok {
		return d, true
	}
	for _, d := range displays {
		if d.IsPrimary {
			return d, true
		}
	}
	return displays[0], true
}

// LogicalToDisplayLocal converts a global logical rectangle into display-local logical coordinates.
func LogicalToDisplayLocal(display core.DisplayInfo, rect core.LogicalRect) core.LogicalRect {
	return core.LogicalRect{
		X: rect.X - display.Bounds.X,
		Y: rect.Y - display.Bounds.Y,
		W: rect.W,
		H: rect.H,
	}
}

// DisplayLocalToLogical converts a display-local logical rectangle into global logical coordinates.
func DisplayLocalToLogical(display core.DisplayInfo, local core.LogicalRect) core.LogicalRect {
	return core.LogicalRect{
		X: local.X + display.Bounds.X,
		Y: local.Y + display.Bounds.Y,
		W: local.W,
		H: local.H,
	}
}

// LogicalPointToDisplayLocal converts a global logical point into display-local logical coordinates.
func LogicalPointToDisplayLocal(display core.DisplayInfo, pt core.LogicalPoint) core.LogicalPoint {
	return core.LogicalPoint{
		X: pt.X - display.Bounds.X,
		Y: pt.Y - display.Bounds.Y,
	}
}

// DisplayLocalPointToLogical converts a display-local logical point into global logical coordinates.
func DisplayLocalPointToLogical(display core.DisplayInfo, local core.LogicalPoint) core.LogicalPoint {
	return core.LogicalPoint{
		X: local.X + display.Bounds.X,
		Y: local.Y + display.Bounds.Y,
	}
}

// LogicalToDisplayPhysical converts a global logical rectangle into display-local physical pixels
// using display.Scale (defaulting to 1.0 when <= 0).
func LogicalToDisplayPhysical(display core.DisplayInfo, rect core.LogicalRect) core.PhysicalRect {
	local := LogicalToDisplayLocal(display, rect)
	p := local.ToPhysical(effectiveScale(display.Scale))
	// Fractional DPI can round the logical desktop size down or up. Anchor
	// each touching edge to the actual pixel extent, including partial crops.
	if rect.W > 0 && display.PhysicalSize.W > 0 && rect.Right() == display.Bounds.Right() {
		p.W = max(0, display.PhysicalSize.W-p.X)
	}
	if rect.H > 0 && display.PhysicalSize.H > 0 && rect.Bottom() == display.Bounds.Bottom() {
		p.H = max(0, display.PhysicalSize.H-p.Y)
	}
	return p
}

// DisplayPhysicalToLogical converts a display-local physical pixel rectangle into global logical coordinates.
func DisplayPhysicalToLogical(display core.DisplayInfo, phys core.PhysicalRect) core.LogicalRect {
	local := phys.ToLogical(effectiveScale(display.Scale))
	return DisplayLocalToLogical(display, local)
}

// LogicalPointToDisplayPhysical converts a global logical point into a display-local physical pixel index.
func LogicalPointToDisplayPhysical(display core.DisplayInfo, pt core.LogicalPoint) core.PhysicalPoint {
	scale := effectiveScale(display.Scale)
	lx := pt.X - display.Bounds.X
	ly := pt.Y - display.Bounds.Y
	return core.PhysicalPoint{
		X: int(math.Floor(lx*scale + 1e-9)),
		Y: int(math.Floor(ly*scale + 1e-9)),
	}
}

// ClampRectToBounds clamps rect so it lies strictly within bounds.
func ClampRectToBounds(rect, bounds core.LogicalRect) core.LogicalRect {
	if bounds.Empty() || rect.Empty() {
		return core.LogicalRect{}
	}
	return rect.Intersect(bounds)
}

func effectiveScale(scale float64) float64 {
	if scale <= 0 {
		return 1.0
	}
	return scale
}

func pointRectDistSq(pt core.LogicalPoint, r core.LogicalRect) float64 {
	if r.Empty() {
		dx := pt.X - r.X
		dy := pt.Y - r.Y
		return dx*dx + dy*dy
	}
	cx := math.Max(r.X, math.Min(pt.X, r.Right()))
	cy := math.Max(r.Y, math.Min(pt.Y, r.Bottom()))
	dx := pt.X - cx
	dy := pt.Y - cy
	return dx*dx + dy*dy
}

func normalizeRect(r core.LogicalRect) core.LogicalRect {
	if r.W < 0 {
		r.X += r.W
		r.W = -r.W
	}
	if r.H < 0 {
		r.Y += r.H
		r.H = -r.H
	}
	return r
}
