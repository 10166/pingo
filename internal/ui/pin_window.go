package ui

import (
	"context"
	"fmt"
	"image"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/10166/pingo/internal/core"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// PinItemState holds runtime UI & GPU state for a single floating Pixel Pin window.
type PinItemState struct {
	Spec           core.PinSpec
	restoreImage   func() *image.NRGBA
	BaseSize       core.LogicalSize
	Bitmap         *ui.Bitmap
	win            *mygo.Window
	desktop        core.LogicalRect
	collapseOffset core.LogicalPoint
	ShowBadge      bool
	BadgeText      string
	BadgeSeq       uint64
	Dragging       bool
	DragStartX     float64
	DragStartY     float64

	// On-demand In-Pin Live Text OCR state (never pre-run on creation).
	OCRResult       *core.OCRResult
	OCRLoading      bool
	OCRSeq          uint64
	cancelOCR       context.CancelFunc
	OCRActive       bool
	OCRSelecting    bool
	OCRDragStart    core.LogicalPoint
	OCRDragEnd      core.LogicalPoint
	OCRHighlights   []core.NormalizedRect
	OCRSelectedText string

	// ver counts state changes, which the floating parts of the view follow;
	// see Touch. canvas is the layer that draws the pin.
	ver    *ui.Signal[uint64]
	cursor *ui.Signal[s.CursorShape]
	canvas ui.Element
	// uiCtx is the window's context, taken as PinView is made: the shortcuts,
	// the menu items and the posted results run outside the window's handlers
	// too, where ui.Current panics.
	uiCtx *ui.Context
}

// Touch marks the pin's state changed: the canvas paints again and the parts
// that follow the state (badge, OCR pills, cursor) update. Run it on the UI
// thread, after any change to what the pin shows.
func (st *PinItemState) Touch() {
	if st == nil || st.ver == nil {
		return
	}
	st.canvas.Repaint()
	st.cursor.Set(pinCursor(st))
	st.ver.Update(func(v uint64) uint64 { return v + 1 })
}

// pinCursor is the pointer's shape over the pin: text while the OCR selection is on.
func pinCursor(st *PinItemState) s.CursorShape {
	if st != nil && st.OCRActive {
		return s.CursorText
	}
	return s.CursorMove
}

func (st *PinItemState) stopOCR() {
	if st.cancelOCR != nil {
		st.cancelOCR()
		st.cancelOCR = nil
	}
	st.OCRSeq++
	st.OCRLoading = false
}

// Release frees the pin's bitmap pixel/GPU backing immediately.
func (st *PinItemState) Release() {
	if st == nil {
		return
	}
	st.stopOCR()
	st.BadgeSeq++
	if st.Bitmap != nil {
		st.Bitmap.ReleasePixels()
		st.Bitmap = nil
	}
	st.Spec.Image = nil
	st.restoreImage = nil
	st.OCRResult = nil
	st.OCRHighlights = nil
}

// NewPinItemState constructs a PinItemState from a core.PinSpec.
func NewPinItemState(spec core.PinSpec) *PinItemState {
	if spec.Scale <= 0 {
		spec.Scale = 1.0
	}
	if spec.Opacity <= 0 {
		spec.Opacity = 1.0
	}
	baseW := spec.ScreenRect.W
	baseH := spec.ScreenRect.H
	if baseW <= 0 || baseH <= 0 {
		switch spec.ContentType {
		case core.PinImage:
			if spec.Image != nil {
				b := spec.Image.Bounds()
				baseW = float64(b.Dx()) / 2.0
				baseH = float64(b.Dy()) / 2.0
			}
			if baseW <= 0 {
				baseW, baseH = 240, 160
			}
		case core.PinColor:
			baseW, baseH = 210, 124
		default:
			baseW, baseH = 280, 160
		}
		spec.ScreenRect.W = baseW
		spec.ScreenRect.H = baseH
	}
	var bmp *ui.Bitmap
	if spec.ContentType == core.PinImage && spec.Image != nil {
		bmp = bitmapFromPixels(spec.Image)
	}
	st := &PinItemState{
		Spec:     spec,
		BaseSize: core.LogicalSize{W: baseW / spec.Scale, H: baseH / spec.Scale},
		Bitmap:   bmp,
		ver:      ui.NewSignal(uint64(0)),
		cursor:   ui.NewSignal(s.CursorMove),
	}
	st.cursor.Set(pinCursor(st))
	return st
}

// PinManager owns all active floating Pixel Pin windows.
type PinManager struct {
	mu      sync.Mutex
	pins    map[string]*PinItemState
	order   []string
	actions PinActions
	hidden  bool
}

// NewPinManager creates a PinManager with the given action callbacks.
func NewPinManager(actions PinActions) *PinManager {
	return &PinManager{
		pins:    make(map[string]*PinItemState),
		actions: actions,
	}
}

// SetActions updates PinActions callbacks.
func (pm *PinManager) SetActions(actions PinActions) {
	pm.mu.Lock()
	defer pm.mu.Unlock()
	pm.actions = actions
}

// CreatePin opens a frameless transparent always-on-top Panel window for spec.
func (pm *PinManager) CreatePin(spec core.PinSpec) (*PinItemState, error) {
	st := NewPinItemState(spec)

	pm.mu.Lock()
	if old, ok := pm.pins[spec.ID]; ok {
		pm.mu.Unlock()
		pm.ClosePin(old.Spec.ID)
		pm.mu.Lock()
	}
	actions := pm.actions
	hidden := pm.hidden
	pm.pins[spec.ID] = st
	pm.order = append(pm.order, spec.ID)
	pm.mu.Unlock()

	if !mygo.App.IsReady() {
		return st, nil
	}

	st.desktop = pinDesktop()
	bounds := pinViewport(st)
	win := mygo.NewWindow(mygo.WindowOptions{
		Title:     "PinGo Pin " + spec.ID,
		X:         int(math.Round(bounds.X)),
		Y:         int(math.Round(bounds.Y)),
		Width:     max(1, int(math.Round(bounds.W))),
		Height:    max(1, int(math.Round(bounds.H))),
		Frameless: true,
		// The pin owns its aspect ratio, including during native resizing.
		DisableResize:     true,
		Transparent:       true,
		Panel:             true,
		Hidden:            hidden,
		Opacity:           spec.Opacity,
		IgnoreMouseEvents: spec.ClickThrough,
		Content: ui.View(func() {
			c := ui.Current()
			c.SetTheme(PinGoDarkTheme())
			PinView(st, actions, func() {
				pm.ClosePin(st.Spec.ID)
			})
		}),
	})
	excludeFromCapture(win)
	win.SetAlwaysOnTop(true)
	win.SetVisibleOnAllWorkspaces(true)
	win.SetHasShadow(spec.HasShadow)
	win.SetOpacity(spec.Opacity)
	win.SetIgnoreMouseEvents(spec.ClickThrough)

	id := spec.ID
	win.OnClosed(func() {
		pm.ClosePin(id)
	})

	st.win = win
	configurePinPanel(st)
	win.OnClosed(mygo.Screen.OnDisplaysChanged(func() {
		st.desktop = pinDesktop()
		syncPinWindowBounds(st)
		st.Touch()
	}))
	alignPinPixels(st)
	if !hidden {
		win.ShowInactive()
	}
	return st, nil
}

// ClosePin immediately releases pixel/GPU memory and destroys the window.
func (pm *PinManager) ClosePin(id string) {
	pm.mu.Lock()
	st, ok := pm.pins[id]
	if ok {
		delete(pm.pins, id)
		filtered := pm.order[:0]
		for _, oid := range pm.order {
			if oid != id {
				filtered = append(filtered, oid)
			}
		}
		pm.order = filtered
	}
	actions := pm.actions
	pm.mu.Unlock()

	if !ok || st == nil {
		return
	}
	win := st.win
	st.win = nil
	runOnUI(func() {
		st.Release()
		if win != nil && !win.IsDestroyed() {
			win.Hide()
			win.Destroy()
		}
	})
	if actions.OnClosed != nil {
		actions.OnClosed(id)
	}
}

// CloseAll closes and frees every active pin window.
func (pm *PinManager) CloseAll() {
	pm.mu.Lock()
	ids := append([]string(nil), pm.order...)
	pm.mu.Unlock()
	for _, id := range ids {
		pm.ClosePin(id)
	}
}

// ToggleAllVisible hides or restores all active pins (Control+Shift+H).
func (pm *PinManager) ToggleAllVisible() bool {
	pm.mu.Lock()
	pm.hidden = !pm.hidden
	hidden := pm.hidden
	list := make([]*PinItemState, 0, len(pm.pins))
	for _, st := range pm.pins {
		list = append(list, st)
	}
	pm.mu.Unlock()

	for _, st := range list {
		if st.win == nil || st.win.IsDestroyed() {
			continue
		}
		if hidden {
			st.win.Hide()
		} else {
			st.win.ShowInactive()
		}
	}
	return !hidden
}

// ClearAllClickThrough disables mouse click-through on all pins (Control+Shift+P).
func (pm *PinManager) ClearAllClickThrough() int {
	pm.mu.Lock()
	list := make([]*PinItemState, 0, len(pm.pins))
	for _, st := range pm.pins {
		list = append(list, st)
	}
	pm.mu.Unlock()

	cleared := 0
	for _, st := range list {
		if st.Spec.ClickThrough {
			st.Spec.ClickThrough = false
			cleared++
			if st.win != nil && !st.win.IsDestroyed() {
				st.win.SetIgnoreMouseEvents(false)
			}
			st.Touch()
		}
	}
	return cleared
}

// Count returns the number of active pin windows.
func (pm *PinManager) Count() int {
	pm.mu.Lock()
	defer pm.mu.Unlock()
	return len(pm.pins)
}

// PinView renders a floating Pixel Pin (image, text note, or HEX color card), collapsed thumbnail,
// zoom/opacity badge, in-pin OCR selection overlay, and full context menu.
// The view is made once: the canvas repaints through st.Touch, and the floating
// parts follow the signals that Touch bumps.
func PinView(st *PinItemState, actions PinActions, onClose func()) {
	c := ui.Current()
	if st == nil {
		return
	}
	st.uiCtx = c
	compactPin(st)
	c.Root().Style(s.Background(s.Transparent))

	// Keyboard zoom anchors at the center of the visible window.
	winSize := func() (w, h float32) {
		size := c.Size().Get()
		w, h = size.Width, size.Height
		if w <= 0 || h <= 0 {
			b := pinViewport(st)
			w, h = float32(b.W), float32(b.H)
		}
		if w <= 0 {
			w = 240
		}
		if h <= 0 {
			h = 160
		}
		return w, h
	}
	copyOCRText := func(text, toast string) {
		c.WriteClipboard(text)
		if actions.OnCopyText != nil {
			actions.OnCopyText(text)
		}
		c.Toast(toast)
	}

	// Shortcuts for Pin Window: Esc / Cmd+W closes, Cmd+O toggles live OCR, Cmd+C copies OCR text.
	ui.Shortcut(0, ui.KeyEscape, func() {
		if st.OCRLoading {
			st.stopOCR()
			st.Touch()
			return
		}
		if st.OCRActive {
			st.OCRActive = false
			st.OCRHighlights = nil
			st.OCRSelectedText = ""
			st.Touch()
			return
		}
		if onClose != nil {
			onClose()
		}
	})
	ui.Shortcut(PrimaryMod(), ui.KeyW, func() {
		if onClose != nil {
			onClose()
		}
	})
	ui.Shortcut(PrimaryMod(), ui.KeyO, func() {
		triggerPinOCR(st, actions)
	})
	zoomTo := func(scale float64) {
		if st.Spec.Collapsed {
			return
		}
		w, h := winSize()
		applyCursorCenteredZoom(st, scale, core.LogicalPoint{X: float64(w) / 2, Y: float64(h) / 2})
	}
	ui.Shortcut(PrimaryMod(), ui.KeyEqual, func() { zoomTo(st.Spec.Scale * 1.08) })
	ui.Shortcut(PrimaryMod()|ui.Shift, ui.KeyEqual, func() { zoomTo(st.Spec.Scale * 1.08) })
	ui.Shortcut(PrimaryMod(), ui.KeyMinus, func() { zoomTo(st.Spec.Scale / 1.08) })
	ui.Shortcut(PrimaryMod(), ui.Key0, func() { zoomTo(1.0) })
	ui.Shortcut(PrimaryMod(), ui.KeyC, func() {
		if st.OCRActive && st.OCRSelectedText != "" {
			copyOCRText(st.OCRSelectedText, "已复制贴图文字")
			return
		}
		if actions.OnCopyImage != nil {
			actions.OnCopyImage(st.imageSpec())
			c.Toast("已复制贴图图像")
		}
	})

	root := ui.Box().
		Style(s.Width(s.Fill), s.Height(s.Fill)).
		Focusable().
		ContextMenu(func(m *ui.Menu) {
			buildPinContextMenu(m, st, actions, onClose)
		})

	root.Children(func() {
		canvas := ui.Box().
			Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Width(s.Fill), s.Height(s.Fill), s.Cursor(st.cursor)).
			OnPointer(func(ev ui.PointerEvent) { handlePinPointer(st, actions, ev) }).
			OnPinch(func(p ui.Pinch) { handlePinPinch(st, p) }).
			OnScroll(func(ev ui.ScrollEvent) bool {
				return handlePinScroll(st, ev, core.LogicalPoint{X: float64(ev.X), Y: float64(ev.Y)})
			}).
			Draw(func(p *ui.Painter, r ui.Rect) {
				drawPinContent(p, st, r)
			})
		st.canvas = canvas

		// Zoom / Opacity corner badge
		ui.Show(func() bool { st.ver.Get(); return st.ShowBadge && st.BadgeText != "" }, func() {
			ui.Box().
				Style(s.Position(s.Absolute), s.Left(8), s.Top(8), s.Padding(3, 8), s.Radius(6), s.Background(ThemeTokens.SurfaceGlass), s.BorderWidth(1), s.BorderColor(ThemeTokens.BorderSubtle)).
				Children(func() {
					ui.Text(func() string {
						st.ver.Get()
						return st.BadgeText
					}).Style(s.FontSize(11), s.FontWeight(600), s.TextColor(ThemeTokens.TextPrimary))
				})
		})

		// Async OCR loading mini pill at top-right
		ui.Show(func() bool { st.ver.Get(); return st.OCRLoading && !st.Spec.Collapsed }, func() {
			ui.Row().
				Style(s.Position(s.Absolute), s.Right(8), s.Top(8), s.Padding(3, 8), s.Radius(6), s.Background(ThemeTokens.SurfaceGlass), s.BorderWidth(1), s.BorderColor(ThemeTokens.Accent)).
				Children(func() {
					ui.Text(func() string {
						if actions.PreparingOCR != nil && actions.PreparingOCR.Get() {
							return "正在准备识别模型"
						}
						return "识别中..."
					}).Style(s.FontSize(10.5), s.FontWeight(600), s.TextColor(ThemeTokens.Accent))
				})
		})

		// Active OCR mode mini pill at top-right
		ui.Show(func() bool { st.ver.Get(); return st.OCRActive && !st.Spec.Collapsed }, func() {
			ui.Row().
				Style(s.Position(s.Absolute), s.Right(8), s.Top(8), s.Gap(4), s.Padding(3, 7), s.Radius(6), s.Background(ThemeTokens.SurfaceGlass), s.BorderWidth(1), s.BorderColor(ThemeTokens.OCRHighlightBorder)).
				Children(func() {
					ui.Text("划词 OCR").Style(s.FontSize(10.5), s.FontWeight(600), s.TextColor(ThemeTokens.Accent))
					ui.Show(func() bool { st.ver.Get(); return st.OCRSelectedText != "" }, func() {
						ui.ButtonBase().
							Style(s.Padding(1, 5), s.Radius(4), s.Background(ThemeTokens.Accent)).
							OnClick(func() {
								copyOCRText(st.OCRSelectedText, "已复制选中文字")
							}).
							Children(func() {
								ui.Text("复制").Style(s.FontSize(10), s.TextColor(s.RGB(255, 255, 255)))
							})
					})
				})
		})
	})
}

// handlePinPointer runs the press, drag and release logic of the pin canvas: a
// double click collapses or restores it, a press in the OCR mode selects text,
// and otherwise a drag moves the window.
func handlePinPointer(st *PinItemState, actions PinActions, ev ui.PointerEvent) {
	local := core.LogicalPoint{X: float64(ev.X), Y: float64(ev.Y)}
	pt := pinContentPoint(st, local)

	switch ev.Kind {
	case ui.PointerPress:
		if ev.Button != 0 {
			return
		}
		if ev.Clicks >= 2 {
			if st.Spec.Collapsed {
				st.Spec.ScreenRect.X -= st.collapseOffset.X
				st.Spec.ScreenRect.Y -= st.collapseOffset.Y
			} else {
				v := pinViewport(st)
				st.collapseOffset = core.LogicalPoint{X: v.X - st.Spec.ScreenRect.X, Y: v.Y - st.Spec.ScreenRect.Y}
				st.Spec.ScreenRect.X, st.Spec.ScreenRect.Y = v.X, v.Y
			}
			st.Spec.Collapsed = !st.Spec.Collapsed
			syncPinWindowBounds(st)
			st.Touch()
			return
		}
		if st.OCRActive && !st.Spec.Collapsed {
			st.OCRSelecting = true
			st.OCRDragStart = pt
			st.OCRDragEnd = pt
			b := effectivePinBounds(st)
			updatePinOCRSelection(st, actions, core.LogicalSize{W: b.W, H: b.H})
			st.Touch()
			return
		}
		st.Dragging = true
		st.DragStartX = pt.X
		st.DragStartY = pt.Y
	case ui.PointerMove:
		if st.OCRSelecting {
			st.OCRDragEnd = pt
			b := effectivePinBounds(st)
			updatePinOCRSelection(st, actions, core.LogicalSize{W: b.W, H: b.H})
			st.Touch()
			return
		}
		if st.Dragging {
			st.Spec.ScreenRect.X += pt.X - st.DragStartX
			st.Spec.ScreenRect.Y += pt.Y - st.DragStartY
			if st.win != nil && !st.win.IsDestroyed() {
				v := pinViewport(st)
				st.win.SetPosition(int(math.Round(v.X)), int(math.Round(v.Y)))
				alignPinPixels(st)
			}
			// A large image may slide inside a stationary native window.
			if pt != pinContentPoint(st, local) {
				st.canvas.Repaint()
			}
		}
	case ui.PointerRelease, ui.PointerCancel:
		st.Dragging = false
		st.OCRSelecting = false
	}
}

// handlePinPinch zooms the pin by a trackpad pinch around the fingers.
func handlePinPinch(st *PinItemState, p ui.Pinch) {
	if st.Spec.Collapsed || st.Spec.ClickThrough {
		return
	}
	scale := float64(p.Scale)
	if scale <= 0 || math.IsNaN(scale) || math.IsInf(scale, 0) {
		return
	}
	if math.Abs(scale-1.0) < 1e-4 {
		return
	}
	applyCursorCenteredZoom(st, st.Spec.Scale*clampFloat(scale, 0.50, 2.00), core.LogicalPoint{X: float64(p.X), Y: float64(p.Y)})
}

// handlePinScroll zooms the pin around the pointer with the wheel, and adjusts
// its opacity (10%..100%) with Option + Wheel.
func handlePinScroll(st *PinItemState, ev ui.ScrollEvent, pt core.LogicalPoint) bool {
	if st.Spec.Collapsed {
		return false
	}
	if ev.Momentum {
		return true
	}
	if ev.Mods&ui.Alt != 0 {
		delta := -float64(ev.DY) * 0.004
		if !ev.Precise {
			delta = -float64(ev.DY) * 0.00125
		}
		st.Spec.Opacity = clampFloat(st.Spec.Opacity+delta, 0.10, 1.0)
		st.ShowBadge = true
		st.BadgeText = fmt.Sprintf("透明度 %d%%", int(math.Round(st.Spec.Opacity*100)))
		schedulePinBadgeHide(st)
		if st.win != nil && !st.win.IsDestroyed() {
			st.win.SetOpacity(st.Spec.Opacity)
		}
		st.Touch()
		return true
	}

	if ev.DY == 0 {
		return true
	}

	// Stepless continuous cursor-centered zoom (10%..500%) with zero fixed gear snapping.
	var factor float64
	if ev.Precise {
		factor = math.Exp(clampFloat(-float64(ev.DY)*0.003, -0.30, 0.30))
	} else {
		factor = math.Exp(clampFloat(-float64(ev.DY)*0.0012, -0.25, 0.25))
	}
	applyCursorCenteredZoom(st, st.Spec.Scale*factor, pt)
	return true
}

// applyCursorCenteredZoom scales the pin between 10% and 500% while anchoring cursor point pt.
func applyCursorCenteredZoom(st *PinItemState, newScale float64, cursorLocal core.LogicalPoint) {
	oldScale := st.Spec.Scale
	if oldScale <= 0 {
		oldScale = 1.0
	}
	newScale = clampFloat(newScale, 0.10, 5.00)
	if math.Abs(newScale-oldScale) < 1e-4 {
		st.ShowBadge = true
		st.BadgeText = fmt.Sprintf("%d%%", int(math.Round(newScale*100)))
		schedulePinBadgeHide(st)
		st.Touch()
		return
	}
	cursorLocal = pinContentPoint(st, cursorLocal)
	oldBounds := effectivePinBounds(st)
	st.Spec.Scale = newScale
	st.Spec.ScreenRect.W = st.BaseSize.W * newScale
	st.Spec.ScreenRect.H = st.BaseSize.H * newScale
	newBounds := effectivePinBounds(st)
	ratioX := newBounds.W / oldBounds.W
	ratioY := newBounds.H / oldBounds.H
	st.Spec.ScreenRect.X += cursorLocal.X * (1.0 - ratioX)
	st.Spec.ScreenRect.Y += cursorLocal.Y * (1.0 - ratioY)
	st.ShowBadge = true
	st.BadgeText = fmt.Sprintf("%d%%", int(math.Round(newScale*100)))
	syncPinWindowBounds(st)
	schedulePinBadgeHide(st)
	st.Touch()
}

func schedulePinBadgeHide(st *PinItemState) {
	if st == nil || !mygo.App.IsReady() {
		return
	}
	st.BadgeSeq++
	seq := st.BadgeSeq
	time.AfterFunc(1200*time.Millisecond, func() {
		runOnUI(func() {
			if st.BadgeSeq != seq {
				return
			}
			st.ShowBadge = false
			st.Touch()
		})
	})
}

func syncPinWindowBounds(st *PinItemState) {
	if st.win == nil || st.win.IsDestroyed() {
		return
	}
	b := pinViewport(st)
	st.win.SetBounds(mygo.Rectangle{
		X:      int(math.Round(b.X)),
		Y:      int(math.Round(b.Y)),
		Width:  max(1, int(math.Round(b.W))),
		Height: max(1, int(math.Round(b.H))),
	})
	alignPinPixels(st)
}

func pinDesktop() (desktop core.LogicalRect) {
	for _, d := range mygo.Screen.Displays() {
		b := d.Bounds
		desktop = desktop.Union(core.LogicalRect{X: float64(b.X), Y: float64(b.Y), W: float64(b.Width), H: float64(b.Height)})
	}
	return desktop
}

// Keep a desktop-sized backing surface for very large pins. Slide it over
// the full image so it always covers the visible pixels, even on monitors
// with negative origins. Zoom never changes to fit the surface.
func pinViewport(st *PinItemState) core.LogicalRect {
	b, d := effectivePinBounds(st), st.desktop
	if d.Empty() || st.Spec.Collapsed || st.Spec.ContentType != core.PinImage {
		return b
	}
	if b.W > d.W {
		b.X = clampFloat(d.X, b.X, b.Right()-d.W)
		b.W = d.W
	}
	if b.H > d.H {
		b.Y = clampFloat(d.Y, b.Y, b.Bottom()-d.H)
		b.H = d.H
	}
	return b
}

func pinContentPoint(st *PinItemState, local core.LogicalPoint) core.LogicalPoint {
	v := pinViewport(st)
	local.X += v.X - st.Spec.ScreenRect.X
	local.Y += v.Y - st.Spec.ScreenRect.Y
	return local
}

func effectivePinBounds(st *PinItemState) core.LogicalRect {
	if st.Spec.Collapsed {
		return core.LogicalRect{
			X: st.Spec.ScreenRect.X,
			Y: st.Spec.ScreenRect.Y,
			W: 56,
			H: 56,
		}
	}
	w := st.Spec.ScreenRect.W
	h := st.Spec.ScreenRect.H
	if st.Spec.RotationDeg%180 != 0 {
		w, h = h, w
	}
	if st.Spec.ContentType != core.PinImage {
		w, h = maxFloat(24, w), maxFloat(24, h)
	}
	return core.LogicalRect{X: st.Spec.ScreenRect.X, Y: st.Spec.ScreenRect.Y, W: w, H: h}
}

func rotatePin(st *PinItemState, degrees int) {
	v := pinViewport(st)
	st.Spec.RotationDeg = (st.Spec.RotationDeg + degrees) % 360
	b := effectivePinBounds(st)
	st.Spec.ScreenRect.X = v.X + (v.W-b.W)/2
	st.Spec.ScreenRect.Y = v.Y + (v.H-b.H)/2
	syncPinWindowBounds(st)
	st.Touch()
}

func drawPinContent(p *ui.Painter, st *PinItemState, r ui.Rect) {
	if st.Spec.Collapsed {
		p.Fill(r, ThemeTokens.SurfaceElevated, 12)
		if st.Bitmap != nil {
			inner := ui.Rect{X: 4, Y: 4, W: r.W - 8, H: r.H - 8}
			p.Clip(inner, 8, func() {
				p.Image(st.Bitmap, inner, ui.Cover)
			})
		} else if st.Spec.ContentType == core.PinColor && st.Spec.Color != nil {
			inner := ui.Rect{X: 6, Y: 6, W: r.W - 12, H: r.H - 12}
			p.Fill(inner, ToUIColor(*st.Spec.Color), 8)
		} else {
			drawText(p, 12, 18, "PIN", 12, ThemeTokens.TextPrimary)
		}
		p.Border(r, ThemeTokens.Accent, 1.5, 12)
		return
	}

	switch st.Spec.ContentType {
	case core.PinImage:
		if st.Bitmap != nil {
			b, v := effectivePinBounds(st), pinViewport(st)
			r = ui.Rect{X: r.X + float32(b.X-v.X), Y: r.Y + float32(b.Y-v.Y), W: float32(b.W), H: float32(b.H)}
			drawTransformedPinBitmap(p, st, r)
		} else {
			p.Fill(r, ThemeTokens.SurfaceCard, 6)
			drawText(p, 12, 12, "无图像数据", 12, ThemeTokens.TextMuted)
		}
	case core.PinText:
		p.Fill(r, ThemeTokens.SurfaceElevated, 10)
		p.Border(r, ThemeTokens.BorderBright, 1, 10)
		p.Clip(r, 10, func() {
			lines := strings.Split(st.Spec.Text, "\n")
			y := float32(12)
			for _, ln := range lines {
				if y > r.H-16 {
					break
				}
				drawText(p, 12, y, ln, 13, ThemeTokens.TextPrimary)
				y += 19
			}
		})
	case core.PinColor:
		col := core.ColorRGBA{R: 59, G: 130, B: 246, A: 255}
		if st.Spec.Color != nil {
			col = *st.Spec.Color
		}
		p.Fill(r, ThemeTokens.SurfaceElevated, 10)
		swatch := ui.Rect{X: 8, Y: 8, W: r.W - 16, H: maxFloat32(36, r.H-64)}
		p.Fill(swatch, ToUIColor(col), 7)
		p.Border(swatch, ThemeTokens.BorderBright, 1, 7)
		infoY := swatch.Y + swatch.H + 8
		drawText(p, 12, infoY, col.Hex(), 13, ThemeTokens.TextPrimary)
		drawText(p, 12, infoY+18, col.RGBString(), 11, ThemeTokens.TextSecondary)
		drawText(p, 12, infoY+33, col.HSLString(), 10.5, ThemeTokens.TextMuted)
		p.Border(r, ThemeTokens.BorderBright, 1, 10)
	}

	// Draw in-pin OCR selection highlight rectangles on top of content.
	if st.OCRActive && len(st.OCRHighlights) > 0 {
		for _, nb := range st.OCRHighlights {
			hr := ui.Rect{
				X: r.X + float32(nb.X)*r.W,
				Y: r.Y + float32(nb.Y)*r.H,
				W: float32(nb.W) * r.W,
				H: float32(nb.H) * r.H,
			}
			p.Fill(hr, ThemeTokens.OCRHighlight, 2)
			p.Border(hr, ThemeTokens.OCRHighlightBorder, 1, 2)
		}
	}

	// Subtle crisp border around pin.
	p.Border(r, ThemeTokens.BorderSubtle, 1, 2)
}

func drawTransformedPinBitmap(p *ui.Painter, st *PinItemState, r ui.Rect) {
	deg := ((st.Spec.RotationDeg % 360) + 360) % 360
	opts := ui.ImageOptions{FlipX: st.Spec.FlipH, FlipY: st.Spec.FlipV}
	bw, bh := st.Bitmap.Size()
	src := ui.Rect{W: float32(bw), H: float32(bh)}

	if deg == 0 {
		p.ImageRegion(st.Bitmap, src, r, opts)
		return
	}

	cx, cy := r.X+r.W/2, r.Y+r.H/2
	dstW, dstH := r.W, r.H
	if deg == 90 || deg == 270 {
		dstW, dstH = r.H, r.W
	}
	dst := ui.Rect{X: cx - dstW/2, Y: cy - dstH/2, W: dstW, H: dstH}
	p.Transform(ui.Rotation(float32(deg)).Around(cx, cy), func() {
		p.ImageRegion(st.Bitmap, src, dst, opts)
	})
}

// triggerPinOCR runs the pin's OCR, or leaves its selecting mode when it has a
// result.
func triggerPinOCR(st *PinItemState, actions PinActions) {
	win := st.uiCtx
	if win == nil || st.Spec.Collapsed || st.OCRLoading {
		return
	}
	if st.OCRResult != nil {
		st.OCRActive = !st.OCRActive
		st.Touch()
		return
	}
	if actions.OnOCR == nil {
		return
	}
	st.OCRSeq++
	seq := st.OCRSeq
	ctx, cancel := context.WithCancel(context.Background())
	st.cancelOCR = cancel
	spec := st.Spec
	restore := st.restoreImage

	applyResult := func(res *core.OCRResult, err error) {
		cancel()
		if st.OCRSeq != seq {
			return
		}
		st.cancelOCR = nil
		st.OCRLoading = false
		if err != nil {
			win.Toast("贴图 OCR 失败: " + err.Error())
			st.Touch()
			return
		}
		st.OCRResult = res
		st.OCRActive = true
		if res != nil && len(res.Blocks) > 0 {
			st.OCRHighlights = make([]core.NormalizedRect, 0, len(res.Blocks))
			for _, blk := range res.Blocks {
				st.OCRHighlights = append(st.OCRHighlights, blk.Box)
			}
			st.OCRSelectedText = res.FullText
		}
		st.Touch()
	}

	if mygo.App.IsReady() {
		st.OCRLoading = true
		st.Touch()
		go func() {
			if restore != nil {
				spec.Image = restore()
			}
			res, err := actions.OnOCR(ctx, spec)
			win.Post(func() {
				applyResult(res, err)
			})
		}()
		return
	}

	res, err := actions.OnOCR(ctx, spec)
	applyResult(res, err)
}

func updatePinOCRSelection(st *PinItemState, actions PinActions, size core.LogicalSize) {
	if st.OCRResult == nil {
		return
	}
	if actions.OnSelectText != nil {
		boxes, text := actions.OnSelectText(st.OCRResult, st.OCRDragStart, st.OCRDragEnd, size)
		st.OCRHighlights = boxes
		st.OCRSelectedText = text
		return
	}
	// Built-in fallback drag-selection hit-tester over OCRBlock boxes.
	if size.W <= 0 || size.H <= 0 {
		return
	}
	sel := normalizeRect(st.OCRDragStart, st.OCRDragEnd, core.LogicalRect{W: size.W, H: size.H})
	normSel := core.LogicalRect{
		X: sel.X / size.W,
		Y: sel.Y / size.H,
		W: sel.W / size.W,
		H: sel.H / size.H,
	}
	var boxes []core.NormalizedRect
	var parts []string
	for _, blk := range st.OCRResult.Blocks {
		br := core.LogicalRect{X: blk.Box.X, Y: blk.Box.Y, W: blk.Box.W, H: blk.Box.H}
		if !normSel.Intersect(br).Empty() {
			boxes = append(boxes, blk.Box)
			parts = append(parts, blk.Text)
		}
	}
	st.OCRHighlights = boxes
	st.OCRSelectedText = strings.Join(parts, "\n")
}

// buildPinContextMenu fills the pin's context menu. It runs each time the menu
// opens, so the items read the pin's state as it is then, and writes the
// clipboard through the window's context the view took.
func buildPinContextMenu(m *ui.Menu, st *PinItemState, actions PinActions, onClose func()) {
	win := st.uiCtx
	m.Item("复制图像").OnClick(func() {
		if actions.OnCopyImage != nil {
			actions.OnCopyImage(st.imageSpec())
		}
	})
	m.Item("另存为...").OnClick(func() {
		if actions.OnSaveImage != nil {
			actions.OnSaveImage(st.imageSpec())
		}
	})
	m.Separator()

	ocrLabel := "贴图内划词 OCR"
	if st.OCRActive {
		ocrLabel = "退出划词模式"
	}
	m.Item(ocrLabel).Shortcut(PrimaryMod(), ui.KeyO).OnClick(func() {
		triggerPinOCR(st, actions)
	})
	if st.OCRActive && st.OCRSelectedText != "" {
		m.Item("复制选中文字").Shortcut(PrimaryMod(), ui.KeyC).OnClick(func() {
			if win != nil {
				win.WriteClipboard(st.OCRSelectedText)
			}
			if actions.OnCopyText != nil {
				actions.OnCopyText(st.OCRSelectedText)
			}
		})
	}
	m.Separator()

	m.Item("鼠标穿透").Checked(st.Spec.ClickThrough).OnClick(func() {
		st.Spec.ClickThrough = !st.Spec.ClickThrough
		if st.win != nil && !st.win.IsDestroyed() {
			st.win.SetIgnoreMouseEvents(st.Spec.ClickThrough)
		}
		if actions.OnStateChange != nil {
			actions.OnStateChange(st.Spec)
		}
	})
	m.Item("重置缩放 (100%)").Shortcut(PrimaryMod(), ui.Key0).OnClick(func() {
		v := pinViewport(st)
		applyCursorCenteredZoom(st, 1.0, core.LogicalPoint{X: v.W / 2, Y: v.H / 2})
		st.ShowBadge = false
		st.Touch()
	})
	m.Submenu("旋转与翻转", func(sub *ui.Menu) {
		sub.Item("顺时针旋转 90°").OnClick(func() {
			rotatePin(st, 90)
		})
		sub.Item("逆时针旋转 90°").OnClick(func() {
			rotatePin(st, 270)
		})
		sub.Separator()
		sub.Item("水平翻转").Checked(st.Spec.FlipH).OnClick(func() {
			st.Spec.FlipH = !st.Spec.FlipH
			st.Touch()
		})
		sub.Item("垂直翻转").Checked(st.Spec.FlipV).OnClick(func() {
			st.Spec.FlipV = !st.Spec.FlipV
			st.Touch()
		})
	})
	m.Item("显示窗口阴影").Checked(st.Spec.HasShadow).OnClick(func() {
		st.Spec.HasShadow = !st.Spec.HasShadow
		if st.win != nil && !st.win.IsDestroyed() {
			st.win.SetHasShadow(st.Spec.HasShadow)
		}
	})
	m.Item("二次标注").OnClick(func() {
		if actions.OnReannotate != nil {
			actions.OnReannotate(st.imageSpec())
		}
	})
	m.Separator()
	m.Item("关闭贴图").Danger().Shortcut(PrimaryMod(), ui.KeyW).OnClick(func() {
		if onClose != nil {
			onClose()
		}
	})
}

func (st *PinItemState) imageSpec() core.PinSpec {
	spec := st.Spec
	if st.restoreImage != nil {
		spec.Image = st.restoreImage()
	}
	return spec
}

// For opaque pixels, straight and premultiplied RGBA are identical.
// MyGo retains packed *image.RGBA without allocating another full bitmap.
func bitmapFromPixels(img *image.NRGBA) *ui.Bitmap {
	if img.Opaque() {
		return ui.NewBitmap(&image.RGBA{Pix: img.Pix, Stride: img.Stride, Rect: img.Rect})
	}
	return ui.NewBitmap(img)
}
