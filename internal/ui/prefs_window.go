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

const (
	prefsTabGeneral     = "general"
	prefsTabHotkeys     = "hotkeys"
	prefsTabExport      = "export"
	prefsTabPermissions = "permissions"
	prefsTabUpdates     = "updates"

	pingoRepoURL     = "https://github.com/10166/pingo"
	pingoReleasesURL = "https://github.com/10166/pingo/releases"
)

// PrefsState holds mutable preference form state for the native Settings window.
type PrefsState struct {
	Config          core.Config
	Conflicts       []string
	Permissions     core.PermissionStatus
	RecordingField  string // "", "capture", "pin", "ocr", "scroll", "toggle_pins", "clear_ct"
	FormatChoice    string
	MaxEntriesText  string
	StatusMessage   string
	StatusIsError   bool
	ActiveTab       string
	AppearanceIndex int // 0=system, 1=light, 2=dark
	FormatIndex     int // 0=PNG, 1=JPEG, 2=WebP
	IntervalIndex   int // 0=24h, 1=72h, 2=168h
	UpdateInfo      *core.UpdateInfo
	CheckingUpdates bool
	UpdateError     string
	AppVersion      string
	Actions         PrefsActions
}

// NewPrefsState constructs a PrefsState initialized from PrefsActions.
func NewPrefsState(actions PrefsActions) *PrefsState {
	cfg := core.DefaultConfig()
	if actions.LoadConfig != nil {
		cfg = actions.LoadConfig()
	}
	var perms core.PermissionStatus
	if actions.CheckPermissions != nil {
		perms = actions.CheckPermissions()
	}
	if actions.IsLoginItemEnabled != nil {
		if enabled, err := actions.IsLoginItemEnabled(); err == nil {
			cfg.LaunchAtLogin = enabled
		}
	}
	ver := strings.TrimSpace(actions.AppVersion)
	if ver == "" {
		ver = "1.1.0"
	}
	st := &PrefsState{
		Config:      cfg,
		Permissions: perms,
		ActiveTab:   prefsTabGeneral,
		AppVersion:  ver,
		Actions:     actions,
	}
	st.syncDerivedFields()
	st.RefreshConflicts()
	return st
}

func (st *PrefsState) syncDerivedFields() {
	st.FormatChoice = formatToLabel(st.Config.Export.Format)
	st.FormatIndex = formatToIndex(st.Config.Export.Format)
	st.AppearanceIndex = appearanceToIndex(st.Config.Appearance)
	st.IntervalIndex = intervalToIndex(st.Config.Update.IntervalHours)
	st.MaxEntriesText = fmt.Sprintf("%d", st.Config.History.MaxEntries)
}

// RefreshConflicts runs hotkey conflict checks against Config.Hotkeys.
func (st *PrefsState) RefreshConflicts() {
	if st.Actions.CheckHotkeyConflicts != nil {
		st.Conflicts = st.Actions.CheckHotkeyConflicts(st.Config.Hotkeys)
		return
	}
	st.Conflicts = detectBasicHotkeyConflicts(st.Config.Hotkeys)
}

func (st *PrefsState) persist(c *ui.Context, msg string) {
	st.Config.Export.Format = indexToFormat(st.FormatIndex)
	st.FormatChoice = formatToLabel(st.Config.Export.Format)
	st.MaxEntriesText = fmt.Sprintf("%d", st.Config.History.MaxEntries)
	if st.Actions.SaveConfig != nil {
		if err := st.Actions.SaveConfig(st.Config); err != nil {
			st.StatusMessage = "保存失败：" + err.Error()
			st.StatusIsError = true
			if c != nil {
				c.Invalidate()
			}
			return
		}
	}
	st.StatusIsError = false
	if msg != "" {
		st.StatusMessage = msg
	} else {
		st.StatusMessage = "已保存"
	}
	if c != nil {
		c.Invalidate()
	}
}

// PrefsWindowController manages the native Preferences window.
type PrefsWindowController struct {
	mu    sync.Mutex
	win   *mygo.Window
	state *PrefsState
}

// NewPrefsWindowController creates a PrefsWindowController.
func NewPrefsWindowController(actions PrefsActions) *PrefsWindowController {
	return &PrefsWindowController{
		state: NewPrefsState(actions),
	}
}

// State returns the underlying PrefsState.
func (pc *PrefsWindowController) State() *PrefsState {
	return pc.state
}

// SetUpdateResult stores the latest update check outcome and refreshes the UI if open.
func (pc *PrefsWindowController) SetUpdateResult(info *core.UpdateInfo, err error) {
	pc.mu.Lock()
	st := pc.state
	win := pc.win
	pc.mu.Unlock()

	runOnUI(func() {
		st.CheckingUpdates = false
		if err != nil {
			st.UpdateError = err.Error()
		} else {
			st.UpdateError = ""
			if info != nil {
				st.UpdateInfo = info
				if !info.CheckedAt.IsZero() {
					st.Config.Update.LastCheckedAt = info.CheckedAt
				}
			}
		}
		if win != nil && !win.IsDestroyed() {
			win.Invalidate()
		}
	})
}

// SetCheckingUpdates updates the spinner/button state for update checks.
func (pc *PrefsWindowController) SetCheckingUpdates(checking bool) {
	pc.mu.Lock()
	st := pc.state
	win := pc.win
	pc.mu.Unlock()

	runOnUI(func() {
		st.CheckingUpdates = checking
		if checking {
			st.UpdateError = ""
		}
		if win != nil && !win.IsDestroyed() {
			win.Invalidate()
		}
	})
}

// Open refreshes permissions/config and shows the Preferences window.
func (pc *PrefsWindowController) Open() {
	pc.OpenTab("")
}

// OpenTab opens the Preferences window directly to tab ("general", "hotkeys", "export", "permissions", "updates").
func (pc *PrefsWindowController) OpenTab(tab string) {
	pc.mu.Lock()
	st := pc.state
	win := pc.win
	pc.mu.Unlock()

	if tab != "" {
		st.ActiveTab = tab
	} else if st.ActiveTab == "" {
		st.ActiveTab = prefsTabGeneral
	}

	if st.Actions.CheckPermissions != nil {
		st.Permissions = st.Actions.CheckPermissions()
	}
	if st.Actions.LoadConfig != nil {
		st.Config = st.Actions.LoadConfig()
		st.syncDerivedFields()
	}
	if st.Actions.IsLoginItemEnabled != nil {
		if enabled, err := st.Actions.IsLoginItemEnabled(); err == nil {
			st.Config.LaunchAtLogin = enabled
		}
	}
	st.RefreshConflicts()
	st.StatusMessage = ""
	st.StatusIsError = false

	if win == nil || win.IsDestroyed() {
		if !mygo.App.IsReady() {
			return
		}
		win = mygo.NewWindow(mygo.WindowOptions{
			Title:           "PinGo 偏好设置",
			Width:           740,
			Height:          540,
			MinWidth:        680,
			MinHeight:       480,
			TitleBarStyle:   mygo.TitleBarHiddenInset,
			Vibrancy:        mygo.VibrancySidebar,
			BackgroundColor: "light-dark(#f5f5f7, #1d1d20)",
			DisableMaximize: true,
			Content: ui.View(func(c *ui.Context) {
				PrefsView(c, st, func() {
					pc.Hide()
				})
			}),
		})
		win.OnClose(func(e *mygo.CloseEvent) {
			e.PreventDefault()
			pc.Hide()
		})
		pc.mu.Lock()
		pc.win = win
		pc.mu.Unlock()
	}
	win.Show()
	win.Focus()
	win.Invalidate()
}

// Hide hides the Preferences window.
func (pc *PrefsWindowController) Hide() {
	pc.mu.Lock()
	win := pc.win
	pc.mu.Unlock()
	if win != nil && !win.IsDestroyed() {
		win.Hide()
	}
}

type prefsThemePalette struct {
	Canvas        ui.Color
	SidebarBg     ui.Color
	SidebarBorder ui.Color
	NavHover      ui.Color
	NavSelected   ui.Color
	Card          ui.Color
	CardBorder    ui.Color
	Divider       ui.Color
	KeycapBg      ui.Color
	KeycapBorder  ui.Color
	TextPrimary   ui.Color
	TextSecondary ui.Color
	TextMuted     ui.Color
	Success       ui.Color
	SuccessBg     ui.Color
	Warning       ui.Color
	WarningBg     ui.Color
	WarningBorder ui.Color
	Danger        ui.Color
	Accent        ui.Color
	AccentSoft    ui.Color
	UpdateCardBg  ui.Color
	UpdateBorder  ui.Color
}

func makePrefsPalette(t *ui.Theme, hasVibrancy bool) prefsThemePalette {
	accent := t.Accent
	if accent == ui.Transparent {
		accent = ui.RGB(0, 122, 255)
	}
	if t.Dark {
		sidebar := ui.Hex("#242428")
		if hasVibrancy {
			sidebar = ui.Transparent
		}
		return prefsThemePalette{
			Canvas:        ui.Hex("#1d1d20"),
			SidebarBg:     sidebar,
			SidebarBorder: ui.RGBA(255, 255, 255, 0.08),
			NavHover:      ui.RGBA(255, 255, 255, 0.06),
			NavSelected:   ui.RGBA(255, 255, 255, 0.11),
			Card:          ui.Hex("#28282c"),
			CardBorder:    ui.RGBA(255, 255, 255, 0.09),
			Divider:       ui.RGBA(255, 255, 255, 0.07),
			KeycapBg:      ui.Hex("#34343a"),
			KeycapBorder:  ui.RGBA(255, 255, 255, 0.16),
			TextPrimary:   ui.Hex("#f5f5f7"),
			TextSecondary: ui.Hex("#a1a1a6"),
			TextMuted:     ui.Hex("#8e8e93"),
			Success:       ui.Hex("#30d158"),
			SuccessBg:     ui.RGBA(48, 209, 88, 0.14),
			Warning:       ui.Hex("#ff9f0a"),
			WarningBg:     ui.RGBA(255, 159, 10, 0.12),
			WarningBorder: ui.RGBA(255, 159, 10, 0.34),
			Danger:        ui.Hex("#ff453a"),
			Accent:        accent,
			AccentSoft:    accent.Alpha(0.16),
			UpdateCardBg:  accent.Alpha(0.10),
			UpdateBorder:  accent.Alpha(0.32),
		}
	}
	sidebar := ui.Hex("#ececef")
	if hasVibrancy {
		sidebar = ui.Transparent
	}
	return prefsThemePalette{
		Canvas:        ui.Hex("#f5f5f7"),
		SidebarBg:     sidebar,
		SidebarBorder: ui.RGBA(0, 0, 0, 0.08),
		NavHover:      ui.RGBA(0, 0, 0, 0.05),
		NavSelected:   ui.RGBA(0, 0, 0, 0.08),
		Card:          ui.Hex("#ffffff"),
		CardBorder:    ui.RGBA(0, 0, 0, 0.08),
		Divider:       ui.RGBA(0, 0, 0, 0.06),
		KeycapBg:      ui.Hex("#f2f2f5"),
		KeycapBorder:  ui.RGBA(0, 0, 0, 0.14),
		TextPrimary:   ui.Hex("#1d1d1f"),
		TextSecondary: ui.Hex("#6e6e73"),
		TextMuted:     ui.Hex("#86868b"),
		Success:       ui.Hex("#248a3d"),
		SuccessBg:     ui.RGBA(36, 138, 61, 0.11),
		Warning:       ui.Hex("#b25000"),
		WarningBg:     ui.RGBA(245, 158, 11, 0.10),
		WarningBorder: ui.RGBA(217, 119, 6, 0.30),
		Danger:        ui.Hex("#d70015"),
		Accent:        accent,
		AccentSoft:    accent.Alpha(0.12),
		UpdateCardBg:  accent.Alpha(0.07),
		UpdateBorder:  accent.Alpha(0.28),
	}
}

type prefsIconSet struct {
	general     *ui.SVG
	hotkeys     *ui.SVG
	export      *ui.SVG
	permissions *ui.SVG
	updates     *ui.SVG
	logo        *ui.SVG
}

var (
	prefsIconsOnce sync.Once
	cachedPrefsSVG *prefsIconSet
)

func loadPrefsIcons() *prefsIconSet {
	prefsIconsOnce.Do(func() {
		parse := func(raw string) *ui.SVG {
			s, err := ui.ParseSVG([]byte(raw))
			if err != nil {
				return nil
			}
			return s
		}
		cachedPrefsSVG = &prefsIconSet{
			general:     parse(`<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round"><line x1="2.5" y1="4.5" x2="13.5" y2="4.5"/><circle cx="5.5" cy="4.5" r="1.6" fill="currentColor"/><line x1="2.5" y1="11.5" x2="13.5" y2="11.5"/><circle cx="10.5" cy="11.5" r="1.6" fill="currentColor"/></svg>`),
			hotkeys:     parse(`<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round"><path d="M5.5 5.5V4a1.5 1.5 0 1 0-1.5 1.5h8A1.5 1.5 0 1 0 10.5 4v8a1.5 1.5 0 1 0 1.5-1.5H4A1.5 1.5 0 1 0 5.5 12V4"/></svg>`),
			export:      parse(`<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round"><path d="M8 2.5v7"/><path d="M5.2 5.2L8 2.4l2.8 2.8"/><path d="M3 10.5v2.2a.8.8 0 0 0 .8.8h8.4a.8.8 0 0 0 .8-.8v-2.2"/></svg>`),
			permissions: parse(`<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round"><path d="M8 2.2L13 4.2v3.6c0 3.1-2.1 5.1-5 6-2.9-.9-5-2.9-5-6V4.2L8 2.2z"/><path d="M5.8 8.1l1.5 1.5 3-3"/></svg>`),
			updates:     parse(`<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round"><path d="M13 7.5A5 5 0 0 0 3.7 5.6"/><path d="M3.5 3v2.8h2.8"/><path d="M3 8.5a5 5 0 0 0 9.3 1.9"/><path d="M12.5 13v-2.8H9.7"/></svg>`),
			logo:        parse(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><path d="M2.5 5V3.2A.7.7 0 0 1 3.2 2.5H5"/><path d="M11 2.5h1.8a.7.7 0 0 1 .7.7V5"/><path d="M13.5 11v1.8a.7.7 0 0 1-.7.7H11"/><path d="M5 13.5H3.2a.7.7 0 0 1-.7-.7V11"/><circle cx="8" cy="8" r="2.1"/></svg>`),
		}
	})
	return cachedPrefsSVG
}

// PrefsView renders the native macOS Preferences window content with system-adaptive light/dark styling.
func PrefsView(c *ui.Context, st *PrefsState, onClose func()) {
	if st == nil {
		return
	}
	if st.ActiveTab == "" {
		st.ActiveTab = prefsTabGeneral
	}

	c.OnWindowShortcut(0, ui.KeyEscape, func() {
		if st.RecordingField != "" {
			st.RecordingField = ""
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

	pal := makePrefsPalette(c.Theme(), c.Vibrancy())
	bar := c.TitleBar()
	icons := loadPrefsIcons()

	root := ui.Row(c).
		Fill().
		HandleInput(func(ev ui.InputEvent) bool {
			if st.RecordingField == "" || ev.Kind != ui.InputKeyDown {
				return false
			}
			if ev.Key == ui.KeyEscape {
				st.RecordingField = ""
				c.Invalidate()
				return true
			}
			if acc, ok := formatAccelerator(ev.Mods, ev.Key); ok {
				setRecordedHotkey(&st.Config.Hotkeys, st.RecordingField, acc)
				st.RecordingField = ""
				st.RefreshConflicts()
				st.persist(c, "快捷键已更新")
				return true
			}
			return false
		})

	root.Children(func() {
		// Left macOS Sidebar
		ui.Column(c).
			Width(196).
			FillHeight().
			Shrink(0).
			Background(pal.SidebarBg).
			Padding(0, 10, 14, 10).
			Children(func() {
				// Traffic-light clearance & window drag zone
				topSpacer := maxFloat32(bar.Bottom+6, 44)
				ui.Box(c).FillWidth().Height(topSpacer).DragWindow()

				navItems := []struct {
					id    string
					label string
					icon  *ui.SVG
					badge bool
				}{
					{prefsTabGeneral, "通用", icons.general, false},
					{prefsTabHotkeys, "快捷键", icons.hotkeys, len(st.Conflicts) > 0},
					{prefsTabExport, "导出", icons.export, false},
					{prefsTabPermissions, "权限", icons.permissions, !st.Permissions.ScreenRecording},
					{prefsTabUpdates, "更新与关于", icons.updates, st.UpdateInfo != nil && st.UpdateInfo.HasUpdate},
				}

				ui.Column(c).FillWidth().Gap(2).Children(func() {
					for _, item := range navItems {
						prefsSidebarItem(c, pal, item.id, item.label, item.icon, st.ActiveTab == item.id, item.badge, func() {
							st.ActiveTab = item.id
							st.RecordingField = ""
							c.Invalidate()
						})
					}
				})

				ui.Box(c).Grow(1)

				ver := st.AppVersion
				if ver == "" {
					ver = "1.1.0"
				}
				ui.Row(c).Padding(0, 10).AlignItems(ui.Center).Children(func() {
					ui.Textf(c, "PinGo v%s", ver).FontSize(11).TextColor(pal.TextMuted)
				})
			})

		// 1px vertical sidebar divider
		ui.Box(c).Width(1).FillHeight().Shrink(0).Background(pal.SidebarBorder)

		// Right Detail Canvas
		ui.Column(c).
			Grow(1).
			FillHeight().
			Background(pal.Canvas).
			Children(func() {
				// Draggable content header
				headerH := maxFloat32(bar.Height, 48)
				ui.Row(c).
					FillWidth().
					Height(headerH).
					Padding(0, 28).
					AlignItems(ui.Center).
					Justify(ui.SpaceBetween).
					DragWindow().
					Children(func() {
						ui.Text(c, tabTitle(st.ActiveTab)).FontSize(15.5).FontWeight(600).TextColor(pal.TextPrimary)
						if st.StatusMessage != "" {
							col := pal.TextMuted
							if st.StatusIsError {
								col = pal.Danger
							}
							ui.Text(c, st.StatusMessage).FontSize(11.5).TextColor(col)
						}
					})

				ui.Scroll(c).Grow(1).FillWidth().Padding(4, 28, 28, 28).Children(func() {
					ui.Column(c.Key("tab_"+st.ActiveTab)).FillWidth().Gap(18).Children(func() {
						switch st.ActiveTab {
						case prefsTabHotkeys:
							prefsHotkeysPane(c, st, pal)
						case prefsTabExport:
							prefsExportPane(c, st, pal)
						case prefsTabPermissions:
							prefsPermissionsPane(c, st, pal)
						case prefsTabUpdates:
							prefsUpdatesPane(c, st, pal, icons)
						default:
							prefsGeneralPane(c, st, pal)
						}
					})
				})
			})
	})
}

func tabTitle(tab string) string {
	switch tab {
	case prefsTabHotkeys:
		return "快捷键"
	case prefsTabExport:
		return "导出"
	case prefsTabPermissions:
		return "权限"
	case prefsTabUpdates:
		return "更新与关于"
	default:
		return "通用"
	}
}

func prefsSidebarItem(c *ui.Context, pal prefsThemePalette, id, label string, icon *ui.SVG, active, showDot bool, onClick func()) {
	item := ui.ButtonBase(c.Key("nav_"+id)).
		FillWidth().
		Height(32).
		Padding(0, 10).
		Radius(7).
		AlignItems(ui.Center).
		Justify(ui.SpaceBetween).
		OnClick(onClick)

	if active {
		item.Background(pal.NavSelected)
	} else if item.Hovered() {
		item.Background(pal.NavHover)
	}

	item.Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(9).Children(func() {
			if icon != nil {
				iconCol := pal.TextSecondary
				if active {
					iconCol = pal.Accent
				}
				ui.Icon(c, icon).Width(15).Height(15).TextColor(iconCol)
			}
			weight := 400
			if active {
				weight = 600
			}
			ui.Text(c, label).FontSize(13).FontWeight(weight).TextColor(pal.TextPrimary).SingleLine()
		})
		if showDot {
			ui.Box(c).Width(6).Height(6).Radius(3).Background(pal.Accent)
		}
	})
}

func prefsGeneralPane(c *ui.Context, st *PrefsState, pal prefsThemePalette) {
	prefsGroup(c, pal, "外观", func() {
		prefsRow(c, pal, "界面外观", "默认跟随 macOS 系统浅色与深色模式", func() {
			seg := ui.Segmented(c.Key("appearance_seg"), &st.AppearanceIndex, "跟随系统", "浅色", "深色")
			if seg.Changed() {
				mode := indexToAppearance(st.AppearanceIndex)
				st.Config.Appearance = mode
				if st.Actions.OnAppearanceChange != nil {
					st.Actions.OnAppearanceChange(mode)
				}
				st.persist(c, "外观已切换")
			}
		})
	})

	prefsGroup(c, pal, "行为", func() {
		prefsRow(c, pal, "开机时自动启动", "登录 macOS 后在菜单栏静默待机", func() {
			if ui.Switch(c.Key("launch_login"), &st.Config.LaunchAtLogin).Changed() {
				if st.Actions.SetLoginItemEnabled != nil {
					if err := st.Actions.SetLoginItemEnabled(st.Config.LaunchAtLogin); err != nil {
						st.StatusMessage = "登录项设置失败：" + err.Error()
						st.StatusIsError = true
						c.Invalidate()
						return
					}
				}
				st.persist(c, "已保存")
			}
		})
		prefsDivider(c, pal)
		prefsRow(c, pal, "保存后自动复制", "完成截图导出或标注时同步写入剪贴板", func() {
			if ui.Switch(c.Key("auto_copy"), &st.Config.AutoCopyOnDone).Changed() {
				st.persist(c, "已保存")
			}
		})
	})

	prefsGroup(c, pal, "历史记录", func() {
		prefsRow(c, pal, "保留近期截图历史", "关闭历史面板后自动释放缩略图内存", func() {
			if ui.Switch(c.Key("hist_enabled"), &st.Config.History.Enabled).Changed() {
				st.persist(c, "已保存")
			}
		})
		if st.Config.History.Enabled {
			prefsDivider(c, pal)
			prefsRow(c, pal, "最大保留条数", "超出上限时按最近使用顺序自动清理", func() {
				ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
					if ui.Button(c.Key("hist_dec"), "−").OnClick(func() {
						if st.Config.History.MaxEntries > 5 {
							st.Config.History.MaxEntries -= 5
							st.persist(c, "已保存")
						}
					}).Clicked() {
					}
					ui.Box(c).MinWidth(48).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
						ui.Textf(c, "%d 条", st.Config.History.MaxEntries).FontSize(12.5).FontWeight(500).TextColor(pal.TextPrimary).SingleLine()
					})
					if ui.Button(c.Key("hist_inc"), "+").OnClick(func() {
						if st.Config.History.MaxEntries < 200 {
							st.Config.History.MaxEntries += 5
							st.persist(c, "已保存")
						}
					}).Clicked() {
					}
				})
			})
		}
	})

	ui.Row(c).FillWidth().Justify(ui.End).Children(func() {
		ui.Button(c.Key("reset_all"), "恢复默认设置").OnClick(func() {
			st.Config = core.DefaultConfig()
			st.syncDerivedFields()
			st.RefreshConflicts()
			if st.Actions.OnAppearanceChange != nil {
				st.Actions.OnAppearanceChange(st.Config.Appearance)
			}
			if st.Actions.SetLoginItemEnabled != nil {
				_ = st.Actions.SetLoginItemEnabled(st.Config.LaunchAtLogin)
			}
			st.persist(c, "已恢复默认设置")
		})
	})
}

func prefsHotkeysPane(c *ui.Context, st *PrefsState, pal prefsThemePalette) {
	if len(st.Conflicts) > 0 {
		ui.Column(c).
			FillWidth().
			Padding(10, 14).
			Gap(4).
			Radius(10).
			Background(pal.WarningBg).
			Border(1, pal.WarningBorder).
			Children(func() {
				ui.Text(c, "检测到快捷键冲突").FontSize(12.5).FontWeight(600).TextColor(pal.Warning)
				for _, msg := range st.Conflicts {
					ui.Text(c, "• "+msg).FontSize(11.5).TextColor(pal.TextPrimary)
				}
			})
	}

	prefsGroup(c, pal, "全局快捷键", func() {
		items := []struct {
			label string
			desc  string
			field string
			val   string
		}{
			{"智能截图", "冻屏并自动吸附窗口或 UI 控件边界", "capture", st.Config.Hotkeys.Capture},
			{"悬浮贴图", "将当前选区或剪贴板内容置顶贴图", "pin", st.Config.Hotkeys.PinClipboard},
			{"极速文字识别", "框选后直接调用离线 OCR 并复制结果", "ocr", st.Config.Hotkeys.QuickOCR},
			{"滚动长截图", "捕获长网页或长文档并自动拼接", "scroll", st.Config.Hotkeys.ScrollCapture},
			{"显示 / 隐藏全部贴图", "一键切换桌面上所有悬浮贴图可见性", "toggle_pins", st.Config.Hotkeys.TogglePins},
			{"解除鼠标穿透", "恢复所有处于鼠标穿透状态的贴图交互", "clear_ct", st.Config.Hotkeys.ClearClickThrough},
		}
		for i, item := range items {
			if i > 0 {
				prefsDivider(c, pal)
			}
			hotkeyRowModern(c, st, pal, item.label, item.desc, item.field, item.val)
		}
	})

	ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
		ui.Text(c, "点击右侧键帽即可录入新快捷键，按 Esc 取消").FontSize(11.5).TextColor(pal.TextMuted)
		ui.Button(c.Key("reset_hotkeys"), "恢复默认快捷键").OnClick(func() {
			st.Config.Hotkeys = core.DefaultConfig().Hotkeys
			st.RecordingField = ""
			st.RefreshConflicts()
			st.persist(c, "快捷键已恢复默认")
		})
	})
}

func prefsExportPane(c *ui.Context, st *PrefsState, pal prefsThemePalette) {
	prefsGroup(c, pal, "文件位置与命名", func() {
		prefsRow(c, pal, "保存目录", "默认截图保存文件夹", func() {
			ui.Row(c).AlignItems(ui.Center).Gap(8).Width(310).Children(func() {
				dirInput := ui.TextInput(c.Key("save_dir"), &st.Config.Export.SaveDir).Grow(1)
				if dirInput.Changed() || dirInput.Submitted() {
					st.persist(c, "已保存")
				}
				if ui.Button(c.Key("browse_dir"), "浏览…").OnClick(func() {
					if st.Actions.ChooseSaveDir != nil {
						if dir, err := st.Actions.ChooseSaveDir(st.Config.Export.SaveDir); err == nil && dir != "" {
							st.Config.Export.SaveDir = dir
							st.persist(c, "保存目录已更新")
						}
					}
				}).Clicked() {
				}
			})
		})
		prefsDivider(c, pal)
		prefsRow(c, pal, "命名模板", "支持 {date} {time} {app} {timestamp}", func() {
			tmplInput := ui.TextInput(c.Key("name_tmpl"), &st.Config.Export.NameTemplate).Width(220)
			if tmplInput.Changed() || tmplInput.Submitted() {
				st.persist(c, "已保存")
			}
		})
		prefsDivider(c, pal)
		previewName := previewExportFilename(st.Config.Export.NameTemplate, indexToFormat(st.FormatIndex))
		ui.Row(c).FillWidth().Padding(9, 14).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
			ui.Text(c, "文件名预览").FontSize(12).TextColor(pal.TextMuted)
			ui.Text(c, previewName).FontSize(12).TextColor(pal.TextSecondary)
		})
	})

	prefsGroup(c, pal, "图像格式", func() {
		prefsRow(c, pal, "默认导出格式", "支持无损 PNG、高压缩 JPEG 与纯 Go WebP", func() {
			if ui.Segmented(c.Key("format_seg"), &st.FormatIndex, "PNG", "JPEG", "WebP").Changed() {
				st.Config.Export.Format = indexToFormat(st.FormatIndex)
				st.FormatChoice = formatToLabel(st.Config.Export.Format)
				st.persist(c, "导出格式已更新")
			}
		})
		if st.FormatIndex == 1 {
			prefsDivider(c, pal)
			q := float64(st.Config.Export.JPEGQuality)
			if q < 10 {
				q = 90
			}
			prefsRow(c, pal, "JPEG 压缩质量", "数值越高画质越清晰，体积相应增大", func() {
				ui.Row(c).AlignItems(ui.Center).Gap(10).Width(220).Children(func() {
					if ui.Slider(c.Key("jpeg_q"), &q, 10, 100).Grow(1).Changed() {
						st.Config.Export.JPEGQuality = int(math.Round(q))
						st.persist(c, "已保存")
					}
					ui.Textf(c, "%d%%", st.Config.Export.JPEGQuality).FontSize(12).FontWeight(500).TextColor(pal.TextSecondary).Width(36)
				})
			})
		}
		prefsDivider(c, pal)
		prefsRow(c, pal, "Retina 2× 原生分辨率", "关闭后按 1× 逻辑像素尺寸导出以减小体积", func() {
			if ui.Switch(c.Key("retina_scale"), &st.Config.Export.RetinaScale).Changed() {
				st.persist(c, "已保存")
			}
		})
	})
}

func prefsPermissionsPane(c *ui.Context, st *PrefsState, pal prefsThemePalette) {
	prefsGroup(c, pal, "macOS 系统授权", func() {
		permissionRowModern(c, pal, "屏幕录制", "用于 ScreenCaptureKit 零拷贝冻屏捕获", st.Permissions.ScreenRecording, func() {
			if st.Actions.RequestScreenRecording != nil {
				st.Permissions.ScreenRecording = st.Actions.RequestScreenRecording()
			}
			if st.Actions.OpenPermissionSettings != nil {
				_ = st.Actions.OpenPermissionSettings("screen")
			}
			c.Invalidate()
		})
		prefsDivider(c, pal)
		permissionRowModern(c, pal, "辅助功能", "用于识别窗口内按钮、输入框等控件边界（未授权自动降级）", st.Permissions.Accessibility, func() {
			if st.Actions.OpenPermissionSettings != nil {
				_ = st.Actions.OpenPermissionSettings("accessibility")
			}
		})
	})

	ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
		ui.Text(c, "授权完成后若仍显示未授权，可点击右侧重新检测").FontSize(11.5).TextColor(pal.TextMuted)
		ui.Button(c.Key("recheck_perms"), "重新检测权限").OnClick(func() {
			if st.Actions.CheckPermissions != nil {
				st.Permissions = st.Actions.CheckPermissions()
				st.StatusMessage = "权限状态已刷新"
				st.StatusIsError = false
				c.Invalidate()
			}
		})
	})
}

func prefsUpdatesPane(c *ui.Context, st *PrefsState, pal prefsThemePalette, icons *prefsIconSet) {
	ver := st.AppVersion
	if ver == "" {
		ver = "1.1.0"
	}

	// Identity header card
	ui.Row(c).
		FillWidth().
		Padding(16).
		Radius(10).
		Background(pal.Card).
		Border(1, pal.CardBorder).
		AlignItems(ui.Center).
		Justify(ui.SpaceBetween).
		Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(14).Children(func() {
				ui.Box(c).
					Width(44).
					Height(44).
					Radius(10).
					Background(pal.AccentSoft).
					AlignItems(ui.Center).
					Justify(ui.Center).
					Children(func() {
						if icons.logo != nil {
							ui.Icon(c, icons.logo).Width(22).Height(22).TextColor(pal.Accent)
						}
					})
				ui.Column(c).Gap(2).Children(func() {
					ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
						ui.Text(c, "PinGo").FontSize(15.5).FontWeight(600).TextColor(pal.TextPrimary)
						ui.Box(c).Padding(2, 7).Radius(999).Background(pal.KeycapBg).Children(func() {
							ui.Textf(c, "v%s", ver).FontSize(11).FontWeight(500).TextColor(pal.TextSecondary)
						})
					})
					ui.Text(c, "轻量原生 macOS 截图、矢量标注与悬浮贴图工具").FontSize(12).TextColor(pal.TextSecondary)
				})
			})

			ui.Button(c.Key("open_github"), "GitHub 仓库").OnClick(func() {
				if st.Actions.OpenURL != nil {
					_ = st.Actions.OpenURL(pingoRepoURL)
				}
			})
		})

	prefsGroup(c, pal, "软件更新", func() {
		prefsRow(c, pal, "自动检测 GitHub Release 更新", "按设定周期在后台静默检查新版本", func() {
			if ui.Switch(c.Key("auto_update"), &st.Config.Update.AutoCheck).Changed() {
				st.persist(c, "已保存")
			}
		})
		if st.Config.Update.AutoCheck {
			prefsDivider(c, pal)
			prefsRow(c, pal, "检测频率", "避免频繁请求 GitHub API", func() {
				if ui.Segmented(c.Key("interval_seg"), &st.IntervalIndex, "每天", "每 3 天", "每周").Changed() {
					st.Config.Update.IntervalHours = indexToInterval(st.IntervalIndex)
					st.persist(c, "检测周期已更新")
				}
			})
		}
		prefsDivider(c, pal)
		statusTitle, statusSub := formatUpdateStatus(st)
		prefsRow(c, pal, statusTitle, statusSub, func() {
			btnLabel := "立即检查"
			if st.CheckingUpdates {
				btnLabel = "检查中…"
			}
			btn := ui.Button(c.Key("check_updates_btn"), btnLabel)
			if st.CheckingUpdates {
				btn.Disabled(true)
			}
			btn.OnClick(func() {
				if st.CheckingUpdates || st.Actions.CheckUpdates == nil {
					return
				}
				st.CheckingUpdates = true
				st.UpdateError = ""
				c.Invalidate()
				go func() {
					info, err := st.Actions.CheckUpdates()
					runOnUI(func() {
						st.CheckingUpdates = false
						if err != nil {
							st.UpdateError = err.Error()
						} else {
							st.UpdateError = ""
							if info != nil {
								st.UpdateInfo = info
								if !info.CheckedAt.IsZero() {
									st.Config.Update.LastCheckedAt = info.CheckedAt
								}
							}
						}
						if c.Valid() {
							c.Invalidate()
						}
					})
				}()
			})
		})
	})

	if st.UpdateInfo != nil && st.UpdateInfo.HasUpdate {
		info := st.UpdateInfo
		ui.Column(c).
			FillWidth().
			Padding(16).
			Gap(10).
			Radius(10).
			Background(pal.UpdateCardBg).
			Border(1, pal.UpdateBorder).
			Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
					title := fmt.Sprintf("发现新版本 %s", info.TagName)
					if info.TagName == "" {
						title = fmt.Sprintf("发现新版本 v%s", info.LatestVersion)
					}
					ui.Text(c, title).FontSize(14).FontWeight(600).TextColor(pal.TextPrimary)
					if !info.PublishedAt.IsZero() {
						ui.Text(c, info.PublishedAt.Local().Format("2006-01-02")).FontSize(11.5).TextColor(pal.TextMuted)
					}
				})

				if notes := summarizeReleaseNotes(info.Notes, 5); notes != "" {
					ui.Text(c, notes).FontSize(12).TextColor(pal.TextSecondary)
				}

				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					dlLabel := "下载更新"
					if info.AssetName != "" {
						dlLabel = "下载 " + info.AssetName
					}
					ui.PrimaryButton(c.Key("download_update"), dlLabel).OnClick(func() {
						target := info.DownloadURL
						if target == "" {
							target = info.HTMLURL
						}
						if target == "" {
							target = pingoReleasesURL
						}
						if st.Actions.OpenURL != nil {
							_ = st.Actions.OpenURL(target)
						}
					})
					ui.Button(c.Key("view_release_notes"), "查看发布说明").OnClick(func() {
						target := info.HTMLURL
						if target == "" {
							target = pingoReleasesURL
						}
						if st.Actions.OpenURL != nil {
							_ = st.Actions.OpenURL(target)
						}
					})
				})
			})
	}
}

func prefsGroup(c *ui.Context, pal prefsThemePalette, caption string, content func()) {
	ui.Column(c).FillWidth().Gap(6).Children(func() {
		if caption != "" {
			ui.Text(c, caption).FontSize(11.5).FontWeight(600).TextColor(pal.TextMuted).Padding(0, 4)
		}
		ui.Column(c).
			FillWidth().
			Radius(10).
			Background(pal.Card).
			Border(1, pal.CardBorder).
			Children(content)
	})
}

func prefsDivider(c *ui.Context, pal prefsThemePalette) {
	ui.Box(c).FillWidth().Padding(0, 14).Children(func() {
		ui.Box(c).FillWidth().Height(1).Background(pal.Divider)
	})
}

func prefsRow(c *ui.Context, pal prefsThemePalette, title, subtitle string, control func()) {
	ui.Row(c).
		FillWidth().
		Padding(11, 14).
		Gap(16).
		AlignItems(ui.Center).
		Justify(ui.SpaceBetween).
		Children(func() {
			ui.Column(c).Gap(2).Grow(1).Children(func() {
				ui.Text(c, title).FontSize(13).FontWeight(500).TextColor(pal.TextPrimary)
				if subtitle != "" {
					ui.Text(c, subtitle).FontSize(11.5).TextColor(pal.TextMuted)
				}
			})
			if control != nil {
				control()
			}
		})
}

func permissionRowModern(c *ui.Context, pal prefsThemePalette, name, desc string, granted bool, onOpen func()) {
	prefsRow(c, pal, name, desc, func() {
		ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
			statusText := "未授权"
			dotCol := pal.Warning
			bgCol := pal.WarningBg
			if granted {
				statusText = "已授权"
				dotCol = pal.Success
				bgCol = pal.SuccessBg
			}
			ui.Row(c).
				Padding(3, 9).
				Radius(999).
				Gap(5).
				AlignItems(ui.Center).
				Background(bgCol).
				Children(func() {
					ui.Box(c).Width(6).Height(6).Radius(3).Background(dotCol)
					ui.Text(c, statusText).FontSize(11.5).FontWeight(500).TextColor(dotCol)
				})
			if !granted {
				ui.Button(c.Key("perm_"+name), "前往授权").OnClick(onOpen)
			}
		})
	})
}

func hotkeyRowModern(c *ui.Context, st *PrefsState, pal prefsThemePalette, label, desc, field, current string) {
	recording := st.RecordingField == field
	displayText := formatMacKeycap(current)
	if recording {
		displayText = "按下组合键…"
	}
	prefsRow(c, pal, label, desc, func() {
		bg := pal.KeycapBg
		border := pal.KeycapBorder
		textCol := pal.TextPrimary
		if recording {
			bg = pal.AccentSoft
			border = pal.Accent
			textCol = pal.Accent
		}
		btn := ui.ButtonBase(c.Key("hk_"+field)).
			Padding(5, 11).
			Radius(6).
			MinWidth(86).
			AlignItems(ui.Center).
			Justify(ui.Center).
			Background(bg).
			Border(1, border).
			OnClick(func() {
				if st.RecordingField == field {
					st.RecordingField = ""
				} else {
					st.RecordingField = field
				}
				c.Invalidate()
			})
		btn.Children(func() {
			ui.Text(c, displayText).FontSize(12).FontWeight(500).TextColor(textCol).SingleLine()
		})
	})
}

func formatMacKeycap(acc string) string {
	acc = strings.TrimSpace(acc)
	if acc == "" {
		return "未设置"
	}
	parts := strings.Split(acc, "+")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		tok := strings.TrimSpace(p)
		switch strings.ToLower(tok) {
		case "control", "ctrl", "⌃":
			out = append(out, "⌃")
		case "option", "opt", "alt", "⌥":
			out = append(out, "⌥")
		case "shift", "⇧":
			out = append(out, "⇧")
		case "command", "cmd", "super", "meta", "⌘":
			out = append(out, "⌘")
		default:
			if tok != "" {
				out = append(out, tok)
			}
		}
	}
	return strings.Join(out, " ")
}

func formatUpdateStatus(st *PrefsState) (title, subtitle string) {
	if st.CheckingUpdates {
		return "正在检查更新…", "正在连接 GitHub Releases"
	}
	if st.UpdateError != "" {
		return "检查更新失败", st.UpdateError
	}
	lastStr := "尚未检查"
	if !st.Config.Update.LastCheckedAt.IsZero() {
		lastStr = "上次检查：" + st.Config.Update.LastCheckedAt.Local().Format("2006-01-02 15:04")
	}
	if st.UpdateInfo == nil {
		return "检查新版本", lastStr
	}
	if st.UpdateInfo.HasUpdate {
		tag := st.UpdateInfo.TagName
		if tag == "" {
			tag = "v" + st.UpdateInfo.LatestVersion
		}
		return fmt.Sprintf("发现新版本 %s", tag), lastStr
	}
	return fmt.Sprintf("当前已是最新版本 (v%s)", st.AppVersion), lastStr
}

func summarizeReleaseNotes(notes string, maxLines int) string {
	notes = strings.TrimSpace(notes)
	if notes == "" {
		return ""
	}
	var kept []string
	for _, raw := range strings.Split(notes, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "```") {
			continue
		}
		line = strings.TrimLeft(line, "# ")
		line = strings.ReplaceAll(line, "**", "")
		line = strings.ReplaceAll(line, "`", "")
		kept = append(kept, line)
		if len(kept) >= maxLines {
			break
		}
	}
	return strings.Join(kept, "\n")
}

func previewExportFilename(tmpl string, format core.ExportFormat) string {
	tmpl = strings.TrimSpace(tmpl)
	if tmpl == "" {
		tmpl = "PinGo_{date}_{time}"
	}
	now := time.Now()
	repl := strings.NewReplacer(
		"{date}", now.Format("2006-01-02"),
		"{time}", now.Format("15-04-05"),
		"{timestamp}", now.Format("20060102-150405"),
		"{app}", "Safari",
	)
	ext := ".png"
	switch format {
	case core.FormatJPEG:
		ext = ".jpg"
	case core.FormatWebP:
		ext = ".webp"
	}
	return repl.Replace(tmpl) + ext
}

func appearanceToIndex(mode core.AppearanceMode) int {
	switch mode {
	case core.AppearanceLight:
		return 1
	case core.AppearanceDark:
		return 2
	default:
		return 0
	}
}

func indexToAppearance(idx int) core.AppearanceMode {
	switch idx {
	case 1:
		return core.AppearanceLight
	case 2:
		return core.AppearanceDark
	default:
		return core.AppearanceSystem
	}
}

func formatToIndex(f core.ExportFormat) int {
	switch f {
	case core.FormatJPEG:
		return 1
	case core.FormatWebP:
		return 2
	default:
		return 0
	}
}

func indexToFormat(idx int) core.ExportFormat {
	switch idx {
	case 1:
		return core.FormatJPEG
	case 2:
		return core.FormatWebP
	default:
		return core.FormatPNG
	}
}

func intervalToIndex(hours int) int {
	switch {
	case hours >= 168:
		return 2
	case hours >= 72:
		return 1
	default:
		return 0
	}
}

func indexToInterval(idx int) int {
	switch idx {
	case 2:
		return 168
	case 1:
		return 72
	default:
		return 24
	}
}

func setRecordedHotkey(hk *core.HotkeyConfig, field, val string) {
	switch field {
	case "capture":
		hk.Capture = val
	case "pin":
		hk.PinClipboard = val
	case "ocr":
		hk.QuickOCR = val
	case "scroll":
		hk.ScrollCapture = val
	case "toggle_pins":
		hk.TogglePins = val
	case "clear_ct":
		hk.ClearClickThrough = val
	}
}

func formatAccelerator(mods ui.Modifiers, key ui.Key) (string, bool) {
	if key == ui.KeyUnknown {
		return "", false
	}
	var parts []string
	if mods&ui.Ctrl != 0 {
		parts = append(parts, "Control")
	}
	if mods&ui.Alt != 0 {
		parts = append(parts, "Option")
	}
	if mods&ui.Shift != 0 {
		parts = append(parts, "Shift")
	}
	if mods&ui.Super != 0 {
		parts = append(parts, "Command")
	}
	keyName := uiKeyName(key)
	if keyName == "" {
		return "", false
	}
	parts = append(parts, keyName)
	return strings.Join(parts, "+"), true
}

func uiKeyName(k ui.Key) string {
	if k >= ui.KeyA && k <= ui.KeyZ {
		return string(rune('A' + (k - ui.KeyA)))
	}
	if k >= ui.Key0 && k <= ui.Key9 {
		return string(rune('0' + (k - ui.Key0)))
	}
	switch k {
	case ui.KeySpace:
		return "Space"
	case ui.KeyF1:
		return "F1"
	case ui.KeyF2:
		return "F2"
	case ui.KeyF3:
		return "F3"
	case ui.KeyF4:
		return "F4"
	case ui.KeyF5:
		return "F5"
	case ui.KeyF6:
		return "F6"
	case ui.KeyF7:
		return "F7"
	case ui.KeyF8:
		return "F8"
	case ui.KeyF9:
		return "F9"
	case ui.KeyF10:
		return "F10"
	case ui.KeyF11:
		return "F11"
	case ui.KeyF12:
		return "F12"
	}
	return ""
}

func detectBasicHotkeyConflicts(hk core.HotkeyConfig) []string {
	seen := make(map[string]string)
	entries := []struct{ name, val string }{
		{"智能截图", hk.Capture},
		{"剪贴板贴图", hk.PinClipboard},
		{"极速 OCR", hk.QuickOCR},
		{"滚动长截图", hk.ScrollCapture},
		{"显示/隐藏贴图", hk.TogglePins},
		{"解除鼠标穿透", hk.ClearClickThrough},
	}
	var out []string
	for _, e := range entries {
		norm := strings.ToLower(strings.TrimSpace(e.val))
		if norm == "" {
			continue
		}
		if prev, ok := seen[norm]; ok {
			out = append(out, fmt.Sprintf("%s 与 %s 使用了相同快捷键 (%s)", prev, e.name, e.val))
		} else {
			seen[norm] = e.name
		}
		switch norm {
		case "cmd+shift+3", "command+shift+3", "cmd+shift+4", "command+shift+4", "cmd+shift+5", "command+shift+5", "cmd+q", "command+q":
			out = append(out, fmt.Sprintf("%s (%s) 与 macOS 系统快捷键冲突", e.name, e.val))
		}
	}
	return out
}

func formatToLabel(f core.ExportFormat) string {
	switch f {
	case core.FormatJPEG:
		return "JPEG"
	case core.FormatWebP:
		return "WebP"
	default:
		return "PNG"
	}
}

func labelToFormat(s string) core.ExportFormat {
	switch strings.ToUpper(strings.TrimSpace(s)) {
	case "JPEG", "JPG":
		return core.FormatJPEG
	case "WEBP":
		return core.FormatWebP
	default:
		return core.FormatPNG
	}
}
