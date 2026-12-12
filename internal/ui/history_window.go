package ui

import (
	"fmt"
	"sync"

	"github.com/10166/pingo/internal/core"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// historyItem is one history row: its metadata and the decoded thumbnail. A row is
// made anew whenever its item changes, so a reloaded thumbnail shows.
type historyItem struct {
	Entry core.HistoryEntry
	Thumb *ui.Bitmap
}

// HistoryState holds ephemeral history grid state while the History window is open.
// Its signals are written on the UI thread.
type HistoryState struct {
	// Items holds the rows shown. Its signal wakes readers on every Set.
	Items      *ui.Signal[[]historyItem]
	ErrorText  *ui.Signal[string]
	Thumbnails map[string]*ui.Bitmap
	Actions    HistoryActions
}

// NewHistoryState initializes an empty HistoryState.
func NewHistoryState(actions HistoryActions) *HistoryState {
	return &HistoryState{
		Items:      ui.NewSignalFunc([]historyItem(nil), nil),
		ErrorText:  ui.NewSignal(""),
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
	st.Items.Set(nil)
}

// Reload loads metadata and decodes lightweight thumbnails on demand.
func (st *HistoryState) Reload() {
	if st == nil || st.Actions.List == nil {
		return
	}
	st.ReleaseThumbnails()

	entries, err := st.Actions.List()
	if err != nil {
		st.ErrorText.Set(err.Error())
		return
	}
	st.ErrorText.Set("")
	items := make([]historyItem, 0, len(entries))
	for _, e := range entries {
		item := historyItem{Entry: e}
		if st.Actions.LoadThumbnail != nil {
			if img, err := st.Actions.LoadThumbnail(e.ID); err == nil && img != nil {
				item.Thumb = ui.NewBitmap(img)
				st.Thumbnails[e.ID] = item.Thumb
			}
		}
		items = append(items, item)
	}
	st.Items.Set(items)
}

// Delete removes one entry from disk and from the shown rows.
func (st *HistoryState) Delete(id string) {
	if st.Actions.Delete != nil {
		_ = st.Actions.Delete(id)
	}
	if bmp := st.Thumbnails[id]; bmp != nil {
		bmp.ReleasePixels()
		delete(st.Thumbnails, id)
	}
	st.Items.Update(func(items []historyItem) []historyItem {
		kept := items[:0]
		for _, item := range items {
			if item.Entry.ID != id {
				kept = append(kept, item)
			}
		}
		return kept
	})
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

	syncWindowState(win, func() {
		st.Reload()
	})

	if win == nil || win.IsDestroyed() {
		if !mygo.App.IsReady() {
			return
		}
		win = mygo.NewWindow(mygo.WindowOptions{
			Title:  "PinGo 历史记录",
			Width:  780,
			Height: 540,
			Content: ui.View(func() {
				c := ui.Current()
				c.SetTheme(PinGoDarkTheme())
				HistoryView(st, func() {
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
func HistoryView(st *HistoryState, onClose func()) {
	if st == nil {
		return
	}

	ui.Shortcut(0, ui.KeyEscape, func() {
		if onClose != nil {
			onClose()
		}
	})

	itemCount := func() int { return len(st.Items.Get()) }

	ui.Column().
		Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(16), s.Gap(12), s.Background(s.RGB(20, 22, 28))).
		Children(func() {
			// Header
			ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
				ui.Column().Style(s.Gap(2)).Children(func() {
					ui.Text("截图历史记录").Style(s.FontSize(17), s.FontWeight(700), s.TextColor(ThemeTokens.TextPrimary))
					ui.Text(func() string {
						return fmt.Sprintf("仅打开面板时按需加载缩略图 · 共 %d 条", itemCount())
					}).Style(s.FontSize(11.5), s.TextColor(ThemeTokens.TextMuted))
				})
				ui.Row().Style(s.Gap(8)).Children(func() {
					ui.Button("刷新").OnClick(func() {
						st.Reload()
					})
					ui.Button("清空全部").Disabled(func() bool { return itemCount() == 0 }).OnClick(func() {
						if st.Actions.Clear != nil {
							_ = st.Actions.Clear()
						}
						st.ReleaseThumbnails()
					})
				})
			})

			ui.Show(func() bool { return st.ErrorText.Get() != "" }, func() {
				ui.Box().
					Style(s.Padding(8, 12), s.Radius(8), s.Background(s.RGBA(239, 68, 68, 0.16)), s.BorderWidth(1), s.BorderColor(ThemeTokens.Danger)).
					Children(func() {
						ui.Textf("加载失败: %s", st.ErrorText).Style(s.FontSize(12), s.TextColor(ThemeTokens.Danger))
					})
			})

			ui.Show(func() bool { return itemCount() == 0 }, func() {
				ui.Column().
					Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(8)).
					Children(func() {
						ui.Text("暂无历史截图").Style(s.FontSize(15), s.FontWeight(600), s.TextColor(ThemeTokens.TextSecondary))
						ui.Text("使用快捷键截图或复制后，记录将自动保存于本地缓存").Style(s.FontSize(12), s.TextColor(ThemeTokens.TextMuted))
					})
			}, func() {
				ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
					ui.Box().Style(s.Columns(s.Repeat(3, s.Fr(1))), s.Gap(12), s.Width(s.Fill)).Children(func() {
						ui.For(st.Items, func(item historyItem) string { return item.Entry.ID }, func(item historyItem) {
							historyCard(st, item)
						})
					})
				})
			})
		})
}

func historyCard(st *HistoryState, item historyItem) {
	c := ui.Current()
	ent := item.Entry

	ui.Column().
		Style(s.Padding(8), s.Gap(8), s.Radius(10), s.Background(ThemeTokens.SurfaceCard), s.BorderWidth(1), s.BorderColor(ThemeTokens.BorderSubtle)).
		Children(func() {
			ui.Box().
				Style(s.Width(s.Fill), s.Height(124), s.Radius(6), s.Background(s.RGB(14, 16, 20)), s.Align(s.Center), s.Justify(s.Center)).
				Children(func() {
					if item.Thumb != nil {
						ui.Image(item.Thumb).Fit(ui.Contain).Style(s.Width(s.Fill), s.Height(s.Fill))
					} else {
						ui.Text("无缩略图").Style(s.FontSize(11), s.TextColor(ThemeTokens.TextMuted))
					}
				})

			ui.Column().Style(s.Gap(2)).Children(func() {
				title := ent.AppName
				if title == "" {
					title = "屏幕截图"
				}
				ui.Text(title).Style(s.FontSize(12.5), s.FontWeight(600), s.TextColor(ThemeTokens.TextPrimary), s.SingleLine(true))
				meta := fmt.Sprintf("%d×%d · %s", ent.Width, ent.Height, ent.CreatedAt.Format("01-02 15:04"))
				ui.Text(meta).Style(s.FontSize(10.5), s.TextColor(ThemeTokens.TextMuted), s.SingleLine(true))
			})

			ui.Row().Style(s.Gap(6), s.Width(s.Fill)).Children(func() {
				toolbarActionPill("复制", "复制原图到剪贴板", alwaysActive, func() {
					if st.Actions.OnCopyEntry != nil {
						st.Actions.OnCopyEntry(ent.ID)
					}
					c.Toast("已复制历史截图")
				})
				toolbarActionPill("贴图", "重新钉在屏幕上", nil, func() {
					if st.Actions.OnPinEntry != nil {
						st.Actions.OnPinEntry(ent.ID)
					}
				})
				ui.Box().Style(s.Grow(1))
				toolbarActionPill("删除", "删除记录", nil, func() {
					st.Delete(ent.ID)
				})
			})
		})
}
