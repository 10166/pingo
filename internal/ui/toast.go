package ui

import (
	"sync"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// ToastState holds the payload of a floating notification as signals, so the
// reused toast window follows whatever Show sets.
type ToastState struct {
	Title  *ui.Signal[string]
	Detail *ui.Signal[string]
	Kind   *ui.Signal[string] // "info", "success", "warning", "error"
}

// NewToastState creates an empty ToastState.
func NewToastState() *ToastState {
	return &ToastState{
		Title:  ui.NewSignal(""),
		Detail: ui.NewSignal(""),
		Kind:   ui.NewSignal("info"),
	}
}

// ToastController manages a lightweight, click-through floating notification panel
// used when no main window is visible (e.g., Quick OCR / Color Copy feedback).
type ToastController struct {
	mu    sync.Mutex
	win   *mygo.Window
	state *ToastState
	seq   uint64
}

// NewToastController creates a reusable floating ToastController.
func NewToastController() *ToastController {
	return &ToastController{
		state: NewToastState(),
	}
}

// Show displays a lightweight floating toast near the top-right of the primary display
// and automatically hides it after duration (default 1.5s when <= 0).
func (tc *ToastController) Show(display mygo.Rectangle, title, detail, kind string, duration time.Duration) {
	if duration <= 0 {
		duration = 1500 * time.Millisecond
	}

	const toastW = 320
	const toastH = 66
	x := display.X + display.Width - toastW - 20
	y := display.Y + 42

	tc.mu.Lock()
	tc.seq++
	seq := tc.seq
	st := tc.state
	win := tc.win
	tc.mu.Unlock()

	syncWindowState(win, func() {
		st.Title.Set(title)
		st.Detail.Set(detail)
		st.Kind.Set(kind)
	})

	if win == nil || win.IsDestroyed() {
		if !mygo.App.IsReady() {
			return
		}
		win = mygo.NewWindow(mygo.WindowOptions{
			Title:             "PinGo Toast",
			X:                 x,
			Y:                 y,
			Width:             toastW,
			Height:            toastH,
			Frameless:         true,
			Transparent:       true,
			Panel:             true,
			IgnoreMouseEvents: true,
			DisableResize:     true,
			DisableMove:       true,
			Content: ui.View(func() {
				c := ui.Current()
				c.SetTheme(PinGoDarkTheme())
				ToastOverlayView(st)
			}),
		})
		win.SetAlwaysOnTop(true)
		win.SetVisibleOnAllWorkspaces(true)
		win.SetContentProtection(true)
		tc.mu.Lock()
		tc.win = win
		tc.mu.Unlock()
	} else {
		win.SetBounds(mygo.Rectangle{X: x, Y: y, Width: toastW, Height: toastH})
	}

	win.ShowInactive()

	time.AfterFunc(duration, func() {
		tc.mu.Lock()
		same := tc.seq == seq
		w := tc.win
		tc.mu.Unlock()
		if same && w != nil && !w.IsDestroyed() {
			w.Hide()
		}
	})
}

// Hide immediately hides the toast window.
func (tc *ToastController) Hide() {
	tc.mu.Lock()
	win := tc.win
	tc.mu.Unlock()
	if win != nil && !win.IsDestroyed() {
		win.Hide()
	}
}

// toastAccent maps a toast kind to its accent color.
func toastAccent(kind *ui.Signal[string]) s.Color {
	switch kind.Get() {
	case "success":
		return ThemeTokens.Success
	case "warning":
		return ThemeTokens.Warning
	case "error":
		return ThemeTokens.Danger
	}
	return ThemeTokens.Accent
}

// ToastOverlayView renders the compact glassmorphic floating toast card.
func ToastOverlayView(st *ToastState) {
	if st == nil {
		return
	}
	ui.Current().Root().Style(s.Background(s.Transparent))
	// The toast window has a fixed size; the fallbacks cover a first frame laid out
	// before the window reports one.
	size := ui.Current().Size().Peek()
	w, h := size.Width, size.Height
	if w <= 0 {
		w = 320
	}
	if h <= 0 {
		h = 66
	}

	ui.Row().
		Style(s.Width(w), s.Height(h), s.Padding(10, 14), s.Gap(10), s.Align(s.Center), s.Radius(12), s.Background(ThemeTokens.SurfaceElevated), s.BorderWidth(1), s.BorderColor(ThemeTokens.BorderBright), s.Shadow(s.BoxShadow{X: 0, Y: 8, Blur: 18, Spread: 0, Color: ThemeTokens.ShadowColor})).
		Children(func() {
			ui.Box().Style(s.Width(4), s.Height(34), s.Radius(2), s.Background(func() s.Color { return toastAccent(st.Kind) }))
			ui.Column().Style(s.Grow(1), s.Gap(2)).Children(func() {
				ui.Text(st.Title).
					Style(s.FontSize(12.5), s.FontWeight(600), s.TextColor(ThemeTokens.TextPrimary), s.SingleLine(true))
				ui.Show(func() bool { return st.Detail.Get() != "" }, func() {
					ui.Text(st.Detail).
						Style(s.FontSize(11), s.TextColor(ThemeTokens.TextSecondary), s.SingleLine(true))
				})
			})
		})
}
