package ui

import (
	"fmt"
	"image"
	"math"
	"sync"

	"github.com/10166/pingo/internal/core"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// ScrollHUDState holds runtime UI state for the scrolling long-screenshot HUD sidebar.
type ScrollHUDState struct {
	Viewport       core.LogicalRect
	PreviewBitmap  *ui.Bitmap
	StitchedWidth  int
	StitchedHeight int
	FrameCount     int
	Paused         bool
	Warning        string
	Actions        ScrollActions
}

// Release frees the live preview bitmap memory immediately.
func (st *ScrollHUDState) Release() {
	if st == nil {
		return
	}
	if st.PreviewBitmap != nil {
		st.PreviewBitmap.ReleasePixels()
		st.PreviewBitmap = nil
	}
	st.StitchedWidth = 0
	st.StitchedHeight = 0
	st.FrameCount = 0
	st.Warning = ""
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
		state: &ScrollHUDState{Actions: actions},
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
	sc.state.Release()
	sc.state.Viewport = viewport
	sc.state.Paused = false
	hudBounds := ComputeScrollHUDBounds(viewport, screen)
	win := sc.win
	st := sc.state
	sc.mu.Unlock()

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
			Content: ui.View(func(c *ui.Context) {
				c.SetTheme(PinGoDarkTheme())
				ScrollHUDView(c, st)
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
	win.Invalidate()
}

// UpdatePreview pushes the latest stitched preview image & height telemetry to the HUD.
func (sc *ScrollHUDController) UpdatePreview(preview *image.NRGBA, totalW, totalH, frames int, warning string) {
	sc.mu.Lock()
	win := sc.win
	st := sc.state
	sc.mu.Unlock()

	runOnUI(func() {
		st.StitchedWidth = totalW
		st.StitchedHeight = totalH
		st.FrameCount = frames
		st.Warning = warning
		if preview != nil {
			if st.PreviewBitmap == nil {
				st.PreviewBitmap = ui.NewBitmap(preview)
			} else {
				st.PreviewBitmap.Update(preview)
			}
		}
		if win != nil && !win.IsDestroyed() {
			win.Invalidate()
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
func ScrollHUDView(c *ui.Context, st *ScrollHUDState) {
	if st == nil {
		return
	}
	c.Root().Background(ui.Transparent)
	w, h := c.Size()
	if w <= 0 {
		w = 216
	}
	if h <= 0 {
		h = 380
	}

	c.OnWindowShortcut(0, ui.KeyEscape, func() {
		if st.Actions.OnCancel != nil {
			st.Actions.OnCancel()
		}
	})
	c.OnWindowShortcut(0, ui.KeyEnter, func() {
		if st.Actions.OnDone != nil {
			st.Actions.OnDone()
		}
	})

	ui.Column(c).
		Width(w).
		Height(h).
		Padding(10).
		Gap(8).
		Radius(12).
		Background(ThemeTokens.SurfaceGlass).
		Border(1, ThemeTokens.BorderBright).
		Shadow(0, 8, 22, 0, ThemeTokens.ShadowColor).
		Children(func() {
			// Header & Live Height Readout
			ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					dotCol := ThemeTokens.Success
					if st.Paused {
						dotCol = ThemeTokens.Warning
					}
					ui.Box(c).Width(8).Height(8).Radius(4).Background(dotCol)
					ui.Text(c, "滚动长截图").FontSize(12.5).FontWeight(600).TextColor(ThemeTokens.TextPrimary)
				})
				ui.Textf(c, "%d帧", st.FrameCount).FontSize(10.5).TextColor(ThemeTokens.TextMuted)
			})

			ui.Row(c).
				Padding(4, 8).
				Radius(6).
				Background(ThemeTokens.SurfaceCard).
				Justify(ui.SpaceBetween).
				AlignItems(ui.Center).
				Children(func() {
					ui.Text(c, "已拼接高度").FontSize(11).TextColor(ThemeTokens.TextSecondary)
					ui.Text(c, fmt.Sprintf("%d × %d px", st.StitchedWidth, st.StitchedHeight)).
						FontSize(11.5).
						FontWeight(600).
						TextColor(ThemeTokens.Accent)
				})

			// Warning banner (e.g. scrolling too fast / reverse scroll)
			if st.Warning != "" {
				ui.Box(c).
					Padding(5, 8).
					Radius(6).
					Background(ui.RGBA(245, 158, 11, 0.18)).
					Border(1, ThemeTokens.Warning).
					Children(func() {
						ui.Text(c, st.Warning).FontSize(10.5).TextColor(ThemeTokens.Warning)
					})
			}

			// Preview Strip
			ui.Box(c).
				Grow(1).
				FillWidth().
				Radius(8).
				Background(ui.RGB(14, 16, 20)).
				Border(1, ThemeTokens.BorderSubtle).
				Padding(4).
				AlignItems(ui.Center).
				Justify(ui.Center).
				Children(func() {
					if st.PreviewBitmap != nil {
						ui.Image(c, st.PreviewBitmap).FillWidth().FillHeight().Fit(ui.Contain)
					} else {
						ui.Text(c, "请向下缓慢滚动目标区域...").
							FontSize(11).
							TextColor(ThemeTokens.TextMuted).
							TextAlign(ui.Center)
					}
				})

			// Control Buttons: Pause/Resume, Done, Cancel
			ui.Row(c).Gap(6).FillWidth().Children(func() {
				pauseLabel := "暂停"
				if st.Paused {
					pauseLabel = "继续"
				}
				toolbarActionPill(c, pauseLabel, "暂停/继续拼接", false, func() {
					st.Paused = !st.Paused
					if st.Paused && st.Actions.OnPause != nil {
						st.Actions.OnPause()
					} else if !st.Paused && st.Actions.OnResume != nil {
						st.Actions.OnResume()
					}
					c.Invalidate()
				})
				toolbarActionPill(c, "取消", "取消滚动截图 (Esc)", false, func() {
					if st.Actions.OnCancel != nil {
						st.Actions.OnCancel()
					}
				})
				ui.Box(c).Grow(1)
				toolbarActionPill(c, "完成", "完成拼接并进入标注 (Return)", true, func() {
					if st.Actions.OnDone != nil {
						st.Actions.OnDone()
					}
				})
			})
		})
}
