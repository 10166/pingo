package ui

import (
	"context"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/10166/pingo/internal/core"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	prefsTabGuide       = "guide"
	prefsTabGeneral     = "general"
	prefsTabHotkeys     = "hotkeys"
	prefsTabExport      = "export"
	prefsTabPermissions = "permissions"
	prefsTabUpdates     = "updates"

	pingoRepoURL     = "https://github.com/10166/pingo"
	pingoReleasesURL = "https://github.com/10166/pingo/releases"
)

// PrefsState holds mutable preference form state for the native Settings window.
//
// The plain fields are what the controller and tests read and write. The
// signals hold what the controls show, and ver counts changes to the rest,
// which the view follows: change a plain field, then call Touch.
type PrefsState struct {
	Config          core.Config
	Conflicts       []string
	Permissions     core.PermissionStatus
	guideCancel     context.CancelFunc
	permissionError string
	screenOpened    bool
	RecordingField  string // "", "capture", "pin", "ocr", "scroll", "toggle_pins", "clear_ct"
	FormatChoice    string
	MaxEntriesText  string
	StatusMessage   string
	StatusIsError   bool
	ActiveTab       string // general, hotkeys, export, permissions, updates; see SetTab
	UpdateInfo      *core.UpdateInfo
	CheckingUpdates bool
	UpdateError     string
	Installing      bool
	InstallPercent  int
	InstallError    string
	UpdateReady     bool
	AppVersion      string
	Actions         PrefsActions

	AppearanceIndex *ui.Signal[int] // 0=system, 1=light, 2=dark
	FormatIndex     *ui.Signal[int] // 0=PNG, 1=JPEG, 2=WebP
	IntervalIndex   *ui.Signal[int] // 0=24h, 1=72h, 2=168h
	JPEGQuality     *ui.Signal[float64]
	LaunchAtLogin   *ui.Signal[bool]
	AutoCopyOnDone  *ui.Signal[bool]
	HistoryEnabled  *ui.Signal[bool]
	RetinaScale     *ui.Signal[bool]
	AutoCheckUpdate *ui.Signal[bool]
	SaveDir         *ui.Signal[string]
	NameTemplate    *ui.Signal[string]

	ver *ui.Signal[uint64]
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
		ver = "1.2.0"
	}
	st := &PrefsState{
		Config:          cfg,
		Permissions:     perms,
		ActiveTab:       prefsTabGeneral,
		AppVersion:      ver,
		Actions:         actions,
		AppearanceIndex: ui.NewSignal(0),
		FormatIndex:     ui.NewSignal(0),
		IntervalIndex:   ui.NewSignal(0),
		JPEGQuality:     ui.NewSignal(90.0),
		LaunchAtLogin:   ui.NewSignal(false),
		AutoCopyOnDone:  ui.NewSignal(false),
		HistoryEnabled:  ui.NewSignal(false),
		RetinaScale:     ui.NewSignal(false),
		AutoCheckUpdate: ui.NewSignal(false),
		SaveDir:         ui.NewSignal(""),
		NameTemplate:    ui.NewSignal(""),
		ver:             ui.NewSignal(uint64(0)),
	}
	st.syncDerivedFields()
	st.RefreshConflicts()
	return st
}

// syncDerivedFields copies Config into the signals the controls hold.
func (st *PrefsState) syncDerivedFields() {
	st.AppearanceIndex.Set(appearanceToIndex(st.Config.Appearance))
	st.FormatIndex.Set(formatToIndex(st.Config.Export.Format))
	st.FormatChoice = formatToLabel(st.Config.Export.Format)
	st.IntervalIndex.Set(intervalToIndex(st.Config.Update.IntervalHours))
	q := float64(st.Config.Export.JPEGQuality)
	if q < 10 {
		q = 90
	}
	st.JPEGQuality.Set(q)
	st.LaunchAtLogin.Set(st.Config.LaunchAtLogin)
	st.AutoCopyOnDone.Set(st.Config.AutoCopyOnDone)
	st.HistoryEnabled.Set(st.Config.History.Enabled)
	st.RetinaScale.Set(st.Config.Export.RetinaScale)
	st.AutoCheckUpdate.Set(st.Config.Update.AutoCheck)
	st.SaveDir.Set(st.Config.Export.SaveDir)
	st.NameTemplate.Set(st.Config.Export.NameTemplate)
	st.MaxEntriesText = fmt.Sprintf("%d", st.Config.History.MaxEntries)
}

// Touch marks the state changed, for a plain field that the view shows: what
// reads it updates. Run it on the UI thread, after the change.
func (st *PrefsState) Touch() {
	if st == nil || st.ver == nil {
		return
	}
	st.ver.Update(func(v uint64) uint64 { return v + 1 })
}

// SetTab makes tab the pane the Settings window shows, giving up a shortcut
// recording. "" is the general pane.
func (st *PrefsState) SetTab(tab string) {
	if tab == "" {
		tab = prefsTabGeneral
	}
	if st.ActiveTab != tab {
		st.stopPermissionGuide()
		st.permissionError = ""
	}
	st.ActiveTab = tab
	if tab == prefsTabPermissions || tab == prefsTabGuide {
		st.refreshPermissions()
	}
	st.RecordingField = ""
	st.Touch()
}

// RefreshConflicts runs hotkey conflict checks against Config.Hotkeys.
func (st *PrefsState) RefreshConflicts() {
	if st.Actions.CheckHotkeyConflicts != nil {
		st.Conflicts = st.Actions.CheckHotkeyConflicts(st.Config.Hotkeys)
	} else {
		st.Conflicts = detectBasicHotkeyConflicts(st.Config.Hotkeys)
	}
	st.Touch()
}

// persist writes the controls' choices into Config, saves it and shows msg.
func (st *PrefsState) persist(msg string) {
	st.Config.Export.Format = indexToFormat(st.FormatIndex.Peek())
	st.FormatChoice = formatToLabel(st.Config.Export.Format)
	st.MaxEntriesText = fmt.Sprintf("%d", st.Config.History.MaxEntries)
	if st.Actions.SaveConfig != nil {
		if err := st.Actions.SaveConfig(st.Config); err != nil {
			st.StatusMessage = "保存失败：" + err.Error()
			st.StatusIsError = true
			st.Touch()
			return
		}
	}
	st.StatusIsError = false
	if msg != "" {
		st.StatusMessage = msg
	} else {
		st.StatusMessage = "已保存"
	}
	st.Touch()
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
		st.Touch()
	})
}

// SetCheckingUpdates updates the spinner/button state for update checks.
func (pc *PrefsWindowController) SetCheckingUpdates(checking bool) {
	pc.mu.Lock()
	st := pc.state
	pc.mu.Unlock()

	runOnUI(func() {
		st.CheckingUpdates = checking
		if checking {
			st.InstallError = ""
			st.UpdateError = ""
		}
		st.Touch()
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

	// Without a tab, the window opens on the pane it was left on.
	if tab != "" {
		st.SetTab(tab)
	} else if st.ActiveTab == "" || st.ActiveTab == prefsTabGuide {
		st.SetTab(prefsTabGeneral)
	} else {
		st.RecordingField = ""
	}

	if tab != prefsTabGuide && tab != prefsTabPermissions {
		st.refreshPermissions()
	}
	if st.Actions.LoadConfig != nil {
		st.Config = st.Actions.LoadConfig()
	}
	if st.Actions.IsLoginItemEnabled != nil {
		if enabled, err := st.Actions.IsLoginItemEnabled(); err == nil {
			st.Config.LaunchAtLogin = enabled
		}
	}
	st.syncDerivedFields()
	st.RefreshConflicts()
	st.StatusMessage = ""
	st.StatusIsError = false
	st.Touch()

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
			Content: ui.View(func() {
				ui.DynamicOn(func() bool { st.ver.Get(); return st.ActiveTab == prefsTabGuide }, func(guide bool) {
					if guide {
						permissionWelcome(st, pc.Hide)
					} else {
						PrefsView(st, pc.Hide)
					}
				})
			}),
		})
		excludeFromCapture(win)
		hideOnClose(win, pc.Hide)
		win.OnHide(st.stopPermissionGuide)
		win.OnFocus(func() {
			if st.ActiveTab == prefsTabGuide || st.ActiveTab == prefsTabPermissions {
				st.refreshPermissions()
			}
		})
		pc.mu.Lock()
		pc.win = win
		pc.mu.Unlock()
	}
	win.Show()
	win.Focus()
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

// prefsColors is the Settings window's palette in one appearance.
type prefsColors struct {
	Canvas        style.Color
	SidebarBg     style.Color
	SidebarBorder style.Color
	NavHover      style.Color
	NavSelected   style.Color
	Card          style.Color
	CardBorder    style.Color
	Divider       style.Color
	KeycapBg      style.Color
	KeycapBorder  style.Color
	TextPrimary   style.Color
	TextSecondary style.Color
	TextMuted     style.Color
	Success       style.Color
	SuccessBg     style.Color
	Warning       style.Color
	WarningBg     style.Color
	WarningBorder style.Color
	Danger        style.Color
	Accent        style.Color
	AccentSoft    style.Color
	UpdateCardBg  style.Color
	UpdateBorder  style.Color
}

// prefsThemePalette gives the palette's colors as functions of the window's
// theme, for style attributes that follow a light/dark change.
type prefsThemePalette struct {
	Canvas        func() style.Color
	SidebarBg     func() style.Color
	SidebarBorder func() style.Color
	NavHover      func() style.Color
	NavSelected   func() style.Color
	Card          func() style.Color
	CardBorder    func() style.Color
	Divider       func() style.Color
	KeycapBg      func() style.Color
	KeycapBorder  func() style.Color
	TextPrimary   func() style.Color
	TextSecondary func() style.Color
	TextMuted     func() style.Color
	Success       func() style.Color
	SuccessBg     func() style.Color
	Warning       func() style.Color
	WarningBg     func() style.Color
	WarningBorder func() style.Color
	Danger        func() style.Color
	Accent        func() style.Color
	AccentSoft    func() style.Color
	UpdateCardBg  func() style.Color
	UpdateBorder  func() style.Color
}

// makePrefsPalette returns the palette for theme, the window's, and for its
// vibrancy. Each color reads them when a style asks for it, so the style runs
// again when the appearance changes.
func makePrefsPalette(theme func() *ui.Theme, hasVibrancy func() bool) prefsThemePalette {
	colors := ui.NewMemo(func() prefsColors {
		t := theme()
		return makePrefsColors(t.Dark, t.Accent, hasVibrancy())
	})
	of := func(pick func(prefsColors) style.Color) func() style.Color {
		return func() style.Color { return pick(colors.Get()) }
	}
	return prefsThemePalette{
		Canvas:        of(func(p prefsColors) style.Color { return p.Canvas }),
		SidebarBg:     of(func(p prefsColors) style.Color { return p.SidebarBg }),
		SidebarBorder: of(func(p prefsColors) style.Color { return p.SidebarBorder }),
		NavHover:      of(func(p prefsColors) style.Color { return p.NavHover }),
		NavSelected:   of(func(p prefsColors) style.Color { return p.NavSelected }),
		Card:          of(func(p prefsColors) style.Color { return p.Card }),
		CardBorder:    of(func(p prefsColors) style.Color { return p.CardBorder }),
		Divider:       of(func(p prefsColors) style.Color { return p.Divider }),
		KeycapBg:      of(func(p prefsColors) style.Color { return p.KeycapBg }),
		KeycapBorder:  of(func(p prefsColors) style.Color { return p.KeycapBorder }),
		TextPrimary:   of(func(p prefsColors) style.Color { return p.TextPrimary }),
		TextSecondary: of(func(p prefsColors) style.Color { return p.TextSecondary }),
		TextMuted:     of(func(p prefsColors) style.Color { return p.TextMuted }),
		Success:       of(func(p prefsColors) style.Color { return p.Success }),
		SuccessBg:     of(func(p prefsColors) style.Color { return p.SuccessBg }),
		Warning:       of(func(p prefsColors) style.Color { return p.Warning }),
		WarningBg:     of(func(p prefsColors) style.Color { return p.WarningBg }),
		WarningBorder: of(func(p prefsColors) style.Color { return p.WarningBorder }),
		Danger:        of(func(p prefsColors) style.Color { return p.Danger }),
		Accent:        of(func(p prefsColors) style.Color { return p.Accent }),
		AccentSoft:    of(func(p prefsColors) style.Color { return p.AccentSoft }),
		UpdateCardBg:  of(func(p prefsColors) style.Color { return p.UpdateCardBg }),
		UpdateBorder:  of(func(p prefsColors) style.Color { return p.UpdateBorder }),
	}
}

func makePrefsColors(dark bool, accent style.Color, hasVibrancy bool) prefsColors {
	if accent == style.Transparent {
		accent = style.RGB(0, 122, 255)
	}
	if dark {
		sidebar := style.Hex("#242428")
		if hasVibrancy {
			sidebar = style.Transparent
		}
		return prefsColors{
			Canvas:        style.Hex("#1d1d20"),
			SidebarBg:     sidebar,
			SidebarBorder: style.RGBA(255, 255, 255, 0.08),
			NavHover:      style.RGBA(255, 255, 255, 0.06),
			NavSelected:   style.RGBA(255, 255, 255, 0.11),
			Card:          style.Hex("#28282c"),
			CardBorder:    style.RGBA(255, 255, 255, 0.09),
			Divider:       style.RGBA(255, 255, 255, 0.07),
			KeycapBg:      style.Hex("#34343a"),
			KeycapBorder:  style.RGBA(255, 255, 255, 0.16),
			TextPrimary:   style.Hex("#f5f5f7"),
			TextSecondary: style.Hex("#a1a1a6"),
			TextMuted:     style.Hex("#8e8e93"),
			Success:       style.Hex("#30d158"),
			SuccessBg:     style.RGBA(48, 209, 88, 0.14),
			Warning:       style.Hex("#ff9f0a"),
			WarningBg:     style.RGBA(255, 159, 10, 0.12),
			WarningBorder: style.RGBA(255, 159, 10, 0.34),
			Danger:        style.Hex("#ff453a"),
			Accent:        accent,
			AccentSoft:    accent.Alpha(0.16),
			UpdateCardBg:  accent.Alpha(0.10),
			UpdateBorder:  accent.Alpha(0.32),
		}
	}
	sidebar := style.Hex("#ececef")
	if hasVibrancy {
		sidebar = style.Transparent
	}
	return prefsColors{
		Canvas:        style.Hex("#f5f5f7"),
		SidebarBg:     sidebar,
		SidebarBorder: style.RGBA(0, 0, 0, 0.08),
		NavHover:      style.RGBA(0, 0, 0, 0.05),
		NavSelected:   style.RGBA(0, 0, 0, 0.08),
		Card:          style.Hex("#ffffff"),
		CardBorder:    style.RGBA(0, 0, 0, 0.08),
		Divider:       style.RGBA(0, 0, 0, 0.06),
		KeycapBg:      style.Hex("#f2f2f5"),
		KeycapBorder:  style.RGBA(0, 0, 0, 0.14),
		TextPrimary:   style.Hex("#1d1d1f"),
		TextSecondary: style.Hex("#6e6e73"),
		TextMuted:     style.Hex("#86868b"),
		Success:       style.Hex("#248a3d"),
		SuccessBg:     style.RGBA(36, 138, 61, 0.11),
		Warning:       style.Hex("#b25000"),
		WarningBg:     style.RGBA(245, 158, 11, 0.10),
		WarningBorder: style.RGBA(217, 119, 6, 0.30),
		Danger:        style.Hex("#d70015"),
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
// The view is made once: the pane, the badges, the notices and the colors follow
// the state's signals.
func PrefsView(st *PrefsState, onClose func()) {
	c := ui.Current()
	if st == nil {
		return
	}
	if st.ActiveTab == "" {
		st.ActiveTab = prefsTabGeneral
	}

	ui.Shortcut(0, ui.KeyEscape, func() {
		if st.RecordingField != "" {
			st.RecordingField = ""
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

	bar := c.TitleBar()
	pal := makePrefsPalette(c.Theme, func() bool { return c.Vibrancy().Get() })
	icons := loadPrefsIcons()

	root := ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill))

	root.Children(func() {
		// Left macOS Sidebar
		ui.Column().
			Style(style.Width(196), style.Height(style.Fill), style.NoShrink(true), style.Background(pal.SidebarBg), style.Padding(0, 10, 14, 10)).
			Children(func() {
				// Traffic-light clearance & window drag zone
				ui.Box().
					Style(style.Width(style.Fill), style.Height(func() float32 {
						return maxFloat32(bar.Get().Bottom+6, 44)
					})).
					DragWindow()

				navItems := []struct {
					id    string
					label string
					icon  *ui.SVG
					badge func() bool
				}{
					{prefsTabGeneral, "通用", icons.general, nil},
					{prefsTabHotkeys, "快捷键", icons.hotkeys, func() bool {
						st.ver.Get()
						return len(st.Conflicts) > 0
					}},
					{prefsTabExport, "导出", icons.export, nil},
					{prefsTabPermissions, platformText("权限", "OCR 语言"), icons.permissions, func() bool {
						st.ver.Get()
						return !isWindows && !st.Permissions.ScreenRecording
					}},
					{prefsTabUpdates, "更新与关于", icons.updates, func() bool {
						st.ver.Get()
						return st.UpdateInfo != nil && st.UpdateInfo.HasUpdate
					}},
				}

				ui.Column().Style(style.Width(style.Fill), style.Gap(2)).Children(func() {
					for _, item := range navItems {
						it := item
						prefsSidebarItem(pal, it.id, it.label, it.icon, st, it.badge)
					}
				})

				ui.Box().Style(style.Grow(1))

				ver := st.AppVersion
				if ver == "" {
					ver = "1.2.0"
				}
				ui.Row().Style(style.Padding(0, 10), style.Align(style.Center)).Children(func() {
					ui.Textf("PinGo v%s", ver).Style(style.FontSize(11), style.TextColor(pal.TextMuted))
				})
			})

		// 1px vertical sidebar divider
		ui.Box().Style(style.Width(1), style.Height(style.Fill), style.NoShrink(true), style.Background(pal.SidebarBorder))

		// Right Detail Canvas
		ui.Column().
			Style(style.Grow(1), style.Height(style.Fill), style.Background(pal.Canvas)).
			Children(func() {
				// Draggable content header
				ui.Row().
					Style(style.Width(style.Fill), style.Height(func() float32 {
						return maxFloat32(bar.Get().Height, 48)
					}), style.Padding(0, 28), style.Align(style.Center), style.Justify(style.SpaceBetween)).
					DragWindow().
					Children(func() {
						ui.Text(func() string {
							st.ver.Get()
							return tabTitle(st.ActiveTab)
						}).Style(style.FontSize(15.5), style.FontWeight(600), style.TextColor(pal.TextPrimary))
						// Notice of the last change, while there is one.
						ui.Show(func() bool {
							st.ver.Get()
							return st.StatusMessage != ""
						}, func() {
							ui.Text(func() string {
								st.ver.Get()
								return st.StatusMessage
							}).Style(style.FontSize(11.5), style.TextColor(func() style.Color {
								st.ver.Get()
								if st.StatusIsError {
									return pal.Danger()
								}
								return pal.TextMuted()
							}))
						})
					})

				ui.ScrollView().Style(style.Grow(1), style.Width(style.Fill), style.Padding(4, 28, 28, 28)).Children(func() {
					// The pane is made again when the tab changes.
					ui.DynamicOn(func() string {
						st.ver.Get()
						return st.ActiveTab
					}, func(tab string) {
						ui.Column().Key("tab_"+tab).Style(style.Width(style.Fill), style.Gap(18)).Children(func() {
							switch tab {
							case prefsTabHotkeys:
								prefsHotkeysPane(st, pal)
							case prefsTabExport:
								prefsExportPane(st, pal)
							case prefsTabPermissions:
								prefsPermissionsPane(st, pal)
							case prefsTabUpdates:
								prefsUpdatesPane(st, pal, icons)
							default:
								prefsGeneralPane(st, pal)
							}
						})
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
		return platformText("权限", "OCR 语言")
	case prefsTabUpdates:
		return "更新与关于"
	default:
		return "通用"
	}
}

// prefsSidebarItem is a row of the sidebar. active and badge are followed:
// the row is drawn chosen while active reports, with a dot while badge does.
func prefsSidebarItem(pal prefsThemePalette, id, label string, icon *ui.SVG, st *PrefsState, badge func() bool) {
	active := func() bool {
		st.ver.Get()
		return st.ActiveTab == id
	}
	ui.ButtonBase().Key("nav_"+id).
		Style(
			style.Width(style.Fill), style.Height(32), style.Padding(0, 10), style.Radius(7), style.Align(style.Center), style.Justify(style.SpaceBetween),
			style.Background(func() style.Color {
				if active() {
					return pal.NavSelected()
				}
				return style.Transparent
			}),
			// A state's attributes are constants, so the hover look follows the
			// theme and the active row as a bundle chosen anew.
			style.Dynamic(func() style.Attr {
				if active() {
					return style.Hover(style.Background(pal.NavSelected()))
				}
				return style.Hover(style.Background(pal.NavHover()))
			}),
		).
		OnClick(func() {
			st.SetTab(id)
		}).
		Children(func() {
			ui.Row().Style(style.Align(style.Center), style.Gap(9)).Children(func() {
				if icon != nil {
					ui.Icon(icon).Style(style.Width(15), style.Height(15), style.TextColor(func() style.Color {
						if active() {
							return pal.Accent()
						}
						return pal.TextSecondary()
					}))
				}
				ui.Text(label).Style(style.FontSize(13), style.FontWeight(func() style.Weight {
					if active() {
						return 600
					}
					return 400
				}), style.TextColor(pal.TextPrimary), style.SingleLine(true))
			})
			if badge != nil {
				ui.Show(badge, func() {
					ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(pal.Accent))
				})
			}
		})
}

func prefsGeneralPane(st *PrefsState, pal prefsThemePalette) {
	prefsGroup(pal, "外观", func() {
		prefsRow(pal, "界面外观", platformText("默认跟随 macOS 系统浅色与深色模式", "默认跟随 Windows 系统浅色与深色模式"), func() {
			ui.Segmented(st.AppearanceIndex, "跟随系统", "浅色", "深色").Key("appearance_seg").OnChange(func() {
				mode := indexToAppearance(st.AppearanceIndex.Get())
				st.Config.Appearance = mode
				if st.Actions.OnAppearanceChange != nil {
					st.Actions.OnAppearanceChange(mode)
				}
				st.persist("外观已切换")
			})
		})
	})

	prefsGroup(pal, "行为", func() {
		prefsRow(pal, "开机时自动启动", platformText("登录 macOS 后在菜单栏静默待机", "登录 Windows 后在系统托盘静默待机"), func() {
			ui.Switch(st.LaunchAtLogin, "").Key("launch_login").OnChange(func() {
				st.Config.LaunchAtLogin = st.LaunchAtLogin.Get()
				if st.Actions.SetLoginItemEnabled != nil {
					if err := st.Actions.SetLoginItemEnabled(st.Config.LaunchAtLogin); err != nil {
						st.StatusMessage = "登录项设置失败：" + err.Error()
						st.StatusIsError = true
						st.Touch()
						return
					}
				}
				st.persist("已保存")
			})
		})
		prefsDivider(pal)
		prefsRow(pal, "保存后自动复制", "完成截图导出或标注时同步写入剪贴板", func() {
			ui.Switch(st.AutoCopyOnDone, "").Key("auto_copy").OnChange(func() {
				st.Config.AutoCopyOnDone = st.AutoCopyOnDone.Get()
				st.persist("已保存")
			})
		})
	})

	prefsGroup(pal, "历史记录", func() {
		prefsRow(pal, "保留近期截图历史", "关闭历史面板后自动释放缩略图内存", func() {
			ui.Switch(st.HistoryEnabled, "").Key("hist_enabled").OnChange(func() {
				st.Config.History.Enabled = st.HistoryEnabled.Get()
				st.persist("已保存")
			})
		})
		// The limit is set only while history is kept.
		ui.Show(func() bool { return st.HistoryEnabled.Get() }, func() {
			prefsDivider(pal)
			prefsRow(pal, "最大保留条数", "超出上限时按最近使用顺序自动清理", func() {
				ui.Row().Style(style.Align(style.Center), style.Gap(8)).Children(func() {
					ui.Button("−").Key("hist_dec").OnClick(func() {
						if st.Config.History.MaxEntries > 5 {
							st.Config.History.MaxEntries -= 5
							st.persist("已保存")
						}
					})
					ui.Box().Style(style.MinWidth(48), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
						ui.Text(func() string {
							st.ver.Get()
							return fmt.Sprintf("%d 条", st.Config.History.MaxEntries)
						}).Style(style.FontSize(12.5), style.FontWeight(500), style.TextColor(pal.TextPrimary), style.SingleLine(true))
					})
					ui.Button("+").Key("hist_inc").OnClick(func() {
						if st.Config.History.MaxEntries < 200 {
							st.Config.History.MaxEntries += 5
							st.persist("已保存")
						}
					})
				})
			})
		})
	})

	ui.Row().Style(style.Width(style.Fill), style.Justify(style.End)).Children(func() {
		ui.Button("恢复默认设置").Key("reset_all").OnClick(func() {
			st.Config = core.DefaultConfig()
			st.syncDerivedFields()
			st.RefreshConflicts()
			if st.Actions.OnAppearanceChange != nil {
				st.Actions.OnAppearanceChange(st.Config.Appearance)
			}
			if st.Actions.SetLoginItemEnabled != nil {
				_ = st.Actions.SetLoginItemEnabled(st.Config.LaunchAtLogin)
			}
			st.persist("已恢复默认设置")
		})
	})
}

func prefsHotkeysPane(st *PrefsState, pal prefsThemePalette) {
	// Conflicts found in the configured shortcuts, while there are any.
	ui.Show(func() bool {
		st.ver.Get()
		return len(st.Conflicts) > 0
	}, func() {
		ui.Column().
			Style(style.Width(style.Fill), style.Padding(10, 14), style.Gap(4), style.Radius(10), style.Background(pal.WarningBg), style.BorderWidth(1), style.BorderColor(pal.WarningBorder)).
			Children(func() {
				ui.Text("检测到快捷键冲突").Style(style.FontSize(12.5), style.FontWeight(600), style.TextColor(pal.Warning))
				ui.For(func() []string {
					st.ver.Get()
					return st.Conflicts
				}, func(msg string) string { return msg }, func(msg string) {
					ui.Text("• "+msg).Style(style.FontSize(11.5), style.TextColor(pal.TextPrimary))
				})
			})
	})

	prefsGroup(pal, "全局快捷键", func() {
		items := []struct {
			label string
			desc  string
			field string
		}{
			{"智能截图", "冻屏并自动吸附窗口或 UI 控件边界", "capture"},
			{"悬浮贴图", "将当前选区或剪贴板内容置顶贴图", "pin"},
			{"极速文字识别", "框选后直接调用离线 OCR 并复制结果", "ocr"},
			{"滚动长截图", "捕获长网页或长文档并自动拼接", "scroll"},
			{"显示 / 隐藏全部贴图", "一键切换桌面上所有悬浮贴图可见性", "toggle_pins"},
			{"解除鼠标穿透", "恢复所有处于鼠标穿透状态的贴图交互", "clear_ct"},
		}
		for i, item := range items {
			if i > 0 {
				prefsDivider(pal)
			}
			it := item
			hotkeyRowModern(st, pal, it.label, it.desc, it.field, func() string {
				st.ver.Get()
				return hotkeyValue(st.Config.Hotkeys, it.field)
			})
		}
	})

	ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Justify(style.SpaceBetween)).Children(func() {
		ui.Text("点击右侧键帽即可录入新快捷键，按 Esc 取消").Style(style.FontSize(11.5), style.TextColor(pal.TextMuted))
		ui.Button("恢复默认快捷键").Key("reset_hotkeys").OnClick(func() {
			st.Config.Hotkeys = core.DefaultConfig().Hotkeys
			st.RecordingField = ""
			st.RefreshConflicts()
			st.persist("快捷键已恢复默认")
		})
	})
}

func prefsExportPane(st *PrefsState, pal prefsThemePalette) {
	prefsGroup(pal, "文件位置与命名", func() {
		prefsRow(pal, "保存目录", "默认截图保存文件夹", func() {
			ui.Row().Style(style.Align(style.Center), style.Gap(8), style.Width(310)).Children(func() {
				ui.TextInput(st.SaveDir).
					OnSubmit(func() {
						st.Config.Export.SaveDir = st.SaveDir.Get()
						st.persist("已保存")
					}).OnChange(func() {
					st.Config.Export.SaveDir = st.SaveDir.Get()
					st.persist("已保存")
				}).
					Key("save_dir").
					Style(style.Grow(1))
				ui.Button("浏览…").Key("browse_dir").OnClick(func() {
					if st.Actions.ChooseSaveDir != nil {
						if dir, err := st.Actions.ChooseSaveDir(st.Config.Export.SaveDir); err == nil && dir != "" {
							st.SaveDir.Set(dir)
							st.Config.Export.SaveDir = dir
							st.persist("保存目录已更新")
						}
					}
				})
			})
		})
		prefsDivider(pal)
		prefsRow(pal, "命名模板", "支持 {date} {time} {app} {timestamp}", func() {
			ui.TextInput(st.NameTemplate).
				OnSubmit(func() {
					st.Config.Export.NameTemplate = st.NameTemplate.Get()
					st.persist("已保存")
				}).OnChange(func() {
				st.Config.Export.NameTemplate = st.NameTemplate.Get()
				st.persist("已保存")
			}).
				Key("name_tmpl").
				Style(style.Width(220))
		})
		prefsDivider(pal)
		ui.Row().Style(style.Width(style.Fill), style.Padding(9, 14), style.Align(style.Center), style.Justify(style.SpaceBetween)).Children(func() {
			ui.Text("文件名预览").Style(style.FontSize(12), style.TextColor(pal.TextMuted))
			ui.Text(func() string {
				st.ver.Get()
				return previewExportFilename(st.Config.Export.NameTemplate, indexToFormat(st.FormatIndex.Get()))
			}).Style(style.FontSize(12), style.TextColor(pal.TextSecondary))
		})
	})

	prefsGroup(pal, "图像格式", func() {
		prefsRow(pal, "默认导出格式", "支持无损 PNG、高压缩 JPEG 与纯 Go WebP", func() {
			ui.Segmented(st.FormatIndex, "PNG", "JPEG", "WebP").Key("format_seg").OnChange(func() {
				st.Config.Export.Format = indexToFormat(st.FormatIndex.Get())
				st.FormatChoice = formatToLabel(st.Config.Export.Format)
				st.persist("导出格式已更新")
			})
		})
		// JPEG alone has a quality.
		ui.Show(func() bool { return st.FormatIndex.Get() == 1 }, func() {
			prefsDivider(pal)
			prefsRow(pal, "JPEG 压缩质量", "数值越高画质越清晰，体积相应增大", func() {
				ui.Row().Style(style.Align(style.Center), style.Gap(10), style.Width(220)).Children(func() {
					ui.Slider(st.JPEGQuality, 10, 100).
						Key("jpeg_q").
						OnChange(func() {
							st.Config.Export.JPEGQuality = int(math.Round(st.JPEGQuality.Get()))
							st.persist("已保存")
						}).
						Style(style.Grow(1))
					ui.Text(func() string {
						st.ver.Get()
						return fmt.Sprintf("%d%%", st.Config.Export.JPEGQuality)
					}).Style(style.FontSize(12), style.FontWeight(500), style.TextColor(pal.TextSecondary), style.Width(36))
				})
			})
		})
		prefsDivider(pal)
		prefsRow(pal, "Retina 2× 原生分辨率", "关闭后按 1× 逻辑像素尺寸导出以减小体积", func() {
			ui.Switch(st.RetinaScale, "").Key("retina_scale").OnChange(func() {
				st.Config.Export.RetinaScale = st.RetinaScale.Get()
				st.persist("已保存")
			})
		})
	})
}

func prefsPermissionsPane(st *PrefsState, pal prefsThemePalette) {
	if isWindows {
		c := ui.Current()
		status := ui.NewSignal("正在检测…")
		check := func() {
			go func() {
				msg := "未安装 OCR 语言，请在 Windows 设置中添加语言。"
				if st.Actions.OCRLanguages != nil {
					tags, err := st.Actions.OCRLanguages()
					if err != nil {
						msg = err.Error()
					} else if len(tags) > 0 {
						msg = "已安装 " + strings.Join(tags, "、") + "　当前使用 " + tags[0]
					}
				}
				c.Post(func() { status.Set(msg) })
			}()
		}
		prefsGroup(pal, "Windows 离线文字识别", func() {
			ui.Text(status).Style(style.FontSize(13), style.TextColor(pal.TextPrimary))
			prefsDivider(pal)
			ui.Text("优先使用简体中文，其次为繁体中文、英语及其他已安装语言。").Style(style.FontSize(12), style.TextColor(pal.TextSecondary))
			ui.Text("添加语言后，点击重新检测。二维码和条码识别无需语言包。").Style(style.FontSize(12), style.TextColor(pal.TextSecondary))
		})
		ui.Button("重新检测").OnClick(check)
		check()
		return
	}
	permissionControls(st, pal, nil)
}

func prefsUpdatesPane(st *PrefsState, pal prefsThemePalette, icons *prefsIconSet) {
	c := ui.Current()
	ver := st.AppVersion
	if ver == "" {
		ver = "1.2.0"
	}

	// Identity header card
	ui.Row().
		Style(style.Width(style.Fill), style.Padding(16), style.Radius(10), style.Background(pal.Card), style.BorderWidth(1), style.BorderColor(pal.CardBorder), style.Align(style.Center), style.Justify(style.SpaceBetween)).
		Children(func() {
			ui.Row().Style(style.Align(style.Center), style.Gap(14)).Children(func() {
				ui.Box().
					Style(style.Width(44), style.Height(44), style.Radius(10), style.Background(pal.AccentSoft), style.Align(style.Center), style.Justify(style.Center)).
					Children(func() {
						if icons.logo != nil {
							ui.Icon(icons.logo).Style(style.Width(22), style.Height(22), style.TextColor(pal.Accent))
						}
					})
				ui.Column().Style(style.Gap(2)).Children(func() {
					ui.Row().Style(style.Align(style.Center), style.Gap(8)).Children(func() {
						ui.Text("PinGo").Style(style.FontSize(15.5), style.FontWeight(600), style.TextColor(pal.TextPrimary))
						ui.Box().Style(style.Padding(2, 7), style.Radius(999), style.Background(pal.KeycapBg)).Children(func() {
							ui.Textf("v%s", ver).Style(style.FontSize(11), style.FontWeight(500), style.TextColor(pal.TextSecondary))
						})
					})
					ui.Text(platformText("轻量原生 macOS 截图、矢量标注与悬浮贴图工具", "轻量原生 Windows 截图、矢量标注与悬浮贴图工具")).Style(style.FontSize(12), style.TextColor(pal.TextSecondary))
				})
			})

			ui.Button("GitHub 仓库").Key("open_github").OnClick(func() {
				if st.Actions.OpenURL != nil {
					_ = st.Actions.OpenURL(pingoRepoURL)
				}
			})
		})

	prefsGroup(pal, "软件更新", func() {
		prefsRow(pal, "自动检测 GitHub Release 更新", "按设定周期在后台静默检查新版本", func() {
			ui.Switch(st.AutoCheckUpdate, "").Key("auto_update").OnChange(func() {
				st.Config.Update.AutoCheck = st.AutoCheckUpdate.Get()
				st.persist("已保存")
			})
		})
		// How often to check is set only while checking is on.
		ui.Show(func() bool { return st.AutoCheckUpdate.Get() }, func() {
			prefsDivider(pal)
			prefsRow(pal, "检测频率", "避免频繁请求 GitHub API", func() {
				ui.Segmented(st.IntervalIndex, "每天", "每 3 天", "每周").Key("interval_seg").OnChange(func() {
					st.Config.Update.IntervalHours = indexToInterval(st.IntervalIndex.Get())
					st.persist("检测周期已更新")
				})
			})
		})
		prefsDivider(pal)
		prefsRow(pal,
			func() string {
				st.ver.Get()
				title, _ := formatUpdateStatus(st)
				return title
			},
			func() string {
				st.ver.Get()
				_, subtitle := formatUpdateStatus(st)
				return subtitle
			},
			func() {
				ui.Button(func() string {
					st.ver.Get()
					if st.CheckingUpdates {
						return "检查中…"
					}
					return "立即检查"
				}).
					Key("check_updates_btn").
					Disabled(func() bool {
						st.ver.Get()
						return st.CheckingUpdates || st.Installing || st.UpdateReady
					}).
					OnClick(func() {
						if st.CheckingUpdates || st.Installing || st.UpdateReady || st.Actions.CheckUpdates == nil {
							return
						}
						st.CheckingUpdates = true
						st.UpdateError = ""
						st.Touch()
						go func() {
							info, err := st.Actions.CheckUpdates()
							// The check runs off the window's thread: its result
							// comes back as a posted function, on the main thread.
							c.Post(func() {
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
								st.Touch()
							})
						}()
					})
			})
	})

	// The release the last check found, if it found one. The card is made for
	// that release and again for another.
	ui.DynamicOn(func() string {
		st.ver.Get()
		if st.UpdateInfo == nil || !st.UpdateInfo.HasUpdate {
			return ""
		}
		return fmt.Sprintf("%s@%s/%t", st.UpdateInfo.TagName, st.UpdateInfo.LatestVersion, st.UpdateInfo.HasUpdatePackage)
	}, func(release string) {
		if release == "" {
			return
		}
		info := st.UpdateInfo
		ui.Column().
			Style(style.Width(style.Fill), style.Padding(16), style.Gap(10), style.Radius(10), style.Background(pal.UpdateCardBg), style.BorderWidth(1), style.BorderColor(pal.UpdateBorder)).
			Children(func() {
				ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Justify(style.SpaceBetween)).Children(func() {
					title := fmt.Sprintf("发现新版本 %s", info.TagName)
					if info.TagName == "" {
						title = fmt.Sprintf("发现新版本 v%s", info.LatestVersion)
					}
					ui.Text(title).Style(style.FontSize(14), style.FontWeight(600), style.TextColor(pal.TextPrimary))
					if !info.PublishedAt.IsZero() {
						ui.Text(info.PublishedAt.Local().Format("2006-01-02")).Style(style.FontSize(11.5), style.TextColor(pal.TextMuted))
					}
				})

				if notes := summarizeReleaseNotes(info.Notes, 5); notes != "" {
					ui.Text(notes).Style(style.FontSize(12), style.TextColor(pal.TextSecondary))
				}

				canInstall := info.HasUpdatePackage && st.Actions.InstallUpdate != nil && st.Actions.Restart != nil
				ui.Show(func() bool { st.ver.Get(); return st.InstallError != "" }, func() {
					ui.Text(func() string { st.ver.Get(); return st.InstallError }).Style(style.FontSize(12), style.TextColor(pal.Danger))
				})
				ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
					download := func() {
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
					}
					if canInstall {
						ui.PrimaryButton(func() string {
							st.ver.Get()
							switch {
							case st.UpdateReady:
								return "重启完成更新"
							case st.Installing && st.InstallPercent == 100:
								return "正在校验并安装…"
							case st.Installing:
								return fmt.Sprintf("正在下载 %d%%", st.InstallPercent)
							default:
								return "下载并安装"
							}
						}).Key("install_update").Disabled(func() bool {
							st.ver.Get()
							return st.Installing || st.CheckingUpdates
						}).OnClick(func() { st.installOrRestart(c, info.LatestVersion) })
						ui.Button("手动下载").Key("download_update").OnClick(download)
					} else {
						ui.PrimaryButton("下载更新").Key("download_update").OnClick(download)
					}
					ui.Button("查看发布说明").Key("view_release_notes").OnClick(func() {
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
	})
}

func (st *PrefsState) installOrRestart(c *ui.Context, version string) {
	if st.Installing || st.CheckingUpdates {
		return
	}
	st.InstallError = ""
	if st.UpdateReady {
		if err := st.Actions.Restart(); err != nil {
			st.InstallError = err.Error()
		}
		st.Touch()
		return
	}
	st.Installing = true
	st.InstallPercent = 0
	st.Touch()
	go func() {
		err := st.Actions.InstallUpdate(version, func(percent int) {
			c.Post(func() {
				st.InstallPercent = percent
				st.Touch()
			})
		})
		c.Post(func() {
			st.Installing = false
			st.UpdateReady = err == nil
			if err != nil {
				st.InstallError = err.Error()
			}
			st.Touch()
		})
	}()
}

func prefsGroup(pal prefsThemePalette, caption string, content func()) {
	ui.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
		if caption != "" {
			ui.Text(caption).Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(pal.TextMuted), style.Padding(0, 4))
		}
		ui.Column().
			Style(style.Width(style.Fill), style.Radius(10), style.Background(pal.Card), style.BorderWidth(1), style.BorderColor(pal.CardBorder)).
			Children(content)
	})
}

func prefsDivider(pal prefsThemePalette) {
	ui.Box().Style(style.Width(style.Fill), style.Padding(0, 14)).Children(func() {
		ui.Box().Style(style.Width(style.Fill), style.Height(1), style.Background(pal.Divider))
	})
}

// prefsRow is a titled row of a group, with its control at the end. title and
// subtitle are text, or a function, signal or memo giving it, which the row follows.
func prefsRow[T, S ui.StringValue](pal prefsThemePalette, title T, subtitle S, control func()) {
	ui.Row().
		Style(style.Width(style.Fill), style.Padding(11, 14), style.Gap(16), style.Align(style.Center), style.Justify(style.SpaceBetween)).
		Children(func() {
			ui.Column().Style(style.Gap(2), style.Grow(1)).Children(func() {
				ui.Text(title).Style(style.FontSize(13), style.FontWeight(500), style.TextColor(pal.TextPrimary))
				ui.Text(subtitle).Style(style.FontSize(11.5), style.TextColor(pal.TextMuted))
			})
			if control != nil {
				control()
			}
		})
}

// permissionRowModern is a row telling whether a permission is granted, with
// the button to get it while granted reports it is not.
func permissionRowModern(pal prefsThemePalette, name, desc string, required bool, granted func() bool, onOpen func()) {
	prefsRow(pal, name, desc, func() {
		ui.Row().Style(style.Align(style.Center), style.Gap(8)).Children(func() {
			ui.Row().
				Style(style.Padding(3, 9), style.Radius(999), style.Gap(5), style.Align(style.Center), style.Background(func() style.Color {
					if granted() {
						return pal.SuccessBg()
					}
					return pal.WarningBg()
				})).
				Children(func() {
					ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(func() style.Color {
						if granted() {
							return pal.Success()
						}
						return pal.Warning()
					}))
					ui.Text(func() string {
						if granted() {
							return "已授权"
						}
						return "未授权"
					}).Style(style.FontSize(11.5), style.FontWeight(500), style.TextColor(func() style.Color {
						if granted() {
							return pal.Success()
						}
						return pal.Warning()
					}))
				})
			ui.Show(func() bool { return !granted() }, func() {
				button := ui.Button[string]
				if required {
					button = ui.PrimaryButton[string]
				}
				button("前往授权").Key("perm_" + name).OnClick(onOpen)
			})
		})
	})
}

// hotkeyRowModern is a row showing a shortcut as a keycap. A click on the
// keycap starts recording into field: the keycap then takes the keys pressed,
// the next combination it can name being the shortcut, until Escape gives the
// recording up. current gives the shortcut as it is set.
func hotkeyRowModern(st *PrefsState, pal prefsThemePalette, label, desc, field string, current func() string) {
	recording := func() bool {
		st.ver.Get()
		return st.RecordingField == field
	}
	prefsRow(pal, label, desc, func() {
		var keycap ui.Element
		keycap = ui.ButtonBase().Key("hk_"+field).
			Style(
				style.Padding(5, 11), style.Radius(6), style.MinWidth(86), style.Align(style.Center), style.Justify(style.Center),
				style.Background(func() style.Color {
					if recording() {
						return pal.AccentSoft()
					}
					return pal.KeycapBg()
				}),
				style.BorderWidth(1),
				style.BorderColor(func() style.Color {
					if recording() {
						return pal.Accent()
					}
					return pal.KeycapBorder()
				}),
			).
			OnClick(func() {
				if st.RecordingField == field {
					st.RecordingField = ""
				} else {
					st.RecordingField = field
				}
				st.Touch()
				// The keys pressed reach the keycap while it has the focus.
				keycap.Focus()
			}).
			OnKey(func(ev ui.KeyEvent) bool {
				if st.RecordingField != field {
					return false
				}
				if ev.Key == ui.KeyEscape {
					st.RecordingField = ""
					st.Touch()
					return true
				}
				acc, ok := formatAccelerator(ev.Mods, ev.Key)
				if !ok {
					return true
				}
				setRecordedHotkey(&st.Config.Hotkeys, field, acc)
				st.RecordingField = ""
				st.RefreshConflicts()
				st.persist("快捷键已更新")
				return true
			})
		keycap.Children(func() {
			ui.Text(func() string {
				if recording() {
					return "按下组合键…"
				}
				return formatKeycap(current())
			}).Style(style.FontSize(12), style.FontWeight(500), style.TextColor(func() style.Color {
				if recording() {
					return pal.Accent()
				}
				return pal.TextPrimary()
			}), style.SingleLine(true))
		})
	})
}

func formatKeycap(acc string) string {
	acc = strings.TrimSpace(acc)
	if acc == "" {
		return "未设置"
	}
	if isWindows {
		return strings.ReplaceAll(core.NormalizeHotkeyFor("windows", acc), "Control+", "Ctrl+")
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
	if st.UpdateReady {
		return "更新已就绪", "重启 PinGo 后生效，请先保存需要保留的贴图"
	}
	if st.Installing {
		return "正在更新 PinGo", "请等待下载和签名校验完成"
	}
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
		"{app}", platformText("Safari", "Edge"),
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

// hotkeyValue is the shortcut set for field, as setRecordedHotkey sets it.
func hotkeyValue(hk core.HotkeyConfig, field string) string {
	switch field {
	case "capture":
		return hk.Capture
	case "pin":
		return hk.PinClipboard
	case "ocr":
		return hk.QuickOCR
	case "scroll":
		return hk.ScrollCapture
	case "toggle_pins":
		return hk.TogglePins
	case "clear_ct":
		return hk.ClearClickThrough
	}
	return ""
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
		parts = append(parts, platformText("Option", "Alt"))
	}
	if mods&ui.Shift != 0 {
		parts = append(parts, "Shift")
	}
	if mods&ui.Super != 0 {
		parts = append(parts, platformText("Command", "Win"))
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
		if isWindows {
			norm = core.NormalizeHotkeyFor("windows", e.val)
		}
		if norm == "" {
			continue
		}
		if prev, ok := seen[norm]; ok {
			out = append(out, fmt.Sprintf("%s 与 %s 使用了相同快捷键 (%s)", prev, e.name, e.val))
		} else {
			seen[norm] = e.name
		}
		if isWindows {
			if core.WindowsShortcutDescription(norm) != "" {
				out = append(out, fmt.Sprintf("%s (%s) 与 Windows 系统快捷键冲突", e.name, e.val))
			}
			continue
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
