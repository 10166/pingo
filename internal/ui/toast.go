package ui

import (
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// ToastState holds the payload for a lightweight floating notification.
type ToastState struct {
	Title  string
	Detail string
	Kind   string // "info", "success", "warning", "error"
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
		state: &ToastState{},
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
	st.Title = title
	st.Detail = detail
	st.Kind = kind
	win := tc.win
	tc.mu.Unlock()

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
			Content: ui.View(func(c *ui.Context) {
				c.SetTheme(PinGoDarkTheme())
				ToastOverlayView(c, st)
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
	win.Invalidate()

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

// ToastOverlayView renders the compact glassmorphic floating toast card.
func ToastOverlayView(c *ui.Context, st *ToastState) {
	if st == nil {
		return
	}
	c.Root().Background(ui.Transparent)
	w, h := c.Size()
	if w <= 0 {
		w = 320
	}
	if h <= 0 {
		h = 66
	}

	accent := ThemeTokens.Accent
	switch st.Kind {
	case "success":
		accent = ThemeTokens.Success
	case "warning":
		accent = ThemeTokens.Warning
	case "error":
		accent = ThemeTokens.Danger
	}

	ui.Row(c).
		Width(w).
		Height(h).
		Padding(10, 14).
		Gap(10).
		AlignItems(ui.Center).
		Radius(12).
		Background(ThemeTokens.SurfaceElevated).
		Border(1, ThemeTokens.BorderBright).
		Shadow(0, 8, 18, 0, ThemeTokens.ShadowColor).
		Children(func() {
			ui.Box(c).Width(4).Height(34).Radius(2).Background(accent)
			ui.Column(c).Grow(1).Gap(2).Children(func() {
				ui.Text(c, st.Title).
					FontSize(12.5).
					FontWeight(600).
					TextColor(ThemeTokens.TextPrimary).
					SingleLine()
				if st.Detail != "" {
					ui.Text(c, st.Detail).
						FontSize(11).
						TextColor(ThemeTokens.TextSecondary).
						SingleLine()
				}
			})
		})
}

// ShowContextToast displays an in-window toast via ui.Context.AddToast.
func ShowContextToast(c *ui.Context, title, desc, kind string) {
	if c == nil {
		return
	}
	c.AddToast(ui.Toast{
		Title:       title,
		Description: desc,
		Type:        kind,
		Timeout:     1500 * time.Millisecond,
	})
}
