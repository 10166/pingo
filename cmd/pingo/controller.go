package main

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"log"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/10166/pingo/internal/annotate"
	"github.com/10166/pingo/internal/app"
	"github.com/10166/pingo/internal/capture"
	"github.com/10166/pingo/internal/core"
	"github.com/10166/pingo/internal/ocr"
	"github.com/10166/pingo/internal/platform"
	"github.com/10166/pingo/internal/stitch"
	"github.com/10166/pingo/internal/ui"
	"github.com/egoist/mygo"
	native "github.com/egoist/mygo/ui"
)

//go:embed tray_template.png
var trayTemplatePNG []byte

type captureIntent uint8

const (
	intentStandard captureIntent = iota
	intentQuickOCR
	intentScroll
)

// AppController wires all Wave 1 modules into PinGo's end-to-end desktop workflow.
type AppController struct {
	mu sync.Mutex

	platform    *platform.Platform
	configStore *app.ConfigStore
	cfg         core.Config
	state       *app.StateMachine
	perms       *app.PermissionCoordinator
	history     core.HistoryStore
	clipboard   core.ClipboardPort
	captureCrd  *capture.Coordinator
	snapEngine  *capture.SnapEngine
	stitcher    *stitch.RollingStitcher

	docAdapter  *annotateDocAdapter
	overlayCtrl *ui.OverlayController
	pinMgr      *ui.PinManager
	scrollHUD   *ui.ScrollHUDController
	historyWin  *ui.HistoryWindowController
	prefsWin    *ui.PrefsWindowController
	toastCtrl   *ui.ToastController

	// Active session state
	interactive, frozen time.Duration
	activeDisplay       core.DisplayInfo
	activeFrame         *core.CapturedFrame
	activeBatch         *capture.CaptureBatch
	captureReady        chan struct{}
	frameReady          chan struct{}
	cancelFrame         context.CancelFunc
	reclaim             *time.Timer
	cachedWindows       []core.WindowInfo
	lastSample          *capture.MagnifierSample
	reannotatePin       *core.PinSpec
	pendingRepeat       *core.LogicalRect

	// Scroll capture loop
	scrollMu     sync.Mutex // serializes stitching and teardown, never held for UI calls
	scrollCancel context.CancelFunc
	scrollPaused atomic.Bool
	scrollActive atomic.Bool
	scrollEscape bool // temporary global shortcut, UI thread only

	// Hotkeys & updates
	registeredHotkeys []string
	pinSeq            atomic.Uint64
	tray              *mygo.Tray
	updater           *app.UpdateChecker
	latestUpdate      *core.UpdateInfo
	updateBusy        atomic.Bool
	updateCancel      context.CancelFunc
	installCancel     context.CancelFunc
}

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

func NewAppController(
	plat *platform.Platform,
	cfgStore *app.ConfigStore,
	history core.HistoryStore,
	clipboard core.ClipboardPort,
) *AppController {
	if plat == nil {
		plat = platform.NewStub()
	}
	cfg := core.DefaultConfig()
	if cfgStore != nil {
		if loaded, err := cfgStore.Load(); err == nil {
			cfg = loaded
		}
	}

	ctrl := &AppController{
		platform:    plat,
		configStore: cfgStore,
		cfg:         cfg,
		state:       app.NewStateMachine(),
		perms:       app.NewPermissionCoordinator(plat.Inspector),
		history:     history,
		clipboard:   clipboard,
		captureCrd:  capture.NewCoordinator(plat.Capturer, plat.Inspector),
		snapEngine:  capture.NewSnapEngine(int32(os.Getpid())),

		docAdapter: newAnnotateDocAdapter(),
		toastCtrl:  ui.NewToastController(),
		updater:    app.NewUpdateChecker(appVersion),
	}

	// One signal serves all windows, including pins opened during startup.
	var preparingOCR *native.Signal[bool]
	if worker, ok := plat.OCR.(interface{ WarmupDone() <-chan struct{} }); ok {
		if done := worker.WarmupDone(); done != nil {
			preparingOCR = native.NewSignal(true)
			mygo.App.WhenReady(func() {
				go func() {
					<-done
					mygo.RunOnMain(func() { preparingOCR.Set(false) })
				}()
			})
		}
	}
	overlayActions := ui.OverlayActions{
		PreparingOCR:      preparingOCR,
		OnCopy:            ctrl.handleOverlayCopy,
		OnSave:            ctrl.handleOverlaySave,
		OnPin:             ctrl.handleOverlayPin,
		OnOCR:             ctrl.handleOverlayOCR,
		OnQuickOCRText:    ctrl.handleQuickOCRText,
		OnFormatOCR:       ctrl.handleFormatOCR,
		OnCopyText:        ctrl.handleCopyText,
		OnCopyColor:       ctrl.handleCopyText,
		OnStartScroll:     ctrl.handleStartScroll,
		OnCancel:          ctrl.handleOverlayCancel,
		OnDelayCapture:    ctrl.handleDelayCapture,
		OnRepeatLast:      ctrl.handleRepeatLast,
		OnInspectWindows:  ctrl.handleInspectWindows,
		OnInspectElements: ctrl.handleInspectElements,
		OnSampleMagnifier: ctrl.handleSampleMagnifier,
	}
	ctrl.overlayCtrl = ui.NewOverlayController(plat.WindowLevel, overlayActions)
	ctrl.overlayCtrl.SetAnnotationDoc(ctrl.docAdapter)

	pinActions := ui.PinActions{
		PreparingOCR: preparingOCR,
		OnCopyImage:  ctrl.handlePinCopyImage,
		OnSaveImage:  ctrl.handlePinSaveImage,
		OnOCR:        ctrl.handlePinOCR,
		OnSelectText: ctrl.handlePinSelectText,
		OnCopyText:   ctrl.handleCopyText,
		OnReannotate: ctrl.handlePinReannotate,
		OnClosed: func(string) {
			if runtime.GOOS == "darwin" {
				ctrl.mu.Lock()
				ctrl.scheduleReclaimLocked()
				ctrl.mu.Unlock()
			}
		},
	}
	ctrl.pinMgr = ui.NewPinManager(pinActions)

	scrollActions := ui.ScrollActions{
		OnPause:  func() { ctrl.scrollPaused.Store(true) },
		OnResume: func() { ctrl.scrollPaused.Store(false) },
		OnDone:   ctrl.finishScrollCapture,
		OnCancel: ctrl.cancelScrollCapture,
	}
	ctrl.scrollHUD = ui.NewScrollHUDController(scrollActions)

	var historyActions ui.HistoryActions
	if ctrl.history != nil {
		historyActions = ui.HistoryActions{
			List:          ctrl.history.List,
			LoadThumbnail: ctrl.history.LoadThumbnail,
			LoadFull:      ctrl.history.LoadFull,
			OnCopyEntry:   ctrl.handleHistoryCopy,
			OnPinEntry:    ctrl.handleHistoryPin,
			Delete:        ctrl.history.Delete,
			Clear:         ctrl.history.Clear,
		}
	}
	ctrl.historyWin = ui.NewHistoryWindowController(historyActions)

	prefsActions := ui.PrefsActions{
		LoadConfig: ctrl.loadConfig,
		SaveConfig: ctrl.saveConfig,
		CheckHotkeyConflicts: func(hk core.HotkeyConfig) []string {
			conflicts := app.DetectHotkeyConflicts(hk)
			out := make([]string, 0, len(conflicts))
			for _, c := range conflicts {
				out = append(out, c.Message)
			}
			return out
		},
		CheckPermissions:    ctrl.perms.Status,
		Restart:             ctrl.restartPinGo,
		IsLoginItemEnabled:  plat.LoginItem.IsEnabled,
		SetLoginItemEnabled: plat.LoginItem.SetEnabled,
		ChooseSaveDir: func(current string) (string, error) {
			paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
				Title:             "选择默认截图保存目录",
				DefaultPath:       expandUserHome(current),
				Directory:         true,
				CreateDirectories: true,
			})
			if err != nil || len(paths) == 0 {
				return current, err
			}
			return paths[0], nil
		},
		OnAppearanceChange: applyThemeSource,
		CheckUpdates:       ctrl.CheckUpdatesManual,
		OpenURL:            mygo.Shell.OpenExternal,
		AppVersion:         appVersion,
	}
	if runtime.GOOS == "darwin" {
		prefsActions.AppBundle = runningAppBundle()
		prefsActions.GuidePermission = ctrl.guidePermission
	}
	if canInstallUpdate() {
		prefsActions.InstallUpdate = ctrl.installUpdate
	}
	if provider, ok := plat.OCR.(interface{ Languages() ([]string, error) }); ok {
		prefsActions.OCRLanguages = provider.Languages
	}
	ctrl.prefsWin = ui.NewPrefsWindowController(prefsActions)

	return ctrl
}

// Start warms display metadata and sets up the menu bar and global shortcuts.
func (c *AppController) Start() {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := c.platform.Capturer.Warmup(ctx); err != nil {
			log.Printf("pingo: capture warmup note: %v", err)
		}
	}()

	mygo.Screen.OnDisplaysChanged(func() {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_ = c.platform.Capturer.RefreshDisplays(ctx)
		}()
	})

	// macOS creates its renderer on the first capture. Even a hidden 1x1
	// window initializes Metal and retains its own rendering resources.
	if runtime.GOOS == "windows" {
		c.overlayCtrl.Prewarm(c.primaryLogicalDisplay())
		time.AfterFunc(2*time.Second, debug.FreeOSMemory)
	}

	applyThemeSource(c.loadConfig().Appearance)
	c.setupAppMenu()
	c.setupTray()
	c.registerHotkeys(c.cfg.Hotkeys)
	if runtime.GOOS == "darwin" {
		c.showStartupPermissions()
	}
	c.startAutoUpdateLoop()
	// A tray app may start successfully without showing a window.
	mygo.Updater.ConfirmStart()
	if version := mygo.Updater.RolledBack(); version != "" {
		c.showToast("已恢复上一版本", "v"+version+" 启动失败，已回退", "warning")
	}
}

func (c *AppController) setupAppMenu() {
	if !supportsAppMenu() {
		return
	}
	icons := loadMenuIcons()
	cfg := c.loadConfig()
	c.mu.Lock()
	latest := c.latestUpdate
	c.mu.Unlock()
	updateLabel := "检查更新..."
	if latest != nil && latest.HasUpdate && latest.TagName != "" {
		updateLabel = fmt.Sprintf("发现新版本 %s...", latest.TagName)
	}

	appMenu := mygo.NewMenu([]*mygo.MenuItem{
		{
			Label: "PinGo",
			Submenu: []*mygo.MenuItem{
				{Label: "关于 PinGo", Role: mygo.RoleAbout, Icon: icons.info},
				{Label: updateLabel, Icon: icons.update, Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
					c.handleMenuCheckUpdates()
				}},
				mygo.Separator(),
				{Label: "偏好设置...", Accelerator: "CmdOrCtrl+,", Icon: icons.settings, Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
					c.prefsWin.Open()
				}},
				{Label: "截图历史", Accelerator: "CmdOrCtrl+Y", Icon: icons.history, Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
					c.historyWin.Open()
				}},
				mygo.Separator(),
				{Label: "隐藏 PinGo", Role: mygo.RoleHide},
				{Label: "隐藏其他", Role: mygo.RoleHideOthers},
				mygo.Separator(),
				{Label: "退出 PinGo", Role: mygo.RoleQuit, Accelerator: "CmdOrCtrl+Q", Icon: icons.quit},
			},
		},
		{
			Label: "截图",
			Submenu: []*mygo.MenuItem{
				{Label: "智能截图", Accelerator: cfg.Hotkeys.Capture, Icon: icons.capture, Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
					c.BeginCapture(intentStandard)
				}},
				{Label: "悬浮贴图", Accelerator: cfg.Hotkeys.PinClipboard, Icon: icons.pin, Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
					c.handlePinShortcut()
				}},
				{Label: "文字识别 OCR", Accelerator: cfg.Hotkeys.QuickOCR, Icon: icons.ocr, Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
					c.BeginCapture(intentQuickOCR)
				}},
				{Label: "滚动长截图", Accelerator: cfg.Hotkeys.ScrollCapture, Icon: icons.scroll, Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
					c.BeginCapture(intentScroll)
				}},
				mygo.Separator(),
				{Label: "关闭全部贴图", Icon: icons.closeAll, Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
					c.pinMgr.CloseAll()
				}},
			},
		},
		{
			Label: "编辑",
			Submenu: []*mygo.MenuItem{
				{Role: mygo.RoleUndo},
				{Role: mygo.RoleRedo},
				mygo.Separator(),
				{Role: mygo.RoleCut},
				{Role: mygo.RoleCopy},
				{Role: mygo.RolePaste},
				{Role: mygo.RoleSelectAll},
			},
		},
		{
			Label: "窗口",
			Submenu: []*mygo.MenuItem{
				{Role: mygo.RoleMinimize},
				{Role: mygo.RoleClose},
			},
		},
	})
	mygo.App.SetMenu(appMenu)
}

// Shutdown releases all active windows, global shortcuts, and capture resources.
func (c *AppController) Shutdown() {
	c.mu.Lock()
	c.stopFrameLocked()
	uc := c.updateCancel
	c.updateCancel = nil
	if c.installCancel != nil {
		c.installCancel()
	}
	c.mu.Unlock()
	if uc != nil {
		uc()
	}
	c.prefsWin.StopPermissionGuide()
	c.cancelScrollCapture()
	mygo.GlobalShortcut.UnregisterAll()
	c.pinMgr.CloseAll()
	// Closing the last pin or canceling a scroll can schedule reclamation.
	c.mu.Lock()
	c.stopReclaimLocked()
	c.mu.Unlock()
	c.overlayCtrl.Dismiss()
	c.state.ForceResetToIdle()
	_ = c.platform.Capturer.Close()
}

func (c *AppController) buildTrayMenu() *mygo.Menu {
	icons := loadMenuIcons()
	hk := c.loadConfig().Hotkeys
	return mygo.NewMenu([]*mygo.MenuItem{
		{
			ID:          "capture",
			Label:       "智能截图",
			Accelerator: hk.Capture,
			Icon:        icons.capture,
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				c.BeginCapture(intentStandard)
			},
		},
		{
			ID:          "pin",
			Label:       "悬浮贴图",
			Accelerator: hk.PinClipboard,
			Icon:        icons.pin,
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				c.handlePinShortcut()
			},
		},
		{
			ID:          "ocr",
			Label:       "文字识别 OCR",
			Accelerator: hk.QuickOCR,
			Icon:        icons.ocr,
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				c.BeginCapture(intentQuickOCR)
			},
		},
		{
			ID:          "scroll",
			Label:       "滚动长截图",
			Accelerator: hk.ScrollCapture,
			Icon:        icons.scroll,
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				c.BeginCapture(intentScroll)
			},
		},
		{
			ID:    "more_capture",
			Label: "更多截图",
			Icon:  icons.timer,
			Submenu: []*mygo.MenuItem{
				{ID: "delay_3", Label: "延时截图 · 3 秒", Icon: icons.timer, Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
					c.BeginDelayedCapture(3)
				}},
				{ID: "delay_5", Label: "延时截图 · 5 秒", Icon: icons.timer, Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
					c.BeginDelayedCapture(5)
				}},
				mygo.Separator(),
				{ID: "repeat_last", Label: "重复上次选区", Icon: icons.repeat, Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
					c.handleRepeatLast()
				}},
			},
		},
		mygo.Separator(),
		{
			ID:    "pin_manage",
			Label: "贴图管理",
			Icon:  icons.layers,
			Submenu: []*mygo.MenuItem{
				{
					ID:          "toggle_pins",
					Label:       "显示 / 隐藏全部贴图",
					Accelerator: hk.TogglePins,
					Icon:        icons.eye,
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						visible := c.pinMgr.ToggleAllVisible()
						if visible {
							c.showToast("已显示全部贴图", "", "info")
						} else {
							c.showToast("已隐藏全部贴图", "", "info")
						}
					},
				},
				{
					ID:          "clear_click_through",
					Label:       "解除全部鼠标穿透",
					Accelerator: hk.ClearClickThrough,
					Icon:        icons.pointer,
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						n := c.pinMgr.ClearAllClickThrough()
						c.showToast("已解除鼠标穿透", fmt.Sprintf("恢复 %d 个贴图窗口交互", n), "info")
					},
				},
				mygo.Separator(),
				{
					ID:    "close_pins",
					Label: "关闭全部贴图",
					Icon:  icons.closeAll,
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						c.pinMgr.CloseAll()
					},
				},
			},
		},
		mygo.Separator(),
		{
			ID:          "history",
			Label:       "截图历史",
			Accelerator: "CmdOrCtrl+Y",
			Icon:        icons.history,
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				c.historyWin.Open()
			},
		},
		{
			ID:          "prefs",
			Label:       "偏好设置...",
			Accelerator: "CmdOrCtrl+,",
			Icon:        icons.settings,
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				c.prefsWin.Open()
			},
		},
		{
			ID:    "check_updates",
			Label: c.updateMenuLabel(),
			Icon:  icons.update,
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				c.handleMenuCheckUpdates()
			},
		},
		mygo.Separator(),
		{ID: "about", Label: "关于 PinGo", Role: mygo.RoleAbout, Icon: icons.info},
		{ID: "quit", Label: "退出 PinGo", Role: mygo.RoleQuit, Accelerator: "CmdOrCtrl+Q", Icon: icons.quit},
	})
}

func (c *AppController) setupTray() {
	menu := c.buildTrayMenu()
	icon, iconIsTemplate := trayIcon()
	tray, err := mygo.NewTray(mygo.TrayOptions{
		ID:             "dev.pingo.tray",
		Icon:           icon,
		IconIsTemplate: iconIsTemplate,
		ToolTip:        "PinGo · 截图、标注与悬浮贴图",
		Menu:           menu,
	})
	if err != nil {
		log.Printf("pingo: tray init error: %v", err)
		return
	}
	c.tray = tray
}

// handlePinShortcut pins the active overlay selection when capturing, or clipboard content when idle.
func (c *AppController) handlePinShortcut() {
	if c.overlayCtrl != nil && c.overlayCtrl.IsActive() {
		st := c.overlayCtrl.State()
		if st != nil && !st.EditingText && st.HasSelection && !st.Selection.Empty() {
			c.handleOverlayPin(st.Selection, st.AnnotationItems())
			return
		}
	}
	c.PinFromClipboard()
}

func (c *AppController) registerHotkeys(hk core.HotkeyConfig) {
	mygo.GlobalShortcut.UnregisterAll()
	c.scrollEscape = false
	c.registeredHotkeys = nil

	bind := func(acc string, fn func()) {
		if strings.TrimSpace(acc) == "" {
			return
		}
		if err := mygo.GlobalShortcut.Register(acc, fn); err != nil {
			log.Printf("pingo: failed to register hotkey %q: %v", acc, err)
			return
		}
		c.registeredHotkeys = append(c.registeredHotkeys, acc)
	}

	bind(hk.Capture, func() { c.BeginCapture(intentStandard) })
	bind(hk.PinClipboard, func() { c.handlePinShortcut() })
	bind(hk.QuickOCR, func() { c.BeginCapture(intentQuickOCR) })
	bind(hk.ScrollCapture, func() { c.BeginCapture(intentScroll) })
	bind(hk.TogglePins, func() { c.pinMgr.ToggleAllVisible() })
	bind(hk.ClearClickThrough, func() {
		n := c.pinMgr.ClearAllClickThrough()
		c.showToast("已解除鼠标穿透", fmt.Sprintf("恢复 %d 个贴图", n), "info")
	})
	if c.scrollActive.Load() {
		c.bindScrollEscape()
	}
}

// The scroll HUD leaves keyboard focus in the app being scrolled. Keep its
// local shortcut as a fallback if the OS won't grant the temporary binding.
func (c *AppController) bindScrollEscape() {
	if !mygo.App.IsReady() {
		return
	}
	if err := mygo.GlobalShortcut.Register("Escape", c.cancelScrollCapture); err != nil {
		log.Printf("pingo: scroll capture Escape unavailable: %v", err)
		return
	}
	c.scrollEscape = true
}

// BeginCapture prepares the frame and shows the selector when capture is safe.
func (c *AppController) BeginCapture(intent captureIntent) {
	tHotkey := time.Now()
	if c.scrollActive.Load() {
		c.cancelScrollCapture()
	}
	if !c.perms.CanCapture() {
		c.prefsWin.OpenPermissionGuide()
		return
	}

	c.prefsWin.HidePermissionGuide()
	if c.state.State() != app.StateIdle {
		c.overlayCtrl.Dismiss()
		c.state.ForceResetToIdle()
	}
	if err := c.state.Transition(app.StateCapturing); err != nil {
		return
	}

	readyCh := make(chan struct{})
	frameReady := make(chan struct{})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	c.mu.Lock()
	c.stopFrameLocked()
	c.cancelFrame = cancel
	c.reannotatePin = nil
	c.lastSample = nil
	c.activeFrame = nil
	c.captureReady = readyCh
	c.frameReady = frameReady
	c.stopReclaimLocked()
	if c.activeBatch != nil {
		c.activeBatch.Release()
		c.activeBatch = nil
	}
	c.mu.Unlock()

	cursor := c.platform.Inspector.CursorPosition()
	displays := c.platform.Capturer.Displays()
	activeDisp, ok := capture.ResolveActiveDisplay(displays, cursor)
	if !ok {
		activeDisp = c.primaryLogicalDisplay()
	}
	cursorLocal := capture.LogicalPointToDisplayLocal(activeDisp, cursor)
	var session *capture.CaptureSession
	var err error
	parallel := false
	if runtime.GOOS == "windows" && len(displays) > 0 {
		c.overlayCtrl.Prewarm(activeDisp)
		if guard, ok := c.platform.WindowLevel.(interface{ ExcludedFromCapture(uintptr) bool }); ok {
			parallel = guard.ExcludedFromCapture(c.overlayCtrl.NativeHandle())
		}
		session, err = c.captureCrd.StartOverlay(ctx, displays, activeDisp, cursor)
	}
	windows, _ := c.platform.Inspector.ListVisibleWindows()
	var elems []core.UIElementInfo
	if runtime.GOOS != "windows" && c.perms.CanSnapUIElements() {
		elems = c.inspectElementsAt(cursor, windows)
	}

	c.mu.Lock()
	c.activeDisplay = activeDisp
	c.cachedWindows = windows
	var overlayIntent ui.OverlayIntent
	switch intent {
	case intentQuickOCR:
		overlayIntent = ui.IntentQuickOCR
	case intentScroll:
		overlayIntent = ui.IntentScroll
	default:
		overlayIntent = ui.IntentStandard
	}
	c.mu.Unlock()

	// WDA_EXCLUDEFROMCAPTURE lets Windows render the selector while capture
	// reads the underlying desktop. Otherwise leave the shell hidden.
	show := func() {
		c.overlayCtrl.BeginSessionAt(activeDisp, windows, elems, cursorLocal)
		c.overlayCtrl.SetIntent(overlayIntent)
		c.interactive = time.Since(tHotkey)
		_ = c.state.Transition(app.StateOverlayActive)
	}
	if parallel {
		show()
	}
	go func() {
		defer close(readyCh)
		defer cancel()
		if session == nil && err == nil {
			session, err = c.captureCrd.StartCapture(ctx)
		}
		var res capture.ActiveResult
		if err == nil {
			res = <-session.ActiveReady()
			err = res.Err
			if err == nil {
				_, err = c.platform.MaterializePixels(res.Frame)
			}
		}
		freeze := time.Since(tHotkey)
		c.mu.Lock()
		current := c.captureReady == readyCh
		if current && err == nil {
			c.activeFrame = res.Frame
			c.state.AttachFrames(res.Frame)
		}
		c.mu.Unlock()
		// A very early copy/save can be waiting on the UI thread.
		close(frameReady)
		if current {
			runOnUI(func() {
				c.mu.Lock()
				if c.captureReady != readyCh || (parallel && !c.overlayCtrl.IsActive()) {
					c.mu.Unlock()
					return
				}
				repeatRect := c.pendingRepeat
				c.pendingRepeat = nil
				c.mu.Unlock()
				if err != nil {
					c.showToast("截屏失败", err.Error(), "error")
					c.handleOverlayCancel()
					return
				}
				if !parallel {
					show()
				}
				c.frozen = freeze
				c.overlayCtrl.AttachCapturedFrame(res.Frame)
				if repeatRect != nil && !repeatRect.Empty() {
					local := capture.LogicalToDisplayLocal(activeDisp, *repeatRect)
					st := c.overlayCtrl.State()
					st.Selection = local
					st.HasSelection = true
					st.Touch()
				}
				if res.Timing != nil {
					res.Timing.HotkeyAt = tHotkey
					res.Timing.TotalInteractiveNs = c.interactive.Nanoseconds()
					res.Timing.TotalFreezeNs = freeze.Nanoseconds()
					log.Printf("pingo: capture interactive=%v freeze=%v attached=%v", c.interactive, freeze, time.Since(tHotkey))
				}
			})
		}
		if session != nil {
			batch, _ := session.Wait()
			if batch != nil {
				c.mu.Lock()
				if c.captureReady == readyCh && err == nil {
					c.activeBatch = batch
					for _, f := range batch.Frames {
						if f != res.Frame {
							c.state.AttachFrames(f)
						}
					}
				} else {
					batch.Release()
				}
				c.mu.Unlock()
			}
		}
	}()
}

// BeginDelayedCapture runs a 3s/5s countdown before capturing.
func (c *AppController) BeginDelayedCapture(seconds int) {
	if seconds <= 0 {
		seconds = 3
	}
	c.showToast("延时截图倒计时", fmt.Sprintf("%d 秒后自动冻屏...", seconds), "info")
	go func() {
		time.Sleep(time.Duration(seconds) * time.Second)
		runOnUI(func() {
			c.BeginCapture(intentStandard)
		})
	}()
}

func (c *AppController) handleDelayCapture(seconds int) {
	c.handleOverlayCancel()
	c.BeginDelayedCapture(seconds)
}

func (c *AppController) handleRepeatLast() {
	rect, ok := c.captureCrd.LastSelection()
	if !ok || rect.Empty() {
		c.showToast("暂无历史选区", "请先框选一次截图区域", "warning")
		return
	}
	c.BeginCapture(intentStandard)
	c.mu.Lock()
	rCopy := rect
	c.pendingRepeat = &rCopy
	c.mu.Unlock()
}

func (c *AppController) ensureCompositedSelection(rect core.LogicalRect) (*image.NRGBA, core.DisplayInfo, string, error) {
	c.mu.Lock()
	disp := c.activeDisplay
	frame := c.activeFrame
	readyCh := c.frameReady
	rePin := c.reannotatePin
	c.mu.Unlock()

	if rect.Empty() {
		return nil, disp, "", errors.New("empty selection")
	}

	if frame == nil && readyCh != nil && rePin == nil && c.overlayCtrl.State().BackdropImg == nil {
		select {
		case <-readyCh:
			c.mu.Lock()
			frame = c.activeFrame
			c.mu.Unlock()
		case <-time.After(1500 * time.Millisecond):
		}
	}

	var cropped *image.NRGBA
	var err error
	if frame != nil {
		if _, err := c.platform.MaterializePixels(frame); err != nil {
			return nil, disp, "", err
		}
		globalRect := capture.DisplayLocalToLogical(disp, rect)
		c.captureCrd.SetLastSelection(globalRect)
		cropped, err = capture.CropNRGBA(frame, globalRect)
		if err != nil {
			return nil, disp, "", err
		}
	} else if st := c.overlayCtrl.State(); st.BackdropImg != nil {
		scale := disp.Scale
		if scale <= 0 {
			scale = 1
		}
		phys := rect.ToPhysical(scale)
		cropped, err = capture.CropImageNRGBA(st.BackdropImg, image.Rect(phys.X, phys.Y, phys.X+phys.W, phys.Y+phys.H))
		if err != nil {
			return nil, disp, "", err
		}
	} else if rePin != nil && rePin.Image != nil {
		cropped = toNRGBA(rePin.Image)
	} else {
		return nil, disp, "", errors.New("no captured frame available")
	}

	scale := disp.Scale
	if scale <= 0 {
		scale = 2.0
	}
	cfg := c.loadConfig()
	composited := annotate.Composite(cropped, c.docAdapter.Document(), scale, cfg.Export.RetinaScale)
	appName := c.frontmostAppAt(capture.DisplayLocalToLogical(disp, rect))
	return composited, disp, appName, nil
}

func (c *AppController) frontmostAppAt(globalRect core.LogicalRect) string {
	center := core.LogicalPoint{X: globalRect.X + globalRect.W/2, Y: globalRect.Y + globalRect.H/2}
	c.mu.Lock()
	wins := c.cachedWindows
	c.mu.Unlock()
	for _, w := range wins {
		if w.IsOnScreen && w.Bounds.Contains(center) && w.OwnerName != "" {
			return w.OwnerName
		}
	}
	return "PinGo"
}

func (c *AppController) handleOverlayCopy(rect core.LogicalRect, _ []core.AnnotationItem) {
	img, _, appName, err := c.ensureCompositedSelection(rect)
	if err != nil {
		c.showToast("复制失败", err.Error(), "error")
		return
	}
	if c.clipboard == nil {
		c.showToast("写入剪贴板失败", "clipboard unavailable", "error")
		return
	}
	if err := c.clipboard.WriteImage(img); err != nil {
		c.showToast("写入剪贴板失败", err.Error(), "error")
		return
	}
	c.recordHistoryAsync(img, appName)
	c.dismissToIdle()
	c.showToast("已复制到剪贴板", fmt.Sprintf("%d × %d px", img.Bounds().Dx(), img.Bounds().Dy()), "success")
}

func (c *AppController) handleOverlaySave(rect core.LogicalRect, _ []core.AnnotationItem) {
	img, _, appName, err := c.ensureCompositedSelection(rect)
	if err != nil {
		c.showToast("保存失败", err.Error(), "error")
		return
	}
	outPath, err := c.saveImageToDisk(img, appName)
	if err != nil {
		c.showToast("保存文件失败", err.Error(), "error")
		return
	}
	if c.loadConfig().AutoCopyOnDone && c.clipboard != nil {
		_ = c.clipboard.WriteImage(img)
	}
	c.recordHistoryAsync(img, appName)
	c.dismissToIdle()
	c.showToast("已保存截图", filepath.Base(outPath), "success")
}

func (c *AppController) handleOverlayPin(rect core.LogicalRect, _ []core.AnnotationItem) {
	img, disp, appName, err := c.ensureCompositedSelection(rect)
	if err != nil {
		c.showToast("创建贴图失败", err.Error(), "error")
		return
	}
	globalRect := capture.DisplayLocalToLogical(disp, rect)
	id := fmt.Sprintf("pin-%d", c.pinSeq.Add(1))
	spec := core.PinSpec{
		ID:          id,
		ContentType: core.PinImage,
		ScreenRect:  globalRect,
		Image:       img,
		Scale:       1.0,
		Opacity:     1.0,
		HasShadow:   true,
	}
	c.dismissToPin()
	if _, err := c.pinMgr.CreatePin(spec); err != nil {
		c.showToast("贴图窗口创建失败", err.Error(), "error")
		return
	}
	if runtime.GOOS == "windows" {
		c.recordHistoryAsync(img, appName)
	}
}

func (c *AppController) handleOverlayOCR(ctx context.Context, rect core.LogicalRect, _ []core.AnnotationItem) (*core.OCRResult, error) {
	var (
		img        *image.NRGBA
		layoutMode core.TextLayoutMode
		compErr    error
	)
	runOnUI(func() {
		if compErr = ctx.Err(); compErr != nil {
			return
		}
		img, _, _, compErr = c.ensureCompositedSelection(rect)
		if st := c.overlayCtrl.State(); st != nil {
			layoutMode = st.OCRLayoutMode
		}
	})
	if compErr != nil {
		return nil, compErr
	}

	tOCR := time.Now()
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	res, err := c.platform.OCR.Recognize(ctx, img)
	if err != nil {
		log.Printf("pingo: OCR error after %v: %v", time.Since(tOCR), err)
		return nil, err
	}
	log.Printf("pingo: OCR completed in %v (blocks=%d barcodes=%d size=%dx%d)",
		time.Since(tOCR), len(res.Blocks), len(res.Barcodes), img.Bounds().Dx(), img.Bounds().Dy())
	if res != nil && (res.FullText == "" || runtime.GOOS == "windows" && len(res.Barcodes) > 0) {
		text, _ := ocr.PreferBarcodeOrText(res, layoutMode)
		res.FullText = text
	}

	return res, nil
}

func (c *AppController) handleQuickOCRText(text string) {
	if c.clipboard != nil {
		_ = c.clipboard.WriteText(text)
	}
	c.dismissToIdle()
	c.showToast(fmt.Sprintf("已识别并复制 %d 字", len([]rune(text))), previewSnippet(text), "success")
}

func (c *AppController) handleFormatOCR(res *core.OCRResult, mode core.TextLayoutMode) string {
	if res == nil {
		return ""
	}
	text, _ := ocr.PreferBarcodeOrText(res, mode)
	return text
}

func (c *AppController) handleCopyText(text string) {
	if text == "" || c.clipboard == nil {
		return
	}
	_ = c.clipboard.WriteText(text)
	c.showToast("已复制文本", previewSnippet(text), "success")
}

func (c *AppController) handleOverlayCancel() {
	c.dismissToIdle()
}

func (c *AppController) stopFrameLocked() {
	if c.cancelFrame != nil {
		c.cancelFrame()
		c.cancelFrame = nil
	}
	c.captureReady = nil
	c.frameReady = nil
	c.pendingRepeat = nil
}

func (c *AppController) stopReclaimLocked() {
	if c.reclaim != nil {
		c.reclaim.Stop()
		c.reclaim = nil
	}
}

// Stop cannot recall a timer already waiting for the UI thread. Check its
// identity again there and before asking Go to return the freed pages.
func (c *AppController) scheduleReclaimLocked() {
	if (runtime.GOOS != "windows" && runtime.GOOS != "darwin") || !mygo.App.IsReady() {
		return
	}
	c.stopReclaimLocked()
	var timer *time.Timer
	stillIdle := func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.reclaim == timer && c.state.State() == app.StateIdle
	}
	timer = time.AfterFunc(750*time.Millisecond, func() {
		mygo.RunOnMain(func() {
			if !stillIdle() {
				return
			}
			c.overlayCtrl.RecycleShell()
			// Allow the last UI frame and driver cleanup to finish before GC.
			time.AfterFunc(450*time.Millisecond, func() {
				if stillIdle() {
					debug.FreeOSMemory()
				}
			})
		})
	})
	c.reclaim = timer
}

func (c *AppController) dismissToIdle() {
	c.overlayCtrl.Dismiss()
	c.mu.Lock()
	if c.activeBatch != nil {
		c.activeBatch.Release()
		c.activeBatch = nil
	}
	c.activeFrame = nil
	c.stopFrameLocked()
	c.scheduleReclaimLocked()
	c.cachedWindows = nil
	c.lastSample = nil
	c.reannotatePin = nil
	c.mu.Unlock()

	_ = c.state.Transition(app.StateIdle)
	if c.state.State() != app.StateIdle {
		c.state.ForceResetToIdle()
	}
}

func (c *AppController) dismissToPin() {
	c.overlayCtrl.Dismiss()
	c.mu.Lock()
	if c.activeBatch != nil {
		c.activeBatch.Release()
		c.activeBatch = nil
	}
	c.activeFrame = nil
	c.stopFrameLocked()
	c.scheduleReclaimLocked()
	c.cachedWindows = nil
	c.lastSample = nil
	c.reannotatePin = nil
	c.mu.Unlock()

	_ = c.state.Transition(app.StatePinCreated)
	_ = c.state.Transition(app.StateIdle)
	if c.state.State() != app.StateIdle {
		c.state.ForceResetToIdle()
	}
}

func (c *AppController) handleInspectWindows() []core.WindowInfo {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cachedWindows
}

func (c *AppController) inspectElementsAt(globalPt core.LogicalPoint, windows []core.WindowInfo) []core.UIElementInfo {
	if c.platform == nil || c.platform.Inspector == nil {
		return nil
	}
	type windowAXInspector interface {
		ElementAtForWindows(pt core.LogicalPoint, windows []core.WindowInfo) ([]core.UIElementInfo, error)
	}
	if axWin, ok := c.platform.Inspector.(windowAXInspector); ok && len(windows) > 0 {
		elems, err := axWin.ElementAtForWindows(globalPt, windows)
		if err != nil {
			return nil
		}
		return elems
	}
	elems, err := c.platform.Inspector.ElementAt(globalPt)
	if err != nil {
		return nil
	}
	return elems
}

func (c *AppController) handleInspectElements(pt core.LogicalPoint) []core.UIElementInfo {
	if !c.perms.CanSnapUIElements() {
		return nil
	}
	c.mu.Lock()
	disp := c.activeDisplay
	wins := c.cachedWindows
	c.mu.Unlock()
	globalPt := core.LogicalPoint{
		X: disp.Bounds.X + pt.X,
		Y: disp.Bounds.Y + pt.Y,
	}
	return c.inspectElementsAt(globalPt, wins)
}

func (c *AppController) handleSampleMagnifier(pt core.LogicalPoint) *ui.MagnifierSample {
	c.mu.Lock()
	frame := c.activeFrame
	disp := c.activeDisplay
	c.mu.Unlock()
	if frame == nil || len(frame.Pixels) == 0 {
		return nil
	}
	globalPt := core.LogicalPoint{X: disp.Bounds.X + pt.X, Y: disp.Bounds.Y + pt.Y}
	sample, err := capture.SampleMagnifier(frame, globalPt, 11)
	if err != nil {
		return nil
	}
	return &ui.MagnifierSample{
		Center:    pt,
		GridSize:  sample.GridSize,
		Pixels:    sample.Pixels,
		CenterCol: sample.CenterColor,
	}
}

// PinFromClipboard reads image / HEX color / plain text from clipboard and pins it immediately.
func (c *AppController) PinFromClipboard() {
	if c.clipboard == nil {
		return
	}
	if img, err := c.clipboard.ReadImage(); err == nil && img != nil {
		id := fmt.Sprintf("pin-%d", c.pinSeq.Add(1))
		primary := c.primaryLogicalDisplay()
		w := float64(img.Bounds().Dx()) / max(1.0, primary.Scale)
		h := float64(img.Bounds().Dy()) / max(1.0, primary.Scale)
		spec := core.PinSpec{
			ID:          id,
			ContentType: core.PinImage,
			ScreenRect: core.LogicalRect{
				X: primary.WorkArea.X + (primary.WorkArea.W-w)/2,
				Y: primary.WorkArea.Y + (primary.WorkArea.H-h)/2,
				W: w,
				H: h,
			},
			Image:     img,
			Scale:     1.0,
			Opacity:   1.0,
			HasShadow: true,
		}
		_, _ = c.pinMgr.CreatePin(spec)
		return
	}

	txt, _ := c.clipboard.ReadText()
	txt = strings.TrimSpace(txt)
	if txt == "" {
		c.showToast("剪贴板为空", "未检测到可贴图的图像或文本", "warning")
		return
	}

	primary := c.primaryLogicalDisplay()
	id := fmt.Sprintf("pin-%d", c.pinSeq.Add(1))
	if col, ok := parseHexColor(txt); ok {
		spec := core.PinSpec{
			ID:          id,
			ContentType: core.PinColor,
			ScreenRect: core.LogicalRect{
				X: primary.WorkArea.X + primary.WorkArea.W/2 - 105,
				Y: primary.WorkArea.Y + primary.WorkArea.H/2 - 62,
				W: 210,
				H: 124,
			},
			Text:      strings.ToUpper(txt),
			Color:     &col,
			Scale:     1.0,
			Opacity:   1.0,
			HasShadow: true,
		}
		_, _ = c.pinMgr.CreatePin(spec)
		return
	}

	spec := core.PinSpec{
		ID:          id,
		ContentType: core.PinText,
		ScreenRect: core.LogicalRect{
			X: primary.WorkArea.X + primary.WorkArea.W/2 - 150,
			Y: primary.WorkArea.Y + primary.WorkArea.H/2 - 80,
			W: 300,
			H: 160,
		},
		Text:      txt,
		Scale:     1.0,
		Opacity:   1.0,
		HasShadow: true,
	}
	_, _ = c.pinMgr.CreatePin(spec)
}

func (c *AppController) handlePinCopyImage(spec core.PinSpec) {
	if spec.Image == nil {
		if spec.Text != "" {
			c.handleCopyText(spec.Text)
		}
		return
	}
	if c.clipboard == nil {
		return
	}
	img := transformPinImage(spec.Image, spec.RotationDeg, spec.FlipH, spec.FlipV)
	if err := c.clipboard.WriteImage(img); err != nil {
		c.showToast("复制贴图失败", err.Error(), "error")
		return
	}
	c.showToast("已复制贴图", fmt.Sprintf("%d × %d px", img.Bounds().Dx(), img.Bounds().Dy()), "success")
}

func (c *AppController) handlePinSaveImage(spec core.PinSpec) {
	if spec.Image == nil {
		return
	}
	img := transformPinImage(spec.Image, spec.RotationDeg, spec.FlipH, spec.FlipV)
	outPath, err := c.saveImageToDisk(img, "Pin")
	if err != nil {
		c.showToast("保存贴图失败", err.Error(), "error")
		return
	}
	c.showToast("已保存贴图", filepath.Base(outPath), "success")
}

func (c *AppController) handlePinOCR(ctx context.Context, spec core.PinSpec) (*core.OCRResult, error) {
	if spec.Image == nil {
		return nil, errors.New("pin has no image")
	}
	img := transformPinImage(spec.Image, spec.RotationDeg, spec.FlipH, spec.FlipV)
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	res, err := c.platform.OCR.Recognize(ctx, img)
	if err != nil {
		return nil, err
	}
	if res != nil && res.FullText == "" {
		res.FullText = ocr.FormatResult(res, core.LayoutSmartMerge)
	}
	return res, nil
}

func (c *AppController) handlePinSelectText(res *core.OCRResult, start, end core.LogicalPoint, size core.LogicalSize) ([]core.NormalizedRect, string) {
	if res == nil || size.W <= 0 || size.H <= 0 {
		return nil, ""
	}
	sel := ocr.NewPinTextSelector(res).SelectRange(
		start.X/size.W, start.Y/size.H,
		end.X/size.W, end.Y/size.H,
	)
	return sel.Rects, sel.Text
}

func (c *AppController) handlePinReannotate(spec core.PinSpec) {
	if spec.Image == nil {
		return
	}
	img := transformPinImage(spec.Image, spec.RotationDeg, spec.FlipH, spec.FlipV)
	center := core.LogicalPoint{
		X: spec.ScreenRect.X + spec.ScreenRect.W/2,
		Y: spec.ScreenRect.Y + spec.ScreenRect.H/2,
	}
	hostDisp, ok := capture.NearestDisplay(c.platform.Capturer.Displays(), center)
	if !ok {
		hostDisp = c.primaryLogicalDisplay()
	}
	scale := hostDisp.Scale
	if scale <= 0 {
		scale = 2.0
	}

	logW := float64(img.Bounds().Dx()) / scale
	logH := float64(img.Bounds().Dy()) / scale

	// Size the overlay canvas generously around the pin so the 740px ToolbarView is never clipped,
	// while avoiding a full-5K backdrop allocation for small pins.
	winW := max(logW+64, 780)
	winH := max(logH+140, 260)
	if hostDisp.Bounds.W > 0 {
		winW = min(winW, hostDisp.Bounds.W)
	}
	if hostDisp.Bounds.H > 0 {
		winH = min(winH, hostDisp.Bounds.H)
	}
	winX := center.X - winW/2
	winY := center.Y - winH/2
	if hostDisp.Bounds.W > 0 {
		if winX < hostDisp.Bounds.X {
			winX = hostDisp.Bounds.X
		}
		if winX+winW > hostDisp.Bounds.Right() {
			winX = hostDisp.Bounds.Right() - winW
		}
	}
	if hostDisp.Bounds.H > 0 {
		if winY < hostDisp.Bounds.Y {
			winY = hostDisp.Bounds.Y
		}
		if winY+winH > hostDisp.Bounds.Bottom() {
			winY = hostDisp.Bounds.Bottom() - winH
		}
	}

	localW := min(logW, winW)
	localH := min(logH, winH)
	localX := max(0.0, (winW-localW)/2)
	localY := max(0.0, (winH-localH)/2-24)
	sel := core.LogicalRect{X: localX, Y: localY, W: localW, H: localH}

	physW := max(1, int(winW*scale+0.5))
	physH := max(1, int(winH*scale+0.5))
	canvas := image.NewNRGBA(image.Rect(0, 0, physW, physH))
	dstRect := sel.ToPhysical(scale)
	draw.Draw(canvas, image.Rect(dstRect.X, dstRect.Y, dstRect.X+dstRect.W, dstRect.Y+dstRect.H), img, img.Bounds().Min, draw.Src)

	overlayDisp := core.DisplayInfo{
		ID:           hostDisp.ID,
		Bounds:       core.LogicalRect{X: winX, Y: winY, W: winW, H: winH},
		WorkArea:     core.LogicalRect{X: winX, Y: winY, W: winW, H: winH},
		PhysicalSize: core.PhysicalSize{W: physW, H: physH},
		Scale:        scale,
		IsPrimary:    hostDisp.IsPrimary,
	}

	c.mu.Lock()
	c.stopReclaimLocked()
	c.reannotatePin = &spec
	c.activeDisplay = overlayDisp
	c.mu.Unlock()

	if c.state.State() != app.StateIdle {
		c.overlayCtrl.Dismiss()
		c.state.ForceResetToIdle()
	}
	_ = c.state.Transition(app.StateCapturing)
	_ = c.state.Transition(app.StateOverlayActive)
	c.overlayCtrl.SetIntent(ui.IntentStandard)
	c.overlayCtrl.BeginSession(overlayDisp, nil, nil)
	c.overlayCtrl.AttachFrozenImage(canvas)
	runOnUI(func() {
		st := c.overlayCtrl.State()
		st.Selection = sel
		st.HasSelection = true
		st.Touch()
	})
}

func (c *AppController) handleStartScroll(rect core.LogicalRect) {
	c.mu.Lock()
	disp := c.activeDisplay
	c.mu.Unlock()
	if rect.Empty() {
		return
	}
	globalRect := capture.DisplayLocalToLogical(disp, rect)
	c.overlayCtrl.Dismiss()
	_ = c.state.Transition(app.StateScrollingCapture)

	if c.scrollActive.Load() {
		c.stopScrollLoop()
	}
	interval := 120 * time.Millisecond
	var opts []stitch.Option
	if runtime.GOOS == "windows" {
		interval = 40 * time.Millisecond
		opts = append(opts, stitch.WithEdgeRetry(int(math.Ceil(20*disp.Scale))))
	}
	c.scrollMu.Lock()
	c.stitcher = stitch.NewRollingStitcher(opts...)
	c.stitcher.Reset(globalRect)
	c.scrollMu.Unlock()
	c.scrollPaused.Store(false)
	c.scrollActive.Store(true)
	c.bindScrollEscape()
	c.scrollHUD.Open(globalRect, disp.Bounds)

	ctx, cancel := context.WithCancel(context.Background())
	c.mu.Lock()
	c.scrollCancel = cancel
	c.mu.Unlock()

	go func() {
		var misses int
		var lastWarning string
		var w, h int
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if c.scrollPaused.Load() || !c.scrollActive.Load() {
					continue
				}
				frame, err := c.platform.Capturer.CaptureRect(ctx, disp.ID, globalRect)
				if err != nil || frame == nil {
					continue
				}
				img, err := c.platform.FrameToNRGBA(frame)
				frame.Release()
				if err != nil || img == nil {
					continue
				}
				c.scrollMu.Lock()
				if ctx.Err() != nil {
					c.scrollMu.Unlock()
					return
				}
				added, pushErr := c.stitcher.PushFrame(img)
				frames := c.stitcher.FrameCount()
				var prev *image.NRGBA
				if added > 0 {
					if runtime.GOOS == "windows" {
						prev, w, h = c.stitcher.Thumbnail(384, 768)
					} else {
						prev = c.stitcher.Preview()
						w, h = prev.Bounds().Dx(), prev.Bounds().Dy()
					}
				}
				c.scrollMu.Unlock()
				warning := ""
				if errors.Is(pushErr, stitch.ErrNoOverlap) {
					misses++
					if runtime.GOOS != "windows" {
						warning = "滚动过快，请稍微回滚并放慢速度"
					} else if misses >= 3 {
						warning = "未找到重叠区域，请稍微回滚"
					}
				} else {
					misses = 0
					if errors.Is(pushErr, stitch.ErrReverseScroll) {
						warning = "检测到反向滚动，请保持向下滚动"
					}
				}
				if added > 0 || warning != lastWarning {
					lastWarning = warning
					runOnUI(func() {
						if ctx.Err() == nil {
							c.scrollHUD.UpdatePreview(prev, w, h, frames, warning)
						}
					})
				}
			}
		}
	}()
}

func (c *AppController) finishScrollCapture() {
	if !c.scrollActive.Load() {
		return
	}
	c.stopScrollLoop()
	c.scrollMu.Lock()
	stitched, err := c.stitcher.Finalize()
	c.stitcher.Release()
	c.scrollMu.Unlock()
	runOnUI(func() {
		c.scrollHUD.Close()
		if err != nil || stitched == nil {
			c.dismissToIdle()
			c.showToast("长截图拼接失败", fmt.Sprint(err), "warning")
			return
		}
		if c.clipboard != nil {
			if err := c.clipboard.WriteImage(stitched); err == nil {
				c.recordHistoryAsync(stitched, "ScrollCapture")
				c.showToast("长截图已复制", fmt.Sprintf("%d × %d px", stitched.Bounds().Dx(), stitched.Bounds().Dy()), "success")
			}
		}
		c.dismissToIdle()
	})
}

func (c *AppController) cancelScrollCapture() {
	if !c.scrollActive.Load() {
		return
	}
	c.stopScrollLoop()
	c.scrollMu.Lock()
	c.stitcher.Release()
	c.scrollMu.Unlock()
	runOnUI(func() {
		c.scrollHUD.Close()
		c.dismissToIdle()
	})
}

func (c *AppController) stopScrollLoop() {
	c.scrollActive.Store(false)
	if c.scrollEscape {
		mygo.GlobalShortcut.Unregister("Escape")
		c.scrollEscape = false
	}
	c.mu.Lock()
	cancel := c.scrollCancel
	c.scrollCancel = nil
	c.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (c *AppController) handleHistoryCopy(id string) {
	if c.history == nil || c.clipboard == nil {
		return
	}
	img, err := c.history.LoadFull(id)
	if err != nil || img == nil {
		return
	}
	if err := c.clipboard.WriteImage(img); err == nil {
		c.showToast("已从历史复制", fmt.Sprintf("%d × %d px", img.Bounds().Dx(), img.Bounds().Dy()), "success")
	}
}

func (c *AppController) handleHistoryPin(id string) {
	img, err := c.history.LoadFull(id)
	if err != nil || img == nil {
		return
	}
	primary := c.primaryLogicalDisplay()
	w := float64(img.Bounds().Dx()) / max(1.0, primary.Scale)
	h := float64(img.Bounds().Dy()) / max(1.0, primary.Scale)
	spec := core.PinSpec{
		ID:          fmt.Sprintf("pin-%d", c.pinSeq.Add(1)),
		ContentType: core.PinImage,
		ScreenRect: core.LogicalRect{
			X: primary.WorkArea.X + (primary.WorkArea.W-w)/2,
			Y: primary.WorkArea.Y + (primary.WorkArea.H-h)/2,
			W: w,
			H: h,
		},
		Image:     img,
		Scale:     1.0,
		Opacity:   1.0,
		HasShadow: true,
	}
	_, _ = c.pinMgr.CreatePin(spec)
}

func (c *AppController) loadConfig() core.Config {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cfg
}

func (c *AppController) saveConfig(cfg core.Config) error {
	if c.configStore != nil {
		if err := c.configStore.Save(cfg); err != nil {
			return err
		}
	}
	if store, ok := c.history.(*app.DiskHistoryStore); ok && cfg.History.MaxEntries > 0 {
		_ = store.SetMaxEntries(cfg.History.MaxEntries)
	}
	c.mu.Lock()
	c.cfg = cfg
	c.mu.Unlock()
	applyThemeSource(cfg.Appearance)
	c.registerHotkeys(cfg.Hotkeys)
	runOnUI(func() {
		if c.tray != nil {
			c.tray.SetMenu(c.buildTrayMenu())
		}
		if mygo.App.IsReady() {
			c.setupAppMenu()
		}
	})
	return nil
}

func applyThemeSource(mode core.AppearanceMode) {
	switch mode {
	case core.AppearanceLight:
		mygo.Theme.SetSource(mygo.ThemeLight)
	case core.AppearanceDark:
		mygo.Theme.SetSource(mygo.ThemeDark)
	default:
		mygo.Theme.SetSource(mygo.ThemeSystem)
	}
}

func (c *AppController) updateMenuLabel() string {
	c.mu.Lock()
	latest := c.latestUpdate
	c.mu.Unlock()
	if latest != nil && latest.HasUpdate && latest.TagName != "" {
		return fmt.Sprintf("发现新版本 %s...", latest.TagName)
	}
	return "检查更新..."
}

func (c *AppController) startAutoUpdateLoop() {
	c.mu.Lock()
	if c.updateCancel != nil {
		c.updateCancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	c.updateCancel = cancel
	c.mu.Unlock()

	go func() {
		select {
		case <-ctx.Done():
			return
		case <-time.After(15 * time.Second):
		}
		_, _ = c.checkUpdatesAuto(ctx)

		ticker := time.NewTicker(1 * time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				_, _ = c.checkUpdatesAuto(ctx)
			}
		}
	}()
}

// CheckUpdatesManual runs an immediate GitHub Release check bypassing the auto-check interval.
func (c *AppController) CheckUpdatesManual() (*core.UpdateInfo, error) {
	if c.updater == nil {
		return nil, errors.New("update checker unavailable")
	}
	if !c.updateBusy.CompareAndSwap(false, true) {
		c.mu.Lock()
		latest := c.latestUpdate
		c.mu.Unlock()
		return latest, nil
	}
	defer c.updateBusy.Store(false)

	if c.prefsWin != nil {
		c.prefsWin.SetCheckingUpdates(true)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()

	info, err := c.updater.Check(ctx)
	if err != nil {
		if c.prefsWin != nil {
			c.prefsWin.SetUpdateResult(nil, err)
		}
		return nil, err
	}
	c.applyUpdateInfo(info, false)
	return info, nil
}

func (c *AppController) checkUpdatesAuto(ctx context.Context) (*core.UpdateInfo, bool) {
	if c.updater == nil {
		return nil, false
	}
	cfg := c.loadConfig()
	if !c.updater.ShouldAutoCheck(cfg.Update) {
		return nil, false
	}
	if !c.updateBusy.CompareAndSwap(false, true) {
		return nil, false
	}
	defer c.updateBusy.Store(false)

	reqCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	info, checked, err := c.updater.CheckIfDue(reqCtx, cfg.Update)
	if !checked || err != nil {
		return nil, false
	}
	c.applyUpdateInfo(info, true)
	return info, true
}

func (c *AppController) applyUpdateInfo(info *core.UpdateInfo, notifyIfNew bool) {
	if info == nil {
		return
	}
	c.mu.Lock()
	c.latestUpdate = info
	c.cfg.Update.LastCheckedAt = info.CheckedAt
	cfgCopy := c.cfg
	c.mu.Unlock()

	if c.configStore != nil {
		_ = c.configStore.Save(cfgCopy)
	}
	if c.prefsWin != nil {
		c.prefsWin.SetUpdateResult(info, nil)
	}
	runOnUI(func() {
		if c.tray != nil {
			c.tray.SetMenu(c.buildTrayMenu())
		}
		if mygo.App.IsReady() {
			c.setupAppMenu()
		}
		if notifyIfNew && info.HasUpdate && info.TagName != cfgCopy.Update.SkippedTag {
			c.showToast("发现新版本 "+info.TagName, "打开偏好设置，查看更新内容和安装选项", "info")
		}
	})
}

func (c *AppController) handleMenuCheckUpdates() {
	go func() {
		info, err := c.CheckUpdatesManual()
		runOnUI(func() {
			if err != nil {
				c.showToast("检查更新失败", err.Error(), "warning")
				if c.prefsWin != nil {
					c.prefsWin.OpenTab("updates")
				}
				return
			}
			if info != nil && info.HasUpdate {
				if c.prefsWin != nil {
					c.prefsWin.OpenTab("updates")
				}
				return
			}
			c.showToast("当前已是最新版本", fmt.Sprintf("PinGo v%s", appVersion), "success")
			if c.prefsWin != nil {
				c.prefsWin.OpenTab("updates")
			}
		})
	}()
}

func (c *AppController) saveImageToDisk(img *image.NRGBA, appName string) (string, error) {
	cfg := c.loadConfig()
	data, err := annotate.Encode(img, cfg.Export.Format, cfg.Export.JPEGQuality)
	if err != nil {
		return "", err
	}
	dir := expandUserHome(cfg.Export.SaveDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	ext := ".png"
	switch cfg.Export.Format {
	case core.FormatJPEG:
		ext = ".jpg"
	case core.FormatWebP:
		ext = ".webp"
	}
	base := app.ExpandFilenameTemplate(cfg.Export.NameTemplate, time.Now(), appName)
	outPath := filepath.Join(dir, base+ext)
	if err := os.WriteFile(outPath, data, 0o644); err != nil {
		return "", err
	}
	return outPath, nil
}

func (c *AppController) recordHistoryAsync(img *image.NRGBA, appName string) {
	cfg := c.loadConfig()
	if !cfg.History.Enabled || c.history == nil || img == nil {
		return
	}
	copyImg := toNRGBA(img)
	go func() {
		_, _ = c.history.Add(copyImg, appName)
	}()
}

func (c *AppController) primaryLogicalDisplay() core.DisplayInfo {
	displays := c.platform.Capturer.Displays()
	for _, d := range displays {
		if d.IsPrimary {
			return d
		}
	}
	if len(displays) > 0 {
		return displays[0]
	}
	if mygo.App.IsReady() {
		p := mygo.Screen.PrimaryDisplay()
		if p.Bounds.Width > 0 && p.Bounds.Height > 0 {
			scale := p.ScaleFactor
			if scale <= 0 {
				scale = 2.0
			}
			return core.DisplayInfo{
				ID:     core.DisplayID(p.ID),
				Bounds: core.LogicalRect{X: float64(p.Bounds.X), Y: float64(p.Bounds.Y), W: float64(p.Bounds.Width), H: float64(p.Bounds.Height)},
				WorkArea: core.LogicalRect{
					X: float64(p.WorkArea.X), Y: float64(p.WorkArea.Y),
					W: float64(p.WorkArea.Width), H: float64(p.WorkArea.Height),
				},
				Scale:     scale,
				IsPrimary: true,
			}
		}
	}
	return core.DisplayInfo{
		ID:        1,
		Bounds:    core.LogicalRect{W: 1440, H: 900},
		WorkArea:  core.LogicalRect{W: 1440, H: 875},
		Scale:     2.0,
		IsPrimary: true,
	}
}

func (c *AppController) showToast(title, detail, kind string) {
	if c.overlayCtrl != nil && c.overlayCtrl.IsActive() {
		msg := title
		if detail != "" {
			msg = title + ": " + detail
		}
		c.overlayCtrl.ShowOverlayToast(msg)
		return
	}
	disp := c.primaryLogicalDisplay()
	rect := mygo.Rectangle{
		X:      int(disp.Bounds.X),
		Y:      int(disp.Bounds.Y),
		Width:  max(400, int(disp.Bounds.W)),
		Height: max(300, int(disp.Bounds.H)),
	}
	c.toastCtrl.Show(rect, title, detail, kind, 1500*time.Millisecond)
}

func expandUserHome(p string) string {
	if p == "" {
		home, _ := os.UserHomeDir()
		return filepath.Join(home, "Pictures", "PinGo")
	}
	if strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, p[2:])
		}
	}
	return p
}

func previewSnippet(s string) string {
	s = strings.ReplaceAll(strings.TrimSpace(s), "\n", " ")
	runes := []rune(s)
	if len(runes) > 36 {
		return string(runes[:36]) + "…"
	}
	return s
}
