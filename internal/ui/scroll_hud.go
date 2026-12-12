package ui

import (
	"image"
	"math"
	"sync"

	"github.com/10166/pingo/internal/core"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// ScrollHUDState holds the scrolling HUD's telemetry and preview as signals, so the
// view follows every UpdatePreview. Signals are written on the UI thread.
type ScrollHUDState struct {
	Viewport       core.LogicalRect
	Preview        *ui.Signal[ui.ImageSource]
	StitchedWidth  *ui.Signal[int]
	StitchedHeight *ui.Signal[int]
	FrameCount     *ui.Signal[int]
	Paused         *ui.Signal[bool]
	Warning        *ui.Signal[string]
	Actions        ScrollActions
}

// NewScrollHUDState creates an idle ScrollHUDState bound to actions.
func NewScrollHUDState(actions ScrollActions) *ScrollHUDState {
	return &ScrollHUDState{
		Preview:        ui.NewSignalFunc[ui.ImageSource](nil, nil),
		StitchedWidth:  ui.NewSignal(0),
		StitchedHeight: ui.NewSignal(0),
		FrameCount:     ui.NewSignal(0),
		Paused:         ui.NewSignal(false),
		Warning:        ui.NewSignal(""),
		Actions:        actions,
	}
}

// Release frees the live preview bitmap memory and zeroes the telemetry.
// It writes signals, so it runs on the UI thread.
func (st *ScrollHUDState) Release() {
	if st == nil {
		return
	}
	if prev, ok := st.Preview.Peek().(*ui.Bitmap); ok && prev != nil {
		prev.ReleasePixels()
	}
	st.Preview.Set(nil)
	st.StitchedWidth.Set(0)
	st.StitchedHeight.Set(0)
	st.FrameCount.Set(0)
	st.Paused.Set(false)
	st.Warning.Set("")
}

// ScrollHUDController manages the floating scrolling capture preview & control window.
type ScrollHUDController struct {
	mu    sync.Mutex
	win   *mygo.Window
	state *ScrollHUDState
}

// NewScrollHUDController creates a controller for the scrolling capture HUD.
func NewScrollHUDController(actions ScrollActions) *ScrollHUDController {
	return &ScrollHUDController{
		state: NewScrollHUDState(actions),
	}
}

// State returns the underlying ScrollHUDState.
func (sc *ScrollHUDController) State() *ScrollHUDState {
	return sc.state
}

// ComputeScrollHUDBounds positions the HUD strip right of viewport (or left if clamped).
func ComputeScrollHUDBounds(viewport, screen core.LogicalRect) core.LogicalRect {
	const hudW = 216.0
	const hudH = 380.0
	const gap = 12.0

	x := viewport.Right() + gap
	if x+hudW > screen.Right()-8 {
		x = viewport.X - gap - hudW
	}
	x = clampFloat(x, screen.X+8, maxFloat(screen.X+8, screen.Right()-hudW-8))
	y := clampFloat(viewport.Y, screen.Y+8, maxFloat(screen.Y+8, screen.Bottom()-hudH-8))
	return core.LogicalRect{X: x, Y: y, W: hudW, H: hudH}
}

// Open shows the floating Scroll HUD beside viewport on display.
func (sc *ScrollHUDController) Open(viewport, screen core.LogicalRect) {
	sc.mu.Lock()
	win := sc.win
	st := sc.state
	sc.mu.Unlock()
	hudBounds := ComputeScrollHUDBounds(viewport, screen)

	syncWindowState(win, func() {
		st.Release()
		st.Viewport = viewport
		st.Paused.Set(false)
	})

	if win == nil || win.IsDestroyed() {
		if !mygo.App.IsReady() {
			return
		}
		win = mygo.NewWindow(mygo.WindowOptions{
			Title:         "PinGo Scroll Capture",
			X:             int(math.Round(hudBounds.X)),
			Y:             int(math.Round(hudBounds.Y)),
			Width:         int(math.Round(hudBounds.W)),
			Height:        int(math.Round(hudBounds.H)),
			Frameless:     true,
			Transparent:   true,
			Panel:         true,
			DisableResize: true,
			Content: ui.View(func() {
				c := ui.Current()
				c.SetTheme(PinGoDarkTheme())
				ScrollHUDView(st)
			}),
		})
		win.SetAlwaysOnTop(true)
		win.SetVisibleOnAllWorkspaces(true)
		win.SetContentProtection(true)
		sc.mu.Lock()
		sc.win = win
		sc.mu.Unlock()
	} else {
		win.SetBounds(mygo.Rectangle{
			X:      int(math.Round(hudBounds.X)),
			Y:      int(math.Round(hudBounds.Y)),
			Width:  int(math.Round(hudBounds.W)),
			Height: int(math.Round(hudBounds.H)),
		})
	}

	win.ShowInactive()
}

// UpdatePreview pushes the latest stitched preview image & height telemetry to the HUD.
// The state is kept without a window too, for a headless run.
func (sc *ScrollHUDController) UpdatePreview(preview *image.NRGBA, totalW, totalH, frames int, warning string) {
	sc.mu.Lock()
	st := sc.state
	sc.mu.Unlock()

	runOnUI(func() {
		st.StitchedWidth.Set(totalW)
		st.StitchedHeight.Set(totalH)
		st.FrameCount.Set(frames)
		st.Warning.Set(warning)
		if preview != nil {
			// The bitmap is kept and updated in place: every Image showing it
			// paints again, with no binding run. Setting the signal to the
			// same bitmap again would do nothing.
			prev, _ := st.Preview.Peek().(*ui.Bitmap)
			if prev == nil {
				st.Preview.Set(ui.NewBitmap(preview))
			} else {
				prev.Update(preview)
			}
		}
	})
}

// Close hides the Scroll HUD and releases its preview bitmap memory.
func (sc *ScrollHUDController) Close() {
	sc.mu.Lock()
	win := sc.win
	st := sc.state
	sc.mu.Unlock()

	runOnUI(func() {
		st.Release()
		if win != nil && !win.IsDestroyed() {
			win.Hide()
		}
	})
}

// ScrollHUDView renders the scrolling long-screenshot preview strip and controls.
func ScrollHUDView(st *ScrollHUDState) {
	if st == nil {
		return
	}
	ui.Current().Root().Style(s.Background(s.Transparent))
	// The HUD window has a fixed size; the fallbacks cover a first frame laid out
	// before the window reports one.
	size := ui.Current().Size().Peek()
	w, h := size.Width, size.Height
	if w <= 0 {
		w = 216
	}
	if h <= 0 {
		h = 380
	}

	ui.Shortcut(0, ui.KeyEscape, func() {
		if st.Actions.OnCancel != nil {
			st.Actions.OnCancel()
		}
	})
	ui.Shortcut(0, ui.KeyEnter, func() {
		if st.Actions.OnDone != nil {
			st.Actions.OnDone()
		}
	})

	ui.Column().
		Style(s.Width(w), s.Height(h), s.Padding(10), s.Gap(8), s.Radius(12), s.Background(ThemeTokens.SurfaceGlass), s.BorderWidth(1), s.BorderColor(ThemeTokens.BorderBright), s.Shadow(s.BoxShadow{X: 0, Y: 8, Blur: 22, Spread: 0, Color: ThemeTokens.ShadowColor})).
		Children(func() {
			// Header & Live Height Readout
			ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
				ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
					ui.Box().Style(s.Width(8), s.Height(8), s.Radius(4), s.Background(func() s.Color {
						if st.Paused.Get() {
							return ThemeTokens.Warning
						}
						return ThemeTokens.Success
					}))
					ui.Text("滚动长截图").Style(s.FontSize(12.5), s.FontWeight(600), s.TextColor(ThemeTokens.TextPrimary))
				})
				ui.Textf("%d帧", st.FrameCount).Style(s.FontSize(10.5), s.TextColor(ThemeTokens.TextMuted))
			})

			ui.Row().
				Style(s.Padding(4, 8), s.Radius(6), s.Background(ThemeTokens.SurfaceCard), s.Justify(s.SpaceBetween), s.Align(s.Center)).
				Children(func() {
					ui.Text("已拼接高度").Style(s.FontSize(11), s.TextColor(ThemeTokens.TextSecondary))
					ui.Textf("%d × %d px", st.StitchedWidth, st.StitchedHeight).
						Style(s.FontSize(11.5), s.FontWeight(600), s.TextColor(ThemeTokens.Accent))
				})

			// Warning banner (e.g. scrolling too fast / reverse scroll)
			ui.Show(func() bool { return st.Warning.Get() != "" }, func() {
				ui.Box().
					Style(s.Padding(5, 8), s.Radius(6), s.Background(s.RGBA(245, 158, 11, 0.18)), s.BorderWidth(1), s.BorderColor(ThemeTokens.Warning)).
					Children(func() {
						ui.Text(st.Warning).Style(s.FontSize(10.5), s.TextColor(ThemeTokens.Warning))
					})
			})

			// Preview Strip
			ui.Box().
				Style(s.Grow(1), s.Width(s.Fill), s.Radius(8), s.Background(s.RGB(14, 16, 20)), s.BorderWidth(1), s.BorderColor(ThemeTokens.BorderSubtle), s.Padding(4), s.Align(s.Center), s.Justify(s.Center)).
				Children(func() {
					ui.Show(func() bool { return st.Preview.Get() != nil }, func() {
						ui.Image(st.Preview).Fit(ui.Contain).Style(s.Width(s.Fill), s.Height(s.Fill))
					}, func() {
						ui.Text("请向下缓慢滚动目标区域...").
							Style(s.FontSize(11), s.TextColor(ThemeTokens.TextMuted), s.TextAlign(s.Center))
					})
				})

			// Control Buttons: Pause/Resume, Done, Cancel
			ui.Row().Style(s.Gap(6), s.Width(s.Fill)).Children(func() {
				toolbarActionPill(func() string {
					if st.Paused.Get() {
						return "继续"
					}
					return "暂停"
				}, "暂停/继续拼接", nil, func() {
					paused := !st.Paused.Peek()
					st.Paused.Set(paused)
					if paused {
						if st.Actions.OnPause != nil {
							st.Actions.OnPause()
						}
					} else if st.Actions.OnResume != nil {
						st.Actions.OnResume()
					}
				})
				toolbarActionPill("取消", "取消滚动截图 (Esc)", nil, func() {
					if st.Actions.OnCancel != nil {
						st.Actions.OnCancel()
					}
				})
				ui.Box().Style(s.Grow(1))
				toolbarActionPill("完成", "完成拼接并进入标注 (Return)", alwaysActive, func() {
					if st.Actions.OnDone != nil {
						st.Actions.OnDone()
					}
				})
			})
		})
}
