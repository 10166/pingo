package ui

import (
	"context"
	"fmt"
	"image"
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/10166/pingo/internal/core"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// runOnUI runs fn synchronously on the MyGo main/UI thread when the app loop is ready.
func runOnUI(fn func()) {
	if fn == nil {
		return
	}
	if mygo.App.IsReady() {
		mygo.RunOnMain(fn)
		return
	}
	fn()
}

// syncWindowState runs fn, which sets the state a window shows, on the UI
// thread: in the window's Update, which draws it again, or as it is without a
// window, so that the state is set whether or not one is open. Call it before
// a window is made, which then shows the state as it is.
func syncWindowState(win *mygo.Window, fn func()) {
	if win != nil && !win.IsDestroyed() {
		win.Update(fn)
		return
	}
	runOnUI(fn)
}

// ResizeHandle identifies one of the 8 selection anchor handles or body move.
type ResizeHandle int

const (
	HandleNone ResizeHandle = iota
	HandleMove
	HandleNW
	HandleN
	HandleNE
	HandleE
	HandleSE
	HandleS
	HandleSW
	HandleW
)

// SnapCandidate represents a window or AX UI element candidate under the cursor.
type SnapCandidate struct {
	Label  string
	Bounds core.LogicalRect
	IsAX   bool
}

// OverlayState holds all reactive state for a screenshot capture & annotation session.
type OverlayState struct {
	Display      core.DisplayInfo
	Backdrop     *ui.Bitmap
	BackdropImg  *image.NRGBA // Optional CPU reference for fast magnifier fallback; cleared on Dismiss
	Captured     *core.CapturedFrame
	Selection    core.LogicalRect
	HasSelection bool

	// Hover & Snap
	Cursor            core.LogicalPoint
	HasCursor         bool
	SnapCandidates    []SnapCandidate
	SnapIndex         int
	inspectGeneration uint64
	inspectPending    bool
	LastAXInspect     time.Time
	LastAXPt          core.LogicalPoint
	CachedAXElems     []core.UIElementInfo
	Magnifier         *MagnifierSample
	ColorFmt          ColorFormat
	ShiftHeld         bool
	OptionHeld        bool
	DelayCountdownS   int // >0 when 3s/5s delay timer is running

	// Drag state
	DragMode       string // "", "select", "move_sel", "resize_sel", "draw", "move_ann"
	DragHandle     ResizeHandle
	DragStart      core.LogicalPoint
	DragOriginRect core.LogicalRect
	DraftItem      *core.AnnotationItem
	DragAnnID      uint64
	LastDragPt     core.LogicalPoint

	// Annotation Document
	Doc               AnnotationDocPort
	ShowStylePopover  bool
	EditingText       bool
	TextDraft         *ui.Signal[string]
	TextAnchor        core.LogicalPoint
	EditingExistingID uint64

	// In-overlay interactive OCR
	OCRResult     *core.OCRResult
	OCRLoading    bool
	OCRSeq        uint64
	cancelOCR     context.CancelFunc
	OCRPanelRect  core.LogicalRect
	OCRLayoutMode core.TextLayoutMode
	OCRSelected   *ui.Signal[string]

	// Toolbar & Status
	Intent      OverlayIntent
	ToolbarRect core.LogicalRect
	StatusToast string

	Actions OverlayActions

	// ver is bumped by Touch so the elements bound to st (toolbar, panels, cursor)
	// read the changed plain fields again. It is written on the UI thread.
	ver    *ui.Signal[uint64]
	cursor *ui.Signal[s.CursorShape]
	// canvas is the paint layer OverlayView makes; Touch repaints it.
	canvas ui.Element
	// uiCtx is the window's context, taken as OverlayView is made. What Touch
	// wakes runs outside the window's handlers too (as a posted function sets a
	// signal), where ui.Current panics: the bindings read the window through it.
	uiCtx *ui.Context
}

// NewOverlayState initializes an OverlayState with a default annotation document.
func NewOverlayState(display core.DisplayInfo, doc AnnotationDocPort, actions OverlayActions) *OverlayState {
	if doc == nil {
		doc = NewSimpleAnnotationDoc()
	}
	return &OverlayState{
		Display:     display,
		Doc:         doc,
		TextDraft:   ui.NewSignal(""),
		OCRSelected: ui.NewSignal(""),
		Actions:     actions,
		ver:         ui.NewSignal(uint64(0)),
		cursor:      ui.NewSignal(s.CursorCrosshair),
	}
}

// Touch marks st as changed on the UI thread: the canvas repaints and the bound
// toolbar, panels and cursor read the new state. Call it after mutating st. It
// may be called from a function posted to the main thread: what it wakes reads
// the window through st.uiCtx, not ui.Current.
func (st *OverlayState) Touch() {
	if st == nil {
		return
	}
	st.canvas.Repaint()
	st.cursor.Set(overlayCursor(st))
	st.ver.Update(func(v uint64) uint64 { return v + 1 })
}

// ActiveSnap returns the currently highlighted window/element snap candidate, if any.
func (st *OverlayState) ActiveSnap() (SnapCandidate, bool) {
	if len(st.SnapCandidates) == 0 {
		return SnapCandidate{}, false
	}
	idx := st.SnapIndex
	if idx < 0 {
		idx = 0
	}
	if idx >= len(st.SnapCandidates) {
		idx = len(st.SnapCandidates) - 1
	}
	return st.SnapCandidates[idx], true
}

// ClearSessionData releases pixel buffers and resets ephemeral session state.
// It writes signals, so it runs on the UI thread.
func (st *OverlayState) ClearSessionData() {
	if st.Backdrop != nil {
		st.Backdrop.ReleasePixels()
		st.Backdrop = nil
	}
	st.BackdropImg = nil
	if st.Captured != nil {
		st.Captured.Release()
		st.Captured = nil
	}
	st.HasSelection = false
	st.Selection = core.LogicalRect{}
	st.SnapCandidates = nil
	st.SnapIndex = 0
	st.inspectGeneration++
	st.inspectPending = false
	st.LastAXInspect = time.Time{}
	st.LastAXPt = core.LogicalPoint{}
	st.CachedAXElems = nil
	st.Magnifier = nil
	st.DragMode = ""
	st.DraftItem = nil
	st.EditingText = false
	st.TextDraft.Set("")
	if st.cancelOCR != nil {
		st.cancelOCR()
		st.cancelOCR = nil
	}
	st.OCRSeq++
	st.OCRLoading = false
	st.OCRResult = nil
	st.OCRSelected.Set("")
	st.OCRPanelRect = core.LogicalRect{}
	st.StatusToast = ""
	st.ToolbarRect = core.LogicalRect{}
	st.Intent = IntentStandard
	st.ShowStylePopover = false
	if st.Doc != nil {
		st.Doc.Clear()
	}
}

// AnnotationItems returns a copy of the active annotation items for pin/OCR/save handlers.
func (st *OverlayState) AnnotationItems() []core.AnnotationItem {
	return st.annotationItems()
}

// OverlayController manages the pre-warmed 1x1 overlay shell window and sub-16ms transitions.
type OverlayController struct {
	mu          sync.Mutex
	win         *mygo.Window
	levelBridge core.WindowLevelBridge
	state       *OverlayState
	prewarmed   bool
	active      bool
}

// NewOverlayController creates a controller for the pre-warmed overlay window.
func NewOverlayController(levelBridge core.WindowLevelBridge, actions OverlayActions) *OverlayController {
	st := NewOverlayState(core.DisplayInfo{
		Bounds: core.LogicalRect{W: 1440, H: 900},
		Scale:  2.0,
	}, nil, actions)
	return &OverlayController{
		levelBridge: levelBridge,
		state:       st,
	}
}

// State returns the underlying OverlayState.
func (oc *OverlayController) State() *OverlayState {
	return oc.state
}

// SetActions updates the OverlayActions callbacks.
func (oc *OverlayController) SetActions(actions OverlayActions) {
	oc.mu.Lock()
	defer oc.mu.Unlock()
	oc.state.Actions = actions
}

// SetIntent sets the capture workflow intent (standard, quick OCR, or scrolling capture).
func (oc *OverlayController) SetIntent(intent OverlayIntent) {
	oc.mu.Lock()
	defer oc.mu.Unlock()
	oc.state.Intent = intent
}

// SetAnnotationDoc injects an external AnnotationDocPort (e.g., backed by internal/annotate).
func (oc *OverlayController) SetAnnotationDoc(doc AnnotationDocPort) {
	oc.mu.Lock()
	defer oc.mu.Unlock()
	if doc != nil {
		oc.state.Doc = doc
	}
}

// Prewarm creates the hidden 1x1 shell if needed.
func (oc *OverlayController) Prewarm(display core.DisplayInfo) {
	oc.mu.Lock()
	if oc.prewarmed && oc.win != nil && !oc.win.IsDestroyed() {
		oc.mu.Unlock()
		return
	}
	st := oc.state
	st.Display = display
	if !mygo.App.IsReady() {
		oc.mu.Unlock()
		return
	}
	oc.prewarmed = true
	oc.mu.Unlock()

	win := mygo.NewWindow(mygo.WindowOptions{
		Title:         "PinGo Overlay",
		X:             int(display.Bounds.X),
		Y:             int(display.Bounds.Y),
		Width:         1,
		Height:        1,
		Hidden:        true,
		Frameless:     true,
		Transparent:   true,
		Panel:         true,
		DisableResize: true,
		DisableMove:   true,
		Content: ui.View(func() {
			c := ui.Current()
			c.SetTheme(PinGoDarkTheme())
			OverlayView(st)
		}),
	})
	win.SetHasShadow(false)
	win.SetVisibleOnAllWorkspaces(true)
	win.SetAlwaysOnTop(true)

	oc.mu.Lock()
	oc.win = win
	oc.mu.Unlock()
}

// RecycleShell releases the hidden renderer on the UI thread. Windows keeps
// a replacement shell alive to avoid quitting when the last window closes.
func (oc *OverlayController) RecycleShell() {
	oc.mu.Lock()
	old := oc.win
	if oc.active || old == nil || old.IsDestroyed() {
		oc.mu.Unlock()
		return
	}
	display := oc.state.Display
	oc.prewarmed = false
	oc.win = nil
	oc.state.canvas = ui.Element{}
	oc.state.uiCtx = nil
	oc.mu.Unlock()
	if isWindows {
		oc.Prewarm(display)
	}
	old.Destroy()
}

// SetInitialCursor updates the cursor position used for initial hover snapping before pointer move.
func (oc *OverlayController) SetInitialCursor(pt core.LogicalPoint) {
	oc.mu.Lock()
	defer oc.mu.Unlock()
	oc.state.Cursor = pt
	oc.state.HasCursor = true
}

// ShowOverlayToast displays an inline toast banner inside the active overlay window.
func (oc *OverlayController) ShowOverlayToast(msg string) {
	oc.mu.Lock()
	st := oc.state
	active := oc.active
	oc.mu.Unlock()
	if !active {
		return
	}
	runOnUI(func() {
		st.StatusToast = msg
		st.Touch()
	})
}

type overlayFrameSetter interface {
	SetOverlayFrame(nativeWindow uintptr, rect core.LogicalRect) error
}

// BeginSession expands the pre-warmed shell immediately onto display for <16ms interactivity.
func (oc *OverlayController) BeginSession(display core.DisplayInfo, windows []core.WindowInfo, elements []core.UIElementInfo) {
	oc.BeginSessionAt(display, windows, elements, core.LogicalPoint{
		X: display.Bounds.W / 2,
		Y: display.Bounds.H / 2,
	})
}

// BeginSessionAt expands the pre-warmed shell onto display with an explicit display-local cursor point.
func (oc *OverlayController) BeginSessionAt(display core.DisplayInfo, windows []core.WindowInfo, elements []core.UIElementInfo, cursorLocal core.LogicalPoint) {
	oc.Prewarm(display)

	oc.mu.Lock()
	win := oc.win
	st := oc.state
	st.ClearSessionData()
	st.Display = display
	st.HasCursor = true
	st.Cursor = cursorLocal
	st.CachedAXElems = elements
	st.LastAXPt = cursorLocal
	if len(elements) > 0 {
		st.LastAXInspect = time.Now()
	}
	st.RebuildSnapCandidates(display, windows, elements, st.Cursor)
	oc.active = true
	oc.mu.Unlock()

	if win == nil {
		return
	}

	runOnUI(func() {
		if oc.levelBridge != nil {
			_ = oc.levelBridge.ElevateToOverlay(win.NativeHandle())
		}
		if setter, ok := oc.levelBridge.(overlayFrameSetter); ok {
			_ = setter.SetOverlayFrame(win.NativeHandle(), display.Bounds)
		} else {
			win.SetBounds(mygo.Rectangle{
				X:      int(math.Round(display.Bounds.X)),
				Y:      int(math.Round(display.Bounds.Y)),
				Width:  max(1, int(math.Round(display.Bounds.W))),
				Height: max(1, int(math.Round(display.Bounds.H))),
			})
		}
		win.Show()
		win.Focus()
		if isWindows && st.uiCtx != nil {
			st.requestControls(cursorLocal)
		}
		if oc.levelBridge != nil {
			_ = oc.levelBridge.ElevateToOverlay(win.NativeHandle())
		}
		if setter, ok := oc.levelBridge.(overlayFrameSetter); ok {
			_ = setter.SetOverlayFrame(win.NativeHandle(), display.Bounds)
		}
		st.Touch()
	})
}

// AttachFrozenImage uploads a frozen screenshot image to the overlay backdrop bitmap on the UI thread.
func (oc *OverlayController) AttachFrozenImage(img *image.NRGBA) {
	oc.mu.Lock()
	st := oc.state
	active := oc.active
	oc.mu.Unlock()
	if !active || img == nil {
		return
	}

	runOnUI(func() {
		oc.mu.Lock()
		stillActive := oc.active
		oc.mu.Unlock()
		if !stillActive {
			return
		}
		st.BackdropImg = img
		if st.Backdrop == nil {
			st.Backdrop = bitmapFromPixels(img)
		} else {
			st.Backdrop.Update(img)
		}
		if st.HasCursor {
			st.RefreshMagnifier()
		}
		st.Touch()
	})
}

// AttachCapturedFrame converts and attaches a core.CapturedFrame (if CPU pixels are available).
func (oc *OverlayController) AttachCapturedFrame(frame *core.CapturedFrame) {
	if frame == nil {
		return
	}
	oc.mu.Lock()
	oc.state.Captured = frame
	oc.mu.Unlock()

	if len(frame.Pixels) > 0 && frame.Width > 0 && frame.Height > 0 {
		img := frameToNRGBA(frame)
		if img != nil {
			oc.AttachFrozenImage(img)
		}
	}
}

// Dismiss immediately releases backdrop GPU/CPU memory and shrinks the shell back to 1x1 hidden.
func (oc *OverlayController) Dismiss() {
	oc.mu.Lock()
	win := oc.win
	st := oc.state
	oc.active = false
	oc.mu.Unlock()

	runOnUI(func() {
		st.ClearSessionData()
		if win != nil && !win.IsDestroyed() {
			if oc.levelBridge != nil {
				_ = oc.levelBridge.OrderOutAndShrink(win.NativeHandle())
			}
			win.Hide()
			win.SetBounds(mygo.Rectangle{
				X:      int(st.Display.Bounds.X),
				Y:      int(st.Display.Bounds.Y),
				Width:  1,
				Height: 1,
			})
		}
		st.Touch()
	})
}

// IsActive reports whether the overlay session is currently visible.
func (oc *OverlayController) IsActive() bool {
	oc.mu.Lock()
	defer oc.mu.Unlock()
	return oc.active
}

// WindowBounds returns the current native window bounds of the overlay shell.
func (oc *OverlayController) WindowBounds() mygo.Rectangle {
	oc.mu.Lock()
	win := oc.win
	oc.mu.Unlock()
	if win == nil || win.IsDestroyed() {
		return mygo.Rectangle{}
	}
	return win.Bounds()
}

// NativeHandle returns the underlying NSWindow handle for live platform testing.
func (oc *OverlayController) NativeHandle() uintptr {
	oc.mu.Lock()
	win := oc.win
	oc.mu.Unlock()
	if win == nil || win.IsDestroyed() {
		return 0
	}
	return win.NativeHandle()
}

// OverlayView renders the full-screen screenshot selection, magnifier HUD, annotations, and toolbar.
// The view is made once: the canvas repaints through st.Touch, and the floating parts
// (toolbar, panels, editor) follow the signals that Touch bumps.
func OverlayView(st *OverlayState) {
	if st == nil {
		return
	}
	c := ui.Current()
	st.uiCtx = c
	c.Root().Style(s.Background(s.Transparent))

	// Register overlay keyboard shortcuts (guarded when inline text input is focused).
	registerOverlayShortcuts(st)

	// Shift pressed on its own cycles the color format while nothing is dragged.
	ui.Watch(c.Modifiers, func(mods, prev ui.Modifiers) {
		st.ShiftHeld = mods&ui.Shift != 0
		st.OptionHeld = mods&ui.Alt != 0
		if st.ShiftHeld && prev&ui.Shift == 0 && (!st.HasSelection || st.DragMode == "") {
			st.ColorFmt = (st.ColorFmt + 1) % 3
		}
		st.Touch()
	})

	// Floating parts follow the window's size through these bindings.
	widthOf := func() float32 {
		w, _ := overlayWinSize(st)
		return w
	}

	root := ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Focusable()

	root.Children(func() {
		// Interactive canvas layer sits behind floating toolbar/text/OCR siblings so
		// clicks on floating controls never reach selection/drag handling.
		canvas := ui.Box().
			Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Width(s.Fill), s.Height(s.Fill), s.Cursor(st.cursor)).
			OnPointer(func(ev ui.PointerEvent) { handleOverlayPointer(st, ev) }).
			OnPointerMove(func(x, y float32) { handleOverlayHover(st, x, y) }).
			OnScroll(func(ev ui.ScrollEvent) bool { return handleOverlayScroll(st, ev) }).
			Draw(func(p *ui.Painter, r ui.Rect) {
				drawOverlayCanvas(p, st, r)
			})
		st.canvas = canvas

		// Delay capture countdown badge.
		ui.Show(func() bool { st.ver.Get(); return st.DelayCountdownS > 0 }, func() {
			ui.Box().
				Style(s.Position(s.Absolute), s.Left(func() float32 { return widthOf()/2 - 90 }), s.Top(24), s.Width(180), s.Height(44), s.Radius(22), s.Background(ThemeTokens.SurfaceGlass), s.BorderWidth(1), s.BorderColor(ThemeTokens.BorderBright), s.Align(s.Center), s.Justify(s.Center), s.ZIndex(30)).
				Children(func() {
					ui.Text(func() string {
						st.ver.Get()
						return fmt.Sprintf("延时截图 %ds...", st.DelayCountdownS)
					}).Style(s.FontSize(14), s.FontWeight(600), s.TextColor(ThemeTokens.TextPrimary))
				})
		})

		// Inline status toast banner when an action reports feedback while overlay is active.
		ui.Show(func() bool { st.ver.Get(); return st.StatusToast != "" }, func() {
			ui.Box().
				Style(s.Position(s.Absolute), s.Left(func() float32 { return maxFloat32(16, widthOf()/2-180) }), s.Top(24), s.Width(func() float32 { return minFloat32(360, widthOf()-32) }), s.Padding(8, 14), s.Radius(10), s.Background(ThemeTokens.SurfaceElevated), s.BorderWidth(1), s.BorderColor(ThemeTokens.Warning), s.Align(s.Center), s.Justify(s.Center), s.ZIndex(35)).
				Children(func() {
					ui.Text(func() string { st.ver.Get(); return st.StatusToast }).
						Style(s.FontSize(12.5), s.FontWeight(600), s.TextColor(ThemeTokens.TextPrimary))
				})
		})

		// Inline IME text editor for active text annotations.
		ui.Show(func() bool { st.ver.Get(); return st.EditingText }, func() {
			InlineTextEditorView(st)
		})

		// Smart-avoidance floating annotation toolbar once a selection exists.
		ui.Show(func() bool { st.ver.Get(); return toolbarShown(st) }, func() {
			ToolbarView(st, st.Actions)
		})

		// Non-blocking OCR progress pill while the OCR engine runs on a background worker.
		ui.Show(func() bool { st.ver.Get(); return st.OCRLoading }, func() {
			ui.Row().
				Style(s.Position(s.Absolute), s.Left(func() float32 { return maxFloat32(16, widthOf()/2-110) }), s.Top(24), s.Width(220), s.Height(40), s.Padding(6, 14), s.Gap(8), s.Radius(20), s.Background(ThemeTokens.SurfaceElevated), s.BorderWidth(1), s.BorderColor(ThemeTokens.Accent), s.Shadow(s.BoxShadow{X: 0, Y: 8, Blur: 20, Spread: 0, Color: ThemeTokens.ShadowColor}), s.Align(s.Center), s.Justify(s.Center), s.ZIndex(32)).
				Children(func() {
					ui.Box().Style(s.Width(8), s.Height(8), s.Radius(4), s.Background(ThemeTokens.Accent))
					ui.Text(func() string {
						if st.Actions.PreparingOCR != nil && st.Actions.PreparingOCR.Get() {
							return "正在准备识别模型 · Esc 取消"
						}
						return "正在离线识别文字..."
					}).
						Style(s.FontSize(13), s.FontWeight(600), s.TextColor(ThemeTokens.TextPrimary))
				})
		})

		// In-overlay interactive OCR panel if OCR blocks are active.
		ui.Show(func() bool { st.ver.Get(); return st.OCRResult != nil }, func() {
			overlayOCRResultPanel(st)
		}, func() {
			st.OCRPanelRect = core.LogicalRect{}
		})
	})
}

// overlayWinSize returns the overlay window's size in DIPs, falling back to the
// display's size before the view is made, or for a frame laid out before the
// shell window reports one. It follows the window's size, so call it from a
// binding. The window is read through the context OverlayView took, as a
// binding also runs outside the window's handlers.
func overlayWinSize(st *OverlayState) (w, h float32) {
	if st.uiCtx == nil {
		return overlaySizeFallback(st, 0, 0)
	}
	size := st.uiCtx.Size().Get()
	return overlaySizeFallback(st, size.Width, size.Height)
}

// overlayWinSizeOnce is overlayWinSize read once, for a view body.
func overlayWinSizeOnce(st *OverlayState) (w, h float32) {
	if st.uiCtx == nil {
		return overlaySizeFallback(st, 0, 0)
	}
	size := st.uiCtx.Size().Peek()
	return overlaySizeFallback(st, size.Width, size.Height)
}

func overlaySizeFallback(st *OverlayState, w, h float32) (float32, float32) {
	if w <= 0 {
		w = float32(st.Display.Bounds.W)
	}
	if h <= 0 {
		h = float32(st.Display.Bounds.H)
	}
	if w <= 0 {
		w = 1440
	}
	if h <= 0 {
		h = 900
	}
	return w, h
}

// toolbarShown reports whether the floating annotation toolbar is visible.
func toolbarShown(st *OverlayState) bool {
	return st.HasSelection && st.Selection.W >= 8 && st.Selection.H >= 8 && st.DragMode != "select"
}

// activeTool returns the annotation tool in use, or the select tool without a document.
func (st *OverlayState) activeTool() core.ToolType {
	if st.Doc == nil {
		return core.ToolSelect
	}
	return st.Doc.ActiveTool()
}

func overlayCursor(st *OverlayState) s.CursorShape {
	if st.HasSelection {
		if st.Doc != nil && st.Doc.ActiveTool() != core.ToolSelect {
			if st.Doc.ActiveTool() == core.ToolText {
				return s.CursorText
			}
			return s.CursorCrosshair
		}
		if st.HasCursor {
			switch hitTestResizeHandle(st.Selection, st.Cursor) {
			case HandleNW, HandleSE:
				return s.CursorResizeNWSE
			case HandleNE, HandleSW:
				return s.CursorResizeNESW
			case HandleN, HandleS:
				return s.CursorResizeNS
			case HandleE, HandleW:
				return s.CursorResizeEW
			case HandleMove:
				return s.CursorMove
			}
		}
	}
	return s.CursorCrosshair
}

func registerOverlayShortcuts(st *OverlayState) {
	c := ui.Current()

	// Allow Escape while still holding the capture or selection modifier.
	cancel := func() {
		if st.Actions.OnCancel != nil {
			st.Actions.OnCancel()
		}
	}
	for _, mods := range []ui.Modifiers{0, ui.Ctrl, ui.Alt, ui.Shift} {
		ui.Shortcut(mods, ui.KeyEscape, cancel)
	}

	ui.Shortcut(0, ui.KeyEnter, func() {
		if st.EditingText || !st.HasSelection {
			return
		}
		if st.Actions.OnCopy != nil {
			st.Actions.OnCopy(st.Selection, st.annotationItems())
		}
	})

	pinFn := func() {
		if st.EditingText || !st.HasSelection {
			return
		}
		if st.Actions.OnPin != nil {
			st.Actions.OnPin(st.Selection, st.annotationItems())
		}
	}
	ui.Shortcut(pinModifier(), ui.Key2, pinFn)
	if PrimaryMod() != ui.Ctrl {
		ui.Shortcut(ui.Ctrl, ui.KeyT, pinFn)
	}
	ui.Shortcut(PrimaryMod(), ui.KeyT, pinFn)
	ui.Shortcut(0, ui.KeyP, pinFn)

	ui.Shortcut(PrimaryMod(), ui.KeyS, func() {
		if st.EditingText || !st.HasSelection {
			return
		}
		if st.Actions.OnSave != nil {
			st.Actions.OnSave(st.Selection, st.annotationItems())
		}
	})

	ui.Shortcut(PrimaryMod(), ui.KeyO, func() {
		if st.EditingText || !st.HasSelection {
			return
		}
		triggerOverlayOCR(st)
	})

	ui.Shortcut(PrimaryMod(), ui.KeyZ, func() {
		if st.EditingText || st.Doc == nil {
			return
		}
		if st.Doc.Undo() {
			st.Touch()
		}
	})

	ui.Shortcut(PrimaryMod()|ui.Shift, ui.KeyZ, func() {
		if st.EditingText || st.Doc == nil {
			return
		}
		if st.Doc.Redo() {
			st.Touch()
		}
	})

	ui.Shortcut(0, ui.KeyC, func() {
		if st.EditingText || !st.HasCursor {
			return
		}
		st.RefreshMagnifier()
		if st.Magnifier != nil {
			text := FormatColor(st.Magnifier.CenterCol, st.ColorFmt)
			c.WriteClipboard(text)
			if st.Actions.OnCopyColor != nil {
				st.Actions.OnCopyColor(text)
			}
			c.Toast("已复制色值: " + text)
		}
	})

	// 1px selection movement & Option+Arrow resize.
	nudge := func(dx, dy float64, resize bool) {
		if st.EditingText || !st.HasSelection {
			return
		}
		st.Selection = AdjustSelection1px(st.Selection, st.displayLocalBounds(), dx, dy, resize)
		st.Touch()
	}
	ui.Shortcut(0, ui.KeyLeft, func() { nudge(-1, 0, false) })
	ui.Shortcut(0, ui.KeyRight, func() { nudge(1, 0, false) })
	ui.Shortcut(0, ui.KeyUp, func() { nudge(0, -1, false) })
	ui.Shortcut(0, ui.KeyDown, func() { nudge(0, 1, false) })
	ui.Shortcut(ui.Alt, ui.KeyLeft, func() { nudge(-1, 0, true) })
	ui.Shortcut(ui.Alt, ui.KeyRight, func() { nudge(1, 0, true) })
	ui.Shortcut(ui.Alt, ui.KeyUp, func() { nudge(0, -1, true) })
	ui.Shortcut(ui.Alt, ui.KeyDown, func() { nudge(0, 1, true) })
}

func triggerOverlayOCR(st *OverlayState) {
	if st.Actions.OnOCR == nil || !st.HasSelection || st.OCRLoading {
		return
	}
	sel := st.Selection
	items := st.annotationItems()
	st.OCRSeq++
	seq := st.OCRSeq
	ctx, cancel := context.WithCancel(context.Background())
	st.cancelOCR = cancel

	applyResult := func(res *core.OCRResult, err error) {
		cancel()
		if st.OCRSeq != seq {
			return
		}
		st.cancelOCR = nil
		st.OCRLoading = false
		if err != nil {
			st.StatusToast = "OCR 识别失败: " + err.Error()
			st.Touch()
			return
		}
		if !st.HasSelection {
			st.Touch()
			return
		}
		// Only a result from this session may copy text and dismiss the overlay.
		if st.Intent == IntentQuickOCR && res != nil && res.FullText != "" && st.Actions.OnQuickOCRText != nil {
			st.Actions.OnQuickOCRText(res.FullText)
			return
		}
		st.OCRResult = res
		if res != nil {
			formatted := formatOverlayOCR(st)
			if strings.TrimSpace(formatted) == "" && len(res.Barcodes) > 0 {
				formatted = res.Barcodes[0].Payload
			}
			if strings.TrimSpace(formatted) == "" {
				formatted = "（未识别到文字或二维码）"
			}
			st.OCRSelected.Set(formatted)
		} else {
			st.OCRSelected.Set("（未识别到文字或二维码）")
		}
		st.Touch()
	}

	st.OCRLoading = true
	st.OCRResult = nil
	st.OCRSelected.Set("")
	st.OCRPanelRect = core.LogicalRect{}
	st.StatusToast = ""
	st.Touch()

	if !mygo.App.IsReady() {
		// Synchronous path for headless tests, where there is no UI loop to post to.
		res, err := st.Actions.OnOCR(ctx, sel, items)
		applyResult(res, err)
		return
	}
	go func() {
		res, err := st.Actions.OnOCR(ctx, sel, items)
		runOnUI(func() {
			applyResult(res, err)
		})
	}()
}

func formatOverlayOCR(st *OverlayState) string {
	if st == nil || st.OCRResult == nil {
		return ""
	}
	if st.Actions.OnFormatOCR != nil {
		return st.Actions.OnFormatOCR(st.OCRResult, st.OCRLayoutMode)
	}
	if st.OCRLayoutMode == core.LayoutPreserveLines && len(st.OCRResult.Blocks) > 0 {
		lines := make([]string, 0, len(st.OCRResult.Blocks))
		for _, b := range st.OCRResult.Blocks {
			if b.Text != "" {
				lines = append(lines, b.Text)
			}
		}
		return strings.Join(lines, "\n")
	}
	if st.OCRResult.FullText != "" {
		return st.OCRResult.FullText
	}
	lines := make([]string, 0, len(st.OCRResult.Blocks))
	for _, b := range st.OCRResult.Blocks {
		if b.Text != "" {
			lines = append(lines, b.Text)
		}
	}
	return strings.Join(lines, " ")
}

// overlayBounds returns the canvas bounds in display-local logical coordinates.
func overlayBounds(st *OverlayState) core.LogicalRect {
	if st.canvas.Valid() {
		if r := st.canvas.Bounds(); r.W > 0 && r.H > 0 {
			return core.LogicalRect{W: float64(r.W), H: float64(r.H)}
		}
	}
	return st.displayLocalBounds()
}

// Coalesce pointer motion into one background inspection. Only apply a
// result to the same session and location that requested it.
func (st *OverlayState) requestControls(pt core.LogicalPoint) {
	inspect := st.Actions.OnInspectElements
	if inspect == nil || st.inspectPending || st.uiCtx == nil {
		return
	}
	st.inspectPending = true
	st.LastAXInspect = time.Now()
	st.LastAXPt = pt
	generation, c := st.inspectGeneration, st.uiCtx
	go func() {
		elems := inspect(pt)
		c.Post(func() {
			if generation != st.inspectGeneration {
				return
			}
			st.inspectPending = false
			if st.HasSelection || st.DragMode != "" {
				return
			}
			if st.Cursor != pt {
				st.requestControls(st.Cursor)
				return
			}
			st.CachedAXElems = elems
			var wins []core.WindowInfo
			if st.Actions.OnInspectWindows != nil {
				wins = st.Actions.OnInspectWindows()
			}
			st.RebuildSnapCandidates(st.Display, wins, elems, pt)
			st.Touch()
		})
	}()
}

// rebuildSnapAt refreshes the snap candidates under pt, throttling the control inspection.
func (st *OverlayState) rebuildSnapAt(pt core.LogicalPoint) {
	if st.Actions.OnInspectWindows == nil && st.Actions.OnInspectElements == nil {
		return
	}
	elems := st.CachedAXElems
	movedDist := math.Hypot(pt.X-st.LastAXPt.X, pt.Y-st.LastAXPt.Y)
	if st.Actions.OnInspectElements != nil && (time.Since(st.LastAXInspect) >= 25*time.Millisecond || movedDist >= 12) {
		if isWindows && st.uiCtx != nil {
			st.requestControls(pt)
		} else {
			elems = st.Actions.OnInspectElements(pt)
			st.CachedAXElems = elems
			st.LastAXInspect = time.Now()
			st.LastAXPt = pt
		}
	}
	var wins []core.WindowInfo
	if st.Actions.OnInspectWindows != nil {
		wins = st.Actions.OnInspectWindows()
	}
	st.RebuildSnapCandidates(st.Display, wins, elems, pt)
}

// handleOverlayHover follows the unpressed pointer: the magnifier sample and, before a
// selection exists, the window / control snap candidates under the cursor.
func handleOverlayHover(st *OverlayState, x, y float32) {
	pt := core.LogicalPoint{X: float64(x), Y: float64(y)}
	st.Cursor = pt
	st.HasCursor = true
	st.RefreshMagnifier()
	if st.DragMode == "" && !st.HasSelection {
		st.rebuildSnapAt(pt)
	}
	st.Touch()
}

// handleOverlayScroll cycles the snap candidates with the wheel before a selection exists.
func handleOverlayScroll(st *OverlayState, ev ui.ScrollEvent) bool {
	if st.HasSelection || len(st.SnapCandidates) <= 1 {
		return false
	}
	switch {
	case ev.DY > 0:
		st.SnapIndex = (st.SnapIndex + 1) % len(st.SnapCandidates)
	case ev.DY < 0:
		st.SnapIndex = (st.SnapIndex - 1 + len(st.SnapCandidates)) % len(st.SnapCandidates)
	default:
		return true
	}
	st.Touch()
	return true
}

// handleOverlayPointer runs the press, drag-move and release logic of the selection canvas.
func handleOverlayPointer(st *OverlayState, ev ui.PointerEvent) {
	pt := core.LogicalPoint{X: float64(ev.X), Y: float64(ev.Y)}
	switch ev.Kind {
	case ui.PointerPress:
		overlayPress(st, ev, pt)
	case ui.PointerMove:
		overlayDragMove(st, ev, pt)
	case ui.PointerRelease, ui.PointerCancel:
		overlayRelease(st)
	}
	st.Touch()
}

func overlayPress(st *OverlayState, ev ui.PointerEvent, pt core.LogicalPoint) {
	if ev.Button == 1 {
		if st.HasSelection {
			st.HasSelection = false
			st.Selection = core.LogicalRect{}
			st.DragMode = ""
			st.ShowStylePopover = false
			st.ToolbarRect = core.LogicalRect{}
			return
		}
		if st.Actions.OnCancel != nil {
			st.Actions.OnCancel()
		}
		return
	}
	if ev.Button != 0 {
		return
	}
	if st.OCRResult != nil && !st.OCRPanelRect.Empty() && st.OCRPanelRect.Contains(pt) {
		return
	}
	if st.HasSelection && st.DragMode == "" && !st.ToolbarRect.Empty() && st.ToolbarRect.Contains(pt) {
		return
	}
	st.StatusToast = ""
	st.Cursor = pt
	st.HasCursor = true

	// Double-click inside selection confirms & copies when using Select tool.
	if ev.Clicks >= 2 && st.HasSelection && st.Selection.Contains(pt) && st.activeTool() == core.ToolSelect {
		if st.Actions.OnCopy != nil {
			st.Actions.OnCopy(st.Selection, st.annotationItems())
		}
		return
	}

	if !st.HasSelection {
		st.DragMode = "select"
		st.DragStart = pt
		st.Selection = core.LogicalRect{X: pt.X, Y: pt.Y}
		return
	}

	handle := hitTestResizeHandle(st.Selection, pt)
	if handle != HandleNone && handle != HandleMove {
		st.DragMode = "resize_sel"
		st.DragHandle = handle
		st.DragStart = pt
		st.DragOriginRect = st.Selection
		return
	}

	if st.Selection.Contains(pt) {
		tool := st.activeTool()
		if tool == core.ToolSelect {
			if st.Doc != nil {
				localPt := toRegionLocal(pt, st.Selection)
				if id, ok := st.Doc.HitTest(localPt); ok {
					st.Doc.SelectItem(id)
					st.DragMode = "move_ann"
					st.DragAnnID = id
					st.LastDragPt = pt
					return
				}
				st.Doc.SelectItem(0)
			}
			st.DragMode = "move_sel"
			st.DragStart = pt
			st.DragOriginRect = st.Selection
			return
		}

		localPt := toRegionLocal(pt, st.Selection)
		if tool == core.ToolText {
			st.EditingText = true
			st.TextAnchor = localPt
			st.EditingExistingID = 0
			return
		}
		if tool == core.ToolStepNumber && st.Doc != nil {
			style := st.Doc.Style()
			step := st.Doc.NextStepNum()
			st.Doc.AddItem(core.AnnotationItem{
				Tool:    core.ToolStepNumber,
				Points:  []core.LogicalPoint{localPt},
				Bounds:  core.LogicalRect{X: localPt.X - 14, Y: localPt.Y - 14, W: 28, H: 28},
				StepNum: step,
				Style:   style,
			})
			return
		}

		// Start vector shape/brush stroke inside selection.
		style := DefaultAnnotationStyle()
		if st.Doc != nil {
			style = st.Doc.Style()
		}
		st.DragMode = "draw"
		st.DraftItem = &core.AnnotationItem{
			Tool:   tool,
			Points: []core.LogicalPoint{localPt, localPt},
			Bounds: core.LogicalRect{X: localPt.X, Y: localPt.Y, W: 0, H: 0},
			Style:  style,
		}
		return
	}

	// Click outside existing selection starts a new selection if no annotations yet.
	if st.Doc == nil || len(st.Doc.Items()) == 0 {
		st.HasSelection = false
		st.DragMode = "select"
		st.DragStart = pt
		st.Selection = core.LogicalRect{X: pt.X, Y: pt.Y}
	}
}

func overlayDragMove(st *OverlayState, ev ui.PointerEvent, pt core.LogicalPoint) {
	// OnPointerMove only tracks the pointer while no button is down.
	st.Cursor = pt
	st.HasCursor = true
	if st.DragMode != "draw" && st.DragMode != "move_ann" {
		st.RefreshMagnifier()
	}
	if st.DragMode == "" {
		// A press that started no drag (on a floating panel's area) still tracks
		// the snap candidates under the pointer.
		if !st.HasSelection {
			st.rebuildSnapAt(pt)
		}
		return
	}
	bounds := overlayBounds(st)

	switch st.DragMode {
	case "select":
		st.Selection = normalizeRect(st.DragStart, pt, bounds)
		st.HasSelection = st.Selection.W > 1 || st.Selection.H > 1
	case "move_sel":
		dx := pt.X - st.DragStart.X
		dy := pt.Y - st.DragStart.Y
		r := st.DragOriginRect
		r.X = clampFloat(r.X+dx, 0, maxFloat(0, bounds.W-r.W))
		r.Y = clampFloat(r.Y+dy, 0, maxFloat(0, bounds.H-r.H))
		st.Selection = r
	case "resize_sel":
		st.Selection = resizeSelectionRect(st.DragOriginRect, st.DragHandle, pt.X-st.DragStart.X, pt.Y-st.DragStart.Y, bounds)
	case "draw":
		if st.DraftItem != nil {
			localPt := toRegionLocal(pt, st.Selection)
			updateDraftAnnotation(st.DraftItem, localPt, ev.Mods&ui.Shift != 0)
		}
	case "move_ann":
		if st.Doc != nil && st.DragAnnID != 0 {
			dx := pt.X - st.LastDragPt.X
			dy := pt.Y - st.LastDragPt.Y
			st.Doc.MoveItem(st.DragAnnID, dx, dy)
			st.LastDragPt = pt
		}
	}
}

func overlayRelease(st *OverlayState) {
	mode := st.DragMode
	st.DragMode = ""
	switch mode {
	case "select":
		bounds := overlayBounds(st)
		if st.Selection.W < 4 && st.Selection.H < 4 {
			// Click without drag snaps to active window or UI element.
			if cand, ok := st.ActiveSnap(); ok && !cand.Bounds.Empty() {
				st.Selection = cand.Bounds.Intersect(bounds)
				st.HasSelection = !st.Selection.Empty()
			} else {
				st.HasSelection = false
				st.Selection = core.LogicalRect{}
			}
		} else {
			st.HasSelection = true
		}
		if st.HasSelection {
			switch st.Intent {
			case IntentQuickOCR:
				triggerOverlayOCR(st)
			case IntentScroll:
				if st.Actions.OnStartScroll != nil {
					st.Actions.OnStartScroll(st.Selection)
				}
			}
		}
	case "draw":
		if st.DraftItem != nil && st.Doc != nil {
			item := *st.DraftItem
			if item.Bounds.W >= 2 || item.Bounds.H >= 2 || len(item.Points) >= 2 {
				st.Doc.AddItem(item)
			}
		}
		st.DraftItem = nil
	}
}

func drawOverlayCanvas(p *ui.Painter, st *OverlayState, full ui.Rect) {
	// 1. Backdrop + Dimming Mask
	if st.Backdrop != nil {
		p.Image(st.Backdrop, full, ui.FillBox)
		if st.HasSelection && !st.Selection.Empty() {
			drawFourBandMask(p, full, toUIRect(st.Selection), ThemeTokens.BackdropMask)
		} else if cand, ok := st.ActiveSnap(); ok && !cand.Bounds.Empty() {
			drawFourBandMask(p, full, toUIRect(cand.Bounds), ThemeTokens.BackdropMask)
		} else {
			p.Fill(full, ThemeTokens.BackdropMask, 0)
		}
	} else {
		// Stage 1 pre-freeze (transparent root): paint translucent four-band dim mask around
		// active selection or hovered snap candidate without cutting opaque black holes.
		if st.HasSelection && !st.Selection.Empty() {
			drawFourBandMask(p, full, toUIRect(st.Selection), ThemeTokens.BackdropMask)
		} else if cand, ok := st.ActiveSnap(); ok && !cand.Bounds.Empty() {
			drawFourBandMask(p, full, toUIRect(cand.Bounds), ThemeTokens.BackdropMask)
		} else {
			p.Fill(full, ThemeTokens.BackdropMask, 0)
		}
	}

	// 2. Window / AXUIElement Snap Highlight (when selection not locked)
	if !st.HasSelection {
		if cand, ok := st.ActiveSnap(); ok && !cand.Bounds.Empty() {
			sr := toUIRect(cand.Bounds)
			p.Fill(sr, s.RGBA(56, 152, 255, 0.06), 2)
			outer := ui.Rect{
				X: maxFloat32(0, sr.X-1),
				Y: maxFloat32(0, sr.Y-1),
				W: minFloat32(full.W, sr.W+2),
				H: minFloat32(full.H, sr.H+2),
			}
			p.Border(outer, s.RGBA(255, 255, 255, 0.55), 1, 2)
			p.Border(sr, ThemeTokens.SnapBorder, 2, 2)
			if cand.Label != "" {
				tagText := cand.Label
				if len(st.SnapCandidates) > 1 {
					tagText = fmt.Sprintf("%s · 滚轮 %d/%d", cand.Label, st.SnapIndex+1, len(st.SnapCandidates))
				}
				tagY := sr.Y - 26
				if tagY < 6 {
					tagY = sr.Y + 6
				}
				tagX := clampFloat32(sr.X+6, 6, maxFloat32(6, full.W-260))
				DrawPillBadge(p, tagX, tagY, tagText, ThemeTokens.SurfaceElevated, ThemeTokens.TextPrimary)
			}
		}
	}

	// 3. Selection Border, Size Pill, 8 Resize Handles & Non-Destructive Annotations
	if st.HasSelection && !st.Selection.Empty() {
		sel := toUIRect(st.Selection)
		p.Clip(sel, 0, func() {
			for _, item := range st.annotationItems() {
				drawAnnotationItem(p, st.Selection, item, st.Doc != nil && st.Doc.SelectedID() == item.ID)
			}
			if st.DraftItem != nil {
				drawAnnotationItem(p, st.Selection, *st.DraftItem, false)
			}
		})

		p.Border(ui.Rect{X: sel.X - 0.5, Y: sel.Y - 0.5, W: sel.W + 1, H: sel.H + 1}, s.RGBA(255, 255, 255, 0.45), 1, 0)
		p.Border(sel, ThemeTokens.SelectionBorder, 1.5, 0)
		drawResizeHandles(p, sel)

		// Size pill above or inside top-left of selection.
		scale := st.Display.Scale
		if scale <= 0 {
			scale = 1
		}
		pxW := int(math.Round(st.Selection.W * scale))
		pxH := int(math.Round(st.Selection.H * scale))
		sizeLabel := fmt.Sprintf("%d × %d", pxW, pxH)
		pillY := sel.Y - 28
		if pillY < 6 {
			pillY = sel.Y + 8
		}
		pillX := clampFloat32(sel.X, 6, maxFloat32(6, full.W-120))
		DrawPillBadge(p, pillX, pillY, sizeLabel, ThemeTokens.SurfaceGlass, ThemeTokens.TextPrimary)
	}

	// 4. 11x11 Pixel Magnifier HUD (visible during hover/selection drag/resize, hidden once selection is finalized)
	showMagnifier := st.HasCursor && !st.EditingText && st.DragMode != "draw" && st.DragMode != "move_ann"
	if st.HasSelection && (st.DragMode == "" || st.ToolbarRect.Contains(st.Cursor)) {
		showMagnifier = false
	}
	if showMagnifier {
		drawMagnifierHUD(p, st, full)
	}
}

func drawFourBandMask(p *ui.Painter, full, hole ui.Rect, mask s.Color) {
	x1 := clampFloat32(hole.X, 0, full.W)
	y1 := clampFloat32(hole.Y, 0, full.H)
	x2 := clampFloat32(hole.X+hole.W, 0, full.W)
	y2 := clampFloat32(hole.Y+hole.H, 0, full.H)
	if y1 > 0 {
		p.Fill(ui.Rect{X: 0, Y: 0, W: full.W, H: y1}, mask, 0)
	}
	if y2 < full.H {
		p.Fill(ui.Rect{X: 0, Y: y2, W: full.W, H: full.H - y2}, mask, 0)
	}
	if x1 > 0 && y2 > y1 {
		p.Fill(ui.Rect{X: 0, Y: y1, W: x1, H: y2 - y1}, mask, 0)
	}
	if x2 < full.W && y2 > y1 {
		p.Fill(ui.Rect{X: x2, Y: y1, W: full.W - x2, H: y2 - y1}, mask, 0)
	}
}

func drawResizeHandles(p *ui.Painter, sel ui.Rect) {
	const hs float32 = 7
	half := hs / 2
	pts := [8][2]float32{
		{sel.X, sel.Y},
		{sel.X + sel.W/2, sel.Y},
		{sel.X + sel.W, sel.Y},
		{sel.X + sel.W, sel.Y + sel.H/2},
		{sel.X + sel.W, sel.Y + sel.H},
		{sel.X + sel.W/2, sel.Y + sel.H},
		{sel.X, sel.Y + sel.H},
		{sel.X, sel.Y + sel.H/2},
	}
	for _, pt := range pts {
		hr := ui.Rect{X: pt[0] - half, Y: pt[1] - half, W: hs, H: hs}
		p.Fill(hr, ThemeTokens.HandleFill, 2)
		p.Border(hr, ThemeTokens.HandleStroke, 1.2, 2)
	}
}

func drawMagnifierHUD(p *ui.Painter, st *OverlayState, full ui.Rect) {
	const (
		gridN    = 11
		cellSize = float32(10)
		gridPx   = float32(gridN) * cellSize // 110
		pad      = float32(8)
		hudW     = gridPx + pad*2 // 126
		infoH    = float32(62)
		hudH     = pad + gridPx + infoH + pad // 188
		offset   = float32(18)
	)

	cx := float32(st.Cursor.X)
	cy := float32(st.Cursor.Y)

	hudX := cx + offset
	if hudX+hudW > full.W-8 {
		hudX = cx - offset - hudW
	}
	hudX = clampFloat32(hudX, 8, maxFloat32(8, full.W-hudW-8))

	hudY := cy + offset
	if hudY+hudH > full.H-8 {
		hudY = cy - offset - hudH
	}
	hudY = clampFloat32(hudY, 8, maxFloat32(8, full.H-hudH-8))

	hudRect := ui.Rect{X: hudX, Y: hudY, W: hudW, H: hudH}
	DrawGlassPanel(p, hudRect, 10)

	gridRect := ui.Rect{X: hudX + pad, Y: hudY + pad, W: gridPx, H: gridPx}
	p.Fill(gridRect, s.RGB(14, 16, 20), 6)

	sample := st.Magnifier
	if sample == nil {
		st.RefreshMagnifier()
		sample = st.Magnifier
	}

	if sample != nil && len(sample.Pixels) >= gridN*gridN {
		for row := 0; row < gridN; row++ {
			for col := 0; col < gridN; col++ {
				pxCol := sample.Pixels[row*gridN+col]
				cr := ui.Rect{
					X: gridRect.X + float32(col)*cellSize,
					Y: gridRect.Y + float32(row)*cellSize,
					W: cellSize,
					H: cellSize,
				}
				p.Fill(cr, ToUIColor(pxCol), 0)
			}
		}
	} else if st.Backdrop != nil {
		bw, bh := st.Backdrop.Size()
		scaleX := float32(bw) / maxFloat32(1, full.W)
		scaleY := float32(bh) / maxFloat32(1, full.H)
		src := ui.Rect{
			X: clampFloat32(cx*scaleX-5, 0, maxFloat32(0, float32(bw-11))),
			Y: clampFloat32(cy*scaleY-5, 0, maxFloat32(0, float32(bh-11))),
			W: 11,
			H: 11,
		}
		p.ImageRegion(st.Backdrop.Pixelated(), src, gridRect, ui.ImageOptions{})
	}

	// Subtle grid lines & highlighted center crosshair cell (5,5).
	for i := 1; i < gridN; i++ {
		gx := gridRect.X + float32(i)*cellSize
		gy := gridRect.Y + float32(i)*cellSize
		p.Line(gx, gridRect.Y, gx, gridRect.Y+gridPx, 0.5, s.RGBA(255, 255, 255, 0.14))
		p.Line(gridRect.X, gy, gridRect.X+gridPx, gy, 0.5, s.RGBA(255, 255, 255, 0.14))
	}
	centerCell := ui.Rect{
		X: gridRect.X + 5*cellSize,
		Y: gridRect.Y + 5*cellSize,
		W: cellSize,
		H: cellSize,
	}
	p.Border(centerCell, ThemeTokens.Accent, 1.5, 0)
	p.Border(gridRect, ThemeTokens.BorderBright, 1, 6)

	// Info area: coordinates, color swatch + formatted color, shortcut hint.
	infoY := gridRect.Y + gridPx + 6
	centerCol := core.ColorRGBA{R: 255, G: 255, B: 255, A: 255}
	if sample != nil {
		centerCol = sample.CenterCol
	}

	coordText := fmt.Sprintf("(%d, %d)", int(math.Round(st.Cursor.X)), int(math.Round(st.Cursor.Y)))
	drawText(p, hudX+pad, infoY, coordText, 10.5, ThemeTokens.TextSecondary)

	swatchRect := ui.Rect{X: hudX + pad, Y: infoY + 17, W: 14, H: 14}
	p.Fill(swatchRect, ToUIColor(centerCol), 3)
	p.Border(swatchRect, ThemeTokens.BorderBright, 1, 3)

	colorStr := FormatColor(centerCol, st.ColorFmt)
	drawText(p, hudX+pad+18, infoY+17, colorStr, 10.5, ThemeTokens.TextPrimary)
	drawText(p, hudX+pad, infoY+36, "C 复制 · Shift 切换", 9.5, ThemeTokens.TextMuted)
}

func drawAnnotationItem(p *ui.Painter, sel core.LogicalRect, item core.AnnotationItem, selected bool) {
	col := ToUIColor(item.Style.Color)
	sw := float32(item.Style.StrokeWidth)
	if sw <= 0 {
		sw = 2.5
	}
	r := ui.Rect{
		X: float32(sel.X + item.Bounds.X),
		Y: float32(sel.Y + item.Bounds.Y),
		W: float32(item.Bounds.W),
		H: float32(item.Bounds.H),
	}

	switch item.Tool {
	case core.ToolRect:
		p.Border(r, col, sw, 0)
	case core.ToolRoundRect:
		p.Border(r, col, sw, 8)
	case core.ToolEllipse:
		rad := minFloat32(r.W, r.H) / 2
		p.Border(r, col, sw, rad)
	case core.ToolLine:
		if len(item.Points) >= 2 {
			p0, p1 := item.Points[0], item.Points[len(item.Points)-1]
			p.Line(float32(sel.X+p0.X), float32(sel.Y+p0.Y), float32(sel.X+p1.X), float32(sel.Y+p1.Y), sw, col)
		}
	case core.ToolArrow:
		if len(item.Points) >= 2 {
			p0, p1 := item.Points[0], item.Points[len(item.Points)-1]
			x0, y0 := float32(sel.X+p0.X), float32(sel.Y+p0.Y)
			x1, y1 := float32(sel.X+p1.X), float32(sel.Y+p1.Y)
			p.Line(x0, y0, x1, y1, sw, col)
			drawArrowHead(p, x0, y0, x1, y1, sw, col)
		}
	case core.ToolBrush, core.ToolHighlighter:
		strokeCol := col
		width := sw
		if item.Tool == core.ToolHighlighter {
			strokeCol = col.Alpha(0.38)
			width = maxFloat32(sw*3.2, 12)
		}
		if len(item.Points) >= 2 {
			pts := make([][2]float32, len(item.Points))
			for i, pt := range item.Points {
				pts[i] = [2]float32{float32(sel.X + pt.X), float32(sel.Y + pt.Y)}
			}
			p.StrokePolyline(pts, width, strokeCol)
		}
	case core.ToolText:
		annStyle := item.Style
		fs := float32(annStyle.FontSize)
		if fs <= 0 {
			fs = 16
		}
		drawText(p, r.X, r.Y, item.Text, fs, col)
	case core.ToolMosaic:
		block := float32(max(8, item.Style.MosaicBlock))
		for y := r.Y; y < r.Y+r.H; y += block {
			for x := r.X; x < r.X+r.W; x += block {
				bw := minFloat32(block, r.X+r.W-x)
				bh := minFloat32(block, r.Y+r.H-y)
				shade := uint8(90)
				if (int((x-r.X)/block)+int((y-r.Y)/block))%2 == 0 {
					shade = 150
				}
				p.Fill(ui.Rect{X: x, Y: y, W: bw, H: bh}, s.RGBA(shade, shade+8, shade+16, 0.78), 0)
			}
		}
		p.StrokeDashed(r, ThemeTokens.BorderBright, 2, 1)
	case core.ToolBlur:
		p.Fill(r, s.RGBA(220, 228, 240, 0.42), 6)
		p.StrokeDashed(r, ThemeTokens.BorderBright, 6, 1)
	case core.ToolStepNumber:
		cx := r.X + r.W/2
		cy := r.Y + r.H/2
		if len(item.Points) > 0 {
			cx = float32(sel.X + item.Points[0].X)
			cy = float32(sel.Y + item.Points[0].Y)
		}
		badge := ui.Rect{X: cx - 13, Y: cy - 13, W: 26, H: 26}
		p.Fill(badge, col, 13)
		p.Border(badge, s.RGB(255, 255, 255), 1.5, 13)
		label := fmt.Sprintf("%d", item.StepNum)
		tx := cx - float32(len(label))*3.5
		drawText(p, tx, cy-7, label, 13, s.RGB(255, 255, 255))
	}

	if selected {
		padRect := ui.Rect{X: r.X - 3, Y: r.Y - 3, W: r.W + 6, H: r.H + 6}
		p.StrokeDashed(padRect, ThemeTokens.Accent, 3, 1)
	}
}

func drawArrowHead(p *ui.Painter, x0, y0, x1, y1, sw float32, col s.Color) {
	dx := float64(x1 - x0)
	dy := float64(y1 - y0)
	length := math.Hypot(dx, dy)
	if length < 4 {
		return
	}
	angle := math.Atan2(dy, dx)
	headLen := math.Max(10, float64(sw)*4.2)
	spread := 0.45
	lx := x1 - float32(headLen*math.Cos(angle-spread))
	ly := y1 - float32(headLen*math.Sin(angle-spread))
	rx := x1 - float32(headLen*math.Cos(angle+spread))
	ry := y1 - float32(headLen*math.Sin(angle+spread))
	var path ui.Path
	path.MoveTo(x1, y1).LineTo(lx, ly).LineTo(rx, ry).Close()
	p.FillPath(&path, col)
}

func overlayOCRResultPanel(st *OverlayState) {
	c := ui.Current()
	winW, winH := overlayWinSizeOnce(st)
	panelW := minFloat32(400, winW-32)
	panelH := minFloat32(310, winH-48)
	panelX := maxFloat32(16, winW-panelW-16)
	panelY := float32(16)
	// The panel is made for one result and goes when it does, so the barcode row is
	// read once; only the selected text and the layout mode change underneath it.
	st.OCRPanelRect = core.LogicalRect{
		X: float64(panelX),
		Y: float64(panelY),
		W: float64(panelW),
		H: float64(panelH),
	}

	closePanel := func() {
		st.OCRResult = nil
		st.OCRSelected.Set("")
		st.OCRPanelRect = core.LogicalRect{}
		st.Touch()
	}
	layoutModeLabel := func() string {
		st.ver.Get()
		if st.OCRLayoutMode == core.LayoutPreserveLines {
			return "保留换行"
		}
		return "智能分段"
	}

	ui.Column().
		Style(s.Position(s.Absolute), s.Left(panelX), s.Top(panelY), s.Width(panelW), s.Height(panelH), s.Padding(12), s.Gap(8), s.Radius(12), s.Background(ThemeTokens.SurfaceElevated), s.BorderWidth(1), s.BorderColor(ThemeTokens.BorderBright), s.Shadow(s.BoxShadow{X: 0, Y: 10, Blur: 24, Spread: 0, Color: ThemeTokens.ShadowColor}), s.ZIndex(25)).
		Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
					ui.Text("离线 OCR 识别结果").Style(s.FontSize(13), s.FontWeight(600), s.TextColor(ThemeTokens.TextPrimary))
					ui.Text(func() string {
						st.ver.Get()
						n := len([]rune(strings.TrimSpace(st.OCRSelected.Get())))
						if n <= 0 {
							return ""
						}
						return fmt.Sprintf("%d 字", n)
					}).Style(s.Padding(2, 6), s.Radius(9), s.Background(ThemeTokens.AccentSoft), s.FontSize(10.5), s.FontWeight(600), s.TextColor(ThemeTokens.Accent))
				})
				ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
					ocrPanelPillButton(layoutModeLabel, false, func() {
						if st.OCRLayoutMode == core.LayoutSmartMerge {
							st.OCRLayoutMode = core.LayoutPreserveLines
						} else {
							st.OCRLayoutMode = core.LayoutSmartMerge
						}
						st.OCRSelected.Set(formatOverlayOCR(st))
						st.Touch()
					})
					ocrPanelPillButton("复制全文", true, func() {
						text := st.OCRSelected.Peek()
						c.WriteClipboard(text)
						if st.Actions.OnCopyText != nil {
							st.Actions.OnCopyText(text)
						}
						st.StatusToast = "已复制 OCR 文本"
						st.Touch()
					})
					ocrPanelPillButton("✕", false, closePanel)
				})
			})

			if st.OCRResult != nil && len(st.OCRResult.Barcodes) > 0 {
				payload := st.OCRResult.Barcodes[0].Payload
				ui.Row().
					Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Padding(6, 8), s.Radius(8), s.Background(ThemeTokens.SurfaceCard), s.BorderWidth(1), s.BorderColor(ThemeTokens.BorderSubtle), s.Gap(8)).
					Children(func() {
						ui.Text("二维码: "+truncateRunes(payload, 32)).
							Style(s.Grow(1), s.FontSize(11.5), s.TextColor(ThemeTokens.TextSecondary))
						ocrPanelPillButton("复制码值", false, func() {
							c.WriteClipboard(payload)
							if st.Actions.OnCopyText != nil {
								st.Actions.OnCopyText(payload)
							}
							st.StatusToast = "已复制二维码内容"
							st.Touch()
						})
					})
			}

			ui.TextArea(st.OCRSelected).
				Style(s.Grow(1), s.Padding(8), s.Radius(8), s.Background(ThemeTokens.SurfaceCard), s.TextColor(ThemeTokens.TextPrimary), s.FontSize(12.5))
		})
}

func ocrPanelPillButton[V ui.StringValue](label V, primary bool, onClick func()) {
	bg := ThemeTokens.SurfaceCard
	fg := ThemeTokens.TextPrimary
	border := ThemeTokens.BorderSubtle
	if primary {
		bg = ThemeTokens.Accent
		fg = s.RGB(255, 255, 255)
		border = ThemeTokens.Accent
	}
	btn := ui.ButtonBase().
		Style(s.Height(24), s.NoShrink(true), s.Padding(0, 8), s.Radius(6), s.Background(bg), s.BorderWidth(1), s.BorderColor(border), s.Align(s.Center), s.Justify(s.Center))
	if !primary {
		btn.Style(s.Hover(s.Background(ThemeTokens.SurfaceHover)))
	}
	btn.OnClick(onClick).Children(func() {
		ui.Text(label).Style(s.FontSize(11), s.FontWeight(600), s.TextColor(fg))
	})
}

// RebuildSnapCandidates populates SnapCandidates for cursor position from windows and AX elements.
func (st *OverlayState) RebuildSnapCandidates(display core.DisplayInfo, windows []core.WindowInfo, elements []core.UIElementInfo, cursor core.LogicalPoint) {
	dispBounds := core.LogicalRect{W: display.Bounds.W, H: display.Bounds.H}
	if dispBounds.W <= 0 || dispBounds.H <= 0 {
		dispBounds = core.LogicalRect{W: 1440, H: 900}
	}

	prevCands := st.SnapCandidates

	var cands []SnapCandidate
	addUnique := func(cand SnapCandidate) {
		clipped := cand.Bounds.Intersect(dispBounds)
		if clipped.W < 12 || clipped.H < 12 {
			return
		}
		cand.Bounds = clipped
		for _, existing := range cands {
			if rectNear(existing.Bounds, cand.Bounds, 2) {
				return
			}
		}
		cands = append(cands, cand)
	}

	// 1. Accessibility UI elements under cursor, smallest area first.
	type axEntry struct {
		el    core.UIElementInfo
		local core.LogicalRect
		area  float64
	}
	var axList []axEntry
	for _, el := range elements {
		local := core.LogicalRect{
			X: el.Bounds.X - display.Bounds.X,
			Y: el.Bounds.Y - display.Bounds.Y,
			W: el.Bounds.W,
			H: el.Bounds.H,
		}.Intersect(dispBounds)
		if local.W >= 12 && local.H >= 12 && local.Contains(cursor) {
			axList = append(axList, axEntry{el: el, local: local, area: local.W * local.H})
		}
	}
	sort.SliceStable(axList, func(i, j int) bool {
		if axList[i].area != axList[j].area {
			return axList[i].area < axList[j].area
		}
		return axList[i].el.Depth > axList[j].el.Depth
	})
	for _, entry := range axList {
		lbl := friendlyAXRole(entry.el.Role)
		if entry.el.Title != "" {
			title := truncateRunes(entry.el.Title, 24)
			if lbl != "" {
				lbl = lbl + " · " + title
			} else {
				lbl = title
			}
		}
		addUnique(SnapCandidate{
			Label:  formatSnapLabel(lbl, entry.local),
			Bounds: entry.local,
			IsAX:   true,
		})
	}

	// 2. Compact high-layer system strips (e.g., Menubar) only when cursor is inside them.
	for _, w := range windows {
		if !w.IsOnScreen || w.Layer <= 3 {
			continue
		}
		local := core.LogicalRect{
			X: w.Bounds.X - display.Bounds.X,
			Y: w.Bounds.Y - display.Bounds.Y,
			W: w.Bounds.W,
			H: w.Bounds.H,
		}.Intersect(dispBounds)
		if local.W >= 12 && local.H >= 12 && local.Contains(cursor) {
			lbl := formatWindowName(w.OwnerName, w.Title)
			addUnique(SnapCandidate{
				Label:  formatSnapLabel(lbl, local),
				Bounds: local,
			})
		}
	}

	// 3. Normal & floating app windows (Layer <= 3), preserving front-to-back CGWindowList Z-order.
	for _, w := range windows {
		if !w.IsOnScreen || w.Layer > 3 {
			continue
		}
		local := core.LogicalRect{
			X: w.Bounds.X - display.Bounds.X,
			Y: w.Bounds.Y - display.Bounds.Y,
			W: w.Bounds.W,
			H: w.Bounds.H,
		}.Intersect(dispBounds)
		if local.W >= 12 && local.H >= 12 && local.Contains(cursor) {
			lbl := formatWindowName(w.OwnerName, w.Title)
			addUnique(SnapCandidate{
				Label:  formatSnapLabel(lbl, local),
				Bounds: local,
			})
		}
	}

	// 4. Full-screen display fallback so wheel cycling or empty desktop click works cleanly.
	addUnique(SnapCandidate{
		Label:  formatSnapLabel("全屏", dispBounds),
		Bounds: dispBounds,
	})

	st.SnapCandidates = cands
	// Preserve scroll-wheel cycled SnapIndex ONLY while hovering the exact same candidate hierarchy;
	// whenever cursor moves onto a new window or UI control, snap immediately to index 0.
	if !sameSnapHierarchy(prevCands, cands) || st.SnapIndex < 0 || st.SnapIndex >= len(cands) {
		st.SnapIndex = 0
	}
}

func sameSnapHierarchy(a, b []SnapCandidate) bool {
	if len(a) == 0 || len(a) != len(b) {
		return false
	}
	for i := range a {
		if !rectNear(a[i].Bounds, b[i].Bounds, 2) {
			return false
		}
	}
	return true
}

func rectNear(a, b core.LogicalRect, tol float64) bool {
	return math.Abs(a.X-b.X) <= tol &&
		math.Abs(a.Y-b.Y) <= tol &&
		math.Abs(a.W-b.W) <= tol &&
		math.Abs(a.H-b.H) <= tol
}

func friendlyAXRole(role string) string {
	switch strings.TrimSpace(role) {
	case "AXButton", "AXPopUpButton", "AXMenuButton", "AXRadioButton", "AXCheckBox":
		return "按钮"
	case "AXToolbar":
		return "工具栏"
	case "AXTabGroup":
		return "标签栏"
	case "AXScrollArea":
		return "滚动区"
	case "AXTextField", "AXTextArea", "AXSearchField", "AXComboBox":
		return "输入框"
	case "AXGroup", "AXSplitGroup", "AXSplitter":
		return "面板"
	case "AXWebArea":
		return "网页区域"
	case "AXOutline", "AXTable", "AXList", "AXRow":
		return "列表"
	case "AXImage":
		return "图像"
	case "AXSheet", "AXDialog", "AXPopover":
		return "弹窗"
	default:
		r := strings.TrimPrefix(strings.TrimSpace(role), "AX")
		if r == "" {
			return "控件"
		}
		return r
	}
}

func formatWindowName(owner, title string) string {
	owner = strings.TrimSpace(owner)
	title = strings.TrimSpace(title)
	if owner == "" {
		return truncateRunes(title, 28)
	}
	if title == "" || title == owner {
		return owner
	}
	return owner + " — " + truncateRunes(title, 24)
}

func formatSnapLabel(name string, bounds core.LogicalRect) string {
	dims := fmt.Sprintf("%d×%d", int(math.Round(bounds.W)), int(math.Round(bounds.H)))
	if strings.TrimSpace(name) == "" {
		return dims
	}
	return name + " · " + dims
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	r := []rune(strings.TrimSpace(s))
	if len(r) <= maxRunes {
		return string(r)
	}
	return string(r[:maxRunes]) + "…"
}

// RefreshMagnifier updates st.Magnifier using OnSampleMagnifier or BackdropImg fallback.
func (st *OverlayState) RefreshMagnifier() {
	if st.Actions.OnSampleMagnifier != nil {
		if sample := st.Actions.OnSampleMagnifier(st.Cursor); sample != nil {
			st.Magnifier = sample
			return
		}
	}
	if st.BackdropImg != nil {
		st.Magnifier = sampleImageMagnifier(st.BackdropImg, st.Display, st.Cursor, 11)
	}
}

func (st *OverlayState) annotationItems() []core.AnnotationItem {
	if st.Doc == nil {
		return nil
	}
	return st.Doc.Items()
}

func (st *OverlayState) displayLocalBounds() core.LogicalRect {
	return core.LogicalRect{W: st.Display.Bounds.W, H: st.Display.Bounds.H}
}

// AdjustSelection1px adjusts selection position or right/bottom edge by (dx, dy) clamped to bounds.
func AdjustSelection1px(rect, bounds core.LogicalRect, dx, dy float64, resizeEdge bool) core.LogicalRect {
	if resizeEdge {
		rect.W = clampFloat(rect.W+dx, 4, maxFloat(4, bounds.Right()-rect.X))
		rect.H = clampFloat(rect.H+dy, 4, maxFloat(4, bounds.Bottom()-rect.Y))
		return rect
	}
	rect.X = clampFloat(rect.X+dx, bounds.X, maxFloat(bounds.X, bounds.Right()-rect.W))
	rect.Y = clampFloat(rect.Y+dy, bounds.Y, maxFloat(bounds.Y, bounds.Bottom()-rect.H))
	return rect
}

func sampleImageMagnifier(img *image.NRGBA, display core.DisplayInfo, cursor core.LogicalPoint, gridSize int) *MagnifierSample {
	if img == nil || gridSize <= 0 {
		return nil
	}
	b := img.Bounds()
	scale := display.Scale
	if scale <= 0 {
		scale = 1
	}
	cx := int(math.Round(cursor.X * scale))
	cy := int(math.Round(cursor.Y * scale))
	half := gridSize / 2
	pixels := make([]core.ColorRGBA, gridSize*gridSize)
	for r := 0; r < gridSize; r++ {
		py := clampInt(cy+r-half, b.Min.Y, b.Max.Y-1)
		for c := 0; c < gridSize; c++ {
			px := clampInt(cx+c-half, b.Min.X, b.Max.X-1)
			col := img.NRGBAAt(px, py)
			pixels[r*gridSize+c] = core.ColorRGBA{R: col.R, G: col.G, B: col.B, A: col.A}
		}
	}
	center := pixels[half*gridSize+half]
	return &MagnifierSample{
		Center:    cursor,
		GridSize:  gridSize,
		Pixels:    pixels,
		CenterCol: center,
	}
}

func frameToNRGBA(frame *core.CapturedFrame) *image.NRGBA {
	if frame == nil || frame.Width <= 0 || frame.Height <= 0 || len(frame.Pixels) == 0 {
		return nil
	}
	bpr := frame.BytesPerRow
	if bpr < frame.Width*4 {
		bpr = frame.Width * 4
	}
	if len(frame.Pixels) < bpr*frame.Height {
		return nil
	}
	if isWindows && frame.Format == core.PixelFormatRGBA8 {
		return &image.NRGBA{Pix: frame.Pixels, Stride: bpr, Rect: image.Rect(0, 0, frame.Width, frame.Height)}
	}
	out := image.NewNRGBA(image.Rect(0, 0, frame.Width, frame.Height))
	for y := 0; y < frame.Height; y++ {
		srcRow := frame.Pixels[y*bpr : y*bpr+frame.Width*4]
		dstRow := out.Pix[y*out.Stride : y*out.Stride+frame.Width*4]
		if frame.Format == core.PixelFormatRGBA8 {
			copy(dstRow, srcRow)
			continue
		}
		for x := 0; x < frame.Width; x++ {
			si := x * 4
			dstRow[si+0] = srcRow[si+2]
			dstRow[si+1] = srcRow[si+1]
			dstRow[si+2] = srcRow[si+0]
			dstRow[si+3] = srcRow[si+3]
		}
	}
	return out
}

func hitTestResizeHandle(sel core.LogicalRect, pt core.LogicalPoint) ResizeHandle {
	const r = 7.0
	near := func(ax, ay float64) bool {
		return math.Abs(pt.X-ax) <= r && math.Abs(pt.Y-ay) <= r
	}
	mx := sel.X + sel.W/2
	my := sel.Y + sel.H/2
	switch {
	case near(sel.X, sel.Y):
		return HandleNW
	case near(mx, sel.Y):
		return HandleN
	case near(sel.Right(), sel.Y):
		return HandleNE
	case near(sel.Right(), my):
		return HandleE
	case near(sel.Right(), sel.Bottom()):
		return HandleSE
	case near(mx, sel.Bottom()):
		return HandleS
	case near(sel.X, sel.Bottom()):
		return HandleSW
	case near(sel.X, my):
		return HandleW
	case sel.Contains(pt):
		return HandleMove
	default:
		return HandleNone
	}
}

func normalizeRect(a, b core.LogicalPoint, bounds core.LogicalRect) core.LogicalRect {
	x1 := clampFloat(math.Min(a.X, b.X), bounds.X, bounds.Right())
	y1 := clampFloat(math.Min(a.Y, b.Y), bounds.Y, bounds.Bottom())
	x2 := clampFloat(math.Max(a.X, b.X), bounds.X, bounds.Right())
	y2 := clampFloat(math.Max(a.Y, b.Y), bounds.Y, bounds.Bottom())
	return core.LogicalRect{X: x1, Y: y1, W: x2 - x1, H: y2 - y1}
}

func resizeSelectionRect(orig core.LogicalRect, h ResizeHandle, dx, dy float64, bounds core.LogicalRect) core.LogicalRect {
	x1, y1, x2, y2 := orig.X, orig.Y, orig.Right(), orig.Bottom()
	const minSize = 4.0
	switch h {
	case HandleNW:
		x1 = minFloat(x1+dx, x2-minSize)
		y1 = minFloat(y1+dy, y2-minSize)
	case HandleN:
		y1 = minFloat(y1+dy, y2-minSize)
	case HandleNE:
		x2 = maxFloat(x2+dx, x1+minSize)
		y1 = minFloat(y1+dy, y2-minSize)
	case HandleE:
		x2 = maxFloat(x2+dx, x1+minSize)
	case HandleSE:
		x2 = maxFloat(x2+dx, x1+minSize)
		y2 = maxFloat(y2+dy, y1+minSize)
	case HandleS:
		y2 = maxFloat(y2+dy, y1+minSize)
	case HandleSW:
		x1 = minFloat(x1+dx, x2-minSize)
		y2 = maxFloat(y2+dy, y1+minSize)
	case HandleW:
		x1 = minFloat(x1+dx, x2-minSize)
	}
	return normalizeRect(core.LogicalPoint{X: x1, Y: y1}, core.LogicalPoint{X: x2, Y: y2}, bounds)
}

func toRegionLocal(pt core.LogicalPoint, sel core.LogicalRect) core.LogicalPoint {
	return core.LogicalPoint{X: pt.X - sel.X, Y: pt.Y - sel.Y}
}

func updateDraftAnnotation(item *core.AnnotationItem, pt core.LogicalPoint, shift bool) {
	if item == nil || len(item.Points) == 0 {
		return
	}
	start := item.Points[0]
	end := pt
	if shift {
		dx := end.X - start.X
		dy := end.Y - start.Y
		switch item.Tool {
		case core.ToolRect, core.ToolRoundRect, core.ToolEllipse, core.ToolMosaic, core.ToolBlur:
			side := math.Max(math.Abs(dx), math.Abs(dy))
			if dx < 0 {
				end.X = start.X - side
			} else {
				end.X = start.X + side
			}
			if dy < 0 {
				end.Y = start.Y - side
			} else {
				end.Y = start.Y + side
			}
		case core.ToolLine, core.ToolArrow:
			angle := math.Round(math.Atan2(dy, dx)/(math.Pi/4)) * (math.Pi / 4)
			dist := math.Hypot(dx, dy)
			end = core.LogicalPoint{X: start.X + dist*math.Cos(angle), Y: start.Y + dist*math.Sin(angle)}
		}
	}

	switch item.Tool {
	case core.ToolBrush, core.ToolHighlighter:
		last := item.Points[len(item.Points)-1]
		if math.Hypot(pt.X-last.X, pt.Y-last.Y) >= 2.0 {
			item.Points = append(item.Points, pt)
		}
		item.Bounds = pointsBounds(item.Points)
	default:
		if len(item.Points) < 2 {
			item.Points = append(item.Points, end)
		} else {
			item.Points[1] = end
		}
		item.Bounds = core.LogicalRect{
			X: math.Min(start.X, end.X),
			Y: math.Min(start.Y, end.Y),
			W: math.Abs(end.X - start.X),
			H: math.Abs(end.Y - start.Y),
		}
	}
}

func pointsBounds(pts []core.LogicalPoint) core.LogicalRect {
	if len(pts) == 0 {
		return core.LogicalRect{}
	}
	minX, maxX := pts[0].X, pts[0].X
	minY, maxY := pts[0].Y, pts[0].Y
	for _, p := range pts[1:] {
		minX = math.Min(minX, p.X)
		maxX = math.Max(maxX, p.X)
		minY = math.Min(minY, p.Y)
		maxY = math.Max(maxY, p.Y)
	}
	return core.LogicalRect{X: minX, Y: minY, W: maxX - minX, H: maxY - minY}
}

// SimpleAnnotationDoc is a self-contained fallback AnnotationDocPort used when no external engine is injected.
type SimpleAnnotationDoc struct {
	tool       core.ToolType
	style      core.AnnotationStyle
	items      []core.AnnotationItem
	undoStack  [][]core.AnnotationItem
	redoStack  [][]core.AnnotationItem
	nextID     uint64
	selectedID uint64
}

// NewSimpleAnnotationDoc creates a standalone in-memory AnnotationDocPort.
func NewSimpleAnnotationDoc() *SimpleAnnotationDoc {
	return &SimpleAnnotationDoc{
		tool:   core.ToolSelect,
		style:  DefaultAnnotationStyle(),
		nextID: 1,
	}
}

func (d *SimpleAnnotationDoc) ActiveTool() core.ToolType       { return d.tool }
func (d *SimpleAnnotationDoc) SetActiveTool(t core.ToolType)   { d.tool = t }
func (d *SimpleAnnotationDoc) Style() core.AnnotationStyle     { return d.style }
func (d *SimpleAnnotationDoc) SetStyle(s core.AnnotationStyle) { d.style = s }
func (d *SimpleAnnotationDoc) SelectedID() uint64              { return d.selectedID }
func (d *SimpleAnnotationDoc) SelectItem(id uint64)            { d.selectedID = id }
func (d *SimpleAnnotationDoc) CanUndo() bool                   { return len(d.undoStack) > 0 }
func (d *SimpleAnnotationDoc) CanRedo() bool                   { return len(d.redoStack) > 0 }
func (d *SimpleAnnotationDoc) Items() []core.AnnotationItem {
	out := make([]core.AnnotationItem, len(d.items))
	copy(out, d.items)
	return out
}

func (d *SimpleAnnotationDoc) snapshot() {
	snap := make([]core.AnnotationItem, len(d.items))
	copy(snap, d.items)
	d.undoStack = append(d.undoStack, snap)
	d.redoStack = nil
}

func (d *SimpleAnnotationDoc) AddItem(item core.AnnotationItem) uint64 {
	d.snapshot()
	item.ID = d.nextID
	d.nextID++
	d.items = append(d.items, item)
	d.selectedID = item.ID
	return item.ID
}

func (d *SimpleAnnotationDoc) UpdateItem(item core.AnnotationItem) bool {
	for i := range d.items {
		if d.items[i].ID == item.ID {
			d.snapshot()
			d.items[i] = item
			return true
		}
	}
	return false
}

func (d *SimpleAnnotationDoc) MoveItem(id uint64, dx, dy float64) bool {
	for i := range d.items {
		if d.items[i].ID == id {
			d.items[i].Bounds.X += dx
			d.items[i].Bounds.Y += dy
			for j := range d.items[i].Points {
				d.items[i].Points[j].X += dx
				d.items[i].Points[j].Y += dy
			}
			return true
		}
	}
	return false
}

func (d *SimpleAnnotationDoc) HitTest(pt core.LogicalPoint) (uint64, bool) {
	for i := len(d.items) - 1; i >= 0; i-- {
		b := d.items[i].Bounds
		expanded := core.LogicalRect{X: b.X - 6, Y: b.Y - 6, W: b.W + 12, H: b.H + 12}
		if expanded.Contains(pt) {
			return d.items[i].ID, true
		}
	}
	return 0, false
}

func (d *SimpleAnnotationDoc) Undo() bool {
	if len(d.undoStack) == 0 {
		return false
	}
	cur := make([]core.AnnotationItem, len(d.items))
	copy(cur, d.items)
	d.redoStack = append(d.redoStack, cur)
	d.items = d.undoStack[len(d.undoStack)-1]
	d.undoStack = d.undoStack[:len(d.undoStack)-1]
	return true
}

func (d *SimpleAnnotationDoc) Redo() bool {
	if len(d.redoStack) == 0 {
		return false
	}
	cur := make([]core.AnnotationItem, len(d.items))
	copy(cur, d.items)
	d.undoStack = append(d.undoStack, cur)
	d.items = d.redoStack[len(d.redoStack)-1]
	d.redoStack = d.redoStack[:len(d.redoStack)-1]
	return true
}

func (d *SimpleAnnotationDoc) NextStepNum() int {
	maxStep := 0
	for _, it := range d.items {
		if it.Tool == core.ToolStepNumber && it.StepNum > maxStep {
			maxStep = it.StepNum
		}
	}
	return maxStep + 1
}

func (d *SimpleAnnotationDoc) Clear() {
	d.items = nil
	d.undoStack = nil
	d.redoStack = nil
	d.selectedID = 0
}

func toUIRect(r core.LogicalRect) ui.Rect {
	return ui.Rect{X: float32(r.X), Y: float32(r.Y), W: float32(r.W), H: float32(r.H)}
}

func clampFloat(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func clampFloat32(v, lo, hi float32) float32 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func minFloat(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}

func maxFloat(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}

func minFloat32(a, b float32) float32 {
	if a < b {
		return a
	}
	return b
}

func maxFloat32(a, b float32) float32 {
	if a > b {
		return a
	}
	return b
}
