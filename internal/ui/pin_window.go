package ui

import (
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/10166/pingo/internal/core"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// PinItemState holds runtime UI & GPU state for a single floating Pixel Pin window.
type PinItemState struct {
	Spec       core.PinSpec
	BaseSize   core.LogicalSize
	Bitmap     *ui.Bitmap
	win        *mygo.Window
	ShowBadge  bool
	BadgeText  string
	BadgeSeq   uint64
	Dragging   bool
	DragStartX float64
	DragStartY float64

	// On-demand In-Pin Live Text OCR state (never pre-run on creation).
	OCRResult       *core.OCRResult
	OCRLoading      bool
	OCRSeq          uint64
	OCRActive       bool
	OCRSelecting    bool
	OCRDragStart    core.LogicalPoint
	OCRDragEnd      core.LogicalPoint
	OCRHighlights   []core.NormalizedRect
	OCRSelectedText string
}

// Release frees the pin's bitmap pixel/GPU backing immediately.
func (st *PinItemState) Release() {
	if st == nil {
		return
	}
	if st.Bitmap != nil {
		st.Bitmap.ReleasePixels()
		st.Bitmap = nil
	}
	st.Spec.Image = nil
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
		bmp = ui.NewBitmap(spec.Image)
	}
	return &PinItemState{
		Spec:     spec,
		BaseSize: core.LogicalSize{W: baseW / spec.Scale, H: baseH / spec.Scale},
		Bitmap:   bmp,
	}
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

	bounds := effectivePinBounds(st)
	win := mygo.NewWindow(mygo.WindowOptions{
		Title:             "PinGo Pin " + spec.ID,
		X:                 int(math.Round(bounds.X)),
		Y:                 int(math.Round(bounds.Y)),
		Width:             max(1, int(math.Round(bounds.W))),
		Height:            max(1, int(math.Round(bounds.H))),
		Frameless:         true,
		Transparent:       true,
		Panel:             true,
		Hidden:            hidden,
		Opacity:           spec.Opacity,
		IgnoreMouseEvents: spec.ClickThrough,
		Content: ui.View(func(c *ui.Context) {
			c.SetTheme(PinGoDarkTheme())
			PinView(c, st, actions, func() {
				pm.ClosePin(st.Spec.ID)
			})
		}),
	})
	win.SetAlwaysOnTop(true)
	win.SetVisibleOnAllWorkspaces(true)
	win.SetHasShadow(spec.HasShadow)
	win.SetOpacity(spec.Opacity)
	win.SetIgnoreMouseEvents(spec.ClickThrough)

	win.OnClosed(func() {
		pm.ClosePin(spec.ID)
	})

	st.win = win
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
				st.win.Invalidate()
			}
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
func PinView(c *ui.Context, st *PinItemState, actions PinActions, onClose func()) {
	if st == nil {
		return
	}
	c.Root().Background(ui.Transparent)

	w, h := c.Size()
	if w <= 0 || h <= 0 {
		b := effectivePinBounds(st)
		w, h = float32(b.W), float32(b.H)
	}
	if w <= 0 {
		w = 240
	}
	if h <= 0 {
		h = 160
	}

	// Shortcuts for Pin Window: Esc / Cmd+W closes, Cmd+O toggles live OCR, Cmd+C copies OCR text.
	c.OnWindowShortcut(0, ui.KeyEscape, func() {
		if st.OCRLoading {
			st.OCRSeq++
			st.OCRLoading = false
			c.Invalidate()
			return
		}
		if st.OCRActive {
			st.OCRActive = false
			st.OCRHighlights = nil
			st.OCRSelectedText = ""
			c.Invalidate()
			return
		}
		if onClose != nil {
			onClose()
		}
	})
	c.OnWindowShortcut(ui.Cmd, ui.KeyW, func() {
		if onClose != nil {
			onClose()
		}
	})
	c.OnWindowShortcut(ui.Cmd, ui.KeyO, func() {
		triggerPinOCR(c, st, actions)
	})
	c.OnWindowShortcut(ui.Cmd, ui.KeyEqual, func() {
		if !st.Spec.Collapsed {
			applyCursorCenteredZoom(st, st.Spec.Scale*1.08, core.LogicalPoint{X: float64(w) / 2, Y: float64(h) / 2})
			c.Invalidate()
		}
	})
	c.OnWindowShortcut(ui.Cmd|ui.Shift, ui.KeyEqual, func() {
		if !st.Spec.Collapsed {
			applyCursorCenteredZoom(st, st.Spec.Scale*1.08, core.LogicalPoint{X: float64(w) / 2, Y: float64(h) / 2})
			c.Invalidate()
		}
	})
	c.OnWindowShortcut(ui.Cmd, ui.KeyMinus, func() {
		if !st.Spec.Collapsed {
			applyCursorCenteredZoom(st, st.Spec.Scale/1.08, core.LogicalPoint{X: float64(w) / 2, Y: float64(h) / 2})
			c.Invalidate()
		}
	})
	c.OnWindowShortcut(ui.Cmd, ui.Key0, func() {
		if !st.Spec.Collapsed {
			applyCursorCenteredZoom(st, 1.0, core.LogicalPoint{X: float64(w) / 2, Y: float64(h) / 2})
			c.Invalidate()
		}
	})
	c.OnWindowShortcut(ui.Cmd, ui.KeyC, func() {
		if st.OCRActive && st.OCRSelectedText != "" {
			c.WriteClipboard(st.OCRSelectedText)
			if actions.OnCopyText != nil {
				actions.OnCopyText(st.OCRSelectedText)
			}
			c.Toast("已复制贴图文字")
			return
		}
		if actions.OnCopyImage != nil {
			actions.OnCopyImage(st.Spec)
			c.Toast("已复制贴图图像")
		}
	})

	cursor := ui.CursorMove
	if st.OCRActive {
		cursor = ui.CursorText
	}

	root := ui.Box(c).
		Width(w).
		Height(h).
		Focusable().
		ContextMenu(func(m *ui.Menu) {
			buildPinContextMenu(c, m, st, actions, onClose)
		})

	root.Children(func() {
		ui.Box(c).
			Absolute().
			Left(0).
			Top(0).
			Width(w).
			Height(h).
			Cursor(cursor).
			HandleInput(func(ev ui.InputEvent) bool {
				return handlePinInput(c, st, actions, ev, float64(w), float64(h))
			}).
			Draw(func(p *ui.Painter, r ui.Rect) {
				drawPinContent(p, st, r)
			})

		// Zoom / Opacity corner badge
		if st.ShowBadge && st.BadgeText != "" {
			ui.Box(c).
				Absolute().
				Left(8).
				Top(8).
				Padding(3, 8).
				Radius(6).
				Background(ThemeTokens.SurfaceGlass).
				Border(1, ThemeTokens.BorderSubtle).
				Children(func() {
					ui.Text(c, st.BadgeText).FontSize(11).FontWeight(600).TextColor(ThemeTokens.TextPrimary)
				})
		}

		// Async OCR loading mini pill at top-right
		if st.OCRLoading && !st.Spec.Collapsed {
			ui.Row(c).
				Absolute().
				Right(8).
				Top(8).
				Padding(3, 8).
				Radius(6).
				Background(ThemeTokens.SurfaceGlass).
				Border(1, ThemeTokens.Accent).
				Children(func() {
					ui.Text(c, "识别中...").FontSize(10.5).FontWeight(600).TextColor(ThemeTokens.Accent)
				})
		}

		// Active OCR mode mini pill at top-right
		if st.OCRActive && !st.Spec.Collapsed {
			ui.Row(c).
				Absolute().
				Right(8).
				Top(8).
				Gap(4).
				Padding(3, 7).
				Radius(6).
				Background(ThemeTokens.SurfaceGlass).
				Border(1, ThemeTokens.OCRHighlightBorder).
				Children(func() {
					ui.Text(c, "划词 OCR").FontSize(10.5).FontWeight(600).TextColor(ThemeTokens.Accent)
					if st.OCRSelectedText != "" {
						ui.ButtonBase(c).
							Padding(1, 5).
							Radius(4).
							Background(ThemeTokens.Accent).
							OnClick(func() {
								c.WriteClipboard(st.OCRSelectedText)
								if actions.OnCopyText != nil {
									actions.OnCopyText(st.OCRSelectedText)
								}
								c.Toast("已复制选中文字")
							}).
							Children(func() {
								ui.Text(c, "复制").FontSize(10).TextColor(ui.RGB(255, 255, 255))
							})
					}
				})
		}
	})
}

func handlePinInput(c *ui.Context, st *PinItemState, actions PinActions, ev ui.InputEvent, w, h float64) bool {
	pt := core.LogicalPoint{X: float64(ev.X), Y: float64(ev.Y)}

	switch ev.Kind {
	case ui.InputPointerDown:
		if ev.Button != 0 {
			return false
		}
		if ev.Clicks >= 2 {
			st.Spec.Collapsed = !st.Spec.Collapsed
			syncPinWindowBounds(st)
			c.Invalidate()
			return true
		}
		if st.OCRActive && !st.Spec.Collapsed {
			st.OCRSelecting = true
			st.OCRDragStart = pt
			st.OCRDragEnd = pt
			updatePinOCRSelection(st, actions, core.LogicalSize{W: w, H: h})
			c.Invalidate()
			return true
		}
		st.Dragging = true
		st.DragStartX = pt.X
		st.DragStartY = pt.Y
		return true

	case ui.InputPointerMove:
		if st.OCRSelecting {
			st.OCRDragEnd = pt
			updatePinOCRSelection(st, actions, core.LogicalSize{W: w, H: h})
			c.Invalidate()
			return true
		}
		if st.Dragging {
			dx := pt.X - st.DragStartX
			dy := pt.Y - st.DragStartY
			st.Spec.ScreenRect.X += dx
			st.Spec.ScreenRect.Y += dy
			if st.win != nil && !st.win.IsDestroyed() {
				b := effectivePinBounds(st)
				st.win.SetPosition(int(math.Round(b.X)), int(math.Round(b.Y)))
			}
			return true
		}

	case ui.InputPointerUp:
		st.Dragging = false
		st.OCRSelecting = false
		return true

	case ui.InputZoom:
		if st.Spec.Collapsed {
			return false
		}
		scale := float64(ev.Scale)
		if scale <= 0 || math.IsNaN(scale) || math.IsInf(scale, 0) {
			return false
		}
		if math.Abs(scale-1.0) < 1e-4 {
			return true
		}
		factor := clampFloat(scale, 0.50, 2.00)
		applyCursorCenteredZoom(st, st.Spec.Scale*factor, pt)
		c.Invalidate()
		return true

	case ui.InputScroll:
		if st.Spec.Collapsed {
			return false
		}
		if ev.Momentum {
			return true
		}
		// Option + Wheel adjusts opacity (10%..100%).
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
			c.Invalidate()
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
		c.Invalidate()
		return true
	}
	return false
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
		return
	}
	oldBounds := effectivePinBounds(st)
	st.Spec.Scale = newScale
	st.Spec.ScreenRect.W = st.BaseSize.W * newScale
	st.Spec.ScreenRect.H = st.BaseSize.H * newScale
	newBounds := effectivePinBounds(st)
	ratioX := newBounds.W / maxFloat(1, oldBounds.W)
	ratioY := newBounds.H / maxFloat(1, oldBounds.H)
	st.Spec.ScreenRect.X += cursorLocal.X * (1.0 - ratioX)
	st.Spec.ScreenRect.Y += cursorLocal.Y * (1.0 - ratioY)
	st.ShowBadge = true
	st.BadgeText = fmt.Sprintf("%d%%", int(math.Round(newScale*100)))
	syncPinWindowBounds(st)
	schedulePinBadgeHide(st)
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
			if st.win != nil && !st.win.IsDestroyed() {
				st.win.Invalidate()
			}
		})
	})
}

func syncPinWindowBounds(st *PinItemState) {
	if st.win == nil || st.win.IsDestroyed() {
		return
	}
	b := effectivePinBounds(st)
	st.win.SetBounds(mygo.Rectangle{
		X:      int(math.Round(b.X)),
		Y:      int(math.Round(b.Y)),
		Width:  max(1, int(math.Round(b.W))),
		Height: max(1, int(math.Round(b.H))),
	})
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
	return core.LogicalRect{
		X: st.Spec.ScreenRect.X,
		Y: st.Spec.ScreenRect.Y,
		W: maxFloat(24, w),
		H: maxFloat(24, h),
	}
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
			p.Text(12, 18, "PIN", 12, ThemeTokens.TextPrimary)
		}
		p.Stroke(r, ThemeTokens.Accent, 12, 1.5)
		return
	}

	switch st.Spec.ContentType {
	case core.PinImage:
		if st.Bitmap != nil {
			drawTransformedPinBitmap(p, st, r)
		} else {
			p.Fill(r, ThemeTokens.SurfaceCard, 6)
			p.Text(12, 12, "无图像数据", 12, ThemeTokens.TextMuted)
		}
	case core.PinText:
		p.Fill(r, ThemeTokens.SurfaceElevated, 10)
		p.Stroke(r, ThemeTokens.BorderBright, 10, 1)
		p.Clip(r, 10, func() {
			lines := strings.Split(st.Spec.Text, "\n")
			y := float32(12)
			for _, ln := range lines {
				if y > r.H-16 {
					break
				}
				p.Text(12, y, ln, 13, ThemeTokens.TextPrimary)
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
		p.Stroke(swatch, ThemeTokens.BorderBright, 7, 1)
		infoY := swatch.Y + swatch.H + 8
		p.Text(12, infoY, col.Hex(), 13, ThemeTokens.TextPrimary)
		p.Text(12, infoY+18, col.RGBString(), 11, ThemeTokens.TextSecondary)
		p.Text(12, infoY+33, col.HSLString(), 10.5, ThemeTokens.TextMuted)
		p.Stroke(r, ThemeTokens.BorderBright, 10, 1)
	}

	// Draw in-pin OCR selection highlight rectangles on top of content.
	if st.OCRActive && len(st.OCRHighlights) > 0 {
		for _, nb := range st.OCRHighlights {
			hr := ui.Rect{
				X: float32(nb.X) * r.W,
				Y: float32(nb.Y) * r.H,
				W: float32(nb.W) * r.W,
				H: float32(nb.H) * r.H,
			}
			p.Fill(hr, ThemeTokens.OCRHighlight, 2)
			p.Stroke(hr, ThemeTokens.OCRHighlightBorder, 2, 1)
		}
	}

	// Subtle crisp border around pin.
	p.Stroke(r, ThemeTokens.BorderSubtle, 2, 1)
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
	p.Transform(ui.Rotation(float32(deg)), cx, cy, func() {
		p.ImageRegion(st.Bitmap, src, dst, opts)
	})
}

func triggerPinOCR(c *ui.Context, st *PinItemState, actions PinActions) {
	if st.Spec.Collapsed || st.OCRLoading {
		return
	}
	if st.OCRResult != nil {
		st.OCRActive = !st.OCRActive
		c.Invalidate()
		return
	}
	if actions.OnOCR == nil {
		return
	}
	st.OCRSeq++
	seq := st.OCRSeq
	spec := st.Spec

	applyResult := func(res *core.OCRResult, err error) {
		if st.OCRSeq != seq {
			return
		}
		st.OCRLoading = false
		if err != nil {
			c.Toast("贴图 OCR 失败: " + err.Error())
			c.Invalidate()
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
		c.Invalidate()
	}

	if mygo.App.IsReady() {
		st.OCRLoading = true
		c.Invalidate()
		go func() {
			res, err := actions.OnOCR(spec)
			runOnUI(func() {
				applyResult(res, err)
			})
		}()
		return
	}

	res, err := actions.OnOCR(spec)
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

func buildPinContextMenu(c *ui.Context, m *ui.Menu, st *PinItemState, actions PinActions, onClose func()) {
	if m.Item("复制图像").Chosen() && actions.OnCopyImage != nil {
		actions.OnCopyImage(st.Spec)
	}
	if m.Item("另存为...").Chosen() && actions.OnSaveImage != nil {
		actions.OnSaveImage(st.Spec)
	}
	m.Separator()

	ocrLabel := "贴图内划词 OCR"
	if st.OCRActive {
		ocrLabel = "退出划词模式"
	}
	if m.Item(ocrLabel).Shortcut(ui.Cmd, ui.KeyO).Chosen() {
		triggerPinOCR(c, st, actions)
	}
	if st.OCRActive && st.OCRSelectedText != "" {
		if m.Item("复制选中文字").Shortcut(ui.Cmd, ui.KeyC).Chosen() {
			c.WriteClipboard(st.OCRSelectedText)
			if actions.OnCopyText != nil {
				actions.OnCopyText(st.OCRSelectedText)
			}
		}
	}
	m.Separator()

	if m.Item("鼠标穿透").Checked(st.Spec.ClickThrough).Chosen() {
		st.Spec.ClickThrough = !st.Spec.ClickThrough
		if st.win != nil && !st.win.IsDestroyed() {
			st.win.SetIgnoreMouseEvents(st.Spec.ClickThrough)
		}
		if actions.OnStateChange != nil {
			actions.OnStateChange(st.Spec)
		}
	}
	if m.Item("重置缩放 (100%)").Shortcut(ui.Cmd, ui.Key0).Chosen() {
		applyCursorCenteredZoom(st, 1.0, core.LogicalPoint{})
		st.ShowBadge = false
		c.Invalidate()
	}
	m.Submenu("旋转与翻转", func(sub *ui.Menu) {
		if sub.Item("顺时针旋转 90°").Chosen() {
			st.Spec.RotationDeg = (st.Spec.RotationDeg + 90) % 360
			syncPinWindowBounds(st)
			c.Invalidate()
		}
		if sub.Item("逆时针旋转 90°").Chosen() {
			st.Spec.RotationDeg = (st.Spec.RotationDeg + 270) % 360
			syncPinWindowBounds(st)
			c.Invalidate()
		}
		sub.Separator()
		if sub.Item("水平翻转").Checked(st.Spec.FlipH).Chosen() {
			st.Spec.FlipH = !st.Spec.FlipH
			c.Invalidate()
		}
		if sub.Item("垂直翻转").Checked(st.Spec.FlipV).Chosen() {
			st.Spec.FlipV = !st.Spec.FlipV
			c.Invalidate()
		}
	})
	if m.Item("显示窗口阴影").Checked(st.Spec.HasShadow).Chosen() {
		st.Spec.HasShadow = !st.Spec.HasShadow
		if st.win != nil && !st.win.IsDestroyed() {
			st.win.SetHasShadow(st.Spec.HasShadow)
		}
	}
	if m.Item("二次标注").Chosen() && actions.OnReannotate != nil {
		actions.OnReannotate(st.Spec)
	}
	m.Separator()
	if m.Item("关闭贴图").Danger().Shortcut(ui.Cmd, ui.KeyW).Chosen() && onClose != nil {
		onClose()
	}
}
