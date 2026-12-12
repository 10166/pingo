package ui

import (
	"fmt"
	"sync"

	"github.com/10166/pingo/internal/core"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// HistoryState holds ephemeral history grid state while the History window is open.
type HistoryState struct {
	Entries    []core.HistoryEntry
	Thumbnails map[string]*ui.Bitmap
	Loading    bool
	ErrorText  string
	Actions    HistoryActions
}

// NewHistoryState initializes an empty HistoryState.
func NewHistoryState(actions HistoryActions) *HistoryState {
	return &HistoryState{
		Thumbnails: make(map[string]*ui.Bitmap),
		Actions:    actions,
	}
}

// ReleaseThumbnails immediately frees every cached thumbnail bitmap and clears entries.
// Called on window hide/close to maintain near-zero idle memory.
func (st *HistoryState) ReleaseThumbnails() {
	if st == nil {
		return
	}
	for id, bmp := range st.Thumbnails {
		if bmp != nil {
			bmp.ReleasePixels()
		}
		delete(st.Thumbnails, id)
	}
	st.Thumbnails = make(map[string]*ui.Bitmap)
	st.Entries = nil
}

// Reload loads metadata and decodes lightweight thumbnails on demand.
func (st *HistoryState) Reload() {
	if st == nil || st.Actions.List == nil {
		return
	}
	st.ReleaseThumbnails()
	st.Loading = true
	st.ErrorText = ""

	entries, err := st.Actions.List()
	st.Loading = false
	if err != nil {
		st.ErrorText = err.Error()
		return
	}
	st.Entries = entries
	if st.Actions.LoadThumbnail != nil {
		for _, e := range entries {
			if img, err := st.Actions.LoadThumbnail(e.ID); err == nil && img != nil {
				st.Thumbnails[e.ID] = ui.NewBitmap(img)
			}
		}
	}
}

// HistoryWindowController manages the low-memory history grid window.
type HistoryWindowController struct {
	mu    sync.Mutex
	win   *mygo.Window
	state *HistoryState
}

// NewHistoryWindowController creates a HistoryWindowController.
func NewHistoryWindowController(actions HistoryActions) *HistoryWindowController {
	return &HistoryWindowController{
		state: NewHistoryState(actions),
	}
}

// State returns the underlying HistoryState.
func (hc *HistoryWindowController) State() *HistoryState {
	return hc.state
}

// Open reloads thumbnails on demand and shows the History window.
func (hc *HistoryWindowController) Open() {
	hc.mu.Lock()
	st := hc.state
	win := hc.win
	hc.mu.Unlock()

	st.Reload()

	if win == nil || win.IsDestroyed() {
		if !mygo.App.IsReady() {
			return
		}
		win = mygo.NewWindow(mygo.WindowOptions{
			Title:  "PinGo 历史记录",
			Width:  780,
			Height: 540,
			Content: ui.View(func(c *ui.Context) {
				c.SetTheme(PinGoDarkTheme())
				HistoryView(c, st, func() {
					hc.Close()
				})
			}),
		})
		win.OnHide(func() {
			st.ReleaseThumbnails()
		})
		win.OnClose(func(e *mygo.CloseEvent) {
			e.PreventDefault()
			hc.Close()
		})
		hc.mu.Lock()
		hc.win = win
		hc.mu.Unlock()
	}

	win.Show()
	win.Focus()
	win.Invalidate()
}

// Close hides the History window and immediately releases all thumbnail bitmaps.
func (hc *HistoryWindowController) Close() {
	hc.mu.Lock()
	win := hc.win
	st := hc.state
	hc.mu.Unlock()

	runOnUI(func() {
		st.ReleaseThumbnails()
		if win != nil && !win.IsDestroyed() {
			win.Hide()
		}
	})
}

// HistoryView renders the low-memory screenshot history grid.
func HistoryView(c *ui.Context, st *HistoryState, onClose func()) {
	if st == nil {
		return
	}

	c.OnWindowShortcut(0, ui.KeyEscape, func() {
		if onClose != nil {
			onClose()
		}
	})

	ui.Column(c).
		Fill().
		Padding(16).
		Gap(12).
		Background(ui.RGB(20, 22, 28)).
		Children(func() {
			// Header
			ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
				ui.Column(c).Gap(2).Children(func() {
					ui.Text(c, "截图历史记录").FontSize(17).FontWeight(700).TextColor(ThemeTokens.TextPrimary)
					ui.Textf(c, "仅打开面板时按需加载缩略图 · 共 %d 条", len(st.Entries)).
						FontSize(11.5).
						TextColor(ThemeTokens.TextMuted)
				})
				ui.Row(c).Gap(8).Children(func() {
					if ui.Button(c, "刷新").OnClick(func() {
						st.Reload()
						c.Invalidate()
					}).Clicked() {
					}
					if ui.Button(c, "清空全部").Disabled(len(st.Entries) == 0).OnClick(func() {
						if st.Actions.Clear != nil {
							_ = st.Actions.Clear()
						}
						st.ReleaseThumbnails()
						c.Invalidate()
					}).Clicked() {
					}
				})
			})

			if st.ErrorText != "" {
				ui.Box(c).
					Padding(8, 12).
					Radius(8).
					Background(ui.RGBA(239, 68, 68, 0.16)).
					Border(1, ThemeTokens.Danger).
					Children(func() {
						ui.Text(c, "加载失败: "+st.ErrorText).FontSize(12).TextColor(ThemeTokens.Danger)
					})
			}

			if len(st.Entries) == 0 {
				ui.Column(c).
					Grow(1).
					FillWidth().
					AlignItems(ui.Center).
					Justify(ui.Center).
					Gap(8).
					Children(func() {
						ui.Text(c, "暂无历史截图").FontSize(15).FontWeight(600).TextColor(ThemeTokens.TextSecondary)
						ui.Text(c, "使用快捷键截图或复制后，记录将自动保存于本地缓存").FontSize(12).TextColor(ThemeTokens.TextMuted)
					})
				return
			}

			ui.Scroll(c).Grow(1).FillWidth().Children(func() {
				ui.Grid(c).Columns(3).Gap(12).FillWidth().Children(func() {
					for _, entry := range st.Entries {
						ent := entry
						historyCard(c, st, ent)
					}
				})
			})
		})
}

func historyCard(c *ui.Context, st *HistoryState, ent core.HistoryEntry) {
	bmp := st.Thumbnails[ent.ID]

	ui.Column(c).
		Padding(8).
		Gap(8).
		Radius(10).
		Background(ThemeTokens.SurfaceCard).
		Border(1, ThemeTokens.BorderSubtle).
		Children(func() {
			ui.Box(c).
				FillWidth().
				Height(124).
				Radius(6).
				Background(ui.RGB(14, 16, 20)).
				AlignItems(ui.Center).
				Justify(ui.Center).
				Children(func() {
					if bmp != nil {
						ui.Image(c, bmp).FillWidth().FillHeight().Fit(ui.Contain)
					} else {
						ui.Text(c, "无缩略图").FontSize(11).TextColor(ThemeTokens.TextMuted)
					}
				})

			ui.Column(c).Gap(2).Children(func() {
				title := ent.AppName
				if title == "" {
					title = "屏幕截图"
				}
				ui.Text(c, title).FontSize(12.5).FontWeight(600).TextColor(ThemeTokens.TextPrimary).SingleLine()
				meta := fmt.Sprintf("%d×%d · %s", ent.Width, ent.Height, ent.CreatedAt.Format("01-02 15:04"))
				ui.Text(c, meta).FontSize(10.5).TextColor(ThemeTokens.TextMuted).SingleLine()
			})

			ui.Row(c).Gap(6).FillWidth().Children(func() {
				toolbarActionPill(c, "复制", "复制原图到剪贴板", true, func() {
					if st.Actions.OnCopyEntry != nil {
						st.Actions.OnCopyEntry(ent.ID)
					}
					c.Toast("已复制历史截图")
				})
				toolbarActionPill(c, "贴图", "重新钉在屏幕上", false, func() {
					if st.Actions.OnPinEntry != nil {
						st.Actions.OnPinEntry(ent.ID)
					}
				})
				ui.Box(c).Grow(1)
				toolbarActionPill(c, "删除", "删除记录", false, func() {
					if st.Actions.Delete != nil {
						_ = st.Actions.Delete(ent.ID)
					}
					if b, ok := st.Thumbnails[ent.ID]; ok && b != nil {
						b.ReleasePixels()
					}
					delete(st.Thumbnails, ent.ID)
					filtered := st.Entries[:0]
					for _, item := range st.Entries {
						if item.ID != ent.ID {
							filtered = append(filtered, item)
						}
					}
					st.Entries = filtered
					c.Invalidate()
				})
			})
		})
}
